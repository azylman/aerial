package discord

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	tracetest "go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/goleak"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/synapse/internal/config"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

type testIngressServer struct {
	cfg             *config.Config
	bus             pubsub.Bus
	publishErr      error
	publishedJobs   []any
	latencyFn       func() time.Duration
	channelResolver ChannelResolverFunc
}

func (s *testIngressServer) Config() *config.Config {
	return s.cfg
}

func (s *testIngressServer) PublishJob(ctx context.Context, args any) error {
	if s.publishErr != nil {
		return s.publishErr
	}
	s.publishedJobs = append(s.publishedJobs, args)
	if s.bus != nil {
		return s.bus.Publish(ctx, "", "", args)
	}
	return nil
}

// ingressJobs returns the published Discord message jobs in publish order.
func (s *testIngressServer) ingressJobs() []model.DiscordIngressArgs {
	var out []model.DiscordIngressArgs
	for _, job := range s.publishedJobs {
		if args, ok := job.(model.DiscordIngressArgs); ok {
			out = append(out, args)
		}
	}
	return out
}

// interactionJobs returns the published Discord interaction jobs in publish order.
func (s *testIngressServer) interactionJobs() []model.DiscordInteractionArgs {
	var out []model.DiscordInteractionArgs
	for _, job := range s.publishedJobs {
		if args, ok := job.(model.DiscordInteractionArgs); ok {
			out = append(out, args)
		}
	}
	return out
}

func (s *testIngressServer) SetGatewayLatencyFn(fn func() time.Duration) {
	s.latencyFn = fn
}

func (s *testIngressServer) SetChannelResolver(fn ChannelResolverFunc) {
	s.channelResolver = fn
}

type testEventBus struct {
	pubsub.Bus

	mu                    sync.Mutex
	insertedJobs          []any
	publishedTraceparents []string
	err                   error
}

func (b *testEventBus) Publish(ctx context.Context, subject, msgID string, data any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	b.publishedTraceparents = append(b.publishedTraceparents, tracing.Traceparent(ctx))
	b.insertedJobs = append(b.insertedJobs, data)
	return nil
}

type zeroCallTransport struct{}

func (*zeroCallTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected outbound HTTP call")
}

func assertRootTraceparent(ctx context.Context, t *testing.T, tp string) {
	t.Helper()
	sc := trace.SpanContextFromContext(tracing.ContextWithTraceparent(ctx, tp))
	assert.True(t, sc.IsValid(), "job traceparent = %q, want a valid sampled trace context", tp)
	assert.True(t, sc.IsSampled(), "job traceparent = %q, want a valid sampled trace context", tp)
}

func TestMain(m *testing.M) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	otel.SetTextMapPropagator(propagation.TraceContext{})
	goleak.VerifyTestMain(m, goleak.Cleanup(func(exitCode int) {
		http.DefaultClient.CloseIdleConnections()
	}))
}

// gatewayBots builds a bot map from agent/token pairs; the first agent is the default owner.
func gatewayBots(pairs ...string) map[string]config.BotConfig {
	bots := make(map[string]config.BotConfig, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		bots[pairs[i]] = config.BotConfig{DiscordToken: pairs[i+1], DefaultOwner: i == 0}
	}
	return bots
}

func gatewayServer(bots map[string]config.BotConfig) *testIngressServer {
	return &testIngressServer{cfg: &config.Config{Bots: bots}}
}

func TestDefaultGatewayOpener(t *testing.T) {
	sess, err := discordgo.New("Bot dummy")
	require.NoError(t, err, "discordgo.New()")
	sess.Client = &http.Client{Transport: &zeroCallTransport{}}
	gatewayOpenerMu.RLock()
	opener := gatewayOpener
	gatewayOpenerMu.RUnlock()
	assert.ErrorContains(t, opener(sess), "unexpected outbound HTTP call", "default opener err, want the blocked REST gateway lookup error")
}

