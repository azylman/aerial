package restatekit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/restateingresstest"
)

func init() {
	otel.SetTextMapPropagator(propagation.TraceContext{})
}

type errBody struct{}

func (errBody) Read([]byte) (int, error) { return 0, errors.New("simulated read failure") }

func (errBody) Close() error { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var (
	failReadClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: errBody{}, Header: make(http.Header)}, nil
	})}
	failDoClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})}
)

const ingressURL = "<ingress>"

func TestRegisterDeployment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		ctx          context.Context
		client       *http.Client
		useNilClient bool
		adminURL     string
		advertiseURL string
		status       int
		respBody     string
		wantErr      string
		wantTraceID  string
	}{
		{name: "empty admin url no-op", adminURL: "", advertiseURL: "http://svc:9080"},
		{name: "empty advertise url no-op", adminURL: ingressURL, advertiseURL: ""},
		{name: "success", adminURL: ingressURL, advertiseURL: "http://svc:9080", status: 200, respBody: `{"id":"dep-1"}`},
		{name: "nil client uses default", useNilClient: true, adminURL: ingressURL, advertiseURL: "http://svc:9080", status: 200, respBody: `{"id":"dep-1"}`},
		{
			name: "active span injects traceparent header",
			ctx: trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
				TraceID:    trace.TraceID{0x4b, 0xf9, 0x2f, 0x35, 0x77, 0xb3, 0x4d, 0xa6, 0xa3, 0xce, 0x92, 0x9d, 0x0e, 0x0e, 0x47, 0x36},
				SpanID:     trace.SpanID{0x00, 0xf0, 0x67, 0xaa, 0x0b, 0xa9, 0x02, 0xb7},
				TraceFlags: trace.FlagsSampled,
			})),
			adminURL:     ingressURL,
			advertiseURL: "http://svc:9080",
			status:       200,
			respBody:     `{"id":"dep-1"}`,
			wantTraceID:  "4bf92f3577b34da6a3ce929d0e0e4736",
		},
		{name: "admin error returns HTTP status and message", adminURL: ingressURL, advertiseURL: "http://svc:9080", status: 409, respBody: `{"message":"already exists"}`, wantErr: "restate admin /deployments returned 409: already exists"},
		{name: "admin error returns error field fallback", adminURL: ingressURL, advertiseURL: "http://svc:9080", status: 400, respBody: `{"error":"invalid uri"}`, wantErr: "restate admin /deployments returned 400: invalid uri"},
		{name: "admin error fallback to raw body", adminURL: ingressURL, advertiseURL: "http://svc:9080", status: 502, respBody: "bad gateway", wantErr: "restate admin /deployments returned 502: bad gateway"},
		{name: "admin error with empty body", adminURL: ingressURL, advertiseURL: "http://svc:9080", status: 500, respBody: "", wantErr: "restate admin /deployments returned 500"},
		{name: "bad admin url wraps error", adminURL: "http://bad host", advertiseURL: "http://svc:9080", wantErr: `register restate deployment: parse "http://bad host/deployments": invalid character " " in host name`},
		{name: "transport failure wraps error", client: failDoClient, adminURL: "http://restate.invalid", advertiseURL: "http://svc:9080", wantErr: "register restate deployment: Post \"http://restate.invalid/deployments\": connection refused"},
		{name: "read failure wraps error", client: failReadClient, adminURL: "http://restate.invalid", advertiseURL: "http://svc:9080", wantErr: "register restate deployment: simulated read failure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress := restateingresstest.New(t)
			ingress.Routes = map[string]restateingresstest.Response{"/deployments": {Status: tc.status, Body: tc.respBody}}
			adminURL := tc.adminURL
			if adminURL == ingressURL {
				adminURL = ingress.URL()
			}
			client := tc.client
			if client == nil && !tc.useNilClient {
				client = ingress.Client()
			}
			callCtx := tc.ctx
			if callCtx == nil {
				callCtx = context.Background()
			}
			err := RegisterDeployment(callCtx, client, adminURL, tc.advertiseURL)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("RegisterDeployment() err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("RegisterDeployment() unexpected err = %v", err)
			}
			assertTraceHeader(t, ingress.Calls(), tc.wantTraceID)
		})
	}
}

