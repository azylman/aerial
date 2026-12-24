package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/vanadis-restate/internal/cilog"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/prompt"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
	"github.com/azylman/aerial/services/vanadis-restate/internal/widget"
)

// errDomain is the oops domain for errors raised by the executor package.
const errDomain = "vanadis-restate.executor"

const (
	DefaultShareRoot         = "/share"
	MaxCIRemediationAttempts = 5

	// Local vocabulary retained after the frozen-helper extraction; the
	// canonical pure repo/branch helpers live in internal/model.
	chunkModeAction      = "action"
	effortMedium         = "medium"
	sourceVanadisRestate = "vanadis-restate"
)

// Type aliases preserving the executor public surface.
type (
	EriClient                = ericlient.EriClient
	RestateEriClient         = ericlient.RestateEriClient
	DispatchSessionStatus    = ericlient.DispatchSessionStatus
	StatusWidgetDeliverer    = ericlient.StatusWidgetDeliverer
	StatusWidgetChunk        = ericlient.StatusWidgetChunk
	StatusWidgetRequest      = ericlient.StatusWidgetRequest
	SyncChunkPRWidgetRequest = ericlient.SyncChunkPRWidgetRequest
	CIFailureResolution      = cilog.CIFailureResolution
)

var (
	NewRestateEriClient = ericlient.NewRestateEriClient

	FormatChunkActiveStep                 = widget.FormatChunkActiveStep
	FindSymbolSpan                        = prompt.FindSymbolSpan
	ResolveSymbolSpans                    = prompt.ResolveSymbolSpans
	FormatCIFailurePrompt                 = prompt.FormatCIFailurePrompt
	FormatAdditionalCIFailurePrompt       = prompt.FormatAdditionalCIFailurePrompt
	FormatCIRemediationResumePrompt       = prompt.FormatCIRemediationResumePrompt
	FormatInlineCapRemediationPromptParts = prompt.FormatInlineCapRemediationPromptParts
	FormatNoPRResumePrompt                = prompt.FormatNoPRResumePrompt
	FormatActionResumePrompt              = prompt.FormatActionResumePrompt
	FormatActionRepairDeployedNotice      = prompt.FormatActionRepairDeployedNotice
	FormatActionDeployFailurePrompt       = prompt.FormatActionDeployFailurePrompt
	FormatConflictPrompt                  = prompt.FormatConflictPrompt
	FormatConflictRemediationResumePrompt = prompt.FormatConflictRemediationResumePrompt
	FormatDeployFailureBanner             = prompt.FormatDeployFailureBanner
	FormatDeployFailurePrompt             = prompt.FormatDeployFailurePrompt
	ExtractCIFailureDetails               = cilog.ExtractCIFailureDetails
	IsWorkflowRunFailure                  = cilog.IsWorkflowRunFailure
	ExtractActionsRunID                   = cilog.ExtractActionsRunID
)

// Executor coordinates chunk dispatch, widget sync, CI logs, prompts, and event publishing.
type Executor struct {
	shareRoot         string
	EriClient         EriClient
	bus               pubsub.Bus
	gitHubToken       string
	GitHubAPIURL      string
	HTTPClient        *http.Client
	deployUIURL       string
	gitHubOwner       string
	trustedBotLogins  []string
	trustedBotLoginFn func(context.Context) string
}

// WithTrustedBotLogins configures additional static GitHub logins trusted as PR authors.
func (e *Executor) WithTrustedBotLogins(logins ...string) *Executor {
	if e == nil {
		return nil
	}
	e.trustedBotLogins = append([]string(nil), logins...)
	return e
}

// WithTrustedBotLoginResolver configures a lazy resolver for the configured
// GitHub App's bot login.
func (e *Executor) WithTrustedBotLoginResolver(fn func(context.Context) string) *Executor {
	if e == nil {
		return nil
	}
	e.trustedBotLoginFn = fn
	return e
}

// ResolveBuildCardKey returns the normalized discord_cards key for a build,
// preferring build.CardKey (from a handed-off turn checklist) and falling back
// to "build:" + build.ID.
func ResolveBuildCardKey(build model.VanadisBuild) string {
	if key := strings.TrimSpace(build.CardKey); key != "" {
		return key
	}
	if id := strings.TrimSpace(build.ID); id != "" {
		return "build:" + id
	}
	return ""
}

