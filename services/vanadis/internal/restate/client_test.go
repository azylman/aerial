package restate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	restatesdk "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/services/vanadis/internal/config"
	"github.com/azylman/aerial/services/vanadis/internal/model"
)

type mapErrorCase struct {
	name       string
	statusCode int
	msg        string
	wantErrIs  error
	wantSubstr string
}

func TestMapRestateError(t *testing.T) {
	t.Parallel()
	tests := []mapErrorCase{
		{name: "bad request keeps message", statusCode: http.StatusBadRequest, msg: "repo is required to attach PR to action chunk", wantErrIs: model.ErrInvalidBuildInput, wantSubstr: "repo is required to attach PR to action chunk"},
		{name: "bad request blank message defaults to status text", statusCode: http.StatusBadRequest, msg: "   ", wantErrIs: model.ErrInvalidBuildInput, wantSubstr: "Bad Request"},
		{name: "not found chunk maps to chunk not found", statusCode: http.StatusNotFound, msg: "chunk-123 not found in build", wantErrIs: model.ErrChunkNotFound, wantSubstr: "chunk-123 not found in build"},
		{name: "not found build maps to build not found", statusCode: http.StatusNotFound, msg: "build-abc not found", wantErrIs: model.ErrBuildNotFound, wantSubstr: "build-abc not found"},
		{name: "conflict maps to build conflict", statusCode: http.StatusConflict, msg: "build cannot be mutated in current status", wantErrIs: model.ErrBuildConflict, wantSubstr: "build cannot be mutated in current status"},
		{name: "precondition failed maps to build conflict", statusCode: http.StatusPreconditionFailed, msg: "chunk cannot be steered in current status", wantErrIs: model.ErrBuildConflict, wantSubstr: "chunk cannot be steered in current status"},
		{name: "server error keeps ingress prefix", statusCode: http.StatusInternalServerError, msg: "restate execution failure", wantSubstr: "restate ingress error (500): restate execution failure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := MapRestateError(tc.statusCode, tc.msg)
			if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
				t.Errorf("errors.Is(err, %v) = false, err: %v", tc.wantErrIs, err)
			}
			if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("err %q does not contain %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}

type sampleInput struct {
	Foo string `json:"foo"`
}

type sampleOutput struct {
	Status  string `json:"status"`
	BuildID string `json:"build_id"`
}

func mockRestateProxyServerHandler(w http.ResponseWriter, r *http.Request) {
	switch r.URL.EscapedPath() {
	case "/Build/b100/Ok", "/BuildRouter/Ok":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","build_id":"b100"}`))
	case "/Build/b100/Void":
		w.WriteHeader(http.StatusOK)
	case "/Build/b100/InvalidJSON":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{invalid-json`))
	case "/Build/b100/ErrorBadRequest":
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"repo is required to attach PR to action chunk","code":400}`))
	case "/Build/b100/ErrorConflict", "/BuildRouter/ErrorConflict":
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"conflict error text","code":409}`))
	case "/Build/b100/ErrorNotFound":
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"build not found","code":404}`))
	case "/Build/b100/ErrorPlainText":
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`bad gateway`))
	case "/Build/build%2F1%23test:special/Escaped":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","build_id":"b100"}`))
	default:
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"unexpected path","code":500}`))
	}
}

type callObjectCase struct {
	name        string
	serverURL   string
	buildID     string
	handler     string
	wantDecoded bool
	wantErr     bool
	wantErrIs   error
	wantSubstr  string
}

func TestCallObject(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(mockRestateProxyServerHandler))
	t.Cleanup(ts.Close)

	tests := []callObjectCase{
		{name: "missing ingress url", buildID: "b100", handler: "Ok", wantErr: true, wantSubstr: "restate ingress URL not configured"},
		{name: "successful call with out decoded", serverURL: ts.URL, buildID: "b100", handler: "Ok", wantDecoded: true},
		{name: "special characters in buildID are path-escaped", serverURL: ts.URL, buildID: "build/1#test:special", handler: "Escaped", wantDecoded: true},
		{name: "unmarshal response error", serverURL: ts.URL, buildID: "b100", handler: "InvalidJSON", wantErr: true, wantSubstr: "call restate ingress"},
		{name: "error status with message field", serverURL: ts.URL, buildID: "b100", handler: "ErrorBadRequest", wantErr: true, wantErrIs: model.ErrInvalidBuildInput, wantSubstr: "repo is required to attach PR to action chunk"},
		{name: "error status conflict", serverURL: ts.URL, buildID: "b100", handler: "ErrorConflict", wantErr: true, wantErrIs: model.ErrBuildConflict, wantSubstr: "conflict error text"},
		{name: "error status not found", serverURL: ts.URL, buildID: "b100", handler: "ErrorNotFound", wantErr: true, wantErrIs: model.ErrBuildNotFound, wantSubstr: "build not found"},
		{name: "non-json error body stays generic transport error", serverURL: ts.URL, buildID: "b100", handler: "ErrorPlainText", wantErr: true, wantSubstr: "call restate ingress"},
		{name: "network failure", serverURL: "http://127.0.0.1:1", buildID: "b100", handler: "Ok", wantErr: true, wantSubstr: "call restate ingress"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewClient(config.RestateConfig{RestateIngressURL: tc.serverURL}, ts.Client())
			out, err := CallObject[sampleInput, sampleOutput](context.Background(), c, "Build", tc.buildID, tc.handler, sampleInput{Foo: "bar"})
			if tc.wantErr {
				checkCallErr(t, err, tc.wantErrIs, tc.wantSubstr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantDecoded && (out.Status != "success" || out.BuildID != "b100") {
				t.Errorf("unexpected decoded output: %+v", out)
			}
		})
	}
}

func TestCallObjectVoid(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(mockRestateProxyServerHandler))
	t.Cleanup(ts.Close)

	c := NewClient(config.RestateConfig{RestateIngressURL: ts.URL}, ts.Client())
	if _, err := CallObject[sampleInput, restatesdk.Void](context.Background(), c, "Build", "b100", "Void", sampleInput{Foo: "bar"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCallRouter(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(mockRestateProxyServerHandler))
	t.Cleanup(ts.Close)

	tests := []struct {
		name       string
		serverURL  string
		handler    string
		wantErr    bool
		wantErrIs  error
		wantSubstr string
	}{
		{name: "missing ingress url", handler: "Ok", wantErr: true, wantSubstr: "restate ingress URL not configured"},
		{name: "successful router call", serverURL: ts.URL, handler: "Ok"},
		{name: "conflict maps to build conflict", serverURL: ts.URL, handler: "ErrorConflict", wantErr: true, wantErrIs: model.ErrBuildConflict, wantSubstr: "conflict error text"},
		{name: "network failure", serverURL: "http://127.0.0.1:1", handler: "Ok", wantErr: true, wantSubstr: "call restate ingress"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewClient(config.RestateConfig{RestateIngressURL: tc.serverURL}, ts.Client())
			out, err := CallRouter[sampleInput, sampleOutput](context.Background(), c, tc.handler, sampleInput{Foo: "bar"})
			if tc.wantErr {
				checkCallErr(t, err, tc.wantErrIs, tc.wantSubstr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out.Status != "success" || out.BuildID != "b100" {
				t.Errorf("unexpected decoded output: %+v", out)
			}
		})
	}
}

func checkCallErr(t *testing.T, err, wantErrIs error, wantSubstr string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if wantErrIs != nil && !errors.Is(err, wantErrIs) {
		t.Errorf("errors.Is(err, %v) = false, err: %v", wantErrIs, err)
	}
	if wantSubstr != "" && !strings.Contains(err.Error(), wantSubstr) {
		t.Errorf("err %q does not contain %q", err.Error(), wantSubstr)
	}
}

type errorReadCloser struct{ err error }

func (e *errorReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (*errorReadCloser) Close() error               { return nil }

type scriptTransport struct {
	t             *testing.T
	err           error
	status        int
	body          string
	bodyErr       error
	checkDeadline bool
}

func (d scriptTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if d.checkDeadline {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			d.t.Error("upstream request must have at most thirty seconds to respond")
		}
	}
	if d.err != nil {
		return nil, d.err
	}
	var body io.ReadCloser
	if d.bodyErr != nil {
		body = &errorReadCloser{err: d.bodyErr}
	} else {
		body = io.NopCloser(strings.NewReader(d.body))
	}
	return &http.Response{StatusCode: d.status, Body: body, Header: make(http.Header)}, nil
}

type timeoutCase struct {
	name       string
	cause      error
	cancelled  bool
	wantErrIs  error
	wantSubstr string
}

func TestCallObjectTimeout(t *testing.T) {
	t.Parallel()
	tests := []timeoutCase{
		{name: "deadline exceeded maps to timeout", cause: context.DeadlineExceeded, wantErrIs: ErrRestateTimeout, wantSubstr: "acceptance unknown"},
		{name: "parent cancellation passes through", cause: context.Canceled, cancelled: true, wantSubstr: "context canceled"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewClient(config.RestateConfig{RestateIngressURL: "http://restate.invalid"}, &http.Client{Transport: scriptTransport{t: t, err: tc.cause, checkDeadline: !tc.cancelled}})
			ctx := context.Background()
			var cancel context.CancelFunc
			if tc.cancelled {
				ctx, cancel = context.WithCancel(context.Background())
				cancel()
			}
			_, err := CallObject[restatesdk.Void, restatesdk.Void](ctx, c, "Build", "example", "Create", restatesdk.Void{})
			checkCallErr(t, err, tc.wantErrIs, tc.wantSubstr)
		})
	}
}

type retryActionCase struct {
	name       string
	status     int
	body       string
	transport  string
	wantErr    bool
	wantErrIs  error
	wantSubstr string
	wantAccept bool
}

func TestCallRetryAction(t *testing.T) {
	t.Parallel()
	tests := []retryActionCase{
		{name: "missing ingress url", wantErr: true, wantSubstr: "restate ingress URL not configured"},
		{name: "bad request maps to invalid input", status: http.StatusBadRequest, body: `{"message":"retry rejected","code":400}`, wantErr: true, wantErrIs: model.ErrInvalidBuildInput},
		{name: "not found maps to build not found", status: http.StatusNotFound, body: `{"message":"not found","code":404}`, wantErr: true, wantErrIs: model.ErrBuildNotFound},
		{name: "conflict maps to build conflict", status: http.StatusConflict, body: `{"message":"conflict","code":409}`, wantErr: true, wantErrIs: model.ErrBuildConflict},
		{name: "server error keeps status", status: http.StatusInternalServerError, body: `{"message":"boom","code":500}`, wantErr: true, wantSubstr: "durable retry returned HTTP 500"},
		{name: "decode error propagates", status: http.StatusOK, body: `{invalid`, wantErr: true, wantSubstr: "durable retry request"},
		{name: "network failure wraps", transport: "down", wantErr: true, wantSubstr: "durable retry request"},
		{name: "success decodes acknowledgement", status: http.StatusOK, body: `{"build_id":"b1","chunk_id":"c1","dispatch_id":"d1","accepted":true}`, wantAccept: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runCallRetryActionCase(t, tc)
		})
	}
}

func retryActionClient(t *testing.T, tc retryActionCase, serverURL string) *Client {
	t.Helper()
	if tc.transport != "down" {
		return NewClient(config.RestateConfig{RestateIngressURL: serverURL}, nil)
	}
	return NewClient(config.RestateConfig{RestateIngressURL: serverURL}, &http.Client{Transport: scriptTransport{t: t, err: errors.New("dial down")}})
}

func runCallRetryActionCase(t *testing.T, tc retryActionCase) {
	t.Helper()
	var serverURL string
	if tc.transport == "down" {
		serverURL = "http://127.0.0.1:1"
	}
	if tc.status != 0 {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Idempotency-Key") == "" || r.Header.Get("Content-Type") != "application/json" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.URL.Path != "/Build-agent-alpha/b1/RetryActionChunk" {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		defer ts.Close()
		serverURL = ts.URL
	}
	out, err := retryActionClient(t, tc, serverURL).CallRetryAction(context.Background(), "Build-agent-alpha", "b1", buildplan.RetryActionChunkRequest{BuildID: "b1"}, "retry-action-key")
	if tc.wantErr {
		checkCallErr(t, err, tc.wantErrIs, tc.wantSubstr)
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tc.wantAccept && (!out.Accepted || out.BuildID != "b1") {
		t.Errorf("unexpected acknowledgement: %+v", out)
	}
}

type ingressURLCase struct {
	name       string
	envURL     string
	configured string
	want       string
}

// TestIngressURL pins that the client reports only its configured ingress and
// never falls back to RESTATE_INGRESS_URL, so tests cannot be routed to a live
// Restate ingress. Each row sets a hostile env value, so it is not parallel.
func TestIngressURL(t *testing.T) {
	tests := []ingressURLCase{
		{name: "empty config ignores env ingress", envURL: "http://env.example", configured: "", want: ""},
		{name: "configured url wins over env ingress", envURL: "http://env.example", configured: "http://restate.test:8080/", want: "http://restate.test:8080"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RESTATE_INGRESS_URL", tc.envURL)
			got := NewClient(config.RestateConfig{RestateIngressURL: tc.configured}, nil).IngressURL()
			if got != tc.want {
				t.Fatalf("IngressURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCallObjectKeyed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		key     string
		wantKey string
	}{
		{"sends key", "complete:d1", "complete:d1"},
		{"omits empty key", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("Idempotency-Key")
				w.WriteHeader(http.StatusOK)
			}))
			defer ts.Close()
			c := NewClient(config.RestateConfig{RestateIngressURL: ts.URL}, ts.Client())
			if _, err := CallObjectKeyed[restatesdk.Void, restatesdk.Void](context.Background(), c, "Build", "b", "CompleteChunk", tc.key, restatesdk.Void{}); err != nil {
				t.Fatal(err)
			}
			if got != tc.wantKey {
				t.Fatalf("Idempotency-Key = %q, want %q", got, tc.wantKey)
			}
		})
	}
}
