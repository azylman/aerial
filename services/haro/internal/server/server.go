// Package server is the Layer-4 HTTP/MCP server package for haro: the
// Server type, MCP tool registration, HTTP routes (health, MCP bridge,
// schedules, schedule runs, metrics), one-shot job ingestion, and external
// event-trigger firing. It imports Layer-0 packages internal/model (row
// types, constants, pure helpers) and internal/config (Config,
// DefaultTimezone, RegisterConfigTokens), Layer-1 internal/metrics
// (collectors, record helpers), Layer-2 internal/store (persistence), and
// Layer-3 internal/tools (ToolHandler) plus internal/dispatch (dispatcher,
// TraceFire) only. Root server.go keeps zero-logic aliases until the
// haro-07b purge. Server never imports internal/ticker: ticker wiring stays
// in main.go. SQL text, error strings, cache semantics, and dispatch
// payloads are byte-identical to the root implementation this package was
// extracted from.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/samber/oops"

	agentpkg "github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	mcpserver "github.com/azylman/aerial/pkg/mcpkit/server"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/metrics"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/tools"
)

const (
	errDomain                 = "haro.server"
	restateServicesCacheTTL   = 30 * time.Second
	dispatchSessionPrefix     = "DispatchSession-"
	errMethodNotAllowed       = "method not allowed"
	errDatabaseNotInitialized = "database not initialized"
)

type cacheEntry struct {
	expiresAt time.Time
	resp      *model.SchedulesResponse
}

type restateServicesResponse struct {
	Services []struct {
		Name string `json:"name"`
	} `json:"services"`
}

// Server serves the haro MCP endpoint and schedule inspection HTTP routes.
// The handler field is the Layer-3 tool handler (DB/Cfg access); the
// dispatcher defaults from Cfg.EriURL and may carry a JetStream event bus.
type Server struct {
	handler        *tools.ToolHandler
	dispatcher     dispatch.PromptDispatcher
	mcpServer      *mcp.Server
	opts           *mcp.StreamableHTTPOptions
	streamHandler  http.Handler
	auth           *k8sauth.Authenticator
	adminClient    *http.Client
	schedulesCache struct {
		mu      sync.Mutex
		entries map[string]cacheEntry
	}
	restateServicesCache struct {
		mu        sync.Mutex
		services  map[string]struct{}
		available []string
		expiresAt time.Time
	}
}

// InvalidateSchedulesCache flushes the cached schedules response.
func (s *Server) InvalidateSchedulesCache() {
	s.schedulesCache.mu.Lock()
	s.schedulesCache.entries = make(map[string]cacheEntry)
	s.schedulesCache.mu.Unlock()
}

// serverInstructions is sent on initialize so clients that defer tool schemas
// still learn cross-tool routing and ID provenance.
const serverInstructions = `Pick the schedule type by delivery semantics:
- schedule_recurring: recurring cron (silent=false for messages; silent=true for silent polling, default low effort). Auto-pauses after consecutive failures; re-enable via update_cron_schedule.
- schedule_once: one-time delayed reminder (silent=true for headless turn).
- watch_event: external events (vanadis_build, vanadis_chunk, flux, github, sms, bsky, x, plus extra sources like camera); one-shot unless persistent=true; silent=true for headless turn.
Create calls return IDs. list_schedules lists active schedules; list_schedule_runs inspects recent runs (optional schedule_id, limit).
Prefer update_cron_schedule/update_event_watch over cancel+recreate; get_schedule returns full prompt; cancel_schedule deletes permanently.
Manage proactive preferences via list/upsert/delete_proactive_preference and persist JSONB watch_state via set_watch_state.`