func assertTraceHeader(t *testing.T, calls []restateingresstest.Call, wantTraceID string) {
	t.Helper()
	if wantTraceID == "" {
		return
	}
	if len(calls) != 1 {
		t.Fatalf("ingress calls = %d, want 1", len(calls))
	}
	tp := calls[0].Header.Get("Traceparent")
	if !strings.Contains(tp, wantTraceID) {
		t.Errorf("Traceparent = %q, want trace ID %q", tp, wantTraceID)
	}
}

func TestRegisterDeploymentWithRetry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		adminURL       string
		advertiseURL   string
		failuresBefore int // -1 means always fail and cancel ctx on 2nd error callback
		initialBackoff time.Duration
		maxBackoff     time.Duration
		attemptTimeout time.Duration
		wantErr        error
		wantAttempts   int32
		wantErrCount   int32
	}{
		{
			name:         "blank admin url no-op",
			adminURL:     "   ",
			advertiseURL: "http://svc:9080",
			wantAttempts: 0,
		},
		{
			name:         "blank advertise url no-op",
			adminURL:     ingressURL,
			advertiseURL: "",
			wantAttempts: 0,
		},
		{
			name:           "immediate success with default options",
			adminURL:       ingressURL,
			advertiseURL:   "http://svc:9080",
			failuresBefore: 0,
			wantAttempts:   1,
		},
		{
			name:           "transient failures retry until success",
			adminURL:       ingressURL,
			advertiseURL:   "http://svc:9080",
			failuresBefore: 2,
			initialBackoff: time.Millisecond,
			maxBackoff:     2 * time.Millisecond,
			attemptTimeout: time.Second,
			wantAttempts:   3,
			wantErrCount:   2,
		},
		{
			name:           "context cancelled during backoff",
			adminURL:       ingressURL,
			advertiseURL:   "http://svc:9080",
			failuresBefore: -1,
			initialBackoff: 50 * time.Millisecond,
			maxBackoff:     100 * time.Millisecond,
			attemptTimeout: time.Second,
			wantErr:        context.Canceled,
			wantAttempts:   1,
			wantErrCount:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := attempts.Add(1)
				if tc.failuresBefore >= 0 && int(n) > tc.failuresBefore {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"id":"dep-1"}`))
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"message":"unavailable"}`))
			}))
			defer srv.Close()

			adminURL := tc.adminURL
			if adminURL == ingressURL {
				adminURL = srv.URL
			}

			var errCount atomic.Int32
			err := RegisterDeploymentWithRetry(ctx, srv.Client(), adminURL, tc.advertiseURL, RegisterRetryOptions{
				InitialBackoff: tc.initialBackoff,
				MaxBackoff:     tc.maxBackoff,
				AttemptTimeout: tc.attemptTimeout,
				OnError: func(_ error, _ time.Duration) {
					errCount.Add(1)
					if tc.failuresBefore < 0 {
						cancel()
					}
				},
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("RegisterDeploymentWithRetry() err = %v, want %v", err, tc.wantErr)
			}
			if got := attempts.Load(); got != tc.wantAttempts {
				t.Errorf("attempts = %d, want %d", got, tc.wantAttempts)
			}
			if got := errCount.Load(); got != tc.wantErrCount {
				t.Errorf("OnError calls = %d, want %d", got, tc.wantErrCount)
			}
		})
	}
}

func TestStartServer(t *testing.T) {
	t.Parallel()
	type row struct {
		name    string
		addr    string
		wantErr bool
	}
	tc := func(name, addr string, wantErr bool) row {
		return row{name: name, addr: addr, wantErr: wantErr}
	}
	tests := []row{
		tc("valid with port only without colon", "0", false),
		tc("listen failure on invalid address", "127.0.0.1:99999999", true),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ln, srv, errChan, err := StartServer(ctx, tt.addr, handler)
			if tt.wantErr {
				if err == nil {
					t.Fatal("StartServer() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("StartServer() err = %v", err)
			}
			defer ln.Close()
			if srv == nil {
				t.Fatal("StartServer() srv is nil")
			}
			cancel()
			<-errChan
		})
	}
}
