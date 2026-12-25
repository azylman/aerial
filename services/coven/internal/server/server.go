package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	restate "github.com/restatedev/sdk-go"
	ingress "github.com/restatedev/sdk-go/ingress"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	mcpserver "github.com/azylman/aerial/pkg/mcpkit/server"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// BackfillHooks configures the Restate ingress hooks for /admin/email-backfill.
type BackfillHooks struct {
	Start  func(ctx context.Context, req StartBackfillRequest, requestID string) (EmailBackfillStatus, error)
	Status func(ctx context.Context) (EmailBackfillStatus, error)
	Cancel func(ctx context.Context, requestID string) (EmailBackfillStatus, error)
}

// RelationshipBackfillHooks configures the Restate ingress hooks for /admin/relationships-backfill.
type RelationshipBackfillHooks struct {
	Start  func(ctx context.Context, req StartRelationshipBackfillRequest, requestID string) (RelationshipBackfillState, error)
	Status func(ctx context.Context) (RelationshipBackfillState, error)
	Cancel func(ctx context.Context, requestID string) (RelationshipBackfillState, error)
}

// HindsightBackfillHooks configures the Restate ingress hooks for /admin/hindsight-backfill.
type HindsightBackfillHooks struct {
	Start  func(ctx context.Context, req StartHindsightBackfillRequest, requestID string) (HindsightBackfillStatus, error)
	Status func(ctx context.Context) (HindsightBackfillStatus, error)
	Cancel func(ctx context.Context, requestID string) (HindsightBackfillStatus, error)
}

// Server encapsulates the Streamable HTTP MCP server and auxiliary HTTP endpoints.
type Server struct {
	handler                   *ToolHandler
	mcpServer                 *mcp.Server
	opts                      *mcp.StreamableHTTPOptions
	streamHandler             http.Handler
	role                      string
	stack                     string
	auth                      *k8sauth.Authenticator
	extractFn                 func(ctx context.Context, threadID, requestID string) error
	llmClient                 LLMClientFunc
	startBackfillFn           func(ctx context.Context, req StartBackfillRequest, requestID string) (EmailBackfillStatus, error)
	statusBackfillFn          func(ctx context.Context) (EmailBackfillStatus, error)
	cancelBackfillFn          func(ctx context.Context, requestID string) (EmailBackfillStatus, error)
	startRelBackfillFn        func(ctx context.Context, req StartRelationshipBackfillRequest, requestID string) (RelationshipBackfillState, error)
	statusRelBackfillFn       func(ctx context.Context) (RelationshipBackfillState, error)
	cancelRelBackfillFn       func(ctx context.Context, requestID string) (RelationshipBackfillState, error)
	startHindsightBackfillFn  func(ctx context.Context, req StartHindsightBackfillRequest, requestID string) (HindsightBackfillStatus, error)
	statusHindsightBackfillFn func(ctx context.Context) (HindsightBackfillStatus, error)
	cancelHindsightBackfillFn func(ctx context.Context, requestID string) (HindsightBackfillStatus, error)
	metricsMu                 sync.Mutex
	factsTotalUpdatedAt       time.Time
}

// serverInstructions is sent on initialize so clients that defer tool schemas
// still learn the search-then-store workflow and correction semantics.
const serverInstructions = `Run memory_search before memory_store; facts carry the fact IDs other tools take, and entity_facts contains matching entity dossier facts.
memory_store already dedupes: text at >= 0.85 cosine similarity to an existing fact only reinforces that fact and keeps its old wording. So to correct or update a fact, call memory_store with supersedes_id set to the ID from memory_search; that rewrites it in place. Do not forget + store, which loses reinforcement history and may still collide with a neighbor.
Use memory_explain with a fact_id or query to inspect a fact's provenance, reinforcement history, supersession chain, and linked entities.
Use memory_entities to query the relational entity graph (people, places, devices, aliases, relationships, and linked facts with facts_limit) by name/text or kind.
Never store secrets, tokens or credentials, including in supersedes_id updates (they skip the admission gate).`

