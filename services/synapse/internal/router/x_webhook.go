package router

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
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
)

type xWebhookEnvelope struct {
	Data           *xWebhookData   `json:"data"`
	EventType      string          `json:"event_type"`
	EventUUID      string          `json:"event_uuid"`
	SubscriptionID string          `json:"subscription_id"`
	ForUserID      string          `json:"for_user_id"`
	CreatedAt      string          `json:"created_at"`
	EventData      json.RawMessage `json:"event_data"`
	Payload        json.RawMessage `json:"payload"`
}

type xWebhookData struct {
	EventType string          `json:"event_type"`
	EventUUID string          `json:"event_uuid"`
	CreatedAt string          `json:"created_at"`
	Filter    *xWebhookFilter `json:"filter"`
	Payload   json.RawMessage `json:"payload"`
}

type xWebhookFilter struct {
	UserID string `json:"user_id"`
}

type xPostPayload struct {
	ID             string `json:"id"`
	AuthorID       string `json:"author_id"`
	Text           string `json:"text"`
	ConversationID string `json:"conversation_id"`
}

type xDMPayload struct {
	ID            string           `json:"id"`
	SenderID      string           `json:"sender_id"`
	Text          string           `json:"text"`
	MessageCreate *xDMMessageEvent `json:"message_create"`
}

type xDMMessageEvent struct {
	SenderID    string         `json:"sender_id"`
	MessageData *xDMMessageTxt `json:"message_data"`
}

type xDMMessageTxt struct {
	Text string `json:"text"`
}

type parsedXWebhookEvent struct {
	EventID        string
	EventType      string
	TargetUserID   string
	ActorID        string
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

	var accounts map[string]string
	if cfg := s.Config(); cfg != nil {
		accounts = cfg.XAccounts
	}
	targets := resolveXWebhookTargets(parsed.TargetUserID, accounts)
	header := formatXWebhookContextHeader(parsed, targets)
	subject := "aerial.events.x." + pubsub.SanitizeSubjectToken(parsed.EventType)
	msgID := "x-webhook:" + parsed.EventID

	ev := pubsub.ExternalEvent{
		EventID:       parsed.EventID,
		Source:        "x",
		EventType:     parsed.EventType,
		Targets:       targets,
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

	return out, nil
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
		out.ConversationID = strings.TrimSpace(p.ConversationID)
		out.Text = strings.TrimSpace(p.Text)
	case "dm.received":
		var dm xDMPayload
		if err := json.Unmarshal(payloadRaw, &dm); err != nil {
			return
		}
		out.ItemID = strings.TrimSpace(dm.ID)
		out.ActorID = strings.TrimSpace(dm.SenderID)
		out.Text = strings.TrimSpace(dm.Text)
		if dm.MessageCreate == nil {
			return
		}
		out.ActorID = strutil.FirstNonEmpty(out.ActorID, strings.TrimSpace(dm.MessageCreate.SenderID))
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
