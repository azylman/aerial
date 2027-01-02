package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/deploygate"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

const errDomain = "vanadis-restate.build"

const (
	labelCreate                    = "Create"
	labelUpdateBuild               = "UpdateBuild"
	labelSinkWidget                = "SinkWidget"
	labelCancel                    = "Cancel"
	labelAppendChunks              = "AppendChunks"
	labelUpdateChunk               = "UpdateChunk"
	labelRemoveChunk               = "RemoveChunk"
	labelFailChunk                 = "FailChunk"
	labelSteerChunk                = "SteerChunk"
	labelAttachPR                  = "AttachPR"
	labelOnPREvent                 = "OnPREvent"
	labelOnDispatchOutcome         = "OnDispatchOutcome"
	labelReconcileBuild            = "reconcile-build"
	labelMutateBuild               = "mutate-build"
	labelReconcileInitial          = "reconcile-initial"
	labelReconcileAfterAppend      = "reconcile-after-append"
	labelReconcileAfterUpdateChunk = "reconcile-after-update-chunk"
	labelReconcileAfterRemoveChunk = "reconcile-after-remove-chunk"
	labelReconcileAfterAttachPR    = "reconcile-after-attach-pr"
	labelReconcileAfterPREvent     = "reconcile-after-pr-event"
	labelReconcileAfterDispatch    = "reconcile-after-dispatch-outcome"
	labelReconcileAfterNoPRFail    = "reconcile-after-nopr-fail"
	labelReconcileAfterFailChunk   = "reconcile-after-fail-chunk"
	LabelRoutePREvent              = "RoutePREvent"
	LabelRouteDispatchOutcome      = "RouteDispatchOutcome"
	LabelRouteAttachPR             = "RouteAttachPR"
	LabelRouteFailChunk            = "RouteFailChunk"
)

var reconcileErrorHandlerLabels = []string{
	labelCreate,
	labelUpdateBuild,
	labelSinkWidget,
	labelCancel,
	labelAppendChunks,
	labelUpdateChunk,
	labelRemoveChunk,
	labelFailChunk,
	labelSteerChunk,
	labelAttachPR,
	labelOnPREvent,
	labelOnDispatchOutcome,
	labelReconcileBuild,
	labelMutateBuild,
	labelReconcileInitial,
	labelReconcileAfterAppend,
	labelReconcileAfterUpdateChunk,
	labelReconcileAfterRemoveChunk,
	labelReconcileAfterAttachPR,
	labelReconcileAfterPREvent,
	labelReconcileAfterDispatch,
	labelReconcileAfterNoPRFail,
	labelReconcileAfterFailChunk,
	LabelRoutePREvent,
	LabelRouteDispatchOutcome,
	LabelRouteAttachPR,
	LabelRouteFailChunk,
}

var reconcileErrorsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "vanadis_restate_reconcile_errors_total",
		Help: "Total number of Vanadis Restate handler and reconcile transition errors.",
	},
	[]string{"handler"},
)

var clientErrorsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "vanadis_restate_client_errors_total",
		Help: "Total number of Vanadis Restate terminal 4xx client and validation errors.",
	},
	[]string{"handler"},
)

func init() {
	if err := prometheus.Register(reconcileErrorsTotal); err != nil {
		if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); !ok {
			panic(fmt.Sprintf("failed to register vanadis_restate_reconcile_errors_total: %v", err))
		}
	}
	if err := prometheus.Register(clientErrorsTotal); err != nil {
		if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); !ok {
			panic(fmt.Sprintf("failed to register vanadis_restate_client_errors_total: %v", err))
		}
	}
	for _, h := range reconcileErrorHandlerLabels {
		reconcileErrorsTotal.WithLabelValues(h).Add(0)
		clientErrorsTotal.WithLabelValues(h).Add(0)
	}
}

func isClientReconcileError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, store.ErrInvalidBuildInput) ||
		errors.Is(err, store.ErrBuildNotFound) ||
		errors.Is(err, ErrChunkNotFound) ||
		errors.Is(err, store.ErrBuildConflict) {
		return true
	}
	if termErr, ok := errors.AsType[restate.TerminalError](err); ok {
		code := int(termErr.Code())
		return code >= http.StatusBadRequest && code < http.StatusInternalServerError
	}
	return false
}

func RecordReconcileError(handler string, err error) {
	if err == nil {
		return
	}
	if isClientReconcileError(err) {
		clientErrorsTotal.WithLabelValues(handler).Inc()
		return
	}
	reconcileErrorsTotal.WithLabelValues(handler).Inc()
}

func RunJournaled[T any](ctx restate.Context, handlerLabel, stepName string, fn func(restate.RunContext) (T, error)) (T, error) {
	return restate.Run(ctx, func(rc restate.RunContext) (T, error) {
		out, err := runInSpan(rc, spanPrefix+handlerLabel+"/"+stepName, fn)
		if err != nil {
			RecordReconcileError(handlerLabel, err)
		}
		return out, ToTerminalErr(err)
	}, restate.WithName(stepName))
}

const (
	statusCompleted     = "completed"
	statusFailed        = "failed"
	statusCancelled     = "cancelled"
	statusNotFound      = "not_found"
	statusCrashed       = "crashed"
	statusTimeout       = "timeout"
	mutationChunkFailed = "chunk_failed"
)

// ReconcileBuildRequest is the input payload for the Restate Build Virtual Object.
type ReconcileBuildRequest struct {
	Reason string `json:"reason,omitempty"`
}

