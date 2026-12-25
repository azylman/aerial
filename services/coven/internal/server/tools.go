package server

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// MemorySearchArgs defines inputs for the memory_search MCP tool.
type MemorySearchArgs struct {
	Query string `json:"query"           jsonschema:"Search query text to find semantically relevant facts."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum number of facts to return (default 5, max 20)."`
}

const (
	queryEmbedTimeout         = 8 * time.Second
	queryEmbedMaxRetries      = 2
	matchMemoryCandLimit      = 15
	matchMemoryLimit          = 5
	matchMemoryMinScore       = 0.55
	matchMemoryMinRunes       = 20
	matchMemoryMinTokens      = 3
	hindsightDirectDocPrefix  = "memory_store:direct:"
	hindsightReadTimeout      = 15 * time.Second
	hindsightPreTurnTimeout   = 2 * time.Second
	hindsightPreTurnMinScore  = 0.85
	hindsightMetricsTimeout   = 500 * time.Millisecond
	hindsightMetricsCacheTTL  = 30 * time.Second
	hindsightDefaultListLimit = 100
	hindsightMaxListLimit     = 1000
)

func shouldRetrievePreTurnMemory(text string) bool {
	if utf8.RuneCountInString(text) < matchMemoryMinRunes {
		return false
	}
	return len(store.ExtractQueryLexemes(text)) >= matchMemoryMinTokens
}

// MemorySearchOutput defines the output structure for memory_search.
type MemorySearchOutput struct {
	Facts       []store.Fact       `json:"facts"`
	EntityFacts []store.EntityFact `json:"entity_facts,omitempty"`
	Count       int                `json:"count"`
	Context     string             `json:"context,omitempty"`
}

// MemoryStoreArgs defines inputs for the memory_store MCP tool.
type MemoryStoreArgs struct {
	FactText       string `json:"fact_text"                  jsonschema:"One durable, standalone fact to persist or update. New facts pass an admission gate that rejects text under 10 characters, plaintext credentials, and ephemeral telemetry (PR numbers, build or chunk IDs, commit SHAs, 'currently in progress') unless phrased as a durable directive (e.g. always, never, must, prefers); the gate is skipped when supersedes_id is set."`
	SupersedesID   int64  `json:"supersedes_id,omitempty"    jsonschema:"Optional ID of an existing fact to overwrite and supersede."`
	TargetAgent    string `json:"target_agent,omitempty"     jsonschema:"Optional target agent to attribute or store the fact for."`
	SourceThreadID string `json:"source_thread_id,omitempty" jsonschema:"Optional thread ID where the fact originated."`
}

// MemoryStoreOutput defines the result structure for memory_store.
type MemoryStoreOutput struct {
	Status  string `json:"status"`
	FactID  int64  `json:"fact_id"`
	Action  string `json:"action"`
	Message string `json:"message"`
}

// MemoryExplainArgs defines inputs for the memory_explain MCP tool.
type MemoryExplainArgs struct {
	FactID int64  `json:"fact_id,omitempty" jsonschema:"ID of the fact to explain provenance for."`
	Query  string `json:"query,omitempty"   jsonschema:"Search query to locate the top matching fact when fact_id is omitted."`
}

// MemoryExplainOutput defines the provenance output for memory_explain.
type MemoryExplainOutput struct {
	Fact              store.Fact         `json:"fact"`
	SupersessionChain []store.Fact       `json:"supersession_chain"`
	LinkedEntities    []store.EntityFact `json:"linked_entities"`
	HindsightID       string             `json:"hindsight_id,omitempty"`
	ObservationType   string             `json:"observation_type,omitempty"`
	Context           string             `json:"context,omitempty"`
	DocumentID        string             `json:"document_id,omitempty"`
	Tags              []string           `json:"tags,omitempty"`
	Entities          []string           `json:"entities,omitempty"`
	Message           string             `json:"message,omitempty"`
}

// MatchEntitiesOutput defines the response payload for POST /entities/match.
type MatchEntitiesOutput struct {
	Entities      []store.MatchedEntity `json:"entities"`
	Context       string                `json:"context"`
	MemoryContext string                `json:"memory_context,omitempty"`
	MemoryCount   int                   `json:"memory_count,omitempty"`
	// MatchedAliases maps lowercase matched alias -> entity canonical_name (omitted when empty).
	MatchedAliases map[string]string `json:"matched_aliases,omitempty"`
}

// MemoryEntitiesArgs defines inputs for the memory_entities MCP tool.
type MemoryEntitiesArgs struct {
	Query      string `json:"query,omitempty"       jsonschema:"Optional case-insensitive substring to match against entity canonical names, aliases, or summaries."`
	Kind       string `json:"kind,omitempty"        jsonschema:"Optional exact entity kind filter (e.g. person, place, organization, project, device)."`
	Limit      int    `json:"limit,omitempty"       jsonschema:"Maximum number of entities to return (default 10, max 50)."`
	FactsLimit int    `json:"facts_limit,omitempty" jsonschema:"Maximum number of linked facts per entity to return (default 50, max 100)."`
}

