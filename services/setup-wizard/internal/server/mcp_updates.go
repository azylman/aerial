package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/azylman/aerial/pkg/k8sauth"
	mcpserver "github.com/azylman/aerial/pkg/mcpkit/server"
)

const (
	headerAerialApproved = "X-Aerial-Approved"

	updatesServerInstructions = `Manage Aerial system updates safely with allowlisted actions:
- updates_get_status: read host online state, Core pin update availability, and active/last update request.
- updates_request_update: request update_core, update_vm, update_desktop, or update_all (requires approval).
- updates_cancel_request: cancel a pending or lease-expired running request by ID (requires approval).`
)

type approvedCallCtxKey struct{}

func withApprovedCall(ctx context.Context, approved bool) context.Context {
	return context.WithValue(ctx, approvedCallCtxKey{}, approved)
}

func isApprovedCall(ctx context.Context) bool {
	approved, ok := ctx.Value(approvedCallCtxKey{}).(bool)
	return ok && approved
}

func approvalHeaderMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(strings.TrimSpace(r.Header.Get(headerAerialApproved)), "true") {
			r = r.WithContext(withApprovedCall(r.Context(), true))
		}
		next.ServeHTTP(w, r)
	})
}

func toolErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

type updatesStatusArgs struct{}

type updatesRequestArgs struct {
	Action string `json:"action" jsonschema:"Allowlisted system update action: update_core, update_vm, update_desktop, or update_all."`
}

type updatesCancelArgs struct {
	ID string `json:"id" jsonschema:"System update request ID to cancel (for example upd-0123456789abcdef)."`
}

func (s *Server) authEnabled() bool {
	return s.auth != nil && s.auth.Enabled()
}

func (s *Server) authorizeUpdatesVerb(ctx context.Context, verb string) error {
	if !s.authEnabled() {
		return nil
	}
	caller, _ := k8sauth.CallerFromContext(ctx)
	return s.auth.Authorize(ctx, caller, "updates", verb, "")
}

func callerAgentFromContext(ctx context.Context) string {
	if caller, ok := k8sauth.CallerFromContext(ctx); ok {
		if agent := strings.TrimSpace(caller.CallerAgent); agent != "" {
			return agent
		}
	}
	return "mcp:updates"
}

func (s *Server) initUpdatesMCPServer(authCfg k8sauth.Config) {
	if authCfg.Enabled {
		s.auth = k8sauth.NewAuthenticator(authCfg)
	}
	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "setup-wizard-updates",
		Version: "1.0.0",
	}, &mcp.ServerOptions{
		Instructions: updatesServerInstructions,
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "updates_get_status",
		Description: "Get current Aerial system update status, including Desktop host online heartbeat freshness, Core pin update availability, and the active or most recent update request. Read-only; use updates_request_update to start an update or updates_cancel_request to cancel a pending or lease-expired request.",
		InputSchema: mcpserver.InputSchema[updatesStatusArgs](),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: new(false),
			IdempotentHint:  true,
			OpenWorldHint:   new(false),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ updatesStatusArgs) (*mcp.CallToolResult, SystemUpdateStatusResponse, error) {
		if err := s.authorizeUpdatesVerb(ctx, "get"); err != nil {
			return toolErrorResult(err.Error()), SystemUpdateStatusResponse{}, nil
		}
		status, _, err := s.getSystemUpdateStatus(ctx)
		if err != nil {
			return toolErrorResult(err.Error()), SystemUpdateStatusResponse{}, nil
		}
		return nil, status, nil
	})

	requestSchema := mcpserver.InputSchema[updatesRequestArgs]()
	if prop, ok := requestSchema.Properties["action"]; ok {
		prop.Enum = []any{
			string(SystemUpdateActionCore),
			string(SystemUpdateActionVM),
			string(SystemUpdateActionDesktop),
			string(SystemUpdateActionAll),
		}
	}

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "updates_request_update",
		Description: "Request an Aerial system update using an allowlisted action (update_core, update_vm, update_desktop, or update_all). Requires explicit user approval (X-Aerial-Approved: true). update_core runs immediately on setup-wizard even when the Desktop host is offline; update_vm, update_desktop, and update_all are queued for the Desktop host poller (update_all runs VM -> Core checkpoint -> Desktop). Use updates_get_status first to check availability and active requests.",
		InputSchema: requestSchema,
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: new(true),
			IdempotentHint:  false,
			OpenWorldHint:   new(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args updatesRequestArgs) (*mcp.CallToolResult, SystemUpdateRequest, error) {
		if !isApprovedCall(ctx) {
			return toolErrorResult("approval required: updates_request_update must be executed through an approved action card (missing X-Aerial-Approved: true)"), SystemUpdateRequest{}, nil
		}
		if err := s.authorizeUpdatesVerb(ctx, "create"); err != nil {
			return toolErrorResult(err.Error()), SystemUpdateRequest{}, nil
		}
		req, _, err := s.requestSystemUpdate(ctx, SystemUpdateAction(strings.TrimSpace(args.Action)), callerAgentFromContext(ctx))
		if err != nil {
			return toolErrorResult(err.Error()), SystemUpdateRequest{}, nil
		}
		return nil, *req, nil
	})

	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "updates_cancel_request",
		Description: "Cancel a pending system update request, or a running request whose 45-minute lease has expired, by request ID. Requires explicit user approval (X-Aerial-Approved: true). Active non-expired running requests cannot be cancelled (409 Conflict). Use updates_get_status to inspect the current request ID and status.",
		InputSchema: mcpserver.InputSchema[updatesCancelArgs](),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: new(false),
			IdempotentHint:  true,
			OpenWorldHint:   new(false),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args updatesCancelArgs) (*mcp.CallToolResult, SystemUpdateRequest, error) {
		if !isApprovedCall(ctx) {
			return toolErrorResult("approval required: updates_cancel_request must be executed through an approved action card (missing X-Aerial-Approved: true)"), SystemUpdateRequest{}, nil
		}
		if err := s.authorizeUpdatesVerb(ctx, "delete"); err != nil {
			return toolErrorResult(err.Error()), SystemUpdateRequest{}, nil
		}
		req, _, err := s.cancelSystemUpdate(ctx, args.ID)
		if err != nil {
			return toolErrorResult(err.Error()), SystemUpdateRequest{}, nil
		}
		return nil, *req, nil
	})

	s.updatesStreamHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})
}

func (s *Server) mcpHTTPHandler() http.Handler {
	base := approvalHeaderMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mcpserver.ServeMCPStream(w, r, s.updatesStreamHandler, "Aerial System Updates MCP Server (Streamable HTTP) Ready\n", "", "")
	}))
	if s.authEnabled() {
		return s.auth.Middleware(k8sauth.DefaultExemptPaths...)(base)
	}
	return base
}
