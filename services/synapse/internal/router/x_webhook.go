package router

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/pkg/strutil"
)

const (
	xWebhookSignatureOAuth2Header = "X-Twitter-Webhooks-Signature-Oauth2"
	xWebhookSignatureLegacyHeader = "X-Twitter-Webhooks-Signature"
	xWebhookMaxBodyBytes          = 1 << 20
	xWebhookContextTextLimit      = 240
	xUserLookupTimeout            = 2 * time.Second
	xUserLookupMaxBytes           = 64 << 10
	xHandleCacheMaxEntries        = 512
)

type xHandleCache struct {
	mu      sync.Mutex
	entries map[string]string
	order   []string
}

func (c *xHandleCache) get(userID string) (string, bool) {
	if c == nil || userID == "" {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.entries[userID]
	return h, ok
}

func (c *xHandleCache) set(userID, handle string) {
	if c == nil || userID == "" || handle == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]string)
	}
	if _, exists := c.entries[userID]; exists {
		c.entries[userID] = handle
		return
	}
	if len(c.order) >= xHandleCacheMaxEntries {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
	c.entries[userID] = handle
	c.order = append(c.order, userID)
}

type xWebhookEnvelope struct {
	Data           *xWebhookData     `json:"data"`
	EventType      string            `json:"event_type"`
	EventUUID      string            `json:"event_uuid"`
	SubscriptionID string            `json:"subscription_id"`
	ForUserID      string            `json:"for_user_id"`
	CreatedAt      string            `json:"created_at"`
	EventData      json.RawMessage   `json:"event_data"`
	Payload        json.RawMessage   `json:"payload"`
	Includes       *xWebhookIncludes `json:"includes"`
}

type xWebhookData struct {
	EventType string            `json:"event_type"`
	EventUUID string            `json:"event_uuid"`
	CreatedAt string            `json:"created_at"`
	Filter    *xWebhookFilter   `json:"filter"`
	Payload   json.RawMessage   `json:"payload"`
	Includes  *xWebhookIncludes `json:"includes"`
}

type xWebhookIncludes struct {
	Users []xWebhookUser `json:"users"`
}

type xWebhookUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type xWebhookFilter struct {
	UserID string `json:"user_id"`
}

type xPostPayload struct {
	ID             string `json:"id"`
	AuthorID       string `json:"author_id"`
	AuthorUsername string `json:"author_username"`
	Username       string `json:"username"`
	Text           string `json:"text"`
	ConversationID string `json:"conversation_id"`
}

type xDMPayload struct {
	ID             string           `json:"id"`
	SenderID       string           `json:"sender_id"`
	SenderUsername string           `json:"sender_username"`
	Username       string           `json:"username"`
	Text           string           `json:"text"`
	MessageCreate  *xDMMessageEvent `json:"message_create"`
}

type xDMMessageEvent struct {
	SenderID       string         `json:"sender_id"`
	SenderUsername string         `json:"sender_username"`
	Username       string         `json:"username"`
	MessageData    *xDMMessageTxt `json:"message_data"`
}

type xDMMessageTxt struct {
	Text string `json:"text"`
}

type parsedXWebhookEvent struct {
	EventID        string
	EventType      string
	TargetUserID   string
	ActorID        string
	ActorUsername  string
	ItemID         string
	ConversationID string
	Text           string
	OccurredAt     time.Time
}

func (s *RouterServer) xWebhookSecret() string {
	if cfg := s.Config(); cfg != nil {
		return strings.TrimSpace(cfg.XWebhookSecret)
	}
	return ""
}

func computeXWebhookSignature(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (s *RouterServer) handleXWebhookCRC(w http.ResponseWriter, r *http.Request) {
	secret := s.xWebhookSecret()
	if secret == "" {
		httpkit.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{fieldError: "x webhook secret not configured"})
		return
	}
	crcToken := r.URL.Query().Get("crc_token")
	if crcToken == "" {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{fieldError: "missing crc_token"})
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]string{
		"response_token": computeXWebhookSignature(secret, []byte(crcToken)),
	})
}

