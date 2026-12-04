package rrsi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"
	"golang.org/x/sync/errgroup"
)

const (
	// DefaultEvaluatorURL is the in-cluster service URL for rrsi-evaluator.
	DefaultEvaluatorURL = "http://rrsi-evaluator.aerial.svc.cluster.local:8080"

	defaultEvaluatorHTTPTimeout = 30 * time.Second
	defaultPollMin              = 2 * time.Second
	defaultPollMax              = 15 * time.Second
	defaultCleanupTimeout       = 10 * time.Second
	defaultMatrixTimeoutSec     = 1800
	maxRunIDLen                 = 41
	maxConsecutivePollErrors    = 5
)

type evaluatorHTTPError struct {
	op         string
	statusCode int
	msg        string
}

func (e *evaluatorHTTPError) Error() string {
	return fmt.Sprintf("%s returned %d: %s", e.op, e.statusCode, e.msg)
}

func isTransientPollError(ctx context.Context, err error) bool {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false
	}
	if httpErr, ok := errors.AsType[*evaluatorHTTPError](err); ok {
		return httpErr.statusCode >= http.StatusInternalServerError
	}
	return true
}

// DefaultEngines lists the full four-engine evaluation matrix.
var DefaultEngines = []string{"agy", "claude", "codex", "muse"}

// RunRequest mirrors POST /runs on rrsi-evaluator.
type RunRequest struct {
	ID          string `json:"run_id"`
	Engine      string `json:"engine"`
	Mode        string `json:"mode"`
	Model       string `json:"model,omitempty"`
	Domain      string `json:"domain"`
	DomainsRef  string `json:"domains_ref,omitempty"`
	RunnerImage string `json:"runner_image,omitempty"`
	GitRef      string `json:"git_ref,omitempty"`
	TimeoutSec  int    `json:"timeout_seconds"`
}

// RunStatus mirrors the status payload returned by rrsi-evaluator.
type RunStatus struct {
	ID           string `json:"run_id"`
	Phase        string `json:"phase"`
	Message      string `json:"message,omitempty"`
	ArtifactsDir string `json:"artifacts_dir"`
}

// IsTerminal reports whether the rrsi-evaluator run has reached a terminal phase.
func (s RunStatus) IsTerminal() bool {
	return s.Phase == "Succeeded" || s.Phase == "Failed"
}

// EvaluatorClient communicates with rrsi-evaluator's HTTP API.
type EvaluatorClient struct {
	baseURL    string
	httpClient *http.Client
	pollMin    time.Duration
	pollMax    time.Duration
}

// NewEvaluatorClient constructs an EvaluatorClient targeting baseURL.
func NewEvaluatorClient(baseURL string, httpClient *http.Client) *EvaluatorClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultEvaluatorHTTPTimeout}
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return &EvaluatorClient{
		baseURL:    base,
		httpClient: httpClient,
		pollMin:    defaultPollMin,
		pollMax:    defaultPollMax,
	}
}

// CreateRun submits POST /runs to rrsi-evaluator.
func (c *EvaluatorClient) CreateRun(ctx context.Context, req RunRequest) (RunStatus, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return RunStatus{}, oops.In(errDomain).Wrapf(err, "marshal run request")
	}
	return c.doStatusRequest(ctx, http.MethodPost, "/runs", body, http.StatusCreated, http.StatusOK)
}

// GetRun queries GET /runs/{id} on rrsi-evaluator.
func (c *EvaluatorClient) GetRun(ctx context.Context, runID string) (RunStatus, error) {
	if strings.TrimSpace(runID) == "" {
		return RunStatus{}, oops.In(errDomain).New("run_id is required")
	}
	return c.doStatusRequest(ctx, http.MethodGet, "/runs/"+url.PathEscape(runID), nil, http.StatusOK)
}

