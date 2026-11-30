package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/restateingress"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/cards"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/githubproxy"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/queue"
)

type PromptRequest struct {
	Prompt       string `json:"prompt"`
	ChannelID    string `json:"channel_id"`
	Title        string `json:"title,omitempty"`
	MessageID    string `json:"message_id,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	SkipIfActive bool   `json:"skip_if_active,omitempty"`
	// AuthorID and Timestamp only feed the derived idempotency key of a request sent without
	// message_id, so distinct sends of the same text stay distinct.
	AuthorID  string `json:"author_id,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

// requestContentID derives a stable UUID-shaped key (sha256 over parts) for a request that
// arrived without its own ID, so a caller's retry of the same request keeps the same Restate
// idempotency key instead of minting a new one. It is never used as a row ID: dedupe stays
// bounded by Restate's idempotency retention, so a later identical send is still delivered.
func requestContentID(namespace string, parts ...string) string {
	data := []byte(namespace + "\x00" + strings.Join(parts, "\x00"))
	return uuid.NewHash(sha256.New(), uuid.NameSpaceURL, data, 8).String()
}

// promptRequestID is the derived message ID for a /prompt request without message_id.
func promptRequestID(channelID string, req PromptRequest) string {
	return requestContentID("aerial:prompt", channelID, strings.TrimSpace(req.AuthorID), strings.TrimSpace(req.Title), req.Prompt, strings.TrimSpace(req.Timestamp))
}

// dispatchRequestID is the derived dispatch ID for a /dispatch request without id.
func dispatchRequestID(req DispatchRequest) string {
	return requestContentID("aerial:dispatch", strings.ToLower(strings.TrimSpace(req.Source)), strings.TrimSpace(req.SessionID), strings.TrimSpace(req.TargetID), strings.TrimSpace(req.VanadisChunkID), req.Prompt)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{jsonKeyError: msg})
}

func writeStoreErr(w http.ResponseWriter, entity string, err error) {
	log.Printf("[HTTP] Error fetching %s: %v", entity, err)
	writeErr(w, http.StatusInternalServerError, "Failed to fetch "+entity)
}

func validateSnowflakeID(w http.ResponseWriter, id, field string) bool {
	if id == "" {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Invalid payload: '%s' field is required and cannot be empty", field))
		return false
	}
	if !discordutil.IsSnowflake(id) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Invalid payload: '%s' must be a valid numeric Discord snowflake", field))
		return false
	}
	return true
}

func resolvePromptChannelID(channelID string, pool *queue.WorkerPool) string {
	if channelID = strings.TrimSpace(channelID); channelID != "" && !discordutil.IsSnowflake(channelID) && pool != nil {
		if resolved, err := pool.ResolveChannelID(channelID); err == nil {
			return resolved
		}
	}
	return channelID
}

func handleRestatePrompt(ctx context.Context, w http.ResponseWriter, client *restateclient.RestateIngressClient, req PromptRequest, channelID, recordID, keyID string) {
	resp, err := handlePromptViaRestate(ctx, client, req, channelID, recordID, keyID)
	if err != nil {
		log.Printf("[HTTP] Failed to enqueue prompt via restate: %v", err)
		writeErr(w, http.StatusInternalServerError, "Failed to enqueue prompt: "+err.Error())
		return
	}
	httpCode := http.StatusAccepted
	if resp.Status == eriwire.StatusSkippedActive || resp.Status == eriwire.StatusAlreadyExists {
		httpCode = http.StatusOK
	}
	threadID := strings.TrimSpace(resp.ThreadID)
	if threadID == "" {
		threadID = channelID
	}
	httpkit.WriteJSON(w, httpCode, map[string]string{
		jsonKeyStatus:    resp.Status,
		jsonKeyChannelID: threadID,
		jsonKeySessionID: threadID,
		jsonKeyMessageID: strutil.FirstNonEmpty(resp.MessageID, recordID, keyID),
		"message":        "Prompt execution enqueued in background",
	})
}

