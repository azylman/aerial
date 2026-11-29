package widget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

func TestDelivererChannelRedirection(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yaml")
	configContent := `
system_channel: "aerial-dev"
channels:
  default:
    no_build_updates: false
  lounge:
    no_build_updates: true
  general:
    no_build_updates: false
  "1564150557705248880":
    no_build_updates: true
`
	require.NoError(t, os.WriteFile(configPath, []byte(configContent), 0o600))

	badSyntaxPath := filepath.Join(tmpDir, "bad.yaml")
	require.NoError(t, os.WriteFile(badSyntaxPath, []byte(":: bad yaml ::"), 0o600))

	noSysChanPath := filepath.Join(tmpDir, "no_sys.yaml")
	require.NoError(t, os.WriteFile(noSysChanPath, []byte("channels:\n  lounge:\n    no_build_updates: true\n"), 0o600))

	nonexistentPath := filepath.Join(tmpDir, "missing.yaml")

	tests := []struct {
		name          string
		cfgPath       string
		channelID     string
		resolverSysID string
		resolverErr   error
		customPolicy  bool
		policyNoBuild bool
		policySysChan string
		expectTarget  string
	}{
		{name: "custom policy no_build_updates false", cfgPath: nonexistentPath, channelID: "chan-normal", customPolicy: true, policySysChan: "sys-123", expectTarget: "chan-normal"},
		{
			name: "custom policy no_build_updates true with snowflake", cfgPath: nonexistentPath, channelID: "chan-quiet", customPolicy: true, policyNoBuild: true,
			policySysChan: "1564150557705248879", expectTarget: "1564150557705248879",
		},
		{
			name:         "regular channel without no_build_updates stays on target",
			cfgPath:      configPath,
			channelID:    "general",
			expectTarget: "general",
		},
		{
			name:          "named channel with no_build_updates redirects to resolved system channel",
			cfgPath:       configPath,
			channelID:     "lounge",
			resolverSysID: "1564150557705248879",
			expectTarget:  "1564150557705248879",
		},
		{
			name:          "snowflake channel with no_build_updates redirects to resolved system channel",
			cfgPath:       configPath,
			channelID:     "1564150557705248880",
			resolverSysID: "1564150557705248879",
			expectTarget:  "1564150557705248879",
		},
		{
			name:         "unresolvable system channel falls back to target channel",
			cfgPath:      configPath,
			channelID:    "lounge",
			resolverErr:  errors.New("channel not found"),
			expectTarget: "lounge",
		},
		{
			name:          "resolver returning non-snowflake name falls back to target channel",
			cfgPath:       configPath,
			channelID:     "lounge",
			resolverSysID: "aerial-dev",
			expectTarget:  "lounge",
		},
		{
			name:         "missing config file does not redirect",
			cfgPath:      nonexistentPath,
			channelID:    "lounge",
			expectTarget: "lounge",
		},
		{
			name:         "bad syntax config file does not redirect",
			cfgPath:      badSyntaxPath,
			channelID:    "lounge",
			expectTarget: "lounge",
		},
		{
			name:         "config file without system channel does not redirect",
			cfgPath:      noSysChanPath,
			channelID:    "lounge",
			expectTarget: "lounge",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockSender := &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-123"}}
			d, err := NewDiscordWidgetDeliverer("", "", "azylman", nil, tc.cfgPath)
			require.NoError(t, err)
			d.agentSenders = map[string]DiscordWidgetSender{"aerial": mockSender}
			if tc.resolverSysID != "" || tc.resolverErr != nil {
				d.channelResolver = func(_ string) (string, error) {
					return tc.resolverSysID, tc.resolverErr
				}
			}

			if tc.customPolicy {
				d.channelPolicyResolver = func(_ string) (bool, string) { return tc.policyNoBuild, tc.policySysChan }
			}

			req := ericlient.StatusWidgetRequest{
				ChannelID: tc.channelID,
				Title:     "Build Title",
				Status:    "running",
			}
			msgID, dErr := d.DeliverStatusWidget(context.Background(), req)
			require.NoError(t, dErr)
			assert.Equal(t, "msg-123", msgID)
			assert.Equal(t, tc.expectTarget, mockSender.lastSendChannelID)
		})
	}
}