func TestStartDiscordGateway(t *testing.T) {
	ctx := context.Background()
	errRefused := errors.New("gateway connection refused")
	const refused = "gateway connection refused"
	wantIntents := discordgo.IntentsGuilds | discordgo.IntentsGuildMessages | discordgo.IntentsDirectMessages | discordgo.IntentMessageContent

	tests := []struct {
		name        string
		srv         *testIngressServer
		failToken   string
		wantErr     string
		wantTokens  []string
		wantLatency bool
	}{
		{name: "nil server returns no-op"},
		{name: "nil config returns no-op", srv: &testIngressServer{}},
		{name: "empty bots returns no-op", srv: gatewayServer(map[string]config.BotConfig{})},
		{name: "empty token skipped", srv: gatewayServer(gatewayBots("alpha", ""))},
		{name: "whitespace token skipped", srv: gatewayServer(gatewayBots("alpha", "   \t  "))},
		{
			name: "opener failure returns error", srv: gatewayServer(gatewayBots("alpha", "alpha-tok")), failToken: "Bot alpha-tok",
			wantErr: `open discord gateway for agent "alpha": ` + refused, wantTokens: []string{"Bot alpha-tok"},
		},
		{
			name: "second bot opener failure closes the first", srv: gatewayServer(gatewayBots("beta", "beta-tok", "alpha", "alpha-tok")),
			failToken: "Bot beta-tok", wantErr: `open discord gateway for agent "beta": ` + refused, wantTokens: []string{"Bot alpha-tok", "Bot beta-tok"},
			wantLatency: true,
		},
		{
			name: "Bot prefix kept", srv: gatewayServer(gatewayBots("alpha", "Bot secret-token-123")), wantTokens: []string{"Bot secret-token-123"},
			wantLatency: true,
		},
		{
			name: "raw token gains Bot prefix", srv: gatewayServer(gatewayBots("alpha", "secret-token-raw")), wantTokens: []string{"Bot secret-token-raw"},
			wantLatency: true,
		},
		{
			name: "multiple bots open in sorted order", srv: gatewayServer(gatewayBots("beta", "Bot beta-token", "alpha", "alpha-token")),
			wantTokens: []string{"Bot alpha-token", "Bot beta-token"}, wantLatency: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var openedTokens []string
			cleanup := SetGatewayOpenerForTest(func(dg *discordgo.Session) error {
				openedTokens = append(openedTokens, dg.Token)
				assert.Equal(t, wantIntents, dg.Identify.Intents, "Intents")
				assert.False(t, dg.SyncEvents, "SyncEvents = true, want false")
				if dg.Token == tc.failToken {
					return errRefused
				}
				return nil
			})
			t.Cleanup(cleanup)

			stopFn, err := StartDiscordGateway(ctx, tc.srv)
			require.Equal(t, tc.wantErr, errString(err), "StartDiscordGateway()")
			assert.True(t, slices.Equal(openedTokens, tc.wantTokens), "openedTokens")
			assert.Equal(t, tc.wantLatency, tc.srv != nil && tc.srv.latencyFn != nil, "latency fn set")
			if stopFn != nil {
				stopFn()
				stopFn() // idempotent
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type gatewayMessageCreateCase struct {
	name            string
	nilServer       bool
	nilMsg          bool
	nilAuthor       bool
	botUserID       string
	authorID        string
	refGuildID      string
	msgGuildID      string
	hasBus          bool
	busErr          bool
	hasRolesInState bool
	mentionRoles    []string
	refRoles        []string
	wantEnqueued    int
	wantPublished   int
}

func buildGatewayMessage(tc gatewayMessageCreateCase) *discordgo.MessageCreate {
	if tc.nilMsg {
		return nil
	}
	mc := &discordgo.MessageCreate{
		Message: &discordgo.Message{
			ID:           "msg-101",
			ChannelID:    "chan-202",
			GuildID:      tc.msgGuildID,
			Content:      "hello world",
			MentionRoles: tc.mentionRoles,
		},
	}
	if !tc.nilAuthor {
		mc.Author = &discordgo.User{ID: tc.authorID}
	}
	if tc.refGuildID != "" || tc.msgGuildID != "" {
		mc.ReferencedMessage = &discordgo.Message{
			ID:           "ref-999",
			GuildID:      tc.refGuildID,
			MentionRoles: tc.refRoles,
		}
	}
	return mc
}

func runGatewayMessageCreateCase(ctx context.Context, t *testing.T, tc gatewayMessageCreateCase) {
	t.Helper()
	var srv IngressServer
	var testSrv *testIngressServer
	var bus *testEventBus

	if !tc.nilServer {
		testSrv = &testIngressServer{}
		if tc.hasBus {
			bus = &testEventBus{}
			if tc.busErr {
				bus.err = errors.New("bus insert error")
			}
			testSrv.bus = bus
		}
		srv = testSrv
	}

	session, err := discordgo.New("Bot dummy-token")
	require.NoError(t, err, "discordgo.New()")
	if tc.botUserID != "" {
		session.State.User = &discordgo.User{ID: tc.botUserID}
	}
	if tc.hasRolesInState {
		require.NoError(t, session.State.GuildAdd(&discordgo.Guild{
			ID: "guild-1",
			Roles: []*discordgo.Role{
				{ID: "role-a", Name: "AdminRole"},
				{ID: "role-b", Name: "ReviewerRole"},
			},
		}), "session.State.GuildAdd()")
	}

	mc := buildGatewayMessage(tc)
	NewDiscordGatewayMessageCreateHandlerForAgent(ctx, srv, "")(session, mc)

	if tc.hasBus {
		assert.Len(t, bus.insertedJobs, tc.wantEnqueued, "insertedJobs")
		for _, tp := range bus.publishedTraceparents {
			assertRootTraceparent(ctx, t, tp)
		}
	} else if !tc.nilServer {
		assert.Len(t, testSrv.ingressJobs(), tc.wantPublished, "ingressJobs")
	}
}

func TestHandleGatewayMessageCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	tests := []gatewayMessageCreateCase{
		{name: "nil server ignored", nilServer: true},
		{name: "nil message ignored", nilMsg: true},
		{name: "nil author ignored", nilAuthor: true},
		{name: "author is bot self ignored", botUserID: "bot-id-123", authorID: "bot-id-123"},
		{
			name: "publishes message job", botUserID: "bot-id-123", authorID: "user-456", msgGuildID: "guild-1",
			mentionRoles: []string{"role-a"}, wantPublished: 1,
		},
		{name: "bus enqueue when bus is configured", botUserID: "bot-id-123", authorID: "user-456", hasBus: true, wantEnqueued: 1},
		{name: "bus insert error handled cleanly", botUserID: "bot-id-123", authorID: "user-456", hasBus: true, busErr: true},
		{
			name: "mention roles and referenced roles resolved via session state", botUserID: "bot-id-123", authorID: "user-456", msgGuildID: "guild-1",
			mentionRoles: []string{"role-a"}, refRoles: []string{"role-b"}, hasRolesInState: true, wantPublished: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runGatewayMessageCreateCase(ctx, t, tc)
		})
	}
}

type gatewayInteractionCreateCase struct {
	name            string
	nilServer       bool
	nilInteraction  bool
	interactionType discordgo.InteractionType
	agent           string
	hasBus          bool
	busErr          bool
	wantEnqueued    int
	wantPublished   int
}

func runGatewayInteractionCreateCase(ctx context.Context, t *testing.T, tc gatewayInteractionCreateCase) {
	t.Helper()
	var srv IngressServer
	var testSrv *testIngressServer
	var bus *testEventBus

	if !tc.nilServer {
		testSrv = &testIngressServer{}
		if tc.hasBus {
			bus = &testEventBus{}
			if tc.busErr {
				bus.err = errors.New("bus insert error")
			}
			testSrv.bus = bus
		}
		srv = testSrv
	}

	var ic *discordgo.InteractionCreate
	if !tc.nilInteraction {
		interaction := &discordgo.Interaction{
			ID:        "inter-101",
			ChannelID: "chan-202",
			Type:      tc.interactionType,
		}
		if tc.interactionType == discordgo.InteractionMessageComponent {
			interaction.Data = discordgo.MessageComponentInteractionData{
				CustomID:      "act:choose:ap-1:approve",
				ComponentType: discordgo.ButtonComponent,
			}
		}
		ic = &discordgo.InteractionCreate{Interaction: interaction}
	}

	NewDiscordGatewayInteractionCreateHandlerForAgent(ctx, srv, tc.agent)(nil, ic)

	if tc.hasBus {
		require.Len(t, bus.insertedJobs, tc.wantEnqueued, "insertedJobs")
		for _, job := range bus.insertedJobs {
			got, ok := job.(model.DiscordInteractionArgs)
			require.True(t, ok, "inserted job type = %T, want model.DiscordInteractionArgs", job)
			assert.Equal(t, ic.ID, got.InteractionID, "InteractionID")
			assert.Equal(t, ic.Interaction, got.Interaction, "Interaction")
			assert.Equal(t, tc.agent, got.Agent, "Agent")
		}
		for _, tp := range bus.publishedTraceparents {
			assertRootTraceparent(ctx, t, tp)
		}
	} else if !tc.nilServer {
		jobs := testSrv.interactionJobs()
		require.Len(t, jobs, tc.wantPublished, "interactionJobs")
		for _, got := range jobs {
			assert.Equal(t, ic.ID, got.InteractionID, "InteractionID")
			assert.Equal(t, ic.Interaction, got.Interaction, "Interaction")
			assert.Equal(t, tc.agent, got.Agent, "Agent")
		}
	}
}

func TestHandleGatewayInteractionCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const command = discordgo.InteractionApplicationCommand
	const component = discordgo.InteractionMessageComponent

	tests := []gatewayInteractionCreateCase{
		{name: "nil server ignored", nilServer: true},
		{name: "nil interaction ignored", nilInteraction: true},
		{name: "ping interaction ignored", interactionType: discordgo.InteractionPing},
		{name: "autocomplete interaction ignored", interactionType: discordgo.InteractionApplicationCommandAutocomplete},
		{name: "publishes command interaction job", interactionType: command, wantPublished: 1},
		{name: "bus enqueue for command when bus is configured", interactionType: command, hasBus: true, wantEnqueued: 1},
		{name: "bus enqueue for component when bus is configured", interactionType: component, agent: "beta", hasBus: true, wantEnqueued: 1},
		{name: "bus insert error handled cleanly", interactionType: command, hasBus: true, busErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runGatewayInteractionCreateCase(ctx, t, tc)
		})
	}
}