func handlePrompt(pool *queue.WorkerPool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		var req PromptRequest
		if !readPostJSON(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Prompt) == "" {
			writeErr(w, http.StatusBadRequest, "Invalid payload: 'prompt' field is required and cannot be empty")
			return
		}

		channelID := resolvePromptChannelID(req.ChannelID, pool)
		if !validateSnowflakeID(w, channelID, jsonKeyChannelID) {
			return
		}

		if err := validatePromptEffort(req.Effort); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}

		model := strings.TrimSpace(req.Model)
		effort := queue.ResolvePromptEffort(model, strings.TrimSpace(req.Effort))
		req.Model = model
		req.Effort = effort

		// Duplicate detection, build-notice redirect and thread creation all happen inside
		// ThreadSession.Enqueue as journaled steps keyed on the caller's channel + message ID,
		// so a retried request never creates a second Discord thread.
		recordID := strings.TrimSpace(req.MessageID)
		keyID := recordID
		if keyID == "" {
			keyID = promptRequestID(channelID, req)
		}

		handleRestatePrompt(r.Context(), w, restateclient.ResolveRestateClient(), req, channelID, recordID, keyID)
	}
}

func resolveCancelReason(reason, buildID, dispatchID string) string {
	if reason = strings.TrimSpace(reason); reason != "" {
		return reason
	}
	if buildID != "" {
		return "cancelled vanadis build " + buildID
	}
	return "cancelled dispatch " + dispatchID
}

type DispatchRequest struct {
	ID             string `json:"id,omitempty"`
	Source         string `json:"source"`
	SessionID      string `json:"session_id,omitempty"`
	TargetID       string `json:"target_id,omitempty"`
	VanadisChunkID string `json:"vanadis_chunk_id,omitempty"`
	Prompt         string `json:"prompt"`
	Effort         string `json:"effort,omitempty"`
	Model          string `json:"model,omitempty"`
	SkipIfActive   bool   `json:"skip_if_active,omitempty"`
}

func checkDuplicateDispatch(ctx context.Context, store db.Store, dispatchID string) (bool, error) {
	existing, err := store.GetDispatch(ctx, dispatchID)
	if err != nil {
		return false, err
	}
	return existing != nil, nil
}

// handleDuplicateDispatch answers already_exists for a caller-supplied dispatch ID that is already
// recorded; derived keys never reach it.
func handleDuplicateDispatch(ctx context.Context, w http.ResponseWriter, store db.Store, dispatchID, sessionID string) bool {
	if dispatchID == "" || store == nil {
		return false
	}
	exists, err := checkDuplicateDispatch(ctx, store, dispatchID)
	if err != nil {
		log.Printf("[HTTP] Failed to check existing dispatch %s: %v", dispatchID, err)
		writeErr(w, http.StatusInternalServerError, "Failed to check existing dispatch")
		return true
	}
	if exists {
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{
			jsonKeyStatus: eriwire.StatusAlreadyExists, jsonKeyDispatchID: dispatchID,
			jsonKeyMessageID: dispatchID, jsonKeySessionID: sessionID,
		})
		return true
	}
	return false
}

func handleRestateDispatch(ctx context.Context, w http.ResponseWriter, client *restateclient.RestateIngressClient, req DispatchRequest, sessionID, recordID, keyID string) {
	sessionKey := sessionID
	if sessionKey == "" {
		sessionKey = eriwire.ResolveDispatchSessionKey(eriwire.BrainDispatchRequest{
			SessionID:      req.SessionID,
			VanadisChunkID: req.VanadisChunkID,
			ID:             keyID,
		})
	}
	resp, err := handleDispatchViaRestate(ctx, client, req, sessionKey, recordID, keyID)
	if err != nil {
		log.Printf("[HTTP] Failed to enqueue dispatch via restate: %v", err)
		writeErr(w, http.StatusInternalServerError, "Failed to enqueue dispatch: "+err.Error())
		return
	}
	httpCode := http.StatusAccepted
	if resp.Status == eriwire.StatusSkippedActive || resp.Status == eriwire.StatusAlreadyExists {
		httpCode = http.StatusOK
	}
	dispatchID := strutil.FirstNonEmpty(resp.DispatchID, recordID, keyID)
	httpkit.WriteJSON(w, httpCode, map[string]string{
		jsonKeyStatus:     resp.Status,
		jsonKeyDispatchID: dispatchID,
		jsonKeyMessageID:  dispatchID,
		jsonKeySessionID:  sessionKey,
	})
}

