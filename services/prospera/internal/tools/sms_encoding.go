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
	"\u200C", "", // zero-width non-joiner
	"\u200D", "", // zero-width joiner
	"\uFEFF", "", // zero-width no-break space / BOM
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

// NormalizeSMSBody folds accidental Unicode typography to GSM-7 ASCII, strips
// zero-width characters, and trims outer whitespace while preserving emojis
// and non-Latin text unchanged.
func NormalizeSMSBody(body string) string {
	return strings.TrimSpace(smsBodyReplacer.Replace(body))
}

// AnalyzeSMSBody determines whether body fits the GSM-7 basic + extension
// character sets or requires UCS-2, and computes its unit and segment counts.
func AnalyzeSMSBody(body string) SMSEncodingInfo {
	if body == "" {
		return SMSEncodingInfo{Encoding: smsEncodingGSM7}
	}

	septets := 0
	var firstNonGSM7 rune
	for _, r := range body {
		if _, ok := gsm7BasicSet[r]; ok {
			septets++
			continue
		}
		if _, ok := gsm7ExtSet[r]; ok {
			septets += 2
			continue
		}
		firstNonGSM7 = r
		break
	}

	if firstNonGSM7 == 0 {
		return SMSEncodingInfo{
			Encoding: smsEncodingGSM7,
			Units:    septets,
			Segments: calcSegments(septets, gsm7SingleLimit, gsm7MultiLimit),
		}
	}

	units := 0
	for _, r := range body {
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		units += n
	}

	return SMSEncodingInfo{
		Encoding:     smsEncodingUCS2,
		Units:        units,
		Segments:     calcSegments(units, ucs2SingleLimit, ucs2MultiLimit),
		FirstNonGSM7: firstNonGSM7,
	}
}

func calcSegments(units, singleLimit, multiLimit int) int {
	if units <= 0 {
		return 0
	}
	if units <= singleLimit {
		return 1
	}
	return (units + multiLimit - 1) / multiLimit
}
