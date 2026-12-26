package mcp_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/mcp"
)

type uploadRequestEnvelope struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Method  string `json:"method"`
	Params  struct {
		Name      string         `json:"name"`
		Meta      map[string]any `json:"_meta"`
		Arguments struct {
			Files []struct {
				Name          string `json:"name"`
				MIMEType      string `json:"mimeType"`
				ContentBase64 string `json:"contentBase64"`
			} `json:"files"`
		} `json:"arguments"`
	} `json:"params"`
}

type jsonRPCErrorEnvelope struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Error   struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func makeUploadCallJSON(t *testing.T, id any, name string, args map[string]any, meta map[string]any) []byte {
	t.Helper()
	params := map[string]any{"name": name}
	if args != nil {
		params["arguments"] = args
	}
	if meta != nil {
		params["_meta"] = meta
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params":  params,
	}
	b, err := json.Marshal(payload)
	require.NoError(t, err)
	return b
}

func TestRewriteKernelFileUploadRequest_SingleAndMultiFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
	pngPath := filepath.Join(dir, "photo.png")
	require.NoError(t, os.WriteFile(pngPath, pngBytes, 0o600))

	// Extensionless file containing a PNG signature tests http.DetectContentType fallback.
	sniffPath := filepath.Join(dir, "blobdata")
	require.NoError(t, os.WriteFile(sniffPath, pngBytes, 0o600))

	reqBody := makeUploadCallJSON(
		t,
		42,
		"browser_file_upload",
		map[string]any{"paths": []string{pngPath, sniffPath}},
		map[string]any{"claudecode/toolUseId": "toolu_upload_1"},
	)

	rewritten, errResp := mcp.RewriteKernelFileUploadRequest("  KERNEL  ", reqBody)
	require.Nil(t, errResp)
	require.NotNil(t, rewritten)

	var env uploadRequestEnvelope
	require.NoError(t, json.Unmarshal(rewritten, &env))
	assert.Equal(t, "2.0", env.JSONRPC)
	assert.Equal(t, float64(42), env.ID)
	assert.Equal(t, "tools/call", env.Method)
	assert.Equal(t, "browser_file_upload", env.Params.Name)
	assert.Equal(t, "toolu_upload_1", env.Params.Meta["claudecode/toolUseId"])

	// Confirm the "paths" key itself was removed from params.arguments.
	var rawRoot map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rewritten, &rawRoot))
	var rawParams map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rawRoot["params"], &rawParams))
	var rawArgs map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rawParams["arguments"], &rawArgs))
	_, hasPaths := rawArgs["paths"]
	assert.False(t, hasPaths, "rewritten arguments must not contain paths key")

	require.Len(t, env.Params.Arguments.Files, 2)
	assert.Equal(t, "photo.png", env.Params.Arguments.Files[0].Name)
	assert.Equal(t, "image/png", env.Params.Arguments.Files[0].MIMEType)
	assert.Equal(t, base64.StdEncoding.EncodeToString(pngBytes), env.Params.Arguments.Files[0].ContentBase64)

	assert.Equal(t, "blobdata", env.Params.Arguments.Files[1].Name)
	assert.Equal(t, "image/png", env.Params.Arguments.Files[1].MIMEType)
	assert.Equal(t, base64.StdEncoding.EncodeToString(pngBytes), env.Params.Arguments.Files[1].ContentBase64)
}