// NewExecutor creates a new Executor instance. gitHubOwner qualifies bare
// repo names in GitHub API paths and PR lookups.
func NewExecutor(shareRoot string, eriClient EriClient, bus pubsub.Bus, gitHubToken, gitHubOwner string, httpClient *http.Client, deployUIURL ...string) *Executor {
	if shareRoot == "" {
		shareRoot = DefaultShareRoot
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	var dURL string
	if len(deployUIURL) > 0 {
		dURL = deployUIURL[0]
	}
	return &Executor{
		shareRoot:    shareRoot,
		EriClient:    eriClient,
		bus:          bus,
		gitHubToken:  gitHubToken,
		GitHubAPIURL: githubapi.DefaultAPIURL,
		HTTPClient:   httpClient,
		deployUIURL:  dURL,
		gitHubOwner:  gitHubOwner,
	}
}

// GitHubOwner returns the configured GitHub owner; "" for a nil Executor.
func (e *Executor) GitHubOwner() string {
	if e == nil {
		return ""
	}
	return e.gitHubOwner
}

func (e *Executor) ciClient() *cilog.Client {
	if e == nil {
		return nil
	}
	c := cilog.NewClient(e.gitHubToken, e.gitHubOwner, e.HTTPClient)
	c.GitHubAPIURL = e.GitHubAPIURL
	if e.HTTPClient == nil {
		c.HTTPClient = nil
	}
	return c
}

// FormatChunkPrompt renders a structured prompt for executing a specific chunk.
func (e *Executor) FormatChunkPrompt(build model.VanadisBuild, chunks []model.VanadisChunk, activeIdx int) (string, error) {
	root := DefaultShareRoot
	if e != nil && e.shareRoot != "" {
		root = e.shareRoot
	}
	return prompt.FormatChunkPromptWithShareRoot(build, chunks, activeIdx, root)
}

// ExecuteLaunchChunk dispatches the chunk directly to Eri and reserves it in PostgreSQL once Eri accepts.
// It explicitly DOES NOT publish to aerial.jobs.vanadis.chunk.
func (e *Executor) ExecuteLaunchChunk(ctx context.Context, st store.VanadisStore, build model.VanadisBuild, chunks []model.VanadisChunk, activeIdx int, notice string) error {
	if e == nil || e.EriClient == nil {
		return oops.In(errDomain).New("executor or eri client is nil")
	}
	if activeIdx < 0 || activeIdx >= len(chunks) {
		return oops.In(errDomain).Errorf("chunk index %d out of bounds", activeIdx)
	}
	chunk := chunks[activeIdx]

	chunkPrompt, err := e.FormatChunkPrompt(build, chunks, activeIdx)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "format chunk prompt")
	}

	agent := strings.TrimSpace(build.Agent)
	if agent == "" {
		agent = "aerial"
	}
	effort, err := buildplan.NormalizeChunkEffort(chunk.Effort)
	if err != nil {
		effort = effortMedium
	}
	req := eriwire.BrainDispatchRequest{
		ID:             model.ActionDispatchID(chunk),
		Agent:          agent,
		Source:         sourceVanadisRestate,
		SessionID:      "vanadis-" + strings.TrimSpace(chunk.ID),
		TargetID:       strings.TrimSpace(build.ThreadID),
		VanadisChunkID: strings.TrimSpace(chunk.ID),
		VanadisBuildID: strings.TrimSpace(build.ID),
		CardKey:        ResolveBuildCardKey(build),
		Prompt:         notice + chunkPrompt,
		Effort:         effort,
		SkipIfActive:   false,
	}

	// Reserve only after eri accepts: a deferred (skipped_active) or failed
	// launch leaves the chunk in its pre-launch status.
	if err := e.EriClient.DispatchAccepted(ctx, req); err != nil {
		return err
	}
	var reserveErr error
	if st != nil {
		reserveErr = st.ReserveChunkForLaunch(ctx, chunk.ID)
	}
	if reserveErr != nil && chunk.StallNudges > 0 {
		return oops.In(errDomain).Wrapf(reserveErr, "reserve chunk generation")
	}
	if reserveErr != nil && !errors.Is(reserveErr, store.ErrChunkNotFound) {
		slog.WarnContext(ctx, "[vanadis-restate] failed reserving chunk for launch", "chunk_id", chunk.ID, "error", reserveErr)
	}
	return nil
}