func NewServer(handler *tools.ToolHandler, dispatcher ...dispatch.PromptDispatcher) *Server {
	if handler == nil {
		panic("server: handler cannot be nil")
	}
	if handler.Cfg != nil {
		config.RegisterConfigTokens(handler.Cfg)
	}

	var disp dispatch.PromptDispatcher
	if len(dispatcher) > 0 && dispatcher[0] != nil {
		disp = dispatcher[0]
	} else if handler.Cfg != nil && strings.TrimSpace(handler.Cfg.EriURL) != "" {
		disp = dispatch.NewHTTPPromptDispatcher(handler.Cfg.EriURL, handler.Cfg.RestateIngressURL, handler.Cfg.AgentName)
	}

	opts := &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	}

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "haro",
		Version: "1.0.0",
	}, &mcp.ServerOptions{Instructions: serverInstructions})

	var auth *k8sauth.Authenticator
	if handler.Cfg != nil && handler.Cfg.Auth.Enabled {
		auth = k8sauth.NewAuthenticator(handler.Cfg.Auth)
	}

	s := &Server{
		handler:     handler,
		dispatcher:  disp,
		mcpServer:   mcpServer,
		opts:        opts,
		auth:        auth,
		adminClient: &http.Client{Timeout: 5 * time.Second},
	}
	s.schedulesCache.entries = make(map[string]cacheEntry)
	s.registerTools()

	s.streamHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return s.mcpServer
	}, s.opts)

	return s
}

func (s *Server) authEnabled() bool {
	return s.auth != nil && s.auth.Enabled()
}

func (s *Server) authorizeScheduleTarget(ctx context.Context, agent string) (string, error) {
	if !s.authEnabled() {
		return agent, nil
	}
	caller, _ := k8sauth.CallerFromContext(ctx)
	return s.auth.AuthorizeTarget(ctx, caller, "schedules", "create", agent)
}

func (s *Server) authorizeScheduleByID(ctx context.Context, verb, scheduleID string) error {
	if !s.authEnabled() {
		return nil
	}
	agent, err := store.GetScheduleAgent(ctx, s.handler.DB, strings.TrimSpace(scheduleID))
	if err != nil {
		return err
	}
	return s.authorizeScheduleVerb(ctx, verb, agent)
}

func (s *Server) authorizeScheduleVerb(ctx context.Context, verb, agent string) error {
	if !s.authEnabled() {
		return nil
	}
	caller, _ := k8sauth.CallerFromContext(ctx)
	return s.auth.Authorize(ctx, caller, "schedules", verb, agent)
}

// validateTargetAgent normalizes agentName (falling back to Cfg.AgentName then
// agent.Default), rejects names containing characters outside [a-z0-9_-], and
// verifies that the corresponding DispatchSession service is registered in
// Restate Admin. It fails closed when Restate Admin returns 200 OK without the
// expected service, and fails open when RestateAdminURL is empty or on
// transient network/non-200 errors.
func (s *Server) validateTargetAgent(ctx context.Context, agentName string) (string, error) {
	clean := agentpkg.Clean(agentName)
	if clean == "" && s.handler != nil && s.handler.Cfg != nil {
		clean = agentpkg.Clean(s.handler.Cfg.AgentName)
	}
	if clean == "" {
		clean = agentpkg.Default
	}
	if agentpkg.Normalize(clean) != clean {
		return "", oops.In(errDomain).Errorf("invalid target agent %q: must contain only [a-z0-9_-]", clean)
	}

	if s.handler == nil || s.handler.Cfg == nil {
		return clean, nil
	}
	adminURL := strings.TrimRight(strings.TrimSpace(s.handler.Cfg.RestateAdminURL), "/")
	if adminURL == "" {
		return clean, nil
	}

	expectedSvc := eriwire.DispatchSessionServiceName(clean)

	services, available, ok := s.getRestateServices(ctx, adminURL)
	if !ok {
		return clean, nil
	}
	if _, found := services[expectedSvc]; found {
		return clean, nil
	}

	availStr := "none"
	if len(available) > 0 {
		availStr = strings.Join(available, ", ")
	}
	return "", oops.In(errDomain).Errorf("invalid target agent %q: Restate service %q is not registered (available agents: %s)", clean, expectedSvc, availStr)
}