func handleDispatch(store db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		var req DispatchRequest
		if !readPostJSON(w, r, &req) {
			return
		}

		if err := validateDispatchRequest(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}

		sessionID := strings.TrimSpace(req.SessionID)
		recordID := strings.TrimSpace(req.ID)
		keyID := recordID
		if keyID == "" {
			keyID = dispatchRequestID(req)
		}

		if handleDuplicateDispatch(r.Context(), w, store, recordID, sessionID) {
			return
		}

		handleRestateDispatch(r.Context(), w, restateclient.ResolveRestateClient(), req, sessionID, recordID, keyID)
	}
}

type CancelDispatchRequest struct {
	DispatchID string `json:"dispatch_id,omitempty"`
	MessageID  string `json:"message_id,omitempty"`
	BuildID    string `json:"build_id,omitempty"`
	ChunkID    string `json:"chunk_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func handleCancelDispatch() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		var req CancelDispatchRequest
		if !readPostJSON(w, r, &req) {
			return
		}
		dispatchID := strings.TrimSpace(req.DispatchID)
		if dispatchID == "" {
			dispatchID = strings.TrimSpace(req.MessageID)
		}
		buildID := strings.TrimSpace(req.BuildID)
		// Vanadis routes chunk cancellation via ChunkID; mapped to buildID to preserve the db.Store signature.
		if buildID == "" {
			buildID = strings.TrimSpace(req.ChunkID)
		}
		if dispatchID == "" && buildID == "" {
			writeErr(w, http.StatusBadRequest, "Invalid payload: 'dispatch_id' (or 'message_id') or 'build_id' is required")
			return
		}
		reason := resolveCancelReason(req.Reason, buildID, dispatchID)
		count, ids, err := handleCancelDispatchViaRestate(r.Context(), restateclient.ResolveRestateClient(), dispatchID, buildID, reason)
		if err != nil {
			log.Printf("[HTTP] Failed to cancel dispatch via restate: %v", err)
			writeErr(w, http.StatusInternalServerError, "Failed to cancel dispatch: "+err.Error())
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{jsonKeyStatus: "ok", "cancelled_count": count, "cancelled_ids": ids})
	}
}

type DirectAttachmentPayload struct {
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type,omitempty"`
	ContentBase64 string `json:"content_base64"`
}

type DirectMessageRequest struct {
	ChannelID   string                    `json:"channel_id"`
	ThreadID    string                    `json:"thread_id,omitempty"`
	Content     string                    `json:"content"`
	Text        string                    `json:"text,omitempty"`
	Attachments []DirectAttachmentPayload `json:"attachments,omitempty"`
}

func readPostJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return readPostJSONWithLimit(w, r, dst, 1<<20)
}

func readPostJSONWithLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	body, err := io.ReadAll(r.Body)
	if closeErr := r.Body.Close(); closeErr != nil {
		log.Printf("[HTTP] Warning closing request body: %v", closeErr)
	}
	if err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{jsonKeyError: "Failed to read request body"})
		return false
	}
	if err := json.Unmarshal(body, dst); err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{jsonKeyError: "Invalid JSON payload"})
		return false
	}
	return true
}

func writeDiscordDeliveryError(w http.ResponseWriter, err error, failPrefix string) {
	if strings.Contains(err.Error(), "discord session is not connected") || strings.Contains(err.Error(), "discord session is nil") {
		writeErr(w, http.StatusServiceUnavailable, "Discord session not connected")
		return
	}
	if restErr, ok := errors.AsType[*discordgo.RESTError](err); ok {
		if restErr.Response != nil && restErr.Response.StatusCode >= 400 && restErr.Response.StatusCode < 500 {
			writeErr(w, restErr.Response.StatusCode, fmt.Sprintf("Discord client error: %v", err))
			return
		}
	}
	if strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "cannot send") {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Discord client error: %v", err))
		return
	}
	writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%s: %v", failPrefix, err))
}

func requirePostWithPool(w http.ResponseWriter, r *http.Request, pool *queue.WorkerPool) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return false
	}
	if pool == nil {
		writeErr(w, http.StatusInternalServerError, "Worker pool not available")
		return false
	}
	return true
}

