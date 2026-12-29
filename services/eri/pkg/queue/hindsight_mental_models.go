package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel/codes"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

const (
	maxMentalModelResponseBytes = 1 << 20 // 1 MiB
	mentalModelsTruncatedSuffix = "\n...[truncated]"
)

type hindsightMentalModelResponse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

type mentalModelFetchResult struct {
	id      string
	name    string
	content string
	err     error
}

func fetchHindsightMentalModel(ctx context.Context, client *http.Client, hindsightURL, bankID, modelID string) (hindsightMentalModelResponse, string, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(hindsightURL), "/") +
		"/v1/default/banks/" + url.PathEscape(bankID) +
		"/mental-models/" + url.PathEscape(modelID) + "?detail=content"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return hindsightMentalModelResponse{}, hindsightStatusClientError, oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			Wrapf(err, "build hindsight mental model request")
	}

	resp, err := client.Do(req)
	if err != nil {
		return hindsightMentalModelResponse{}, classifyHindsightErrorStatus(ctx, err), oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			Wrapf(err, "hindsight mental model request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMentalModelResponseBytes+1))
	if err != nil {
		return hindsightMentalModelResponse{}, classifyHindsightErrorStatus(ctx, err), oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			Wrapf(err, "read hindsight mental model response")
	}
	if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError {
		return hindsightMentalModelResponse{}, hindsightStatusClientError, oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			With("status_code", resp.StatusCode).
			Errorf("hindsight mental model %q returned status %d: %s", modelID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return hindsightMentalModelResponse{}, hindsightStatusServerError, oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			With("status_code", resp.StatusCode).
			Errorf("hindsight mental model %q returned status %d: %s", modelID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if len(body) > maxMentalModelResponseBytes {
		return hindsightMentalModelResponse{}, hindsightStatusServerError, oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			With("limit_bytes", maxMentalModelResponseBytes).
			Errorf("hindsight mental model %q response exceeded size limit (%d bytes)", modelID, maxMentalModelResponseBytes)
	}

	var out hindsightMentalModelResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return hindsightMentalModelResponse{}, hindsightStatusServerError, oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			Wrapf(err, "decode hindsight mental model response")
	}
	if strings.TrimSpace(out.Content) == "" {
		return hindsightMentalModelResponse{}, hindsightStatusServerError, oops.In(errDomain).
			With("bank_id", bankID).
			With("model_id", modelID).
			Errorf("hindsight mental model %q returned empty content", modelID)
	}
	return out, hindsightStatusSuccess, nil
}

func formatMentalModels(results []mentalModelFetchResult, maxBytes int) string {
	blocks := make([]string, len(results))
	for i, r := range results {
		name := sanitizePromptHeaderField(r.name)
		if name == "" {
			name = r.id
		}
		content := sanitizer.SanitizePromptTags(strings.TrimSpace(r.content))
		blocks[i] = fmt.Sprintf("### %s (`%s`)\n%s", name, r.id, content)
	}
	formatted := strings.Join(blocks, "\n\n")
	if maxBytes > 0 && len(formatted) > maxBytes {
		limit := max(maxBytes-len(mentalModelsTruncatedSuffix), 0)
		formatted = truncateBytesUTF8(formatted, limit) + mentalModelsTruncatedSuffix
	}
	return formatted
}

func truncateBytesUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func (te *turnExecution) resolveMentalModelsPromptContext(ctx context.Context, isColdStart bool) (string, error) {
	if !isColdStart || te == nil || te.pool == nil || te.pool.appCfg == nil {
		return "", nil
	}
	cur := te.pool.appCfg.Current()
	if cur == nil || !cur.Hindsight.MentalModelsEnabled {
		return "", nil
	}
	hindsightURL := strings.TrimSpace(cur.Hindsight.URL)
	bankID := cur.Hindsight.ResolveBankID(te.effectiveID, te.threadID)
	modelIDs := cur.Hindsight.ResolveMentalModels(te.policy)
	if hindsightURL == "" || bankID == "" || len(modelIDs) == 0 {
		return "", nil
	}

	stepCtx, span := te.startPromptStep(promptStepCtx(te.poolCtx(), ctx), spanPromptMentalModels)
	defer span.End()

	timeout := cur.Hindsight.GetTimeout()
	reqCtx, cancel := context.WithTimeout(stepCtx, timeout)
	defer cancel()

	client := te.pool.hindsightHTTPClient(timeout)
	results := make([]mentalModelFetchResult, len(modelIDs))

	var wg sync.WaitGroup
	wg.Add(len(modelIDs))
	for i, modelID := range modelIDs {
		go func(idx int, id string) {
			defer wg.Done()
			start := time.Now()
			model, status, err := fetchHindsightMentalModel(reqCtx, client, hindsightURL, bankID, id)
			metrics.RecordHindsightMentalModels(status, time.Since(start))
			results[idx] = mentalModelFetchResult{
				id:      id,
				name:    model.Name,
				content: model.Content,
				err:     err,
			}
		}(i, modelID)
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			span.RecordError(r.err)
			span.SetStatus(codes.Error, r.err.Error())
			te.slogLogger().WarnContext(ctx, "hindsight mental model fetch failed; failing closed",
				"bank_id", bankID,
				"channel_id", te.effectiveID,
				"thread_id", te.threadID,
				"model_id", r.id,
				"error", r.err,
			)
			return "", r.err
		}
	}

	formatted := formatMentalModels(results, cur.Hindsight.GetMentalModelsMaxTokens()*4)
	span.SetAttributes(
		attrPromptMentalModelsCount.Int(len(results)),
		attrPromptMentalModelsChars.Int(len(formatted)),
	)
	te.slogLogger().InfoContext(ctx, "hindsight mental models pre-loaded",
		"bank_id", bankID,
		"channel_id", te.effectiveID,
		"thread_id", te.threadID,
		"mental_models_count", len(results),
		"mental_models_chars", len(formatted),
	)
	return formatted, nil
}
