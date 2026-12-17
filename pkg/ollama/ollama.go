package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain = "pkg.ollama"

	DefaultModel  = "bge-small-en-v1.5"
	DefaultNumCtx = 512

	APIFormatOllama = "ollama"
	APIFormatOpenAI = "openai"
)

type Config struct {
	BaseURL     string `yaml:"base_url"`
	Model       string `yaml:"model"`
	QueryPrefix string `yaml:"query_prefix"`
	NumCtx      int    `yaml:"num_ctx"`
	APIFormat   string `yaml:"api_format"`
}

type Client struct {
	cfgFn      func() Config
	httpClient *http.Client
	retryDelay time.Duration
}

func NewDynamicClient(cfgFn func() Config) *Client {
	if cfgFn == nil {
		cfgFn = func() Config {
			return Config{}
		}
	}
	return &Client{
		cfgFn: cfgFn,
		httpClient: &http.Client{
			Timeout: 3 * time.Second,
		},
		retryDelay: 50 * time.Millisecond,
	}
}

func (c *Client) SetHTTPClient(hc *http.Client) {
	c.httpClient = hc
}

func (c *Client) SetRetryDelay(d time.Duration) {
	c.retryDelay = d
}

func (c *Client) config() Config {
	var cfg Config
	if c.cfgFn != nil {
		cfg = c.cfgFn()
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	numCtx := cfg.NumCtx
	if numCtx <= 0 {
		numCtx = DefaultNumCtx
	}
	apiFormat := strings.ToLower(strings.TrimSpace(cfg.APIFormat))
	if apiFormat == "" {
		apiFormat = APIFormatOllama
	}
	return Config{
		BaseURL:     baseURL,
		Model:       model,
		QueryPrefix: cfg.QueryPrefix,
		NumCtx:      numCtx,
		APIFormat:   apiFormat,
	}
}

type embeddingRequest struct {
	Model   string         `json:"model"`
	Prompt  string         `json:"prompt"`
	Options map[string]any `json:"options,omitempty"`
}

type embeddingResponse struct {
	Embedding []float32 `json:"embedding"`
	Error     string    `json:"error,omitempty"`
}

type openAIEmbeddingRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

type openAIEmbeddingResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *Client) GenerateEmbedding(ctx context.Context, text string, isQuery bool, maxRetries int) ([]float32, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, oops.In(errDomain).Errorf("text cannot be empty")
	}
	if maxRetries <= 0 {
		maxRetries = 3
	}

	cfg := c.config()
	if cfg.BaseURL == "" {
		return nil, oops.In(errDomain).New("ollama base URL is not configured")
	}
	prompt := text
	if isQuery && cfg.QueryPrefix != "" {
		prompt = cfg.QueryPrefix + text
	}

	var reqPayload any
	switch cfg.APIFormat {
	case APIFormatOllama:
		reqPayload = embeddingRequest{
			Model:  cfg.Model,
			Prompt: prompt,
			Options: map[string]any{
				"num_ctx": cfg.NumCtx,
			},
		}
	case APIFormatOpenAI:
		reqPayload = openAIEmbeddingRequest{
			Model: cfg.Model,
			Input: prompt,
		}
	default:
		return nil, oops.In(errDomain).Errorf("unsupported api_format %q: must be %q or %q", cfg.APIFormat, APIFormatOllama, APIFormatOpenAI)
	}

	reqBody, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to marshal embedding request")
	}

	totalAttempts := maxRetries + 1
	var lastErr error

	for attempt := range totalAttempts {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		emb, fatalErr, retryErr := c.doRequest(ctx, cfg.BaseURL, cfg.APIFormat, reqBody)
		if fatalErr != nil {
			return nil, fatalErr
		}
		if retryErr == nil && len(emb) > 0 {
			return emb, nil
		}
		lastErr = retryErr

		if attempt < totalAttempts-1 {
			if c.retryDelay > 0 {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(c.retryDelay):
				}
			}
		}
	}

	return nil, oops.In(errDomain).Wrapf(lastErr, "failed after %d attempts", totalAttempts)
}

func (c *Client) doRequest(ctx context.Context, baseURL, apiFormat string, body []byte) ([]float32, error, error) {
	endpoint := "/api/embeddings"
	if apiFormat == APIFormatOpenAI {
		endpoint = "/v1/embeddings"
	}
	url := baseURL + endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to create request"), nil
	}
	req.Header.Set("Content-Type", "application/json")

	hc := c.httpClient
	if hc == nil {
		hc = http.DefaultClient
	}

	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, oops.In(errDomain).Wrapf(err, "request error")
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, oops.In(errDomain).Wrapf(err, "failed to read response")
	}

	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return nil, oops.In(errDomain).Errorf("%s HTTP %d: %s", apiFormat, resp.StatusCode, string(respBytes)), nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, oops.In(errDomain).Errorf("%s HTTP %d: %s", apiFormat, resp.StatusCode, string(respBytes))
	}

	if apiFormat == APIFormatOpenAI {
		var parsed openAIEmbeddingResponse
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return nil, nil, oops.In(errDomain).Wrapf(err, "failed to parse JSON")
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return nil, nil, oops.In(errDomain).Errorf("openai error: %s", parsed.Error.Message)
		}
		if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
			return nil, nil, oops.In(errDomain).Errorf("empty embedding returned")
		}
		return parsed.Data[0].Embedding, nil, nil
	}

	var parsed embeddingResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, nil, oops.In(errDomain).Wrapf(err, "failed to parse JSON")
	}
	if parsed.Error != "" {
		return nil, nil, oops.In(errDomain).Errorf("ollama error: %s", parsed.Error)
	}
	if len(parsed.Embedding) == 0 {
		return nil, nil, oops.In(errDomain).Errorf("empty embedding returned")
	}

	return parsed.Embedding, nil, nil
}
