// Package transcript dark publisher: per-turn transcript step batches are
// coalesced per session and drained strictly in order. This file has no
// callers yet; turn-end publishing wires it up in a later chunk.
package transcript

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/transcriptwire"
)

const errDomain = "eri.transcript"

// BatchPublishFunc publishes one transcript step batch to the
// AERIAL_TRANSCRIPTS stream. Implementations must be safe for sequential use;
// the Publisher never calls it concurrently.
type BatchPublishFunc func(ctx context.Context, batch transcriptwire.TranscriptStepBatch) error

// Publisher coalesces transcript step batches keyed by session and drains
// them strictly in order. A session's batches are never dropped by Enqueue:
// once accepted they stay queued until Drain publishes them. On failure Drain
// abandons only the chain it snapshotted before the failed call and continues
// with the next session; batches a concurrent Enqueue appended after the
// snapshot were never attempted and stay queued, so a fresh Drain re-seeds
// from the indexer watermark instead of replaying stale steps.
type Publisher struct {
	drainMu sync.Mutex
	mu      sync.Mutex
	stack   string
	publish BatchPublishFunc
	queues  map[string][]transcriptwire.TranscriptStepBatch
	order   []string
}

// NewPublisher returns a Publisher labeling batches with stack. A nil publish
// function disables draining: Drain reports an error and retains every queue.
func NewPublisher(stack string, publish BatchPublishFunc) *Publisher {
	return &Publisher{
		stack:   strings.TrimSpace(stack),
		publish: publish,
		queues:  make(map[string][]transcriptwire.TranscriptStepBatch),
	}
}

// Enqueue appends batches to their sessions' queues, preserving arrival order
// within each session. Batches with a blank session ID are dropped; every
// other batch is kept (never dropped) until Drain publishes it. A publish
// failure abandons only the chain Drain snapshotted before the failed call:
// batches Enqueue appends after that snapshot stay queued for the next Drain.
func (p *Publisher) Enqueue(batches ...transcriptwire.TranscriptStepBatch) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, b := range batches {
		session := strings.TrimSpace(b.SessionID)
		if session == "" {
			continue
		}
		if _, ok := p.queues[session]; !ok {
			p.order = append(p.order, session)
		}
		p.queues[session] = append(p.queues[session], b)
	}
}

// SessionBatchParams configures batch generation for a session transcript file.
type SessionBatchParams struct {
	SessionID  string
	BrainDir   string
	Watermark  int
	ThreadID   string
	Engine     string
	ExtraDirs  []string
	HeadLimit  int
	TailLimit  int
	MCPServers []string
}

func locateTranscriptPath(brainDir, sessionID string, extraDirs []string) (string, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", oops.In(errDomain).Errorf("transcript publisher: session ID cannot be empty")
	}
	transcriptPath := findTranscriptFile(brainDir, sessionID, extraDirs...)
	if transcriptPath == "" && brainDir != "" {
		if entries, err := os.ReadDir(brainDir); err == nil {
			discovered := discoverSessions(brainDir, entries, "", extraDirs...)
			if ds, ok := discovered[sessionID]; ok && ds.path != "" {
				transcriptPath = ds.path
			}
		}
	}
	if transcriptPath == "" {
		return "", oops.In(errDomain).With("session_id", sessionID).Errorf("transcript publisher: transcript file not found for session %s", sessionID)
	}
	return transcriptPath, nil
}

// normalizeRawJSON returns raw unchanged when it is valid JSON, nil when it is
// empty/whitespace, and otherwise JSON-string-encodes it so downstream
// json.Marshal calls on TranscriptStepBatch never fail on raw non-JSON bytes.
func normalizeRawJSON(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if json.Valid(trimmed) {
		return raw
	}
	encoded, err := json.Marshal(string(raw))
	if err != nil {
		return nil
	}
	return json.RawMessage(encoded)
}

func convertRawStepsToWire(parsed []rawTranscriptStep, watermark, headLimit, tailLimit int) []transcriptwire.TranscriptStep {
	if headLimit <= 0 && tailLimit <= 0 {
		headLimit = DefaultHeadLimit
		tailLimit = DefaultTailLimit
	}
	var wireSteps []transcriptwire.TranscriptStep
	for _, raw := range parsed {
		if raw.StepIndex <= watermark {
			continue
		}
		content := raw.Content
		if content == "" && len(raw.ToolCalls) > 0 {
			content = string(raw.ToolCalls[0].Args)
		}
		if !IsSubstantiveStep(raw.Type, raw.ToolName, content) {
			continue
		}
		clipped := ClipContent(content, headLimit, tailLimit)
		var toolCalls []transcriptwire.TranscriptToolCall
		for _, tc := range raw.ToolCalls {
			toolCalls = append(toolCalls, transcriptwire.TranscriptToolCall{
				Name: tc.Name,
				Args: normalizeRawJSON(tc.Args),
				ID:   tc.ID,
			})
		}
		wireSteps = append(wireSteps, transcriptwire.TranscriptStep{
			StepIndex: raw.StepIndex,
			Source:    raw.Source,
			Type:      raw.Type,
			Status:    raw.Status,
			CreatedAt: raw.CreatedAt,
			Content:   clipped,
			ToolName:  raw.ToolName,
			ToolCalls: toolCalls,
			Thinking:  raw.Thinking,
		})
	}
	return wireSteps
}

