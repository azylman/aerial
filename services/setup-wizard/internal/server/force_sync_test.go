package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
)

func (f *fakeK8s) RestartRestateDeployment(_ context.Context, namespace, name string) error {
	f.restartRestateCalls = append(f.restartRestateCalls, [2]string{namespace, name})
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
