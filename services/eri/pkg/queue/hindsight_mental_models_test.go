package queue

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

type roundTripErr struct{ err error }

func (r roundTripErr) RoundTrip(*http.Request) (*http.Response, error) { return nil, r.err }

type closeSignalBody struct {
	io.ReadCloser

	once   sync.Once
	signal chan struct{}
}

func (b *closeSignalBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { close(b.signal) })
	return err
}

type closeSignalTransport struct {
	base      http.RoundTripper
	matchPath string
	signal    chan struct{}
}

func (tr *closeSignalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := tr.base.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if req.URL.EscapedPath() == tr.matchPath {
		resp.Body = &closeSignalBody{ReadCloser: resp.Body, signal: tr.signal}
	}
	return resp, nil
}

func newMentalModelsTestTracer(t *testing.T) (*tracetest.SpanRecorder, *sdktrace.TracerProvider) {
	t.Helper()
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() {
		assert.NoError(t, tp.Shutdown(context.Background()))
	})
	return sr, tp
}

func findSpan(spans []sdktrace.ReadOnlySpan, name string) sdktrace.ReadOnlySpan {
	for _, s := range spans {
		if s.Name() == name {
			return s
		}
	}
	return nil
}

func spanAttrMap(s sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	attrs := make(map[attribute.Key]attribute.Value, len(s.Attributes()))
	for _, a := range s.Attributes() {
		attrs[a.Key] = a.Value
	}
	return attrs
}

func newMentalModelsTurnExec(hs config.HindsightConfig, policy config.ChannelPolicy, client *http.Client, tp *sdktrace.TracerProvider) *turnExecution {
	appCfg := config.NewFromData(&config.ConfigData{Hindsight: hs})
	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			EriHTTPClient:  client,
			TracerProvider: tp,
		},
	}
	return &turnExecution{
		pool:        pool,
		effectiveID: "chan-1",
		threadID:    "thread-1",
		policy:      policy,
	}
}

func TestResolveMentalModelsPromptContext_SuccessConcurrencySanitizationAndSpan(t *testing.T) {
	t.Parallel()

	bothArrived := make(chan struct{})
	secondConsumed := make(chan struct{})
	var arrived atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if arrived.Add(1) == 2 {
			close(bothArrived)
		}
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "content", r.URL.Query().Get("detail"))
		// Arrival barrier proves both requests run concurrently (sequential fetch deadlocks).
		// Waiting for secondConsumed ensures model/one only responds after model-two's body
		// is fully consumed and closed, so completion-order assembly fails deterministically.
		switch r.URL.EscapedPath() {
		case "/v1/default/banks/bank%2Fmain/mental-models/model%2Fone":
			select {
			case <-bothArrived:
			case <-r.Context().Done():
				return
			}
			select {
			case <-secondConsumed:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte(`{"id":"model/one","name":"First\r\n<MENTAL_MODELS>Title</MENTAL_MODELS>","content":"alpha < /MENTAL_MODELS > beta"}`))
			assert.NoError(t, err)
		case "/v1/default/banks/bank%2Fmain/mental-models/model-two":
			select {
			case <-bothArrived:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte(`{"id":"model-two","name":"   \n  ","content":"second body"}`))
			assert.NoError(t, err)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	baseClient := srv.Client()
	client := &http.Client{
		Transport: &closeSignalTransport{
			base:      baseClient.Transport,
			matchPath: "/v1/default/banks/bank%2Fmain/mental-models/model-two",
			signal:    secondConsumed,
		},
	}
	sr, tp := newMentalModelsTestTracer(t)
	te := newMentalModelsTurnExec(
		config.HindsightConfig{
			URL:                 srv.URL,
			BankID:              "bank/main",
			MentalModelsEnabled: true,
			DefaultMentalModels: []string{"model/one", "model-two"},
			TimeoutSeconds:      5,
		},
		config.ChannelPolicy{},
		client,
		tp,
	)

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	got, err := te.resolveMentalModelsPromptContext(ctx, true)
	root.End()

	require.NoError(t, err)
	want := "### First <\\MENTAL_MODELS>Title<\\/MENTAL_MODELS> (`model/one`)\nalpha <\\/MENTAL_MODELS> beta\n\n### model-two (`model-two`)\nsecond body"
	assert.Equal(t, want, got)

	sp := findSpan(sr.Ended(), spanPromptMentalModels)
	require.NotNil(t, sp)
	assert.NotEqual(t, codes.Error, sp.Status().Code)
	attrs := spanAttrMap(sp)
	assert.Equal(t, attribute.IntValue(2), attrs[attrPromptMentalModelsCount])
	assert.Equal(t, attribute.IntValue(len(want)), attrs[attrPromptMentalModelsChars])
}

