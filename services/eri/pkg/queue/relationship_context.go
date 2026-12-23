package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

const (
	covenMatchTimeout          = 10 * time.Second
	maxCovenMatchResponseBytes = 1 << 20 // 1 MiB

	hindsightStatusSuccess     = "success"
	hindsightStatusClientError = "client_error"
	hindsightStatusServerError = "server_error"
	hindsightStatusTimeout     = "timeout"

	covenShadowStatusOK      = "ok"
	covenShadowStatusFailed  = "failed"
	covenShadowStatusUnknown = "unknown"
)

type covenEntityMatchRequest struct {
	Text            string   `json:"text"`
	MemoryQueryText *string  `json:"memory_query_text,omitempty"`
	IncludeMemory   bool     `json:"include_memory,omitempty"`
	ExcludeEntities []string `json:"exclude_entities,omitempty"`
}

type covenEntityMatchResponse struct {
	Entities      []json.RawMessage `json:"entities"`
	Context       string            `json:"context"`
	MemoryContext string            `json:"memory_context"`
	MemoryCount   int               `json:"memory_count"`
}

type covenMatchResult struct {
	Entities      int
	Context       string
	MemoryCount   int
	MemoryContext string
}

type covenShadowSummary struct {
	status      string
	entities    int
	memoryCount int
}

type hindsightRecallRequest struct {
	Query string `json:"query"`
}

type hindsightRecallResult struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Type string `json:"type"`
}

type hindsightRecallResponse struct {
	Results []hindsightRecallResult `json:"results"`
}

func extractBurstTexts(burst []db.Message) (matchText, contentText string) {
	seenMatch := make(map[string]struct{}, len(burst)*2)
	matchParts := make([]string, 0, len(burst)*2)
	seenContent := make(map[string]struct{}, len(burst))
	contentParts := make([]string, 0, len(burst))
	appendUnique := func(seen map[string]struct{}, parts *[]string, raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		if _, exists := seen[trimmed]; exists {
			return
		}
		seen[trimmed] = struct{}{}
		*parts = append(*parts, trimmed)
	}
	for _, m := range burst {
		// Intentionally omit m.AuthorGlobalName (display names can spoof matches)
		// and m.ReplyingToAuthor (reply metadata auto-triggers hub entities).
		appendUnique(seenMatch, &matchParts, m.AuthorName)
		appendUnique(seenMatch, &matchParts, m.Content)
		appendUnique(seenContent, &contentParts, m.Content)
	}
	return strings.Join(matchParts, "\n"), strings.Join(contentParts, "\n")
}

func (p *WorkerPool) covenHTTPClient() *http.Client {
	if p != nil && p.cfg.EriHTTPClient != nil {
		return p.cfg.EriHTTPClient
	}
	return &http.Client{
		Timeout:   covenMatchTimeout,
		Transport: k8sauth.NewServiceAccountTransport(nil, p.SATokenPath()),
	}
}

func (p *WorkerPool) hindsightHTTPClient(timeout time.Duration) *http.Client {
	if p.cfg.EriHTTPClient != nil {
		return p.cfg.EriHTTPClient
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: http.DefaultTransport,
	}
}

func formatHindsightRecallContext(results []hindsightRecallResult) string {
	lines := make([]string, 0, len(results))
	for _, item := range results {
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		if id := strings.TrimSpace(item.ID); id != "" {
			lines = append(lines, fmt.Sprintf("- [id:%s] %s", id, text))
		} else {
			lines = append(lines, "- "+text)
		}
	}
	return strings.Join(lines, "\n")
}

func classifyHindsightErrorStatus(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return hindsightStatusTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return hindsightStatusTimeout
	}
	return hindsightStatusServerError
}

func fetchHindsightRecall(ctx context.Context, client *http.Client, hindsightURL, bankID, query string) (hindsightRecallResponse, string, error) {
	payload, err := json.Marshal(hindsightRecallRequest{Query: query})
	if err != nil {
		return hindsightRecallResponse{}, hindsightStatusClientError, oops.In(errDomain).Wrapf(err, "marshal hindsight recall request")
	}
	endpoint := strings.TrimRight(strings.TrimSpace(hindsightURL), "/") + "/v1/default/banks/" + url.PathEscape(bankID) + "/memories/recall"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return hindsightRecallResponse{}, hindsightStatusClientError, oops.In(errDomain).Wrapf(err, "build hindsight recall request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return hindsightRecallResponse{}, classifyHindsightErrorStatus(ctx, err), oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "hindsight recall request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCovenMatchResponseBytes))
	if err != nil {
		return hindsightRecallResponse{}, classifyHindsightErrorStatus(ctx, err), oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "read hindsight recall response")
	}
	if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError {
		return hindsightRecallResponse{}, hindsightStatusClientError, oops.In(errDomain).With("bank_id", bankID).With("status_code", resp.StatusCode).Errorf("hindsight recall returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return hindsightRecallResponse{}, hindsightStatusServerError, oops.In(errDomain).With("bank_id", bankID).With("status_code", resp.StatusCode).Errorf("hindsight recall returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var out hindsightRecallResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return hindsightRecallResponse{}, hindsightStatusServerError, oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "decode hindsight recall response")
	}
	return out, hindsightStatusSuccess, nil
}

func (te *turnExecution) slogLogger() *slog.Logger {
	if te.pool.cfg.Logger != nil {
		return te.pool.cfg.Logger
	}
	return slog.Default()
}