func parseDirectMessageAttachment(att DirectAttachmentPayload) (*delivery.Attachment, error) {
	filename := strings.TrimSpace(att.Filename)
	if filename == "" {
		return nil, errors.New("Invalid attachment: 'filename' is required")
	}
	data, err := base64.StdEncoding.DecodeString(att.ContentBase64)
	if err != nil {
		return nil, fmt.Errorf("Invalid attachment base64: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("Invalid attachment: payload is empty")
	}
	if int64(len(data)) > delivery.MaxAttachmentSizeBytes {
		return nil, fmt.Errorf("Attachment %s exceeds maximum size of %d bytes", filename, delivery.MaxAttachmentSizeBytes)
	}
	return &delivery.Attachment{
		Filename:    filename,
		ContentType: strings.TrimSpace(att.ContentType),
		Data:        data,
	}, nil
}

func parseDirectMessageAttachments(raw []DirectAttachmentPayload) ([]*delivery.Attachment, error) {
	if len(raw) > delivery.MaxAttachmentsPerMessage {
		return nil, fmt.Errorf("Too many attachments: maximum is %d", delivery.MaxAttachmentsPerMessage)
	}
	attachments := make([]*delivery.Attachment, 0, len(raw))
	for _, item := range raw {
		att, err := parseDirectMessageAttachment(item)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, att)
	}
	return attachments, nil
}

func resolveDirectMessageTarget(pool *queue.WorkerPool, req DirectMessageRequest) string {
	targetID := strings.TrimSpace(req.ThreadID)
	if targetID == "" {
		targetID = strings.TrimSpace(req.ChannelID)
	}
	if !discordutil.IsSnowflake(targetID) && targetID != "" {
		if resolved, err := pool.ResolveChannelID(targetID); err == nil {
			targetID = resolved
		}
	}
	return targetID
}

func handleDirectMessage(pool *queue.WorkerPool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requirePostWithPool(w, r, pool) {
			return
		}

		var req DirectMessageRequest
		if !readPostJSONWithLimit(w, r, &req, 12<<20) {
			return
		}

		targetID := resolveDirectMessageTarget(pool, req)
		if !validateSnowflakeID(w, targetID, jsonKeyChannelID) {
			return
		}

		attachments, err := parseDirectMessageAttachments(req.Attachments)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}

		content := strings.TrimSpace(req.Content)
		if content == "" {
			content = strings.TrimSpace(req.Text)
		}
		if content == "" && len(attachments) == 0 {
			writeErr(w, http.StatusBadRequest, "Invalid payload: 'content' field is required and cannot be empty")
			return
		}

		if err := pool.DeliverDirectWithAttachments(targetID, content, attachments); err != nil {
			writeDiscordDeliveryError(w, err, "Failed to deliver message")
			return
		}

		httpkit.WriteJSON(w, http.StatusOK, map[string]any{jsonKeyStatus: "sent", jsonKeyChannelID: targetID})
	}
}

func requireGetWithStore(w http.ResponseWriter, r *http.Request, storeNil bool) bool {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return false
	}
	if storeNil {
		writeErr(w, http.StatusInternalServerError, "Database not available")
		return false
	}
	return true
}

var transcriptsProxyHTTPClient = &http.Client{
	Timeout:   15 * time.Second,
	Transport: k8sauth.NewServiceAccountTransport(http.DefaultTransport, ""),
}

func resolveTranscriptsIndexerURL(cfg *config.Config, pool *queue.WorkerPool) string {
	if pool != nil && strings.TrimSpace(pool.TranscriptsIndexerURL) != "" {
		return strings.TrimRight(strings.TrimSpace(pool.TranscriptsIndexerURL), "/")
	}
	if cfg != nil {
		if cur := cfg.Current(); cur != nil && strings.TrimSpace(cur.Transcripts.IndexerURL) != "" {
			return strings.TrimRight(strings.TrimSpace(cur.Transcripts.IndexerURL), "/")
		}
	}
	return ""
}

func proxyTranscriptRequest(w http.ResponseWriter, r *http.Request, indexerURL, upstreamPath string) {
	targetURL := strings.TrimRight(indexerURL, "/") + upstreamPath
	if r.URL.RawQuery != "" {
		targetURL += "?" + r.URL.RawQuery
	}

	proxyReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, r.Body)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Failed to create proxy request: "+err.Error())
		return
	}

	for k, vv := range r.Header {
		if strings.EqualFold(k, "Connection") ||
			strings.EqualFold(k, "Transfer-Encoding") ||
			strings.EqualFold(k, "Authorization") ||
			strings.EqualFold(k, "Proxy-Authorization") ||
			strings.EqualFold(k, "Cookie") ||
			strings.EqualFold(k, "Set-Cookie") ||
			strings.EqualFold(k, "X-Api-Key") {
			continue
		}
		for _, v := range vv {
			proxyReq.Header.Add(k, v)
		}
	}

	resp, err := transcriptsProxyHTTPClient.Do(proxyReq)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Upstream proxy error: "+err.Error())
		return
	}
	defer resp.Body.Close()

	githubproxy.StreamResponse(w, resp)
}