const hindsightServerInstructions = `Run memory_search before memory_store to recall synthesized observations and linked entity_facts dossiers.
memory_store retains durable facts directly into Hindsight as a new observation source; it does not rewrite existing memories by ID (supersedes_id is ignored when Hindsight is enabled).
Use memory_explain with a query (not a legacy integer fact_id) to inspect observation provenance, context, tags, and linked entities.
Use memory_entities to query the relational entity graph (people, places, devices, aliases, relationships, and linked facts with facts_limit) by name/text or kind.
Never store secrets, tokens, or credentials.`

// NewServer creates and initializes the Server.
// extractFn runs one thread's extraction for POST /admin/extract (CovenThread via Restate ingress).
func NewServer(handler *ToolHandler, extractFn func(ctx context.Context, threadID, requestID string) error) *Server {
	if handler == nil {
		panic("server: handler cannot be nil")
	}

	opts := &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	}

	instructions := serverInstructions
	if handler.hindsightConfig != nil && handler.hindsightConfigSnapshot().Enabled {
		instructions = hindsightServerInstructions
	}

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "coven",
		Version: "1.0.0",
	}, &mcp.ServerOptions{Instructions: instructions})

	var auth *k8sauth.Authenticator
	stack := config.DefaultStack
	if handler.cfg != nil {
		if handler.cfg.Auth.Enabled {
			auth = k8sauth.NewAuthenticator(handler.cfg.Auth)
		}
		stack = handler.cfg.EffectiveStack()
	}

	s := &Server{
		handler:   handler,
		mcpServer: mcpServer,
		opts:      opts,
		role:      handler.Role(),
		stack:     stack,
		auth:      auth,
		extractFn: extractFn,
	}
	s.registerTools()

	s.streamHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return s.mcpServer
	}, s.opts)

	return s
}

// SetBackfillHooks configures the Restate ingress hooks used by /admin/email-backfill.
func (s *Server) SetBackfillHooks(hooks BackfillHooks) {
	s.startBackfillFn = hooks.Start
	s.statusBackfillFn = hooks.Status
	s.cancelBackfillFn = hooks.Cancel
}

// SetRelationshipBackfillHooks configures the Restate ingress hooks used by /admin/relationships-backfill.
func (s *Server) SetRelationshipBackfillHooks(hooks RelationshipBackfillHooks) {
	s.startRelBackfillFn = hooks.Start
	s.statusRelBackfillFn = hooks.Status
	s.cancelRelBackfillFn = hooks.Cancel
}

// SetHindsightBackfillHooks configures the Restate ingress hooks used by /admin/hindsight-backfill.
func (s *Server) SetHindsightBackfillHooks(hooks HindsightBackfillHooks) {
	s.startHindsightBackfillFn = hooks.Start
	s.statusHindsightBackfillFn = hooks.Status
	s.cancelHindsightBackfillFn = hooks.Cancel
}

// SetLLMClient configures the LLM client used by admin consolidation endpoints.
func (s *Server) SetLLMClient(fn LLMClientFunc) {
	s.llmClient = fn
}

func (s *Server) authEnabled() bool {
	return s.auth != nil && s.auth.Enabled()
}

