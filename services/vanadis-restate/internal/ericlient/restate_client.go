package ericlient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
)

// ThreadSessionServiceName returns the Restate service name for ThreadSession Virtual Objects.
func ThreadSessionServiceName(name string) string {
	return eriwire.ThreadSessionServiceName(name)
}

// DispatchSessionServiceName returns the Restate service name for DispatchSession Virtual Objects.
func DispatchSessionServiceName(name string) string {
	return eriwire.DispatchSessionServiceName(name)
}

// StatusWidgetDeliverer abstracts status widget delivery to decouple from concrete discord sender.
type StatusWidgetDeliverer interface {
	DeliverStatusWidget(ctx context.Context, req StatusWidgetRequest) (string, error)
	// DeleteStatusWidget removes messageID with agentName's own sender; a
	// missing message is a success.
	DeleteStatusWidget(ctx context.Context, agentName, channelID, messageID string) error
}

const errDomain = "vanadis-restate.ericlient"

// CardPublisher publishes card sync wakeups; pubsub.Bus satisfies it.
type CardPublisher interface {
	Publish(ctx context.Context, subject, msgID string, payload any) error
}

// RestateEriClient implements EriClient against Restate Virtual Objects.
type RestateEriClient struct {
	restateURL    string
	eriURL        string
	agentName     string
	httpClient    *http.Client
	ingressClient *ingress.Client
	cardPublisher CardPublisher

	widgetMu        sync.RWMutex
	hasDiscordAuth  bool
	widgetDeliverer StatusWidgetDeliverer
}

// NewRestateEriClient constructs a RestateEriClient. cardPublisher sends the
// per-agent card sync wakeup after each card write; card writes fail without it.
func NewRestateEriClient(restateURL, eriURL string, agentName string, httpClient *http.Client, cardPublisher CardPublisher, widgetDeliverer ...StatusWidgetDeliverer) *RestateEriClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	trimmedRestate := strings.TrimRight(strings.TrimSpace(restateURL), "/")
	trimmedEri := strings.TrimRight(strings.TrimSpace(eriURL), "/")
	agentName = agent.Normalize(agentName)
	if agentName == "" {
		agentName = agent.Default
	}

	var ingressClient *ingress.Client
	if trimmedRestate != "" {
		ingressClient = ingress.NewClient(trimmedRestate, ingress.WithHttpClient(tracing.Client(httpClient)))
	}

	var wd StatusWidgetDeliverer
	if len(widgetDeliverer) > 0 && widgetDeliverer[0] != nil {
		wd = widgetDeliverer[0]
	}

	hasDiscord := strings.TrimSpace(os.Getenv("DISCORD_TOKEN")) != ""

	return &RestateEriClient{
		restateURL:      trimmedRestate,
		eriURL:          trimmedEri,
		agentName:       agentName,
		hasDiscordAuth:  hasDiscord,
		httpClient:      httpClient,
		ingressClient:   ingressClient,
		cardPublisher:   cardPublisher,
		widgetDeliverer: wd,
	}
}

// SetDiscordAuth explicitly overrides whether direct Discord REST authentication is available.
func (c *RestateEriClient) SetDiscordAuth(available bool) {
	if c != nil {
		c.widgetMu.Lock()
		c.hasDiscordAuth = available
		c.widgetMu.Unlock()
	}
}

func restateRequestOpts(idempotencyKey string) []ingress.RequestOption {
	if key := strings.TrimSpace(idempotencyKey); key != "" {
		return []ingress.RequestOption{restate.WithIdempotencyKey(key)}
	}
	return nil
}

func mapRestateIngressError(opLabel string, err error) error {
	if err == nil {
		return nil
	}
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		if msg := strings.TrimSpace(ie.Message()); msg != "" {
			return oops.In(errDomain).Errorf("restate %s error (%d): %s", opLabel, int(ie.Code()), msg)
		}
		return oops.In(errDomain).Errorf("restate %s returned HTTP %d: %s", opLabel, int(ie.Code()), ie.Error())
	}
	return oops.In(errDomain).Wrapf(err, "%s failed", opLabel)
}