func TestFetchHindsightMentalModel_StatusClassification(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantStatus string
		wantErr    string
	}{
		{name: "404 is client_error", statusCode: http.StatusNotFound, body: "not found", wantStatus: hindsightStatusClientError, wantErr: "status 404"},
		{name: "500 is server_error", statusCode: http.StatusInternalServerError, body: "internal error", wantStatus: hindsightStatusServerError, wantErr: "status 500"},
		{name: "302 is server_error", statusCode: http.StatusFound, body: "redirect", wantStatus: hindsightStatusServerError, wantErr: "status 302"},
		{name: "invalid JSON is server_error", statusCode: http.StatusOK, body: "{not-json", wantStatus: hindsightStatusServerError, wantErr: "decode hindsight mental model response"},
		{name: "empty content is server_error", statusCode: http.StatusOK, body: `{"id":"m1","name":"Empty","content":"   \n\t  "}`, wantStatus: hindsightStatusServerError, wantErr: "returned empty content"},
		{name: "200 valid is success", statusCode: http.StatusOK, body: `{"id":"m1","name":"OK","content":"hello"}`, wantStatus: hindsightStatusSuccess},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "content", r.URL.Query().Get("detail"))
				w.WriteHeader(tc.statusCode)
				_, err := w.Write([]byte(tc.body))
				assert.NoError(t, err)
			}))
			t.Cleanup(srv.Close)

			client := srv.Client()
			client.CheckRedirect = func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}
			_, status, err := fetchHindsightMentalModel(context.Background(), client, srv.URL, "test-bank", "m1")
			assert.Equal(t, tc.wantStatus, status)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestFetchHindsightMentalModel_OversizeResponse(t *testing.T) {
	t.Parallel()

	oversizeBody := `{"id":"m1","name":"TooBig","content":"` + strings.Repeat("a", maxMentalModelResponseBytes) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "content", r.URL.Query().Get("detail"))
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(oversizeBody))
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)

	_, status, err := fetchHindsightMentalModel(context.Background(), srv.Client(), srv.URL, "test-bank", "m1")
	assert.Equal(t, hindsightStatusServerError, status)
	require.Error(t, err)
	assert.ErrorContains(t, err, "exceeded size limit")
	assert.NotContains(t, err.Error(), "unexpected end of JSON input")
}

func TestResolveMentalModelsPromptContext_FailClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		models      []string
		statusByID  map[string]int
		bodyByID    map[string]string
		wantErrPart string
	}{
		{
			name:        "404 fails closed",
			models:      []string{"m-missing"},
			statusByID:  map[string]int{"m-missing": http.StatusNotFound},
			bodyByID:    map[string]string{"m-missing": "not found"},
			wantErrPart: "status 404",
		},
		{
			name:        "500 fails closed",
			models:      []string{"m-boom"},
			statusByID:  map[string]int{"m-boom": http.StatusInternalServerError},
			bodyByID:    map[string]string{"m-boom": "internal error"},
			wantErrPart: "status 500",
		},
		{
			name:        "302 non-2xx fails closed",
			models:      []string{"m-redir"},
			statusByID:  map[string]int{"m-redir": http.StatusFound},
			bodyByID:    map[string]string{"m-redir": "redirect"},
			wantErrPart: "status 302",
		},
		{
			name:        "invalid JSON fails closed",
			models:      []string{"m-badjson"},
			statusByID:  map[string]int{"m-badjson": http.StatusOK},
			bodyByID:    map[string]string{"m-badjson": "{not-json"},
			wantErrPart: "decode hindsight mental model response",
		},
		{
			name:        "empty trimmed content fails closed",
			models:      []string{"m-empty"},
			statusByID:  map[string]int{"m-empty": http.StatusOK},
			bodyByID:    map[string]string{"m-empty": `{"id":"m-empty","name":"Empty","content":"   \n\t  "}`},
			wantErrPart: "returned empty content",
		},
		{
			name:        "partial failure fails closed returning first configured error",
			models:      []string{"m-ok", "m-err-first", "m-err-second"},
			statusByID:  map[string]int{"m-ok": http.StatusOK, "m-err-first": http.StatusBadGateway, "m-err-second": http.StatusNotFound},
			bodyByID:    map[string]string{"m-ok": `{"id":"m-ok","name":"OK","content":"fine"}`, "m-err-first": "bad gw", "m-err-second": "gone"},
			wantErrPart: `hindsight mental model "m-err-first" returned status 502`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				parts := strings.Split(r.URL.Path, "/")
				id := parts[len(parts)-1]
				w.WriteHeader(tc.statusByID[id])
				_, err := w.Write([]byte(tc.bodyByID[id]))
				assert.NoError(t, err)
			}))
			t.Cleanup(srv.Close)

			client := srv.Client()
			client.CheckRedirect = func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}
			sr, tp := newMentalModelsTestTracer(t)
			te := newMentalModelsTurnExec(
				config.HindsightConfig{
					URL:                 srv.URL,
					BankID:              "test-bank",
					MentalModelsEnabled: true,
					DefaultMentalModels: tc.models,
					TimeoutSeconds:      5,
				},
				config.ChannelPolicy{},
				client,
				tp,
			)

			ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
			got, err := te.resolveMentalModelsPromptContext(ctx, true)
			root.End()

			require.Error(t, err)
			assert.Empty(t, got)
			assert.ErrorContains(t, err, tc.wantErrPart)

			sp := findSpan(sr.Ended(), spanPromptMentalModels)
			require.NotNil(t, sp)
			assert.Equal(t, codes.Error, sp.Status().Code)
			assert.NotEmpty(t, sp.Events())
		})
	}
}

