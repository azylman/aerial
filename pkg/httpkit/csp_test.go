package httpkit

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithCSPReportOnly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                   string
		policy                 string
		reportingEndpoints     string
		wantReportOnlyHeader   string
		wantReportingEndpoints string
	}{
		{
			name:                   "default policy and reporting endpoints",
			policy:                 DefaultReportOnlyCSP,
			reportingEndpoints:     DefaultReportingEndpoints,
			wantReportOnlyHeader:   DefaultReportOnlyCSP,
			wantReportingEndpoints: DefaultReportingEndpoints,
		},
		{
			name:                   "empty policy falls back to default without reporting endpoints",
			policy:                 "",
			reportingEndpoints:     "",
			wantReportOnlyHeader:   DefaultReportOnlyCSP,
			wantReportingEndpoints: "",
		},
		{
			name:                   "custom policy and reporting endpoints",
			policy:                 "default-src 'none'; report-uri /custom",
			reportingEndpoints:     `csp-endpoint="/custom"`,
			wantReportOnlyHeader:   "default-src 'none'; report-uri /custom",
			wantReportingEndpoints: `csp-endpoint="/custom"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			})
			handler := WithCSPReportOnly(next, tc.policy, tc.reportingEndpoints)

			req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "ok", rec.Body.String())
			assert.Equal(t, tc.wantReportOnlyHeader, rec.Header().Get("Content-Security-Policy-Report-Only"))
			assert.Equal(t, tc.wantReportingEndpoints, rec.Header().Get("Reporting-Endpoints"))
			assert.Empty(t, rec.Header().Get("Content-Security-Policy"))
		})
	}
}

func TestCSPReportHandler_ValidPayloads(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                   string
		contentType            string
		body                   string
		wantLogCount           int
		wantDocumentURI        string
		wantBlockedURI         string
		wantEffectiveDirective string
	}{
		{
			name:        "legacy csp-report payload logged",
			contentType: "application/csp-report",
			body: `{
				"csp-report": {
					"document-uri": "https://console.aerial.lan/",
					"blocked-uri": "https://cdn.example.com/app.js",
					"violated-directive": "script-src",
					"effective-directive": "script-src",
					"disposition": "report",
					"source-file": "https://console.aerial.lan/index.html",
					"line-number": 12,
					"column-number": 4,
					"status-code": 200
				}
			}`,
			wantLogCount:           1,
			wantDocumentURI:        "https://console.aerial.lan/",
			wantBlockedURI:         "https://cdn.example.com/app.js",
			wantEffectiveDirective: "script-src",
		},
		{
			name:        "reporting api reports+json payload logged",
			contentType: "application/reports+json; charset=utf-8",
			body: `[
				{
					"type": "deprecation",
					"url": "https://console.aerial.lan/",
					"body": {}
				},
				{
					"type": "csp-violation",
					"url": "https://console.aerial.lan/settings",
					"body": {
						"documentURL": "",
						"blockedURL": "https://fonts.example.com/font.woff2",
						"effectiveDirective": "font-src",
						"disposition": "report",
						"sourceFile": "https://console.aerial.lan/app.css",
						"lineNumber": 8,
						"columnNumber": 2,
						"statusCode": 200
					}
				}
			]`,
			wantLogCount:           1,
			wantDocumentURI:        "https://console.aerial.lan/settings",
			wantBlockedURI:         "https://fonts.example.com/font.woff2",
			wantEffectiveDirective: "font-src",
		},
		{
			name:                   "application/json legacy payload accepted",
			contentType:            "application/json",
			body:                   `{"csp-report":{"document-uri":"https://wizard.aerial.lan/","blocked-uri":"inline","effective-directive":"style-src","disposition":"report"}}`,
			wantLogCount:           1,
			wantDocumentURI:        "https://wizard.aerial.lan/",
			wantBlockedURI:         "inline",
			wantEffectiveDirective: "style-src",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var logBuf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
			handler := CSPReportHandler(logger)

			req := httptest.NewRequest(http.MethodPost, "/_csp-report", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("User-Agent", "Mozilla/5.0 Test")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusNoContent, rec.Code)

			lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
			require.Len(t, lines, tc.wantLogCount)

			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
			assert.Equal(t, "WARN", entry["level"])
			assert.Equal(t, "csp_violation", entry["msg"])
			assert.Equal(t, tc.wantDocumentURI, entry["document_uri"])
			assert.Equal(t, tc.wantBlockedURI, entry["blocked_uri"])
			assert.Equal(t, tc.wantEffectiveDirective, entry["effective_directive"])
			assert.Equal(t, "Mozilla/5.0 Test", entry["user_agent"])
		})
	}
}

func TestCSPReportHandler_NoiseFiltering(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		contentType string
		body        string
	}{
		{
			name:        "chrome-extension blocked-uri dropped",
			contentType: "application/csp-report",
			body:        `{"csp-report":{"document-uri":"https://console.aerial.lan/","blocked-uri":"chrome-extension://abcdef/inject.js"}}`,
		},
		{
			name:        "moz-extension source-file dropped",
			contentType: "application/csp-report",
			body:        `{"csp-report":{"document-uri":"https://console.aerial.lan/","blocked-uri":"inline","source-file":"moz-extension://1234/content.js"}}`,
		},
		{
			name:        "safari-extension blockedURL dropped",
			contentType: "application/reports+json",
			body:        `[{"type":"csp-violation","body":{"documentURL":"https://console.aerial.lan/","blockedURL":"safari-extension://ext/script.js"}}]`,
		},
		{
			name:        "safari-web-extension sourceFile dropped",
			contentType: "application/reports+json",
			body:        `[{"type":"csp-violation","body":{"documentURL":"https://console.aerial.lan/","blockedURL":"inline","sourceFile":"safari-web-extension://ext/app.js"}}]`,
		},
		{
			name:        "about:blank blocked-uri dropped",
			contentType: "application/csp-report",
			body:        `{"csp-report":{"document-uri":"https://console.aerial.lan/","blocked-uri":"about:blank"}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var logBuf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
			handler := CSPReportHandler(logger)

			req := httptest.NewRequest(http.MethodPost, "/_csp-report", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusNoContent, rec.Code)
			assert.Empty(t, strings.TrimSpace(logBuf.String()))
		})
	}
}

