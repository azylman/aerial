package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel/codes"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

const (
	covenMatchTimeout          = 10 * time.Second
	maxCovenMatchResponseBytes = 1 << 20 // 1 MiB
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

func extractBurstMatchText(burst []db.Message) string {
	matchText, _ := extractBurstTexts(burst)
	return matchText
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

	stepCtx, span := te.startPromptStep(promptStepCtx(te.poolCtx(), ctx), spanPromptRelationshipContext)
	reqCtx, cancel := context.WithTimeout(stepCtx, covenMatchTimeout)
	defer cancel()

	res, err := fetchCovenRelationshipContext(reqCtx, te.pool.covenHTTPClient(), covenURL, burstText, &contentText, true, cur.RelationshipExcludeEntities)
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