func TestRewriteKernelFileUploadRequest_ExactSizeLimitAllowed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	exactPath := filepath.Join(dir, "exact.bin")
	exactBytes := bytes.Repeat([]byte{0x41}, 2621440)
	require.NoError(t, os.WriteFile(exactPath, exactBytes, 0o600))

	reqBody := makeUploadCallJSON(t, "exact-id", "browser_file_upload", map[string]any{"paths": []string{exactPath}}, nil)
	rewritten, errResp := mcp.RewriteKernelFileUploadRequest("kernel", reqBody)
	require.Nil(t, errResp)

	var env uploadRequestEnvelope
	require.NoError(t, json.Unmarshal(rewritten, &env))
	assert.Equal(t, "exact-id", env.ID)
	require.Len(t, env.Params.Arguments.Files, 1)
	assert.Equal(t, "exact.bin", env.Params.Arguments.Files[0].Name)
	decoded, err := base64.StdEncoding.DecodeString(env.Params.Arguments.Files[0].ContentBase64)
	require.NoError(t, err)
	assert.Len(t, decoded, 2621440)
}

func TestRewriteKernelFileUploadRequest_Passthrough(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		server string
		body   string
	}{
		{
			name:   "non-kernel server",
			server: "google",
			body:   `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"browser_file_upload","arguments":{"paths":["/tmp/a.png"]}}}`,
		},
		{
			name:   "other tool on kernel server",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"browser_click","arguments":{"paths":["/tmp/a.png"]}}}`,
		},
		{
			name:   "non tools/call method",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		},
		{
			name:   "empty paths array cancels file chooser",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"browser_file_upload","arguments":{"paths":[]}}}`,
		},
		{
			name:   "omitted paths cancels file chooser",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"browser_file_upload","arguments":{}}}`,
		},
		{
			name:   "null paths passes through",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"browser_file_upload","arguments":{"paths":null}}}`,
		},
		{
			name:   "omitted arguments passes through",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"browser_file_upload"}}`,
		},
		{
			name:   "null arguments passes through",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"browser_file_upload","arguments":null}}`,
		},
		{
			name:   "non-array paths passes through",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"browser_file_upload","arguments":{"paths":"/tmp/a.png"}}}`,
		},
		{
			name:   "malformed json passes through",
			server: "kernel",
			body:   `{bad json`,
		},
		{
			name:   "empty body passes through",
			server: "kernel",
			body:   ``,
		},
		{
			name:   "batch array passes through",
			server: "kernel",
			body:   `[{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"browser_file_upload","arguments":{"paths":["/tmp/a.png"]}}}]`,
		},
		{
			name:   "malformed params passes through",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":"oops"}`,
		},
		{
			name:   "malformed arguments passes through",
			server: "kernel",
			body:   `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"browser_file_upload","arguments":"oops"}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, errResp := mcp.RewriteKernelFileUploadRequest(tc.server, []byte(tc.body))
			assert.Nil(t, errResp)
			assert.Equal(t, tc.body, string(got))
		})
	}
}

func TestRewriteKernelFileUploadRequest_ValidationErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	missingPath := filepath.Join(dir, "does-not-exist.png")
	subDir := filepath.Join(dir, "subdir")
	require.NoError(t, os.Mkdir(subDir, 0o700))

	fifoPath := filepath.Join(dir, "pipe.fifo")
	require.NoError(t, syscall.Mkfifo(fifoPath, 0o600))

	oversizePath := filepath.Join(dir, "too-big.bin")
	require.NoError(t, os.WriteFile(oversizePath, make([]byte, 2621441), 0o600))

	partOnePath := filepath.Join(dir, "part1.bin")
	require.NoError(t, os.WriteFile(partOnePath, make([]byte, 1500000), 0o600))
	partTwoPath := filepath.Join(dir, "part2.bin")
	require.NoError(t, os.WriteFile(partTwoPath, make([]byte, 1200000), 0o600))

	escapeLink := filepath.Join(dir, "escape.txt")
	require.NoError(t, os.Symlink("/etc/passwd", escapeLink))

	dotConfigFile := filepath.Join(dir, ".config", "link-cli-nodejs", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(dotConfigFile), 0o700))
	require.NoError(t, os.WriteFile(dotConfigFile, []byte(`{"token":"secret"}`), 0o600))

	dotClaudeCreds := filepath.Join(dir, ".claude", ".credentials.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(dotClaudeCreds), 0o700))
	require.NoError(t, os.WriteFile(dotClaudeCreds, []byte(`{"token":"secret"}`), 0o600))

	dotCodexAuth := filepath.Join(dir, ".codex", "auth.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(dotCodexAuth), 0o700))
	require.NoError(t, os.WriteFile(dotCodexAuth, []byte(`{"token":"secret"}`), 0o600))

	dotGeminiToken := filepath.Join(dir, ".gemini", "antigravity-cli", "antigravity-oauth-token")
	require.NoError(t, os.MkdirAll(filepath.Dir(dotGeminiToken), 0o700))
	require.NoError(t, os.WriteFile(dotGeminiToken, []byte("secret"), 0o600))

	dotMuseAuth := filepath.Join(dir, ".muse", "auth.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(dotMuseAuth), 0o700))
	require.NoError(t, os.WriteFile(dotMuseAuth, []byte(`{"token":"secret"}`), 0o600))

	dotEnvFile := filepath.Join(dir, ".env.local")
	require.NoError(t, os.WriteFile(dotEnvFile, []byte("SECRET=1"), 0o600))

	deniedTargetLink := filepath.Join(dir, "innocent.png")
	require.NoError(t, os.Symlink(dotConfigFile, deniedTargetLink))

	tests := []struct {
		name    string
		id      any
		paths   []any
		wantSub string
	}{
		{name: "missing file", id: 1, paths: []any{missingPath}, wantSub: "cannot access"},
		{name: "directory path", id: 2, paths: []any{subDir}, wantSub: "directory"},
		{name: "non-regular file fifo", id: 3, paths: []any{fifoPath}, wantSub: "not a regular file"},
		{name: "non-string path entry", id: 4, paths: []any{123}, wantSub: "must be a string"},
		{name: "empty path entry", id: 5, paths: []any{"   "}, wantSub: "must not be empty"},
		{name: "relative path rejected", id: 6, paths: []any{"relative/file.png"}, wantSub: "must be an absolute path"},
		{name: "path outside allowed roots rejected", id: 7, paths: []any{"/etc/passwd"}, wantSub: "outside allowed upload directories"},
		{name: "traversal escaping allowed root rejected", id: 8, paths: []any{"/tmp/../etc/passwd"}, wantSub: "outside allowed upload directories"},
		{name: "symlink escaping allowed root rejected", id: 9, paths: []any{escapeLink}, wantSub: "outside allowed upload directories"},
		{name: "single file exceeds 2.5 MiB cap", id: "big-1", paths: []any{oversizePath}, wantSub: "2621440"},
		{name: "cumulative files exceed 2.5 MiB cap", id: "big-2", paths: []any{partOnePath, partTwoPath}, wantSub: "2621440"},
		{name: "regular file under .config rejected", id: 10, paths: []any{dotConfigFile}, wantSub: "restricted credential or configuration location"},
		{name: "regular file under .claude rejected", id: 11, paths: []any{dotClaudeCreds}, wantSub: "restricted credential or configuration location"},
		{name: "regular file under .codex rejected", id: 12, paths: []any{dotCodexAuth}, wantSub: "restricted credential or configuration location"},
		{name: "regular file under .gemini rejected", id: 13, paths: []any{dotGeminiToken}, wantSub: "restricted credential or configuration location"},
		{name: "regular file under .muse rejected", id: 14, paths: []any{dotMuseAuth}, wantSub: "restricted credential or configuration location"},
		{name: "dotenv file rejected", id: 15, paths: []any{dotEnvFile}, wantSub: "restricted credential or configuration location"},
		{name: "symlink targeting .config file rejected", id: 16, paths: []any{deniedTargetLink}, wantSub: "restricted credential or configuration location"},
		{name: "real brain .config path rejected", id: 17, paths: []any{"/data/brain/discord/.config/link-cli-nodejs/config.json"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime .codex auth path rejected", id: 18, paths: []any{"/data/runtimes/discord/.codex/auth.json"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime .gemini oauth token rejected", id: 19, paths: []any{"/data/runtimes/discord/.gemini/antigravity-cli/antigravity-oauth-token"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime .gemini mcp oauth tokens rejected", id: 20, paths: []any{"/data/runtimes/discord/.gemini/antigravity-cli/mcp_oauth_tokens.json"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime turn_env sa-token rejected", id: 21, paths: []any{"/data/runtimes/discord/.gemini/turn_env/sa-token"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime .local muse path rejected", id: 22, paths: []any{"/data/runtimes/discord/.local/share/muse/sessions.json"}, wantSub: "restricted credential or configuration location"},
		{name: "real brain .system_generated transcript rejected", id: 23, paths: []any{"/data/brain/conv-1/.system_generated/logs/transcript.jsonl"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime brain .config traversal rejected", id: 24, paths: []any{"/data/runtimes/discord/.gemini/antigravity-cli/brain/discord/.config/link-cli-nodejs/config.json"}, wantSub: "restricted credential or configuration location"},
		{name: "real runtime brain dir without file rejected", id: 25, paths: []any{"/data/runtimes/discord/.gemini/antigravity-cli/brain/conv-1"}, wantSub: "restricted credential or configuration location"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reqBody := makeUploadCallJSON(t, tc.id, "browser_file_upload", map[string]any{"paths": tc.paths}, nil)
			rewritten, errResp := mcp.RewriteKernelFileUploadRequest("kernel", reqBody)
			assert.Nil(t, rewritten)
			require.NotNil(t, errResp)

			var errEnv jsonRPCErrorEnvelope
			require.NoError(t, json.Unmarshal(errResp, &errEnv))
			assert.Equal(t, "2.0", errEnv.JSONRPC)
			assert.Equal(t, -32602, errEnv.Error.Code)
			assert.Contains(t, errEnv.Error.Message, tc.wantSub)
			switch want := tc.id.(type) {
			case int:
				assert.Equal(t, float64(want), errEnv.ID)
			default:
				assert.Equal(t, want, errEnv.ID)
			}
		})
	}
}

func TestRewriteKernelFileUploadRequest_MissingIDOnError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	reqBody := []byte(`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"browser_file_upload","arguments":{"paths":["` + filepath.Join(dir, "missing.txt") + `"]}}}`)
	rewritten, errResp := mcp.RewriteKernelFileUploadRequest("kernel", reqBody)
	assert.Nil(t, rewritten)
	require.NotNil(t, errResp)

	var errEnv jsonRPCErrorEnvelope
	require.NoError(t, json.Unmarshal(errResp, &errEnv))
	assert.Nil(t, errEnv.ID)
	assert.Equal(t, -32602, errEnv.Error.Code)
}

func TestRewriteKernelFileUploadRequest_UnreadableFile(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 000 read restrictions")
	}
	dir := t.TempDir()
	unreadablePath := filepath.Join(dir, "secret.txt")
	require.NoError(t, os.WriteFile(unreadablePath, []byte("nope"), 0o600))
	require.NoError(t, os.Chmod(unreadablePath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(unreadablePath, 0o600) })

	reqBody := makeUploadCallJSON(t, 99, "browser_file_upload", map[string]any{"paths": []string{unreadablePath}}, nil)
	rewritten, errResp := mcp.RewriteKernelFileUploadRequest("kernel", reqBody)
	assert.Nil(t, rewritten)
	require.NotNil(t, errResp)

	var errEnv jsonRPCErrorEnvelope
	require.NoError(t, json.Unmarshal(errResp, &errEnv))
	assert.Equal(t, float64(99), errEnv.ID)
	assert.Equal(t, -32602, errEnv.Error.Code)
	assert.Contains(t, errEnv.Error.Message, "cannot open")
}
