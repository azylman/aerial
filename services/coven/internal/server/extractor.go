package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	actionAdd                = "ADD"
	actionDelete             = "DELETE"
	actionNoop               = "NOOP"
	actionUpdate             = "UPDATE"
	rejectEphemeralTelemetry = "ephemeral_telemetry"
)

// LLMClientFunc defines the interface function for sending prompts to an LLM.
type LLMClientFunc func(ctx context.Context, prompt string) (string, error)

// withLLMKey attaches an Idempotency-Key identity to ctx for the next LLM call.
func withLLMKey(ctx context.Context, key string) context.Context {
	return eriwire.WithLLMKey(ctx, key)
}

type dreamKeyAttemptKey struct{}

// withDreamKeyAttempt records the durable rate-limit retry ordinal for dream-cycle LLM calls.
func withDreamKeyAttempt(ctx context.Context, attempt int) context.Context {
	if attempt <= 0 {
		return ctx
	}
	return context.WithValue(ctx, dreamKeyAttemptKey{}, attempt)
}

func dreamKeyAttemptFrom(ctx context.Context) int {
	if ctx == nil {
		return 0
	}
	if v, ok := ctx.Value(dreamKeyAttemptKey{}).(int); ok {
		return v
	}
	return 0
}

func dreamLLMKey(base string, attempt int) string {
	if attempt > 0 {
		return fmt.Sprintf("%s:a%d", base, attempt+1)
	}
	return base
}

// hash16 returns the first 16 hex chars of sha256(s) for bounded key parts.
func hash16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

// ExtractedFactItem represents a structured fact extracted by the LLM.
type ExtractedFactItem struct {
	Action       string `json:"action,omitempty"`
	SupersedesID int64  `json:"supersedes_id,omitempty"`
	DeleteID     int64  `json:"delete_id,omitempty"`
	FactText     string `json:"fact_text"`
}

// UnmarshalJSON accepts either the canonical JSON object schema or a plain JSON string
// (defense-in-depth when an LLM returns a string array under "facts").
func (item *ExtractedFactItem) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return err
		}
		*item = ExtractedFactItem{FactText: strings.TrimSpace(text)}
		return nil
	}
	type extractedFactItemAlias ExtractedFactItem
	var alias extractedFactItemAlias
	if err := json.Unmarshal(trimmed, &alias); err != nil {
		return err
	}
	*item = ExtractedFactItem(alias)
	return nil
}

// ExtractedProceduralItem represents an extracted procedural candidate workflow or guardrail.
type ExtractedProceduralItem struct {
	Domain      string   `json:"domain,omitempty"`
	LoadedSkill string   `json:"loaded_skill,omitempty"`
	Trigger     string   `json:"trigger"`
	Steps       []string `json:"steps,omitempty"`
	Avoid       []string `json:"avoid,omitempty"`
}

// ExtractedEntityEdge represents a directed relationship edge from an extracted entity.
type ExtractedEntityEdge struct {
	TargetName string `json:"target_name"`
	Relation   string `json:"relation"`
	Notes      string `json:"notes,omitempty"`
}

// ExtractedEntityUpdate represents a durable entity/relationship update extracted during dreaming.
type ExtractedEntityUpdate struct {
	CanonicalName string                `json:"canonical_name"`
	Kind          string                `json:"kind,omitempty"`
	Summary       string                `json:"summary,omitempty"`
	Aliases       []string              `json:"aliases,omitempty"`
	Edges         []ExtractedEntityEdge `json:"edges,omitempty"`
	Facts         []string              `json:"facts,omitempty"`
}

// ExtractedProactivePref represents a behavioral/proactive preference inferred during dreaming.
type ExtractedProactivePref struct {
	Scope    string `json:"scope,omitempty"`
	RuleText string `json:"rule_text"`
	Action   string `json:"action,omitempty"`
}

// ExtractedFactsPayload encapsulates the array of extracted facts, procedural candidates,
// entity graph updates, and inferred proactive preferences.
type ExtractedFactsPayload struct {
	Facts                []ExtractedFactItem       `json:"facts"`
	ReinforcedIDs        []int64                   `json:"reinforced_ids,omitempty"`
	ProceduralCandidates []ExtractedProceduralItem `json:"procedural_candidates,omitempty"`
	EntityUpdates        []ExtractedEntityUpdate   `json:"entity_updates,omitempty"`
	ProactivePreferences []ExtractedProactivePref  `json:"proactive_preferences,omitempty"`
}