func (s *Server) registerTools() {
	hsEnabled := s.handler.hindsightConfig != nil && s.handler.hindsightConfigSnapshot().Enabled
	searchDesc := "Perform cosine similarity + IDF-BM25 hybrid search with MMR diversity re-ranking over persisted semantic facts and linked entity_facts dossiers (entity_facts IDs are separate from facts IDs)."
	storeDesc := "Persist, update, or reinforce a semantic fact in long-term memory. Subject to admission gate constraints (15 to 300 characters, standalone third-person durable fact, no URLs, markdown code blocks, or ephemeral turn chatter). Facts with >=0.85 cosine similarity to an existing memory automatically reinforce it."
	explainDesc := "Explain provenance for a stored fact by fact_id or top matching query: timestamps, reinforcement count, source agent/thread, supersession chain, and linked entities."
	if hsEnabled {
		searchDesc = "Recall synthesized Hindsight observations and linked entity_facts dossiers (returned fact IDs are synthetic hashes for display only)."
		storeDesc = "Retain a durable fact directly in Hindsight. Subject to the admission gate. Corrections are retained as new observations and do not rewrite existing memories by ID (supersedes_id is ignored)."
		explainDesc = "Explain provenance for the top matching Hindsight observation by query (legacy integer fact_id lookups are not supported when Hindsight is enabled)."
	}

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "memory_search",
		Description: searchDesc,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args MemorySearchArgs) (*mcp.CallToolResult, MemorySearchOutput, error) {
		if s.authEnabled() {
			caller, _ := k8sauth.CallerFromContext(ctx)
			if err := s.auth.Authorize(ctx, caller, "memories", "get", ""); err != nil {
				return nil, MemorySearchOutput{}, err
			}
		}
		out, err := s.handler.MemorySearch(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "memory_store",
		Description: storeDesc,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args MemoryStoreArgs) (*mcp.CallToolResult, MemoryStoreOutput, error) {
		if s.authEnabled() {
			caller, _ := k8sauth.CallerFromContext(ctx)
			resolved, err := s.auth.AuthorizeTarget(ctx, caller, "memories", "create", args.TargetAgent)
			if err != nil {
				return nil, MemoryStoreOutput{}, err
			}
			args.TargetAgent = resolved
		}
		out, err := s.handler.MemoryStore(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "memory_explain",
		Description: explainDesc,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args MemoryExplainArgs) (*mcp.CallToolResult, MemoryExplainOutput, error) {
		if s.authEnabled() {
			caller, _ := k8sauth.CallerFromContext(ctx)
			if err := s.auth.Authorize(ctx, caller, "memories", "get", ""); err != nil {
				return nil, MemoryExplainOutput{}, err
			}
		}
		out, err := s.handler.MemoryExplain(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "memory_entities",
		Description: "Query the relational entity graph by optional name/alias/summary substring, entity kind, and optional facts_limit (per-entity linked facts cap), returning matching entities with their relationships and linked facts.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args MemoryEntitiesArgs) (*mcp.CallToolResult, MemoryEntitiesOutput, error) {
		if s.authEnabled() {
			caller, _ := k8sauth.CallerFromContext(ctx)
			if err := s.auth.Authorize(ctx, caller, "memories", "get", ""); err != nil {
				return nil, MemoryEntitiesOutput{}, err
			}
		}
		out, err := s.handler.MemoryEntities(ctx, args)
		return nil, out, err
	})
}

// Routes constructs the HTTP router.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("coven"))
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/admin/extract", s.handleAdminExtract)

	if strings.EqualFold(s.role, "extractor") {
		return s.auth.Middleware(k8sauth.DefaultExemptPaths...)(mux)
	}

	mux.HandleFunc("/admin/email-backfill", s.handleAdminEmailBackfill)
	mux.HandleFunc("/admin/relationships-backfill", s.handleAdminRelationshipsBackfill)
	mux.HandleFunc("/admin/hindsight-backfill", s.handleAdminHindsightBackfill)
	mux.HandleFunc("/admin/consolidate-edges", s.handleAdminConsolidateEdges)
	mux.HandleFunc("/admin/consolidate-entities", s.handleAdminConsolidateEntities)
	mux.HandleFunc("/admin/consolidate-entity-facts", s.handleAdminConsolidateEntityFacts)
	mux.HandleFunc("/admin/prune-entity-facts", s.handleAdminPruneEntityFacts)
	mux.HandleFunc("/facts", s.handleFacts)
	mux.HandleFunc("/entities/match", s.handleEntitiesMatch)
	mux.HandleFunc("/entities/graph", s.handleEntitiesGraph)
	mux.HandleFunc("/alignment/active", s.handleAlignmentActive)
	mux.HandleFunc("/ideas", s.handleIdeas)
	mux.HandleFunc("/ideas/{id}/status", s.handleIdeaStatus)

	mcpHandler := http.HandlerFunc(s.handleMCP)
	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/sse", mcpHandler)
	mux.Handle("/", mcpHandler)

	return s.auth.Middleware(k8sauth.DefaultExemptPaths...)(tracing.Middleware("coven", mux))
}