func (s *Server) getRestateServices(ctx context.Context, adminURL string) (map[string]struct{}, []string, bool) {
	now := time.Now()
	s.restateServicesCache.mu.Lock()
	if s.restateServicesCache.services != nil && now.Before(s.restateServicesCache.expiresAt) {
		services := s.restateServicesCache.services
		available := s.restateServicesCache.available
		s.restateServicesCache.mu.Unlock()
		return services, available, true
	}
	s.restateServicesCache.mu.Unlock()

	client := s.adminClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adminURL+"/services", http.NoBody)
	if err != nil {
		log.Printf("[Haro] warning: failed to build restate services request: %v", err)
		return nil, nil, false
	}

	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[Haro] warning: failed to query restate admin services: %v", err)
		return nil, nil, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[Haro] warning: restate admin /services returned HTTP %d; skipping agent validation", resp.StatusCode)
		return nil, nil, false
	}

	var parsed restateServicesResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		log.Printf("[Haro] warning: failed to decode restate admin /services response: %v", err)
		return nil, nil, false
	}

	services := make(map[string]struct{}, len(parsed.Services))
	availSet := make(map[string]struct{})
	for _, svc := range parsed.Services {
		name := strings.TrimSpace(svc.Name)
		if name == "" {
			continue
		}
		services[name] = struct{}{}
		if name == "DispatchSession" {
			availSet[agentpkg.Default] = struct{}{}
		} else if suffix, ok := strings.CutPrefix(name, dispatchSessionPrefix); ok && suffix != "" {
			availSet[suffix] = struct{}{}
		}
	}

	available := make([]string, 0, len(availSet))
	for name := range availSet {
		available = append(available, name)
	}
	sort.Strings(available)

	s.restateServicesCache.mu.Lock()
	s.restateServicesCache.services = services
	s.restateServicesCache.available = available
	s.restateServicesCache.expiresAt = time.Now().Add(restateServicesCacheTTL)
	s.restateServicesCache.mu.Unlock()

	return services, available, true
}

func (s *Server) registerTools() {
	s.registerScheduleCreationTools()
	s.registerScheduleMutationTools()
	s.registerScheduleQueryTools()
	s.registerEventTools()
	s.registerPreferenceTools()
}

func (s *Server) registerScheduleCreationTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "schedule_recurring",
		Description: "Register a persistent recurring cron schedule. By default, delivers unconditional user-facing messages in fresh Discord threads on every tick. Set silent=true for silent periodic polling and edge-triggered state tracking that escalates only when state materially changes. If an enabled schedule already exists for the same (agent, channel_id, cron_expression, timezone, title_prefix) — or matching prompt when title_prefix is empty — the existing schedule is returned unchanged; use update_cron_schedule to modify it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ScheduleRecurringArgs) (*mcp.CallToolResult, tools.ScheduleRecurringOutput, error) {
		resolved, err := s.authorizeScheduleTarget(ctx, args.Agent)
		if err != nil {
			return nil, tools.ScheduleRecurringOutput{}, err
		}
		validated, valErr := s.validateTargetAgent(ctx, resolved)
		if valErr != nil {
			return nil, tools.ScheduleRecurringOutput{}, valErr
		}
		args.Agent = validated
		out, err := s.handler.ScheduleRecurring(ctx, args)
		if err == nil {
			s.InvalidateSchedulesCache()
		}
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "schedule_once",
		Description: "Register a persistent one-shot reminder that triggers once at a designated time or relative duration for one-time delayed reminders. Set silent=true to suppress direct Discord delivery and run in a headless turn that escalates via /prompt only if needed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ScheduleOnceArgs) (*mcp.CallToolResult, tools.ScheduleOnceOutput, error) {
		targetAgent, authErr := s.authorizeScheduleTarget(ctx, args.Agent)
		if authErr != nil {
			return nil, tools.ScheduleOnceOutput{}, authErr
		}
		validated, valErr := s.validateTargetAgent(ctx, targetAgent)
		if valErr != nil {
			return nil, tools.ScheduleOnceOutput{}, valErr
		}
		args.Agent = validated
		res, opErr := s.handler.ScheduleOnce(ctx, args)
		if opErr != nil {
			return nil, tools.ScheduleOnceOutput{}, opErr
		}
		s.InvalidateSchedulesCache()
		return nil, res, nil
	})
}