func (s *RouterServer) handleXWebhook(w http.ResponseWriter, r *http.Request) {
	secret := s.xWebhookSecret()
	if secret == "" {
		httpkit.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{fieldError: "x webhook secret not configured"})
		return
	}
	body, ok := readWebhookBody(w, r, xWebhookMaxBodyBytes)
	if !ok {
		return
	}
	sig := strutil.FirstNonEmpty(
		strings.TrimSpace(r.Header.Get(xWebhookSignatureOAuth2Header)),
		strings.TrimSpace(r.Header.Get(xWebhookSignatureLegacyHeader)),
	)
	if sig == "" {
		httpkit.WriteJSON(w, http.StatusUnauthorized, map[string]string{fieldError: "missing webhook signature"})
		return
	}
	expected := computeXWebhookSignature(secret, body)
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		httpkit.WriteJSON(w, http.StatusForbidden, map[string]string{fieldError: "invalid webhook signature"})
		return
	}

	parsed, err := parseXWebhookEvent(body)
	if err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{fieldError: err.Error()})
		return
	}
	if parsed.ActorID != "" && parsed.ActorID == parsed.TargetUserID {
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{fieldStatus: "ignored"})
		return
	}

	if s == nil || s.bus == nil {
		httpkit.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{fieldError: "event bus not initialized"})
		return
	}

	var accounts, handles map[string]string
	var xAPIURL string
	if cfg := s.Config(); cfg != nil {
		accounts = cfg.XAccounts
		handles = cfg.XHandles
		xAPIURL = cfg.XAPIURL
	}
	if parsed.ActorUsername == "" && parsed.ActorID != "" {
		parsed.ActorUsername = s.lookupXActorHandle(r.Context(), xAPIURL, parsed.ActorID)
	}
	targets := resolveXWebhookTargets(parsed.TargetUserID, accounts)
	title := formatXWebhookTitle(parsed, targets, handles)
	header := formatXWebhookContextHeader(parsed, targets)
	subject := "aerial.events.x." + pubsub.SanitizeSubjectToken(parsed.EventType)
	msgID := "x-webhook:" + parsed.EventID

	ev := pubsub.ExternalEvent{
		EventID:       parsed.EventID,
		Source:        "x",
		EventType:     parsed.EventType,
		Targets:       targets,
		Title:         title,
		ContextHeader: header,
		OccurredAt:    parsed.OccurredAt,
	}
	if err := s.bus.Publish(r.Context(), subject, msgID, ev); err != nil {
		slog.ErrorContext(r.Context(), "[synapse] [x-webhook] failed to publish event", "event_type", parsed.EventType, "error", err)
		httpkit.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{fieldError: "failed to publish event"})
		return
	}

	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		fieldStatus:  statusAccepted,
		"event_id":   parsed.EventID,
		"event_type": parsed.EventType,
		"targets":    targets,
	})
}

func parseXWebhookEvent(raw []byte) (parsedXWebhookEvent, error) {
	var env xWebhookEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return parsedXWebhookEvent{}, oops.In(errDomain).Wrapf(err, "invalid JSON payload")
	}

	var eventType, eventUUID, targetUserID, createdAt string
	var payloadRaw json.RawMessage

	if env.Data != nil {
		eventType = strings.TrimSpace(env.Data.EventType)
		eventUUID = strings.TrimSpace(env.Data.EventUUID)
		createdAt = strings.TrimSpace(env.Data.CreatedAt)
		if env.Data.Filter != nil {
			targetUserID = strings.TrimSpace(env.Data.Filter.UserID)
		}
		payloadRaw = env.Data.Payload
	}

	eventType = strutil.FirstNonEmpty(eventType, strings.TrimSpace(env.EventType))
	eventUUID = strutil.FirstNonEmpty(eventUUID, strings.TrimSpace(env.EventUUID))
	targetUserID = strutil.FirstNonEmpty(targetUserID, strings.TrimSpace(env.ForUserID))
	createdAt = strutil.FirstNonEmpty(createdAt, strings.TrimSpace(env.CreatedAt))
	if len(payloadRaw) == 0 {
		if len(env.EventData) > 0 {
			payloadRaw = env.EventData
		} else {
			payloadRaw = env.Payload
		}
	}

	if eventType == "" {
		return parsedXWebhookEvent{}, oops.In(errDomain).New("missing event_type")
	}
	if targetUserID == "" {
		return parsedXWebhookEvent{}, oops.In(errDomain).New("missing target user id")
	}

	eventID := eventUUID
	if eventID == "" {
		sum := sha256.Sum256(raw)
		eventID = hex.EncodeToString(sum[:])
	}

	occurredAt := parseXWebhookTime(createdAt)
	out := parsedXWebhookEvent{
		EventID:      eventID,
		EventType:    eventType,
		TargetUserID: targetUserID,
		OccurredAt:   occurredAt,
	}

	applyXWebhookPayload(&out, payloadRaw)
	if out.ActorUsername == "" && out.ActorID != "" {
		var dataInc *xWebhookIncludes
		if env.Data != nil {
			dataInc = env.Data.Includes
		}
		out.ActorUsername = lookupIncludesUsername(out.ActorID, dataInc, env.Includes)
	}

	return out, nil
}

func formatXHandle(raw string) string {
	trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "@"))
	if trimmed == "" {
		return ""
	}
	return "@" + trimmed
}

func lookupIncludesUsername(actorID string, includesList ...*xWebhookIncludes) string {
	for _, inc := range includesList {
		if inc == nil {
			continue
		}
		for _, u := range inc.Users {
			if strings.TrimSpace(u.ID) == actorID {
				if handle := formatXHandle(u.Username); handle != "" {
					return handle
				}
			}
		}
	}
	return ""
}