// HTTPBrainLLMClient returns an LLMClientFunc communicating with brain's internal LLM proxy.
func HTTPBrainLLMClient(brainLLMURL string, httpClient *http.Client) LLMClientFunc {
	return eriwire.HTTPInternalLLMClient(brainLLMURL, httpClient)
}

var (
	durableDirectiveRegex    = regexp.MustCompile(`(?i)\b(always|never|strictly|must|invariant|prefers|allergic)\b`)
	ephemeralTelemetryRegex  = regexp.MustCompile(`(?i)\b(PR\s*#\d+|pull request #\d+|chunk-\d+|build-\d+-[0-9a-f]+|vanadis_chunk|commit\s+[0-9a-f]{7,40}|auto-merge armed|awaiting delivery|currently in progress)\b`)
	plaintextCredentialRegex = regexp.MustCompile(`(?i)\b(ghp_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|sk-[a-z0-9_-]{16,}|xox[baprs]-[a-z0-9-]{10,}|AIza[0-9a-z_-]{30,})\b|-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:\bpin(?:\s+code)?\b[^.;,\n]{0,60}?\b(?:is|equals|=|:)\s*['"\x60]?\d{4,8}\b)|(?:\b(?:password|passphrase|api[_ -]?key|secret[_ -]?key|access[_ -]?token|auth[_ -]?token|client[_ -]?secret)\b[^.;,\n]{0,80}?\b(?:is|equals|=|:)\s*['"\x60]?([^\s'"\x60.;,]{4,}))`)
	nonSecretVerbs           = regexp.MustCompile(`(?i)^(stored|injected|managed|configured|retrieved|loaded|passed|provided|kept|saved|located|fetched|synced|rotated|encrypted|hashed|masked|redacted|required|disabled|enabled|empty|missing|invalid|valid|null|none|never|shared|used|defined|generated|scoped)$`)
)

// EvaluateCandidateAdmission deterministically evaluates an extracted fact candidate.
func EvaluateCandidateAdmission(item ExtractedFactItem) (admit bool, reason string) {
	action := strings.ToUpper(strings.TrimSpace(item.Action))
	if action == actionNoop {
		return false, "noop_action"
	}
	if action == actionDelete {
		return false, "delete_action"
	}

	trimmedText := strings.TrimSpace(item.FactText)
	if len(trimmedText) < 10 {
		return false, "too_short"
	}

	for _, m := range plaintextCredentialRegex.FindAllStringSubmatch(trimmedText, -1) {
		if m[2] == "" || !nonSecretVerbs.MatchString(m[2]) {
			return false, "plaintext_credential"
		}
	}

	isDurable := durableDirectiveRegex.MatchString(trimmedText)
	if ephemeralTelemetryRegex.MatchString(trimmedText) && !isDurable {
		return false, rejectEphemeralTelemetry
	}

	return true, "admitted"
}

// EvaluateProceduralCandidateAdmission determines whether an extracted procedural candidate should be admitted.
func EvaluateProceduralCandidateAdmission(item ExtractedProceduralItem) (admit bool, reason string) {
	trimmedTrigger := strings.TrimSpace(item.Trigger)
	if trimmedTrigger == "" {
		return false, "empty_trigger"
	}
	if len(trimmedTrigger) < 5 {
		return false, "trigger_too_short"
	}
	if ephemeralTelemetryRegex.MatchString(trimmedTrigger) && !durableDirectiveRegex.MatchString(trimmedTrigger) {
		return false, rejectEphemeralTelemetry
	}

	validSteps := false
	for _, s := range item.Steps {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			if ephemeralTelemetryRegex.MatchString(trimmed) && !durableDirectiveRegex.MatchString(trimmed) {
				return false, rejectEphemeralTelemetry
			}
			validSteps = true
		}
	}
	validAvoid := false
	for _, a := range item.Avoid {
		if trimmed := strings.TrimSpace(a); trimmed != "" {
			if ephemeralTelemetryRegex.MatchString(trimmed) && !durableDirectiveRegex.MatchString(trimmed) {
				return false, rejectEphemeralTelemetry
			}
			validAvoid = true
		}
	}
	if !validSteps && !validAvoid {
		return false, "missing_steps_and_avoid"
	}

	return true, "admitted"
}