func (s *Server) registerScheduleMutationTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "update_cron_schedule",
		Description: "Update an existing recurring cron schedule's channel, effort tier, cron expression, prompt, title prefix, timezone, enabled state, or silent mode.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.UpdateCronScheduleArgs) (*mcp.CallToolResult, tools.UpdateCronScheduleOutput, error) {
		if s.authEnabled() {
			sched, err := store.GetCronSchedule(ctx, s.handler.DB, strings.TrimSpace(args.ScheduleID))
			if err != nil {
				return nil, tools.UpdateCronScheduleOutput{}, err
			}
			if err := s.authorizeScheduleVerb(ctx, "update", sched.Agent); err != nil {
				return nil, tools.UpdateCronScheduleOutput{}, err
			}
		}
		out, err := s.handler.UpdateCronSchedule(ctx, args)
		if err == nil {
			s.InvalidateSchedulesCache()
		}
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "cancel_schedule",
		Description: "Cancel and delete an existing schedule by schedule ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.CancelScheduleArgs) (*mcp.CallToolResult, tools.CancelScheduleOutput, error) {
		if err := s.authorizeScheduleByID(ctx, "delete", args.ScheduleID); err != nil {
			return nil, tools.CancelScheduleOutput{}, err
		}
		out, err := s.handler.CancelSchedule(ctx, args)
		if err == nil {
			s.InvalidateSchedulesCache()
		}
		return nil, out, err
	})
}

func (s *Server) registerScheduleQueryTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "list_schedules",
		Description: "List all active recurring schedules, pending one-shot reminders, and event watches. Supports optional target_id, type ('recurring', 'one_shot', 'event_watch'), and agent filters.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ListSchedulesArgs) (*mcp.CallToolResult, tools.ListSchedulesOutput, error) {
		if err := s.authorizeScheduleVerb(ctx, "list", args.Agent); err != nil {
			return nil, tools.ListSchedulesOutput{}, err
		}
		out, err := s.handler.ListSchedules(ctx, args)
		if err != nil {
			return nil, out, err
		}
		res := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: out.Summary},
			},
		}
		return res, out, nil
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "get_schedule",
		Description: "Get full details (including prompt) for a single recurring, one-shot, or event watch schedule by schedule ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.GetScheduleArgs) (*mcp.CallToolResult, tools.GetScheduleOutput, error) {
		if err := s.authorizeScheduleVerb(ctx, "get", ""); err != nil {
			return nil, tools.GetScheduleOutput{}, err
		}
		out, err := s.handler.GetSchedule(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "list_schedule_runs",
		Description: "List recent schedule execution runs, optionally filtered by schedule_id, status, or agent (default limit 10, max 50).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ListScheduleRunsArgs) (*mcp.CallToolResult, model.ScheduleRunsResponse, error) {
		if err := s.authorizeScheduleVerb(ctx, "list", args.Agent); err != nil {
			return nil, model.ScheduleRunsResponse{}, err
		}
		out, err := s.handler.ListScheduleRuns(ctx, args)
		return nil, out, err
	})
}

func (s *Server) authorizeEventWatchVerb(ctx context.Context, verb, watchID string) error {
	if !s.authEnabled() {
		return nil
	}
	trig, err := store.GetEventTrigger(ctx, s.handler.DB, strings.TrimSpace(watchID))
	if err != nil {
		return err
	}
	return s.authorizeScheduleVerb(ctx, verb, trig.Agent)
}