func IsGateAggregatorCheck(checkName string) bool {
	lower := strings.ToLower(strings.TrimSpace(checkName))
	return lower == "ci gate" || strings.HasSuffix(lower, " gate")
}

func CIRemediationDispatchID(chunkID, headSHA string, failCount int) string {
	cleanChunk := strings.TrimSpace(chunkID)
	cleanSHA := strings.ToLower(strings.TrimSpace(headSHA))
	if cleanSHA != "" {
		return fmt.Sprintf("vanadis-%s-cifail-%s-%d", cleanChunk, cleanSHA, failCount)
	}
	return fmt.Sprintf("vanadis-%s-cifail-%d", cleanChunk, failCount)
}

// CIRemediationSteerDispatchID returns a deterministic steering dispatch ID for
// an additional failing check on a head SHA already under CI remediation.
func CIRemediationSteerDispatchID(chunkID, headSHA, checkName string) string {
	cleanChunk := strings.TrimSpace(chunkID)
	cleanSHA := strings.ToLower(strings.TrimSpace(headSHA))
	cleanCheck := prwire.CanonicalFailedCheckKey(checkName)
	hash := shortSHA256Hex(cleanChunk + "\x00" + cleanSHA + "\x00" + cleanCheck)[:12]
	return fmt.Sprintf("vanadis-%s-steer-cifail-%s", cleanChunk, hash)
}

// CIRemediationResumeDispatchID returns the dispatch ID for the single
// automatic resume of a verdictless CI remediation turn.
func CIRemediationResumeDispatchID(chunkID, headSHA string, failCount int) string {
	return CIRemediationDispatchID(chunkID, headSHA, failCount) + "-resume-1"
}

// ParseCIRemediationDispatchID inverts CIRemediationDispatchID and
// CIRemediationResumeDispatchID for chunkID. It reports ok=false for any
// other chunk or dispatch shape; the SHA-less form yields an empty headSHA.
func ParseCIRemediationDispatchID(chunkID, dispatchID string) (headSHA string, attempt int, isResume bool, ok bool) {
	cleanChunk := strings.TrimSpace(chunkID)
	if cleanChunk == "" {
		return "", 0, false, false
	}
	rest, hasPrefix := strings.CutPrefix(strings.TrimSpace(dispatchID), "vanadis-"+cleanChunk+"-cifail-")
	if !hasPrefix {
		return "", 0, false, false
	}
	if base, trimmed := strings.CutSuffix(rest, "-resume-1"); trimmed {
		rest = base
		isResume = true
	}
	headSHA, countText, hasSHA := strings.CutLast(rest, "-")
	if !hasSHA {
		headSHA, countText = "", rest
	} else if headSHA == "" || strings.Contains(headSHA, "-") {
		return "", 0, false, false
	}
	attempt, err := strconv.Atoi(countText)
	if err != nil || attempt <= 0 || strconv.Itoa(attempt) != countText {
		return "", 0, false, false
	}
	return headSHA, attempt, isResume, true
}

func ConflictRemediationDispatchID(chunkID, headSHA string) string {
	cleanChunk := strings.TrimSpace(chunkID)
	cleanSHA := strings.ToLower(strings.TrimSpace(headSHA))
	if cleanSHA != "" {
		shortSHA := cleanSHA
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}
		return fmt.Sprintf("vanadis-conflict-%s-%s", cleanChunk, shortSHA)
	}
	return "vanadis-conflict-" + cleanChunk
}

// ConflictRemediationResumeDispatchID returns the dispatch ID for the single
// automatic resume of a verdictless conflict-remediation turn.
func ConflictRemediationResumeDispatchID(chunkID, headSHA string) string {
	return ConflictRemediationDispatchID(chunkID, headSHA) + "-resume-1"
}

