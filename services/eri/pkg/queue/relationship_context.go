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
	covenMatchTimeout          = 3 * time.Second
	maxCovenMatchResponseBytes = 1 << 20 // 1 MiB
)

type covenEntityMatchRequest struct {
	Text string `json:"text"`
}

type covenEntityMatchResponse struct {
	Entities []json.RawMessage `json:"entities"`
	Context  string            `json:"context"`
}

func extractBurstMatchText(burst []db.Message) string {
	seen := make(map[string]struct{}, len(burst)*3)
	parts := make([]string, 0, len(burst)*3)
	appendUnique := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		if _, exists := seen[trimmed]; exists {
			return
		}
		seen[trimmed] = struct{}{}
		parts = append(parts, trimmed)
	}
	for _, m := range burst {
		// Intentionally omit m.AuthorGlobalName so arbitrary Discord display names
		// cannot spoof household entity matches in shared channels.
		appendUnique(m.AuthorName)
		appendUnique(m.ReplyingToAuthor)
		appendUnique(m.Content)
	}
	return strings.Join(parts, "\n")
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

func fetchCovenRelationshipContext(ctx context.Context, client *http.Client, covenURL, text string) (int, string, error) {
	payload, err := json.Marshal(covenEntityMatchRequest{Text: text})
	if err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "marshal coven entity match request")
	}
	endpoint := strings.TrimRight(strings.TrimSpace(covenURL), "/") + "/entities/match"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "build coven entity match request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "coven entity match request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCovenMatchResponseBytes))
	if err != nil {
		return 0, "", oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "read coven entity match response")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return 0, "", oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("coven entity match returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out covenEntityMatchResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "decode coven entity match response")
	}
	return len(out.Entities), strings.TrimSpace(out.Context), nil
}

func (te *turnExecution) resolveRelationshipPromptContext(ctx context.Context) (string, error) {
	if te == nil || te.pool == nil || te.pool.appCfg == nil {
		return "", nil
	}
	cur := te.pool.appCfg.Current()
	if cur == nil {
		return "", nil
	}
	covenURL := strings.TrimRight(strings.TrimSpace(cur.CovenURL), "/")
	if covenURL == "" {
		return "", nil
	}
	burstText := extractBurstMatchText(te.burst)
	if burstText == "" {
		return "", nil
	}

	stepCtx, span := te.startPromptStep(promptStepCtx(te.poolCtx(), ctx), spanPromptRelationshipContext)
	reqCtx, cancel := context.WithTimeout(stepCtx, covenMatchTimeout)
	defer cancel()

	matchedCount, relCtx, err := fetchCovenRelationshipContext(reqCtx, te.pool.covenHTTPClient(), covenURL, burstText)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		span.End()
		return "", err
	}
	span.SetAttributes(
		attrPromptRelationshipEntities.Int(matchedCount),
		attrPromptRelationshipChars.Int(len(relCtx)),
	)
	span.End()
	if relCtx != "" {
		te.logCtxf(ctx, "[WorkerPool] Injected relationship context (%d entity match(es), %d chars) for #%s", matchedCount, len(relCtx), te.effectiveName)
	}
	return relCtx, nil
}
