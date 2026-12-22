package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func (f *fakeK8s) ForceSyncExternalSecret(_ context.Context, namespace, name string) error {
	f.forceSyncCalls = append(f.forceSyncCalls, [2]string{namespace, name})
	f.forceSyncEvents = append(f.forceSyncEvents, "force-sync:"+name)
	if f.forceSyncErr != nil {
		return f.forceSyncErr
	}
	return f.err
}

func (f *fakeK8s) GetExternalSecretStatus(_ context.Context, _, name string) (k8sboot.ExternalSecretStatus, bool, error) {
	f.esStatusCalls++
	f.forceSyncEvents = append(f.forceSyncEvents, fmt.Sprintf("status:%s#%d", name, f.esStatusCalls))
	if f.esStatusErr != nil {
		return k8sboot.ExternalSecretStatus{}, false, f.esStatusErr
	}
	if f.esStatusMissing {
		return k8sboot.ExternalSecretStatus{}, false, nil
	}
	if len(f.esStatuses) > 0 {
		idx := min(f.esStatusCalls-1, len(f.esStatuses)-1)
		return f.esStatuses[idx], true, nil
	}
	return k8sboot.ExternalSecretStatus{
		Ready:       true,
		RefreshTime: time.Unix(int64(1700000000+f.esStatusCalls), 0).UTC(),
	}, true, nil
}

func (f *fakeK8s) RestartRestateDeployment(_ context.Context, namespace, name string) error {
	f.restartRestateCalls = append(f.restartRestateCalls, [2]string{namespace, name})
	f.forceSyncEvents = append(f.forceSyncEvents, "restart:"+name)
	if f.restartRestateErr != nil {
		return f.restartRestateErr
	}
	return f.err
}