// ParseConflictRemediationDispatchID inverts ConflictRemediationDispatchID and
// ConflictRemediationResumeDispatchID for chunkID. It reports ok=false for any
// other chunk or dispatch shape; the SHA-less form yields an empty shortSHA.
func ParseConflictRemediationDispatchID(chunkID, dispatchID string) (shortSHA string, isResume bool, ok bool) {
	cleanChunk := strings.TrimSpace(chunkID)
	if cleanChunk == "" {
		return "", false, false
	}
	rest, hasPrefix := strings.CutPrefix(strings.TrimSpace(dispatchID), "vanadis-conflict-"+cleanChunk)
	if !hasPrefix {
		return "", false, false
	}
	if base, trimmed := strings.CutSuffix(rest, "-resume-1"); trimmed {
		rest = base
		isResume = true
	}
	if rest == "" {
		return "", isResume, true
	}
	sha, hasHyphen := strings.CutPrefix(rest, "-")
	if !hasHyphen || sha == "" || strings.Contains(sha, "-") {
		return "", false, false
	}
	return sha, isResume, true
}

// IsSteerDispatchID reports whether dispatchID is a steering dispatch for chunkID.
func IsSteerDispatchID(chunkID, dispatchID string) bool {
	cleanChunk := strings.TrimSpace(chunkID)
	if cleanChunk == "" {
		return false
	}
	prefix := "vanadis-" + cleanChunk + "-steer-"
	cleanDispatchID := strings.TrimSpace(dispatchID)
	return strings.HasPrefix(cleanDispatchID, prefix) && len(cleanDispatchID) > len(prefix)
}

func shortSHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// DispatchChunkSteer dispatches an operator steering directive for an active chunk directly to Eri.
func (e *Executor) DispatchChunkSteer(ctx context.Context, build model.VanadisBuild, chunk model.VanadisChunk, steerPrompt, idempotencySeed string) (string, error) {
	if e == nil || e.EriClient == nil {
		return "", oops.In(errDomain).New("executor or eri client is nil")
	}
	cleanChunkID := strings.TrimSpace(chunk.ID)
	cleanBuildID := strings.TrimSpace(build.ID)
	cleanSteerPrompt := strings.TrimSpace(steerPrompt)
	dispatchID := fmt.Sprintf("vanadis-%s-steer-%s", cleanChunkID, shortSHA256Hex(cleanBuildID + ":" + cleanChunkID + ":" + idempotencySeed + ":" + cleanSteerPrompt)[:12])
	formattedPrompt := fmt.Sprintf("[VANADIS OPERATOR STEERING — MANDATORY]\nOperator guidance for active chunk %s (build %s):\n\n%s\n\nIncorporate this steering directive into your current execution immediately.", cleanChunkID, cleanBuildID, cleanSteerPrompt)
	effort, err := buildplan.NormalizeChunkEffort(chunk.Effort)
	if err != nil {
		effort = effortMedium
	}
	req := eriwire.BrainDispatchRequest{
		Agent:          build.Agent,
		ID:             dispatchID,
		Source:         "vanadis",
		SessionID:      "vanadis-" + cleanChunkID,
		TargetID:       strings.TrimSpace(build.ThreadID),
		VanadisChunkID: cleanChunkID,
		VanadisBuildID: cleanBuildID,
		CardKey:        ResolveBuildCardKey(build),
		Prompt:         formattedPrompt,
		Effort:         effort,
		SkipIfActive:   false,
	}
	if err := e.EriClient.Dispatch(ctx, req); err != nil {
		return "", err
	}
	return dispatchID, nil
}

// DispatchChunkRemediation enqueues a PR failure remediation dispatch on Eri's DispatchSession.
func (e *Executor) DispatchChunkRemediation(ctx context.Context, req eriwire.BrainDispatchRequest) error {
	if e == nil || e.EriClient == nil {
		return oops.In(errDomain).New("executor or eri client is nil")
	}
	if strings.TrimSpace(req.CardKey) == "" && strings.TrimSpace(req.VanadisBuildID) != "" {
		req.CardKey = "build:" + strings.TrimSpace(req.VanadisBuildID)
	}
	return e.EriClient.Dispatch(ctx, req)
}

// ChunkDispatchStatus queries Eri's DispatchSession Status for a chunk.
func (e *Executor) ChunkDispatchStatus(ctx context.Context, chunkID string) (DispatchSessionStatus, error) {
	if e == nil || e.EriClient == nil {
		return DispatchSessionStatus{}, nil
	}
	return e.EriClient.DispatchStatus(ctx, chunkID)
}

