package restatekit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			fakeIngress := restateingresstest.New(t)
			fakeIngress.Routes = map[string]restateingresstest.Response{"/deployments": {Status: tc.status, Body: tc.respBody}}
			adminURL := tc.adminURL
			if adminURL == ingressURL {
				adminURL = fakeIngress.URL()
			}
			client := tc.client
			if client == nil && !tc.useNilClient {
				client = fakeIngress.Client()
			}
			callCtx := tc.ctx
			if callCtx == nil {
				callCtx = context.Background()
			}
			err := RegisterDeployment(callCtx, client, adminURL, tc.advertiseURL)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assertTraceHeader(t, fakeIngress.Calls(), tc.wantTraceID)
		})
	}
}

func assertTraceHeader(t *testing.T, calls []restateingresstest.Call, wantTraceID string) {
	t.Helper()
	if wantTraceID == "" {
		return
	}
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0].Header.Get("Traceparent"), wantTraceID)
}

func TestRegisterDeploymentWithRetry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		failuresBefore int // -1 means always fail and cancel ctx on first error callback
		initialBackoff time.Duration
		maxBackoff     time.Duration
		wantErr        error
		wantAttempts   int32
		wantBackoffs   []time.Duration
	}{
		{
			name:           "immediate success with default options",
			failuresBefore: 0,
			wantAttempts:   1,
		},
		{
			name:           "transient failures retry with capped doubling backoff",
			failuresBefore: 3,
			initialBackoff: time.Millisecond,
			maxBackoff:     2 * time.Millisecond,
			wantAttempts:   4,
			wantBackoffs:   []time.Duration{time.Millisecond, 2 * time.Millisecond, 2 * time.Millisecond},
		},
		{
			name:           "context cancelled during backoff",
			failuresBefore: -1,
			initialBackoff: 50 * time.Millisecond,
			maxBackoff:     100 * time.Millisecond,
			wantErr:        context.Canceled,
			wantAttempts:   1,
			wantBackoffs:   []time.Duration{50 * time.Millisecond},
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

			var gotBackoffs []time.Duration
			err := RegisterDeploymentWithRetry(ctx, srv.Client(), srv.URL, "http://svc:9080", RegisterRetryOptions{
				InitialBackoff: tc.initialBackoff,
				MaxBackoff:     tc.maxBackoff,
				OnError: func(cbErr error, nextBackoff time.Duration) {
					assert.ErrorContains(t, cbErr, "unavailable")
					gotBackoffs = append(gotBackoffs, nextBackoff)
					if tc.failuresBefore < 0 {
						cancel()
					}
				},
			})
			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, tc.wantAttempts, attempts.Load())
			assert.Equal(t, tc.wantBackoffs, gotBackoffs)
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
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			defer ln.Close()
			require.NotNil(t, srv)
			cancel()
			<-errChan
		})
	}
}

func TestRequestOpts(t *testing.T) {
	t.Parallel()
	assert.Nil(t, RequestOpts(""))
	assert.Nil(t, RequestOpts("   "))
	assert.Len(t, RequestOpts("key-1"), 1)
}

func TestCallObject(t *testing.T) {
	t.Parallel()
	type payload struct {
		Value string `json:"value"`
	}

	_, err := CallObject[payload, payload](t.Context(), nil, "Svc", "k", "Handle", "", payload{})
	require.ErrorContains(t, err, "restate ingress client is nil")

	var gotPath, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotKey = r.Header.Get("Idempotency-Key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":"ok"}`))
	}))
	t.Cleanup(srv.Close)

	ic := ingress.NewClient(srv.URL, ingress.WithHttpClient(srv.Client()))
	resp, err := CallObject[payload, payload](t.Context(), ic, "MySvc", "a/b#c", "Run", " idem-1 ", payload{Value: "hi"})
	require.NoError(t, err)
	assert.Equal(t, payload{Value: "ok"}, resp)
	assert.Equal(t, "/MySvc/a%2Fb%23c/Run", gotPath)
	assert.Equal(t, "idem-1", gotKey)
}

func TestSendObject(t *testing.T) {
	t.Parallel()
	type payload struct {
		Value string `json:"value"`
	}

	_, err := SendObject(t.Context(), nil, "Svc", "k", "Handle", "", payload{})
	require.ErrorContains(t, err, "restate ingress client is nil")

	var gotPath, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotKey = r.Header.Get("Idempotency-Key")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"inv-1","status":"Accepted"}`))
	}))
	t.Cleanup(srv.Close)

	ic := ingress.NewClient(srv.URL, ingress.WithHttpClient(srv.Client()))
	res, err := SendObject(t.Context(), ic, "MySvc", "a/b#c", "Handle", " send-1 ", payload{Value: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "inv-1", res.Id())
	assert.Equal(t, "/MySvc/a%2Fb%23c/Handle/send", gotPath)
	assert.Equal(t, "send-1", gotKey)

	_, err = SendObject(t.Context(), ic, "MySvc", "k2", "Handle", "   ", payload{Value: "hi"})
	require.NoError(t, err)
	assert.Empty(t, gotKey)
}

