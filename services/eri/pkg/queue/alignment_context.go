package queue

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel/codes"
)

const (
	covenAlignmentTimeout          = 1500 * time.Millisecond
	maxCovenAlignmentResponseBytes = 1 << 20 // 1 MiB
)

type covenAlignmentRepair struct {
	ID      int64  `json:"id"`
	Summary string `json:"summary"`
}

type covenAlignmentActiveResponse struct {
	Agent       string                 `json:"agent"`
	Synthesis   string                 `json:"synthesis"`
	OpenRepairs []covenAlignmentRepair `json:"open_repairs"`
}

func formatAlignmentContext(synthesis string, repairs []covenAlignmentRepair) (string, int) {
	trimmedSynthesis := strings.TrimSpace(synthesis)
	repairLines := make([]string, 0, len(repairs))
	for _, r := range repairs {
		if s := strings.TrimSpace(r.Summary); s != "" {
			repairLines = append(repairLines, s)
		}
	}
	if trimmedSynthesis == "" && len(repairLines) == 0 {
		return "", 0
	}

	var sb strings.Builder
	if trimmedSynthesis != "" {
		sb.WriteString(trimmedSynthesis)
	}
	if len(repairLines) > 0 {
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString("Open alignment repairs:")
		for _, line := range repairLines {
			sb.WriteString("\n- ")
			sb.WriteString(line)
		}
	}
	return sb.String(), len(repairLines)
}

func fetchCovenAlignmentContext(ctx context.Context, client *http.Client, covenURL, agent string) (int, string, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(covenURL), "/") + "/alignment/active"
	if trimmedAgent := strings.TrimSpace(agent); trimmedAgent != "" {
		endpoint += "?agent=" + url.QueryEscape(trimmedAgent)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "build coven alignment active request")
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "coven alignment active request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCovenAlignmentResponseBytes))
	if err != nil {
		return 0, "", oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "read coven alignment active response")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return 0, "", oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("coven alignment active returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out covenAlignmentActiveResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "decode coven alignment active response")
	}
	formatted, repairCount := formatAlignmentContext(out.Synthesis, out.OpenRepairs)
	return repairCount, formatted, nil
}

func (te *turnExecution) resolvedCovenURL() string {
	if te == nil || te.pool == nil || te.pool.appCfg == nil {
		return ""
	}
	cur := te.pool.appCfg.Current()
	if cur == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(cur.CovenURL), "/")
}

func (te *turnExecution) resolveAlignmentPromptContext(ctx context.Context) string {
	covenURL := te.resolvedCovenURL()
	if covenURL == "" {
		return ""
	}
	agent := strings.TrimSpace(te.pool.cfg.AgentName)

	stepCtx, span := te.startPromptStep(promptStepCtx(te.poolCtx(), ctx), spanPromptAlignmentContext)
	defer span.End()

	reqCtx, cancel := context.WithTimeout(stepCtx, covenAlignmentTimeout)
	defer cancel()

	repairCount, alignCtx, err := fetchCovenAlignmentContext(reqCtx, te.pool.covenHTTPClient(), covenURL, agent)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		te.logCtxf(ctx, "[WorkerPool] Warning resolving alignment context for #%s: %v", te.effectiveName, err)
		return ""
	}
	span.SetAttributes(
		attrPromptAlignmentRepairs.Int(repairCount),
		attrPromptAlignmentChars.Int(len(alignCtx)),
	)
	if alignCtx != "" {
		te.logCtxf(ctx, "[WorkerPool] Injected alignment context (%d open repair(s), %d chars) for #%s", repairCount, len(alignCtx), te.effectiveName)
	}
	return alignCtx
}