// HasActiveActionTurn reports whether chunk's current action generation has an
// active or queued turn on Eri's DispatchSession. Callers set any build-owner
// agent on ctx.
func (e *Executor) HasActiveActionTurn(ctx context.Context, chunk model.VanadisChunk) (bool, error) {
	if e == nil || e.EriClient == nil {
		return false, nil
	}
	status, err := e.ChunkDispatchStatus(ctx, chunk.ID)
	if err != nil {
		return false, err
	}
	if !status.Active {
		return false, nil
	}
	for _, id := range status.ItemIDs {
		if _, ok := store.ActionResumeIndex(chunk, id); ok {
			return true, nil
		}
	}
	return false, nil
}

// CancelChunkDispatch cancels a chunk's dispatch through Eri's DispatchSession.
func (e *Executor) CancelChunkDispatch(ctx context.Context, chunkID string) error {
	if e == nil || e.EriClient == nil {
		return nil
	}
	return e.EriClient.CancelDispatch(ctx, chunkID)
}

// DispatchWakePrompt dispatches a prompt to a Discord thread.
func (e *Executor) DispatchWakePrompt(ctx context.Context, threadID, wakePrompt string) error {
	if e == nil || e.EriClient == nil {
		return nil
	}
	return e.EriClient.Prompt(ctx, threadID, wakePrompt)
}

// DispatchWakePromptKeyed dispatches a prompt to a Discord thread with an
// explicit occurrence-scoped idempotency key.
func (e *Executor) DispatchWakePromptKeyed(ctx context.Context, threadID, wakePrompt, idempotencyKey string) error {
	if e == nil || e.EriClient == nil {
		return nil
	}
	return e.EriClient.PromptKeyed(ctx, threadID, wakePrompt, idempotencyKey)
}

// DispatchWakePromptKeyedWithContext dispatches a concise wake prompt to a
// Discord thread with separate prompt_context (excluded from entity matching)
// and an explicit occurrence-scoped idempotency key.
func (e *Executor) DispatchWakePromptKeyedWithContext(ctx context.Context, threadID, wakePrompt, promptContext, idempotencyKey string) error {
	if e == nil || e.EriClient == nil {
		return nil
	}
	return e.EriClient.PromptKeyedWithContext(ctx, threadID, wakePrompt, strings.TrimSpace(promptContext), idempotencyKey)
}

// DispatchSilentWakePrompt wakes a thread via Eri's DispatchSession so the turn runs
// as a background dispatch whose final text is not delivered to Discord.
// The occurrence discriminator (e.g. the source event's OccurredAt) keeps
// distinct failure occurrences on separate dispatch IDs while redeliveries
// of the same occurrence reuse the ID and stay already_exists-as-success.
func (e *Executor) DispatchSilentWakePrompt(ctx context.Context, build model.VanadisBuild, chunkID, wakePrompt, occurrence string) error {
	if e == nil || e.EriClient == nil {
		return nil
	}
	cleanThreadID := strings.TrimSpace(build.ThreadID)
	cleanChunk := strings.TrimSpace(chunkID)
	sum := sha256.Sum256([]byte(cleanThreadID + "\x00" + cleanChunk + "\x00" + strings.TrimSpace(wakePrompt) + "\x00" + strings.TrimSpace(occurrence)))
	return e.EriClient.Dispatch(ctx, eriwire.BrainDispatchRequest{
		ID:             "vanadis-deploy-fail-" + cleanChunk + "-" + hex.EncodeToString(sum[:8]),
		Agent:          ericlient.AgentFromContext(ctx),
		Source:         sourceVanadisRestate,
		SessionID:      "vanadis-" + cleanChunk,
		TargetID:       cleanThreadID,
		VanadisChunkID: cleanChunk,
		VanadisBuildID: strings.TrimSpace(build.ID),
		CardKey:        ResolveBuildCardKey(build),
		Prompt:         wakePrompt,
		Effort:         effortMedium,
		SkipIfActive:   true,
	})
}

// DispatchDirectMessage posts a message to a Discord channel.
func (e *Executor) DispatchDirectMessage(ctx context.Context, channelID, content string) error {
	if e == nil || e.EriClient == nil {
		return nil
	}
	return e.EriClient.Message(ctx, channelID, content)
}

