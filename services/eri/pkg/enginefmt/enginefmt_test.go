package enginefmt

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExtractCodexText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		content  string
		fallback string
		want     string
		wantRaw  string
	}{
		{"fallback wins", `"x"`, "fb", "fb", "fb"},
		{"empty content", "", "", "", ""},
		{"fallback over object", `{"invalid":1}`, "fallback text", "fallback text", "fallback text"},
		{"string", `"hello"`, "", "hello", "hello"},
		{"blocks keep text kinds", `[{"type":"text","text":"a"},{"type":"input_text","text":" "},{"type":"output_text","text":"b"},{"type":"image","text":"c"}]`, "", "a\nb", "a\nb"},
		{"object no fallback", `{"invalid":1}`, "", "", `{"invalid":1}`},
		{"unknown shape", `{"k":1}`, "", "", `{"k":1}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ExtractCodexText(json.RawMessage(tc.content), tc.fallback), "ExtractCodexText")
			require.Equal(t, tc.wantRaw, ExtractCodexTextOrRaw(json.RawMessage(tc.content), tc.fallback), "ExtractCodexTextOrRaw")
		})
	}
}