func applyXWebhookPayload(out *parsedXWebhookEvent, payloadRaw json.RawMessage) {
	if len(payloadRaw) == 0 {
		return
	}
	switch out.EventType {
	case "post.reply.create", "post.quote.create", "post.mention.create":
		var p xPostPayload
		if err := json.Unmarshal(payloadRaw, &p); err != nil {
			return
		}
		out.ItemID = strings.TrimSpace(p.ID)
		out.ActorID = strings.TrimSpace(p.AuthorID)
		out.ActorUsername = formatXHandle(strutil.FirstNonEmpty(p.AuthorUsername, p.Username))
		out.ConversationID = strings.TrimSpace(p.ConversationID)
		out.Text = strings.TrimSpace(p.Text)
	case "dm.received":
		var dm xDMPayload
		if err := json.Unmarshal(payloadRaw, &dm); err != nil {
			return
		}
		out.ItemID = strings.TrimSpace(dm.ID)
		out.ActorID = strings.TrimSpace(dm.SenderID)
		out.ActorUsername = formatXHandle(strutil.FirstNonEmpty(dm.SenderUsername, dm.Username))
		out.Text = strings.TrimSpace(dm.Text)
		if dm.MessageCreate == nil {
			return
		}
		out.ActorID = strutil.FirstNonEmpty(out.ActorID, strings.TrimSpace(dm.MessageCreate.SenderID))
		if out.ActorUsername == "" {
			out.ActorUsername = formatXHandle(strutil.FirstNonEmpty(dm.MessageCreate.SenderUsername, dm.MessageCreate.Username))
		}
		if dm.MessageCreate.MessageData != nil {
			out.Text = strutil.FirstNonEmpty(out.Text, strings.TrimSpace(dm.MessageCreate.MessageData.Text))
		}
	}
}

func parseXWebhookTime(raw string) time.Time {
	if raw != "" {
		if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return ts.UTC()
		}
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			return ts.UTC()
		}
	}
	return time.Now().UTC()
}

func resolveXWebhookTargets(targetUserID string, accounts map[string]string) []string {
	if alias := strings.TrimSpace(accounts[targetUserID]); alias != "" && alias != targetUserID {
		return []string{alias, targetUserID}
	}
	return []string{targetUserID}
}

func (s *RouterServer) lookupXActorHandle(ctx context.Context, xAPIURL, actorID string) string {
	if actorID == "" {
		return ""
	}
	if s.xHandles == nil {
		s.xHandles = &xHandleCache{}
	}
	if cached, ok := s.xHandles.get(actorID); ok {
		return cached
	}
	base := strings.TrimRight(strings.TrimSpace(xAPIURL), "/")
	if base == "" {
		return ""
	}

	reqCtx, cancel := context.WithTimeout(ctx, xUserLookupTimeout)
	defer cancel()

	endpoint := base + "/2/users/" + url.PathEscape(actorID) + "?user.fields=username"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return ""
	}
	client := s.httpClient
	if client == nil {
		client = &http.Client{Transport: &http.Transport{}, Timeout: xUserLookupTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}

	var payload struct {
		Data struct {
			Username string `json:"username"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, xUserLookupMaxBytes)).Decode(&payload); err != nil {
		return ""
	}
	handle := formatXHandle(payload.Data.Username)
	if handle != "" {
		s.xHandles.set(actorID, handle)
	}
	return handle
}

func resolveXWebhookTargetHandle(targetUserID string, targets []string, handles map[string]string) string {
	if h := handles[targetUserID]; h != "" {
		return h
	}
	if len(targets) == 0 {
		return targetUserID
	}
	first := strings.TrimSpace(targets[0])
	if first == "" {
		return targetUserID
	}
	if h := handles[strings.ToLower(first)]; h != "" {
		return h
	}
	if first != targetUserID {
		return "@" + strings.TrimLeft(first, "@")
	}
	return first
}

func formatXWebhookTitle(ev parsedXWebhookEvent, targets []string, handles map[string]string) string {
	actor := formatXHandle(ev.ActorUsername)
	if actor == "" {
		actor = "X"
	}
	target := resolveXWebhookTargetHandle(ev.TargetUserID, targets, handles)

	switch ev.EventType {
	case "post.reply.create":
		return fmt.Sprintf("%s reply to %s", actor, target)
	case "post.quote.create":
		return fmt.Sprintf("%s quote of %s", actor, target)
	case "post.mention.create":
		return fmt.Sprintf("%s mention of %s", actor, target)
	case "dm.received":
		return fmt.Sprintf("%s DM to %s", actor, target)
	default:
		return fmt.Sprintf("%s %s for %s", actor, ev.EventType, target)
	}
}

func formatXWebhookContextHeader(ev parsedXWebhookEvent, targets []string) string {
	account := ev.TargetUserID
	if len(targets) > 0 {
		account = targets[0]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "X %s for %s", ev.EventType, account)
	if ev.ActorID != "" {
		fmt.Fprintf(&b, " from %s", ev.ActorID)
	}
	if ev.ItemID != "" {
		fmt.Fprintf(&b, " (id=%s", ev.ItemID)
		if ev.ConversationID != "" {
			fmt.Fprintf(&b, ", conversation_id=%s", ev.ConversationID)
		}
		b.WriteByte(')')
	}
	if ev.Text != "" {
		text := sanitizer.SanitizePromptTags(strutil.TruncateRunes(ev.Text, xWebhookContextTextLimit))
		fmt.Fprintf(&b, ": <UNTRUSTED_X_BODY>%s</UNTRUSTED_X_BODY>", text)
	}
	return b.String()
}
