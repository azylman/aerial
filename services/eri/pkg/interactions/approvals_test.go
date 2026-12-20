package interactions

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

type stubApprovalChooser struct {
	chooseFn  func(ctx context.Context, approvalID string, req approvals.ChooseRequest, idempotencyKey ...string) (approvals.Approval, error)
	refreshFn func(ctx context.Context, approvalID string) error
}

func (s *stubApprovalChooser) ChooseApproval(ctx context.Context, approvalID string, req approvals.ChooseRequest, idempotencyKey ...string) (approvals.Approval, error) {
	if s.chooseFn != nil {
		return s.chooseFn(ctx, approvalID, req, idempotencyKey...)
	}
	return approvals.Approval{ID: approvalID, Status: approvals.StatusExecuting}, nil
}

func (s *stubApprovalChooser) RefreshApprovalCard(ctx context.Context, approvalID string) error {
	if s.refreshFn != nil {
		return s.refreshFn(ctx, approvalID)
	}
	return nil
}

type conflictStatusError struct {
	code int
	msg  string
}

func (e conflictStatusError) Error() string       { return e.msg }
func (e conflictStatusError) HTTPStatusCode() int { return e.code }

type recordedDiscordCall struct {
	Method string
	Path   string
	Body   string
}

func newTestDiscordSession(t *testing.T) (*discordgo.Session, *[]recordedDiscordCall, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedDiscordCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		mu.Lock()
		calls = append(calls, recordedDiscordCall{Method: r.Method, Path: r.URL.Path, Body: string(body)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, err = w.Write([]byte(`{"id":"msg-followup-1"}`))
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)

	dg, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	// Route discordgo REST requests to our test server via RoundTripper rewrite.
	baseRT := srv.Client().Transport
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			cloned.URL.Scheme = "http"
			cloned.URL.Host = srv.Listener.Addr().String()
			return baseRT.RoundTrip(cloned)
		}),
	}
	t.Cleanup(dg.Client.CloseIdleConnections)
	return dg, &calls, &mu
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newComponentInteraction(id, userID, username, customID string) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:    id,
			AppID: "app-1",
			Token: "tok-1",
			Type:  discordgo.InteractionMessageComponent,
			Member: &discordgo.Member{
				User: &discordgo.User{ID: userID, Username: username},
			},
			Data: discordgo.MessageComponentInteractionData{
				CustomID:      customID,
				ComponentType: discordgo.ButtonComponent,
			},
		},
	}
}