// BuildSessionBatches locates and scans a session's local transcript file,
// compares maxStepIndex against watermark W (setting Reset=true and BaseStep=-1 when maxStepIndex < W),
// converts substantive steps > W into []transcriptwire.TranscriptStep with ClipContent,
// and returns batches split via SplitStepBatches.
func (p *Publisher) BuildSessionBatches(params SessionBatchParams) ([]transcriptwire.TranscriptStepBatch, error) {
	transcriptPath, err := locateTranscriptPath(params.BrainDir, params.SessionID, params.ExtraDirs)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(transcriptPath)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "transcript publisher: stat transcript file")
	}
	st, err := scanSessionTranscriptFile(transcriptPath, nil)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "transcript publisher: scan transcript file")
	}
	engine := strings.TrimSpace(params.Engine)
	if engine == "" {
		engine = engineForPath(params.BrainDir, transcriptPath, params.ExtraDirs...)
	}

	watermark := params.Watermark
	reset := false
	baseStep := watermark
	if st.maxStepIndex < watermark {
		reset = true
		baseStep = -1
		watermark = -1
	}

	wireSteps := convertRawStepsToWire(st.parsedSteps, watermark, params.HeadLimit, params.TailLimit)

	stack := ""
	if p != nil {
		stack = p.stack
	}
	base := transcriptwire.TranscriptStepBatch{
		Stack:       stack,
		SessionID:   strings.TrimSpace(params.SessionID),
		ThreadID:    strings.TrimSpace(params.ThreadID),
		Engine:      engine,
		FileMtime:   fi.ModTime().UTC(),
		BaseStep:    baseStep,
		Reset:       reset,
		Step0Prompt: st.step0Prompt,
	}
	batches := transcriptwire.SplitStepBatches(base, wireSteps)
	if reset {
		for i := range batches {
			batches[i].BaseStep = -1
		}
	}
	return batches, nil
}

// removeSessionLocked drops a session's queue and its order entry together,
// keeping the order/queue membership invariant so a concurrent Enqueue can
// never append a duplicate order entry. The caller must hold p.mu.
func (p *Publisher) removeSessionLocked(session string) {
	delete(p.queues, session)
	kept := p.order[:0]
	for _, s := range p.order {
		if s != session {
			kept = append(kept, s)
		}
	}
	for i := len(kept); i < len(p.order); i++ {
		p.order[i] = ""
	}
	p.order = kept
}

// Drain publishes every queued batch strictly in order within each session.
// On the first publish failure for a session it abandons only the chain it
// snapshotted before the failed call (the failed head plus its already-queued
// successors) and continues with the next session, returning the first error
// encountered. Batches appended after the snapshot were never attempted and
// stay queued for the next Drain. Successful sessions are fully dequeued.

// dropSnapshotLocked abandons the snapshotted chain while keeping batches a
// concurrent Enqueue appended after the snapshot. The caller must hold p.mu;
// snapshotLen is the queue length Drain observed before the failed publish.
// Since Enqueue only appends, dropping the first snapshotLen entries removes
// exactly the failed chain and preserves everything appended afterwards.
func (p *Publisher) dropSnapshotLocked(session string, snapshotLen int) {
	queue := p.queues[session]
	if len(queue) > snapshotLen {
		p.queues[session] = append([]transcriptwire.TranscriptStepBatch(nil), queue[snapshotLen:]...)
		return
	}
	p.removeSessionLocked(session)
}

func (p *Publisher) Drain(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.drainMu.Lock()
	defer p.drainMu.Unlock()
	p.mu.Lock()
	if p.publish == nil && len(p.order) > 0 {
		p.mu.Unlock()
		return oops.In(errDomain).Errorf("transcript publisher: no publish function configured")
	}
	publish := p.publish
	sessions := append([]string(nil), p.order...)
	p.mu.Unlock()

	var firstErr error
	for _, session := range sessions {
		for {
			p.mu.Lock()
			queue := p.queues[session]
			if len(queue) == 0 {
				p.removeSessionLocked(session)
				p.mu.Unlock()
				break
			}
			next := queue[0]
			snapshotLen := len(queue)
			p.mu.Unlock()

			if err := publish(ctx, next); err != nil {
				p.mu.Lock()
				p.dropSnapshotLocked(session, snapshotLen)
				p.mu.Unlock()
				if firstErr == nil {
					firstErr = oops.In(errDomain).With("session_id", session).Wrapf(err, "transcript publisher: publish session %s", session)
				}
				break
			}

			p.mu.Lock()
			if len(p.queues[session]) > 0 {
				p.queues[session] = p.queues[session][1:]
			}
			if len(p.queues[session]) == 0 {
				p.removeSessionLocked(session)
			}
			p.mu.Unlock()
		}
	}

	return firstErr
}