func TestChannelPolicyAndResolutionCaching(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")

	initialYAML := `
system_channel: "sys-chan-target"
channels:
  chan-test:
    no_build_updates: true
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(initialYAML), 0o644))

	resolveCount := 0
	d, err := NewDiscordWidgetDeliverer("", "", "azylman", nil, cfgPath)
	require.NoError(t, err)
	d.channelResolver = func(target string) (string, error) {
		resolveCount++
		if target == "sys-chan-target" {
			return "999888777666555444", nil
		}
		return "", errors.New("not found")
	}

	t0 := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

	// First call: reads file and resolves target channel
	res1 := d.redirectChannelIfNoBuildUpdates("", "chan-test", t0)
	assert.Equal(t, "999888777666555444", res1)
	assert.Equal(t, 1, resolveCount)

	// Delete config file on disk to prove cache is used
	require.NoError(t, os.Remove(cfgPath))

	// Second call at t0 + 10s (before 1m TTL): does not hit disk or resolver
	t1 := t0.Add(10 * time.Second)
	res2 := d.redirectChannelIfNoBuildUpdates("", "chan-test", t1)
	assert.Equal(t, "999888777666555444", res2)
	assert.Equal(t, 1, resolveCount)

	// Repeated uncached thread policy lookup is cached in channelMetaCache
	resUnmatched1 := d.redirectChannelIfNoBuildUpdates("", "uncached-thread-999", t1)
	assert.Equal(t, "uncached-thread-999", resUnmatched1)
	_, metaCached := d.getCachedChannelMeta("uncached-thread-999", t1)
	assert.True(t, metaCached)
	resUnmatched2 := d.redirectChannelIfNoBuildUpdates("", "uncached-thread-999", t1)
	assert.Equal(t, "uncached-thread-999", resUnmatched2)

	// Direct resolveChannelID caching check
	r1 := d.resolveChannelID("", "sys-chan-target", "fallback", t1)
	assert.Equal(t, "999888777666555444", r1)
	assert.Equal(t, 1, resolveCount)

	// After resolution cache expires at t0 + 6m: resolver called again
	t2 := t0.Add(6 * time.Minute)
	r2 := d.resolveChannelID("", "sys-chan-target", "fallback", t2)
	assert.Equal(t, "999888777666555444", r2)
	assert.Equal(t, 2, resolveCount)
}

func TestSessionStateChannelResolution(t *testing.T) {
	t.Parallel()
	sess, err := discordgo.New("Bot fake-token")
	require.NoError(t, err)

	guild := &discordgo.Guild{
		ID: "g-1",
		Channels: []*discordgo.Channel{
			{ID: "c-aerial-dev", Name: "aerial-dev"},
			{ID: "c-lounge", Name: "lounge"},
			{ID: "c-thread-1", Name: "thread-1", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "c-lounge"},
		},
	}
	sess.State = discordgo.NewState()
	require.NoError(t, sess.State.GuildAdd(guild))
	for _, ch := range guild.Channels {
		require.NoError(t, sess.State.ChannelAdd(ch))
	}

	mockSender := &mockWidgetSender{sendMsg: &discordgo.Message{ID: "m-res"}}
	d := &DiscordWidgetDeliverer{
		session:      sess,
		agentSenders: map[string]DiscordWidgetSender{"aerial": mockSender},
	}

	tests := []struct {
		name          string
		channels      map[string]channelConfigData
		channelID     string
		targetSysChan string
		expectChannel string
	}{
		{
			name: "resolves thread via parent in state",
			channels: map[string]channelConfigData{
				"lounge": {NoProgressCards: true},
			},
			channelID:     "c-thread-1",
			targetSysChan: "aerial-dev",
			expectChannel: "c-aerial-dev",
		},
		{
			name: "resolves channel directly in state",
			channels: map[string]channelConfigData{
				"lounge": {NoProgressCards: true},
			},
			channelID:     "c-lounge",
			targetSysChan: "aerial-dev",
			expectChannel: "c-aerial-dev",
		},
		{
			name: "resolves legacy no_build_updates fallback",
			channels: map[string]channelConfigData{
				"lounge": {LegacyNoBuildUpdates: true},
			},
			channelID:     "c-lounge",
			targetSysChan: "aerial-dev",
			expectChannel: "c-aerial-dev",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			noBuild := d.checkNoBuildUpdates("", tc.channelID, tc.channels)
			assert.True(t, noBuild)
			resolved := d.resolveChannelID("", tc.targetSysChan, tc.channelID)
			assert.Equal(t, tc.expectChannel, resolved)
		})
	}
}

func TestResolveBuildThread(t *testing.T) {
	t.Parallel()

	longTitle := "Implement a very long build title that definitely exceeds one hundred runes when measured in UTF-8 characters 1234567890"
	expectedClamped := string([]rune(longTitle)[:97]) + "..."
	loungeCfg := "system_channel: \"aerial-dev\"\nchannels:\n  lounge:\n    no_build_updates: true\n"
	threadsCfg := loungeCfg + "  aerial-dev:\n    mode: \"threads\"\n"
	channelCfg := loungeCfg + "  aerial-dev:\n    mode: \"channel\"\n"
	defaultChannelCfg := loungeCfg + "  default:\n    mode: \"channel\"\n"
	overrideDefaultCfg := loungeCfg + "  default:\n    mode: \"channel\"\n  aerial-dev:\n    mode: \"threads\"\n"
	generalCfg := "system_channel: \"aerial-dev\"\nchannels:\n  general:\n    no_build_updates: false\n"

	tests := []struct {
		name             string
		nilDeliverer     bool
		cfgYAML          string
		channelID        string
		title            string
		targetIsThread   bool
		httpStatus       int
		createThreadID   string
		expectID         string
		expectThreadCall bool
		expectTitle      string
	}{
		{name: "nil deliverer returns channel unchanged", nilDeliverer: true, channelID: "1564150557705248880", title: "Build", expectID: "1564150557705248880"},
		{name: "non-redirected channel creates no thread", cfgYAML: generalCfg, channelID: "general", title: "Regular Build", expectID: "general"},
		{name: "redirected channel with mode threads creates thread", cfgYAML: threadsCfg, channelID: "lounge", title: "Fix widget routing", createThreadID: "thread-999", expectID: "thread-999", expectThreadCall: true, expectTitle: "Fix widget routing"},
		{name: "redirected channel inherits default mode channel without thread", cfgYAML: defaultChannelCfg, channelID: "lounge", title: "Default Channel Mode", expectID: "1564150557705248879"},
		{name: "redirected channel explicit threads overrides default mode channel", cfgYAML: overrideDefaultCfg, channelID: "lounge", title: "Override Default", createThreadID: "thread-666", expectID: "thread-666", expectThreadCall: true, expectTitle: "Override Default"},
		{name: "redirected channel with blank title uses fallback title", cfgYAML: loungeCfg, channelID: "lounge", title: "   ", createThreadID: "thread-888", expectID: "thread-888", expectThreadCall: true, expectTitle: "Vanadis Build"},
		{name: "redirected channel clamps title over 100 runes", cfgYAML: loungeCfg, channelID: "lounge", title: longTitle, createThreadID: "thread-777", expectID: "thread-777", expectThreadCall: true, expectTitle: expectedClamped},
		{name: "redirected channel with mode channel uses channel ID without thread", cfgYAML: channelCfg, channelID: "lounge", title: "Channel Mode Build", expectID: "1564150557705248879"},
		{name: "redirected target already a thread skips creation", cfgYAML: loungeCfg, channelID: "lounge", title: "Thread Target Build", targetIsThread: true, expectID: "1564150557705248879"},
		{name: "thread creation error falls back to redirected channel ID", cfgYAML: loungeCfg, channelID: "lounge", title: "Fallback Build", httpStatus: http.StatusInternalServerError, expectID: "1564150557705248879", expectThreadCall: true, expectTitle: "Fallback Build"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilDeliverer {
				var nilD *DiscordWidgetDeliverer
				got, err := nilD.ResolveBuildThread(context.Background(), "aerial", tc.channelID, tc.title)
				require.NoError(t, err)
				assert.Equal(t, tc.expectID, got)
				return
			}

			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if tc.cfgYAML != "" {
				require.NoError(t, os.WriteFile(cfgPath, []byte(tc.cfgYAML), 0o600))
			}

			t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
			d, err := NewDiscordWidgetDeliverer("", "", "azylman", nil, cfgPath)
			require.NoError(t, err)
			d.nowFn = func() time.Time { return t0 }
			d.channelResolver = func(target string) (string, error) {
				if target == "aerial-dev" {
					return "1564150557705248879", nil
				}
				return "", errors.New("not found")
			}
			if tc.targetIsThread {
				d.setCachedChannelMeta("1564150557705248879", &discordgo.Channel{
					ID:   "1564150557705248879",
					Type: discordgo.ChannelTypeGuildPublicThread,
				}, t0)
			}

			status := tc.httpStatus
			if status == 0 {
				status = http.StatusOK
			}
			rt := &recordingThreadRoundTripper{
				status: status,
				body:   `{"id":"` + tc.createThreadID + `","type":11,"name":"` + tc.expectTitle + `"}`,
			}
			if status >= http.StatusBadRequest {
				rt.body = `{"message":"discord 500"}`
			}
			sess, sErr := discordgo.New("Bot fake-token")
			require.NoError(t, sErr)
			sess.Client = &http.Client{Transport: rt}
			d.session = sess
			d.agentSenders = map[string]DiscordWidgetSender{"aerial": sess}

			got, err := d.ResolveBuildThread(context.Background(), "aerial", tc.channelID, tc.title)
			require.NoError(t, err)
			assert.Equal(t, tc.expectID, got)
			assert.Equal(t, tc.expectThreadCall, rt.threadPostCalled)
			if tc.expectThreadCall {
				assert.Equal(t, http.MethodPost, rt.method)
				assert.True(t, strings.HasSuffix(rt.path, "/channels/1564150557705248879/threads"), rt.path)
				assert.Equal(t, tc.expectTitle, rt.threadName)
				assert.Equal(t, discordgo.ChannelTypeGuildPublicThread, rt.threadType)
			}
		})
	}
}

type recordingThreadRoundTripper struct {
	status           int
	body             string
	threadPostCalled bool
	method           string
	path             string
	threadName       string
	threadType       discordgo.ChannelType
}

func (r *recordingThreadRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, "/threads") {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(`{"id":"1564150557705248879","type":0,"name":"aerial-dev"}`)),
		}, nil
	}
	r.threadPostCalled = true
	r.method = req.Method
	r.path = req.URL.Path
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		var payload struct {
			Name string                `json:"name"`
			Type discordgo.ChannelType `json:"type"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		r.threadName = payload.Name
		r.threadType = payload.Type
	}
	return &http.Response{
		StatusCode: r.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(r.body)),
	}, nil
}