func (s *Server) registerEventTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "watch_event",
		Description: "Register a deterministic event watch trigger (one-shot unless persistent=true; set silent=true to run headlessly and only escalate via /prompt when needed) fired when an external event occurs. Supported sources and event_types: vanadis_build (completed, failed), vanadis_chunk (merged, completed, failed), flux (sync_success, sync_failed), github (pr_merged, ci_passed, ci_failed; target owner/repo[:branch]), sms (received; target E.164 or '*'), bsky, x, plus configured extra sources (e.g. camera).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.WatchEventArgs) (*mcp.CallToolResult, tools.WatchEventOutput, error) {
		resolved, err := s.authorizeScheduleTarget(ctx, args.Agent)
		if err != nil {
			return nil, tools.WatchEventOutput{}, err
		}
		validated, valErr := s.validateTargetAgent(ctx, resolved)
		if valErr != nil {
			return nil, tools.WatchEventOutput{}, valErr
		}
		args.Agent = validated
		out, err := s.handler.WatchEvent(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "update_event_watch",
		Description: "Update an existing event watch trigger in-place (channel_id, matchers or scalar source/target/event_type, prompt, effort, persistent, silent, or watch_state) without changing its watch ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.UpdateEventWatchArgs) (*mcp.CallToolResult, tools.WatchEventOutput, error) {
		if err := s.authorizeEventWatchVerb(ctx, "update", args.WatchID); err != nil {
			return nil, tools.WatchEventOutput{}, err
		}
		out, err := s.handler.UpdateEventWatch(ctx, args)
		return nil, out, err
	})
}

func cleanOptionalPreferenceAgent(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return model.ValidateAgent(raw)
}

func (s *Server) authorizePreferenceAgent(ctx context.Context, verb, raw string) (string, error) {
	validated, err := cleanOptionalPreferenceAgent(raw)
	if err != nil {
		return "", err
	}
	if err := s.authorizeScheduleVerb(ctx, verb, validated); err != nil {
		return "", err
	}
	return validated, nil
}

func (s *Server) authorizePreferenceTarget(ctx context.Context, raw string) (string, error) {
	validated, err := cleanOptionalPreferenceAgent(raw)
	if err != nil {
		return "", err
	}
	resolved, err := s.authorizeScheduleTarget(ctx, validated)
	if err != nil {
		return "", err
	}
	return cleanOptionalPreferenceAgent(resolved)
}

func (s *Server) registerPreferenceTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "list_proactive_preferences",
		Description: "List active proactive behavior preferences for an agent, optionally filtered by scope ('global' or schedule ID/title).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ListProactivePreferencesArgs) (*mcp.CallToolResult, tools.ListProactivePreferencesOutput, error) {
		validated, err := s.authorizePreferenceAgent(ctx, "list", args.Agent)
		if err != nil {
			return nil, tools.ListProactivePreferencesOutput{}, err
		}
		args.Agent = validated
		out, err := s.handler.ListProactivePreferences(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "upsert_proactive_preference",
		Description: "Create or update a proactive behavior preference rule. dream_inferred rules never overwrite or deactivate existing user_explicit rules.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.UpsertProactivePreferenceArgs) (*mcp.CallToolResult, tools.UpsertProactivePreferenceOutput, error) {
		validated, err := s.authorizePreferenceTarget(ctx, args.Agent)
		if err != nil {
			return nil, tools.UpsertProactivePreferenceOutput{}, err
		}
		args.Agent = validated
		out, err := s.handler.UpsertProactivePreference(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "delete_proactive_preference",
		Description: "Delete a proactive behavior preference by ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.DeleteProactivePreferenceArgs) (*mcp.CallToolResult, tools.DeleteProactivePreferenceOutput, error) {
		validated, err := s.authorizePreferenceAgent(ctx, "delete", args.Agent)
		if err != nil {
			return nil, tools.DeleteProactivePreferenceOutput{}, err
		}
		args.Agent = validated
		out, err := s.handler.DeleteProactivePreference(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "set_watch_state",
		Description: "Persist or clear JSONB watch_state on a recurring cron schedule or event watch trigger for injection into future runs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.SetWatchStateArgs) (*mcp.CallToolResult, tools.SetWatchStateOutput, error) {
		if err := s.authorizeScheduleByID(ctx, "update", args.ScheduleID); err != nil {
			return nil, tools.SetWatchStateOutput{}, err
		}
		out, err := s.handler.SetWatchState(ctx, args)
		if err == nil {
			s.InvalidateSchedulesCache()
		}
		return nil, out, err
	})
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/readyz", s.handleHealth)
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("haro"))
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/schedules", s.handleSchedules)
	mux.HandleFunc("/schedules/runs", s.handleScheduleRuns)
	mux.HandleFunc("/preferences", s.handlePreferences)

	mcpHandler := http.HandlerFunc(s.handleMCP)
	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/sse", mcpHandler)
	mux.Handle("/", mcpHandler)

	return s.auth.Middleware(k8sauth.DefaultExemptPaths...)(tracing.Middleware("haro", mux))
}

