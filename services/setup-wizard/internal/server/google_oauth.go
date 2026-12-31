package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/oauthpage"
	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	mcpJSONRPCVersion  = "2.0"
	mcpProtocolVersion = "2025-03-26"
	mcpSessionHeader   = "Mcp-Session-Id"
)

var googleAuthURLPattern = regexp.MustCompile(`https://accounts\.google\.com/[^\s"'<>)\]]+`)

type mcpJSONRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpJSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

const maxOAuthErrorMessageLen = 240

func sanitizeOAuthErrorMessage(raw string) string {
	cleaned := sanitizer.SanitizeString(raw)
	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	msg := strings.Join(strings.Fields(b.String()), " ")
	if len(msg) > maxOAuthErrorMessageLen {
		msg = strings.TrimSpace(msg[:maxOAuthErrorMessageLen]) + "..."
	}
	return msg
}

func googleOAuthCallbackErrorMessage(queryErr string, statusCode int) string {
	if queryErr != "" {
		switch strings.ToLower(queryErr) {
		case "access_denied":
			return "Google Workspace authorization was cancelled or denied. Return to the Aerial Setup Wizard to try again."
		default:
			return sanitizeOAuthErrorMessage("Google Workspace returned an authorization error (" + queryErr + "). Return to the Aerial Setup Wizard to try again.")
		}
	}
	return "Google Workspace could not complete authorization (HTTP " + strconv.Itoa(statusCode) + "). Return to the Aerial Setup Wizard to try again."
}

func writeGoogleCallbackInfraError(w http.ResponseWriter, r *http.Request, status int, err error, userMsg string) {
	if oauthpage.WantsHTML(r) {
		oauthpage.WriteError(w, status, oauthpage.ErrorData{
			Provider:      addonGoogle,
			Heading:       "Google Workspace authorization failed",
			Message:       sanitizeOAuthErrorMessage(userMsg),
			TryAgainURL:   "/",
			AssetBasePath: setupOAuthAssetBasePath,
		})
		return
	}
	writeError(w, status, err)
}

func (s *Server) handleGoogleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(strings.TrimSpace(s.deps.GoogleMCPBaseURL), "/")
	if base == "" {
		writeGoogleCallbackInfraError(
			w, r, http.StatusServiceUnavailable,
			oops.In(errDomain).New("google-mcp is not configured"),
			"Google Workspace is not configured yet. Return to the Aerial Setup Wizard and try again.",
		)
		return
	}

	targetURL := base + "/oauth2callback"
	if r.URL.RawQuery != "" {
		targetURL += "?" + r.URL.RawQuery
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		writeGoogleCallbackInfraError(
			w, r, http.StatusBadGateway,
			oops.In(errDomain).Wrapf(err, "build google-mcp oauth callback request"),
			"Google Workspace service configuration is invalid. Return to the Aerial Setup Wizard to try again.",
		)
		return
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		writeGoogleCallbackInfraError(
			w, r, http.StatusBadGateway,
			oops.In(errDomain).Wrapf(err, "reach google-mcp oauth callback"),
			"Google Workspace service is unreachable. Return to the Aerial Setup Wizard and try again in a moment.",
		)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if _, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes)); err != nil {
		writeGoogleCallbackInfraError(
			w, r, http.StatusBadGateway,
			oops.In(errDomain).Wrapf(err, "read google-mcp oauth callback response"),
			"Could not read the response from Google Workspace. Return to the Aerial Setup Wizard to try again.",
		)
		return
	}

	queryErr := strings.TrimSpace(r.URL.Query().Get("error"))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && queryErr == "" {
		s.mu.Lock()
		s.googleOAuthConnected = true
		s.mu.Unlock()
		oauthpage.WriteSuccess(w, resp.StatusCode, oauthpage.SuccessData{
			Provider:      addonGoogle,
			Heading:       "Google Workspace connected",
			Message:       "Authorization complete. You can close this tab and return to the Aerial Setup Wizard.",
			AssetBasePath: setupOAuthAssetBasePath,
		})
		return
	}

	oauthpage.WriteError(w, resp.StatusCode, oauthpage.ErrorData{
		Provider:      "google",
		Heading:       "Google Workspace authorization failed",
		Message:       googleOAuthCallbackErrorMessage(queryErr, resp.StatusCode),
		TryAgainURL:   "/",
		AssetBasePath: setupOAuthAssetBasePath,
	})
}

func (s *Server) handleGoogleAuthStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	email := strings.TrimSpace(req.Email)
	if email == "" || !strings.Contains(email, "@") {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("valid email address is required"))
		return
	}

	base := strings.TrimRight(strings.TrimSpace(s.deps.GoogleMCPBaseURL), "/")
	if base == "" {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("google-mcp is not configured"))
		return
	}

	authURL, message, err := s.startGoogleMCPAuth(r.Context(), base+"/mcp", email)
	if err != nil {
		if isGoogleMCPStartingError(err) {
			s.writeGoogleMCPStartingResponse(w, r, err)
			return
		}
		writeError(w, http.StatusBadGateway, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"auth_url": authURL,
		"message":  message,
	})
}

