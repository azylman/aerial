package httpkit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type mockCloser struct {
	err error
}

func (m *mockCloser) Close() error {
	return m.err
}

func TestIsClientDisconnect_TableDriven(t *testing.T) {
	t.Parallel()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	reqWithCanceledCtx := httptest.NewRequest(http.MethodGet, "/", http.NoBody).WithContext(canceledCtx)
	reqNormal := httptest.NewRequest(http.MethodGet, "/", http.NoBody)

	tests := []struct {
		name     string
		req      *http.Request
		err      error
		expected bool
	}{
		{"nil error", reqNormal, nil, false},
		{"canceled request context", reqWithCanceledCtx, errors.New("arbitrary error"), true},
		{"broken pipe syscall EPIPE", reqNormal, syscall.EPIPE, true},
		{"connection reset syscall ECONNRESET", reqNormal, syscall.ECONNRESET, true},
		{"net ErrClosed", reqNormal, net.ErrClosed, true},
		{"generic unrelated error", reqNormal, errors.New("unrelated disk error"), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, IsClientDisconnect(tc.req, tc.err), "IsClientDisconnect()")
		})
	}
}

func TestWriteResponse_TableDriven(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		payload  []byte
		wantBody string
	}{
		{name: "payload written verbatim", payload: []byte("payload"), wantBody: "payload"},
		{name: "empty payload writes empty body", payload: []byte{}, wantBody: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			rec := httptest.NewRecorder()

			WriteResponse(rec, req, "test-svc", tc.payload)
			assert.Equal(t, http.StatusOK, rec.Code, "WriteResponse code")
			assert.Equal(t, tc.wantBody, rec.Body.String(), "WriteResponse body")
		})
	}
}

func TestWriteJSON_TableDriven(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		status         int
		data           any
		existingCT     string
		wantStatus     int
		wantBodySubstr string
	}{
		{
			name: "valid map with default content-type", status: http.StatusOK, data: map[string]string{"foo": "bar"}, wantStatus: http.StatusOK,
			wantBodySubstr: `{"foo":"bar"}`,
		},
		{
			name: "valid map with custom content-type preserved", status: http.StatusCreated, data: map[string]int{"count": 42},
			existingCT: "application/vnd.api+json", wantStatus: http.StatusCreated, wantBodySubstr: `{"count":42}`,
		},
		{
			name: "unmarshalable type returns 500 internal error", status: http.StatusOK, data: make(chan int), wantStatus: http.StatusInternalServerError,
			wantBodySubstr: "Internal error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			if tc.existingCT != "" {
				rec.Header().Set("Content-Type", tc.existingCT)
			}

			WriteJSON(rec, tc.status, tc.data)
			assert.Equal(t, tc.wantStatus, rec.Code, "WriteJSON code")
			assert.Contains(t, rec.Body.String(), tc.wantBodySubstr, "WriteJSON body")
		})
	}
}