func (*Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	httpkit.WriteResponse(w, r, "haro", []byte(`{"status":"ok"}`))
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	// If GET /health, /healthz, or /readyz hits root handler
	if r.URL.Path == "/health" || r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
		s.handleHealth(w, r)
		return
	}
	if r.URL.Path == "/debug/coverage/flush" {
		httpkit.HandleCoverageFlush("haro")(w, r)
		return
	}
	if r.URL.Path == "/metrics" {
		s.handleMetrics(w, r)
		return
	}
	if r.URL.Path == "/schedules" {
		s.handleSchedules(w, r)
		return
	}
	if r.URL.Path == "/schedules/runs" {
		s.handleScheduleRuns(w, r)
		return
	}
	if r.URL.Path == "/preferences" {
		s.handlePreferences(w, r)
		return
	}

	mcpserver.ServeMCPStream(w, r, s.streamHandler, "Aerial Scheduler MCP Server (Streamable HTTP) Ready\n", "scheduler_", "")
}

func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		httpkit.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{model.FieldError: errMethodNotAllowed})
		return
	}

	if s.handler == nil || s.handler.DB == nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: errDatabaseNotInitialized})
		return
	}

	agentFilter := strings.TrimSpace(r.URL.Query().Get("agent"))

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "schedules", "list", agentFilter); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	s.schedulesCache.mu.Lock()
	now := time.Now().UTC()
	if entry, ok := s.schedulesCache.entries[agentFilter]; ok && entry.resp != nil && now.Before(entry.expiresAt) {
		cached := *entry.resp
		cached.SystemTime = now
		s.schedulesCache.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		httpkit.WriteJSON(w, http.StatusOK, cached)
		return
	}
	s.schedulesCache.mu.Unlock()

	ctx := r.Context()
	db := s.handler.DB

	summary, err := store.GetScheduleSummaryMetrics(ctx, db, agentFilter)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: err.Error()})
		return
	}

	crons, err := store.ListCronSchedules(ctx, db, "", agentFilter)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: err.Error()})
		return
	}

	oneshots, err := store.ListOneShotSchedules(ctx, db, "", agentFilter)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: err.Error()})
		return
	}

	resp := model.SchedulesResponse{
		Status:     "ok",
		SystemTime: now,
		Summary:    summary,
		Crons:      model.FormatCronSchedulesWithDesc(crons),
		OneShots:   model.FormatOneShotSchedulesJSON(oneshots),
	}

	s.schedulesCache.mu.Lock()
	if s.schedulesCache.entries == nil {
		s.schedulesCache.entries = make(map[string]cacheEntry)
	}
	s.schedulesCache.entries[agentFilter] = cacheEntry{
		resp:      &resp,
		expiresAt: now.Add(5 * time.Second),
	}
	s.schedulesCache.mu.Unlock()

	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	httpkit.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleScheduleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		httpkit.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{model.FieldError: errMethodNotAllowed})
		return
	}

	if s.handler == nil || s.handler.DB == nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: errDatabaseNotInitialized})
		return
	}

	q := r.URL.Query()
	agentFilter := strings.TrimSpace(q.Get("agent"))

	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "schedules", "list", agentFilter); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}

	limit := 50
	if lStr := q.Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil {
			limit = l
		}
	}
	offset := 0
	if oStr := q.Get("offset"); oStr != "" {
		if o, err := strconv.Atoi(oStr); err == nil {
			offset = o
		}
	}
	scheduleID := strings.TrimSpace(q.Get("schedule_id"))
	status := strings.TrimSpace(q.Get("status"))

	runs, total, err := store.GetScheduleRunsPaginated(r.Context(), s.handler.DB, limit, offset, scheduleID, status, agentFilter)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: err.Error()})
		return
	}

	if limit <= 0 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	resp := model.ScheduleRunsResponse{
		Status: "ok",
		Total:  total,
		Limit:  limit,
		Offset: offset,
		Runs:   runs,
	}

	httpkit.WriteJSON(w, http.StatusOK, resp)
}

