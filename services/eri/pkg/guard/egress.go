package guard

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
)

// maxEgressJSONDepth bounds recursion into string leaves that themselves hold JSON.
const maxEgressJSONDepth = 8

// EgressScanRequest asks the eri-restate egress scan endpoint whether the
// arguments of an MCP call to Server/Tool carry a secret.
type EgressScanRequest struct {
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

// EgressViolation is one detected secret. Sample is always masked.
type EgressViolation struct {
	Category string `json:"category"`
	Sample   string `json:"sample"`
}

// EgressScanResult reports the scan outcome. Blocked is true only when the
// destination is blocklisted and at least one violation was found.
type EgressScanResult struct {
	Blocked    bool              `json:"blocked"`
	Violations []EgressViolation `json:"violations"`
}

// EvaluateEgress scans req.Arguments when blocked (the destination is on the
// egress blocklist) is true; non-blocklisted destinations are never scanned.
// Rules are the registered secret values plus patterns, minus the
// RFC1918_192_168 and InternalClusterDomain rules. Samples are masked.
func EvaluateEgress(req EgressScanRequest, blocked bool, patterns []PatternRule) EgressScanResult {
	result := EgressScanResult{Violations: []EgressViolation{}}
	if !blocked {
		return result
	}
	texts := egressScanTexts(req.Arguments)
	seen := make(map[EgressViolation]bool)
	add := func(v EgressViolation) {
		if !seen[v] {
			seen[v] = true
			result.Violations = append(result.Violations, v)
		}
	}
	for _, text := range texts {
		for _, sample := range sanitizer.MatchSensitiveTokens(text) {
			add(EgressViolation{Category: categoryRegisteredSecret, Sample: sample})
		}
		for _, p := range patterns {
			if p.Regex == nil || p.Category == categoryRFC1918 || p.Category == categoryInternalClusterDomain {
				continue
			}
			for _, hit := range p.Regex.FindAllString(text, -1) {
				add(EgressViolation{Category: p.Category, Sample: sanitizer.MaskTokenSample(hit)})
			}
		}
	}
	slices.SortFunc(result.Violations, func(a, b EgressViolation) int {
		return cmp.Or(cmp.Compare(a.Category, b.Category), cmp.Compare(a.Sample, b.Sample))
	})
	result.Blocked = len(result.Violations) > 0
	return result
}

// egressScanTexts returns the raw argument bytes followed by every decoded
// JSON string leaf and object key, recursing into string leaves that parse as JSON.
func egressScanTexts(raw json.RawMessage) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	texts := []string{string(trimmed)}
	var decoded any
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return texts
	}
	return CollectJSONStrings(decoded, texts, 0)
}

// CollectJSONStrings recursively extracts all string leaves and object keys from
// decoded JSON value v, descending into string leaves that parse as JSON up to
// maxEgressJSONDepth levels.
func CollectJSONStrings(v any, out []string, depth int) []string {
	switch val := v.(type) {
	case string:
		out = append(out, val)
		if depth >= maxEgressJSONDepth {
			return out
		}
		inner := strings.TrimSpace(val)
		if inner == "" || (inner[0] != '{' && inner[0] != '[' && inner[0] != '"') {
			return out
		}
		var nested any
		if json.Unmarshal([]byte(inner), &nested) == nil {
			out = CollectJSONStrings(nested, out, depth+1)
		}
	case map[string]any:
		for k, child := range val {
			out = append(out, k)
			out = CollectJSONStrings(child, out, depth)
		}
	case []any:
		for _, child := range val {
			out = CollectJSONStrings(child, out, depth)
		}
	}
	return out
}

// EgressScanURL is the default cluster egress-proxy scan endpoint, reachable from pods labeled
// aerial.io/egress-proxy-client: "true".
const EgressScanURL = "http://egress-proxy.default.svc.cluster.local:4029/internal/guard/egress-scan"

// egressScanTimeout bounds one scan so a stalled endpoint fails the MCP call closed quickly.
const egressScanTimeout = 2 * time.Second

// maxEgressResponseBytes caps how much of the endpoint's response is read.
const maxEgressResponseBytes = 1 << 20

// EgressScanner decides whether an MCP call's arguments carry a secret.
type EgressScanner interface {
	Scan(ctx context.Context, req EgressScanRequest) (EgressScanResult, error)
}

// HTTPEgressScanner calls the eri-restate egress scan endpoint at URL. Any non-200 status,
// transport error or decode error is returned as an error.
type HTTPEgressScanner struct {
	URL    string
	Client *http.Client
}

// NewHTTPEgressScanner returns the production scanner targeting EgressScanURL (or
// AERIAL_EGRESS_PROXY_URL + "/internal/guard/egress-scan" when set) with a 2s timeout.
func NewHTTPEgressScanner() *HTTPEgressScanner {
	u := EgressScanURL
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("AERIAL_EGRESS_PROXY_URL")), "/"); base != "" {
		u = base + "/internal/guard/egress-scan"
	}
	return &HTTPEgressScanner{URL: u, Client: &http.Client{Timeout: egressScanTimeout}}
}

// Scan posts req to the endpoint and decodes the result.
func (s *HTTPEgressScanner) Scan(ctx context.Context, req EgressScanRequest) (EgressScanResult, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return EgressScanResult{}, oops.In(errDomain).Wrapf(err, "encode egress scan request")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return EgressScanResult{}, oops.In(errDomain).Wrapf(err, "build egress scan request")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := s.Client.Do(httpReq)
	if err != nil {
		return EgressScanResult{}, oops.In(errDomain).Wrapf(err, "egress scan request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return EgressScanResult{}, oops.In(errDomain).Errorf("egress scan returned HTTP %d", resp.StatusCode)
	}
	var result EgressScanResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxEgressResponseBytes)).Decode(&result); err != nil {
		return EgressScanResult{}, oops.In(errDomain).Wrapf(err, "decode egress scan response")
	}
	return result, nil
}