// ResolveBuildThread resolves the target Discord thread/channel for a new build
// when the underlying EriClient supports upfront thread resolution.
func (e *Executor) ResolveBuildThread(ctx context.Context, agentName, channelID, title string) (string, error) {
	cleanChannelID := strings.TrimSpace(channelID)
	if e == nil || e.EriClient == nil || cleanChannelID == "" {
		return cleanChannelID, nil
	}
	if resolver, ok := e.EriClient.(interface {
		ResolveBuildThread(ctx context.Context, agentName, channelID, title string) (string, error)
	}); ok && resolver != nil {
		return resolver.ResolveBuildThread(ctx, agentName, cleanChannelID, title)
	}
	return cleanChannelID, nil
}

func withOptionalWidgetTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if baseCtx, timeout := ericlient.WidgetTimeoutFromContext(ctx); timeout > 0 {
		return context.WithTimeout(ericlient.WithWidgetTimeout(baseCtx, timeout), timeout)
	}
	return ctx, func() {}
}

// SyncBuildWidget projects the build and its chunk steps onto eri's normalized
// card API (PUT /internal/cards/{card_key}).
func (e *Executor) SyncBuildWidget(ctx context.Context, _ store.VanadisStore, build model.VanadisBuild, chunks []model.VanadisChunk, notice string) (string, error) {
	if e == nil || e.EriClient == nil {
		return "", nil
	}
	if build.Quiet && strings.TrimSpace(build.StatusMessageID) == "" {
		return "", nil
	}
	cardKey := ResolveBuildCardKey(build)
	if cardKey == "" {
		return "", nil
	}
	req := widget.BuildUpsertCardRequest(e.gitHubOwner, build, chunks, notice, time.Now().UTC(), e.deployUIURL)
	widgetCtx, cancel := withOptionalWidgetTimeout(ctx)
	defer cancel()
	msgID, err := e.EriClient.UpsertCard(widgetCtx, cardKey, req)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "sync card to eri")
	}
	return msgID, nil
}

// ForceSinkBuildWidget requests eri to re-post the build's Discord tracker card
// at the bottom of its thread via POST /internal/cards/{card_key}/sink.
func (e *Executor) ForceSinkBuildWidget(ctx context.Context, _ store.VanadisStore, build model.VanadisBuild, _ []model.VanadisChunk) (string, error) {
	if e == nil || e.EriClient == nil {
		return "", nil
	}
	cardKey := ResolveBuildCardKey(build)
	if cardKey == "" {
		return "", nil
	}
	widgetCtx, cancel := withOptionalWidgetTimeout(ctx)
	defer cancel()
	msgID, err := e.EriClient.SinkCard(widgetCtx, cardKey, cardwire.SinkCardRequest{Source: sourceVanadisRestate})
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "sink card to eri")
	}
	return msgID, nil
}

// PublishExternalEvent publishes external events strictly for haro / audit consumers.
// It publishes to aerial.events.<source>.<eventType>.
func (e *Executor) PublishExternalEvent(ctx context.Context, source, eventType string, targets []string, contextHeader string) error {
	if e == nil || e.bus == nil {
		return nil
	}
	evID := fmt.Sprintf("%s-%s-%s", source, eventType, strings.Join(targets, "-"))
	payload := pubsub.ExternalEvent{
		EventID:       evID,
		Source:        source,
		EventType:     eventType,
		Targets:       targets,
		ContextHeader: contextHeader,
		OccurredAt:    time.Now().UTC(),
	}
	subj := fmt.Sprintf("aerial.events.%s.%s", source, eventType)
	return e.bus.Publish(ctx, subj, evID, payload)
}

// ResolveCIFailureDetailsChecked extracts failing logs or RoboRev findings for a PR check,
// returning a retryable error when a GitHub API call fails with a transport error or retryable HTTP status.
func (e *Executor) ResolveCIFailureDetailsChecked(ctx context.Context, repo string, prNumber int, checkName, headSHA, checkURL, details string) (string, error) {
	return e.ciClient().ResolveCIFailureDetailsChecked(ctx, repo, prNumber, checkName, headSHA, checkURL, details)
}

// ResolveCIFailureChecked resolves CI failure details and failed checks across all jobs in a workflow run.
func (e *Executor) ResolveCIFailureChecked(ctx context.Context, repo string, prNumber int, checkName, headSHA, checkURL, details string) (CIFailureResolution, error) {
	return e.ciClient().ResolveCIFailureChecked(ctx, repo, prNumber, checkName, headSHA, checkURL, details)
}