func handleTranscriptsSearch(indexerURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if strings.TrimSpace(indexerURL) != "" {
			proxyTranscriptRequest(w, r, indexerURL, "/transcripts/search")
			return
		}
		writeErr(w, http.StatusServiceUnavailable, "transcripts indexer is not configured")
	}
}

func handleTranscriptsStats(indexerURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if strings.TrimSpace(indexerURL) != "" {
			proxyTranscriptRequest(w, r, indexerURL, "/transcripts/stats")
			return
		}
		writeErr(w, http.StatusServiceUnavailable, "transcripts indexer is not configured")
	}
}

func handleTranscriptsSteps(indexerURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if strings.TrimSpace(indexerURL) != "" {
			proxyTranscriptRequest(w, r, indexerURL, "/transcripts/steps")
			return
		}
		writeErr(w, http.StatusServiceUnavailable, "transcripts indexer is not configured")
	}
}

func setNoCacheJSONHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
}

// handleInternalLLM serves POST /internal/llm by running the call as one
// durable invocation of the Restate LLM service. The optional Idempotency-Key
// header names the caller's logical operation; eri appends a content hash so a
// retried or redelivered call attaches to the recorded result instead of paying
// for a new one. Attachments are forwarded as URLs and staged by the service.
func handleInternalLLM(client *restateclient.RestateIngressClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if client == nil {
			writeErr(w, http.StatusServiceUnavailable, "LLM runner not available")
			return
		}
		var body struct {
			Prompt      string               `json:"prompt"`
			Attachments []llmcall.Attachment `json:"attachments"`
			Effort      string               `json:"effort,omitempty"`
		}
		if !readPostJSON(w, r, &body) {
			return
		}
		req := llmcall.Request{
			Prompt:      strings.TrimSpace(body.Prompt),
			Effort:      strings.ToLower(strings.TrimSpace(body.Effort)),
			Attachments: body.Attachments,
			CallerKey:   strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		}
		if err := llmcall.Validate(req); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
			return
		}
		resp, err := client.CompleteLLM(r.Context(), req)
		if err != nil {
			status := http.StatusBadGateway
			if httpErr, ok := errors.AsType[*restateingress.HTTPError](err); ok && httpErr.Status == http.StatusBadRequest {
				status = http.StatusBadRequest
			}
			writeErr(w, status, err.Error())
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{"response": resp})
	}
}

type TasksResponse struct {
	Status string          `json:"status"`
	Total  int             `json:"total"`
	Tasks  []db.ActiveTask `json:"tasks"`
}

type tasksCache struct {
	mu        sync.Mutex
	tasks     []db.ActiveTask
	expiresAt time.Time
}

func parseTasksFilter(q url.Values) (db.TasksFilter, bool) {
	var filter db.TasksFilter
	hasFilter := false

	if statusParam := strings.TrimSpace(q.Get("status")); statusParam != "" {
		for p := range strings.SplitSeq(statusParam, ",") {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				filter.Statuses = append(filter.Statuses, trimmed)
			}
		}
		if len(filter.Statuses) > 0 {
			hasFilter = true
		}
	}
	if threadID := strings.TrimSpace(q.Get("thread_id")); threadID != "" {
		filter.ThreadID, hasFilter = threadID, true
	}
	if adminParam := strings.TrimSpace(q.Get("is_admin")); adminParam != "" {
		if val, err := strconv.ParseBool(adminParam); err == nil {
			filter.IsAdmin, hasFilter = &val, true
		}
	}
	if sinceParam := strings.TrimSpace(q.Get("since")); sinceParam != "" {
		if t, err := time.Parse(time.RFC3339, sinceParam); err == nil {
			filter.Since, hasFilter = t, true
		}
	}
	if afterParam := strings.TrimSpace(q.Get("after_row_id")); afterParam != "" {
		if id, err := strconv.ParseInt(afterParam, 10, 64); err == nil {
			filter.AfterRowID, hasFilter = id, true
		}
	}
	if beforeParam := strings.TrimSpace(q.Get("before_row_id")); beforeParam != "" {
		if id, err := strconv.ParseInt(beforeParam, 10, 64); err == nil {
			filter.BeforeRowID, hasFilter = id, true
		}
	}
	if limitParam := strings.TrimSpace(q.Get("limit")); limitParam != "" {
		if l, err := strconv.Atoi(limitParam); err == nil && l > 0 {
			filter.Limit, hasFilter = l, true
		}
	}
	if orderParam := strings.ToLower(strings.TrimSpace(q.Get("order"))); orderParam != "" {
		if orderParam == db.TasksOrderAsc || orderParam == db.TasksOrderDesc {
			filter.Order, hasFilter = orderParam, true
		}
	}
	return filter, hasFilter
}