// MemoryEntitiesOutput defines the output structure for memory_entities.
type MemoryEntitiesOutput struct {
	Entities []store.MatchedEntity `json:"entities"`
	Count    int                   `json:"count"`
	Context  string                `json:"context,omitempty"`
}

// FactInput encapsulates inputs for persisting a fact with provenance attribution.
type FactInput struct {
	FactText       string `json:"fact_text"`
	SupersedesID   int64  `json:"supersedes_id,omitempty"`
	SourceAgent    string `json:"source_agent,omitempty"`
	SourceThreadID string `json:"source_thread_id,omitempty"`
}

const (
	factActionInserted = "inserted"
	factActionUpdated  = "updated"
)

// ToolHandler provides methods executing MCP tool invocations and HTTP endpoints.
type ToolHandler struct {
	cfg                *config.Config
	store              store.Store
	ollama             store.OllamaClient
	llmClient          LLMClientFunc
	publisher          SkillPublisher
	hindsight          HindsightClient
	hindsightConfig    *reloadableHindsightConfig
	hindsightStoreHook func(ctx context.Context, factID int64, action, factText, sourceAgent, sourceThreadID string)
}

// SetHindsightClient injects the HindsightClient used when hindsight.enabled is true.
func (h *ToolHandler) SetHindsightClient(client HindsightClient) {
	h.hindsight = client
}

// SetHindsightStoreHook configures an optional best-effort hook invoked strictly after
// successful legacy memory_store inserts and updates (never on reinforcement).
func (h *ToolHandler) SetHindsightStoreHook(fn func(ctx context.Context, factID int64, action, factText, sourceAgent, sourceThreadID string)) {
	h.hindsightStoreHook = fn
}

// NewToolHandler creates a new ToolHandler instance.
func NewToolHandler(cfg *config.Config, s store.Store, ollama store.OllamaClient, publisher ...SkillPublisher) *ToolHandler {
	var eriLLMURL string
	var hsCfg config.HindsightConfig
	var cfgPath string
	if cfg != nil {
		eriLLMURL = cfg.EriLLMURL
		hsCfg = cfg.Hindsight
		cfgPath = cfg.ConfigPath
	}
	var pub SkillPublisher
	if len(publisher) > 0 {
		pub = publisher[0]
	}
	return &ToolHandler{
		cfg:             cfg,
		store:           s,
		ollama:          ollama,
		llmClient:       HTTPBrainLLMClient(eriLLMURL, nil),
		publisher:       pub,
		hindsightConfig: newReloadableHindsightConfig(cfgPath, hsCfg, nil, nil),
	}
}

func (h *ToolHandler) hindsightConfigSnapshot() config.HindsightConfig {
	return h.hindsightConfig.Reload()
}

func (h *ToolHandler) getHindsightClient(cfg config.HindsightConfig) HindsightClient {
	if httpClient, ok := h.hindsight.(*HTTPHindsightClient); ok {
		httpClient.setBaseURLAndLimit(cfg.URL, cfg.MaxConcurrent())
	}
	return h.hindsight
}

func (h *ToolHandler) defaultAgent() string {
	return h.cfg.EffectiveStack()
}

func hindsightReadBanks(cfg config.HindsightConfig) []string {
	primary := strings.TrimSpace(cfg.BankID)
	eng := strings.TrimSpace(cfg.EngineeringBankID)
	if eng != "" && eng != primary {
		return []string{primary, eng}
	}
	return []string{primary}
}

func stableHindsightFactID(rawID, fallback string) int64 {
	key := strings.TrimSpace(rawID)
	if key == "" {
		key = strings.TrimSpace(fallback)
	}
	if key == "" {
		return 0
	}
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(key))
	id := int64(hasher.Sum64() & 0x7fffffffffffffff)
	if id == 0 {
		return 1
	}
	return id
}