// FormatProceduralCandidateEmbeddingText builds the canonical action-space text (Steps + Avoid, falling back to Trigger) for embedding procedural candidates.
func FormatProceduralCandidateEmbeddingText(item ExtractedProceduralItem) string {
	var parts []string
	for _, grp := range []struct {
		prefix string
		items  []string
	}{{"Steps: ", item.Steps}, {"Avoid: ", item.Avoid}} {
		var clean []string
		for _, s := range grp.items {
			if t := strings.TrimSpace(s); t != "" {
				clean = append(clean, t)
			}
		}
		if len(clean) > 0 {
			parts = append(parts, grp.prefix+strings.Join(clean, "; "))
		}
	}
	if len(parts) == 0 {
		return strings.TrimSpace(item.Trigger)
	}
	return strings.Join(parts, "\n")
}

func resolveThreadTurnWatermark(ctx context.Context, s store.Store, threadID string, turns []store.Message, agent ...string) (int64, error) {
	var maxRowID int64
	for _, t := range turns {
		if t.RowID > maxRowID {
			maxRowID = t.RowID
		}
	}
	if maxRowID == 0 {
		var err error
		maxRowID, err = s.GetMaxMessageRowID(ctx, threadID, agent...)
		if err != nil {
			return 0, oops.In(errDomain).With("thread_id", threadID).Wrapf(err, "failed to get max message rowid for thread %s", threadID)
		}
	}
	return maxRowID, nil
}

func stageSingleProceduralCandidate(ctx context.Context, s store.Store, client store.OllamaClient, threadID string, item ExtractedProceduralItem, pendingExisting []store.ProceduralCandidate, agent ...string) ([]store.ProceduralCandidate, error) {
	admit, reason := EvaluateProceduralCandidateAdmission(item)
	if !admit {
		slog.InfoContext(ctx, "[Memory] procedural candidate rejected", "reason", reason, "trigger", item.Trigger)
		return pendingExisting, nil
	}

	emb, err := client.GenerateEmbedding(ctx, FormatProceduralCandidateEmbeddingText(item), false, 1)
	if err != nil {
		slog.WarnContext(ctx, "[Memory] failed to generate embedding for procedural candidate", "trigger", item.Trigger, "error", err)
		return pendingExisting, oops.In(errDomain).Wrapf(err, "failed to generate embedding for candidate %q", item.Trigger)
	}
	if len(emb) != store.ExpectedEmbeddingDim {
		slog.WarnContext(ctx, "[Memory] procedural candidate embedding dimension mismatch", "got", len(emb), "want", store.ExpectedEmbeddingDim)
		return pendingExisting, oops.In(errDomain).Errorf("procedural candidate embedding dimension mismatch: got %d, want %d", len(emb), store.ExpectedEmbeddingDim)
	}

	trimmedLoadedSkill := strings.TrimSpace(item.LoadedSkill)
	if isDuplicateProceduralCandidate(trimmedLoadedSkill, threadID, emb, pendingExisting) {
		slog.InfoContext(ctx, "[Memory] skipping near-duplicate procedural candidate", "trigger", item.Trigger, "skill", item.LoadedSkill)
		return pendingExisting, nil
	}

	domain := strings.TrimSpace(item.Domain)
	if domain == "" {
		domain = domainDiscord
	}
	steps := item.Steps
	if steps == nil {
		steps = []string{}
	}
	avoid := item.Avoid
	if avoid == nil {
		avoid = []string{}
	}

	targetAgent := ""
	if len(agent) > 0 {
		targetAgent = strings.TrimSpace(agent[0])
	}

	cand := store.ProceduralCandidate{
		ThreadID:    threadID,
		Domain:      domain,
		LoadedSkill: trimmedLoadedSkill,
		Trigger:     strings.TrimSpace(item.Trigger),
		Steps:       steps,
		Avoid:       avoid,
		Embedding:   emb,
		Status:      "pending",
		Agent:       targetAgent,
	}

	newID, err := s.InsertProceduralCandidate(ctx, cand)
	if err != nil {
		slog.WarnContext(ctx, "[Memory] failed to insert procedural candidate", "trigger", cand.Trigger, "error", err)
		return pendingExisting, oops.In(errDomain).Wrapf(err, "failed to insert procedural candidate %q", cand.Trigger)
	}
	cand.ID = newID
	return append(pendingExisting, cand), nil
}