// effectiveAgent resolves the first non-empty explicit value, else AgentFromContext(ctx), else c.agentName, else defaultAgentName.
func (c *RestateEriClient) effectiveAgent(ctx context.Context, explicit ...string) string {
	for _, exp := range explicit {
		clean := strings.TrimSpace(exp)
		if clean != "" {
			return agent.Normalize(clean)
		}
	}
	if ctx != nil {
		if fromCtx := AgentFromContext(ctx); fromCtx != "" {
			return agent.Normalize(fromCtx)
		}
	}
	if c != nil && c.agentName != "" {
		return agent.Normalize(c.agentName)
	}
	return agent.Default
}

func (c *RestateEriClient) executeRestateDispatch(ctx context.Context, req eriwire.BrainDispatchRequest) (eriwire.RestateEnqueueEnvelope, error) {
	if c == nil {
		return eriwire.RestateEnqueueEnvelope{}, oops.In(errDomain).New("restate eri client is nil")
	}
	if c.ingressClient == nil {
		return eriwire.RestateEnqueueEnvelope{}, oops.In(errDomain).New("restate url not configured")
	}
	dispatchAgent := c.effectiveAgent(ctx, req.Agent)
	req.Agent = dispatchAgent
	dispatchID := strings.TrimSpace(req.ID)
	sessionKey := eriwire.ResolveDispatchSessionKey(req)
	svc := DispatchSessionServiceName(dispatchAgent)

	res, err := ingress.Object[eriwire.BrainDispatchRequest, eriwire.RestateEnqueueEnvelope](
		c.ingressClient,
		url.PathEscape(svc),
		url.PathEscape(sessionKey),
		"Enqueue",
	).Request(ctx, req, restateRequestOpts(dispatchID)...)
	if err != nil {
		return eriwire.RestateEnqueueEnvelope{}, mapRestateIngressError("dispatch", err)
	}
	return res, nil
}

func (c *RestateEriClient) Dispatch(ctx context.Context, req eriwire.BrainDispatchRequest) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	if c.restateURL == "" {
		return oops.In(errDomain).New("restate url not configured")
	}

	res, err := c.executeRestateDispatch(ctx, req)
	if err != nil {
		return err
	}
	if res.Status == eriwire.StatusSkippedActive {
		return eriwire.ErrDispatchActive
	}
	switch res.Status {
	case "", statusOK, eriwire.StatusAccepted, eriwire.StatusAlreadyExists:
		return nil
	default:
		return oops.In(errDomain).With("dispatch_id", req.ID).Errorf("restate rejected dispatch %q (status %q)", req.ID, res.Status)
	}
}

func (c *RestateEriClient) DispatchAccepted(ctx context.Context, req eriwire.BrainDispatchRequest) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	if c.restateURL == "" {
		return oops.In(errDomain).New("restate url not configured")
	}

	res, err := c.executeRestateDispatch(ctx, req)
	if err != nil {
		return err
	}
	if res.Status == eriwire.StatusSkippedActive {
		return eriwire.ErrDispatchActive
	}
	effectiveID := res.EffectiveID()
	if req.ID != "" && effectiveID == req.ID {
		if res.Status == eriwire.StatusAccepted || res.Status == eriwire.StatusAlreadyExists || res.Status == statusOK {
			return nil
		}
	}
	return oops.In(errDomain).With("dispatch_id", req.ID).Errorf("restate did not accept dispatch %q (status %q, identity %q)", req.ID, res.Status, effectiveID)
}

type restateDispatchStatus struct {
	Pending []string `json:"pending"`
	Active  *struct {
		ItemIDs []string `json:"item_ids"`
	} `json:"active"`
}

func (c *RestateEriClient) DispatchStatus(ctx context.Context, chunkID string) (DispatchSessionStatus, error) {
	if c == nil {
		return DispatchSessionStatus{}, oops.In(errDomain).New("restate eri client is nil")
	}
	targetChunk := strings.TrimSpace(chunkID)
	if targetChunk == "" {
		return DispatchSessionStatus{}, nil
	}
	if c.ingressClient == nil {
		return DispatchSessionStatus{}, oops.In(errDomain).New("restate url not configured")
	}
	key := "vanadis-" + targetChunk
	svc := DispatchSessionServiceName(c.effectiveAgent(ctx))
	res, err := ingress.Object[restate.Void, restateDispatchStatus](
		c.ingressClient,
		url.PathEscape(svc),
		url.PathEscape(key),
		"Status",
	).Request(ctx, restate.Void{})
	if err != nil {
		return DispatchSessionStatus{}, mapRestateIngressError("dispatch status", err)
	}
	var itemIDs []string
	if res.Active != nil {
		itemIDs = append(itemIDs, res.Active.ItemIDs...)
	}
	itemIDs = append(itemIDs, res.Pending...)
	return DispatchSessionStatus{
		Active:  res.Active != nil || len(res.Pending) > 0,
		ItemIDs: itemIDs,
	}, nil
}