// TestResolveMentalModelsPromptContext_Metrics intentionally omits t.Parallel() so no sibling
// test can mutate the process-global Prometheus counter while exact deltas are checked.
func TestResolveMentalModelsPromptContext_Metrics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/default/banks/b/mental-models/ok1", "/v1/default/banks/b/mental-models/ok2":
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte(`{"id":"ok","name":"OK","content":"body"}`))
			assert.NoError(t, err)
		case "/v1/default/banks/b/mental-models/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/v1/default/banks/b/mental-models/err500":
			w.WriteHeader(http.StatusInternalServerError)
		case "/v1/default/banks/b/mental-models/slow":
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)

	beforeOK := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusSuccess))
	beforeClient := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusClientError))
	beforeServer := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusServerError))
	beforeTimeout := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusTimeout))

	_, tp := newMentalModelsTestTracer(t)
	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	defer root.End()

	teOK := newMentalModelsTurnExec(config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"ok1", "ok2"}, TimeoutSeconds: 5}, config.ChannelPolicy{}, srv.Client(), tp)
	_, err := teOK.resolveMentalModelsPromptContext(ctx, true)
	require.NoError(t, err)

	te404 := newMentalModelsTurnExec(config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"missing"}, TimeoutSeconds: 5}, config.ChannelPolicy{}, srv.Client(), tp)
	_, err = te404.resolveMentalModelsPromptContext(ctx, true)
	require.Error(t, err)

	te500 := newMentalModelsTurnExec(config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"err500"}, TimeoutSeconds: 5}, config.ChannelPolicy{}, srv.Client(), tp)
	_, err = te500.resolveMentalModelsPromptContext(ctx, true)
	require.Error(t, err)

	teSlow := newMentalModelsTurnExec(config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"slow"}, TimeoutSeconds: 1}, config.ChannelPolicy{}, srv.Client(), tp)
	_, err = teSlow.resolveMentalModelsPromptContext(ctx, true)
	require.Error(t, err)

	assert.Equal(t, beforeOK+2, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusSuccess)))
	assert.Equal(t, beforeClient+1, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusClientError)))
	assert.Equal(t, beforeServer+1, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusServerError)))
	assert.Equal(t, beforeTimeout+1, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusTimeout)))
}