func (c *EvaluatorClient) doStatusRequest(ctx context.Context, method, path string, body []byte, okCodes ...int) (RunStatus, error) {
	if c.baseURL == "" {
		return RunStatus{}, oops.In(errDomain).New("evaluator base URL is required")
	}
	var reader io.Reader = http.NoBody
	if body != nil {
		reader = bytes.NewReader(body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return RunStatus{}, oops.In(errDomain).Wrapf(err, "build %s %s request", method, path)
	}
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return RunStatus{}, oops.In(errDomain).Wrapf(err, "%s %s", method, path)
	}
	defer resp.Body.Close()

	if !slices.Contains(okCodes, resp.StatusCode) {
		return RunStatus{}, readEvaluatorError(method+" "+path, resp)
	}

	var status RunStatus
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return RunStatus{}, oops.In(errDomain).Wrapf(err, "decode %s %s response", method, path)
	}
	return status, nil
}

// DeleteRun sends DELETE /runs/{id} to rrsi-evaluator.
func (c *EvaluatorClient) DeleteRun(ctx context.Context, runID string) error {
	if c.baseURL == "" {
		return oops.In(errDomain).New("evaluator base URL is required")
	}
	if strings.TrimSpace(runID) == "" {
		return oops.In(errDomain).New("run_id is required")
	}

	endpoint := c.baseURL + "/runs/" + url.PathEscape(runID)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, http.NoBody)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build delete run request")
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "delete /runs/%s", runID)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return readEvaluatorError("delete /runs/"+runID, resp)
	}
	return nil
}

// WaitRun polls GET /runs/{id} with bounded exponential backoff until a terminal phase is reached,
// retrying transient transport and 5xx errors up to maxConsecutivePollErrors times.
func (c *EvaluatorClient) WaitRun(ctx context.Context, runID string) (RunStatus, error) {
	delay := c.pollMin
	if delay <= 0 {
		delay = defaultPollMin
	}
	maxDelay := max(c.pollMax, delay)
	consecutiveErrs := 0

	for {
		status, err := c.GetRun(ctx, runID)
		if err != nil {
			if ctx.Err() != nil {
				return RunStatus{}, ctx.Err()
			}
			consecutiveErrs++
			if !isTransientPollError(ctx, err) || consecutiveErrs >= maxConsecutivePollErrors {
				return RunStatus{}, err
			}
		} else {
			consecutiveErrs = 0
			if status.IsTerminal() {
				return status, nil
			}
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return RunStatus{}, ctx.Err()
		case <-timer.C:
		}

		delay = min(delay*2, maxDelay)
	}
}

func readEvaluatorError(op string, resp *http.Response) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(raw))
	if err != nil || msg == "" {
		msg = resp.Status
	}
	return &evaluatorHTTPError{op: op, statusCode: resp.StatusCode, msg: msg}
}

// MatrixConfig configures a parallel multi-engine evaluation matrix run.
type MatrixConfig struct {
	RunPrefix      string
	Engines        []string
	Mode           string
	Model          string
	Domain         string
	DomainsRef     string
	RunnerImage    string
	GitRef         string
	TimeoutSeconds int
	MaxConcurrency int
	Cleanup        bool
}

// MatrixResult captures terminal statuses, artifact directories, and any cleanup errors per engine.
type MatrixResult struct {
	Statuses      map[string]RunStatus `json:"statuses"`
	ArtifactDirs  map[string]string    `json:"artifact_dirs"`
	CleanupErrors map[string]string    `json:"cleanup_errors,omitempty"`
}