func parseHindsightTime(candidates ...string) time.Time {
	for _, raw := range candidates {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func extractAgentFromHindsightTags(tags []string, fallback string) string {
	for _, tag := range tags {
		if agent, ok := strings.CutPrefix(strings.TrimSpace(tag), "agent:"); ok && strings.TrimSpace(agent) != "" {
			return strings.TrimSpace(agent)
		}
	}
	return config.NormalizeStack(fallback)
}

// Role returns the configured role from cfg, or empty if nil.
func (h *ToolHandler) Role() string {
	if h != nil && h.cfg != nil {
		return h.cfg.Role
	}
	return ""
}

func (h *ToolHandler) embedQueryWithFallback(ctx context.Context, text, caller string) []float32 {
	if h == nil || h.ollama == nil {
		slog.WarnContext(ctx, "[Memory] Query embedding unavailable (nil ollama client); falling back to sparse/recency ranking", "caller", caller)
		return nil
	}
	embedCtx, cancel := context.WithTimeout(ctx, queryEmbedTimeout)
	defer cancel()
	vec, err := h.ollama.GenerateEmbedding(embedCtx, text, true, queryEmbedMaxRetries)
	if err != nil {
		slog.WarnContext(ctx, "[Memory] Query embedding failed; falling back to sparse/recency ranking", "caller", caller, "error", err)
		return nil
	}
	return vec
}

func formatRetrievedMemoryLines(scored []store.ScoredFact) string {
	if len(scored) == 0 {
		return ""
	}
	lines := make([]string, 0, len(scored))
	for _, s := range scored {
		lines = append(lines, fmt.Sprintf("- [id:%d] %s", s.Fact.ID, s.Fact.FactText))
	}
	return strings.Join(lines, "\n")
}

// MemorySearch executes semantic search with cosine similarity, saturating IDF-BM25 sparse boost, and MMR diversity re-ranking.
func (h *ToolHandler) MemorySearch(ctx context.Context, args MemorySearchArgs) (MemorySearchOutput, error) {
	start := time.Now()
	query := strings.TrimSpace(args.Query)
	if query == "" {
		RecordOperation("search", "error", time.Since(start).Seconds())
		return MemorySearchOutput{Facts: []store.Fact{}}, oops.In(errDomain).Errorf("'query' cannot be empty")
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}

	candidateLimit := max(limit*3, 30)
	hsCfg := h.hindsightConfigSnapshot()
	if hsCfg.Enabled {
		facts, hsErr := h.searchHindsightObservations(ctx, hsCfg, query, limit)
		if hsErr != nil {
			RecordOperation("search", "error", time.Since(start).Seconds())
			return MemorySearchOutput{Facts: []store.Fact{}}, hsErr
		}
		var entityFacts []store.EntityFact
		if h.store != nil {
			emb := h.embedQueryWithFallback(ctx, query, "memory_search")
			entityFacts = h.searchEntityFactsBestEffort(ctx, emb, query, candidateLimit, limit)
		}
		RecordOperation("search", "success", time.Since(start).Seconds())
		return MemorySearchOutput{
			Facts:       facts,
			EntityFacts: entityFacts,
			Count:       len(facts),
		}, nil
	}

	emb := h.embedQueryWithFallback(ctx, query, "memory_search")

	candidates, err := h.store.SearchCandidateFacts(ctx, emb, query, candidateLimit, store.DefaultMinScore)
	if err != nil {
		RecordOperation("search", "error", time.Since(start).Seconds())
		return MemorySearchOutput{Facts: []store.Fact{}}, oops.In(errDomain).Wrapf(err, "failed to search candidate facts")
	}

	scored := MMRSelect(candidates, 0.85, limit)
	facts := make([]store.Fact, len(scored))
	for i, s := range scored {
		facts[i] = s.Fact
	}

	entityFacts := h.searchEntityFactsBestEffort(ctx, emb, query, candidateLimit, limit)

	RecordOperation("search", "success", time.Since(start).Seconds())
	return MemorySearchOutput{
		Facts:       facts,
		EntityFacts: entityFacts,
		Count:       len(facts),
	}, nil
}

func hindsightItemScore(item HindsightRecallItem) float64 {
	if item.Scores == nil {
		return 0
	}
	return item.Scores.Final
}

func (h *ToolHandler) recallHindsightObservationsRaw(ctx context.Context, cfg config.HindsightConfig, query string, timeout time.Duration) ([]HindsightRecallItem, error) {
	client := h.getHindsightClient(cfg)
	banks := hindsightReadBanks(cfg)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req := HindsightRecallRequest{
		Query:     query,
		Types:     []string{hindsightTypeObservation},
		MaxTokens: defaultHindsightRecallMaxTokens,
	}
	if len(banks) == 1 {
		res, err := client.Recall(callCtx, banks[0], req)
		if err != nil {
			return nil, oops.In(errDomain).With("bank_id", banks[0]).Wrapf(err, "failed to recall hindsight observations")
		}
		return res.Results, nil
	}

	seen := make(map[string]int)
	merged := make([]HindsightRecallItem, 0)
	for _, bankID := range banks {
		res, err := client.Recall(callCtx, bankID, req)
		if err != nil {
			return nil, oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "failed to recall hindsight observations")
		}
		for _, item := range res.Results {
			key := strings.TrimSpace(item.ID)
			if key == "" {
				key = strings.TrimSpace(item.Text)
			}
			if idx, ok := seen[key]; ok {
				if hindsightItemScore(item) > hindsightItemScore(merged[idx]) {
					merged[idx] = item
				}
				continue
			}
			seen[key] = len(merged)
			merged = append(merged, item)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool {
		return hindsightItemScore(merged[i]) > hindsightItemScore(merged[j])
	})
	return merged, nil
}

func (h *ToolHandler) searchHindsightObservations(ctx context.Context, cfg config.HindsightConfig, query string, limit int) ([]store.Fact, error) {
	items, err := h.recallHindsightObservationsRaw(ctx, cfg, query, hindsightReadTimeout)
	if err != nil {
		return nil, err
	}
	return h.mapHindsightRecallItems(items, limit, 0), nil
}

func (h *ToolHandler) mapHindsightRecallItems(items []HindsightRecallItem, limit int, minScore float64) []store.Fact {
	fallbackAgent := h.defaultAgent()
	facts := make([]store.Fact, 0, min(len(items), limit))
	for _, item := range items {
		if minScore > 0 && (item.Scores == nil || item.Scores.Final < minScore) {
			continue
		}
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		facts = append(facts, store.Fact{
			ID:               stableHindsightFactID(item.ID, text),
			FactText:         text,
			CreatedAt:        parseHindsightTime(item.OccurredAt, item.MentionedAt),
			LastReinforcedAt: parseHindsightTime(item.MentionedAt, item.OccurredAt),
			ReinforceCount:   1,
			SourceAgent:      extractAgentFromHindsightTags(item.Tags, fallbackAgent),
			SourceThreadID:   strings.TrimSpace(item.DocumentID),
		})
		if len(facts) >= limit {
			break
		}
	}
	return facts
}

func (h *ToolHandler) searchEntityFactsBestEffort(ctx context.Context, emb []float32, query string, candidateLimit, limit int) []store.EntityFact {
	efCandidates, efErr := h.store.SearchCandidateEntityFacts(ctx, emb, query, candidateLimit, store.DefaultMinScore)
	if efErr != nil {
		slog.WarnContext(ctx, "[Memory] Entity fact search failed; returning facts only", "error", efErr)
		return nil
	}
	efScored := MMRSelectEntityFacts(efCandidates, 0.85, limit)
	if len(efScored) == 0 {
		return nil
	}
	entityFacts := make([]store.EntityFact, len(efScored))
	for i, s := range efScored {
		entityFacts[i] = s.Fact
	}
	return entityFacts
}

// MemoryStore persists, updates, or reinforces a fact.
func (h *ToolHandler) MemoryStore(ctx context.Context, args MemoryStoreArgs) (MemoryStoreOutput, error) {
	agent := config.DefaultStack
	if h != nil && h.cfg != nil && h.cfg.Stack != "" {
		agent = h.cfg.EffectiveStack()
	}
	agent = strutil.FirstNonEmpty(args.TargetAgent, agent, config.DefaultStack)
	return h.MemoryStoreWithInput(ctx, FactInput{
		FactText:       args.FactText,
		SupersedesID:   args.SupersedesID,
		SourceAgent:    agent,
		SourceThreadID: args.SourceThreadID,
	})
}

// MemoryStoreWithInput persists, updates, or reinforces a fact from a typed FactInput.
func (h *ToolHandler) MemoryStoreWithInput(ctx context.Context, input FactInput) (MemoryStoreOutput, error) {
	start := time.Now()
	factText := strings.TrimSpace(input.FactText)
	if factText == "" {
		RecordOperation("store", "error", time.Since(start).Seconds())
		return MemoryStoreOutput{}, oops.In(errDomain).Errorf("'fact_text' cannot be empty")
	}

	sourceAgent := strings.TrimSpace(input.SourceAgent)
	if sourceAgent == "" {
		sourceAgent = config.DefaultStack
	}

	if input.SupersedesID == 0 {
		admit, reason := EvaluateCandidateAdmission(ExtractedFactItem{
			FactText: factText,
		})
		if !admit {
			RecordOperation("store", "error", time.Since(start).Seconds())
			return MemoryStoreOutput{}, oops.In(errDomain).Errorf("fact rejected by admission gate (%s)", reason)
		}
	}

	hsCfg := h.hindsightConfigSnapshot()
	if hsCfg.Enabled {
		out, hsErr := h.storeDirectHindsight(ctx, hsCfg, factText, sourceAgent, input)
		if hsErr != nil {
			RecordOperation("store", "error", time.Since(start).Seconds())
			return MemoryStoreOutput{}, hsErr
		}
		RecordFactStored(factActionInserted)
		RecordOperation("store", "success", time.Since(start).Seconds())
		return out, nil
	}

	if h.ollama == nil {
		RecordOperation("store", "error", time.Since(start).Seconds())
		return MemoryStoreOutput{}, oops.In(errDomain).Errorf("ollama client is required for embedding generation")
	}

	emb, err := h.ollama.GenerateEmbedding(ctx, factText, false, 1)
	if err != nil {
		RecordOperation("store", "error", time.Since(start).Seconds())
		return MemoryStoreOutput{}, oops.In(errDomain).Wrapf(err, "failed to generate embedding")
	}
	if len(emb) != store.ExpectedEmbeddingDim {
		RecordOperation("store", "error", time.Since(start).Seconds())
		return MemoryStoreOutput{}, oops.In(errDomain).Errorf("invalid embedding dimension: expected %d, got %d", store.ExpectedEmbeddingDim, len(emb))
	}

	// 1. Explicit overwrite via supersedes_id
	if input.SupersedesID > 0 {
		updateFactErr := h.store.UpdateFact(ctx, input.SupersedesID, factText, emb)
		if updateFactErr != nil {
			RecordOperation("store", "error", time.Since(start).Seconds())
			if errors.Is(updateFactErr, store.ErrFactNotFound) {
				return MemoryStoreOutput{}, oops.In(errDomain).With("fact_id", input.SupersedesID).Errorf("fact with id %d not found to supersede", input.SupersedesID)
			}
			return MemoryStoreOutput{}, oops.In(errDomain).Wrapf(updateFactErr, "failed to supersede fact")
		}
		RecordFactStored(factActionUpdated)
		RecordOperation("store", "success", time.Since(start).Seconds())
		if h.hindsightStoreHook != nil {
			h.hindsightStoreHook(ctx, input.SupersedesID, factActionUpdated, factText, sourceAgent, input.SourceThreadID)
		}
		return MemoryStoreOutput{
			Status:  statusSuccess,
			FactID:  input.SupersedesID,
			Action:  factActionUpdated,
			Message: "Fact updated successfully.",
		}, nil
	}

	// 2. Near-duplicate deduplication via cosine similarity threshold (0.85)
	dup, sim, err := h.store.FindDuplicateFact(ctx, emb, 0.85)
	if err != nil {
		RecordOperation("store", "error", time.Since(start).Seconds())
		return MemoryStoreOutput{}, oops.In(errDomain).Wrapf(err, "failed to check duplicate facts")
	}
	if dup != nil {
		log.Printf("[Memory] Reinforcing duplicate fact %d (sim=%.2f, text=%q)", dup.ID, sim, dup.FactText)
		if err = h.store.ReinforceFact(ctx, dup.ID); err != nil {
			RecordOperation("store", "error", time.Since(start).Seconds())
			return MemoryStoreOutput{}, oops.In(errDomain).Wrapf(err, "failed to reinforce duplicate fact")
		}
		RecordFactStored("reinforced")
		RecordOperation("store", "success", time.Since(start).Seconds())
		return MemoryStoreOutput{
			Status:  statusSuccess,
			FactID:  dup.ID,
			Action:  "reinforced",
			Message: "Fact reinforced successfully.",
		}, nil
	}

	// 3. Insert new fact
	var id int64
	if strings.TrimSpace(input.SourceThreadID) != "" {
		id, err = h.store.InsertFactWithProvenance(ctx, factText, emb, sourceAgent, input.SourceThreadID, nil)
	} else {
		id, err = h.store.InsertFact(ctx, factText, emb, sourceAgent)
	}
	if err != nil {
		RecordOperation("store", "error", time.Since(start).Seconds())
		return MemoryStoreOutput{}, oops.In(errDomain).Wrapf(err, "failed to insert fact")
	}

	RecordFactStored(factActionInserted)
	RecordOperation("store", "success", time.Since(start).Seconds())
	if h.hindsightStoreHook != nil {
		h.hindsightStoreHook(ctx, id, factActionInserted, factText, sourceAgent, input.SourceThreadID)
	}
	return MemoryStoreOutput{
		Status:  statusSuccess,
		FactID:  id,
		Action:  factActionInserted,
		Message: "Fact inserted successfully.",
	}, nil
}

func (h *ToolHandler) storeDirectHindsight(ctx context.Context, cfg config.HindsightConfig, factText, sourceAgent string, input FactInput) (MemoryStoreOutput, error) {
	client := h.getHindsightClient(cfg)
	now := time.Now().UTC()
	// Use a non-"memory_store:fact:" document_id so HindsightRetainService's legacy Postgres
	// provenance check (shouldDropStaleMemoryStoreRetain) never drops direct Hindsight retains.
	docID := hindsightDirectDocPrefix + uuid.NewString()
	bankID, domain := resolveHindsightBank(cfg, "", input.SourceThreadID)
	baseContext := "Explicit memory_store save"
	if th := strings.TrimSpace(input.SourceThreadID); th != "" {
		baseContext = "Explicit memory_store save in thread " + th
	}
	normAgent := config.NormalizeStack(sourceAgent)
	req := HindsightRetainRequest{
		BaseURL:        cfg.URL,
		BankID:         bankID,
		Source:         hindsightSourceMemoryStore,
		DocumentID:     docID,
		SendKeyBase:    docID,
		IdempotencyKey: docID,
		Items: []HindsightRetainItem{
			{
				Content:    factText,
				Context:    withHindsightSpeakerContextForAgent(cfg, sourceAgent, baseContext),
				Timestamp:  now.Format(time.RFC3339),
				DocumentID: docID,
				Tags: []string{
					"source:" + hindsightSourceMemoryStore,
					"agent:" + normAgent,
					"domain:" + domain,
				},
			},
		},
	}

	retainCtx, cancel := context.WithTimeout(ctx, cfg.Timeout())
	defer cancel()
	res, err := client.Retain(retainCtx, bankID, req)
	if err != nil {
		return MemoryStoreOutput{}, oops.In(errDomain).With("bank_id", bankID, "document_id", docID).Wrapf(err, "failed to retain memory directly in hindsight")
	}
	if res.Kind != HindsightRetainOK {
		return MemoryStoreOutput{}, oops.In(errDomain).With("bank_id", bankID, "document_id", docID, "kind", res.Kind, "status_code", res.StatusCode).Errorf("hindsight retain did not succeed (%s): %s", res.Kind, res.Message)
	}
	msg := "Memory retained directly in Hindsight (" + docID + ")."
	if input.SupersedesID > 0 {
		msg = "Memory update retained directly in Hindsight (" + docID + "); legacy supersedes_id is ignored when Hindsight is enabled."
	}
	return MemoryStoreOutput{
		Status:  statusSuccess,
		FactID:  0,
		Action:  "retained",
		Message: msg,
	}, nil
}

// GetFacts retrieves paginated facts matching the filter from Hindsight when enabled, otherwise Postgres.
func (h *ToolHandler) GetFacts(ctx context.Context, filter store.FactsFilter) (*store.FactsResult, error) {
	hsCfg := h.hindsightConfigSnapshot()
	if hsCfg.Enabled {
		return h.listHindsightFacts(ctx, hsCfg, filter)
	}
	return h.store.GetFactsPaginated(ctx, filter)
}

func (h *ToolHandler) listHindsightFacts(ctx context.Context, cfg config.HindsightConfig, filter store.FactsFilter) (*store.FactsResult, error) {
	client := h.getHindsightClient(cfg)
	limit := filter.Limit
	if limit <= 0 {
		limit = hindsightDefaultListLimit
	}
	if limit > hindsightMaxListLimit {
		limit = hindsightMaxListLimit
	}
	offset := max(0, filter.Offset)
	query := strings.TrimSpace(filter.Query)
	banks := hindsightReadBanks(cfg)
	fallbackAgent := h.defaultAgent()

	callCtx, cancel := context.WithTimeout(ctx, hindsightReadTimeout)
	defer cancel()

	items, total, err := h.fetchHindsightMemoryItems(callCtx, client, banks, query, limit, offset)
	if err != nil {
		return nil, err
	}

	facts := make([]store.Fact, 0, len(items))
	for _, item := range items {
		text := strings.TrimSpace(item.Text)
		createdAt := parseHindsightTime(item.CreatedAt, item.MentionedAt)
		lastAt := parseHindsightTime(item.MentionedAt, item.CreatedAt)
		facts = append(facts, store.Fact{
			ID:               stableHindsightFactID(item.ID, text),
			FactText:         text,
			CreatedAt:        createdAt,
			LastReinforcedAt: lastAt,
			ReinforceCount:   1,
			SourceAgent:      extractAgentFromHindsightTags(item.Tags, fallbackAgent),
			SourceThreadID:   strings.TrimSpace(item.DocumentID),
		})
	}
	return &store.FactsResult{
		Facts:  facts,
		Total:  total,
		Limit:  limit,
		Offset: offset,
		Status: "ok",
	}, nil
}

func (*ToolHandler) fetchHindsightMemoryItems(ctx context.Context, client HindsightClient, banks []string, query string, limit, offset int) ([]HindsightMemoryItem, int, error) {
	if len(banks) == 1 {
		res, err := client.ListMemories(ctx, banks[0], HindsightListMemoriesRequest{
			Type:   hindsightTypeObservation,
			Query:  query,
			Limit:  limit,
			Offset: offset,
		})
		if err != nil {
			return nil, 0, oops.In(errDomain).With("bank_id", banks[0]).Wrapf(err, "failed to list hindsight observations")
		}
		return res.Items, res.Total, nil
	}
	need := offset + limit
	seen := make(map[string]struct{})
	merged := make([]HindsightMemoryItem, 0)
	total := 0
	for _, bankID := range banks {
		bankItems, bankTotal, dupes, err := fetchAllHindsightBankItems(ctx, client, bankID, query, need, seen)
		if err != nil {
			return nil, 0, err
		}
		merged = append(merged, bankItems...)
		total += max(0, bankTotal-dupes)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		ti := parseHindsightTime(merged[i].CreatedAt, merged[i].MentionedAt)
		tj := parseHindsightTime(merged[j].CreatedAt, merged[j].MentionedAt)
		return ti.After(tj)
	})
	if offset >= len(merged) {
		return nil, total, nil
	}
	end := min(offset+limit, len(merged))
	return merged[offset:end], total, nil
}

func fetchAllHindsightBankItems(ctx context.Context, client HindsightClient, bankID, query string, need int, seen map[string]struct{}) ([]HindsightMemoryItem, int, int, error) {
	var collected []HindsightMemoryItem
	bankTotal := 0
	dupes := 0
	for bankOffset := 0; bankOffset < need; {
		pageLimit := min(need-bankOffset, hindsightMaxListLimit)
		res, err := client.ListMemories(ctx, bankID, HindsightListMemoriesRequest{
			Type:   hindsightTypeObservation,
			Query:  query,
			Limit:  pageLimit,
			Offset: bankOffset,
		})
		if err != nil {
			return nil, 0, 0, oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "failed to list hindsight observations")
		}
		bankTotal = res.Total
		for _, item := range res.Items {
			key := strings.TrimSpace(item.ID)
			if key == "" {
				key = strings.TrimSpace(item.Text)
			}
			if _, exists := seen[key]; exists {
				dupes++
				continue
			}
			seen[key] = struct{}{}
			collected = append(collected, item)
		}
		bankOffset += len(res.Items)
		if len(res.Items) == 0 || len(res.Items) < pageLimit || (res.Total > 0 && bankOffset >= res.Total) {
			break
		}
	}
	return collected, bankTotal, dupes, nil
}