func (*Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	httpkit.WriteResponse(w, r, "coven", []byte(`{"status":"ok"}`))
}

// handleFacts serves paginated facts (from Hindsight observations when hindsight.enabled is true)
// while preserving the store.FactsResult JSON shape expected by console /api/facts and eri /status.
func (s *Server) handleFacts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "memories", "get", ""); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	q := r.URL.Query().Get("q")
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil {
		limit = 0
	}
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil {
		offset = 0
	}

	filter := store.FactsFilter{
		Query:  q,
		Limit:  limit,
		Offset: offset,
	}

	res, err := s.handler.GetFacts(r.Context(), filter)
	if err != nil {
		log.Printf("[coven] error getting facts: %v", err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(res); err != nil {
		log.Printf("[coven] json encode error: %v", err)
	}
}

func (s *Server) handleEntitiesGraph(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "memories", "get", ""); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	snap, err := s.handler.GetEntityGraph(r.Context())
	if err != nil {
		log.Printf("[coven] error getting entity graph: %v", err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(snap); err != nil {
		log.Printf("[coven] json encode error: %v", err)
	}
}

// handleEntitiesMatch returns matched entities, relationship context, and matched_aliases only.
// Pre-turn memory recall is owned exclusively by eri's Hindsight live recall; all deployments
// must configure hindsight.live_recall: true alongside hindsight.url and hindsight.bank_id
// (verified for aerial, miorine, and suletta configs).
func (s *Server) handleEntitiesMatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "memories", "get", ""); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	var req struct {
		Text            string   `json:"text"`
		ExcludeEntities []string `json:"exclude_entities,omitempty"`
	}
	if r.Body == nil || json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		http.Error(w, `{"error":"text is required"}`, http.StatusBadRequest)
		return
	}

	res, err := s.handler.MatchEntities(r.Context(), req.Text, req.ExcludeEntities)
	if err != nil {
		log.Printf("[coven] error matching entities: %v", err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(res); err != nil {
		log.Printf("[coven] json encode error: %v", err)
	}
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	mcpserver.ServeMCPStream(w, r, s.streamHandler, "Aerial Memory MCP Server (Streamable HTTP) Ready\n", "memory_memory_", "memory_")
}

func (s *Server) handleAdminExtract(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "memories", "update", ""); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	threadID := strings.TrimSpace(r.URL.Query().Get("thread_id"))
	requestID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if threadID == "" && r.Body != nil {
		var body struct {
			ThreadID  string `json:"thread_id"`
			RequestID string `json:"request_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			threadID = strings.TrimSpace(body.ThreadID)
			if requestID == "" {
				requestID = strings.TrimSpace(body.RequestID)
			}
		}
	}

	if threadID == "" {
		http.Error(w, `{"error":"thread_id is required"}`, http.StatusBadRequest)
		return
	}

	if err := s.extractFn(r.Context(), threadID, requestID); err != nil {
		log.Printf("[coven] admin extract error: %v", err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	httpkit.WriteResponse(w, r, "coven", []byte(`{"status":"ok"}`))
}

func (s *Server) serveAdminConsolidation(
	w http.ResponseWriter,
	r *http.Request,
	label string,
	configured bool,
	run func(ctx context.Context, force bool) (any, error),
) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "memories", "update", ""); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	if !configured {
		http.Error(w, fmt.Sprintf(`{"error":"%s consolidation is not configured"}`, label), http.StatusServiceUnavailable)
		return
	}

	force := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "true")
	resp, err := run(r.Context(), force)
	if err != nil {
		log.Printf("[coven] admin consolidate %s error: %v", label, err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	writeJSON(w, resp)
}

func (s *Server) handleAdminConsolidateEdges(w http.ResponseWriter, r *http.Request) {
	configured := s.handler != nil && s.handler.store != nil && s.handler.ollama != nil
	s.serveAdminConsolidation(w, r, "edge", configured, func(ctx context.Context, force bool) (any, error) {
		count, err := ConsolidateEntityEdgesWithOptions(ctx, s.handler.store, s.handler.ollama, s.llmClient, force)
		if err != nil {
			return nil, err
		}
		return struct {
			MergedEdges int `json:"merged_edges"`
		}{
			MergedEdges: count,
		}, nil
	})
}

func (s *Server) handleAdminConsolidateEntities(w http.ResponseWriter, r *http.Request) {
	configured := s.handler != nil && s.handler.store != nil && s.llmClient != nil
	s.serveAdminConsolidation(w, r, "entity", configured, func(ctx context.Context, force bool) (any, error) {
		count, err := ConsolidateEntitiesWithOptions(ctx, s.handler.store, s.llmClient, force)
		if err != nil {
			return nil, err
		}
		return struct {
			Applied int `json:"applied"`
		}{
			Applied: count,
		}, nil
	})
}

func (s *Server) handleAdminConsolidateEntityFacts(w http.ResponseWriter, r *http.Request) {
	configured := s.handler != nil && s.handler.store != nil && s.handler.ollama != nil && s.llmClient != nil
	s.serveAdminConsolidation(w, r, "entity facts", configured, func(ctx context.Context, force bool) (any, error) {
		count, err := ConsolidateEntityFactsWithOptions(ctx, s.handler.store, s.handler.ollama, s.llmClient, force)
		if err != nil {
			return nil, err
		}
		return struct {
			MergedEntityFacts int `json:"merged_entity_facts"`
		}{
			MergedEntityFacts: count,
		}, nil
	})
}

func (s *Server) handleAdminPruneEntityFacts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if !s.authorizeMemories(w, r, "update") {
		return
	}

	if s.handler == nil || s.handler.store == nil || s.llmClient == nil {
		http.Error(w, `{"error":"entity fact pruning is not configured"}`, http.StatusServiceUnavailable)
		return
	}

	var req PruneEntityFactsRequest
	if r.Body != nil && r.ContentLength != 0 {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, http.ErrBodyReadAfterClose) && !errors.Is(err, io.EOF) {
			http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
			return
		}
	}

	dryRun := true
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}

	res, err := PruneEntityFacts(r.Context(), s.handler.store, s.llmClient, PruneEntityFactsOptions{
		DryRun:      dryRun,
		EntityID:    req.EntityID,
		EntityName:  req.EntityName,
		BatchSize:   req.BatchSize,
		MaxFacts:    req.MaxFacts,
		Offset:      req.Offset,
		SampleLimit: req.SampleLimit,
	})
	if err != nil {
		log.Printf("[coven] admin prune entity facts error: %v", err)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		if encErr := json.NewEncoder(w).Encode(struct {
			PruneEntityFactsResult

			Error string `json:"error"`
		}{
			PruneEntityFactsResult: res,
			Error:                  err.Error(),
		}); encErr != nil {
			log.Printf("[coven] json encode error: %v", encErr)
		}
		return
	}

	writeJSON(w, res)
}

type backfillEndpoint[StartReq, Resp any] struct {
	label    string
	start    func(ctx context.Context, req StartReq, requestID string) (Resp, error)
	status   func(ctx context.Context) (Resp, error)
	cancel   func(ctx context.Context, requestID string) (Resp, error)
	validate func(StartReq) error
}

func (s *Server) serveBackfillEndpoint[StartReq, Resp any](w http.ResponseWriter, r *http.Request, ep backfillEndpoint[StartReq, Resp]) {
	switch r.Method {
	case http.MethodPost:
		if !s.authorizeMemories(w, r, "update") {
			return
		}
		var req StartReq
		if r.Body != nil && r.ContentLength != 0 {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, http.ErrBodyReadAfterClose) && err.Error() != "EOF" {
				http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
				return
			}
		}
		if ep.validate != nil {
			if err := ep.validate(req); err != nil {
				http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
				return
			}
		}
		requestID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		s.invokeBackfillAction(w, r, ep.label, "start", ep.start != nil, func(ctx context.Context) (Resp, error) {
			return ep.start(ctx, req, requestID)
		})
	case http.MethodGet:
		if !s.authorizeMemories(w, r, "get") {
			return
		}
		s.invokeBackfillAction(w, r, ep.label, "status", ep.status != nil, ep.status)
	case http.MethodDelete:
		if !s.authorizeMemories(w, r, "delete") {
			return
		}
		requestID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		s.invokeBackfillAction(w, r, ep.label, "cancel", ep.cancel != nil, func(ctx context.Context) (Resp, error) {
			return ep.cancel(ctx, requestID)
		})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

func (*Server) invokeBackfillAction[Resp any](w http.ResponseWriter, r *http.Request, label, action string, configured bool, fn func(context.Context) (Resp, error)) {
	if !configured {
		http.Error(w, fmt.Sprintf(`{"error":"%s backfill is not configured"}`, label), http.StatusServiceUnavailable)
		return
	}
	status, err := fn(r.Context())
	if err != nil {
		code := restateHTTPStatus(err)
		log.Printf("[coven] admin %s backfill %s error (%d): %v", label, action, code, err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), code)
		return
	}
	writeJSON(w, status)
}

func (s *Server) handleAdminEmailBackfill(w http.ResponseWriter, r *http.Request) {
	s.serveBackfillEndpoint(w, r, backfillEndpoint[StartBackfillRequest, EmailBackfillStatus]{
		label:  "email",
		start:  s.startBackfillFn,
		status: s.statusBackfillFn,
		cancel: s.cancelBackfillFn,
	})
}

func (s *Server) handleAdminRelationshipsBackfill(w http.ResponseWriter, r *http.Request) {
	s.serveBackfillEndpoint(w, r, backfillEndpoint[StartRelationshipBackfillRequest, RelationshipBackfillState]{
		label:  "relationship",
		start:  s.startRelBackfillFn,
		status: s.statusRelBackfillFn,
		cancel: s.cancelRelBackfillFn,
		validate: func(req StartRelationshipBackfillRequest) error {
			_, err := normalizeStartRelationshipBackfillRequest(req)
			return err
		},
	})
}

func (s *Server) handleAdminHindsightBackfill(w http.ResponseWriter, r *http.Request) {
	s.serveBackfillEndpoint(w, r, backfillEndpoint[StartHindsightBackfillRequest, HindsightBackfillStatus]{
		label:  "hindsight",
		start:  s.startHindsightBackfillFn,
		status: s.statusHindsightBackfillFn,
		cancel: s.cancelHindsightBackfillFn,
		validate: func(req StartHindsightBackfillRequest) error {
			_, err := normalizeStartHindsightBackfillRequest(req)
			return err
		},
	})
}

func (s *Server) authorizeMemories(w http.ResponseWriter, r *http.Request, verb string) bool {
	if !s.authEnabled() {
		return true
	}
	caller, _ := k8sauth.CallerFromContext(r.Context())
	if err := s.auth.Authorize(r.Context(), caller, "memories", verb, ""); err != nil {
		k8sauth.WriteError(w, err)
		return false
	}
	return true
}

func restateHTTPStatus(err error) int {
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		switch int(ie.Code()) {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusPreconditionFailed:
			return int(ie.Code())
		}
	}
	if te := restate.AsTerminalError(err); te != nil {
		switch int(te.Code()) {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusPreconditionFailed:
			return int(te.Code())
		}
	}
	return http.StatusInternalServerError
}

func (s *Server) authorizeTargetAgent(w http.ResponseWriter, r *http.Request, verb, requestedAgent string) (string, bool) {
	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		resolved, err := s.auth.AuthorizeTarget(r.Context(), caller, "memories", verb, requestedAgent)
		if err != nil {
			k8sauth.WriteError(w, err)
			return "", false
		}
		return resolved, true
	}
	agent := strings.TrimSpace(requestedAgent)
	if agent == "" {
		agent = s.stack
	}
	return agent, true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("[coven] json encode error: %v", err)
	}
}

func (s *Server) handleAlignmentActive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	agent, ok := s.authorizeTargetAgent(w, r, "get", r.URL.Query().Get("agent"))
	if !ok {
		return
	}

	syn, err := s.handler.store.GetAlignmentSynthesis(r.Context(), agent)
	if err != nil {
		log.Printf("[coven] error getting alignment synthesis: %v", err)
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}
	repairs, err := s.handler.store.ListOpenAlignmentRepairs(r.Context(), agent)
	if err != nil {
		log.Printf("[coven] error listing open alignment repairs: %v", err)
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	resp := struct {
		Agent       string                  `json:"agent"`
		Synthesis   string                  `json:"synthesis"`
		OpenRepairs []store.AlignmentRepair `json:"open_repairs"`
	}{
		Agent:       agent,
		Synthesis:   syn.SynthesisText,
		OpenRepairs: repairs,
	}

	writeJSON(w, resp)
}

func (s *Server) handleIdeas(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	agent, ok := s.authorizeTargetAgent(w, r, "get", r.URL.Query().Get("agent"))
	if !ok {
		return
	}

	limit := 5
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			http.Error(w, `{"error":"limit must be a positive integer"}`, http.StatusBadRequest)
			return
		}
		if parsed > 20 {
			parsed = 20
		}
		limit = parsed
	}

	ideas, err := s.handler.store.ListActiveCuratedIdeas(r.Context(), agent, limit)
	if err != nil {
		log.Printf("[coven] error listing curated ideas: %v", err)
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	resp := struct {
		Agent string              `json:"agent"`
		Ideas []store.CuratedIdea `json:"ideas"`
	}{
		Agent: agent,
		Ideas: ideas,
	}

	writeJSON(w, resp)
}

func (s *Server) handleIdeaStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, `{"error":"id must be a positive integer"}`, http.StatusBadRequest)
		return
	}

	var req struct {
		Status string `json:"status"`
		Agent  string `json:"agent"`
	}
	if r.Body == nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}
	status := strings.TrimSpace(req.Status)
	if status != "accepted" && status != "dismissed" {
		http.Error(w, `{"error":"status must be accepted or dismissed"}`, http.StatusBadRequest)
		return
	}

	requestedAgent := strings.TrimSpace(req.Agent)
	if requestedAgent == "" {
		requestedAgent = strings.TrimSpace(r.URL.Query().Get("agent"))
	}
	agent, ok := s.authorizeTargetAgent(w, r, "create", requestedAgent)
	if !ok {
		return
	}

	if err := s.handler.store.UpdateCuratedIdeaStatus(r.Context(), agent, id, status); err != nil {
		if errors.Is(err, store.ErrIdeaNotFound) {
			http.Error(w, `{"error":"curated idea not found"}`, http.StatusNotFound)
			return
		}
		log.Printf("[coven] error updating curated idea status: %v", err)
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	writeJSON(w, map[string]any{
		"status":      "ok",
		"id":          id,
		"agent":       agent,
		"idea_status": status,
	})
}