// ReconcileBuildResult is the output of the Restate Build Virtual Object.
type ReconcileBuildResult struct {
	BuildID        string   `json:"build_id"`
	Status         string   `json:"status"`
	LaunchedChunks []string `json:"launched_chunks,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// CancelBuildRequest represents a cancel request payload.
type CancelBuildRequest struct {
	Reason string `json:"reason,omitempty"`
}

// RemoveChunkRequest represents a request to remove a chunk from a build.
type RemoveChunkRequest struct {
	ChunkRef string `json:"chunk_ref"`
}

// BuildMutationRequest represents a typed mutation payload targeting BuildObject.
type BuildMutationRequest struct {
	Revision     string                 `json:"revision,omitempty"`
	Generation   int                    `json:"generation,omitempty"`
	DispatchID   string                 `json:"dispatch_id,omitempty"`
	RolloutState *prwire.PRRolloutState `json:"rollout_state,omitempty"`
	Action       string                 `json:"action"`
	ChunkID      string                 `json:"chunk_id,omitempty"`
	Reason       string                 `json:"reason,omitempty"`
}

type reconcileStepOutput = deploygate.StepOutput

type objectRuntime interface {
	Key() string
	GetLaunched() (map[string]bool, error)
	SetLaunched(launched map[string]bool)
	GetState() (*model.BuildObjectState, error)
	SetState(state model.BuildObjectState)
	ClearState()
	ScheduleReconcile()
	ScheduleReconcileAfter(delay time.Duration, reason string)
	SendCrossBuildDeploySuccess(service, buildID, chunkID string)
	SendPRCheckRerun(repo string, prNumber int)
	RunReconcileStep(name string, fn func(ctx context.Context) (reconcileStepOutput, error)) (reconcileStepOutput, error)
}

type restateObjectRuntime struct {
	ctx          restate.ObjectContext
	buildService string
}

func (r restateObjectRuntime) serviceName() string {
	if strings.TrimSpace(r.buildService) == "" {
		return buildplan.BuildServiceName()
	}
	return r.buildService
}

func (r restateObjectRuntime) Key() string {
	return restate.Key(r.ctx)
}

func (r restateObjectRuntime) GetLaunched() (map[string]bool, error) {
	return restate.Get[map[string]bool](r.ctx, "launched")
}

func (r restateObjectRuntime) SetLaunched(launched map[string]bool) {
	if launched == nil {
		launched = make(map[string]bool)
	}
	restate.Set(r.ctx, "launched", launched)
}

func (r restateObjectRuntime) GetState() (*model.BuildObjectState, error) {
	return restate.Get[*model.BuildObjectState](r.ctx, "state")
}

func (r restateObjectRuntime) SetState(state model.BuildObjectState) {
	compacted := compactStateForStorage(state)
	restate.Set(r.ctx, "state", &compacted)
}

func (r restateObjectRuntime) ClearState() {
	restate.ClearAll(r.ctx)
}

func (r restateObjectRuntime) RunReconcileStep(name string, fn func(ctx context.Context) (reconcileStepOutput, error)) (reconcileStepOutput, error) {
	return restate.Run(r.ctx, func(rc restate.RunContext) (reconcileStepOutput, error) {
		return runInSpan(rc, spanPrefix+"reconcile/"+name, func(trc restate.RunContext) (reconcileStepOutput, error) {
			return fn(trc)
		})
	}, restate.WithName(name))
}

// A delayed self-send releases the exclusive invocation between active-dispatch
// probes, allowing completion and cancellation handlers to acquire the object.
func (r restateObjectRuntime) ScheduleReconcile() {
	r.ScheduleReconcileAfter(time.Second, "active dispatch recovery")
}

// ScheduleReconcileAfter sends a delayed Reconcile request to release the
// exclusive invocation until a transient gate (such as the global worker cap) clears.
func (r restateObjectRuntime) ScheduleReconcileAfter(delay time.Duration, reason string) {
	if delay < 0 {
		delay = 0
	}
	_ = restate.ObjectSend(r.ctx, r.serviceName(), restate.Key(r.ctx), "Reconcile").Send(ReconcileBuildRequest{Reason: reason}, restate.WithDelay(delay))
}

// SendCrossBuildDeploySuccess sends a one-way Mutate(chunk_deploy_success) to another build's Build object.
func (r restateObjectRuntime) SendCrossBuildDeploySuccess(service, buildID, chunkID string) {
	_ = restate.ObjectSend(r.ctx, service, buildID, "Mutate").Send(BuildMutationRequest{Action: mutationChunkDeploySuccess, ChunkID: chunkID})
}

// SendPRCheckRerun sends a one-way HandleCheckRerunRequested to PRObject so
// subsequent same-SHA ci_failed facts rotate their effect key after a manual
// PR chunk retry.
func (r restateObjectRuntime) SendPRCheckRerun(repo string, prNumber int) {
	_ = restate.ObjectSend(r.ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(repo, prNumber), prwire.PRHandlerCheckRerunRequested).
		Send(prwire.PREvent{Repo: repo, PRNumber: prNumber})
}

// BuildObject implements the Restate-authoritative Virtual Object for multi-chunk builds.
type BuildObject struct {
	store                    store.VanadisStore
	executor                 *executor.Executor
	runtimeFactory           func(restate.ObjectContext) objectRuntime
	agentName                string
	MaxActiveChunksFn        func() int
	MaxGlobalActiveWorkersFn func() int
}

// NewBuildObject creates a new BuildObject.
// vanadisURL and httpClient are retained for signature compatibility.
func NewBuildObject(_ string, _ *http.Client, runtimeFactory ...func(restate.ObjectContext) objectRuntime) *BuildObject {
	var rf func(restate.ObjectContext) objectRuntime
	if len(runtimeFactory) > 0 {
		rf = runtimeFactory[0]
	}
	return &BuildObject{
		runtimeFactory: rf,
	}
}

// NewBuildObjectWithAgent creates a BuildObject with an agent-scoped Restate service name.
func NewBuildObjectWithAgent(vanadisURL, agentName string, httpClient *http.Client, runtimeFactory ...func(restate.ObjectContext) objectRuntime) *BuildObject {
	b := NewBuildObject(vanadisURL, httpClient, runtimeFactory...)
	b.agentName = strings.TrimSpace(agentName)
	return b
}

// WithAuthority wires the PostgreSQL store and side-effect executor into BuildObject.
func (b *BuildObject) WithAuthority(st store.VanadisStore, exec *executor.Executor) *BuildObject {
	if pg, ok := st.(*store.Store); ok && pg == nil {
		st = nil
	}
	b.store = st
	b.executor = exec
	return b
}

// ServiceName returns the canonical Restate service name for this Virtual Object.
func (*BuildObject) ServiceName() string {
	return buildplan.BuildServiceName()
}

func (b *BuildObject) notifyTransitionError(ctx context.Context, buildID, stepName string, priorState *model.BuildObjectState, transErr error) error {
	if b.executor == nil {
		return nil
	}
	var build *model.VanadisBuild
	var chunks []model.VanadisChunk
	if b.store != nil {
		if bld, chks, err := b.store.GetBuild(ctx, buildID); err == nil && bld != nil {
			build = bld
			chunks = chks
		}
	}
	if build == nil && priorState != nil && strings.TrimSpace(priorState.Build.ID) != "" {
		build = &priorState.Build
		chunks = priorState.Chunks
	}
	if build == nil || strings.TrimSpace(build.ID) == "" || build.Quiet {
		return nil
	}
	if _, err := b.executor.SyncBuildWidget(ctx, b.store, *build, chunks, fmt.Sprintf("⚠️ Reconcile backing off (%s): %v", stepName, transErr)); err != nil {
		slog.ErrorContext(ctx, "[vanadis-restate] sync widget error on transition failure", "error", err)
		return err
	}
	return nil
}

func (b *BuildObject) getRuntime(ctx restate.ObjectContext) objectRuntime {
	if b != nil && b.runtimeFactory != nil {
		return b.runtimeFactory(ctx)
	}
	return restateObjectRuntime{ctx: ctx, buildService: buildplan.BuildServiceName()}
}

func ToTerminalErr(err error) error {
	if err == nil {
		return nil
	}
	if term, ok := errors.AsType[restate.TerminalError](err); ok {
		return term
	}
	switch {
	case errors.Is(err, store.ErrInvalidBuildInput):
		return restate.ToTerminalError(err, restate.WithErrorCode(400))
	case errors.Is(err, store.ErrBuildNotFound) || errors.Is(err, ErrChunkNotFound):
		return restate.ToTerminalError(err, restate.WithErrorCode(404))
	case errors.Is(err, store.ErrBuildConflict):
		return restate.ToTerminalError(err, restate.WithErrorCode(409))
	default:
		return err
	}
}

func planInputsToChunks(buildID string, inputs []store.CreateChunkInput, now time.Time) []model.VanadisChunk {
	chunks := make([]model.VanadisChunk, len(inputs))
	for i, in := range inputs {
		cid := buildplan.ScopeChunkID(buildID, in.ID, i)
		mode := strings.TrimSpace(in.Mode)
		if mode == "" {
			mode = "pr"
		}
		chunks[i] = model.VanadisChunk{
			ID:                 cid,
			BuildID:            buildID,
			ChunkIndex:         i,
			Mode:               mode,
			Repo:               model.CleanRepoName(in.Repo),
			Title:              strings.TrimSpace(in.Title),
			Instructions:       strings.TrimSpace(in.Instructions),
			TargetFiles:        in.TargetFiles,
			TargetSymbols:      in.TargetSymbols,
			Effort:             in.Effort,
			AcceptanceCriteria: in.AcceptanceCriteria,
			Status:             "pending",
			DependsOn:          in.DependsOn,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
	}
	return chunks
}

func matchesExistingBuildThread(origThreadID string, existing model.VanadisBuild) bool {
	if origThreadID == strings.TrimSpace(existing.ThreadID) {
		return true
	}
	if orig := strings.TrimSpace(existing.OriginalThreadID); orig != "" && origThreadID == orig {
		return true
	}
	return false
}

func verifyExistingBuildReplay(existing *model.VanadisBuild, existingChunks []model.VanadisChunk, buildID, agent, origThreadID, title, objective string, req CreateBuildRequest, validatedChunks []model.VanadisChunk) error {
	if !matchesExistingBuildThread(origThreadID, *existing) {
		return oops.In(errDomain).With("build_id", buildID).Errorf("%w: build %q already exists with different thread_id", store.ErrBuildConflict, buildID)
	}
	candidate := model.VanadisBuild{
		ID: buildID, Agent: agent, ThreadID: existing.ThreadID, Tier: req.Tier,
		Title: title, Objective: objective, SharedContext: req.SharedContext, Quiet: req.Quiet,
	}
	if !store.SameBuildCreation(*existing, existingChunks, candidate, validatedChunks) {
		return oops.In(errDomain).With("build_id", buildID).Errorf("%w: build %q already exists with different creation data", store.ErrBuildConflict, buildID)
	}
	return nil
}

func (b *BuildObject) checkExistingStateReplay(ctx restate.ObjectContext, rt objectRuntime, buildID, agent, origThreadID, title, objective string, req CreateBuildRequest, validatedChunks []model.VanadisChunk) (model.VanadisBuild, bool, error) {
	st, gErr := rt.GetState()
	if gErr != nil {
		return model.VanadisBuild{}, false, gErr
	}
	if st == nil || strings.TrimSpace(st.Build.ID) == "" || b.store == nil {
		return model.VanadisBuild{}, false, nil
	}
	existing, err := RunJournaled(ctx, labelCreate, "verify-existing-build", func(rc restate.RunContext) (*model.VanadisBuild, error) {
		bld, existingChunks, gErr := b.store.GetBuild(rc, buildID)
		if gErr != nil {
			return nil, gErr
		}
		if vErr := verifyExistingBuildReplay(bld, existingChunks, buildID, agent, origThreadID, title, objective, req, validatedChunks); vErr != nil {
			return nil, vErr
		}
		return bld, nil
	})
	if err != nil {
		return model.VanadisBuild{}, false, err
	}
	if existing != nil {
		return *existing, true, nil
	}
	return st.Build, true, nil
}

type existingBuildLookup struct {
	Found bool               `json:"found"`
	Build model.VanadisBuild `json:"build,omitempty"`
}

func (b *BuildObject) lookupExistingBuildReplay(ctx restate.ObjectContext, buildID, agent, origThreadID, title, objective string, req CreateBuildRequest, validatedChunks []model.VanadisChunk) (model.VanadisBuild, bool, error) {
	if b.store == nil {
		return model.VanadisBuild{}, false, nil
	}
	res, err := RunJournaled(ctx, labelCreate, "lookup-existing-build", func(rc restate.RunContext) (existingBuildLookup, error) {
		existing, existingChunks, gErr := b.store.GetBuild(rc, buildID)
		if errors.Is(gErr, store.ErrBuildNotFound) {
			return existingBuildLookup{}, nil
		}
		if gErr != nil {
			return existingBuildLookup{}, gErr
		}
		if vErr := verifyExistingBuildReplay(existing, existingChunks, buildID, agent, origThreadID, title, objective, req, validatedChunks); vErr != nil {
			return existingBuildLookup{}, vErr
		}
		return existingBuildLookup{Found: true, Build: *existing}, nil
	})
	if err != nil {
		return model.VanadisBuild{}, false, err
	}
	return res.Build, res.Found, nil
}

func (b *BuildObject) resolveCreateThreadID(ctx restate.ObjectContext, agent, threadID, title string, quiet bool) (string, error) {
	if quiet || b.executor == nil {
		return threadID, nil
	}
	resolved, rErr := RunJournaled(ctx, labelCreate, "resolve-build-thread", func(rc restate.RunContext) (string, error) {
		return b.executor.ResolveBuildThread(rc, agent, threadID, title)
	})
	if rErr != nil {
		return "", rErr
	}
	if cleanResolved := strings.TrimSpace(resolved); cleanResolved != "" {
		return cleanResolved, nil
	}
	return threadID, nil
}

func (b *BuildObject) claimCreateChecklistHandoff(ctx restate.ObjectContext, agentName, resolvedThreadID, origThreadID, buildID string, req *CreateBuildRequest) bool {
	if req == nil || req.Quiet || resolvedThreadID != origThreadID || strings.TrimSpace(req.StatusMessageID) != "" {
		return false
	}
	handoff := b.claimChecklistHandoff(ctx, labelCreate, agentName, resolvedThreadID, buildID)
	return applyClaimedChecklistHandoff(handoff, resolvedThreadID, &req.StatusMessageID, &req.CardKey, &req.PrepSteps, &req.StartedAt)
}

func (b *BuildObject) claimChecklistHandoff(ctx restate.ObjectContext, handlerLabel, agentName, threadID, buildID string) cardwire.ClaimChecklistHandoffResponse {
	if b == nil || b.executor == nil || b.executor.EriClient == nil {
		return cardwire.ClaimChecklistHandoffResponse{}
	}
	cleanThreadID := strings.TrimSpace(threadID)
	cleanBuildID := strings.TrimSpace(buildID)
	if cleanThreadID == "" || cleanBuildID == "" {
		return cardwire.ClaimChecklistHandoffResponse{}
	}
	resp, err := RunJournaled(ctx, handlerLabel, "claim-checklist-handoff", func(rc restate.RunContext) (cardwire.ClaimChecklistHandoffResponse, error) {
		claimCtx := ericlient.WithAgent(rc, store.NormalizeRunnerAgent(agentName))
		claimed, cErr := b.executor.EriClient.ClaimChecklistHandoff(claimCtx, cleanThreadID, cleanBuildID)
		if cErr != nil {
			slog.WarnContext(rc, "[vanadis-restate] claim checklist handoff warning", "thread_id", cleanThreadID, "build_id", cleanBuildID, "error", cErr)
			return cardwire.ClaimChecklistHandoffResponse{}, nil
		}
		return claimed, nil
	})
	if err != nil {
		slog.WarnContext(ctx, "[vanadis-restate] claim checklist handoff journal warning", "thread_id", cleanThreadID, "build_id", cleanBuildID, "error", err)
		return cardwire.ClaimChecklistHandoffResponse{}
	}
	return resp
}

func claimedPrepSteps(resp cardwire.ClaimChecklistHandoffResponse) []progresscard.Step {
	if len(resp.Steps) > 0 {
		steps := slices.Clone(resp.Steps)
		for i := range steps {
			// Handed-off prep steps are frozen once the build card takes over, so any
			// still-running or pending turn steps become done while preserving
			// timestamps on steps that already completed during the turn.
			steps[i].Stage = progresscard.StageDone
		}
		return steps
	}
	if len(resp.Items) == 0 {
		return nil
	}
	converted := make([]progresscard.Step, 0, len(resp.Items))
	for _, item := range resp.Items {
		if label := strings.TrimSpace(item); label != "" {
			converted = append(converted, progresscard.Step{
				Stage: progresscard.StageDone,
				Label: label,
			})
		}
	}
	return converted
}

func applyClaimedChecklistHandoff(resp cardwire.ClaimChecklistHandoffResponse, targetThread string, statusMessageID *string, cardKey *string, prepSteps *[]progresscard.Step, startedAt *time.Time) bool {
	trimmedMsgID := strings.TrimSpace(resp.MessageID)
	trimmedChannelID := strings.TrimSpace(resp.ChannelID)
	if !resp.Claimed || !discordutil.IsSnowflake(trimmedMsgID) {
		return false
	}
	if trimmedChannelID != "" && trimmedChannelID != targetThread {
		return false
	}
	*statusMessageID = trimmedMsgID
	if cardKey != nil && strings.TrimSpace(*cardKey) == "" {
		if key := strings.TrimSpace(resp.CardKey); key != "" {
			*cardKey = key
		}
	}
	if len(*prepSteps) == 0 {
		if steps := claimedPrepSteps(resp); len(steps) > 0 {
			*prepSteps = steps
		}
	}
	if !resp.StartedAt.IsZero() && startedAt.IsZero() {
		*startedAt = resp.StartedAt
	}
	return true
}

// Create handles initial build and DAG initialization.
func (b *BuildObject) Create(ctx restate.ObjectContext, req CreateBuildRequest) (model.VanadisBuild, error) {
	buildID := strings.TrimSpace(restate.Key(ctx))
	if buildID == "" {
		buildID = strings.TrimSpace(req.ID)
	}
	if buildID == "" {
		err := oops.In(errDomain).Errorf("%w: build id cannot be empty", store.ErrInvalidBuildInput)
		RecordReconcileError(labelCreate, err)
		return model.VanadisBuild{}, restate.ToTerminalError(err, restate.WithErrorCode(400))
	}
	threadID := strings.TrimSpace(req.ThreadID)
	objective := strings.TrimSpace(req.Objective)
	if threadID == "" || objective == "" {
		err := oops.In(errDomain).Errorf("%w: thread_id and objective cannot be empty", store.ErrInvalidBuildInput)
		RecordReconcileError(labelCreate, err)
		return model.VanadisBuild{}, restate.ToTerminalError(err, restate.WithErrorCode(400))
	}

	now, err := RunJournaled(ctx, labelCreate, "create-build-clock", func(rc restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	})
	if err != nil {
		return model.VanadisBuild{}, ToTerminalErr(err)
	}
	chunks := planInputsToChunks(buildID, req.Chunks, now)
	if verr := buildplan.ValidateCreateBuildInputs(buildID, threadID, objective, chunks); verr != nil {
		RecordReconcileError(labelCreate, verr)
		return model.VanadisBuild{}, ToTerminalErr(verr)
	}
	validatedChunks, err := buildplan.NormalizeAndValidateBuildDAG(chunks)
	if err != nil {
		RecordReconcileError(labelCreate, err)
		return model.VanadisBuild{}, ToTerminalErr(err)
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = objective
	}
	agent := strings.TrimSpace(req.Agent)
	if agent == "" {
		agent = "aerial"
	} else {
		agent = store.NormalizeRunnerAgent(agent)
	}
	origThreadID := threadID
	rt := b.getRuntime(ctx)
	if existing, found, err := b.checkExistingStateReplay(ctx, rt, buildID, agent, origThreadID, title, objective, req, validatedChunks); err != nil {
		return model.VanadisBuild{}, ToTerminalErr(err)
	} else if found {
		return existing, nil
	}
	if existing, found, err := b.lookupExistingBuildReplay(ctx, buildID, agent, origThreadID, title, objective, req, validatedChunks); err != nil {
		return model.VanadisBuild{}, ToTerminalErr(err)
	} else if found {
		return existing, nil
	}
	resolvedThreadID, rErr := b.resolveCreateThreadID(ctx, agent, threadID, title, req.Quiet)
	if rErr != nil {
		return model.VanadisBuild{}, ToTerminalErr(rErr)
	}
	build := buildNewVanadisBuild(buildID, agent, resolvedThreadID, origThreadID, title, objective, req, now)
	if err := b.createBuildInPostgres(ctx, build, validatedChunks); err != nil {
		return model.VanadisBuild{}, ToTerminalErr(err)
	}

	if b.claimCreateChecklistHandoff(ctx, agent, resolvedThreadID, origThreadID, buildID, &req) {
		build = buildNewVanadisBuild(buildID, agent, resolvedThreadID, origThreadID, title, objective, req, now)
		b.persistCreateChecklistHandoff(ctx, build)
	}

	b.syncCreateBuildWidget(ctx, build, validatedChunks)

	rt.SetState(model.BuildObjectState{Build: build, Chunks: validatedChunks})
	rt.SetLaunched(make(map[string]bool))
	if _, tErr := b.executeObjectTransition(rt, labelReconcileInitial, nil); tErr != nil {
		return model.VanadisBuild{}, ToTerminalErr(tErr)
	}
	return build, nil
}

func (b *BuildObject) createBuildInPostgres(ctx restate.ObjectContext, build model.VanadisBuild, chunks []model.VanadisChunk) error {
	if b.store == nil {
		return nil
	}
	_, err := RunJournaled(ctx, labelCreate, "create-build-postgres", func(rc restate.RunContext) (bool, error) {
		if cErr := b.store.CreateBuild(rc, build, chunks); cErr != nil {
			return false, cErr
		}
		return true, nil
	})
	return err
}

func (b *BuildObject) persistCreateChecklistHandoff(ctx restate.ObjectContext, build model.VanadisBuild) {
	if b.store == nil {
		return
	}
	_, err := RunJournaled(ctx, labelCreate, "persist-checklist-handoff", func(rc restate.RunContext) (bool, error) {
		if hErr := b.store.ApplyChecklistHandoff(rc, build.ID, build.StatusMessageID, build.CardKey, build.PrepSteps, build.CreatedAt); hErr != nil {
			return false, hErr
		}
		return true, nil
	})
	if err != nil {
		slog.WarnContext(ctx, "[vanadis-restate] persist checklist handoff warning", "build_id", build.ID, "error", err)
	}
}

func (b *BuildObject) syncCreateBuildWidget(ctx restate.ObjectContext, build model.VanadisBuild, chunks []model.VanadisChunk) {
	if b.executor == nil || build.Quiet {
		return
	}
	_, err := RunJournaled(ctx, labelCreate, "sync-build-widget", func(rc restate.RunContext) (bool, error) {
		if _, sErr := b.executor.SyncBuildWidget(rc, b.store, build, chunks, ""); sErr != nil {
			slog.WarnContext(rc, "[vanadis-restate] sync widget warning", "error", sErr)
		}
		return true, nil
	})
	if err != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync widget journal warning", "build_id", build.ID, "error", err)
	}
}

func buildNewVanadisBuild(buildID, agent, threadID, origThreadID, title, objective string, req CreateBuildRequest, now time.Time) model.VanadisBuild {
	createdAt := now
	if !req.StartedAt.IsZero() && !req.StartedAt.After(now) {
		createdAt = req.StartedAt.UTC()
	}
	statusMessageID := ""
	cardKey := ""
	if threadID == origThreadID {
		if trimmedID := strings.TrimSpace(req.StatusMessageID); discordutil.IsSnowflake(trimmedID) {
			statusMessageID = trimmedID
		}
		cardKey = strings.TrimSpace(req.CardKey)
	}
	if cardKey == "" {
		cardKey = "build:" + buildID
	}
	return model.VanadisBuild{
		ID:               buildID,
		Agent:            agent,
		ThreadID:         threadID,
		OriginalThreadID: origThreadID,
		Tier:             req.Tier,
		Title:            title,
		Objective:        objective,
		SharedContext:    req.SharedContext,
		Status:           statusRunning,
		StatusMessageID:  statusMessageID,
		CardKey:          cardKey,
		PrepSteps:        buildplan.SanitizePrepSteps(req.PrepSteps),
		Quiet:            req.Quiet,
		CreatedAt:        createdAt,
		UpdatedAt:        now,
	}
}

type updateBuildOutput struct {
	Build        model.VanadisBuild `json:"build"`
	WidgetSynced bool               `json:"widget_synced"`
}

// UpdateBuild mutates build metadata and updates state.
func (b *BuildObject) UpdateBuild(ctx restate.ObjectContext, req store.UpdateBuildRequest) (model.VanadisBuild, error) {
	buildID := restate.Key(ctx)
	if b.store == nil {
		return model.VanadisBuild{ID: buildID, Title: req.Title, Objective: req.Objective}, nil
	}
	res, err := RunJournaled(ctx, labelUpdateBuild, "update-build-postgres", func(rc restate.RunContext) (updateBuildOutput, error) {
		updated, err := b.store.UpdateBuild(rc, buildID, req)
		if err != nil {
			return updateBuildOutput{}, err
		}
		widgetSynced := true
		if b.executor != nil {
			_, chunks, gErr := b.store.GetBuild(rc, buildID)
			if gErr != nil {
				widgetSynced = false
			} else if _, sErr := b.executor.SyncBuildWidget(rc, b.store, *updated, chunks, "Build updated: "+updated.Title); sErr != nil {
				slog.WarnContext(rc, "[vanadis-restate] sync widget warning", "error", sErr)
				widgetSynced = false
			}
		}
		return updateBuildOutput{Build: *updated, WidgetSynced: widgetSynced}, nil
	})
	if err != nil {
		return model.VanadisBuild{}, ToTerminalErr(err)
	}
	rt := b.getRuntime(ctx)
	if st, gErr := rt.GetState(); gErr == nil && st != nil {
		st.Build = res.Build
		st.WidgetSynced = res.WidgetSynced
		rt.SetState(*st)
	}
	return res.Build, nil
}

// SinkWidget force-sinks the build's Discord status card to the bottom of its thread.
func (b *BuildObject) SinkWidget(ctx restate.ObjectContext, _ struct{}) (SinkWidgetResponse, error) {
	buildID := restate.Key(ctx)
	if b == nil || b.store == nil {
		err := oops.In(errDomain).With("build_id", buildID).Errorf("%w: build %s not found", store.ErrBuildNotFound, buildID)
		RecordReconcileError(labelSinkWidget, err)
		return SinkWidgetResponse{}, restate.ToTerminalError(err, restate.WithErrorCode(http.StatusNotFound))
	}
	res, err := RunJournaled(ctx, labelSinkWidget, "sink-widget", func(rc restate.RunContext) (SinkWidgetResponse, error) {
		bld, chunks, err := b.store.GetBuild(rc, buildID)
		if err != nil {
			return SinkWidgetResponse{}, err
		}
		if bld == nil {
			return SinkWidgetResponse{}, store.ErrBuildNotFound
		}
		if b.executor == nil {
			return SinkWidgetResponse{BuildID: buildID, MessageID: bld.StatusMessageID, Sunk: false}, nil
		}
		sinkCtx := context.Context(rc)
		if strings.TrimSpace(bld.Agent) != "" {
			sinkCtx = ericlient.WithAgent(rc, bld.Agent)
		}
		msgID, sErr := b.executor.ForceSinkBuildWidget(sinkCtx, b.store, *bld, chunks)
		if sErr != nil {
			return SinkWidgetResponse{}, restate.ToTerminalError(sErr, restate.WithErrorCode(http.StatusBadGateway))
		}
		return SinkWidgetResponse{BuildID: buildID, MessageID: msgID, Sunk: true}, nil
	})
	if err != nil {
		return SinkWidgetResponse{}, ToTerminalErr(err)
	}
	return res, nil
}

// Cancel cancels the active build and clears Restate state.
func (b *BuildObject) Cancel(ctx restate.ObjectContext, req CancelBuildRequest) (model.VanadisBuild, error) {
	buildID := restate.Key(ctx)
	rt := b.getRuntime(ctx)

	if b.store == nil {
		rt.ClearState()
		return model.VanadisBuild{ID: buildID, Status: statusCancelled}, nil
	}

	res, err := RunJournaled(ctx, labelCancel, "cancel-build-postgres", func(rc restate.RunContext) (model.VanadisBuild, error) {
		bld, chunks, err := b.store.GetBuild(rc, buildID)
		if err != nil {
			return model.VanadisBuild{}, err
		}
		if bld.Status == statusCompleted || bld.Status == statusCancelled {
			return *bld, oops.In(errDomain).Errorf("%w: cannot cancel terminal build %s", store.ErrBuildConflict, bld.Status)
		}
		if err := b.store.UpdateBuildStatus(rc, buildID, statusCancelled); err != nil {
			return model.VanadisBuild{}, err
		}
		bld.Status = statusCancelled
		if b.executor != nil {
			var cancelCtx context.Context = rc
			if bld != nil && strings.TrimSpace(bld.Agent) != "" {
				cancelCtx = ericlient.WithAgent(rc, bld.Agent)
			}
			for _, c := range chunks {
				if cErr := b.executor.CancelChunkDispatch(cancelCtx, c.ID); cErr != nil {
					slog.WarnContext(cancelCtx, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", c.ID, "error", cErr)
				}
			}
			if _, sErr := b.executor.SyncBuildWidget(cancelCtx, b.store, *bld, chunks, "Build cancelled"); sErr != nil {
				slog.WarnContext(cancelCtx, "[vanadis-restate] sync widget warning", "error", sErr)
			}
			if pErr := b.executor.PublishExternalEvent(cancelCtx, "vanadis_build", "cancelled", []string{buildID}, req.Reason); pErr != nil {
				slog.WarnContext(cancelCtx, "[vanadis-restate] publish event warning", "error", pErr)
			}
		}
		return *bld, nil
	})
	if err != nil {
		return model.VanadisBuild{}, ToTerminalErr(err)
	}
	rt.ClearState()
	return res, nil
}

// AppendChunks appends chunks to a running build and advances the DAG.
func (b *BuildObject) AppendChunks(ctx restate.ObjectContext, req AppendChunksRequest) ([]model.VanadisChunk, error) {
	if len(req.Chunks) == 0 {
		err := oops.In(errDomain).Errorf("%w: chunks cannot be empty", store.ErrInvalidBuildInput)
		RecordReconcileError(labelAppendChunks, err)
		return nil, restate.ToTerminalError(err, restate.WithErrorCode(http.StatusBadRequest))
	}
	if b.store == nil {
		return nil, nil
	}
	return b.executeChunkAppend(ctx, restate.Key(ctx), req.Chunks)
}

func (b *BuildObject) executeChunkAppend(ctx restate.ObjectContext, buildID string, chunks []store.CreateChunkInput) ([]model.VanadisChunk, error) {
	appended, err := RunJournaled(ctx, labelAppendChunks, "append-chunks-postgres", func(rc restate.RunContext) ([]model.VanadisChunk, error) {
		return b.store.AppendChunks(rc, buildID, chunks)
	})
	if err != nil {
		return nil, ToTerminalErr(err)
	}
	if _, tErr := b.executeObjectTransition(b.getRuntime(ctx), labelReconcileAfterAppend, nil); tErr != nil {
		return nil, ToTerminalErr(tErr)
	}
	return appended, nil
}

// UpdateChunk modifies a pending chunk and revalidates dependencies.
func (b *BuildObject) UpdateChunk(ctx restate.ObjectContext, req store.UpdateChunkRequest) (model.VanadisChunk, error) {
	buildID := restate.Key(ctx)
	chunkRef := strings.TrimSpace(req.ChunkRef)
	if chunkRef == "" {
		err := oops.In(errDomain).Errorf("%w: chunk_ref cannot be empty", store.ErrInvalidBuildInput)
		RecordReconcileError(labelUpdateChunk, err)
		return model.VanadisChunk{}, restate.ToTerminalError(err, restate.WithErrorCode(400))
	}
	if b.store == nil {
		return model.VanadisChunk{}, nil
	}
	updated, err := RunJournaled(ctx, labelUpdateChunk, "update-chunk-postgres", func(rc restate.RunContext) (model.VanadisChunk, error) {
		c, err := b.store.UpdateChunk(rc, buildID, chunkRef, req)
		if err != nil {
			return model.VanadisChunk{}, err
		}
		return *c, nil
	})
	if err != nil {
		return model.VanadisChunk{}, ToTerminalErr(err)
	}
	rt := b.getRuntime(ctx)
	if _, tErr := b.executeObjectTransition(rt, labelReconcileAfterUpdateChunk, nil); tErr != nil {
		return model.VanadisChunk{}, ToTerminalErr(tErr)
	}
	return updated, nil
}

// RemoveChunk removes an unstarted chunk from the build DAG.
func (b *BuildObject) RemoveChunk(ctx restate.ObjectContext, req RemoveChunkRequest) error {
	buildID := restate.Key(ctx)
	targetRef := strings.TrimSpace(req.ChunkRef)
	if targetRef == "" {
		err := oops.In(errDomain).Errorf("%w: chunk_ref cannot be empty", store.ErrInvalidBuildInput)
		RecordReconcileError(labelRemoveChunk, err)
		return restate.ToTerminalError(err, restate.WithErrorCode(400))
	}
	if b.store == nil {
		return nil
	}
	rt := b.getRuntime(ctx)
	return b.executeChunkRemoval(ctx, rt, buildID, targetRef)
}

func (b *BuildObject) executeChunkRemoval(ctx restate.ObjectContext, rt objectRuntime, buildID, targetRef string) error {
	_, err := RunJournaled(ctx, labelRemoveChunk, "remove-chunk-postgres", func(rc restate.RunContext) (bool, error) {
		removedChunk, _, rErr := b.store.RemoveChunk(rc, buildID, targetRef)
		if rErr != nil {
			return false, rErr
		}
		if b.executor != nil && removedChunk != nil {
			var owner *model.VanadisBuild
			if bld, _, gErr := b.store.GetBuild(rc, buildID); gErr == nil {
				owner = bld
			}
			if cErr := b.executor.CancelChunkDispatch(withBuildOwner(rc, owner), removedChunk.ID); cErr != nil {
				slog.WarnContext(rc, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", removedChunk.ID, "error", cErr)
			}
		}
		return true, nil
	})
	if err != nil {
		return ToTerminalErr(err)
	}
	if _, tErr := b.executeObjectTransition(rt, labelReconcileAfterRemoveChunk, nil); tErr != nil {
		return ToTerminalErr(tErr)
	}
	return nil
}

func (b *BuildObject) notifyChunkFailure(rc restate.RunContext, bld model.VanadisBuild, chunkID, reason string) error {
	return b.flow().NotifyChunkFailure(rc, bld, chunkID, reason)
}

// FailChunk marks a chunk failed and records failure while preserving Restate state.
func (b *BuildObject) FailChunk(ctx restate.ObjectContext, req model.FailChunkRequest) (model.FailChunkResponse, error) {
	chunkID := strings.TrimSpace(req.ChunkID)
	reason := strings.TrimSpace(req.Reason)
	if chunkID == "" || reason == "" {
		err := oops.In(errDomain).Errorf("%w: chunk_id and reason required", store.ErrInvalidBuildInput)
		RecordReconcileError(labelFailChunk, err)
		return model.FailChunkResponse{}, restate.ToTerminalError(err, restate.WithErrorCode(400))
	}
	if b.store == nil {
		return model.FailChunkResponse{ChunkID: chunkID, Failed: true}, nil
	}

	res, err := RunJournaled(ctx, labelFailChunk, "fail-chunk-postgres", func(rc restate.RunContext) (model.FailChunkResponse, error) {
		if err := b.validateActionBuild(rc, restate.Key(ctx), chunkID); err != nil {
			return model.FailChunkResponse{}, err
		}
		bld, chk, failed, err := b.store.FailChunk(rc, chunkID, reason, req.DispatchID)
		if err != nil {
			return model.FailChunkResponse{}, err
		}
		resp := model.FailChunkResponse{
			Failed:      failed,
			BuildID:     chk.BuildID,
			ChunkID:     chk.ID,
			BuildStatus: bld.Status,
			ChunkStatus: chk.Status,
		}
		if bld != nil {
			resp.ThreadID = bld.ThreadID
			resp.Objective = bld.Objective
			resp.Quiet = bld.Quiet
			resp.Agent = bld.Agent
		}
		return resp, nil
	})
	if err != nil {
		return model.FailChunkResponse{}, ToTerminalErr(err)
	}
	if !res.Failed || res.BuildID == "" || res.ChunkStatus != statusFailed {
		return res, nil
	}
	if b.executor != nil {
		_, nErr := RunJournaled(ctx, labelFailChunk, "notify-chunk-failure", func(rc restate.RunContext) (bool, error) {
			bld := model.VanadisBuild{
				ID:        res.BuildID,
				ThreadID:  res.ThreadID,
				Objective: res.Objective,
				Quiet:     res.Quiet,
				Agent:     res.Agent,
			}
			if err := b.notifyChunkFailure(rc, bld, chunkID, reason); err != nil {
				return false, err
			}
			return true, nil
		})
		if nErr != nil {
			return model.FailChunkResponse{}, ToTerminalErr(nErr)
		}
	}
	// Reconcile owns the build status and the failure wake: the failed chunk
	// blocks only its dependents while every other ready chunk keeps launching.
	tRes, tErr := b.executeObjectTransition(b.getRuntime(ctx), labelReconcileAfterFailChunk, nil)
	if tErr != nil {
		return model.FailChunkResponse{}, ToTerminalErr(tErr)
	}
	if tRes.Status != "" {
		res.BuildStatus = tRes.Status
	}
	return res, nil
}

// AttachPR attaches a PR to a chunk or standalone build.
func (b *BuildObject) AttachPR(ctx restate.ObjectContext, req store.AttachChunkPRRequest) (model.AttachChunkPRResponse, error) {
	st := b.store
	if st == nil {
		return model.AttachChunkPRResponse{Status: "attached", BuildID: restate.Key(ctx), ChunkID: req.ChunkID}, nil
	}
	return b.executePRAttachment(ctx, req)
}

func (b *BuildObject) shouldClaimStandaloneHandoff(ctx restate.ObjectContext, req store.AttachChunkPRRequest, targetThread string) (bool, error) {
	if strings.TrimSpace(req.ChunkID) != "" || req.Quiet || strings.TrimSpace(req.StatusMessageID) != "" || targetThread == "" {
		return false, nil
	}
	if b.store == nil {
		return true, nil
	}
	matched, err := RunJournaled(ctx, labelAttachPR, "check-existing-pr", func(rc restate.RunContext) (bool, error) {
		return b.store.HasStandalonePR(rc, req.Repo, req.PRNumber)
	})
	if err != nil {
		return false, err
	}
	return !matched, nil
}

func (b *BuildObject) executePRAttachment(ctx restate.ObjectContext, req store.AttachChunkPRRequest) (model.AttachChunkPRResponse, error) {
	st := b.store
	targetThread := model.NormalizeDiscordThreadID(req.TargetID)
	shouldClaim, cErr := b.shouldClaimStandaloneHandoff(ctx, req, targetThread)
	if cErr != nil {
		return model.AttachChunkPRResponse{}, ToTerminalErr(cErr)
	}
	if shouldClaim {
		claimAgent := strings.TrimSpace(req.Agent)
		if claimAgent == "" {
			claimAgent = b.agentName
		}
		resolvedThreadID, rErr := b.resolveCreateThreadID(ctx, claimAgent, targetThread, req.Title, req.Quiet)
		if rErr != nil {
			return model.AttachChunkPRResponse{}, ToTerminalErr(rErr)
		}
		if resolvedThreadID != targetThread {
			req.TargetID = resolvedThreadID
		} else {
			handoff := b.claimChecklistHandoff(ctx, labelAttachPR, claimAgent, targetThread, restate.Key(ctx))
			applyClaimedChecklistHandoff(handoff, targetThread, &req.StatusMessageID, &req.CardKey, &req.PrepSteps, &req.StartedAt)
		}
	}
	attached, attachErr := RunJournaled(ctx, labelAttachPR, "attach-pr-postgres", func(rc restate.RunContext) (model.AttachChunkPRResponse, error) {
		bID, cID, thID, err := st.AttachChunkPR(rc, req)
		if err != nil {
			return model.AttachChunkPRResponse{}, ToTerminalErr(err)
		}
		if err := b.reconcileAttachedChunkState(rc, bID, cID, req.PRNumber); err != nil {
			return model.AttachChunkPRResponse{}, ToTerminalErr(err)
		}
		return model.AttachChunkPRResponse{
			Status:   "attached",
			BuildID:  bID,
			ChunkID:  cID,
			ThreadID: thID,
		}, nil
	})
	if attachErr != nil {
		return model.AttachChunkPRResponse{}, ToTerminalErr(attachErr)
	}

	runtime := b.getRuntime(ctx)
	if _, tErr := b.executeObjectTransition(runtime, labelReconcileAfterAttachPR, nil); tErr != nil {
		return model.AttachChunkPRResponse{}, ToTerminalErr(tErr)
	}
	return attached, nil
}

func (b *BuildObject) reconcileAttachedChunkState(ctx context.Context, buildID, chunkID string, prNumber int) error {
	st := b.store
	if st == nil {
		return nil
	}
	bld, chunks, err := st.GetBuild(ctx, buildID)
	if err != nil {
		if errors.Is(err, store.ErrBuildNotFound) {
			return nil
		}
		return err
	}
	idx := findChunkIndex(chunks, chunkID)
	if bld == nil || idx < 0 || chunks[idx].Mode != "pr" {
		return nil
	}
	chunk, rErr := b.reconcileLiveMergedPRState(ctx, chunks[idx], prNumber)
	if rErr != nil {
		return rErr
	}
	if b.executor != nil && chunk.Status == statusPROpened {
		if aErr := b.executor.EnsurePRBuildContext(ctx, *bld, chunks, chunk, prNumber); aErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] ensure pr build context warning", "chunk_id", chunk.ID, "pr_number", prNumber, "error", aErr)
		}
	}
	if chunk.Status == statusCompleted {
		b.notifyChunkCompleted(ctx, bld, chunkID)
		if sErr := b.completeSweptDeployments(ctx, bld, chunks, chunkID); sErr != nil {
			return sErr
		}
	}
	b.handlePostMergeActiveAttachment(ctx, bld, chunkID, chunk.Status)
	return nil
}

func (b *BuildObject) reconcileLiveMergedPRState(ctx context.Context, chunk model.VanadisChunk, prNumber int) (model.VanadisChunk, error) {
	if b.executor == nil || chunk.Status != statusPROpened {
		return chunk, nil
	}
	merged, headSHA, mergeSHA, mErr := b.executor.MergedPRState(ctx, chunk.Repo, prNumber)
	if mErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] check merged pr state warning", "chunk_id", chunk.ID, "pr_number", prNumber, "error", mErr)
		return chunk, nil
	}
	if !merged {
		return chunk, nil
	}
	if err := b.store.UpdatePRLifecycleStatus(ctx, chunk.ID, statusMerged); err != nil && !errors.Is(err, errPRTransitionSkipped) {
		return chunk, err
	}
	if headSHA != "" || mergeSHA != "" {
		if err := b.store.ResetPRCheckState(ctx, chunk.ID, headSHA, mergeSHA); err != nil && !errors.Is(err, errPRTransitionSkipped) {
			return chunk, err
		}
	}
	chunk.Status = statusMerged
	return chunk, nil
}

func (b *BuildObject) handlePostMergeActiveAttachment(ctx context.Context, bld *model.VanadisBuild, chunkID, status string) {
	if b.executor == nil {
		return
	}
	switch status {
	case statusMerged, statusSynced, statusDeploying:
		if cErr := b.executor.CancelChunkDispatch(withBuildOwner(ctx, bld), chunkID); cErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", chunkID, "error", cErr)
		}
		if pErr := b.executor.PublishExternalEvent(ctx, "vanadis_chunk", statusMerged, []string{chunkID}, ""); pErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] publish event warning", "error", pErr)
		}
	}
}