type upsertPreferenceRequest struct {
	ID       int64  `json:"id,omitempty"`
	Agent    string `json:"agent,omitempty"`
	Scope    string `json:"scope,omitempty"`
	RuleText string `json:"rule_text"`
	Source   string `json:"source,omitempty"`
	Active   *bool  `json:"active,omitempty"`
}

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	if s.handler == nil || s.handler.DB == nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: errDatabaseNotInitialized})
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleListPreferences(w, r)
	case http.MethodPost:
		s.handleUpsertPreference(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		httpkit.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{model.FieldError: errMethodNotAllowed})
	}
}

func (s *Server) handleListPreferences(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	agentFilter, valErr := cleanOptionalPreferenceAgent(q.Get("agent"))
	if valErr != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{model.FieldError: valErr.Error()})
		return
	}
	if s.authEnabled() {
		caller, _ := k8sauth.CallerFromContext(r.Context())
		if err := s.auth.Authorize(r.Context(), caller, "schedules", "list", agentFilter); err != nil {
			k8sauth.WriteError(w, err)
			return
		}
	}
	var scopes []string
	if sc := strings.TrimSpace(q.Get("scope")); sc != "" {
		scopes = append(scopes, sc)
	}
	prefs, err := store.ListProactivePreferences(r.Context(), s.handler.DB, agentFilter, scopes...)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: err.Error()})
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		model.FieldStatus: "ok",
		"preferences":     prefs,
	})
}

func (s *Server) handleUpsertPreference(w http.ResponseWriter, r *http.Request) {
	var req upsertPreferenceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{model.FieldError: "invalid JSON payload"})
		return
	}
	req.RuleText = strings.TrimSpace(req.RuleText)
	if req.RuleText == "" {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{model.FieldError: "rule_text is required"})
		return
	}
	normSource, err := model.NormalizePreferenceSource(req.Source)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{model.FieldError: err.Error()})
		return
	}
	targetAgent, valErr := cleanOptionalPreferenceAgent(req.Agent)
	if valErr != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{model.FieldError: valErr.Error()})
		return
	}
	if s.authEnabled() {
		resolved, authErr := s.authorizeScheduleTarget(r.Context(), targetAgent)
		if authErr != nil {
			k8sauth.WriteError(w, authErr)
			return
		}
		targetAgent, valErr = cleanOptionalPreferenceAgent(resolved)
		if valErr != nil {
			httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{model.FieldError: valErr.Error()})
			return
		}
	}
	active := true
	if req.Active != nil {
		active = *req.Active
	}
	res, err := store.UpsertProactivePreference(r.Context(), s.handler.DB, model.ProactivePreference{
		ID:       req.ID,
		Agent:    targetAgent,
		Scope:    req.Scope,
		RuleText: req.RuleText,
		Source:   normSource,
		Active:   active,
	})
	if err != nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: err.Error()})
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		model.FieldStatus: res.Status,
		"preference":      res.Preference,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.handler != nil && s.handler.DB != nil {
		if summary, err := store.GetScheduleSummaryMetrics(r.Context(), s.handler.DB); err == nil {
			metrics.SchedulesActive.WithLabelValues(model.ScheduleTypeCron).Set(float64(summary.CronCount))
			metrics.SchedulesActive.WithLabelValues(model.ScheduleTypeOneShot).Set(float64(summary.OneShotCount))
		}
		if triggers, err := store.ListEventTriggers(r.Context(), s.handler.DB, ""); err == nil {
			metrics.SchedulesActive.WithLabelValues(model.ScheduleTypeEventWatch).Set(float64(len(triggers)))
		}
	}
	if s.handler != nil && s.handler.Cfg != nil && strings.TrimSpace(s.handler.Cfg.RestateAdminURL) != "" {
		s.refreshRestatePausedMetrics(r.Context())
	}
	promhttp.Handler().ServeHTTP(w, r)
}

