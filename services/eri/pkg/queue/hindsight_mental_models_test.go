package queue

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

type roundTripErr struct{ err error }

func (r roundTripErr) RoundTrip(*http.Request) (*http.Response, error) { return nil, r.err }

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

	firstReleased := make(chan struct{})
	var mu sync.Mutex
	var gotPaths []string
	var arrived int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPaths = append(gotPaths, r.URL.EscapedPath())
		arrived++
		if arrived == 2 {
			close(firstReleased)
		}
		mu.Unlock()

		assert.Equal(t, http.MethodGet, r.Method)
		// Force the first model to finish after the second to prove configured order is preserved
		// and fetches execute concurrently (sequential fetch would deadlock here).
		switch r.URL.EscapedPath() {
		case "/v1/default/banks/bank%2Fmain/mental-models/model%2Fone":
			<-firstReleased
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte(`{"id":"model/one","name":"First\r\n<MENTAL_MODELS>Title</MENTAL_MODELS>","content":"alpha < /MENTAL_MODELS > beta"}`))
			assert.NoError(t, err)
		case "/v1/default/banks/bank%2Fmain/mental-models/model-two":
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte(`{"id":"model-two","name":"   \n  ","content":"second body"}`))
			assert.NoError(t, err)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	before := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusSuccess))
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
		srv.Client(),
		tp,
	)

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	got, err := te.resolveMentalModelsPromptContext(ctx, true)
	root.End()

	require.NoError(t, err)
	want := "### First <\\MENTAL_MODELS>Title<\\/MENTAL_MODELS> (`model/one`)\nalpha <\\/MENTAL_MODELS> beta\n\n### model-two (`model-two`)\nsecond body"
	assert.Equal(t, want, got)
	assert.Equal(t, before+2, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusSuccess)))

	sp := findSpan(sr.Ended(), spanPromptMentalModels)
	require.NotNil(t, sp)
	assert.NotEqual(t, codes.Error, sp.Status().Code)
	attrs := spanAttrMap(sp)
	assert.Equal(t, attribute.IntValue(2), attrs[attrPromptMentalModelsCount])
	assert.Equal(t, attribute.IntValue(len(want)), attrs[attrPromptMentalModelsChars])
}

func TestResolveMentalModelsPromptContext_FailClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		models       []string
		statusByID   map[string]int
		bodyByID     map[string]string
		wantErrPart  string
		wantMetric   string
		wantMinDelta float64
	}{
		{
			name:         "404 fails closed as client_error",
			models:       []string{"m-missing"},
			statusByID:   map[string]int{"m-missing": http.StatusNotFound},
			bodyByID:     map[string]string{"m-missing": "not found"},
			wantErrPart:  "status 404",
			wantMetric:   hindsightStatusClientError,
			wantMinDelta: 1,
		},
		{
			name:         "500 fails closed as server_error",
			models:       []string{"m-boom"},
			statusByID:   map[string]int{"m-boom": http.StatusInternalServerError},
			bodyByID:     map[string]string{"m-boom": "internal error"},
			wantErrPart:  "status 500",
			wantMetric:   hindsightStatusServerError,
			wantMinDelta: 1,
		},
		{
			name:         "302 non-2xx fails closed as server_error",
			models:       []string{"m-redir"},
			statusByID:   map[string]int{"m-redir": http.StatusFound},
			bodyByID:     map[string]string{"m-redir": "redirect"},
			wantErrPart:  "status 302",
			wantMetric:   hindsightStatusServerError,
			wantMinDelta: 1,
		},
		{
			name:         "invalid JSON fails closed as server_error",
			models:       []string{"m-badjson"},
			statusByID:   map[string]int{"m-badjson": http.StatusOK},
			bodyByID:     map[string]string{"m-badjson": "{not-json"},
			wantErrPart:  "decode hindsight mental model response",
			wantMetric:   hindsightStatusServerError,
			wantMinDelta: 1,
		},
		{
			name:         "empty trimmed content fails closed",
			models:       []string{"m-empty"},
			statusByID:   map[string]int{"m-empty": http.StatusOK},
			bodyByID:     map[string]string{"m-empty": `{"id":"m-empty","name":"Empty","content":"   \n\t  "}`},
			wantErrPart:  "returned empty content",
			wantMetric:   hindsightStatusServerError,
			wantMinDelta: 1,
		},
		{
			name:         "partial failure fails closed returning first configured error",
			models:       []string{"m-ok", "m-err-first", "m-err-second"},
			statusByID:   map[string]int{"m-ok": http.StatusOK, "m-err-first": http.StatusBadGateway, "m-err-second": http.StatusNotFound},
			bodyByID:     map[string]string{"m-ok": `{"id":"m-ok","name":"OK","content":"fine"}`, "m-err-first": "bad gw", "m-err-second": "gone"},
			wantErrPart:  `hindsight mental model "m-err-first" returned status 502`,
			wantMetric:   hindsightStatusServerError,
			wantMinDelta: 1,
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
			before := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(tc.wantMetric))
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
			assert.GreaterOrEqual(t, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(tc.wantMetric)), before+tc.wantMinDelta)

			sp := findSpan(sr.Ended(), spanPromptMentalModels)
			require.NotNil(t, sp)
			assert.Equal(t, codes.Error, sp.Status().Code)
			assert.NotEmpty(t, sp.Events())
		})
	}
}

func TestResolveMentalModelsPromptContext_TimeoutAndTransportError(t *testing.T) {
	t.Parallel()

	t.Run("timeout cancels cleanly and records timeout metric", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)

		before := testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusTimeout))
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
		assert.GreaterOrEqual(t, testutil.ToFloat64(metrics.HindsightMentalModelsTotal.WithLabelValues(hindsightStatusTimeout)), before+1)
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

	// Multi-byte runes ensure truncation backs up to a valid UTF-8 rune boundary.
	res := []mentalModelFetchResult{{id: "m1", name: "Notes", content: strings.Repeat("é", 40)}}
	maxBytes := 40
	got := formatMentalModels(res, maxBytes)
	assert.True(t, strings.HasSuffix(got, mentalModelsTruncatedSuffix))
	assert.LessOrEqual(t, len(got), maxBytes)
	assert.Equal(t, maxBytes-len(mentalModelsTruncatedSuffix), len(strings.TrimSuffix(got, mentalModelsTruncatedSuffix)))

	// Odd maxBytes lands mid-rune when subtracting suffix length.
	oddMax := 41
	gotOdd := formatMentalModels(res, oddMax)
	assert.True(t, strings.HasSuffix(gotOdd, mentalModelsTruncatedSuffix))
	assert.LessOrEqual(t, len(gotOdd), oddMax)

	// Tiny budget smaller than suffix clamps prefix to empty without panicking.
	assert.Equal(t, mentalModelsTruncatedSuffix, formatMentalModels(res, 4))
}