func TestCSPReportHandler_Errors(t *testing.T) {
	t.Parallel()

	oversized := `{"csp-report":{"blocked-uri":"` + strings.Repeat("a", maxCSPReportBytes+1) + `"}}`

	tests := []struct {
		name        string
		method      string
		contentType string
		body        string
		wantStatus  int
		wantAllow   string
	}{
		{
			name:       "GET returns 405 Method Not Allowed",
			method:     http.MethodGet,
			wantStatus: http.StatusMethodNotAllowed,
			wantAllow:  http.MethodPost,
		},
		{
			name:        "missing content-type returns 415",
			method:      http.MethodPost,
			contentType: "",
			body:        `{"csp-report":{}}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "invalid content-type returns 415",
			method:      http.MethodPost,
			contentType: "text/plain",
			body:        `{"csp-report":{}}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "malformed content-type header returns 415",
			method:      http.MethodPost,
			contentType: "application/json; invalid==",
			body:        `{"csp-report":{}}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "oversized payload returns 413",
			method:      http.MethodPost,
			contentType: "application/csp-report",
			body:        oversized,
			wantStatus:  http.StatusRequestEntityTooLarge,
		},
		{
			name:        "empty body returns 400",
			method:      http.MethodPost,
			contentType: "application/csp-report",
			body:        "   ",
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed JSON object returns 400",
			method:      http.MethodPost,
			contentType: "application/csp-report",
			body:        `{"csp-report":`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "missing csp-report field returns 400",
			method:      http.MethodPost,
			contentType: "application/json",
			body:        `{"other":"value"}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed JSON array returns 400",
			method:      http.MethodPost,
			contentType: "application/reports+json",
			body:        `[{"type":"csp-violation"`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "non-object non-array JSON returns 400",
			method:      http.MethodPost,
			contentType: "application/json",
			body:        `"just-a-string"`,
			wantStatus:  http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler := CSPReportHandler(nil)

			req := httptest.NewRequest(tc.method, "/_csp-report", strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantAllow != "" {
				assert.Equal(t, tc.wantAllow, rec.Header().Get("Allow"))
			}
		})
	}
}