func TestServer_ForceSyncExternalSecrets_Helper(t *testing.T) {
	t.Parallel()

	t.Run("deduplicates and skips empty names in order", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		s := NewServer(Deps{K8s: k8s})

		s.forceSyncExternalSecrets(t.Context(), "eri-secret", "", "  ", "shared-secrets", "eri-secret", "synapse-secret")
		assert.Equal(t, [][2]string{
			{"default", "eri-secret"},
			{"default", "shared-secrets"},
			{"default", "synapse-secret"},
		}, k8s.forceSyncCalls)
		assert.Equal(t, [][2]string{
			{"default", "eri-restate"},
		}, k8s.restartRestateCalls)
	})

	t.Run("no-ops cleanly when K8s is nil", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{})
		s.forceSyncExternalSecrets(t.Context(), "eri-secret")
		s.forceSyncExternalSecretsForKeys(t.Context(), "DISCORD_BOT_TOKEN")
	})

	t.Run("continues syncing remaining targets on error and skips restart on failed sync", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{forceSyncErr: errors.New("not found")}
		s := NewServer(Deps{K8s: k8s})

		s.forceSyncExternalSecrets(t.Context(), "eri-secret", "shared-secrets")
		assert.Equal(t, [][2]string{
			{"default", "eri-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
		assert.Empty(t, k8s.restartRestateCalls)
	})

	t.Run("continues syncing remaining targets when restart fails", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{restartRestateErr: errors.New("forbidden")}
		s := NewServer(Deps{K8s: k8s})

		s.forceSyncExternalSecrets(t.Context(), "eri-secret", "shared-secrets")
		assert.Equal(t, [][2]string{
			{"default", "eri-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
		assert.Equal(t, [][2]string{
			{"default", "eri-restate"},
		}, k8s.restartRestateCalls)
	})

	t.Run("waits for delayed refreshTime advance before restarting", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
		t1 := t0.Add(2 * time.Second)
		k8s := &fakeK8s{
			esStatuses: []k8sboot.ExternalSecretStatus{
				{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-old"},
				{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-old"},
				{Ready: false, RefreshTime: t1, SyncedResourceVersion: "1-new"},
				{Ready: true, RefreshTime: t1, SyncedResourceVersion: "1-new"},
			},
		}
		s := NewServer(Deps{K8s: k8s})

		s.forceSyncExternalSecrets(t.Context(), "eri-secret", "shared-secrets")
		assert.Equal(t, []string{
			"status:eri-secret#1",
			"force-sync:eri-secret",
			"status:eri-secret#2",
			"status:eri-secret#3",
			"status:eri-secret#4",
			"restart:eri-restate",
			"force-sync:shared-secrets",
		}, k8s.forceSyncEvents)
		assert.Equal(t, [][2]string{{"default", "eri-restate"}}, k8s.restartRestateCalls)
	})

	t.Run("skips restart and continues when refresh wait times out", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
		k8s := &fakeK8s{
			esStatuses: []k8sboot.ExternalSecretStatus{
				{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-stale"},
			},
		}
		s := NewServer(Deps{K8s: k8s})
		ctx, cancel := context.WithTimeout(t.Context(), 320*time.Millisecond)
		defer cancel()

		s.forceSyncExternalSecrets(ctx, "eri-secret", "shared-secrets")
		assert.Empty(t, k8s.restartRestateCalls)
		assert.Equal(t, [][2]string{
			{"default", "eri-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})
}

func TestServer_ExternalSecretRefreshWait(t *testing.T) {
	t.Parallel()

	t.Run("accepts same-second refresh when syncedResourceVersion changes", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
		assert.False(t, externalSecretRefreshed(
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-old"},
			true,
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-old"},
			t0,
		))
		assert.True(t, externalSecretRefreshed(
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-old"},
			true,
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-new"},
			t0,
		))
		assert.False(t, externalSecretRefreshed(
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: t0, SyncedResourceVersion: "1-old"},
			true,
			k8sboot.ExternalSecretStatus{Ready: false, RefreshTime: t0.Add(time.Second), SyncedResourceVersion: "1-new"},
			t0,
		))
	})

	t.Run("falls back to syncRequestedAt when baseline read failed", func(t *testing.T) {
		t.Parallel()
		syncAt := time.Date(2026, 12, 22, 6, 0, 10, 400_000_000, time.UTC)
		assert.False(t, externalSecretRefreshed(
			k8sboot.ExternalSecretStatus{},
			false,
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: time.Date(2026, 12, 22, 6, 0, 9, 0, time.UTC)},
			syncAt,
		))
		assert.True(t, externalSecretRefreshed(
			k8sboot.ExternalSecretStatus{},
			false,
			k8sboot.ExternalSecretStatus{Ready: true, RefreshTime: time.Date(2026, 12, 22, 6, 0, 10, 0, time.UTC)},
			syncAt,
		))
	})

	t.Run("returns error when externalsecret status errors or is missing until timeout", func(t *testing.T) {
		t.Parallel()
		k8sErr := &fakeK8s{esStatusErr: errors.New("api unavailable")}
		sErr := NewServer(Deps{K8s: k8sErr})
		err := sErr.waitForExternalSecretRefresh(t.Context(), "default", "eri-secret", k8sboot.ExternalSecretStatus{}, true, time.Now().UTC(), 25*time.Millisecond, 5*time.Millisecond)
		require.ErrorContains(t, err, "api unavailable")

		k8sMissing := &fakeK8s{esStatusMissing: true}
		sMissing := NewServer(Deps{K8s: k8sMissing})
		err = sMissing.waitForExternalSecretRefresh(t.Context(), "default", "eri-secret", k8sboot.ExternalSecretStatus{}, true, time.Now().UTC(), 25*time.Millisecond, 5*time.Millisecond)
		require.ErrorContains(t, err, "not found")
	})

	t.Run("still syncs and skips restart when baseline and polls fail", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{esStatusErr: errors.New("temporary blip")}
		s := NewServer(Deps{K8s: k8s})
		ctx, cancel := context.WithTimeout(t.Context(), 320*time.Millisecond)
		defer cancel()

		s.forceSyncExternalSecrets(ctx, "eri-secret")
		assert.Equal(t, [][2]string{{"default", "eri-secret"}}, k8s.forceSyncCalls)
		assert.Empty(t, k8s.restartRestateCalls)
	})
}

func TestServer_SeedBootstrapSecrets_ForceSyncExternalSecrets(t *testing.T) {
	t.Parallel()

	t.Run("bootstrap deduplicates discord and github app external secrets", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
		})

		s.seedBootstrapSecretsInInfisical(t.Context(), map[string][]byte{
			"DISCORD_BOT_TOKEN":      []byte("bot-tok"),
			"GITHUB_APP_PRIVATE_KEY": []byte("pem-key"),
		})
		assert.Equal(t, [][2]string{
			{"default", "synapse-secret"},
			{"default", "eri-secret"},
			{"default", "discord-mcp-secret"},
			{"default", "shared-secrets"},
			{"default", "git-sync-secret"},
			{"default", "coven-secret"},
			{"default", "vanadis-secret"},
			{"default", "setup-wizard-github-app"},
		}, k8s.forceSyncCalls)
	})

	t.Run("discord verify triggers force-sync for discord token secrets", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
			Discord: &fakeDiscord{
				id: discordbot.BotIdentity{ID: "123", Username: "aerial"},
			},
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]any{
			"bot_token": "bot-tok",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, [][2]string{
			{"default", "synapse-secret"},
			{"default", "eri-secret"},
			{"default", "discord-mcp-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})
}