func stageProceduralCandidates(ctx context.Context, s store.Store, client store.OllamaClient, threadID string, procCandidates []ExtractedProceduralItem, agent ...string) error {
	if len(procCandidates) > 3 {
		procCandidates = procCandidates[:3]
	}
	if len(procCandidates) == 0 {
		return nil
	}

	pendingExisting, err := s.GetPendingProceduralCandidates(ctx)
	if err != nil {
		slog.WarnContext(ctx, "[Memory] failed to get pending procedural candidates", "error", err)
		return oops.In(errDomain).Wrapf(err, "failed to get pending procedural candidates")
	}

	for _, item := range procCandidates {
		var stageErr error
		pendingExisting, stageErr = stageSingleProceduralCandidate(ctx, s, client, threadID, item, pendingExisting, agent...)
		if stageErr != nil {
			return stageErr
		}
	}
	return nil
}

func handleEmptyUnextractedTurns(ctx context.Context, s store.Store, threadID string, lastWatermark int64, agent ...string) error {
	if lastWatermark != 0 {
		return nil
	}
	maxRowID, maxErr := s.GetMaxMessageRowID(ctx, threadID, agent...)
	if maxErr != nil {
		return oops.In(errDomain).With("thread_id", threadID).Wrapf(maxErr, "failed to get max message rowid for thread %s", threadID)
	}
	if maxRowID <= 0 {
		return nil
	}
	if err := s.UpdateConversationFactWatermark(ctx, threadID, maxRowID, agent...); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to update conversation fact watermark for empty turns")
	}
	return nil
}