func TestResolveMentalModelsPromptContext_TimeoutAndTransportError(t *testing.T) {
	t.Parallel()

	t.Run("timeout cancels cleanly and marks span errored", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)

		sr, tp := newMentalModelsTestTracer(t)
		te := newMentalModelsTurnExec(
			config.HindsightConfig{
				URL:                 srv.URL,
				BankID:              "test-bank",
				MentalModelsEnabled: true,
				DefaultMentalModels: []string{"m-slow"},
				TimeoutSeconds:      1,
			},
			config.ChannelPolicy{},
			srv.Client(),
			tp,
		)

		ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
		got, err := te.resolveMentalModelsPromptContext(ctx, true)
		root.End()

		require.Error(t, err)
		assert.Empty(t, got)
		sp := findSpan(sr.Ended(), spanPromptMentalModels)
		require.NotNil(t, sp)
		assert.Equal(t, codes.Error, sp.Status().Code)
	})

	t.Run("transport error fails closed", func(t *testing.T) {
		t.Parallel()
		client := &http.Client{Transport: roundTripErr{err: errors.New("dial refused")}}
		_, tp := newMentalModelsTestTracer(t)
		te := newMentalModelsTurnExec(
			config.HindsightConfig{
				URL:                 "http://127.0.0.1:1",
				BankID:              "test-bank",
				MentalModelsEnabled: true,
				DefaultMentalModels: []string{"m-net"},
				TimeoutSeconds:      2,
			},
			config.ChannelPolicy{},
			client,
			tp,
		)

		ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
		got, err := te.resolveMentalModelsPromptContext(ctx, true)
		root.End()

		require.Error(t, err)
		assert.Empty(t, got)
		assert.ErrorContains(t, err, "dial refused")
	})
}

func TestResolveMentalModelsPromptContext_SkipsWhenNotApplicable(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	var nilTE *turnExecution
	got, err := nilTE.resolveMentalModelsPromptContext(context.Background(), true)
	require.NoError(t, err)
	assert.Empty(t, got)

	emptyOverride := []string{}
	tests := []struct {
		name        string
		isColdStart bool
		hs          config.HindsightConfig
		policy      config.ChannelPolicy
	}{
		{
			name:        "warm turn",
			isColdStart: false,
			hs:          config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"m1"}},
		},
		{
			name:        "feature disabled",
			isColdStart: true,
			hs:          config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: false, DefaultMentalModels: []string{"m1"}},
		},
		{
			name:        "missing url",
			isColdStart: true,
			hs:          config.HindsightConfig{BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"m1"}},
		},
		{
			name:        "missing bank",
			isColdStart: true,
			hs:          config.HindsightConfig{URL: srv.URL, MentalModelsEnabled: true, DefaultMentalModels: []string{"m1"}},
		},
		{
			name:        "no models configured",
			isColdStart: true,
			hs:          config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true},
		},
		{
			name:        "explicit empty channel override",
			isColdStart: true,
			hs:          config.HindsightConfig{URL: srv.URL, BankID: "b", MentalModelsEnabled: true, DefaultMentalModels: []string{"m1"}},
			policy:      config.ChannelPolicy{MentalModels: &emptyOverride},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			te := newMentalModelsTurnExec(tc.hs, tc.policy, srv.Client(), nil)
			out, callErr := te.resolveMentalModelsPromptContext(context.Background(), tc.isColdStart)
			require.NoError(t, callErr)
			assert.Empty(t, out)
		})
	}
	assert.Zero(t, calls.Load())
}

func TestFormatMentalModels_UTF8Truncation(t *testing.T) {
	t.Parallel()

	// Header "### Notes (`m1`)\n" is 17 bytes; suffix "\n...[truncated]" is 15 bytes.
	// With maxBytes=40 limit is 25 (17 + 8 = 4 "é" runes on boundary).
	// With maxBytes=41 limit is 26 (17 + 9 = mid-rune inside the 5th "é").
	res := []mentalModelFetchResult{{id: "m1", name: "Notes", content: strings.Repeat("é", 40)}}
	want := "### Notes (`m1`)\n" + strings.Repeat("é", 4) + mentalModelsTruncatedSuffix

	got := formatMentalModels(res, 40)
	assert.Equal(t, want, got)
	assert.True(t, utf8.ValidString(got))

	gotOdd := formatMentalModels(res, 41)
	assert.Equal(t, want, gotOdd)
	assert.True(t, utf8.ValidString(gotOdd))

	// Tiny budget smaller than suffix clamps prefix to empty without panicking.
	assert.Equal(t, mentalModelsTruncatedSuffix, formatMentalModels(res, 4))
}

type replacedConvPool struct {
	*testRunnerAgentPool

	daemonSessionID string
}