func TestHandleGatewayReady(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // canceled so the background sweep exits immediately

	tests := []struct {
		name      string
		wg        *sync.WaitGroup
		agent     string
		stateUser string
		readyUser string
		wantUser  string
	}{
		{name: "sweep tracked by wait group", wg: &sync.WaitGroup{}, agent: "ready-wg", readyUser: "bot-wg-1", wantUser: "bot-wg-1"},
		{name: "untracked sweep without wait group", agent: "ready-nowg", readyUser: "bot-ready-1", wantUser: "bot-ready-1"},
		{name: "existing state user kept", wg: &sync.WaitGroup{}, agent: "ready-kept", stateUser: "bot-old", readyUser: "bot-new", wantUser: "bot-old"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sess, err := discordgo.New("Bot dummy")
			require.NoError(t, err, "discordgo.New")
			sess.Client = &http.Client{Transport: &mockDiscordTransport{}}
			if tc.stateUser != "" {
				sess.State.User = &discordgo.User{ID: tc.stateUser}
			}

			NewDiscordGatewayReadyHandlerForAgent(ctx, &testIngressServer{}, tc.wg, tc.agent)(sess, &discordgo.Ready{User: &discordgo.User{ID: tc.readyUser}})
			if tc.wg != nil {
				tc.wg.Wait()
			}

			sess.State.RLock()
			defer sess.State.RUnlock()
			if assert.NotNil(t, sess.State.User, "User") {
				assert.Equal(t, tc.wantUser, sess.State.User.ID, "User")
			}
		})
	}
}