func TestWriteErrorAndWriteJSONError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status int
		msg    string
		jsonFn bool
	}{
		{name: "WriteError writes json error body", status: http.StatusBadRequest, msg: "bad input"},
		{name: "WriteJSONError writes json error body", status: http.StatusNotFound, msg: "missing item", jsonFn: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			if tc.jsonFn {
				WriteJSONError(rec, tc.status, tc.msg)
			} else {
				WriteError(rec, tc.status, tc.msg)
			}
			assert.Equal(t, tc.status, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"error":"`+tc.msg+`"}`, rec.Body.String())
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		header   string
		minDelay time.Duration
		maxDelay time.Duration
		fallback time.Duration
		want     time.Duration
	}{
		{name: "empty uses fallback", header: "", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: time.Second},
		{name: "whitespace uses fallback", header: "   ", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: time.Second},
		{name: "int seconds", header: "7", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 7 * time.Second},
		{name: "float seconds", header: "0.25", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 250 * time.Millisecond},
		{name: "below min clamped", header: "0.01", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 100 * time.Millisecond},
		{name: "negative clamped to min", header: "-5", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 100 * time.Millisecond},
		{name: "above max clamped", header: "9999", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 5 * time.Minute},
		{name: "huge float with zero max caps at max int64 duration", header: "1e30", minDelay: time.Second, maxDelay: 0, fallback: time.Second, want: time.Duration(1<<63 - 1)},
		{name: "nan falls back", header: "NaN", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: time.Second},
		{name: "inf falls back", header: "+Inf", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: time.Second},
		{name: "http date within bounds", header: now.Add(5 * time.Second).UTC().Format(http.TimeFormat), minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 5 * time.Second},
		{name: "http date in past clamped to min", header: now.Add(-10 * time.Second).UTC().Format(http.TimeFormat), minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 100 * time.Millisecond},
		{name: "http date beyond max clamped to max", header: now.Add(10 * time.Minute).UTC().Format(http.TimeFormat), minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: 5 * time.Minute},
		{name: "invalid header uses fallback", header: "not-a-date", minDelay: 100 * time.Millisecond, maxDelay: 5 * time.Minute, fallback: time.Second, want: time.Second},
		{name: "unbounded max ignores upper clamp for int seconds", header: "600", minDelay: time.Second, maxDelay: 0, fallback: time.Second, want: 10 * time.Minute},
		{name: "unbounded max ignores upper clamp for http date", header: now.Add(10 * time.Minute).UTC().Format(http.TimeFormat), minDelay: time.Second, maxDelay: 0, fallback: time.Second, want: 10 * time.Minute},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ParseRetryAfter(tc.header, now, tc.minDelay, tc.maxDelay, tc.fallback)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCloseWarn_TableDriven(t *testing.T) {
	// Not t.Parallel(): CloseWarn logs through the standard logger, which this test redirects.
	var logBuf bytes.Buffer
	origOut, origFlags := log.Writer(), log.Flags()
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	})

	tests := []struct {
		name    string
		closer  io.Closer
		wantLog string
	}{
		{"nil closer", nil, ""},
		{"closer without error", &mockCloser{err: nil}, ""},
		{"closer with error", &mockCloser{err: errors.New("close failure")}, "Warning closing test-resource: close failure\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logBuf.Reset()
			CloseWarn(tc.closer, "test-resource")
			assert.Equal(t, tc.wantLog, logBuf.String(), "CloseWarn log")
		})
	}
}

func TestSetupHealthMux(t *testing.T) {
	// Not t.Parallel() on the flush cases: they mutate WriteCountersDirFn/WriteMetaDirFn.
	origCounters := WriteCountersDirFn
	origMeta := WriteMetaDirFn
	t.Cleanup(func() {
		WriteCountersDirFn = origCounters
		WriteMetaDirFn = origMeta
	})
	WriteMetaDirFn = func(string) error { return nil }
	WriteCountersDirFn = func(string) error { return nil }

	stubMetrics := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("stub-metrics")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})

	tests := []struct {
		name        string
		metrics     http.Handler
		method      string
		path        string
		wantStatus  int
		wantBody    string
		wantBodySub string
		wantCT      string
	}{
		{name: "GET /health returns ok JSON", metrics: stubMetrics, method: http.MethodGet, path: "/health", wantStatus: http.StatusOK, wantBody: `{"status":"ok"}`},
		{name: "GET /healthz returns ok JSON", metrics: stubMetrics, method: http.MethodGet, path: "/healthz", wantStatus: http.StatusOK, wantBody: `{"status":"ok"}`},
		{
			name: "GET /metrics served when handler non-nil", metrics: stubMetrics, method: http.MethodGet, path: "/metrics", wantStatus: http.StatusOK,
			wantBodySub: "stub-metrics",
		},
		{name: "GET /metrics missing when handler nil", method: http.MethodGet, path: "/metrics", wantStatus: http.StatusNotFound},
		{
			name: "POST /debug/coverage/flush streams tar", metrics: stubMetrics, method: http.MethodPost, path: "/debug/coverage/flush", wantStatus: http.StatusOK,
			wantCT: "application/x-tar",
		},
		{name: "unknown route returns 404", metrics: stubMetrics, method: http.MethodGet, path: "/nope", wantStatus: http.StatusNotFound},
		{name: "POST /health is not registered", metrics: stubMetrics, method: http.MethodPost, path: "/health", wantStatus: http.StatusMethodNotAllowed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := SetupHealthMux("test-svc", tc.metrics)
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code, "SetupHealthMux %s %s status", tc.method, tc.path)
			if tc.wantBody != "" {
				assert.Equal(t, tc.wantBody, strings.TrimSpace(rec.Body.String()), "SetupHealthMux %s %s body", tc.method, tc.path)
			}
			assert.Contains(t, rec.Body.String(), tc.wantBodySub, "SetupHealthMux %s %s body", tc.method, tc.path)
			if tc.wantCT != "" {
				assert.Equal(t, tc.wantCT, rec.Header().Get("Content-Type"), "SetupHealthMux %s %s Content-Type", tc.method, tc.path)
			}
		})
	}
}