func (c *RestateEriClient) CancelDispatch(ctx context.Context, chunkID string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	targetChunk := strings.TrimSpace(chunkID)
	if targetChunk == "" {
		return nil
	}
	if c.ingressClient == nil {
		return oops.In(errDomain).New("restate url not configured")
	}
	key := "vanadis-" + targetChunk
	svc := DispatchSessionServiceName(c.effectiveAgent(ctx))
	_, err := ingress.Object[map[string]string, struct{}](
		c.ingressClient,
		url.PathEscape(svc),
		url.PathEscape(key),
		"Cancel",
	).Request(ctx, map[string]string{"chunk_id": targetChunk})
	return mapRestateIngressError("cancel dispatch", err)
}

func (c *RestateEriClient) Prompt(ctx context.Context, threadID, prompt string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	cleanThreadID, cleanPrompt := strings.TrimSpace(threadID), strings.TrimSpace(prompt)
	if cleanThreadID == "" || cleanPrompt == "" {
		return nil
	}
	if c.restateURL == "" {
		return oops.In(errDomain).New("restate url not configured")
	}

	msgID := deterministicPromptMessageID(cleanThreadID, cleanPrompt)
	return c.enqueueThreadPrompt(ctx, c.effectiveAgent(ctx), cleanThreadID, cleanPrompt, msgID, "prompt:"+cleanThreadID+":"+msgID)
}

// PromptKeyed enqueues a prompt turn on the effective agent's ThreadSession
// keyed by a caller-supplied occurrence idempotency key so distinct occurrences
// with identical prompt text are never deduplicated against an earlier wake.
func (c *RestateEriClient) PromptKeyed(ctx context.Context, threadID, prompt, idempotencyKey string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	cleanThreadID, cleanPrompt, cleanKey := strings.TrimSpace(threadID), strings.TrimSpace(prompt), strings.TrimSpace(idempotencyKey)
	if cleanThreadID == "" || cleanPrompt == "" {
		return nil
	}
	if c.restateURL == "" {
		return oops.In(errDomain).New("restate url not configured")
	}
	if cleanKey == "" {
		return oops.In(errDomain).New("prompt idempotency key is required")
	}

	msgID := deterministicPromptMessageID(cleanThreadID, cleanKey)
	return c.enqueueThreadPrompt(ctx, c.effectiveAgent(ctx), cleanThreadID, cleanPrompt, msgID, "prompt:"+cleanThreadID+":"+msgID)
}

// enqueueThreadPrompt enqueues one prompt turn on agent's ThreadSession
// Virtual Object keyed by the thread.
func (c *RestateEriClient) enqueueThreadPrompt(ctx context.Context, agentName, threadID, prompt, msgID, idempotencyKey string) error {
	svc := ThreadSessionServiceName(agentName)
	type promptRequest struct {
		ChannelID string `json:"channel_id"`
		Prompt    string `json:"prompt"`
		MessageID string `json:"message_id"`
	}
	reqBody := promptRequest{
		ChannelID: threadID,
		Prompt:    prompt,
		MessageID: msgID,
	}
	_, err := ingress.Object[promptRequest, struct{}](
		c.ingressClient,
		url.PathEscape(svc),
		url.PathEscape(threadID),
		"Enqueue",
	).Request(ctx, reqBody, restateRequestOpts(idempotencyKey)...)
	return mapRestateIngressError("prompt", err)
}

// errRestateNotConfigured rejects the agent-scoped Restate-only paths when
// no ingress URL is configured; they never fall back to eri HTTP.
var errRestateNotConfigured = errors.New("restate url not configured")

