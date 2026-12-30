package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDesktopService_WizardSummaryAndSnapshotEvents(t *testing.T) {
	t.Parallel()

	payload := `{
		"mode": "day2",
		"mode_info": {"config_repo_url": "git@github.com:example/aerial-config.git"},
		"discord_channel": {"id": "123456789012345678", "name": "general", "guild_id": "987654321098765432"},
		"discord_bot": {"id": "111111111111111111", "username": "aerial-bot"},
		"configured_keys": {
			"DISCORD_BOT_TOKEN": true,
			"GITHUB_APP_PRIVATE_KEY": true,
			"ANTHROPIC_API_KEY": true,
			"OPENAI_API_KEY": true,
			"TAILSCALE_AUTHKEY": true,
			"HA_TOKEN": true,
			"BLUESKY_APP_PASSWORD": true,
			"X_OAUTH_CLIENT_SECRET": true,
			"TWILIO_AUTH_TOKEN": true
		},
		"google_oauth_connected": true
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)

	driver := &fakeVMDriver{
		status:    vm.VMStatus{State: vm.VMStateRunning},
		wizardURL: srv.URL + "/?token=abc",
	}
	prefsStore := &fakePrefsStore{}
	emitter := &recordingEmitter{}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:     driver,
		HTTPClient: srv.Client(),
		PrefsStore: prefsStore,
		Emitter:    emitter,
	})
	require.NoError(t, err)

	_, err = svc.Status(t.Context())
	require.NoError(t, err)

	snap := svc.Snapshot()
	assert.True(t, snap.SetupComplete)
	assert.Equal(t, "https://github.com/example/aerial-config", snap.ConfigRepoURL)
	assert.Equal(t, "https://github.com/example/aerial-config", prefsStore.prefs.ConfigRepoURL)
	require.NotNil(t, snap.Wizard)
	assert.Equal(t, "discord://discord.com/channels/987654321098765432/123456789012345678", snap.Wizard.DiscordChannelURL)
	assert.Equal(t, "https://discord.com/channels/987654321098765432/123456789012345678", snap.Wizard.DiscordWebURL)
	assert.Equal(t, "general", snap.Wizard.DiscordChannelName)
	assert.Equal(t, []string{
		"Discord",
		"GitHub",
		"AI Engine",
		"Tailscale",
		"Google",
		"Home Assistant",
		"Bluesky",
		"X",
		"Phone",
	}, snap.Wizard.ConnectedApps)

	snapshotEvents := 0
	for _, ev := range emitter.Snapshot() {
		if ev.name == EventVMSnapshot {
			snapshotEvents++
		}
	}
	assert.Equal(t, 1, snapshotEvents)

	// Calling Status again with identical summary should not re-emit vm:snapshot.
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	snapshotEvents = 0
	for _, ev := range emitter.Snapshot() {
		if ev.name == EventVMSnapshot {
			snapshotEvents++
		}
	}
	assert.Equal(t, 1, snapshotEvents)

	// Stopping the VM preserves the persisted ConfigRepoURL in snapshots.
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateStopped}
	driver.mu.Unlock()
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/example/aerial-config", svc.Snapshot().ConfigRepoURL)

	// Reset clears ConfigRepoURL in both memory and PrefsStore and emits a new snapshot.
	require.NoError(t, svc.Reset(t.Context()))
	assert.Empty(t, svc.Snapshot().ConfigRepoURL)
	assert.Empty(t, prefsStore.prefs.ConfigRepoURL)
}

func TestDesktopService_OpenDiscordAndConnections(t *testing.T) {
	t.Parallel()

	t.Run("tries discord:// first then falls back to https://", func(t *testing.T) {
		t.Parallel()
		var attempts []string
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{
				status:    vm.VMStatus{State: vm.VMStateRunning},
				wizardURL: "http://127.0.0.1:30090/?token=test",
			},
			OpenBrowser: func(u string) error {
				attempts = append(attempts, u)
				if strings.HasPrefix(u, "discord://") {
					return errors.New("no handler for discord://")
				}
				return nil
			},
		})
		require.NoError(t, err)

		svc.mu.Lock()
		svc.wizardSummary = &WizardSummary{
			DiscordChannelURL: "discord://discord.com/channels/987654321098765432/123456789012345678",
			DiscordWebURL:     "https://discord.com/channels/987654321098765432/123456789012345678",
		}
		svc.mu.Unlock()

		got, err := svc.OpenDiscord(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "https://discord.com/channels/987654321098765432/123456789012345678", got)
		assert.Equal(t, []string{
			"discord://discord.com/channels/987654321098765432/123456789012345678",
			"https://discord.com/channels/987654321098765432/123456789012345678",
		}, attempts)
	})

	t.Run("falls back to default Discord URL when summary URLs are invalid", func(t *testing.T) {
		t.Parallel()
		var opened string
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:      &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
			OpenBrowser: func(u string) error { opened = u; return nil },
		})
		require.NoError(t, err)

		svc.mu.Lock()
		svc.wizardSummary = &WizardSummary{
			DiscordChannelURL: "javascript:alert(1)",
			DiscordWebURL:     "https://evil.example/channels/123/456",
		}
		svc.mu.Unlock()

		got, err := svc.OpenDiscord(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "https://discord.com/channels/@me", got)
		assert.Equal(t, "https://discord.com/channels/@me", opened)
	})

	t.Run("OpenConnections delegates to OpenSetupWizard", func(t *testing.T) {
		t.Parallel()
		var opened string
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{
				status:    vm.VMStatus{State: vm.VMStateRunning},
				wizardURL: "http://127.0.0.1:30090/?token=test",
			},
			OpenBrowser: func(u string) error { opened = u; return nil },
		})
		require.NoError(t, err)

		got, err := svc.OpenConnections(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "http://127.0.0.1:30090/?token=test", got)
		assert.Equal(t, "http://127.0.0.1:30090/?token=test", opened)
	})
}

func TestNormalizeConfigRepoURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "https clean", raw: "https://github.com/example/aerial-config", want: "https://github.com/example/aerial-config"},
		{name: "https with git suffix and slash", raw: "  https://github.com/example/aerial-config.git/  ", want: "https://github.com/example/aerial-config"},
		{name: "ssh URL", raw: "ssh://git@github.com/example/aerial-config.git", want: "https://github.com/example/aerial-config"},
		{name: "ssh URL with port", raw: "ssh://git@github.com:22/example/aerial-config.git", want: "https://github.com/example/aerial-config"},
		{name: "scp git remote", raw: "git@github.com:example/aerial-config.git", want: "https://github.com/example/aerial-config"},
		{name: "scp git remote without suffix", raw: "git@gitlab.example.com:team/aerial-config", want: "https://gitlab.example.com/team/aerial-config"},
		{name: "rejects http", raw: "http://github.com/example/aerial-config", want: ""},
		{name: "rejects https userinfo", raw: "https://user:pass@github.com/example/aerial-config", want: ""},
		{name: "rejects query string", raw: "https://github.com/example/aerial-config?tab=readme", want: ""},
		{name: "rejects fragment", raw: "https://github.com/example/aerial-config#top", want: ""},
		{name: "rejects bare host", raw: "https://github.com/", want: ""},
		{name: "rejects javascript", raw: "javascript:alert(1)", want: ""},
		{name: "rejects empty", raw: "   ", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, normalizeConfigRepoURL(tc.raw))
		})
	}
}

func TestDeriveConnectedApps_Cloudflared(t *testing.T) {
	t.Parallel()

	apps := deriveConnectedApps(wizardStatusResponse{
		ConfiguredKeys: map[string]bool{"CLOUDFLARED_TUNNEL_TOKEN": true},
	})
	assert.Equal(t, []string{"Cloudflare Tunnel"}, apps)
}