func (h *ToolHandler) fetchHindsightObservationTotal(ctx context.Context, cfg config.HindsightConfig) (int, error) {
	client := h.getHindsightClient(cfg)
	callCtx, cancel := context.WithTimeout(ctx, hindsightMetricsTimeout)
	defer cancel()
	total := 0
	for _, bankID := range hindsightReadBanks(cfg) {
		stats, err := client.Stats(callCtx, bankID)
		if err != nil {
			return 0, oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "failed to load hindsight bank stats")
		}
		if stats.NodesByFactType != nil {
			total += stats.NodesByFactType[hindsightTypeObservation]
		} else {
			total += stats.TotalNodes
		}
	}
	return total, nil
}

// GetEntityGraph returns the full relational entity graph snapshot.
func (h *ToolHandler) GetEntityGraph(ctx context.Context) (*store.EntityGraphSnapshot, error) {
	snap, err := h.store.GetEntityGraphSnapshot(ctx)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to load entity graph")
	}
	return snap, nil
}

// MemoryExplain returns provenance details for a fact ID or the top matching fact for a query.
func (h *ToolHandler) MemoryExplain(ctx context.Context, args MemoryExplainArgs) (MemoryExplainOutput, error) {
	start := time.Now()
	factID := args.FactID
	query := strings.TrimSpace(args.Query)
	if factID <= 0 && query == "" {
		RecordOperation("explain", "error", time.Since(start).Seconds())
		return MemoryExplainOutput{}, oops.In(errDomain).Errorf("either 'fact_id' or 'query' is required")
	}

	hsCfg := h.hindsightConfigSnapshot()
	if hsCfg.Enabled {
		out, hsErr := h.explainHindsightObservation(ctx, hsCfg, factID, query)
		if hsErr != nil {
			RecordOperation("explain", "error", time.Since(start).Seconds())
			return MemoryExplainOutput{}, hsErr
		}
		RecordOperation("explain", "success", time.Since(start).Seconds())
		return out, nil
	}

	if factID <= 0 {
		searchOut, err := h.MemorySearch(ctx, MemorySearchArgs{Query: query, Limit: 1})
		if err != nil {
			RecordOperation("explain", "error", time.Since(start).Seconds())
			return MemoryExplainOutput{}, err
		}
		if len(searchOut.Facts) == 0 {
			RecordOperation("explain", "error", time.Since(start).Seconds())
			return MemoryExplainOutput{}, oops.In(errDomain).Wrapf(store.ErrFactNotFound, "no matching fact found for query")
		}
		factID = searchOut.Facts[0].ID
	}

	prov, err := h.store.GetFactProvenance(ctx, factID)
	if err != nil {
		RecordOperation("explain", "error", time.Since(start).Seconds())
		if errors.Is(err, store.ErrFactNotFound) {
			return MemoryExplainOutput{}, oops.In(errDomain).With("fact_id", factID).Wrapf(err, "fact not found")
		}
		return MemoryExplainOutput{}, oops.In(errDomain).With("fact_id", factID).Wrapf(err, "failed to load fact provenance")
	}

	RecordOperation("explain", "success", time.Since(start).Seconds())
	return MemoryExplainOutput{
		Fact:              prov.Fact,
		SupersessionChain: prov.SupersessionChain,
		LinkedEntities:    prov.LinkedEntities,
	}, nil
}