// PromptAgent enqueues a prompt turn on agent's ThreadSession through
// Restate ingress, keyed by the caller's deterministic idempotency key (the
// message ID derives from it too, so a resend is one turn). It never falls
// back to eri HTTP.
func (c *RestateEriClient) PromptAgent(ctx context.Context, agentName, threadID, prompt, idempotencyKey string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	cleanThreadID, cleanPrompt, cleanKey := strings.TrimSpace(threadID), strings.TrimSpace(prompt), strings.TrimSpace(idempotencyKey)
	if cleanThreadID == "" || cleanPrompt == "" {
		return nil
	}
	if c.restateURL == "" {
		return errRestateNotConfigured
	}
	if cleanKey == "" {
		return oops.In(errDomain).New("prompt idempotency key is required")
	}
	return c.enqueueThreadPrompt(ctx, c.resolveAgent(agentName), cleanThreadID, cleanPrompt, deterministicPromptMessageID(cleanThreadID, cleanKey), cleanKey)
}

// DispatchRestate enqueues a background dispatch on req.Agent's
// DispatchSession through Restate ingress with Dispatch's status mapping.
// It never falls back to eri HTTP.
func (c *RestateEriClient) DispatchRestate(ctx context.Context, req eriwire.BrainDispatchRequest) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	if c.restateURL == "" {
		return errRestateNotConfigured
	}
	return c.Dispatch(ctx, req)
}

// MessageAgent delivers a plain direct message through agent's Discord
// sender. It requires direct Discord auth and an agent-routing deliverer and
// never falls back to eri HTTP.
func (c *RestateEriClient) MessageAgent(ctx context.Context, agentName, channelID, content string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	cleanChannelID, cleanContent := strings.TrimSpace(channelID), strings.TrimSpace(content)
	if cleanChannelID == "" || cleanContent == "" {
		return nil
	}
	c.widgetMu.RLock()
	deliverer := c.widgetDeliverer
	hasDiscordAuth := c.hasDiscordAuth
	c.widgetMu.RUnlock()
	mda, ok := deliverer.(agentMessageDeliverer)
	if !hasDiscordAuth || !ok || mda == nil {
		return oops.In(errDomain).New("no agent direct message deliverer configured")
	}
	return mda.DeliverDirectMessageWithAgent(ctx, c.resolveAgent(agentName), cleanChannelID, cleanContent)
}

// agentMessageDeliverer is the agent-routing direct message surface.
type agentMessageDeliverer interface {
	DeliverDirectMessageWithAgent(ctx context.Context, agentName, channelID, content string) error
}

type buildThreadResolver interface {
	ResolveBuildThread(ctx context.Context, agentName, channelID, title string) (string, error)
}

// ResolveBuildThread resolves the target Discord thread/channel for a new build,
// delegating to widgetDeliverer when Discord auth is available.
func (c *RestateEriClient) ResolveBuildThread(ctx context.Context, agentName, channelID, title string) (string, error) {
	cleanChannelID := strings.TrimSpace(channelID)
	if c == nil || cleanChannelID == "" {
		return cleanChannelID, nil
	}
	c.widgetMu.RLock()
	deliverer := c.widgetDeliverer
	hasDiscordAuth := c.hasDiscordAuth
	c.widgetMu.RUnlock()
	if hasDiscordAuth {
		if resolver, ok := deliverer.(buildThreadResolver); ok && resolver != nil {
			return resolver.ResolveBuildThread(ctx, c.effectiveAgent(ctx, agentName), cleanChannelID, title)
		}
	}
	return cleanChannelID, nil
}

// resolveAgent normalizes agent, falling back to the client's own agent.
func (c *RestateEriClient) resolveAgent(name string) string {
	if clean := agent.Normalize(name); clean != "" {
		return clean
	}
	return c.agentName
}

