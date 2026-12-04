// Package eritest provides a declarative fake ericlient.EriClient shared by
// the vanadis-restate packages that drive eri (build, executor, prflow).
package eritest

import (
	"context"
	"strings"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

// DefaultWidgetID is the message id Widget returns when WidgetID is empty.
const DefaultWidgetID = "msg-123"

// Client is a fake ericlient.EriClient. Every method records its arguments in
// the Last* fields before returning the matching error field.
//
// DispatchAccepted returns DispatchAcceptedErr when set, otherwise behaves
// like Dispatch. When SimulateActive is set, a SkipIfActive dispatch that
// arrives after an accepted dispatch returns eriwire.ErrDispatchActive and
// LastDispatch keeps the active request, mirroring eri's skip_if_active.
type Client struct {
	DispatchErr         error
	NonSkipDispatchErr  error
	DispatchAcceptedErr error
	DispatchStatusErr   error
	CancelErr           error
	PromptErr           error
	WidgetErr           error
	DeleteWidgetErr     error
	UpsertCardErr       error
	SinkCardErr         error
	MessageErr          error
	ClaimChecklistErr   error
	ClaimChecklistResp  cardwire.ClaimChecklistHandoffResponse
	WidgetID            string
	SimulateActive      bool
	ActiveDispatchID    string

	LastDispatch    *eriwire.BrainDispatchRequest
	LastCancel      string
	CancelAgent     string
	LastThreadID    string
	LastPrompt      string
	LastPromptKey   string
	PromptKeys      []string
	LastWidget      *ericlient.StatusWidgetRequest
	LastWidgetCtx   context.Context //nolint:containedctx // test double records call arguments
	LastCardKey     string
	LastUpsertCard  *cardwire.UpsertCardRequest
	LastSinkCardKey string
	LastSinkCard    *cardwire.SinkCardRequest
	// DeletedWidgets records every DeleteWidget messageID in call order.
	DeletedWidgets      []string
	LastMsgChan         string
	LastMsgCont         string
	LastClaimThreadID   string
	LastClaimBuildID    string
	LastClaimAgent      string
	ClaimChecklistCalls int

	active *eriwire.BrainDispatchRequest
}

var _ ericlient.EriClient = (*Client)(nil)

// Dispatch records req and returns DispatchErr.
func (c *Client) Dispatch(_ context.Context, req eriwire.BrainDispatchRequest) error {
	if c.DispatchErr != nil {
		c.LastDispatch = &req
		return c.DispatchErr
	}
	if c.SimulateActive && req.SkipIfActive && (c.active != nil || strings.TrimSpace(c.ActiveDispatchID) != "") {
		if c.active != nil {
			c.LastDispatch = c.active
		}
		return eriwire.ErrDispatchActive
	}
	if !req.SkipIfActive && c.NonSkipDispatchErr != nil {
		c.LastDispatch = &req
		return c.NonSkipDispatchErr
	}
	c.LastDispatch = &req
	if c.SimulateActive {
		c.active = &req
	}
	return nil
}

// DispatchStatus reports the simulated active dispatch status for chunkID.
func (c *Client) DispatchStatus(_ context.Context, _ string) (ericlient.DispatchSessionStatus, error) {
	if c.DispatchStatusErr != nil {
		return ericlient.DispatchSessionStatus{}, c.DispatchStatusErr
	}
	if c.SimulateActive {
		if c.active != nil {
			return ericlient.DispatchSessionStatus{Active: true, ItemIDs: []string{c.active.ID}}, nil
		}
		if id := strings.TrimSpace(c.ActiveDispatchID); id != "" {
			return ericlient.DispatchSessionStatus{Active: true, ItemIDs: []string{id}}, nil
		}
	}
	return ericlient.DispatchSessionStatus{}, nil
}

// DispatchAccepted returns DispatchAcceptedErr when set, else Dispatch's result.
func (c *Client) DispatchAccepted(ctx context.Context, req eriwire.BrainDispatchRequest) error {
	if c.DispatchAcceptedErr != nil {
		c.LastDispatch = &req
		return c.DispatchAcceptedErr
	}
	return c.Dispatch(ctx, req)
}

// CancelDispatch records chunkID and the context agent, then returns CancelErr.
func (c *Client) CancelDispatch(ctx context.Context, chunkID string) error {
	c.LastCancel = chunkID
	c.CancelAgent = ericlient.AgentFromContext(ctx)
	return c.CancelErr
}

// Prompt records threadID and prompt, then returns PromptErr.
func (c *Client) Prompt(_ context.Context, threadID, prompt string) error {
	c.LastThreadID = threadID
	c.LastPrompt = prompt
	return c.PromptErr
}

// PromptKeyed records threadID, prompt, and idempotencyKey, then returns PromptErr.
func (c *Client) PromptKeyed(_ context.Context, threadID, prompt, idempotencyKey string) error {
	c.LastThreadID = threadID
	c.LastPrompt = prompt
	c.LastPromptKey = idempotencyKey
	c.PromptKeys = append(c.PromptKeys, idempotencyKey)
	return c.PromptErr
}

// Widget records req and returns ("", WidgetErr) on error, else WidgetID
// (DefaultWidgetID when empty).
func (c *Client) Widget(ctx context.Context, req ericlient.StatusWidgetRequest) (string, error) {
	c.LastWidget = &req
	c.LastWidgetCtx = ctx
	if c.WidgetErr != nil {
		return "", c.WidgetErr
	}
	if c.WidgetID == "" {
		return DefaultWidgetID, nil
	}
	return c.WidgetID, nil
}

// DeleteWidget records messageID and returns DeleteWidgetErr.
func (c *Client) DeleteWidget(_ context.Context, _, _, messageID string) error {
	c.DeletedWidgets = append(c.DeletedWidgets, messageID)
	return c.DeleteWidgetErr
}

// UpsertCard records cardKey and req, returning ("", UpsertCardErr) on error,
// else WidgetID (DefaultWidgetID when empty).
func (c *Client) UpsertCard(ctx context.Context, cardKey string, req cardwire.UpsertCardRequest) (string, error) {
	c.LastCardKey = cardKey
	c.LastUpsertCard = &req
	c.LastWidgetCtx = ctx
	chunks := make([]ericlient.StatusWidgetChunk, 0, len(req.Steps))
	for _, s := range req.Steps {
		chunks = append(chunks, ericlient.StatusWidgetChunk{
			ID:         strings.TrimPrefix(s.StepKey, "chunk:"),
			Title:      s.Label,
			Status:     s.Stage,
			ActiveStep: s.ProseLine,
		})
	}
	c.LastWidget = &ericlient.StatusWidgetRequest{
		Agent:     req.Agent,
		ChannelID: req.ChannelID,
		ID:        strings.TrimPrefix(cardKey, "build:"),
		Title:     req.Header,
		Banner:    req.Banner,
		Chunks:    chunks,
	}
	if c.UpsertCardErr != nil {
		return "", c.UpsertCardErr
	}
	if c.WidgetErr != nil {
		return "", c.WidgetErr
	}
	if c.WidgetID == "" {
		return DefaultWidgetID, nil
	}
	return c.WidgetID, nil
}

// SinkCard records cardKey and req, returning ("", SinkCardErr) on error,
// else WidgetID (DefaultWidgetID when empty).
func (c *Client) SinkCard(ctx context.Context, cardKey string, req cardwire.SinkCardRequest) (string, error) {
	c.LastSinkCardKey = cardKey
	c.LastSinkCard = &req
	c.LastWidgetCtx = ctx
	if c.SinkCardErr != nil {
		return "", c.SinkCardErr
	}
	if c.WidgetErr != nil {
		return "", c.WidgetErr
	}
	if c.WidgetID == "" {
		return DefaultWidgetID, nil
	}
	return c.WidgetID, nil
}

// Message records channelID and content, then returns MessageErr.
func (c *Client) Message(_ context.Context, channelID, content string) error {
	c.LastMsgChan = channelID
	c.LastMsgCont = content
	return c.MessageErr
}

// ClaimChecklistHandoff records threadID, buildID, and context agent, then
// returns ClaimChecklistResp or ClaimChecklistErr.
func (c *Client) ClaimChecklistHandoff(ctx context.Context, threadID, buildID string) (cardwire.ClaimChecklistHandoffResponse, error) {
	c.ClaimChecklistCalls++
	c.LastClaimThreadID = threadID
	c.LastClaimBuildID = buildID
	c.LastClaimAgent = ericlient.AgentFromContext(ctx)
	if c.ClaimChecklistErr != nil {
		return cardwire.ClaimChecklistHandoffResponse{}, c.ClaimChecklistErr
	}
	return c.ClaimChecklistResp, nil
}