// RunMatrix launches all configured engines concurrently via errgroup with bounded concurrency,
// waits for every engine to reach a terminal phase (no fast-fail screening), and optionally cleans up Jobs.
func RunMatrix(ctx context.Context, client *EvaluatorClient, cfg MatrixConfig) (MatrixResult, error) {
	if client == nil {
		return MatrixResult{}, oops.In(errDomain).New("evaluator client is required")
	}
	if strings.TrimSpace(cfg.Domain) == "" {
		return MatrixResult{}, oops.In(errDomain).New("domain is required")
	}
	prefix := strings.TrimSpace(cfg.RunPrefix)
	if prefix == "" {
		prefix = "rrsi"
	}
	engines := cfg.Engines
	if len(engines) == 0 {
		engines = DefaultEngines
	}
	mode := strings.TrimSpace(cfg.Mode)
	if mode == "" {
		mode = "treatment"
	}
	timeoutSec := cfg.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = defaultMatrixTimeoutSec
	}
	maxConc := cfg.MaxConcurrency
	if maxConc <= 0 {
		maxConc = len(engines)
	}

	res := MatrixResult{
		Statuses:     make(map[string]RunStatus, len(engines)),
		ArtifactDirs: make(map[string]string, len(engines)),
	}

	var (
		mu      sync.Mutex
		runErrs []error
		g       errgroup.Group
	)
	g.SetLimit(maxConc)

	for _, engine := range engines {
		g.Go(func() error {
			runID := buildMatrixRunID(prefix, engine)
			req := RunRequest{
				ID:          runID,
				Engine:      engine,
				Mode:        mode,
				Model:       cfg.Model,
				Domain:      cfg.Domain,
				DomainsRef:  cfg.DomainsRef,
				RunnerImage: cfg.RunnerImage,
				GitRef:      cfg.GitRef,
				TimeoutSec:  timeoutSec,
			}

			if _, err := client.CreateRun(ctx, req); err != nil {
				mu.Lock()
				runErrs = append(runErrs, oops.In(errDomain).Wrapf(err, "create run for engine %s", engine))
				mu.Unlock()
				return nil
			}
			if cfg.Cleanup {
				defer cleanupMatrixRun(ctx, client, runID, engine, &mu, &res)
			}

			status, err := client.WaitRun(ctx, runID)
			if err != nil {
				mu.Lock()
				runErrs = append(runErrs, oops.In(errDomain).Wrapf(err, "wait run for engine %s", engine))
				mu.Unlock()
				return nil
			}

			mu.Lock()
			res.Statuses[engine] = status
			if status.ArtifactsDir != "" {
				res.ArtifactDirs[engine] = status.ArtifactsDir
			}
			mu.Unlock()
			return nil
		})
	}

	if waitErr := g.Wait(); waitErr != nil {
		runErrs = append(runErrs, waitErr)
	}
	if len(runErrs) > 0 {
		for eng, msg := range res.CleanupErrors {
			runErrs = append(runErrs, oops.In(errDomain).Errorf("cleanup engine %s: %s", eng, msg))
		}
		return MatrixResult{}, errors.Join(runErrs...)
	}
	return res, nil
}

func cleanupMatrixRun(ctx context.Context, client *EvaluatorClient, runID, engine string, mu *sync.Mutex, res *MatrixResult) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultCleanupTimeout)
	defer cancel()
	if delErr := client.DeleteRun(cleanupCtx, runID); delErr != nil {
		mu.Lock()
		if res.CleanupErrors == nil {
			res.CleanupErrors = make(map[string]string)
		}
		res.CleanupErrors[engine] = fmt.Sprintf("delete %s: %v", runID, delErr)
		mu.Unlock()
	}
}

func sanitizeRunIDSegment(raw string) string {
	lower := strings.ToLower(raw)
	var b strings.Builder
	for i := range len(lower) {
		ch := lower[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func buildMatrixRunID(prefix, engine string) string {
	cleanPrefix := sanitizeRunIDSegment(prefix)
	cleanEngine := sanitizeRunIDSegment(engine)
	if cleanPrefix == "" {
		cleanPrefix = "rrsi"
	}
	if cleanEngine == "" {
		if len(cleanPrefix) > maxRunIDLen {
			return strings.TrimRight(cleanPrefix[:maxRunIDLen], "-")
		}
		return cleanPrefix
	}
	maxPrefixLen := maxRunIDLen - len(cleanEngine) - 1
	if maxPrefixLen <= 0 {
		if len(cleanEngine) > maxRunIDLen {
			return strings.TrimRight(cleanEngine[:maxRunIDLen], "-")
		}
		return cleanEngine
	}
	if len(cleanPrefix) > maxPrefixLen {
		cleanPrefix = strings.TrimRight(cleanPrefix[:maxPrefixLen], "-")
	}
	if cleanPrefix == "" {
		return cleanEngine
	}
	return cleanPrefix + "-" + cleanEngine
}
