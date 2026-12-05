package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/store"
)

func TestSetupProsperaBus(t *testing.T) {
	tests := []struct {
		name    string
		natsURL string
		busMode string
		wantNil bool
	}{
		{
			name:    "empty url returns nil",
			natsURL: "   ",
			wantNil: true,
		},
		{
			name:    "bus factory error returns nil",
			natsURL: "nats://127.0.0.1:4222",
			busMode: "dial_err",
			wantNil: true,
		},
		{
			name:    "successful bus sets event bus and consumers",
			natsURL: "nats://127.0.0.1:4222",
			busMode: "memory",
			wantNil: false,
		},
		{
			name:    "consumer start failure logs and returns bus",
			natsURL: "nats://127.0.0.1:4222",
			busMode: "fail_consumer",
			wantNil: false,
		},
		{
			name:    "ensure streams failure logs and returns bus",
			natsURL: "nats://127.0.0.1:4222",
			busMode: "fail_streams",
			wantNil: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origBusFn := newProsperaBusFn
			defer func() { newProsperaBusFn = origBusFn }()
			switch tc.busMode {
			case "":
				// keep default newProsperaBusFn
			case "dial_err":
				newProsperaBusFn = func(context.Context, string) (pubsub.Bus, error) {
					return nil, errors.New("connection failed")
				}
			case "memory":
				newProsperaBusFn = func(context.Context, string) (pubsub.Bus, error) {
					return pubsubtest.NewMemoryBus(), nil
				}
			case "fail_consumer":
				newProsperaBusFn = func(context.Context, string) (pubsub.Bus, error) {
					return &pubsubtest.FaultBus{Bus: pubsubtest.NewMemoryBus(), ConsumeErr: errors.New("consume queue failed")}, nil
				}
			case "fail_streams":
				newProsperaBusFn = func(context.Context, string) (pubsub.Bus, error) {
					return &pubsubtest.FaultBus{Bus: pubsubtest.NewMemoryBus(), EnsureErr: errors.New("ensure streams failed")}, nil
				}
			default:
				require.FailNow(t, "unknown busMode", "%q", tc.busMode)
			}

			server, _, cfg := setupTestServer()
			require.NotNil(t, cfg, "setupTestServer returned nil config")
			bus := setupProsperaBus(context.Background(), server, tc.natsURL)
			require.Equal(t, tc.wantNil, bus == nil, "setupProsperaBus() nil")
			if !tc.wantNil {
				require.Same(t, bus, server.EventBus(), "server.EventBus()")
			}
		})
	}
}

type sweepTestCase struct {
	name       string
	ingressURL string
	nilStore   bool
	storeErr   error
	calls      []model.VoiceCall
	postStatus int
	wantErr    bool
	wantCount  int
}

func runSweepUnfinishedReportsTest(t *testing.T, tc sweepTestCase) {
	t.Helper()
	var postCount int
	var receivedPaths []string
	var receivedKeys []string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		postCount++
		receivedPaths = append(receivedPaths, r.URL.Path)
		receivedKeys = append(receivedKeys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(tc.postStatus)
		if tc.postStatus >= 200 && tc.postStatus < 300 {
			_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
		} else {
			_, _ = w.Write([]byte(`{"message":"restate error","code":500}`))
		}
	}))
	defer srv.Close()

	ingressURL := tc.ingressURL
	if ingressURL == "test-server" {
		ingressURL = srv.URL
	}

	var st *fakes.FakeStore
	if !tc.nilStore {
		st = fakes.NewFakeStore()
		st.OpErr = tc.storeErr
		for _, c := range tc.calls {
			require.NoError(t, st.CreateOutboundCall(context.Background(), c, 5), "CreateOutboundCall")
		}
	}

	var storeArg store.Store
	if st != nil {
		storeArg = st
	}

	client := srv.Client()

	err := SweepUnfinishedReports(context.Background(), client, storeArg, ingressURL)
	require.Equal(t, tc.wantErr, err != nil, "SweepUnfinishedReports() err = %v", err)
	if tc.wantCount > 0 {
		mu.Lock()
		defer mu.Unlock()
		require.Equal(t, tc.wantCount, postCount, "postCount")
		for _, p := range receivedPaths {
			assert.True(t, strings.HasPrefix(p, "/ProsperaReport/") && strings.HasSuffix(p, "/DeliverReport/send"), "unexpected path: %s", p)
		}
		for _, k := range receivedKeys {
			assert.True(t, strings.HasPrefix(k, "prospera:report:"), "unexpected idempotency key: %s", k)
		}
	}
}

func TestSweepUnfinishedReports(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()

	tests := []sweepTestCase{
		{
			name:       "empty ingress url is skipped",
			ingressURL: "",
			wantErr:    false,
		},
		{
			name:       "nil store is skipped",
			ingressURL: "http://restate:8080",
			nilStore:   true,
			wantErr:    false,
		},
		{
			name:       "store error returns error",
			ingressURL: "http://restate:8080",
			storeErr:   errors.New("db error"),
			wantErr:    true,
		},
		{
			name:       "successful sweep enqueues ended pending calls",
			ingressURL: "test-server",
			calls: []model.VoiceCall{
				{CallID: "call-sweep-1", ReportStatus: "pending", EndedAt: &now},
				{CallID: "call-sweep-2", ReportStatus: "processing", EndedAt: &now},
			},
			postStatus: http.StatusOK,
			wantCount:  2,
		},
		{
			name:       "in-progress unended calls are skipped",
			ingressURL: "test-server",
			calls: []model.VoiceCall{
				{CallID: "call-sweep-active", ReportStatus: "pending"},
			},
			postStatus: http.StatusOK,
			wantCount:  0,
		},
		{
			name:       "post failure logs and returns joined error",
			ingressURL: "test-server",
			calls: []model.VoiceCall{
				{CallID: "call-sweep-fail", ReportStatus: "pending", EndedAt: &now},
			},
			postStatus: http.StatusInternalServerError,
			wantErr:    true,
			wantCount:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSweepUnfinishedReportsTest(t, tc)
		})
	}
}