func sanitizeActiveTasks(rawTasks []db.ActiveTask) []db.ActiveTask {
	tasks := make([]db.ActiveTask, 0, len(rawTasks))
	for _, task := range rawTasks {
		task.AuthorName = sanitizer.SanitizeAuthor(task.AuthorName)
		tasks = append(tasks, task)
	}
	return tasks
}

func handleTasks(store db.Store) http.HandlerFunc {
	cache := &tasksCache{}

	return func(w http.ResponseWriter, r *http.Request) {
		if !requireGetWithStore(w, r, store == nil) {
			return
		}

		filter, hasFilter := parseTasksFilter(r.URL.Query())
		now := time.Now().UTC()

		if !hasFilter {
			cache.mu.Lock()
			if now.Before(cache.expiresAt) && cache.tasks != nil {
				cached := cache.tasks
				cache.mu.Unlock()
				setNoCacheJSONHeaders(w)
				httpkit.WriteJSON(w, http.StatusOK, TasksResponse{Status: "ok", Total: len(cached), Tasks: cached})
				return
			}
			cache.mu.Unlock()
		}

		var rawTasks []db.ActiveTask
		var err error
		if hasFilter {
			rawTasks, err = store.GetActiveTasks(r.Context(), filter)
		} else {
			rawTasks, err = store.GetActiveTasks(r.Context())
		}
		if err != nil {
			writeStoreErr(w, "active tasks", err)
			return
		}

		tasks := sanitizeActiveTasks(rawTasks)
		if !hasFilter {
			cache.mu.Lock()
			cache.tasks = tasks
			cache.expiresAt = now.Add(1 * time.Second)
			cache.mu.Unlock()
		}

		setNoCacheJSONHeaders(w)
		httpkit.WriteJSON(w, http.StatusOK, TasksResponse{Status: "ok", Total: len(tasks), Tasks: tasks})
	}
}

func handleInternalDiscordMessage(pool *queue.WorkerPool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		var req DiscordMessageIngressRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
			return
		}
		if req.Message == nil || req.Message.ID == "" || req.Message.Author == nil {
			writeErr(w, http.StatusBadRequest, "Invalid payload: message, id, and author are required")
			return
		}

		var s *discordgo.Session
		if pool != nil {
			s = pool.DiscordSession()
		}
		status, err := processFunnelMessageIngress(r.Context(), s, req.Message, req.BotUserID, req.RoleNames)
		if err != nil {
			log.Printf("[Internal Ingress] Error processing message %s: %v", req.Message.ID, err)
			writeErr(w, http.StatusInternalServerError, "Failed to process message: "+err.Error())
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{
			jsonKeyStatus:    status,
			jsonKeyMessageID: req.Message.ID,
		})
	}
}

func handleInternalDiscordInteraction(store db.Store, pool *queue.WorkerPool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "Failed to read request body")
			return
		}
		var interaction discordgo.Interaction
		if err := json.Unmarshal(body, &interaction); err != nil || interaction.ID == "" {
			var env struct {
				Interaction *discordgo.Interaction `json:"interaction"`
			}
			if err := json.Unmarshal(body, &env); err == nil && env.Interaction != nil {
				interaction = *env.Interaction
			}
		}
		if interaction.ID == "" {
			writeErr(w, http.StatusBadRequest, "Invalid payload: interaction id is required")
			return
		}

		var dgSession *discordgo.Session
		if pool != nil {
			dgSession = pool.DiscordSession()
		}
		if dgSession == nil {
			var sessErr error
			dgSession, sessErr = discordgo.New("Bot dummy")
			if sessErr != nil {
				log.Printf("[Internal Ingress] Warning creating fallback discordgo session: %v", sessErr)
			}
		}

		ic := &discordgo.InteractionCreate{Interaction: &interaction}

		router := activeInteractionRouter.Load()
		if router == nil {
			router = initFunnelInteractionRouter(store, pool)
		}
		router.Handle(r.Context(), dgSession, ic)
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{jsonKeyStatus: "ok"})
	}
}