func TestSessionBotUserID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		session *discordgo.Session
		want    string
	}{
		{"nil session returns empty", nil, ""},
		{"nil state returns empty", &discordgo.Session{}, ""},
		{"nil user returns empty", &discordgo.Session{State: &discordgo.State{}}, ""},
		{"state user returns bot id", &discordgo.Session{State: &discordgo.State{User: &discordgo.User{ID: "bot-999"}}}, "bot-999"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, SessionBotUserID(tc.session), "SessionBotUserID()")
		})
	}
}

func TestDiscordSnowflakeFromTime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input time.Time
		want  string
	}{
		{"zero time returns 0", time.Time{}, "0"},
		{"before discord epoch returns 0", time.Date(2014, 12, 31, 23, 59, 59, 0, time.UTC), "0"},
		{"exact discord epoch returns 0", time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC), "0"},
		{"1000ms after epoch computes shifted snowflake", time.Date(2015, 1, 1, 0, 0, 1, 0, time.UTC), "4194304000"},
		{"known 2026 timestamp", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "1456074443980800000"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, DiscordSnowflakeFromTime(tc.input), "DiscordSnowflakeFromTime(%v)", tc.input)
		})
	}
}

func TestCompareDiscordSnowflakes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{name: "both empty", a: "", b: "", want: 0},
		{name: "a empty b non-empty", a: "", b: "100", want: -1},
		{name: "a non-empty b empty", a: "100", b: "", want: 1},
		{name: "both zero string", a: "0", b: "0", want: 0},
		{name: "invalid non-numeric treated as zero", a: "invalid", b: "", want: 0},
		{name: "a smaller than b", a: "100", b: "200", want: -1},
		{name: "a larger than b", a: "500", b: "200", want: 1},
		{name: "equal large snowflakes", a: "1456074443980800000", b: "1456074443980800000", want: 0},
		{name: "whitespace trimmed", a: " 100 ", b: "100", want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := CompareDiscordSnowflakes(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "CompareDiscordSnowflakes(%q, %q)", tc.a, tc.b)
		})
	}
}