func (te *turnExecution) shadowHindsightRecall(sc trace.SpanContext, cfg config.HindsightConfig, bankID, query string, covenDone <-chan covenShadowSummary) {
	if te == nil || te.pool == nil {
		return
	}
	timeout := cfg.GetTimeout()
	shadowParent := te.poolCtx()
	logCtx := shadowParent
	if sc.IsValid() {
		logCtx = trace.ContextWithSpanContext(shadowParent, sc)
	} else if te.turnSpan != nil {
		logCtx = trace.ContextWithSpanContext(shadowParent, te.turnSpan.SpanContext())
	}
	client := te.pool.hindsightHTTPClient(timeout)
	channelID := te.effectiveID
	threadID := te.threadID

	te.pool.wg.Go(func() {
		reqCtx, cancel := context.WithTimeout(shadowParent, timeout)
		defer cancel()

		start := time.Now()
		res, status, recallErr := fetchHindsightRecall(reqCtx, client, cfg.URL, bankID, query)
		latency := time.Since(start)
		metrics.RecordHindsightShadowRecall(status, latency)

		formatted := formatHindsightRecallContext(res.Results)

		covenSummary := covenShadowSummary{status: covenShadowStatusUnknown}
		if covenDone != nil {
			select {
			case s, ok := <-covenDone:
				if ok {
					covenSummary = s
				}
			case <-shadowParent.Done():
			}
		}

		attrs := []any{
			"bank_id", bankID,
			"channel_id", channelID,
			"thread_id", threadID,
			"coven_status", covenSummary.status,
			"hindsight_count", len(res.Results),
			"hindsight_chars", len(formatted),
			"latency_ms", latency.Milliseconds(),
			"status", status,
		}
		if covenSummary.status == covenShadowStatusOK {
			attrs = append(attrs,
				"coven_entities", covenSummary.entities,
				"coven_memory_count", covenSummary.memoryCount,
			)
		}
		if recallErr != nil {
			attrs = append(attrs, "error", recallErr)
		}
		te.slogLogger().InfoContext(logCtx, "hindsight shadow recall completed", attrs...)
	})
}

func fetchCovenRelationshipContext(ctx context.Context, client *http.Client, covenURL, text string, memoryQueryText *string, includeMemory bool, excludeEntities []string) (covenMatchResult, error) {
	payload, err := json.Marshal(covenEntityMatchRequest{
		Text:            text,
		MemoryQueryText: memoryQueryText,
		IncludeMemory:   includeMemory,
		ExcludeEntities: excludeEntities,
	})
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).Wrapf(err, "marshal coven entity match request")
	}
	endpoint := strings.TrimRight(strings.TrimSpace(covenURL), "/") + "/entities/match"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).Wrapf(err, "build coven entity match request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "coven entity match request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCovenMatchResponseBytes))
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "read coven entity match response")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return covenMatchResult{}, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("coven entity match returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out covenEntityMatchResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return covenMatchResult{}, oops.In(errDomain).Wrapf(err, "decode coven entity match response")
	}
	return covenMatchResult{
		Entities:      len(out.Entities),
		Context:       strings.TrimSpace(out.Context),
		MemoryCount:   out.MemoryCount,
		MemoryContext: strings.TrimSpace(out.MemoryContext),
	}, nil
}

func (te *turnExecution) resolveRelationshipPromptContext(ctx context.Context) (covenMatchResult, error) {
	if te == nil || te.pool == nil || te.pool.appCfg == nil {
		return covenMatchResult{}, nil
	}
	cur := te.pool.appCfg.Current()
	if cur == nil {
		return covenMatchResult{}, nil
	}
	covenURL := strings.TrimRight(strings.TrimSpace(cur.CovenURL), "/")
	if covenURL == "" {
		return covenMatchResult{}, nil
	}
	burstText, contentText := extractBurstTexts(te.burst)
	if burstText == "" {
		return covenMatchResult{}, nil
	}

	var covenDone chan covenShadowSummary
	if cur.Hindsight.ShadowRecall && strings.TrimSpace(cur.Hindsight.URL) != "" {
		if query := strings.TrimSpace(contentText); query != "" {
			if bankID := cur.Hindsight.ResolveBankID(te.effectiveID, te.threadID); bankID != "" {
				covenDone = make(chan covenShadowSummary, 1)
				defer close(covenDone)
				te.shadowHindsightRecall(trace.SpanContextFromContext(ctx), cur.Hindsight, bankID, query, covenDone) //nolint:contextcheck,nolintlint // shadow recall derives from poolCtx so live turn cancellation never aborts it.
			}
		}
	}

	stepCtx, span := te.startPromptStep(promptStepCtx(te.poolCtx(), ctx), spanPromptRelationshipContext)
	reqCtx, cancel := context.WithTimeout(stepCtx, covenMatchTimeout)
	defer cancel()

	res, err := fetchCovenRelationshipContext(reqCtx, te.pool.covenHTTPClient(), covenURL, burstText, &contentText, true, cur.RelationshipExcludeEntities)
	if covenDone != nil {
		if err != nil {
			covenDone <- covenShadowSummary{status: covenShadowStatusFailed}
		} else {
			covenDone <- covenShadowSummary{status: covenShadowStatusOK, entities: res.Entities, memoryCount: res.MemoryCount}
		}
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		span.End()
		return covenMatchResult{}, err
	}
	span.SetAttributes(
		attrPromptRelationshipEntities.Int(res.Entities),
		attrPromptRelationshipChars.Int(len(res.Context)),
	)
	span.End()
	if res.Context != "" {
		te.logCtxf(ctx, "[WorkerPool] Injected relationship context (%d entity match(es), %d chars) for #%s", res.Entities, len(res.Context), te.effectiveName)
	}
	if res.MemoryContext != "" {
		te.logCtxf(ctx, "[WorkerPool] Injected retrieved memory (%d fact(s), %d chars) for #%s", res.MemoryCount, len(res.MemoryContext), te.effectiveName)
	}
	return res, nil
}
