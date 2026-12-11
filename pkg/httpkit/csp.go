package httpkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
)

const (
	// DefaultReportOnlyCSP is the baseline non-blocking Content-Security-Policy-Report-Only header
	// shared across internal web UIs.
	DefaultReportOnlyCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self' ws: wss:; object-src 'none'; base-uri 'self'; frame-ancestors 'self'; report-uri /_csp-report; report-to csp-endpoint"

	// DefaultReportingEndpoints maps the report-to group name in DefaultReportOnlyCSP
	// to the local CSP violation collector endpoint.
	DefaultReportingEndpoints = `csp-endpoint="/_csp-report"`

	maxCSPReportBytes = 64 << 10
)

var cspNoisePrefixes = []string{
	"chrome-extension://",
	"moz-extension://",
	"safari-extension://",
	"safari-web-extension://",
	"about:blank",
}

// WithCSPReportOnly wraps next to attach Content-Security-Policy-Report-Only and optional
// Reporting-Endpoints headers to every response. It never emits an enforcing
// Content-Security-Policy header.
func WithCSPReportOnly(next http.Handler, policy, reportingEndpoints string) http.Handler {
	if policy == "" {
		policy = DefaultReportOnlyCSP
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy-Report-Only", policy)
		if reportingEndpoints != "" {
			w.Header().Set("Reporting-Endpoints", reportingEndpoints)
		}
		next.ServeHTTP(w, r)
	})
}

type cspViolation struct {
	DocumentURI        string
	BlockedURI         string
	ViolatedDirective  string
	EffectiveDirective string
	Disposition        string
	SourceFile         string
	LineNumber         int
	ColumnNumber       int
	StatusCode         int
}

type legacyCSPReportEnvelope struct {
	CSPReport *legacyCSPReport `json:"csp-report"`
}

type legacyCSPReport struct {
	DocumentURI        string `json:"document-uri"`
	BlockedURI         string `json:"blocked-uri"`
	ViolatedDirective  string `json:"violated-directive"`
	EffectiveDirective string `json:"effective-directive"`
	Disposition        string `json:"disposition"`
	SourceFile         string `json:"source-file"`
	LineNumber         int    `json:"line-number"`
	ColumnNumber       int    `json:"column-number"`
	StatusCode         int    `json:"status-code"`
}

type reportingAPIItem struct {
	Type string              `json:"type"`
	URL  string              `json:"url"`
	Body reportingAPICSPBody `json:"body"`
}

type reportingAPICSPBody struct {
	DocumentURL        string `json:"documentURL"`
	BlockedURL         string `json:"blockedURL"`
	EffectiveDirective string `json:"effectiveDirective"`
	Disposition        string `json:"disposition"`
	SourceFile         string `json:"sourceFile"`
	LineNumber         int    `json:"lineNumber"`
	ColumnNumber       int    `json:"columnNumber"`
	StatusCode         int    `json:"statusCode"`
}

// CSPReportHandler returns an HTTP handler that accepts browser CSP violation reports
// (both legacy application/csp-report and Reporting API application/reports+json payloads),
// drops browser-extension noise, logs structured "csp_violation" warnings via logger, and
// responds with 204 No Content.
func CSPReportHandler(logger *slog.Logger) http.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if !isSupportedCSPContentType(r.Header.Get("Content-Type")) {
			http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxCSPReportBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		violations, ok := parseCSPViolations(body)
		if !ok {
			http.Error(w, "malformed csp report", http.StatusBadRequest)
			return
		}

		userAgent := r.UserAgent()
		for _, v := range violations {
			if isCSPNoise(v.BlockedURI, v.SourceFile) {
				continue
			}
			logger.WarnContext(r.Context(), "csp_violation",
				slog.String("document_uri", v.DocumentURI),
				slog.String("blocked_uri", v.BlockedURI),
				slog.String("violated_directive", v.ViolatedDirective),
				slog.String("effective_directive", v.EffectiveDirective),
				slog.String("disposition", v.Disposition),
				slog.String("source_file", v.SourceFile),
				slog.Int("line_number", v.LineNumber),
				slog.Int("column_number", v.ColumnNumber),
				slog.Int("status_code", v.StatusCode),
				slog.String("user_agent", userAgent),
			)
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func isSupportedCSPContentType(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch strings.ToLower(mediaType) {
	case "application/csp-report", "application/reports+json", "application/json":
		return true
	default:
		return false
	}
}

func parseCSPViolations(body []byte) ([]cspViolation, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, false
	}

	switch trimmed[0] {
	case '[':
		var items []reportingAPIItem
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, false
		}
		violations := make([]cspViolation, 0, len(items))
		for _, item := range items {
			if item.Type != "csp-violation" {
				continue
			}
			docURI := item.Body.DocumentURL
			if docURI == "" {
				docURI = item.URL
			}
			violations = append(violations, cspViolation{
				DocumentURI:        docURI,
				BlockedURI:         item.Body.BlockedURL,
				EffectiveDirective: item.Body.EffectiveDirective,
				Disposition:        item.Body.Disposition,
				SourceFile:         item.Body.SourceFile,
				LineNumber:         item.Body.LineNumber,
				ColumnNumber:       item.Body.ColumnNumber,
				StatusCode:         item.Body.StatusCode,
			})
		}
		return violations, true
	case '{':
		var env legacyCSPReportEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil || env.CSPReport == nil {
			return nil, false
		}
		rep := env.CSPReport
		return []cspViolation{{
			DocumentURI:        rep.DocumentURI,
			BlockedURI:         rep.BlockedURI,
			ViolatedDirective:  rep.ViolatedDirective,
			EffectiveDirective: rep.EffectiveDirective,
			Disposition:        rep.Disposition,
			SourceFile:         rep.SourceFile,
			LineNumber:         rep.LineNumber,
			ColumnNumber:       rep.ColumnNumber,
			StatusCode:         rep.StatusCode,
		}}, true
	default:
		return nil, false
	}
}

func isCSPNoise(blockedURI, sourceFile string) bool {
	return hasCSPNoisePrefix(blockedURI) || hasCSPNoisePrefix(sourceFile)
}

func hasCSPNoisePrefix(uri string) bool {
	lower := strings.ToLower(strings.TrimSpace(uri))
	for _, prefix := range cspNoisePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