func TestResolveBuildThread_SessionPaths(t *testing.T) {
	t.Parallel()
	loungeCfg := "system_channel: \"aerial-dev\"\nchannels:\n  lounge:\n    no_build_updates: true\n"

	tests := []struct {
		name           string
		agent          string
		httpStatus     int
		httpBody       string
		expectID       string
		expectCachedCh bool
	}{
		{name: "other agent without own sender falls back to channel", agent: "other-bot", httpStatus: http.StatusOK, httpBody: `{"id":"thread-sess-1","type":11,"name":"Build"}`, expectID: "1564150557705248879"},
		{name: "session creates thread and caches metadata", httpStatus: http.StatusOK, httpBody: `{"id":"thread-sess-1","type":11,"name":"Build"}`, expectID: "thread-sess-1", expectCachedCh: true},
		{name: "session empty channel ID falls back to channel", httpStatus: http.StatusOK, httpBody: `{"id":"","type":11}`, expectID: "1564150557705248879"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(cfgPath, []byte(loungeCfg), 0o600))

			t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
			d, err := NewDiscordWidgetDeliverer("", "", "azylman", nil, cfgPath)
			require.NoError(t, err)
			d.nowFn = func() time.Time { return t0 }
			d.channelResolver = func(target string) (string, error) {
				if target == "aerial-dev" {
					return "1564150557705248879", nil
				}
				return "", errors.New("not found")
			}
			sess, sErr := discordgo.New("Bot fake-token")
			require.NoError(t, sErr)
			sess.Client = &http.Client{Transport: &recordingThreadRoundTripper{status: tc.httpStatus, body: tc.httpBody}}
			d.session = sess
			d.agentSenders = map[string]DiscordWidgetSender{"aerial": sess}

			agent := tc.agent
			if agent == "" {
				agent = "aerial"
			}
			got, rErr := d.ResolveBuildThread(context.Background(), agent, "lounge", "Build")
			require.NoError(t, rErr)
			assert.Equal(t, tc.expectID, got)
			_, cached := d.getCachedChannelMeta("thread-sess-1", t0)
			assert.Equal(t, tc.expectCachedCh, cached)
		})
	}
}