func TestMaxDiscordSnowflake(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    string
		b    string
		want string
	}{
		{name: "a larger", a: "200", b: "100", want: "200"},
		{name: "b larger", a: "100", b: "200", want: "200"},
		{name: "both equal", a: "100", b: "100", want: "100"},
		{name: "a empty b valid", a: "", b: "300", want: "300"},
		{name: "a valid b empty", a: "300", b: "", want: "300"},
		{name: "both empty", a: "", b: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := MaxDiscordSnowflake(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "MaxDiscordSnowflake(%q, %q)", tc.a, tc.b)
		})
	}
}

func TestGatewaySpanOptions_And_Tracing(t *testing.T) {
	t.Parallel()

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	_, gatewaySpan := tp.Tracer("test").Start(context.Background(), "gateway", GatewaySpanOptions("chan-123")...)
	gatewaySpan.End()
	ended := sr.Ended()
	require.Len(t, ended, 1)
	require.Equal(t, "discord", spanAttr(ended[0], "messaging.system"))
	require.Equal(t, "chan-123", spanAttr(ended[0], "discord.channel.id"))

	_, jobSpan := tp.Tracer("test").Start(context.Background(), "job", DiscordJobSpanOptions("queue-456")...)
	jobSpan.End()
	ended = sr.Ended()
	require.Len(t, ended, 2)
	require.Equal(t, "nats", spanAttr(ended[1], "messaging.system"))
	require.Equal(t, "queue-456", spanAttr(ended[1], "messaging.destination.name"))

	_, okSpan := tp.Tracer("test").Start(context.Background(), "ok-job", DiscordJobSpanOptions("queue-456")...)
	MarkDiscordJobSpan(okSpan, nil)
	okSpan.End()
	ended = sr.Ended()
	require.Len(t, ended, 3)
	require.Equal(t, codes.Unset, ended[2].Status().Code)

	_, errSpan := tp.Tracer("test").Start(context.Background(), "err-job", DiscordJobSpanOptions("queue-456")...)
	MarkDiscordJobSpan(errSpan, errors.New("dispatch failed"))
	errSpan.End()
	ended = sr.Ended()
	require.Len(t, ended, 4)
	require.Equal(t, codes.Error, ended[3].Status().Code)
	require.Equal(t, "eri dispatch failed", ended[3].Status().Description)
}

// spanAttr returns the string value of a recorded span attribute, "" when absent.
func spanAttr(s sdktrace.ReadOnlySpan, key string) string {
	for _, kv := range s.Attributes() {
		if string(kv.Key) == key {
			if v, ok := kv.Value.AsInterface().(string); ok {
				return v
			}
		}
	}
	return ""
}

type channelMockTransport struct {
	channels map[string]*discordgo.Channel
}