func (s *Server) writeGoogleMCPStartingResponse(w http.ResponseWriter, r *http.Request, err error) {
	slog.WarnContext(r.Context(), "google-mcp service is not reachable yet", "error", err)
	if s.deps.K8s != nil {
		if podStatus, k8sErr := s.deps.K8s.InspectGoogleMCPStatus(r.Context()); k8sErr == nil && strings.TrimSpace(podStatus.Message) != "" {
			writeJSON(w, http.StatusServiceUnavailable, struct {
				Error string `json:"error"`
				Stage string `json:"stage"`
			}{
				Error: podStatus.Message,
				Stage: podStatus.Stage,
			})
			return
		}
	}
	writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("Starting the Google connector…"))
}

func (s *Server) startGoogleMCPAuth(ctx context.Context, mcpURL, email string) (string, string, error) {
	initPayload := mcpJSONRPCRequest{
		JSONRPC: mcpJSONRPCVersion,
		ID:      1,
		Method:  "initialize",
		Params: map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo": map[string]any{
				"name":    "aerial-setup-wizard",
				"version": "1.0.0",
			},
		},
	}
	initBody, initCT, sessionID, err := s.postMCPJSONRPC(ctx, mcpURL, "", initPayload)
	if err != nil {
		return "", "", oops.In(errDomain).Wrapf(err, "initialize google-mcp session")
	}
	if _, parseErr := parseMCPJSONRPC(initCT, initBody); parseErr != nil {
		return "", "", oops.In(errDomain).Wrapf(parseErr, "parse google-mcp initialize response")
	}

	notifPayload := mcpJSONRPCRequest{
		JSONRPC: mcpJSONRPCVersion,
		Method:  "notifications/initialized",
	}
	if _, _, _, notifErr := s.postMCPJSONRPC(ctx, mcpURL, sessionID, notifPayload); notifErr != nil {
		return "", "", oops.In(errDomain).Wrapf(notifErr, "send google-mcp initialized notification")
	}

	callPayload := mcpJSONRPCRequest{
		JSONRPC: mcpJSONRPCVersion,
		ID:      2,
		Method:  "tools/call",
		Params: map[string]any{
			"name": "start_google_auth",
			"arguments": map[string]any{
				"user_google_email": email,
				"service_name":      addonDisplayGoogle,
			},
		},
	}
	callBody, callCT, _, err := s.postMCPJSONRPC(ctx, mcpURL, sessionID, callPayload)
	if err != nil {
		return "", "", oops.In(errDomain).Wrapf(err, "call google-mcp start_google_auth")
	}
	rpcResp, err := parseMCPJSONRPC(callCT, callBody)
	if err != nil {
		return "", "", oops.In(errDomain).Wrapf(err, "parse google-mcp start_google_auth response")
	}

	var toolRes mcpToolCallResult
	if err := json.Unmarshal(rpcResp.Result, &toolRes); err != nil {
		return "", "", oops.In(errDomain).Wrapf(err, "decode google-mcp tool result")
	}

	var parts []string
	for _, c := range toolRes.Content {
		if trimmed := strings.TrimSpace(c.Text); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	text := strings.Join(parts, "\n")
	if toolRes.IsError {
		return "", "", oops.In(errDomain).Errorf("google-mcp start_google_auth returned error: %s", text)
	}

	authURL := googleAuthURLPattern.FindString(text)
	if authURL == "" {
		return "", "", oops.In(errDomain).New("google-mcp did not return a Google OAuth URL")
	}
	return authURL, text, nil
}

func (s *Server) postMCPJSONRPC(ctx context.Context, mcpURL, sessionID string, payload any) ([]byte, string, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", "", oops.In(errDomain).Wrapf(err, "marshal mcp request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, bytes.NewReader(raw))
	if err != nil {
		return nil, "", "", oops.In(errDomain).Wrapf(err, "build mcp request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		req.Header.Set(mcpSessionHeader, sessionID)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, "", "", oops.In(errDomain).Wrapf(err, "send mcp request")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		return nil, "", "", oops.In(errDomain).Wrapf(err, "read mcp response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", "", oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("google-mcp returned HTTP %d", resp.StatusCode)
	}

	outSession := strings.TrimSpace(resp.Header.Get(mcpSessionHeader))
	if outSession == "" {
		outSession = sessionID
	}
	return body, resp.Header.Get("Content-Type"), outSession, nil
}

func parseMCPJSONRPC(contentType string, body []byte) (mcpJSONRPCResponse, error) {
	jsonPayload := body
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		extracted, ok := extractSSEJSONData(body)
		if !ok {
			return mcpJSONRPCResponse{}, oops.In(errDomain).New("no JSON data event found in google-mcp SSE response")
		}
		jsonPayload = extracted
	}

	var rpcResp mcpJSONRPCResponse
	if err := json.Unmarshal(jsonPayload, &rpcResp); err != nil {
		return mcpJSONRPCResponse{}, oops.In(errDomain).Wrapf(err, "decode mcp json-rpc response")
	}
	if rpcResp.Error != nil {
		return mcpJSONRPCResponse{}, oops.In(errDomain).With("rpc_code", rpcResp.Error.Code).Errorf("google-mcp rpc error: %s", rpcResp.Error.Message)
	}
	return rpcResp, nil
}

func isGoogleMCPStartingError(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "no such host") || strings.Contains(lower, "connection refused")
}

func extractSSEJSONData(body []byte) ([]byte, bool) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	var last []byte
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		if json.Valid([]byte(data)) {
			last = []byte(data)
		}
	}
	if len(last) == 0 {
		return nil, false
	}
	return last, true
}
