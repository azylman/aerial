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
	errDomain               = "haro.server"
	restateServicesCacheTTL = 30 * time.Second
	dispatchSessionPrefix   = "DispatchSession-"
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
- schedule_recurring: unconditional message on every cron tick.
- schedule_heartbeat: silent periodic polling that messages only when state materially changes.
- schedule_once: one-time delayed reminder (silent=true for headless turn).
- watch_event: fires on external event matchers (vanadis_build [completed/failed], vanadis_chunk [merged/completed/failed], flux [sync_success/sync_failed], github [pr_merged/ci_passed/ci_failed on owner/repo[:branch]], sms [received on E.164 or '*'], bsky, x, plus extra sources like camera); one-shot unless persistent=true; silent=true for headless turn.
Create calls return the ID other tools need. list_schedules omits event watches; use list_event_watches / update_event_watch / cancel_event_watch.
Prefer update_cron_schedule, update_heartbeat, or update_event_watch over cancel + recreate so the ID stays stable; get_schedule returns the full prompt. cancel_schedule deletes permanently.`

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
	s.registerScheduleUpdateTools()
	s.registerScheduleCancelTool()
	s.registerScheduleQueryTools()
	s.registerEventTools()
}

func (s *Server) registerScheduleCreationTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "schedule_recurring",
		Description: "Register a persistent recurring schedule for unconditional user-facing messages on every tick. Fresh Discord threads will be created in the target channel on each run.",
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

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "schedule_heartbeat",
		Description: "Register a persistent heartbeat monitoring schedule evaluated periodically by Haro for silent background polling and edge-triggered state tracking (such as flight status, permit updates, or external API watches) that only messages Discord when state materially changes, whereas schedule_recurring is for unconditional user-facing messages on every tick and schedule_once is for one-time delayed reminders.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ScheduleHeartbeatArgs) (*mcp.CallToolResult, any, error) {
		resolved, err := s.authorizeScheduleTarget(ctx, args.Agent)
		if err != nil {
			return nil, nil, err
		}
		validated, valErr := s.validateTargetAgent(ctx, resolved)
		if valErr != nil {
			return nil, nil, valErr
		}
		args.Agent = validated
		res, err := tools.HandleScheduleHeartbeat(ctx, s.handler.DB, s.handler.Timezone, args.ToMap(), s.handler.RestateIngressURL())
		if err == nil {
			s.InvalidateSchedulesCache()
		}
		return res, nil, err
	})
}

func (s *Server) registerScheduleUpdateTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "update_cron_schedule",
		Description: "Update an existing recurring cron schedule's effort tier, cron expression, prompt, title prefix, or timezone.",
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
		Name:        "update_heartbeat",
		Description: "Update an existing heartbeat monitoring schedule.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.UpdateHeartbeatArgs) (*mcp.CallToolResult, any, error) {
		if s.authEnabled() {
			id := strings.TrimSpace(args.ScheduleID)
			if id == "" {
				id = strings.TrimSpace(args.ID)
			}
			sched, err := store.GetHeartbeatSchedule(ctx, s.handler.DB, id)
			if err != nil {
				return nil, nil, err
			}
			if err := s.authorizeScheduleVerb(ctx, "update", sched.Agent); err != nil {
				return nil, nil, err
			}
		}
		res, err := tools.HandleUpdateHeartbeat(ctx, s.handler.DB, args.ToMap(), s.handler.RestateIngressURL())
		if err == nil {
			s.InvalidateSchedulesCache()
		}
		return res, nil, err
	})
}

func (s *Server) registerScheduleCancelTool() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "cancel_schedule",
		Description: "Cancel and delete an existing schedule by schedule ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.CancelScheduleArgs) (*mcp.CallToolResult, tools.CancelScheduleOutput, error) {
		if s.authEnabled() {
			agent, err := store.GetScheduleAgent(ctx, s.handler.DB, strings.TrimSpace(args.ScheduleID))
			if err != nil {
				return nil, tools.CancelScheduleOutput{}, err
			}
			if err := s.authorizeScheduleVerb(ctx, "delete", agent); err != nil {
				return nil, tools.CancelScheduleOutput{}, err
			}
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
		Description: "List all active recurring schedules and pending reminders. Note: event watches are listed via list_event_watches.",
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
		Description: "Get full details (including prompt) for a single recurring, one-shot, or heartbeat schedule by schedule ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.GetScheduleArgs) (*mcp.CallToolResult, tools.GetScheduleOutput, error) {
		if err := s.authorizeScheduleVerb(ctx, "get", ""); err != nil {
			return nil, tools.GetScheduleOutput{}, err
		}
		out, err := s.handler.GetSchedule(ctx, args)
		return nil, out, err
	})
}

func (s *Server) authorizeEventWatchVerb(ctx context.Context, verb, watchID, id, scheduleID string) error {
	if !s.authEnabled() {
		return nil
	}
	resolvedID := strings.TrimSpace(watchID)
	if resolvedID == "" {
		resolvedID = strings.TrimSpace(id)
	}
	if resolvedID == "" {
		resolvedID = strings.TrimSpace(scheduleID)
	}
	trig, err := store.GetEventTrigger(ctx, s.handler.DB, resolvedID)
	if err != nil {
		return err
	}
	return s.authorizeScheduleVerb(ctx, verb, trig.Agent)
}

func (s *Server) extraEventSources() []string {
	if s.handler != nil && s.handler.Cfg != nil {
		return s.handler.Cfg.ExtraEventSources
	}
	return nil
}

func (s *Server) registerEventTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "watch_event",
		Description: "Register a deterministic event watch trigger (one-shot unless persistent=true; set silent=true to run headlessly and only escalate via /prompt when needed) fired when an external event occurs. Supported sources and event_types: vanadis_build (completed, failed), vanadis_chunk (merged, completed, failed), flux (sync_success, sync_failed), github (pr_merged, ci_passed, ci_failed; target owner/repo[:branch]), sms (received; target E.164 or '*'), bsky, x, plus configured extra sources (e.g. camera).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.WatchEventArgs) (*mcp.CallToolResult, any, error) {
		resolved, err := s.authorizeScheduleTarget(ctx, args.Agent)
		if err != nil {
			return nil, nil, err
		}
		validated, valErr := s.validateTargetAgent(ctx, resolved)
		if valErr != nil {
			return nil, nil, valErr
		}
		args.Agent = validated
		res, err := tools.HandleWatchEvent(ctx, s.handler.DB, args.ToMap(), s.extraEventSources()...)
		return res, nil, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "list_event_watches",
		Description: "List active deterministic event watch triggers.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.ListEventWatchesArgs) (*mcp.CallToolResult, any, error) {
		if err := s.authorizeScheduleVerb(ctx, "list", args.Agent); err != nil {
			return nil, nil, err
		}
		res, err := tools.HandleListEventWatches(ctx, s.handler.DB, args.ToMap())
		return res, nil, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "update_event_watch",
		Description: "Update an existing event watch trigger in-place (channel_id, matchers or scalar source/target/event_type, prompt, effort, persistent, or silent) without changing its watch ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.UpdateEventWatchArgs) (*mcp.CallToolResult, any, error) {
		if err := s.authorizeEventWatchVerb(ctx, "update", args.WatchID, args.ID, args.ScheduleID); err != nil {
			return nil, nil, err
		}
		res, err := tools.HandleUpdateEventWatch(ctx, s.handler.DB, args.ToMap(), s.extraEventSources()...)
		return res, nil, err
	})

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "cancel_event_watch",
		Description: "Cancel an active deterministic event watch trigger by watch ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args tools.CancelEventWatchArgs) (*mcp.CallToolResult, any, error) {
		if err := s.authorizeEventWatchVerb(ctx, "delete", args.WatchID, args.ID, args.ScheduleID); err != nil {
			return nil, nil, err
		}
		res, err := tools.HandleCancelEventWatch(ctx, s.handler.DB, args.ToMap())
		return res, nil, err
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

	mcpserver.ServeMCPStream(w, r, s.streamHandler, "Aerial Scheduler MCP Server (Streamable HTTP) Ready\n", "scheduler_", "")
}

func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		httpkit.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{model.FieldError: "method not allowed"})
		return
	}

	if s.handler == nil || s.handler.DB == nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: "database not initialized"})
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

	heartbeats, err := store.ListHeartbeatSchedules(ctx, db, "", agentFilter)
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
		Heartbeats: model.FormatHeartbeatSchedulesWithDesc(heartbeats),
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
		httpkit.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{model.FieldError: "method not allowed"})
		return
	}

	if s.handler == nil || s.handler.DB == nil {
		httpkit.WriteJSON(w, http.StatusInternalServerError, map[string]string{model.FieldError: "database not initialized"})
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

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.handler != nil && s.handler.DB != nil {
		if summary, err := store.GetScheduleSummaryMetrics(r.Context(), s.handler.DB); err == nil {
			metrics.SchedulesActive.WithLabelValues(model.ScheduleTypeCron).Set(float64(summary.CronCount))
			metrics.SchedulesActive.WithLabelValues(model.ScheduleTypeHeartbeat).Set(float64(summary.HeartbeatCount))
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
