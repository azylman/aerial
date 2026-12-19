package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeEnvTargetID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "empty id", id: "", want: ""},
		{name: "whitespace only", id: "   ", want: ""},
		{name: "discord target with whitespace", id: "  discord-9876543210  ", want: "9876543210"},
		{name: "pooled worker target without discord prefix", id: "discord:worker-0", want: ""},
		{name: "colon target with discord suffix", id: "kiosk:discord-123", want: "123"},
		{name: "colon target with invalid suffix", id: "kiosk:foo-123", want: ""},
		{name: "ephemeral worker target", id: "ephemeral:worker-0", want: ""},
		{name: "worker target ignored", id: "worker-pool-1", want: ""},
		{name: "heartbeat target ignored", id: "heartbeat-tick", want: ""},
		{name: "dispatch target ignored", id: "dispatch-job", want: ""},
		{name: "vanadis target ignored", id: "vanadis-chunk", want: ""},
		{name: "raw numeric discord id", id: "1234567890", want: "1234567890"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NormalizeEnvTargetID(tc.id)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestFormatTurnEnvFileContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		targetID       string
		vanadisChunkID string
		saTokenPath    string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:           "populated target and chunk with opt-out guard",
			targetID:       "discord-123456",
			vanadisChunkID: "build-1-chunk-2",
			wantContains: []string{
				"if [ \"${AERIAL_NO_VANADIS_CHUNK:-0}\" != \"1\" ]; then\n" +
					"export AERIAL_VANADIS_CHUNK_ID='build-1-chunk-2'\n" +
					"export VANADIS_CHUNK_ID='build-1-chunk-2'\n" +
					"else\n" +
					"unset AERIAL_VANADIS_CHUNK_ID\n" +
					"unset VANADIS_CHUNK_ID\n" +
					"fi\n",
			},
		},
		{name: "empty target and chunk unsets vanadis chunk id", wantContains: []string{"unset VANADIS_CHUNK_ID\n"}, wantNotContain: []string{"export AERIAL_TARGET_ID"}},
		{
			name: "escaping single quotes preserves vanadis chunk id", targetID: "foo'bar", vanadisChunkID: "chunk'escaped'test",
			wantContains: []string{"export VANADIS_CHUNK_ID='chunk'\\''escaped'\\''test'\n"},
		},
		{
			name: "exports AERIAL_SA_TOKEN_PATH when provided", targetID: "discord-123", saTokenPath: "/data/runtimes/discord/.gemini/turn_env/sa-token",
			wantContains: []string{"export AERIAL_SA_TOKEN_PATH='/data/runtimes/discord/.gemini/turn_env/sa-token'\n"},
		},
		{name: "omits AERIAL_SA_TOKEN_PATH when blank", targetID: "discord-123", saTokenPath: "   ", wantNotContain: []string{"AERIAL_SA_TOKEN_PATH"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatTurnEnvFileContent(tc.targetID, tc.vanadisChunkID, tc.saTokenPath)
			for _, exp := range tc.wantContains {
				assert.Contains(t, got, exp)
			}
			for _, unexpected := range tc.wantNotContain {
				assert.NotContains(t, got, unexpected)
			}
		})
	}
}

func TestFormatToolProfileEnvLines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		profile string
		allowed string
		want    string
	}{
		{
			name: "empty profile unsets both vars",
			want: "unset ERI_TOOL_PROFILE\nunset ERI_TOOL_PROFILE_ALLOWED\n",
		},
		{
			name:    "active profile exports both vars even when allowlist is empty",
			profile: "readonly_social",
			allowed: "",
			want:    "export ERI_TOOL_PROFILE='readonly_social'\nexport ERI_TOOL_PROFILE_ALLOWED=''\n",
		},
		{
			name:    "escapes single quotes in profile and allowlist",
			profile: "ro'1",
			allowed: "a'b,c",
			want:    "export ERI_TOOL_PROFILE='ro'\\''1'\nexport ERI_TOOL_PROFILE_ALLOWED='a'\\''b,c'\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatToolProfileEnvLines(tc.profile, tc.allowed))
		})
	}
}

type syncTurnSATokenCase struct {
	name      string
	srcToken  string
	missing   bool
	emptyDest bool
	blockDest bool
	wantToken string
	wantErr   bool
}

func runSyncTurnSATokenCase(t *testing.T, tc syncTurnSATokenCase) {
	t.Helper()
	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "src-token")
	if !tc.missing {
		require.NoError(t, os.WriteFile(srcPath, []byte(tc.srcToken), 0o600), "write src")
	}
	destPath := filepath.Join(tmp, "turn_env", "sa-token")
	if tc.emptyDest {
		destPath = "   "
	} else if tc.blockDest {
		blocker := filepath.Join(tmp, "blocker")
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600), "write blocker")
		destPath = filepath.Join(blocker, "sa-token")
	}

	gotPath, err := SyncTurnSATokenFile(srcPath, destPath)
	require.Equal(t, tc.wantErr, err != nil, "SyncTurnSATokenFile() error = %v", err)
	if tc.wantErr || tc.wantToken == "" {
		if !tc.wantErr {
			assert.Empty(t, gotPath, "gotPath")
		}
		return
	}
	assert.Equal(t, destPath, gotPath, "gotPath")
	data, readErr := os.ReadFile(destPath)
	require.NoError(t, readErr, "read dest")
	assert.Equal(t, tc.wantToken, string(data), "dest content")
}

func TestSyncTurnSATokenFile(t *testing.T) {
	t.Parallel()
	tests := []syncTurnSATokenCase{
		{
			name:      "syncs trimmed token",
			srcToken:  "  eyJhbGciOiJSUzI1NiJ9.token  \n",
			wantToken: "eyJhbGciOiJSUzI1NiJ9.token\n",
		},
		{name: "returns empty without error when source missing", missing: true},
		{name: "returns empty without error when source blank", srcToken: "   \n\t "},
		{name: "returns empty without error when dest path blank", srcToken: "valid-token", emptyDest: true},
		{
			name:      "returns error when destination parent is blocked by file",
			srcToken:  "valid-token",
			blockDest: true,
			wantErr:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSyncTurnSATokenCase(t, tc)
		})
	}
}
