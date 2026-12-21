package server

import (
	"context"
	"strings"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/queue"
)

// handlePromptViaRestate enqueues a prompt on the caller's channel. The idempotency key names
// the caller's request (channel + keyID), not the thread it lands in: ThreadSession.Enqueue
// resolves (and if needed creates) that thread in a journaled step. recordID is the caller's own
// message ID; when it is empty (keyID was derived from the request content) Enqueue mints the row
// ID from its invocation, so the derived key only dedupes retries inside Restate's idempotency
// retention and a later identical send is still delivered.
func handlePromptViaRestate(ctx context.Context, client *restateclient.RestateIngressClient, req PromptRequest, channelID, recordID, keyID string) (queue.ThreadEnqueueResponse, error) {
	reqEnqueue := queue.ThreadEnqueueRequest{
		Prompt:           req.Prompt,
		ProactiveContext: strings.TrimSpace(req.ProactiveContext),
		ChannelID:        channelID,
		Title:            strings.TrimSpace(req.Title),
		MessageID:        recordID,
		Model:            strings.TrimSpace(req.Model),
		Effort:           strings.TrimSpace(req.Effort),
		SkipIfActive:     req.SkipIfActive,
		Traceparent:      tracing.Traceparent(ctx),
	}
	idempotencyKey := "prompt:" + channelID + ":" + keyID
	return client.EnqueueThread(ctx, channelID, reqEnqueue, idempotencyKey)
}
