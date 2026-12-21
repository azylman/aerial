package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func TestParseAgyModelsOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want []ModelOption
	}{
		{
			name: "empty output",
			raw:  "   \n\t\n",
			want: []ModelOption{},
		},
		{
			name: "strips spinner prefixes ANSI codes headers and duplicates",
			raw: "\r⠋ Fetching available models...\r\x1b[2K\r" +
				"Available models:\n" +
				"ID                             DISPLAY NAME\n" +
				"---------------------------------------------\n" +
				"\r⠙ Fetching...\rgemini-4-neon-medium           Gemini 4 Neon (Medium)\n" +
				"\x1b[32mgemini-4-neon-high\x1b[0m             Gemini 4 Neon (High)\n" +
				"gemini-4-neon-medium           Gemini 4 Neon (Medium)\n" +
				"   \n" +
				"# comment line\n",
			want: []ModelOption{
				{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"},
				{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)"},
			},
		},
		{
			name: "ignores single column lines and ellipsis status",
			raw: "Fetching available models...\n" +
				"orphan-token\n" +
				"gemini-3.8-flash-low   Gemini 3.8 Flash (Low)\n",
			want: []ModelOption{
				{ID: "gemini-3.8-flash-low", DisplayName: "Gemini 3.8 Flash (Low)"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ParseAgyModelsOutput(tc.raw)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseJSONOrTabularModelsOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want []ModelOption
	}{
		{
			name: "empty output",
			raw:  "",
			want: []ModelOption{},
		},
		{
			name: "json array of objects with display_name and deduplication",
			raw:  `[{"id":"llama-4-maverick","display_name":"Llama 4 Maverick"},{"id":"llama-4-maverick","display_name":"Duplicate"},{"id":"llama-4-scout","label":"Llama 4 Scout"}]`,
			want: []ModelOption{
				{ID: "llama-4-maverick", DisplayName: "Llama 4 Maverick"},
				{ID: "llama-4-scout", DisplayName: "Llama 4 Scout"},
			},
		},
		{
			name: "json envelope with models array",
			raw:  `{"models":[{"id":"muse-fast","name":"Muse Fast"},{"id":"muse-pro"}]}`,
			want: []ModelOption{
				{ID: "muse-fast", DisplayName: "Muse Fast"},
				{ID: "muse-pro", DisplayName: "muse-pro"},
			},
		},
		{
			name: "json envelope with data array",
			raw:  `{"data":[{"name":"model-a"}]}`,
			want: []ModelOption{
				{ID: "model-a", DisplayName: "model-a"},
			},
		},
		{
			name: "json string array",
			raw:  `["claude-sonnet-4-6","claude-opus-4-6","claude-sonnet-4-6"]`,
			want: []ModelOption{
				{ID: "claude-sonnet-4-6", DisplayName: "claude-sonnet-4-6"},
				{ID: "claude-opus-4-6", DisplayName: "claude-opus-4-6"},
			},
		},
		{
			name: "tabular two-column fallback",
			raw:  "MODEL   NAME\nllama-4-maverick   Llama 4 Maverick\n",
			want: []ModelOption{
				{ID: "llama-4-maverick", DisplayName: "Llama 4 Maverick"},
			},
		},
		{
			name: "single-column tabular fallback",
			raw:  "ID\n\ngpt-5.4\ngpt-5.4-mini\ngpt-5.4\n# comment\n",
			want: []ModelOption{
				{ID: "gpt-5.4", DisplayName: "gpt-5.4"},
				{ID: "gpt-5.4-mini", DisplayName: "gpt-5.4-mini"},
			},
		},
		{
			name: "empty json object returns empty",
			raw:  `{}`,
			want: []ModelOption{},
		},
		{
			name: "json string array with blanks",
			raw:  `["", "  ", "model-x"]`,
			want: []ModelOption{{ID: "model-x", DisplayName: "model-x"}},
		},
		{
			name: "json object array skips blank ids",
			raw:  `[{"id":"","name":""},{"id":"m1","display_name":"M1"}]`,
			want: []ModelOption{{ID: "m1", DisplayName: "M1"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ParseJSONOrTabularModelsOutput(tc.raw)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestModelDiscoverer_AgyTTLCaching(t *testing.T) {
	t.Parallel()

	cfg := config.NewFromData(&config.ConfigData{
		Engine: config.EngineAgy,
		AgyBin: "/usr/local/bin/agy",
	})

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	var gotBin string
	var gotArgs []string
	var gotEnv []string

	d := NewModelDiscoverer(cfg, "/ephemeral", "/discord", []string{"PATH=/usr/bin", "HOME=/wrong"})
	d.nowFn = func() time.Time { return now }
	d.execFn = func(_ context.Context, bin string, args []string, env []string) ([]byte, error) {
		calls.Add(1)
		gotBin = bin
		gotArgs = append([]string(nil), args...)
		gotEnv = append([]string(nil), env...)
		return []byte("\r⠋ Fetching...\rgemini-4-neon-medium   Gemini 4 Neon (Medium)\n"), nil
	}

	first := d.Discover(t.Context())
	assert.Equal(t, config.EngineAgy, first.Engine)
	assert.Equal(t, []ModelOption{{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"}}, first.Models)
	assert.Equal(t, "/usr/local/bin/agy", gotBin)
	assert.Equal(t, []string{"models"}, gotArgs)
	assert.Contains(t, gotEnv, "HOME=/ephemeral")
	assert.Equal(t, int32(1), calls.Load())

	// Within TTL: cached result returned without invoking CLI again.
	now = now.Add(9 * time.Minute)
	second := d.Discover(t.Context())
	assert.Equal(t, first, second)
	assert.Equal(t, int32(1), calls.Load())

	// Past TTL: CLI is invoked again.
	now = now.Add(2 * time.Minute)
	third := d.Discover(t.Context())
	assert.Equal(t, first, third)
	assert.Equal(t, int32(2), calls.Load())
}

func TestModelDiscoverer_MuseFallbackToTabular(t *testing.T) {
	t.Parallel()

	cfg := config.NewFromData(&config.ConfigData{
		Engine: config.EngineMuse,
	})

	d := NewModelDiscoverer(cfg, "/ephemeral", "/discord", []string{"PATH=/usr/bin"})
	var seenArgs [][]string
	var gotEnv []string
	d.execFn = func(_ context.Context, _ string, args []string, env []string) ([]byte, error) {
		seenArgs = append(seenArgs, append([]string(nil), args...))
		gotEnv = append([]string(nil), env...)
		if len(args) == 2 && args[1] == "--json" {
			return nil, errors.New("unknown flag --json")
		}
		return []byte("llama-4-maverick   Llama 4 Maverick\n"), nil
	}

	snap := d.Discover(t.Context())
	assert.Equal(t, config.EngineMuse, snap.Engine)
	assert.Equal(t, []ModelOption{{ID: "llama-4-maverick", DisplayName: "Llama 4 Maverick"}}, snap.Models)
	assert.Equal(t, [][]string{{"models", "--json"}, {"models"}}, seenArgs)
	assert.Contains(t, gotEnv, "HOME=/discord")
}

func TestModelDiscoverer_UnsupportedOrErrorReturnsEmpty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		engine string
	}{
		{name: "claude returns empty without exec", engine: config.EngineClaude},
		{name: "codex returns empty without exec", engine: config.EngineCodex},
		{name: "agy exec failure returns empty", engine: config.EngineAgy},
		{name: "muse both commands fail returns empty", engine: config.EngineMuse},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := config.NewFromData(&config.ConfigData{Engine: tc.engine})
			d := NewModelDiscoverer(cfg, "/ephemeral", "/discord", nil)
			d.execFn = func(_ context.Context, _ string, _ []string, _ []string) ([]byte, error) {
				return nil, errors.New("cli failed")
			}
			snap := d.Discover(t.Context())
			assert.Equal(t, tc.engine, snap.Engine)
			assert.NotNil(t, snap.Models)
			assert.Empty(t, snap.Models)
		})
	}

	t.Run("muse json success", func(t *testing.T) {
		t.Parallel()
		cfg := config.NewFromData(&config.ConfigData{Engine: config.EngineMuse})
		d := NewModelDiscoverer(cfg, "/ephemeral", "/discord", nil)
		d.execFn = func(_ context.Context, _ string, _ []string, _ []string) ([]byte, error) {
			return []byte(`{"models":[{"id":"muse-1","display_name":"Muse 1"}]}`), nil
		}
		snap := d.Discover(t.Context())
		assert.Equal(t, config.EngineMuse, snap.Engine)
		assert.Equal(t, []ModelOption{{ID: "muse-1", DisplayName: "Muse 1"}}, snap.Models)
	})
}

func TestModelDiscoverer_DoesNotCacheFailure(t *testing.T) {
	t.Parallel()

	cfg := config.NewFromData(&config.ConfigData{Engine: config.EngineAgy})
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int32

	d := NewModelDiscoverer(cfg, "/ephemeral", "/discord", nil)
	d.nowFn = func() time.Time { return now }
	d.execFn = func(_ context.Context, _ string, _ []string, _ []string) ([]byte, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary auth failure")
		}
		return []byte("gemini-4-neon-medium   Gemini 4 Neon (Medium)\n"), nil
	}

	first := d.Discover(t.Context())
	assert.Equal(t, config.EngineAgy, first.Engine)
	assert.Empty(t, first.Models)

	// Immediate retry within TTL must re-run CLI and return discovered models.
	second := d.Discover(t.Context())
	assert.Equal(t, config.EngineAgy, second.Engine)
	assert.Equal(t, []ModelOption{{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"}}, second.Models)
	assert.Equal(t, int32(2), calls.Load())
}

func TestSetupHealthMux_InternalModels(t *testing.T) {
	t.Parallel()

	cfg := config.NewFromData(&config.ConfigData{Engine: config.EngineAgy})
	discoverer := NewModelDiscoverer(cfg, "/ephemeral", "/discord", nil)
	discoverer.execFn = func(_ context.Context, _ string, _ []string, _ []string) ([]byte, error) {
		return []byte("gemini-4-neon-high   Gemini 4 Neon (High)\n"), nil
	}

	mux := SetupHealthMux(HealthMuxOptions{
		AgentName:       "aerial",
		Config:          cfg,
		ModelDiscoverer: discoverer,
	})

	req := httptest.NewRequest(http.MethodGet, "/internal/models", http.NoBody)
	// Cross-pod non-loopback RemoteAddr must succeed (not wrapped in LoopbackOnly).
	req.RemoteAddr = "192.0.2.55:41234"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var snap ModelsSnapshot
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &snap))
	assert.Equal(t, config.EngineAgy, snap.Engine)
	assert.Equal(t, []ModelOption{{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)"}}, snap.Models)
}

func TestModelDiscoverer_ResolvesHarnessBin(t *testing.T) {
	oldResolve := resolveHarnessBinFn
	var resolvedInputs []string
	resolveHarnessBinFn = func(bin string) string {
		resolvedInputs = append(resolvedInputs, bin)
		return "/opt/harness-" + bin + "/bin/" + bin
	}
	t.Cleanup(func() { resolveHarnessBinFn = oldResolve })

	tests := []struct {
		name      string
		engine    string
		wantInput string
		wantBin   string
		output    string
	}{
		{
			name:      "muse resolves default bare binary",
			engine:    config.EngineMuse,
			wantInput: "muse",
			wantBin:   "/opt/harness-muse/bin/muse",
			output:    `{"models":[{"id":"muse-spark-1.3-contributor","display_name":"Muse Spark"}]}`,
		},
		{
			name:      "agy resolves default bare binary",
			engine:    config.EngineAgy,
			wantInput: "agy",
			wantBin:   "/opt/harness-agy/bin/agy",
			output:    "gemini-4-neon-high   Gemini 4 Neon (High)\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolvedInputs = nil
			var gotBins []string
			cfg := config.NewFromData(&config.ConfigData{Engine: tc.engine})
			d := NewModelDiscoverer(cfg, "/ephemeral", "/discord", nil)
			d.execFn = func(_ context.Context, bin string, _ []string, _ []string) ([]byte, error) {
				gotBins = append(gotBins, bin)
				return []byte(tc.output), nil
			}
			snap := d.Discover(t.Context())
			require.NotEmpty(t, snap.Models)
			assert.Equal(t, []string{tc.wantInput}, resolvedInputs)
			assert.Equal(t, []string{tc.wantBin}, gotBins)
		})
	}
}