func (h *ToolHandler) explainHindsightObservation(ctx context.Context, cfg config.HindsightConfig, factID int64, query string) (MemoryExplainOutput, error) {
	if query == "" {
		return MemoryExplainOutput{}, oops.In(errDomain).With("fact_id", factID).Errorf("legacy integer fact_id %d is not supported when Hindsight memory is enabled; pass 'query' instead", factID)
	}
	items, err := h.recallHindsightObservationsRaw(ctx, cfg, query, hindsightReadTimeout)
	if err != nil {
		return MemoryExplainOutput{}, err
	}
	if len(items) == 0 {
		return MemoryExplainOutput{}, oops.In(errDomain).Wrapf(store.ErrFactNotFound, "no matching observation found for query")
	}
	top := items[0]
	text := strings.TrimSpace(top.Text)
	createdAt := parseHindsightTime(top.OccurredAt, top.MentionedAt)
	lastAt := parseHindsightTime(top.MentionedAt, top.OccurredAt)
	return MemoryExplainOutput{
		Fact: store.Fact{
			ID:               stableHindsightFactID(top.ID, text),
			FactText:         text,
			CreatedAt:        createdAt,
			LastReinforcedAt: lastAt,
			ReinforceCount:   1,
			SourceAgent:      extractAgentFromHindsightTags(top.Tags, h.defaultAgent()),
			SourceThreadID:   strings.TrimSpace(top.DocumentID),
		},
		SupersessionChain: []store.Fact{},
		LinkedEntities:    []store.EntityFact{},
		HindsightID:       strings.TrimSpace(top.ID),
		ObservationType:   strings.TrimSpace(top.Type),
		Context:           strings.TrimSpace(top.Context),
		DocumentID:        strings.TrimSpace(top.DocumentID),
		Tags:              top.Tags,
		Entities:          top.Entities,
		Message:           "Provenance served from Hindsight observation memory.",
	}, nil
}

