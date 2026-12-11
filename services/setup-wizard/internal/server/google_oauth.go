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
	"strings"
	"syscall"

	"github.com/samber/oops"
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

func (s *Server) handleGoogleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(strings.TrimSpace(s.deps.GoogleMCPBaseURL), "/")
	if base == "" {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("google-mcp is not configured"))
		return
	}

	targetURL := base + "/oauth2callback"
	if r.URL.RawQuery != "" {
		targetURL += "?" + r.URL.RawQuery
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "build google-mcp oauth callback request"))
		return
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "reach google-mcp oauth callback"))
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "read google-mcp oauth callback response"))
		return
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.TrimSpace(r.URL.Query().Get("error")) == "" {
		s.mu.Lock()
		s.googleOAuthConnected = true
		s.mu.Unlock()
	}

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	if _, writeErr := w.Write(body); writeErr != nil {
		return
	}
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
			slog.WarnContext(r.Context(), "google-mcp service is not reachable yet", "error", err)
			writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("Google Workspace service is still starting up. Retrying automatically..."))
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
				"service_name":      "Google Workspace",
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