func TestRouter_ApprovalComponentClick_Success(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	var gotID, gotOpt, gotBy, gotIdem string
	var gotSkipSync bool
	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, approvalID string, req approvals.ChooseRequest, idempotencyKey ...string) (approvals.Approval, error) {
			gotID = approvalID
			gotOpt = req.OptionID
			gotBy = req.DecidedBy
			gotSkipSync = req.SkipInitialCardSync
			if len(idempotencyKey) > 0 {
				gotIdem = idempotencyKey[0]
			}
			return approvals.Approval{ID: approvalID, Status: approvals.StatusCompleted}, nil
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})

	ic := newComponentInteraction("int-100", "admin-1", "alex", "act:choose:appr-1:approve")
	r.Handle(t.Context(), dg, ic)
	r.bgWg.Wait()

	assert.Equal(t, "appr-1", gotID)
	assert.Equal(t, "approve", gotOpt)
	assert.Equal(t, "alex", gotBy)
	assert.True(t, gotSkipSync)
	assert.Equal(t, "approval:appr-1:choose:int-100", gotIdem)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 1)
	var resp struct {
		Type discordgo.InteractionResponseType `json:"type"`
		Data struct {
			Flags discordgo.MessageFlags `json:"flags"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte((*calls)[0].Body), &resp))
	assert.Equal(t, discordgo.InteractionResponseUpdateMessage, resp.Type)
	assert.Equal(t, discordgo.MessageFlagsIsComponentsV2, resp.Data.Flags)
}

func TestRouter_ApprovalComponentClick_NonAdminRejected(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	called := false
	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath: testSATokenPath,
		Config:    cfg,
		ApprovalChooserProvider: func() ApprovalChooser {
			return &stubApprovalChooser{
				chooseFn: func(_ context.Context, _ string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
					called = true
					return approvals.Approval{}, nil
				},
			}
		},
	})

	ic := newComponentInteraction("int-101", "user-2", "intruder", "act:choose:appr-1:approve")
	r.Handle(t.Context(), dg, ic)
	r.bgWg.Wait()

	assert.False(t, called)
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 1)
	assert.Contains(t, (*calls)[0].Body, "Unauthorized")
}

func TestRouter_ApprovalComponentClick_ConflictFollowup(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath: testSATokenPath,
		Config:    cfg,
		ApprovalChooserProvider: func() ApprovalChooser {
			return &stubApprovalChooser{
				chooseFn: func(_ context.Context, _ string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
					return approvals.Approval{}, conflictStatusError{code: http.StatusPreconditionFailed, msg: "already completed"}
				},
			}
		},
	})

	ic := newComponentInteraction("int-102", "admin-1", "alex", "act:choose:appr-1:approve")
	r.Handle(t.Context(), dg, ic)
	r.bgWg.Wait()

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 1)
	var resp discordgo.InteractionResponse
	require.NoError(t, json.Unmarshal([]byte((*calls)[0].Body), &resp))
	assert.Equal(t, discordgo.InteractionResponseChannelMessageWithSource, resp.Type)
	require.NotNil(t, resp.Data)
	assert.Equal(t, discordgo.MessageFlagsEphemeral, resp.Data.Flags)
	assert.Contains(t, resp.Data.Content, "This approval can no longer be updated")
	assert.Contains(t, resp.Data.Content, "already completed")
	assert.NotContains(t, resp.Data.Content, "Failed to process approval choice")
}

func TestRouter_ApprovalComponentClick_Errors(t *testing.T) {
	t.Parallel()

	t.Run("non_approval_custom_id_ignored", func(t *testing.T) {
		t.Parallel()
		dg, calls, mu := newTestDiscordSession(t)
		cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
		r := NewRouter(InteractionDeps{TokenPath: testSATokenPath, Config: cfg})
		r.Handle(t.Context(), dg, newComponentInteraction("int-200", "admin-1", "alex", "other:button"))
		r.bgWg.Wait()
		mu.Lock()
		defer mu.Unlock()
		assert.Empty(t, *calls)
	})

	t.Run("nil_chooser_sends_unavailable_response", func(t *testing.T) {
		t.Parallel()
		dg, calls, mu := newTestDiscordSession(t)
		cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
		r := NewRouter(InteractionDeps{TokenPath: testSATokenPath, Config: cfg})
		r.Handle(t.Context(), dg, newComponentInteraction("int-201", "admin-1", "alex", "act:choose:appr-1:approve"))
		r.bgWg.Wait()
		mu.Lock()
		defer mu.Unlock()
		require.Len(t, *calls, 1)
		var resp discordgo.InteractionResponse
		require.NoError(t, json.Unmarshal([]byte((*calls)[0].Body), &resp))
		assert.Equal(t, discordgo.InteractionResponseChannelMessageWithSource, resp.Type)
		require.NotNil(t, resp.Data)
		assert.Equal(t, discordgo.MessageFlagsEphemeral, resp.Data.Flags)
		assert.Contains(t, resp.Data.Content, "unavailable")
	})

	t.Run("generic_error_sends_failure_response", func(t *testing.T) {
		t.Parallel()
		dg, calls, mu := newTestDiscordSession(t)
		cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
		r := NewRouter(InteractionDeps{
			TokenPath: testSATokenPath,
			Config:    cfg,
			ApprovalChooserProvider: func() ApprovalChooser {
				return &stubApprovalChooser{
					chooseFn: func(_ context.Context, _ string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
						return approvals.Approval{}, conflictStatusError{code: http.StatusInternalServerError, msg: "boom"}
					},
				}
			},
		})
		r.Handle(t.Context(), dg, newComponentInteraction("int-202", "admin-1", "alex", "act:choose:appr-1:approve"))
		r.bgWg.Wait()
		mu.Lock()
		defer mu.Unlock()
		require.Len(t, *calls, 1)
		var resp discordgo.InteractionResponse
		require.NoError(t, json.Unmarshal([]byte((*calls)[0].Body), &resp))
		assert.Equal(t, discordgo.InteractionResponseChannelMessageWithSource, resp.Type)
		require.NotNil(t, resp.Data)
		assert.Equal(t, discordgo.MessageFlagsEphemeral, resp.Data.Flags)
		assert.Contains(t, resp.Data.Content, "Failed to process approval choice")
	})
}

type testTraceCtxKey struct{}

func TestRouter_ApprovalComponentClick_PropagatesRequestContext(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	var ctxMu sync.Mutex
	var chooseTraceID trace.TraceID
	var chooseValue any
	var seenTraceIDs []trace.TraceID
	var seenValues []any

	baseTransport := dg.Client.Transport
	dg.Client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		ctxMu.Lock()
		seenTraceIDs = append(seenTraceIDs, trace.SpanContextFromContext(req.Context()).TraceID())
		seenValues = append(seenValues, req.Context().Value(testTraceCtxKey{}))
		ctxMu.Unlock()
		return baseTransport.RoundTrip(req)
	})

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath: testSATokenPath,
		Config:    cfg,
		ApprovalChooserProvider: func() ApprovalChooser {
			return &stubApprovalChooser{
				chooseFn: func(ctx context.Context, approvalID string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
					ctxMu.Lock()
					chooseTraceID = trace.SpanContextFromContext(ctx).TraceID()
					chooseValue = ctx.Value(testTraceCtxKey{})
					ctxMu.Unlock()
					return approvals.Approval{ID: approvalID, Status: approvals.StatusExecuting}, nil
				},
			}
		},
	})

	wantTraceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	wantSpanID := trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    wantTraceID,
		SpanID:     wantSpanID,
		TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(t.Context(), sc)
	ctx = context.WithValue(ctx, testTraceCtxKey{}, "trace-val-1")

	ic := newComponentInteraction("int-300", "admin-1", "alex", "act:choose:appr-1:approve")
	r.Handle(ctx, dg, ic)
	r.bgWg.Wait()

	mu.Lock()
	require.Len(t, *calls, 1)
	mu.Unlock()

	ctxMu.Lock()
	defer ctxMu.Unlock()
	assert.Equal(t, wantTraceID, chooseTraceID)
	assert.Equal(t, "trace-val-1", chooseValue)
	require.Len(t, seenTraceIDs, 1)
	assert.Equal(t, []trace.TraceID{wantTraceID}, seenTraceIDs)
	assert.Equal(t, []any{"trace-val-1"}, seenValues)
}

func TestRouter_ApprovalComponentClick_SlowFallbackDeferAndFollowup(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	releaseChoose := make(chan struct{})
	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, _ string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
			<-releaseChoose
			return approvals.Approval{}, conflictStatusError{code: http.StatusPreconditionFailed, msg: "already expired"}
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})
	r.approvalSyncWait = 10 * time.Millisecond

	ic := newComponentInteraction("int-400", "admin-1", "alex", "act:choose:appr-1:approve")
	r.Handle(t.Context(), dg, ic)

	// Handle must return with DEFERRED_UPDATE_MESSAGE while ChooseApproval is still blocked.
	mu.Lock()
	require.Len(t, *calls, 1)
	var deferResp discordgo.InteractionResponse
	require.NoError(t, json.Unmarshal([]byte((*calls)[0].Body), &deferResp))
	assert.Equal(t, discordgo.InteractionResponseDeferredMessageUpdate, deferResp.Type)
	mu.Unlock()

	close(releaseChoose)
	r.bgWg.Wait()

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 2)
	assert.Contains(t, (*calls)[1].Body, "This approval can no longer be updated")
	assert.Contains(t, (*calls)[1].Body, "already expired")
}

func TestRouter_ApprovalComponentClick_TriggersPostAckRefresh(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	var refreshMu sync.Mutex
	var refreshedID string
	var callsAtRefresh int
	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, approvalID string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
			return approvals.Approval{ID: approvalID, Status: approvals.StatusExecuting}, nil
		},
		refreshFn: func(_ context.Context, approvalID string) error {
			mu.Lock()
			n := len(*calls)
			mu.Unlock()
			refreshMu.Lock()
			refreshedID = approvalID
			callsAtRefresh = n
			refreshMu.Unlock()
			return nil
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})

	ic := newComponentInteraction("int-401", "admin-1", "alex", "act:choose:appr-refresh-1:approve")
	r.Handle(t.Context(), dg, ic)
	r.bgWg.Wait()

	refreshMu.Lock()
	defer refreshMu.Unlock()
	assert.Equal(t, "appr-refresh-1", refreshedID)
	assert.Equal(t, 1, callsAtRefresh)
}

func TestRouter_ApprovalComponentClick_SlowFallbackGenericError(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	releaseChoose := make(chan struct{})
	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, _ string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
			<-releaseChoose
			return approvals.Approval{}, conflictStatusError{code: http.StatusInternalServerError, msg: "backend down"}
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})
	r.approvalSyncWait = 10 * time.Millisecond

	r.Handle(t.Context(), dg, newComponentInteraction("int-402", "admin-1", "alex", "act:choose:appr-1:approve"))
	close(releaseChoose)
	r.bgWg.Wait()

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 2)
	assert.Contains(t, (*calls)[1].Body, "Failed to process approval choice")
	assert.Contains(t, (*calls)[1].Body, "backend down")
}

func TestRouter_ApprovalComponentClick_RefreshErrorLogged(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, approvalID string, _ approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
			return approvals.Approval{ID: approvalID, Status: approvals.StatusExecuting}, nil
		},
		refreshFn: func(_ context.Context, _ string) error {
			return conflictStatusError{code: http.StatusBadGateway, msg: "restate unavailable"}
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})

	r.Handle(t.Context(), dg, newComponentInteraction("int-403", "admin-1", "alex", "act:choose:appr-1:approve"))
	r.bgWg.Wait()

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 1)
}

func TestRouter_ApprovalComponentClick_RespondErrorStillRefreshes(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)
	dg.Client.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return nil, conflictStatusError{code: http.StatusBadGateway, msg: "discord timeout"}
	})

	var refreshMu sync.Mutex
	var refreshedID string
	var gotSkipSync bool
	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, approvalID string, req approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
			refreshMu.Lock()
			gotSkipSync = req.SkipInitialCardSync
			refreshMu.Unlock()
			return approvals.Approval{ID: approvalID, Status: approvals.StatusExecuting}, nil
		},
		refreshFn: func(_ context.Context, approvalID string) error {
			refreshMu.Lock()
			refreshedID = approvalID
			refreshMu.Unlock()
			return nil
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})

	r.Handle(t.Context(), dg, newComponentInteraction("int-404", "admin-1", "alex", "act:choose:appr-err-ack:approve"))
	r.bgWg.Wait()

	refreshMu.Lock()
	defer refreshMu.Unlock()
	assert.True(t, gotSkipSync)
	assert.Equal(t, "appr-err-ack", refreshedID)

	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, *calls)
}

func TestRouter_ApprovalComponentClick_SlowFallbackSuccessRefreshes(t *testing.T) {
	t.Parallel()
	dg, calls, mu := newTestDiscordSession(t)

	releaseChoose := make(chan struct{})
	var refreshMu sync.Mutex
	var refreshedID string
	var gotSkipSync bool
	chooser := &stubApprovalChooser{
		chooseFn: func(_ context.Context, approvalID string, req approvals.ChooseRequest, _ ...string) (approvals.Approval, error) {
			<-releaseChoose
			refreshMu.Lock()
			gotSkipSync = req.SkipInitialCardSync
			refreshMu.Unlock()
			return approvals.Approval{ID: approvalID, Status: approvals.StatusExecuting}, nil
		},
		refreshFn: func(_ context.Context, approvalID string) error {
			refreshMu.Lock()
			refreshedID = approvalID
			refreshMu.Unlock()
			return nil
		},
	}

	cfg := config.NewFromData(&config.ConfigData{AdminUsers: []string{"admin-1"}})
	r := NewRouter(InteractionDeps{
		TokenPath:               testSATokenPath,
		Config:                  cfg,
		ApprovalChooserProvider: func() ApprovalChooser { return chooser },
	})
	r.approvalSyncWait = 10 * time.Millisecond

	r.Handle(t.Context(), dg, newComponentInteraction("int-405", "admin-1", "alex", "act:choose:appr-slow-ok:approve"))

	mu.Lock()
	require.Len(t, *calls, 1)
	var deferResp discordgo.InteractionResponse
	require.NoError(t, json.Unmarshal([]byte((*calls)[0].Body), &deferResp))
	assert.Equal(t, discordgo.InteractionResponseDeferredMessageUpdate, deferResp.Type)
	mu.Unlock()

	close(releaseChoose)
	r.bgWg.Wait()

	refreshMu.Lock()
	defer refreshMu.Unlock()
	assert.True(t, gotSkipSync)
	assert.Equal(t, "appr-slow-ok", refreshedID)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *calls, 1)
}