func (c *RestateEriClient) Widget(ctx context.Context, req StatusWidgetRequest) (string, error) {
	if c == nil {
		return "", oops.In(errDomain).New("restate eri client is nil")
	}
	if c.restateURL == "" {
		return "", oops.In(errDomain).New("restate url not configured")
	}
	if strings.TrimSpace(req.Agent) == "" {
		req.Agent = c.effectiveAgent(ctx)
	}
	c.widgetMu.RLock()
	deliverer := c.widgetDeliverer
	hasDiscordToken := c.hasDiscordAuth
	c.widgetMu.RUnlock()

	if deliverer == nil || !hasDiscordToken {
		return "", oops.In(errDomain).New("direct widget delivery is unconfigured")
	}

	return deliverer.DeliverStatusWidget(ctx, req)
}

// DeleteWidget removes a status widget through the direct deliverer under the
// same conditions Widget delivers through it. The eri HTTP fallback has no
// delete route, so without direct delivery it is a no-op.
func (c *RestateEriClient) DeleteWidget(ctx context.Context, agentName, channelID, messageID string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	cleanChannelID, cleanMessageID := strings.TrimSpace(channelID), strings.TrimSpace(messageID)
	if cleanChannelID == "" || cleanMessageID == "" {
		return nil
	}
	c.widgetMu.RLock()
	deliverer := c.widgetDeliverer
	hasDiscordToken := c.hasDiscordAuth
	c.widgetMu.RUnlock()
	if deliverer != nil && hasDiscordToken && c.restateURL != "" {
		return deliverer.DeleteStatusWidget(ctx, c.effectiveAgent(ctx, agentName), cleanChannelID, cleanMessageID)
	}
	return nil
}

func (c *RestateEriClient) Message(ctx context.Context, channelID, content string) error {
	if c == nil {
		return oops.In(errDomain).New("restate eri client is nil")
	}
	cleanChannelID, cleanContent := strings.TrimSpace(channelID), strings.TrimSpace(content)
	if cleanChannelID == "" || cleanContent == "" {
		return nil
	}
	if c.restateURL == "" {
		return oops.In(errDomain).New("restate url not configured")
	}

	c.widgetMu.RLock()
	deliverer := c.widgetDeliverer
	hasDiscordAuth := c.hasDiscordAuth
	c.widgetMu.RUnlock()

	if !hasDiscordAuth || deliverer == nil {
		return oops.In(errDomain).New("direct message delivery is unconfigured")
	}

	if mda, ok := deliverer.(agentMessageDeliverer); ok && mda != nil {
		return mda.DeliverDirectMessageWithAgent(ctx, c.effectiveAgent(ctx), cleanChannelID, cleanContent)
	}

	return oops.In(errDomain).New("direct message delivery is unconfigured")
}

// ClaimChecklistHandoff claims a thread's recorded checklist card for buildID
// via ThreadSession/ClaimChecklistHandoff.
func (c *RestateEriClient) ClaimChecklistHandoff(ctx context.Context, threadID, buildID string) (cardwire.ClaimChecklistHandoffResponse, error) {
	if c == nil {
		return cardwire.ClaimChecklistHandoffResponse{}, oops.In(errDomain).New("restate eri client is nil")
	}
	cleanThreadID, cleanBuildID := strings.TrimSpace(threadID), strings.TrimSpace(buildID)
	if cleanThreadID == "" || cleanBuildID == "" {
		return cardwire.ClaimChecklistHandoffResponse{}, nil
	}
	if c.ingressClient == nil {
		return cardwire.ClaimChecklistHandoffResponse{}, errRestateNotConfigured
	}
	svc := ThreadSessionServiceName(c.effectiveAgent(ctx))
	res, err := ingress.Object[cardwire.ClaimChecklistHandoffRequest, cardwire.ClaimChecklistHandoffResponse](
		c.ingressClient,
		url.PathEscape(svc),
		url.PathEscape(cleanThreadID),
		cardwire.HandlerClaimChecklistHandoff,
	).Request(ctx, cardwire.ClaimChecklistHandoffRequest{BuildID: cleanBuildID}, restateRequestOpts("handoff:"+cleanBuildID)...)
	if err != nil {
		return cardwire.ClaimChecklistHandoffResponse{}, mapRestateIngressError("claim checklist handoff", err)
	}
	return res, nil
}

// cardWriteResult is the part of eri's card write response the client uses.
type cardWriteResult struct {
	MessageID string `json:"message_id,omitempty"`
	Agent     string `json:"agent,omitempty"`
}