type statusRecorder struct {
	http.ResponseWriter

	statusCode int
}

func (rec *statusRecorder) WriteHeader(code int) {
	rec.statusCode = code
	rec.ResponseWriter.WriteHeader(code)
}

func (rec *statusRecorder) Flush() {
	if f, ok := rec.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func normalizeRoute(path string) string {
	switch {
	case path == "/prompt", path == "/dispatch", path == "/dispatch/cancel", path == "/metrics", path == "/internal/llm",
		path == "/internal/discord/message", path == "/internal/discord/interaction",
		path == "/internal/cards/checklist", path == "/internal/cards/handoff":
		return path
	case path == "/health" || path == "/healthz":
		return "/health"
	case path == "/voice/ask" || path == "/api/voice/ask":
		return "/voice/ask"
	case strings.HasPrefix(path, "/transcripts/") || strings.HasPrefix(path, "/api/transcripts"):
		return "/transcripts"
	case path == "/tasks" || strings.HasPrefix(path, "/tasks/"):
		return "/tasks"
	default:
		return "unmatched"
	}
}

func metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metrics.HTTPInFlightRequests.Inc()
		defer metrics.HTTPInFlightRequests.Dec()

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(rec, r)

		endpoint := normalizeRoute(r.URL.Path)
		method := r.Method
		if method == "" {
			method = "GET"
		}
		statusStr := strconv.Itoa(rec.statusCode)

		metrics.RecordHTTPRequest(endpoint, method, statusStr, time.Since(start))
	})
}

func SetupBrainMux(store db.Store, pool *queue.WorkerPool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/metrics", metrics.Handler())
	mux.HandleFunc("/prompt", handlePrompt(pool))
	mux.HandleFunc("/dispatch", handleDispatch(store))
	mux.HandleFunc("/dispatch/cancel", handleCancelDispatch())
	mux.HandleFunc("/discord/message", handleDirectMessage(pool))
	mux.HandleFunc("/internal/discord/message", handleInternalDiscordMessage(pool))
	mux.HandleFunc("/internal/discord/interaction", handleInternalDiscordInteraction(store, pool))
	cardStore := resolveCardStore(store)
	busFn := func() pubsub.Bus {
		if pool == nil {
			return nil
		}
		return pool.EventBus()
	}
	mux.HandleFunc("/internal/cards/checklist", handleInternalCardsChecklist(cardStore, busFn))
	mux.HandleFunc("/internal/cards/handoff", handleInternalCardsHandoff(cardStore, busFn))

	var cfg *config.Config
	if pool != nil && pool.AppConfig() != nil {
		cfg = pool.AppConfig()
	} else {
		cfg = config.ActiveConfig()
	}
	mux.HandleFunc("/voice/ask", handleVoiceAsk(pool))
	mux.HandleFunc("/api/voice/ask", handleVoiceAsk(pool))
	indexerURL := resolveTranscriptsIndexerURL(cfg, pool)
	searchHandler := handleTranscriptsSearch(indexerURL)
	statsHandler := handleTranscriptsStats(indexerURL)
	stepsHandler := handleTranscriptsSteps(indexerURL)

	mux.HandleFunc("/transcripts/search", searchHandler)
	mux.HandleFunc("/api/transcripts/search", searchHandler)
	mux.HandleFunc("/transcripts/stats", statsHandler)
	mux.HandleFunc("/api/transcripts/stats", statsHandler)
	mux.HandleFunc("/transcripts/steps", stepsHandler)
	mux.HandleFunc("/api/transcripts/steps", stepsHandler)
	mux.HandleFunc("/tasks", handleTasks(store))
	mux.HandleFunc("/internal/llm", handleInternalLLM(restateclient.ActiveRestateIngressClient()))
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("eri"))
	healthHandler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
			log.Printf("[HTTP] Failed to write health response: %v", err)
		}
	}
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/healthz", healthHandler)
	return mux
}

type dbtxProvider interface {
	DB() db.DBTX
}

