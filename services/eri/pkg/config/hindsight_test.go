package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHindsightConfig_ThoughtsExcludeDispatchSources(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfigFromLookup(mapLookup(nil), writeTempYAML(t, "hindsight:\n  thoughts_exclude_dispatch_sources: [\"  Heartbeat \", \"\", \"ONE_SHOT\", \"heartbeat\"]\nchannels:\n  default:\n    mode: \"threads\"\n"))
	require.NoError(t, err)
	got := cfg.Current().Hindsight
	assert.Equal(t, []string{"heartbeat", "one_shot"}, got.ThoughtsExcludeDispatchSources)

	cloneConfigData(cfg.Current()).Hindsight.ThoughtsExcludeDispatchSources[0] = "mutated"
	assert.Equal(t, "heartbeat", got.ThoughtsExcludeDispatchSources[0])
	assert.Empty(t, DefaultConfigData().Hindsight.ThoughtsExcludeDispatchSources)

	tests := []struct {
		name, source string
		cfg          HindsightConfig
		want         bool
	}{
		{"exact match", "heartbeat", got, true},
		{"case and whitespace", "  ONE_Shot ", got, true},
		{"non-match", "vanadis", got, false},
		{"empty source", "  ", got, false},
		{"struct literal unnormalized", "foo", HindsightConfig{ThoughtsExcludeDispatchSources: []string{" Foo "}}, true},
		{"nil list excludes nothing", "heartbeat", HindsightConfig{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.cfg.IsThoughtDispatchSourceExcluded(tc.source))
		})
	}
}