func (c *RestateEriClient) doCardJSON(ctx context.Context, method, path string, payload any) (cardWriteResult, error) {
	if c == nil {
		return cardWriteResult{}, oops.In(errDomain).New("restate eri client is nil")
	}
	if c.eriURL == "" {
		return cardWriteResult{}, oops.In(errDomain).New("eri url not configured")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return cardWriteResult{}, oops.In(errDomain).Wrapf(err, "cards client: marshal request")
	}
	targetURL := c.eriURL + path
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(body))
	if err != nil {
		return cardWriteResult{}, oops.In(errDomain).Wrapf(err, "cards client: build request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return cardWriteResult{}, oops.In(errDomain).Wrapf(err, "cards client: %s %s", method, targetURL)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if readErr != nil {
			return cardWriteResult{}, oops.In(errDomain).Errorf("cards client: %s %s returned status %d", method, targetURL, resp.StatusCode)
		}
		return cardWriteResult{}, oops.In(errDomain).Errorf("cards client: %s %s returned status %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	var out cardWriteResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out); err != nil && !errors.Is(err, io.EOF) {
		return cardWriteResult{}, oops.In(errDomain).Wrapf(err, "cards client: decode response")
	}
	out.MessageID = strings.TrimSpace(out.MessageID)
	out.Agent = strings.TrimSpace(out.Agent)
	return out, nil
}

// publishCardWakeup sends the data-free card sync wakeup on the card agent's
// subject so that agent's eri re-reads the saved row and renders it. eri
// publishes only for its own agent, so vanadis-restate publishes for every
// card it writes; the coalesced stream keeps one message per subject, so a
// duplicate from eri is harmless. A failure is returned so the caller's
// retry repeats the idempotent write and the publish.
func (c *RestateEriClient) publishCardWakeup(ctx context.Context, cardKey, cardAgent, channelID, source string) error {
	if c.cardPublisher == nil {
		return oops.In(errDomain).With("card_key", cardKey).New("cards client: card publisher not configured")
	}
	poke := cardwire.CardSyncPoke{
		CardKey:   cardKey,
		Agent:     cardwire.NormalizeCardAgent(cardAgent),
		ChannelID: strings.TrimSpace(channelID),
		Source:    strings.TrimSpace(source),
	}
	subject := cardwire.CardSyncSubject(cardAgent, cardKey)
	if err := c.cardPublisher.Publish(ctx, subject, "", poke); err != nil {
		return oops.In(errDomain).With("card_key", cardKey, "subject", subject).Wrapf(err, "cards client: publish card wakeup on %s", subject)
	}
	return nil
}

// UpsertCard calls PUT /internal/cards/{card_key} on eri, then publishes the card's sync wakeup.
func (c *RestateEriClient) UpsertCard(ctx context.Context, cardKey string, req cardwire.UpsertCardRequest) (string, error) {
	if c != nil && strings.TrimSpace(req.Agent) == "" {
		req.Agent = c.effectiveAgent(ctx)
	}
	cleanKey := strings.TrimSpace(cardKey)
	res, err := c.doCardJSON(ctx, http.MethodPut, "/internal/cards/"+url.PathEscape(cleanKey), req)
	if err != nil {
		return "", err
	}
	cardAgent := strutil.FirstNonEmpty(res.Agent, req.Agent)
	if err := c.publishCardWakeup(ctx, cleanKey, cardAgent, req.ChannelID, req.Source); err != nil {
		return "", err
	}
	return res.MessageID, nil
}

// SinkCard calls POST /internal/cards/{card_key}/sink on eri, then publishes the card's sync wakeup.
func (c *RestateEriClient) SinkCard(ctx context.Context, cardKey string, req cardwire.SinkCardRequest) (string, error) {
	cleanKey := strings.TrimSpace(cardKey)
	res, err := c.doCardJSON(ctx, http.MethodPost, "/internal/cards/"+url.PathEscape(cleanKey)+"/sink", req)
	if err != nil {
		return "", err
	}
	cardAgent := strutil.FirstNonEmpty(res.Agent, c.effectiveAgent(ctx))
	if err := c.publishCardWakeup(ctx, cleanKey, cardAgent, "", req.Source); err != nil {
		return "", err
	}
	return res.MessageID, nil
}