// MatchEntities matches entities in inbound text and formats a compact relationship context block.
// When memoryQueryText is non-nil, pre-turn memory gating, eager query embedding, and durable fact
// retrieval use its trimmed value instead of text (so callers can keep author names out of the
// memory gate while still matching entities against them); nil falls back to text.
// When includeMemory is true and the memory query passes shouldRetrievePreTurnMemory, it eagerly
// generates one query embedding to rank matched entity facts and retrieve durable facts clearing
// matchMemoryMinScore for pre-turn memory injection; shorter/low-signal turns skip durable fact
// retrieval and embed trimmed text lazily only if an entity matches and the memory query is
// non-empty (preserving author-signal fact ranking). When includeMemory is false, it stays
// entity-only with zero Ollama calls.
func (h *ToolHandler) MatchEntities(ctx context.Context, text string, includeMemory bool, excludeEntities []string, memoryQueryText *string) (MatchEntitiesOutput, error) {
	trimmed := strings.TrimSpace(text)
	memoryQuery := trimmed
	if memoryQueryText != nil {
		memoryQuery = strings.TrimSpace(*memoryQueryText)
	}
	retrieveMemory := includeMemory && shouldRetrievePreTurnMemory(memoryQuery)
	var emb []float32
	var embedFn func(context.Context) []float32
	if retrieveMemory {
		emb = h.embedQueryWithFallback(ctx, memoryQuery, "entities_match")
		embedFn = func(context.Context) []float32 { return emb }
	} else if includeMemory && memoryQuery != "" {
		embedFn = func(embedCtx context.Context) []float32 {
			return h.embedQueryWithFallback(embedCtx, trimmed, "entities_match")
		}
	}
	entities, matchedAliases, err := h.store.MatchEntitiesWithAliases(ctx, text, excludeEntities, embedFn)
	if err != nil {
		return MatchEntitiesOutput{Entities: []store.MatchedEntity{}}, oops.In(errDomain).Wrapf(err, "failed to match entities")
	}
	if entities == nil {
		entities = []store.MatchedEntity{}
	}
	out := MatchEntitiesOutput{
		Entities: entities,
		Context:  store.FormatRelationshipContext(entities),
	}
	if len(matchedAliases) > 0 {
		out.MatchedAliases = matchedAliases
	}
	if retrieveMemory {
		out.MemoryContext, out.MemoryCount = h.retrievePreTurnMemory(ctx, emb, memoryQuery)
	}
	return out, nil
}