func (s *Server) refreshRestatePausedMetrics(ctx context.Context) {
	adminURL := strings.TrimRight(strings.TrimSpace(s.handler.Cfg.RestateAdminURL), "/")
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	body := strings.NewReader(`{"query":"SELECT target_service_name, COUNT(*) AS paused FROM sys_invocation WHERE status = 'paused' GROUP BY target_service_name"}`)
	req, err := http.NewRequestWithContext(queryCtx, http.MethodPost, adminURL+"/query", body)
	if err != nil {
		log.Printf("[Haro] warning: failed to build restate paused query request: %v", err)
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.adminClient.Do(req)
	if err != nil {
		log.Printf("[Haro] warning: failed to query restate admin paused invocations: %v", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[Haro] warning: restate admin /query returned HTTP %d; skipping paused metrics refresh", resp.StatusCode)
		return
	}

	var parsed struct {
		Rows []struct {
			TargetServiceName string `json:"target_service_name"`
			Paused            int64  `json:"paused"`
		} `json:"rows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		log.Printf("[Haro] warning: failed to decode restate admin /query response: %v", err)
		return
	}

	metrics.RestatePausedInvocations.Reset()
	var total int64
	for _, row := range parsed.Rows {
		if row.Paused <= 0 {
			continue
		}
		total += row.Paused
		metrics.RestatePausedInvocations.WithLabelValues(row.TargetServiceName).Set(float64(row.Paused))
	}
	metrics.RestatePausedInvocationsTotal.Set(float64(total))
}

// HandleOneShotJob ingests a durable HaroOneShotJobArgs and inserts it idempotently into the database.
func HandleOneShotJob(ctx context.Context, server *Server, database *sql.DB, msg pubsub.Message) error {
	if msg == nil {
		return oops.In(errDomain).New("message cannot be nil")
	}
	dbHandle := database
	if dbHandle == nil && server != nil && server.handler != nil {
		dbHandle = server.handler.DB
	}
	if dbHandle == nil {
		return oops.In(errDomain).New("database not initialized")
	}

	var args struct {
		pubsub.HaroOneShotJobArgs

		Agent string `json:"agent,omitempty"`
	}
	if err := json.Unmarshal(msg.Data(), &args); err != nil {
		log.Printf("[Haro] warning: failed to unmarshal one-shot job: %v", err)
		return nil
	}

	threadID := strings.TrimSpace(args.ThreadID)
	prompt := strings.TrimSpace(args.Prompt)
	if threadID == "" || prompt == "" || args.RunAt.IsZero() {
		log.Printf("[Haro] warning: invalid one-shot job payload: thread_id, prompt, and run_at are required")
		return nil
	}

	schedID := strings.TrimSpace(args.ID)
	if schedID == "" {
		// Derived from the job content so a redelivered job (e.g. after a failed
		// arm) lands on the same row and arm key instead of a duplicate reminder.
		schedID = uuid.NewSHA1(uuid.NameSpaceOID, []byte("oneshot-job:"+threadID+":"+args.RunAt.UTC().Format(time.RFC3339Nano)+":"+prompt)).String()
	}

	sched := model.OneShotSchedule{
		ID:        schedID,
		ThreadID:  threadID,
		Prompt:    prompt,
		Effort:    store.NormalizeScheduleEffort(args.Effort),
		RunAt:     args.RunAt.UTC(),
		CreatedAt: time.Now().UTC(),
		Agent:     model.NormalizeAgent(args.Agent),
	}

	if err := store.InsertOneShotSchedule(ctx, dbHandle, sched); err != nil {
		log.Printf("[Haro] failed to insert one-shot schedule %s: %v", schedID, err)
		return err
	}

	if server != nil {
		server.InvalidateSchedulesCache()
		// Arm the inserted one-shot right away; returning the error redelivers
		// the job (the insert is idempotent) rather than stranding the row until
		// the next haro restart backfill.
		if armErr := server.handler.ArmScheduleTick(ctx, model.ScheduleTypeOneShot, schedID, sched.RunAt); armErr != nil {
			log.Printf("[Haro] failed to arm one-shot schedule %s: %v", schedID, armErr)
			return armErr
		}
	}

	return nil
}