func (p *replacedConvPool) AcquireLease(ctx context.Context, targetKey string) (runner.SessionLease, error) {
	tl := p.getTargetLock(targetKey)
	tl.Lock()
	var storedID, prevID string
	var turnCount int
	var err error
	if p.cfg.Store != nil {
		if storedID, err = p.cfg.Store.GetSessionID(ctx, targetKey); err != nil {
			tl.Unlock()
			return nil, err
		}
		if turnCount, err = p.cfg.Store.GetSessionTurnCount(ctx, targetKey); err != nil {
			tl.Unlock()
			return nil, err
		}
		if prevID, err = p.cfg.Store.GetPreviousSessionID(ctx, targetKey); err != nil {
			tl.Unlock()
			return nil, err
		}
	}
	sess := &testRunnerAgentSession{pool: p.testRunnerAgentPool, targetKey: targetKey, sessionID: p.daemonSessionID}
	isCold := storedID != p.daemonSessionID || turnCount <= 1
	return &testSessionLease{
		pool: p.testRunnerAgentPool, session: sess, targetKey: targetKey, sessionID: p.daemonSessionID,
		prevSessID: prevID, isCold: isCold, turnCount: turnCount, lock: tl,
	}, nil
}

func TestPrepareBurstTurn_ReplacedConversationRetryKeepsColdStart(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := testStore(t)
	threadID := "thread-mm-retry"
	require.NoError(t, store.SaveSessionID(ctx, threadID, "sess-old"))
	_, err := store.IncrementSessionTurnCount(ctx, threadID)
	require.NoError(t, err)
	_, err = store.IncrementSessionTurnCount(ctx, threadID)
	require.NoError(t, err)
	require.NoError(t, store.InsertMessage(ctx, db.Message{
		ID: "msg-mm-retry-1", ThreadID: threadID, AuthorID: "u1", AuthorName: "user", Content: "ping", Status: db.StatusProcessing,
	}))

	var statusCode atomic.Int32
	statusCode.Store(http.StatusInternalServerError)
	var hsCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hsCalls.Add(1)
		code := int(statusCode.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, writeErr := w.Write([]byte(`{"id":"m1","name":"Core","content":"durable context"}`))
			assert.NoError(t, writeErr)
		}
	}))
	t.Cleanup(srv.Close)

	models := []string{"m1"}
	appCfg := config.NewFromData(&config.ConfigData{
		Hindsight: config.HindsightConfig{
			URL:                 srv.URL,
			BankID:              "bank-1",
			MentalModelsEnabled: true,
		},
		Channels: map[string]config.ChannelPolicy{
			"default": {Mode: "threads", MentalModels: &models},
		},
	})
	basePool := &testRunnerAgentPool{
		cfg:      WorkerPoolConfig{Store: store},
		sessions: make(map[string]*testRunnerAgentSession),
	}
	pool := New(appCfg, WorkerPoolConfig{
		Store:         store,
		EriHTTPClient: srv.Client(),
		ProcessPool:   &replacedConvPool{testRunnerAgentPool: basePool, daemonSessionID: "sess-new"},
	})

	// First prep fails: recorded session must stay "sess-old" so retry remains cold.
	_, err = pool.PrepareBurstTurn(ctx, threadID, "turn-1", []string{"msg-mm-retry-1"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "status 500")
	saved, err := store.GetSessionID(ctx, threadID)
	require.NoError(t, err)
	assert.Equal(t, "sess-old", saved)
	assert.Equal(t, int32(1), hsCalls.Load())

	// Retry succeeds: still cold, fetches mental models, injects them, and now persists "sess-new".
	statusCode.Store(http.StatusOK)
	prep, err := pool.PrepareBurstTurn(ctx, threadID, "turn-1", []string{"msg-mm-retry-1"})
	require.NoError(t, err)
	assert.Equal(t, TurnDecisionRun, prep.Decision)
	assert.Contains(t, prep.Prompt, "<MENTAL_MODELS>")
	assert.Contains(t, prep.Prompt, "durable context")
	assert.Equal(t, int32(2), hsCalls.Load())
	saved, err = store.GetSessionID(ctx, threadID)
	require.NoError(t, err)
	assert.Equal(t, "sess-new", saved)

	// Subsequent warm turn on unchanged "sess-new" skips mental model fetch.
	statusCode.Store(http.StatusInternalServerError)
	warmPrep, err := pool.PrepareBurstTurn(ctx, threadID, "turn-2", []string{"msg-mm-retry-1"})
	require.NoError(t, err)
	assert.NotContains(t, warmPrep.Prompt, "<MENTAL_MODELS>")
	assert.Equal(t, int32(2), hsCalls.Load())
}