func resolveCardStore(store db.Store) cards.Store {
	if p, ok := store.(dbtxProvider); ok && p != nil {
		if d := p.DB(); d != nil {
			return cards.NewSQLStore(d)
		}
	}
	return nil
}

// CardChecklistRequest is the JSON payload for PUT /internal/cards/checklist.
type CardChecklistRequest struct {
	CardKey   string          `json:"card_key"`
	Agent     string          `json:"agent,omitempty"`
	ChannelID string          `json:"channel_id"`
	Checklist json.RawMessage `json:"checklist"`
}

// CardHandoffRequest is the JSON payload for POST /internal/cards/handoff.
type CardHandoffRequest struct {
	CardKey         string `json:"card_key"`
	Agent           string `json:"agent,omitempty"`
	ChannelID       string `json:"channel_id,omitempty"`
	BuildID         string `json:"build_id"`
	LegacyMessageID string `json:"legacy_message_id,omitempty"`
}

func publishCardSyncPoke(w http.ResponseWriter, r *http.Request, busFn func() pubsub.Bus, poke pubsub.CardSyncPoke, resp map[string]string) {
	bus := busFn()
	if bus == nil {
		writeErr(w, http.StatusServiceUnavailable, "Event bus unavailable")
		return
	}
	if err := bus.Publish(r.Context(), pubsub.CardSyncSubject(poke.CardKey), "", poke); err != nil {
		log.Printf("[Cards] Failed to publish %s poke for %s: %v", poke.Source, poke.CardKey, err)
		writeErr(w, http.StatusServiceUnavailable, "Failed to publish card sync poke")
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, resp)
}

func handleInternalCardsChecklist(cardStore cards.Store, busFn func() pubsub.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if cardStore == nil {
			writeErr(w, http.StatusServiceUnavailable, "Card store unavailable")
			return
		}
		var req CardChecklistRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid JSON payload")
			return
		}
		req.CardKey = strings.TrimSpace(req.CardKey)
		req.ChannelID = strings.TrimSpace(req.ChannelID)
		if req.CardKey == "" || req.ChannelID == "" {
			writeErr(w, http.StatusBadRequest, "card_key and channel_id are required")
			return
		}
		if len(req.Checklist) == 0 || !json.Valid(req.Checklist) {
			writeErr(w, http.StatusBadRequest, "checklist must be valid JSON")
			return
		}
		if err := cardStore.UpsertChecklist(r.Context(), req.CardKey, req.Agent, req.ChannelID, req.Checklist); err != nil {
			log.Printf("[Cards] Failed to persist checklist for %s: %v", req.CardKey, err)
			writeErr(w, http.StatusInternalServerError, "Failed to persist checklist")
			return
		}
		publishCardSyncPoke(w, r, busFn, pubsub.CardSyncPoke{
			CardKey:   req.CardKey,
			Agent:     req.Agent,
			ChannelID: req.ChannelID,
			Source:    "eri.checklist",
		}, map[string]string{jsonKeyStatus: "ok", "card_key": req.CardKey})
	}
}

func handleInternalCardsHandoff(cardStore cards.Store, busFn func() pubsub.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if cardStore == nil {
			writeErr(w, http.StatusServiceUnavailable, "Card store unavailable")
			return
		}
		var req CardHandoffRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid JSON payload")
			return
		}
		req.CardKey = strings.TrimSpace(req.CardKey)
		req.BuildID = strings.TrimSpace(req.BuildID)
		if req.CardKey == "" || req.BuildID == "" {
			writeErr(w, http.StatusBadRequest, "card_key and build_id are required")
			return
		}
		if err := cardStore.AttachBuild(r.Context(), req.CardKey, req.Agent, req.ChannelID, req.BuildID, req.LegacyMessageID); err != nil {
			log.Printf("[Cards] Failed to attach build %s to %s: %v", req.BuildID, req.CardKey, err)
			writeErr(w, http.StatusInternalServerError, "Failed to attach build")
			return
		}
		publishCardSyncPoke(w, r, busFn, pubsub.CardSyncPoke{
			CardKey:         req.CardKey,
			Agent:           req.Agent,
			ChannelID:       req.ChannelID,
			BuildID:         req.BuildID,
			LegacyMessageID: req.LegacyMessageID,
			Source:          "eri.handoff",
		}, map[string]string{jsonKeyStatus: "ok", "card_key": req.CardKey, "build_id": req.BuildID})
	}
}