func TestClassifyStoreError(t *testing.T) {
	t.Parallel()
	errNotFound := errors.New("row missing")
	existingTerm := restate.ToTerminalError(errors.New("already terminal"), restate.WithErrorCode(http.StatusConflict))

	tests := []struct {
		name     string
		err      error
		opts     []StoreErrorOption
		wantCode restate.Code
		wantSame bool
	}{
		{name: "nil returns nil", err: nil},
		{name: "existing terminal error preserved", err: existingTerm, wantCode: http.StatusConflict, wantSame: true},
		{name: "not found sentinel maps to 404", err: errNotFound, opts: []StoreErrorOption{WithNotFoundErrors(errNotFound)}, wantCode: http.StatusNotFound},
		{name: "nil option and nil target ignored", err: errors.New("transient"), opts: []StoreErrorOption{nil, WithNotFoundErrors(nil)}},
		{name: "undefined_column 42703 stays retryable", err: &pgconn.PgError{Code: "42703"}},
		{name: "undefined_table 42P01 stays retryable", err: &pgconn.PgError{Code: "42P01"}},
		{name: "lowercase 42p01 stays retryable", err: &pgconn.PgError{Code: "42p01"}},
		{name: "syntax error 42601 is terminal default 400", err: &pgconn.PgError{Code: "42601"}, wantCode: http.StatusBadRequest},
		{name: "unique violation 23505 respects custom terminal code", err: &pgconn.PgError{Code: "23505"}, opts: []StoreErrorOption{WithTerminalCode(http.StatusInternalServerError)}, wantCode: http.StatusInternalServerError},
		{name: "data exception 22P02 is terminal", err: &pgconn.PgError{Code: "22P02"}, wantCode: http.StatusBadRequest},
		{name: "feature not supported 0A000 is terminal", err: &pgconn.PgError{Code: "0A000"}, wantCode: http.StatusBadRequest},
		{name: "deadlock 40P01 stays retryable", err: &pgconn.PgError{Code: "40P01"}},
		{name: "connection failure 08006 stays retryable", err: &pgconn.PgError{Code: "08006"}},
		{name: "short sqlstate stays retryable", err: &pgconn.PgError{Code: "4"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ClassifyStoreError(tc.err, tc.opts...)
			if tc.err == nil {
				assert.NoError(t, got)
				return
			}
			if tc.wantCode == 0 {
				assert.False(t, restate.IsTerminalError(got), "expected retryable error, got %v", got)
				assert.Equal(t, tc.err, got)
				return
			}
			term := restate.AsTerminalError(got)
			require.NotNil(t, term, "expected terminal error, got %v", got)
			assert.Equal(t, tc.wantCode, term.Code())
			if tc.wantSame {
				assert.Equal(t, tc.err, got)
			}
		})
	}
}

func TestWithStoreTimeout(t *testing.T) {
	t.Parallel()

	val, err := WithStoreTimeout(t.Context(), 0, func(ctx context.Context) (string, error) {
		_, ok := ctx.Deadline()
		assert.True(t, ok, "default timeout should attach deadline")
		return "ok", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", val)

	_, err = WithStoreTimeout(t.Context(), time.Second, func(context.Context) (string, error) {
		return "", &pgconn.PgError{Code: "23505"}
	}, WithTerminalCode(http.StatusInternalServerError))
	term := restate.AsTerminalError(err)
	require.NotNil(t, term)
	assert.Equal(t, restate.Code(http.StatusInternalServerError), term.Code())

	_, err = WithStoreTimeout(t.Context(), time.Second, func(context.Context) (string, error) {
		return "", &pgconn.PgError{Code: "42703"}
	})
	assert.False(t, restate.IsTerminalError(err))
}