// extractBatch is one batch of unextracted turns, loaded and ready for the extraction LLM call.
// Exactly one of Ready, Skipped, or Halve > 0 is set unless the thread is fully extracted
// (the zero value), so a dropped load result ends extraction instead of looping.
type extractBatch struct {
	Ready     bool   `json:"ready,omitempty"`
	Skipped   bool   `json:"skipped,omitempty"`
	Halve     int    `json:"halve,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Watermark int64  `json:"watermark,omitempty"`
	MaxRowID  int64  `json:"max_row_id,omitempty"`
	Turns     int    `json:"turns,omitempty"`
}

// extractAnswer is one extraction LLM answer. Rejected carries the validation failure
// reason when the answer is not a valid facts payload; TimedOut asks for a smaller batch;
// RateLimited asks CovenThread to defer and retry under a fresh attempt key.
type extractAnswer struct {
	Payload     ExtractedFactsPayload `json:"payload"`
	Rejected    string                `json:"rejected,omitempty"`
	TimedOut    bool                  `json:"timed_out,omitempty"`
	RateLimited bool                  `json:"rate_limited,omitempty"`
}

// extractLLMKey names one extraction LLM call: the batch starting after watermark, plus the
// durable attempt ordinal once an earlier answer was rejected (eri caches answers by key).
func extractLLMKey(agent, threadID string, watermark int64, attempt int) string {
	key := fmt.Sprintf("coven:extract:%s:%s:%d", agent, threadID, watermark)
	if attempt > 0 {
		key += fmt.Sprintf(":a%d", attempt)
	}
	return key
}

// prepareTurnBatchPrompt builds the extraction prompt for turns. A batch with no
// extractable text advances the watermark to maxRowID and reports skipped.
func prepareTurnBatchPrompt(ctx context.Context, s store.Store, threadID string, turns []store.Message, maxRowID int64, agent string, hindsightEnabled ...bool) (string, bool, error) {
	transcript := formatExtractableTurns(turns)
	if strings.TrimSpace(transcript) == "" {
		slog.InfoContext(ctx, "[Memory] empty extractable turns, marking watermark", "thread_id", threadID)
		if err := s.UpdateConversationFactWatermark(ctx, threadID, maxRowID, agent); err != nil {
			return "", false, oops.In(errDomain).Wrapf(err, "failed to update conversation fact watermark for empty transcript")
		}
		return "", true, nil
	}
	slim := len(hindsightEnabled) > 0 && hindsightEnabled[0]
	prompt, err := buildFactExtractionPromptForMode(ctx, s, threadID, transcript, slim, agent)
	if err != nil {
		return "", false, err
	}
	return prompt, false, nil
}

// loadExtractBatch reads the thread watermark and the next batch of unextracted turns.
func loadExtractBatch(ctx context.Context, s store.Store, threadID, agent string, batchSize int, hindsightEnabled ...bool) (extractBatch, error) {
	watermark, _, err := s.GetConversationFactWatermark(ctx, threadID, agent)
	if err != nil {
		return extractBatch{}, oops.In(errDomain).Wrapf(err, "failed to get conversation fact watermark")
	}
	turns, nextBatchSize, err := fetchUnextractedTurnsWithRetry(ctx, s, threadID, agent, batchSize, trace.SpanFromContext(ctx))
	if err != nil {
		return extractBatch{}, err
	}
	if nextBatchSize != batchSize {
		return extractBatch{Halve: nextBatchSize}, nil
	}
	if len(turns) == 0 {
		return extractBatch{}, handleEmptyUnextractedTurns(ctx, s, threadID, watermark, agent)
	}
	maxRowID, err := resolveThreadTurnWatermark(ctx, s, threadID, turns, agent)
	if err != nil {
		return extractBatch{}, err
	}
	if maxRowID <= watermark || maxRowID <= 0 {
		return extractBatch{}, nil
	}
	prompt, skipped, err := prepareTurnBatchPrompt(ctx, s, threadID, turns, maxRowID, agent, hindsightEnabled...)
	if err != nil {
		return extractBatch{}, err
	}
	if skipped {
		return extractBatch{Skipped: true}, nil
	}
	return extractBatch{Ready: true, Prompt: prompt, Watermark: watermark, MaxRowID: maxRowID, Turns: len(turns)}, nil
}

// callExtractLLM sends the extraction prompt (Idempotency-Key taken from ctx) and validates the
// answer, returning the raw response text for bounded rejection diagnostics without journaling it.
// Transport errors are returned; an unparseable answer is reported as Rejected.
func callExtractLLM(ctx context.Context, llmFunc LLMClientFunc, prompt string) (extractAnswer, string, error) {
	resp, err := llmFunc(ctx, prompt)
	if err != nil {
		return extractAnswer{}, "", oops.In(errDomain).Wrapf(err, "LLM fact extraction call failed")
	}
	return validateExtractAnswer(resp), resp, nil
}

// validateExtractAnswer parses an extraction answer; an invalid one is data (Rejected), not an error.
func validateExtractAnswer(resp string) extractAnswer {
	payload, err := parseFactsJSON(resp)
	if err != nil {
		return extractAnswer{Rejected: err.Error()}
	}
	return extractAnswer{Payload: *payload}
}

func fetchUnextractedTurnsWithRetry(ctx context.Context, s store.Store, threadID, targetAgent string, batchSize int, span trace.Span) ([]store.Message, int, error) {
	turns, err := s.GetUnextractedAdminTurns(ctx, threadID, batchSize, targetAgent)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && batchSize > 1 {
			newBatch := max(1, batchSize/2)
			slog.WarnContext(ctx, "[Memory] fetch unextracted turns timed out, halving batch size", "thread_id", threadID, "new_batch_size", newBatch)
			return nil, newBatch, nil
		}
		span.SetStatus(codes.Error, "get unextracted turns failed")
		return nil, 0, oops.In(errDomain).With("thread_id", threadID).Wrapf(err, "failed to get unextracted turns for thread %s", threadID)
	}
	return turns, batchSize, nil
}

// startExtractSpan starts the coven.extract root span. Coalesced extraction can cover many
// turns, so each thread gets a deliberate root span that the outbound LLM call attaches to;
// a valid incoming context is kept as a span link.
func startExtractSpan(ctx context.Context, agent string) (context.Context, trace.Span) {
	startOpts := []trace.SpanStartOption{trace.WithNewRoot()}
	if trigger := trace.LinkFromContext(ctx); trigger.SpanContext.IsValid() {
		startOpts = append(startOpts, trace.WithLinks(trigger))
	}
	ctx, span := tracing.Tracer().Start(ctx, "coven.extract", startOpts...)
	if agent != "" {
		span.SetAttributes(attribute.String("aerial.agent", agent))
	}
	return ctx, span
}

func isDuplicateProceduralCandidate(trimmedLoadedSkill, threadID string, emb []float32, pendingExisting []store.ProceduralCandidate) bool {
	for _, existing := range pendingExisting {
		if strings.EqualFold(strings.TrimSpace(existing.LoadedSkill), trimmedLoadedSkill) && (trimmedLoadedSkill != "" || existing.ThreadID == threadID) {
			if len(existing.Embedding) == store.ExpectedEmbeddingDim && CosineSimilarity(emb, existing.Embedding) >= 0.90 {
				return true
			}
		}
	}
	return false
}

func formatExtractableTurns(turns []store.Message) string {
	var b strings.Builder
	for _, m := range turns {
		c := strings.TrimSpace(m.Content)
		r := strings.TrimSpace(m.ResponseText)
		if c == "" && r == "" {
			continue
		}
		b.WriteString("User: ")
		b.WriteString(c)
		b.WriteString("\nAssistant: ")
		b.WriteString(r)
		b.WriteString("\n")
	}
	text := b.String()
	if len(text) > 20000 {
		text = text[len(text)-20000:]
		if idx := strings.Index(text, "\n"); idx != -1 && idx < len(text)-1 {
			text = text[idx+1:]
		}
	}
	return text
}

var fencedCodeBlockRegex = regexp.MustCompile("(?is)```(?:json\\b)?\\s*(.*?)```")

func hasExtractedPayloadField(p *ExtractedFactsPayload) bool {
	return p.Facts != nil ||
		p.ReinforcedIDs != nil ||
		p.ProceduralCandidates != nil ||
		p.EntityUpdates != nil ||
		p.ProactivePreferences != nil
}

// findBalancedBraceEnd returns the exclusive end offset of the balanced '{'...'}'
// span starting at start, respecting JSON strings and backslash escapes.
// Returns (0, false) when the object is unterminated.
func findBalancedBraceEnd(s string, start int) (int, bool) {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

func isEmptyJSONObject(span string) bool {
	trimmed := strings.TrimSpace(span)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' &&
		strings.TrimSpace(trimmed[1:len(trimmed)-1]) == ""
}

func decodeFactsPayloadFromBraces(candidate string) (*ExtractedFactsPayload, bool, error) {
	var (
		fallback *ExtractedFactsPayload
		lastErr  error
	)
	for offset := 0; offset < len(candidate); {
		rel := strings.IndexByte(candidate[offset:], '{')
		if rel == -1 {
			break
		}
		start := offset + rel
		end, balanced := findBalancedBraceEnd(candidate, start)
		if !balanced {
			var payload ExtractedFactsPayload
			lastErr = json.Unmarshal([]byte(candidate[start:]), &payload)
			break
		}
		span := candidate[start:end]
		offset = end
		var payload ExtractedFactsPayload
		if err := json.Unmarshal([]byte(span), &payload); err != nil {
			lastErr = err
			continue
		}
		if hasExtractedPayloadField(&payload) {
			return &payload, true, nil
		}
		if isEmptyJSONObject(span) && fallback == nil {
			p := payload
			fallback = &p
		}
	}
	return fallback, false, lastErr
}

func parseFactsJSON(raw string) (*ExtractedFactsPayload, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return nil, oops.In(errDomain).Errorf("empty raw facts payload")
	}

	var (
		fallback *ExtractedFactsPayload
		lastErr  error
	)
	for _, match := range fencedCodeBlockRegex.FindAllStringSubmatch(clean, -1) {
		payload, matched, err := decodeFactsPayloadFromBraces(match[1])
		if matched {
			return payload, nil
		}
		if payload != nil && fallback == nil {
			fallback = payload
		}
		if err != nil {
			lastErr = err
		}
	}

	payload, matched, err := decodeFactsPayloadFromBraces(clean)
	if matched {
		return payload, nil
	}
	if payload != nil && fallback == nil {
		fallback = payload
	}
	if fallback != nil {
		return fallback, nil
	}
	if err != nil {
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, oops.In(errDomain).Errorf("no json object found in raw output")
}

// DefaultDreamingMinInterval is the minimum interval between CovenDreamer runs.
const (
	DreamingWatermarkThreadID   = "__coven_dreaming__"
	DefaultDreamingMinInterval  = 20 * time.Hour
	DefaultConsolidationMinSim  = 0.75
	DefaultConsolidationMaxSize = 2
)

type cliqueEdge struct {
	i, j int
	sim  float64
}

type cliqueCandidateMatch[T any] struct {
	item T
	sim  float64
}

func similarityInBounds(sim, minSim, maxSim float64) bool {
	return sim >= minSim && (maxSim >= 1.0 || sim <= maxSim)
}

func normalizeCliqueParams(minSim, maxSim float64, minSize, maxSize int) (float64, float64, int, int) {
	if minSim <= 0 {
		minSim = DefaultConsolidationMinSim
	}
	if maxSim <= 0 {
		maxSim = 1.0
	}
	if minSize <= 0 {
		minSize = 2
	}
	if maxSize < minSize {
		maxSize = max(DefaultConsolidationMaxSize, minSize)
	}
	return minSim, maxSim, minSize, maxSize
}

func buildCliqueEdges[T any](group []T, minSim, maxSim float64, watermarkID int64, idOf func(T) int64, embOf func(T) []float32) []cliqueEdge {
	var edges []cliqueEdge
	for i := range group {
		embI := embOf(group[i])
		idI := idOf(group[i])
		for j := i + 1; j < len(group); j++ {
			if watermarkID > 0 && idI <= watermarkID && idOf(group[j]) <= watermarkID {
				continue
			}
			sim := CosineSimilarity(embI, embOf(group[j]))
			if similarityInBounds(sim, minSim, maxSim) {
				edges = append(edges, cliqueEdge{i: i, j: j, sim: sim})
			}
		}
	}
	sort.SliceStable(edges, func(a, b int) bool {
		if edges[a].sim != edges[b].sim {
			return edges[a].sim > edges[b].sim
		}
		idA := idOf(group[edges[a].i])
		idB := idOf(group[edges[b].i])
		if idA != idB {
			return idA < idB
		}
		return idOf(group[edges[a].j]) < idOf(group[edges[b].j])
	})
	return edges
}

func matchesAllCliqueMembers[T any](members []T, candEmb []float32, minSim, maxSim float64, embOf func(T) []float32) bool {
	for _, member := range members {
		sim := CosineSimilarity(embOf(member), candEmb)
		if !similarityInBounds(sim, minSim, maxSim) {
			return false
		}
	}
	return true
}

func expandClique[T any](group []T, e cliqueEdge, used map[int64]bool, minSim, maxSim float64, maxSize int, idOf func(T) int64, embOf func(T) []float32) []T {
	u, v := group[e.i], group[e.j]
	clique := []T{u, v}
	if maxSize <= 2 {
		return clique
	}

	embU, embV := embOf(u), embOf(v)
	var cands []cliqueCandidateMatch[T]
	for k := range group {
		if k == e.i || k == e.j || used[idOf(group[k])] {
			continue
		}
		embK := embOf(group[k])
		simU := CosineSimilarity(embU, embK)
		simV := CosineSimilarity(embV, embK)
		if similarityInBounds(simU, minSim, maxSim) && similarityInBounds(simV, minSim, maxSim) {
			cands = append(cands, cliqueCandidateMatch[T]{item: group[k], sim: min(simU, simV)})
		}
	}
	sort.SliceStable(cands, func(a, b int) bool {
		if cands[a].sim != cands[b].sim {
			return cands[a].sim > cands[b].sim
		}
		return idOf(cands[a].item) < idOf(cands[b].item)
	})

	for _, c := range cands {
		if len(clique) >= maxSize {
			break
		}
		if matchesAllCliqueMembers(clique[2:], embOf(c.item), minSim, maxSim, embOf) {
			clique = append(clique, c.item)
		}
	}
	return clique
}

func findCompleteLinkageCliques[T any](items []T, minSim, maxSim float64, minSize, maxSize int, idOf func(T) int64, embOf func(T) []float32, watermark ...int64) [][]T {
	minSim, maxSim, minSize, maxSize = normalizeCliqueParams(minSim, maxSim, minSize, maxSize)

	var group []T
	for _, item := range items {
		if len(embOf(item)) > 0 {
			group = append(group, item)
		}
	}

	sort.Slice(group, func(i, j int) bool {
		return idOf(group[i]) < idOf(group[j])
	})

	var watermarkID int64
	if len(watermark) > 0 {
		watermarkID = watermark[0]
	}

	edges := buildCliqueEdges(group, minSim, maxSim, watermarkID, idOf, embOf)

	var cliques [][]T
	used := make(map[int64]bool, len(group))
	for _, e := range edges {
		u, v := group[e.i], group[e.j]
		if used[idOf(u)] || used[idOf(v)] {
			continue
		}
		clique := expandClique(group, e, used, minSim, maxSim, maxSize, idOf, embOf)
		if len(clique) >= minSize {
			sort.Slice(clique, func(a, b int) bool { return idOf(clique[a]) < idOf(clique[b]) })
			for _, m := range clique {
				used[idOf(m)] = true
			}
			cliques = append(cliques, clique)
		}
	}

	return cliques
}

type haroPreferenceRequest struct {
	Agent    string `json:"agent"`
	Scope    string `json:"scope"`
	RuleText string `json:"rule_text"`
	Source   string `json:"source"`
	Active   bool   `json:"active"`
}

func buildEntityGraphUpdate(threadID, agent string, updates []ExtractedEntityUpdate) store.EntityGraphUpdate {
	var graphUpdate store.EntityGraphUpdate
	trimmedThread := strings.TrimSpace(threadID)
	trimmedAgent := strings.TrimSpace(agent)
	for _, u := range updates {
		name := strings.TrimSpace(u.CanonicalName)
		if name == "" {
			continue
		}
		graphUpdate.Entities = append(graphUpdate.Entities, store.EntityUpsertInput{
			CanonicalName: name,
			Kind:          strings.TrimSpace(u.Kind),
			Summary:       strings.TrimSpace(u.Summary),
			SourceAgent:   trimmedAgent,
			Aliases:       u.Aliases,
		})
		for _, e := range u.Edges {
			target := strings.TrimSpace(e.TargetName)
			rel := strings.TrimSpace(e.Relation)
			if target == "" || rel == "" {
				continue
			}
			graphUpdate.Edges = append(graphUpdate.Edges, store.EntityEdgeUpsertInput{
				SourceName: name,
				TargetName: target,
				Relation:   rel,
				Notes:      strings.TrimSpace(e.Notes),
			})
		}
		for _, f := range u.Facts {
			factText := strings.TrimSpace(f)
			if factText == "" {
				continue
			}
			if admit, _ := EvaluateCandidateAdmission(ExtractedFactItem{FactText: factText}); !admit {
				continue
			}
			graphUpdate.Facts = append(graphUpdate.Facts, store.EntityFactUpsertInput{
				EntityName:     name,
				FactText:       factText,
				SourceThreadID: trimmedThread,
			})
		}
	}
	return graphUpdate
}

func upsertAndReconcileEntityGraph(ctx context.Context, s store.Store, ollama store.OllamaClient, llmFunc LLMClientFunc, graphUpdate store.EntityGraphUpdate, agent string) error {
	if s == nil {
		return nil
	}
	if len(graphUpdate.Entities) > 0 || len(graphUpdate.Edges) > 0 {
		nodesAndEdges := graphUpdate
		nodesAndEdges.Facts = nil
		if err := s.UpsertEntityGraph(ctx, nodesAndEdges); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to upsert extracted entity graph")
		}
	}
	for _, ef := range graphUpdate.Facts {
		if err := reconcileEntityFact(ctx, s, ollama, llmFunc, ef, agent, graphUpdate.UntrustedSource); err != nil {
			return err
		}
	}
	return nil
}

func pushExtractedProactivePreferences(ctx context.Context, httpClient *http.Client, haroURL, agent string, prefs []ExtractedProactivePref) error {
	if len(prefs) == 0 {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(haroURL), "/")
	if baseURL == "" {
		return nil
	}
	if httpClient == nil {
		httpClient = &http.Client{Transport: &http.Transport{}, Timeout: 10 * time.Second}
	}
	endpoint := baseURL + "/preferences"
	trimmedAgent := strings.TrimSpace(agent)
	for _, pref := range prefs {
		ruleText := strings.TrimSpace(pref.RuleText)
		if ruleText == "" {
			continue
		}
		scope := strings.TrimSpace(pref.Scope)
		if scope == "" {
			scope = "global"
		}
		action := strings.ToLower(strings.TrimSpace(pref.Action))
		var active bool
		switch action {
		case "", "upsert":
			active = true
		case "deactivate":
			active = false
		default:
			slog.WarnContext(ctx, "[Memory] skipping proactive preference with unknown action", "action", pref.Action, "scope", scope)
			continue
		}
		body, err := json.Marshal(haroPreferenceRequest{
			Agent:    trimmedAgent,
			Scope:    scope,
			RuleText: ruleText,
			Source:   "dream_inferred",
			Active:   active,
		})
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to marshal haro preference request")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to build haro preference request")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpClient.Do(req)
		if err != nil {
			slog.WarnContext(ctx, "[Memory] failed to push dream_inferred proactive preference to haro", "endpoint", endpoint, "scope", scope, "error", err)
			return oops.In(errDomain).With("endpoint", endpoint).Wrapf(err, "failed to post dream_inferred proactive preference to haro")
		}
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if readErr != nil {
			slog.WarnContext(ctx, "[Memory] failed to read haro proactive preference response", "endpoint", endpoint, "error", readErr)
		}
		if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError &&
			resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusTooManyRequests {
			slog.WarnContext(ctx, "[Memory] skipping dream_inferred proactive preference rejected by haro with non-retryable 4xx",
				"endpoint", endpoint, "scope", scope, "status_code", resp.StatusCode, "body", strings.TrimSpace(string(respBody)))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			slog.WarnContext(ctx, "[Memory] haro rejected dream_inferred proactive preference", "endpoint", endpoint, "status_code", resp.StatusCode, "body", strings.TrimSpace(string(respBody)))
			return oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("haro POST /preferences returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}
	}
	return nil
}
