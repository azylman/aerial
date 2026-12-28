package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizePreferenceSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty defaults to user_explicit", input: "", want: SourceUserExplicit},
		{name: "whitespace defaults to user_explicit", input: "   ", want: SourceUserExplicit},
		{name: "user_explicit", input: "user_explicit", want: SourceUserExplicit},
		{name: "dream_inferred uppercase", input: " DREAM_INFERRED ", want: SourceDreamInferred},
		{name: "invalid source", input: "auto_magic", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizePreferenceSource(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNormalizePreferenceScope(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty defaults to global", input: "", want: "global"},
		{name: "whitespace defaults to global", input: "  ", want: "global"},
		{name: "custom scope trimmed", input: " sched-123 ", want: "sched-123"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizePreferenceScope(tc.input))
		})
	}
}

func TestFormatProactivePreferencesBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		prefs []ProactivePreference
		want  string
	}{
		{name: "empty slice", prefs: nil, want: ""},
		{name: "blank rule skipped", prefs: []ProactivePreference{{Scope: "global", RuleText: "   "}}, want: ""},
		{
			name: "multiple rules formatted compactly",
			prefs: []ProactivePreference{
				{Scope: "", RuleText: "Quiet after 10pm"},
				{Scope: "heartbeat-1", RuleText: "Only alert on P1"},
			},
			want: "<PROACTIVE_PREFERENCES>\n- [global] Quiet after 10pm\n- [heartbeat-1] Only alert on P1\n</PROACTIVE_PREFERENCES>",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatProactivePreferencesBlock(tc.prefs))
		})
	}
}

func TestDecodeWatchState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     []byte
		want    map[string]any
		wantErr string
	}{
		{name: "nil", raw: nil, want: nil},
		{name: "empty", raw: []byte("   "), want: nil},
		{name: "json null", raw: []byte("null"), want: nil},
		{name: "empty object", raw: []byte("{}"), want: map[string]any{}},
		{
			name: "preserves large integer precision",
			raw:  []byte(`{"id":9007199254740993,"ok":true}`),
			want: map[string]any{"id": json.Number("9007199254740993"), "ok": true},
		},
		{name: "invalid json", raw: []byte(`{bad`), wantErr: "watch_state must be valid JSON"},
		{name: "rejects array", raw: []byte(`[1,2]`), wantErr: "watch_state must be a JSON object"},
		{name: "rejects scalar", raw: []byte(`"text"`), wantErr: "watch_state must be a JSON object"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := DecodeWatchState(tc.raw)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestFormatWatchStateBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		state map[string]any
		want  string
	}{
		{name: "nil", state: nil, want: ""},
		{name: "empty map", state: map[string]any{}, want: ""},
		{
			name:  "object marshaled deterministically",
			state: map[string]any{"last_id": json.Number("9007199254740993"), "ok": true},
			want:  "<WATCH_STATE>\n{\"last_id\":9007199254740993,\"ok\":true}\n</WATCH_STATE>",
		},
		{
			name:  "unmarshalable value returns empty",
			state: map[string]any{"bad": make(chan int)},
			want:  "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatWatchStateBlock(tc.state))
		})
	}
}

func TestFormatProactiveContext(t *testing.T) {
	t.Parallel()
	prefs := []ProactivePreference{{Scope: "global", RuleText: "Keep it brief"}}
	state := map[string]any{"cursor": 7}

	assert.Empty(t, FormatProactiveContext(nil, nil))
	assert.Equal(t, "<PROACTIVE_PREFERENCES>\n- [global] Keep it brief\n</PROACTIVE_PREFERENCES>", FormatProactiveContext(prefs, nil))
	assert.Equal(t, "<WATCH_STATE>\n{\"cursor\":7}\n</WATCH_STATE>", FormatProactiveContext(nil, state))
	assert.Equal(t, "<PROACTIVE_PREFERENCES>\n- [global] Keep it brief\n</PROACTIVE_PREFERENCES>\n\n<WATCH_STATE>\n{\"cursor\":7}\n</WATCH_STATE>", FormatProactiveContext(prefs, state))
}

func TestBuildHeartbeatContext_WithPrefsAndWatchState(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	hb := CronSchedule{
		ID:          "hb-1",
		TargetID:    "123456789012345678",
		TitlePrefix: "Cluster Check",
		Prompt:      "Inspect pod restarts.",
		WatchState:  map[string]any{"last_restarts": 2},
	}
	prefs := []ProactivePreference{
		{Scope: "global", RuleText: "Do not wake before 8am"},
	}

	gotCtx := BuildHeartbeatContext(hb, prefs, now)
	assert.Contains(t, gotCtx, `<\HEARTBEAT_INSTRUCTIONS>`)
	assert.Contains(t, gotCtx, "<HEARTBEAT_WATERMARK>")
	assert.Contains(t, gotCtx, "<PROACTIVE_PREFERENCES>\n- [global] Do not wake before 8am\n</PROACTIVE_PREFERENCES>")
	assert.Contains(t, gotCtx, "<WATCH_STATE>\n{\"last_restarts\":2}\n</WATCH_STATE>")
	assert.NotContains(t, gotCtx, "Inspect pod restarts.")
}