func (h *ToolHandler) retrievePreTurnMemory(ctx context.Context, emb []float32, memoryQuery string) (string, int) {
	hsCfg := h.hindsightConfigSnapshot()
	if hsCfg.Enabled {
		items, memErr := h.recallHindsightObservationsRaw(ctx, hsCfg, memoryQuery, hindsightPreTurnTimeout)
		if memErr != nil {
			slog.WarnContext(ctx, "[Memory] Hindsight recall failed during entity match; continuing without retrieved memory", "error", memErr)
			return "", 0
		}
		facts := h.mapHindsightRecallItems(items, matchMemoryLimit, hindsightPreTurnMinScore)
		if len(facts) == 0 {
			return "", 0
		}
		lines := make([]string, 0, len(facts))
		for _, f := range facts {
			lines = append(lines, fmt.Sprintf("- [id:%d] %s", f.ID, f.FactText))
		}
		return strings.Join(lines, "\n"), len(facts)
	}
	candidates, memErr := h.store.SearchCandidateFacts(ctx, emb, memoryQuery, matchMemoryCandLimit, matchMemoryMinScore)
	if memErr != nil {
		slog.WarnContext(ctx, "[Memory] Fact retrieval failed during entity match; continuing without retrieved memory", "error", memErr)
		return "", 0
	}
	scored := MMRSelect(candidates, 0.85, matchMemoryLimit)
	return formatRetrievedMemoryLines(scored), len(scored)
}

// MemoryEntities queries the relational entity graph by optional name/alias/summary substring or kind.
func (h *ToolHandler) MemoryEntities(ctx context.Context, args MemoryEntitiesArgs) (MemoryEntitiesOutput, error) {
	start := time.Now()
	query := strings.TrimSpace(args.Query)
	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	entities, err := h.store.QueryEntities(ctx, store.EntityQueryFilter{
		Query:      query,
		Kind:       kind,
		Limit:      limit,
		FactsLimit: args.FactsLimit,
	})
	if err != nil {
		RecordOperation("entities", "error", time.Since(start).Seconds())
		return MemoryEntitiesOutput{Entities: []store.MatchedEntity{}}, oops.In(errDomain).Wrapf(err, "failed to query entities")
	}
	if entities == nil {
		entities = []store.MatchedEntity{}
	}

	RecordOperation("entities", "success", time.Since(start).Seconds())
	return MemoryEntitiesOutput{
		Entities: entities,
		Count:    len(entities),
		Context:  store.FormatRelationshipContext(entities),
	}, nil
}
