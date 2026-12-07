package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeSMSBody(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain ascii unchanged except outer whitespace",
			in:   "  Hello world!  ",
			want: "Hello world!",
		},
		{
			name: "em-dash and en-dash fold to hyphen",
			in:   "alpha\u2014beta\u2013gamma",
			want: "alpha-beta-gamma",
		},
		{
			name: "smart quotes and ellipsis fold to ascii",
			in:   "\u201CHello,\u201D she said\u2026 \u2018it\u2019s fine.\u2019",
			want: `"Hello," she said... 'it's fine.'`,
		},
		{
			name: "non-breaking figure and narrow spaces fold to space",
			in:   "a\u00A0b\u2007c\u202Fd",
			want: "a b c d",
		},
		{
			name: "bullet folds to hyphen",
			in:   "\u2022 first\n\u2022 second",
			want: "- first\n- second",
		},
		{
			name: "zero-width characters stripped",
			in:   "\uFEFFhi\u200Bthere\u200C!\u200D",
			want: "hithere!",
		},
		{
			name: "whitespace and zero-width only becomes empty",
			in:   " \t\n\u00A0\u200B\u200C\u200D\uFEFF ",
			want: "",
		},
		{
			name: "emojis and non-latin text preserved",
			in:   "  Dinner at 7 \U0001F35C こんにちは  ",
			want: "Dinner at 7 \U0001F35C こんにちは",
		},
		{
			name: "zwj emoji sequence preserved",
			in:   "  On it \U0001F469\u200D\U0001F4BB  ",
			want: "On it \U0001F469\u200D\U0001F4BB",
		},
		{
			name: "zwnj persian word preserved",
			in:   "می\u200Cخواهم",
			want: "می\u200Cخواهم",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizeSMSBody(tc.in))
		})
	}
}

func TestAnalyzeSMSBody(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want SMSEncodingInfo
	}{
		{
			name: "empty body",
			body: "",
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 0, Segments: 0, FirstNonGSM7: 0},
		},
		{
			name: "gsm-7 single segment exact boundary 160",
			body: strings.Repeat("a", 160),
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 160, Segments: 1, FirstNonGSM7: 0},
		},
		{
			name: "gsm-7 two segments at 161",
			body: strings.Repeat("a", 161),
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 161, Segments: 2, FirstNonGSM7: 0},
		},
		{
			name: "gsm-7 two segments exact boundary 306",
			body: strings.Repeat("a", 306),
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 306, Segments: 2, FirstNonGSM7: 0},
		},
		{
			name: "gsm-7 three segments at 307",
			body: strings.Repeat("a", 307),
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 307, Segments: 3, FirstNonGSM7: 0},
		},
		{
			name: "gsm-7 extension chars cost 2 septets each",
			body: "^{}\\[~]|€\f",
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 20, Segments: 1, FirstNonGSM7: 0},
		},
		{
			name: "gsm-7 extension char pushes 159 basic chars over 160 to 2 segments",
			body: strings.Repeat("a", 159) + "€",
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 161, Segments: 2, FirstNonGSM7: 0},
		},
		{
			name: "ucs-2 triggered by single non-gsm-7 rune",
			body: "hello\u2014world",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 11, Segments: 1, FirstNonGSM7: '\u2014'},
		},
		{
			name: "ucs-2 surrogate pair emoji counts as 2 utf-16 units",
			body: "hi \U0001F600",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 5, Segments: 1, FirstNonGSM7: '\U0001F600'},
		},
		{
			name: "ucs-2 single segment exact boundary 70",
			body: strings.Repeat("a", 69) + "\u2014",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 70, Segments: 1, FirstNonGSM7: '\u2014'},
		},
		{
			name: "ucs-2 two segments at 71",
			body: strings.Repeat("a", 70) + "\u2014",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 71, Segments: 2, FirstNonGSM7: '\u2014'},
		},
		{
			name: "ucs-2 two segments exact boundary 134",
			body: strings.Repeat("a", 133) + "\u2014",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 134, Segments: 2, FirstNonGSM7: '\u2014'},
		},
		{
			name: "ucs-2 three segments at 135",
			body: strings.Repeat("a", 134) + "\u2014",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 135, Segments: 3, FirstNonGSM7: '\u2014'},
		},
		{
			name: "gsm-7 escape pair not split across multipart boundary",
			body: strings.Repeat("a", 152) + "€" + strings.Repeat("a", 152),
			want: SMSEncodingInfo{Encoding: "gsm-7", Units: 306, Segments: 3, FirstNonGSM7: 0},
		},
		{
			name: "ucs-2 surrogate pairs not split across multipart boundary",
			body: strings.Repeat("\U0001F600", 201),
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 402, Segments: 7, FirstNonGSM7: '\U0001F600'},
		},
		{
			name: "nul rune triggers ucs-2 and counts full body",
			body: "abc\x00def",
			want: SMSEncodingInfo{Encoding: "ucs-2", Units: 7, Segments: 1, FirstNonGSM7: 0},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, AnalyzeSMSBody(tc.body))
		})
	}
}