func (tr *channelMockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	const prefix = "/api/v9/channels/"
	if id, ok := strings.CutPrefix(req.URL.Path, prefix); ok {
		if ch, ok := tr.channels[id]; ok {
			body, err := json.Marshal(ch)
			if err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(string(body))),
			}, nil
		}
	}
	return &http.Response{
		StatusCode: http.StatusNotFound,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"message":"Unknown Channel","code":10003}`)),
	}, nil
}

func TestSessionChannelResolver(t *testing.T) {
	t.Parallel()

	sess, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	sess.Client = &http.Client{
		Transport: &channelMockTransport{
			channels: map[string]*discordgo.Channel{
				"chan-rest":        {ID: "chan-rest", Name: "rest-channel", Type: discordgo.ChannelTypeGuildText},
				"thread-rest":      {ID: "thread-rest", Name: "pr-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "chan-rest"},
				"thread-no-parent": {ID: "thread-no-parent", Name: "orphan-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "parent-missing"},
			},
		},
	}
	require.NoError(t, sess.State.GuildAdd(&discordgo.Guild{
		ID: "guild-1",
		Channels: []*discordgo.Channel{
			{ID: "chan-state", Name: "aerial-dev", Type: discordgo.ChannelTypeGuildText},
		},
		Threads: []*discordgo.Channel{
			{ID: "thread-state", Name: "fix-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "chan-state"},
		},
	}))

	resolver := newSessionChannelResolver(map[string]*discordgo.Session{"aerial": sess}, sess)

	tests := []struct {
		name     string
		agent    string
		targetID string
		wantID   string
		wantName string
		wantOK   bool
	}{
		{name: "direct channel from state", agent: "aerial", targetID: "chan-state", wantID: "chan-state", wantName: "aerial-dev", wantOK: true},
		{name: "direct channel from REST fallback", agent: "", targetID: "chan-rest", wantID: "chan-rest", wantName: "rest-channel", wantOK: true},
		{name: "thread resolves to parent in state", agent: "AERIAL", targetID: "thread-state", wantID: "chan-state", wantName: "aerial-dev", wantOK: true},
		{name: "thread resolves to parent via REST", agent: "unknown-agent", targetID: "thread-rest", wantID: "chan-rest", wantName: "rest-channel", wantOK: true},
		{name: "thread with missing parent returns parent ID", agent: "aerial", targetID: "thread-no-parent", wantID: "parent-missing", wantName: "", wantOK: true},
		{name: "missing channel returns ok false", agent: "aerial", targetID: "does-not-exist", wantID: "", wantName: "", wantOK: false},
		{name: "empty target returns ok false", agent: "aerial", targetID: "   ", wantID: "", wantName: "", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotID, gotName, ok := resolver(t.Context(), tc.agent, tc.targetID)
			assert.Equal(t, tc.wantOK, ok, "ok")
			assert.Equal(t, tc.wantID, gotID, "channelID")
			assert.Equal(t, tc.wantName, gotName, "channelName")
		})
	}
}

func TestEnqueueDiscordMessageForAgent_ForwardedSnapshotRoles(t *testing.T) {
	t.Parallel()
	sess, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	require.NoError(t, sess.State.GuildAdd(&discordgo.Guild{
		ID:    "guild-fwd-1",
		Roles: []*discordgo.Role{{ID: "role-snap-1", Name: "Infra"}},
	}))

	srv := &testIngressServer{}
	msg := &discordgo.Message{
		ID:        "msg-fwd-99",
		ChannelID: "chan-fwd-1",
		GuildID:   "guild-fwd-1",
		Content:   "",
		Author:    &discordgo.User{ID: "user-1", Username: "alice"},
		MessageReference: &discordgo.MessageReference{
			Type:      discordgo.MessageReferenceTypeForward,
			MessageID: "msg-orig-1",
		},
		MessageSnapshots: []discordgo.MessageSnapshot{
			{
				Message: &discordgo.Message{
					Content:      "Ping <@&role-snap-1>",
					MentionRoles: []string{"role-snap-1"},
				},
			},
		},
	}

	EnqueueDiscordMessageForAgent(t.Context(), srv, sess, msg, "bot-1", "aerial")
	jobs := srv.ingressJobs()
	require.Len(t, jobs, 1)
	args := jobs[0]
	assert.Equal(t, "Infra", args.RoleNames["role-snap-1"])
	require.Len(t, args.Message.MessageSnapshots, 1)
	assert.Equal(t, "Ping <@&role-snap-1>", args.Message.MessageSnapshots[0].Message.Content)
}
