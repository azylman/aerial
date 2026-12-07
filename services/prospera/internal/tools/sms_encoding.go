package tools

import (
	"strings"
	"unicode/utf16"
)

// MaxSMSSegments is the maximum number of concatenated SMS segments permitted
// before preflight rejection (918 GSM-7 septets or 402 UCS-2 UTF-16 code units).
const MaxSMSSegments = 6

const (
	smsEncodingGSM7 = "gsm-7"
	smsEncodingUCS2 = "ucs-2"

	gsm7SingleLimit = 160
	gsm7MultiLimit  = 153
	ucs2SingleLimit = 70
	ucs2MultiLimit  = 67
)

// SMSEncodingInfo describes the carrier encoding and segment count for an SMS body.
type SMSEncodingInfo struct {
	Encoding     string
	Units        int
	Segments     int
	FirstNonGSM7 rune
}

var smsBodyReplacer = strings.NewReplacer(
	"\u2014", "-", // em-dash —
	"\u2013", "-", // en-dash –
	"\u2018", "'", // left single curly quote ‘
	"\u2019", "'", // right single curly quote ’
	"\u201C", `"`, // left double curly quote “
	"\u201D", `"`, // right double curly quote ”
	"\u2026", "...", // horizontal ellipsis …
	"\u00A0", " ", // non-breaking space
	"\u2007", " ", // figure space
	"\u202F", " ", // narrow no-break space
	"\u2022", "-", // bullet •
	"\u200B", "", // zero-width space
	"\uFEFF", "", // zero-width no-break space / BOM
)

var smsJoinerReplacer = strings.NewReplacer(
	"\u200C", "", // zero-width non-joiner
	"\u200D", "", // zero-width joiner
)

// gsm7BasicRunes contains the 127 characters of the GSM 03.38 7-bit default alphabet
// (excluding 0x1B ESC, which prefixes extension table characters).
const gsm7BasicRunes = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"

// gsm7ExtRunes contains the GSM 03.38 extension table characters (2 septets each).
const gsm7ExtRunes = "^{}\\[~]|€\f"

var (
	gsm7BasicSet = buildRuneSet(gsm7BasicRunes)
	gsm7ExtSet   = buildRuneSet(gsm7ExtRunes)
)

func buildRuneSet(s string) map[rune]struct{} {
	m := make(map[rune]struct{}, len(s))
	for _, r := range s {
		m[r] = struct{}{}
	}
	return m
}

func gsm7RuneUnits(r rune) (int, bool) {
	if _, ok := gsm7BasicSet[r]; ok {
		return 1, true
	}
	if _, ok := gsm7ExtSet[r]; ok {
		return 2, true
	}
	return 0, false
}

func isAllGSM7(s string) bool {
	for _, r := range s {
		if _, ok := gsm7RuneUnits(r); !ok {
			return false
		}
	}
	return true
}

func ucs2RuneUnits(r rune) int {
	n := utf16.RuneLen(r)
	if n < 0 {
		return 1
	}
	return n
}

// NormalizeSMSBody folds accidental Unicode typography to GSM-7 ASCII, strips
// zero-width characters (preserving ZWNJ/ZWJ when part of emoji or non-Latin
// text), and trims outer whitespace.
func NormalizeSMSBody(body string) string {
	cleaned := strings.TrimSpace(smsBodyReplacer.Replace(body))
	withoutJoiners := strings.TrimSpace(smsJoinerReplacer.Replace(cleaned))
	if withoutJoiners == "" || isAllGSM7(withoutJoiners) {
		return withoutJoiners
	}
	return cleaned
}

// AnalyzeSMSBody determines whether body fits the GSM-7 basic + extension
// character sets or requires UCS-2, and computes its unit and segment counts
// without splitting 2-unit escape or surrogate pairs across segment boundaries.
func AnalyzeSMSBody(body string) SMSEncodingInfo {
	if body == "" {
		return SMSEncodingInfo{Encoding: smsEncodingGSM7}
	}

	septets := 0
	var firstNonGSM7 rune
	hasNonGSM7 := false
	for _, r := range body {
		n, ok := gsm7RuneUnits(r)
		if !ok {
			firstNonGSM7 = r
			hasNonGSM7 = true
			break
		}
		septets += n
	}

	if !hasNonGSM7 {
		segments := 1
		if septets > gsm7SingleLimit {
			segments = packSegments(body, gsm7MultiLimit, func(r rune) int {
				n, _ := gsm7RuneUnits(r)
				return n
			})
		}
		return SMSEncodingInfo{
			Encoding: smsEncodingGSM7,
			Units:    septets,
			Segments: segments,
		}
	}

	units := 0
	for _, r := range body {
		units += ucs2RuneUnits(r)
	}

	segments := 1
	if units > ucs2SingleLimit {
		segments = packSegments(body, ucs2MultiLimit, ucs2RuneUnits)
	}

	return SMSEncodingInfo{
		Encoding:     smsEncodingUCS2,
		Units:        units,
		Segments:     segments,
		FirstNonGSM7: firstNonGSM7,
	}
}

func packSegments(body string, multiLimit int, runeUnits func(rune) int) int {
	segments := 1
	used := 0
	for _, r := range body {
		n := runeUnits(r)
		if used+n > multiLimit {
			segments++
			used = n
			continue
		}
		used += n
	}
	return segments
}
