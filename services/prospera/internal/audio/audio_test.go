package audio

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type muLawTestCase struct {
	name     string
	input    []byte
	wantPCM  []int16
	reencode []byte
}

func TestMuLawCodec(t *testing.T) {
	t.Parallel()
	tests := []muLawTestCase{
		{
			name:     "empty slice",
			input:    []byte{},
			wantPCM:  []int16{},
			reencode: []byte{},
		},
		{
			name:     "silence byte 0xFF",
			input:    []byte{0xFF},
			wantPCM:  []int16{0},
			reencode: []byte{0xFF},
		},
		{
			name:     "alternate silence byte 0x7F reencodes to canonical 0xFF",
			input:    []byte{0x7F},
			wantPCM:  []int16{0},
			reencode: []byte{0xFF},
		},
		{
			name:     "maximum positive peak byte 0x80",
			input:    []byte{0x80},
			wantPCM:  []int16{32124},
			reencode: []byte{0x80},
		},
		{
			name:     "maximum negative peak byte 0x00",
			input:    []byte{0x00},
			wantPCM:  []int16{-32124},
			reencode: []byte{0x00},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runMuLawCodecCase(t, tc)
		})
	}

	t.Run("clipping extreme pcm values", func(t *testing.T) {
		t.Parallel()
		out := PCM16ToMuLaw([]int16{32767, -32768})
		require.Len(t, out, 2)
		assert.Equal(t, []byte{0x80, 0x00}, out, "PCM16ToMuLaw(clipped)")
	})

	t.Run("all 256 bytes roundtrip", func(t *testing.T) {
		t.Parallel()
		testMuLawRoundtrip(t)
	})
}

func runMuLawCodecCase(t *testing.T, tc muLawTestCase) {
	t.Helper()
	pcm := MuLawToPCM16(tc.input)
	require.Len(t, pcm, len(tc.wantPCM))
	for i := range pcm {
		require.Equal(t, tc.wantPCM[i], pcm[i], "pcm[%d]", i)
	}

	re := PCM16ToMuLaw(pcm)
	require.Len(t, re, len(tc.reencode))
	for i := range re {
		require.Equal(t, tc.reencode[i], re[i], "re[%d]", i)
	}
}

func testMuLawRoundtrip(t *testing.T) {
	t.Helper()
	for b := range 256 {
		in := byte(b)
		pcm := MuLawToPCM16([]byte{in})
		require.Len(t, pcm, 1)
		out := PCM16ToMuLaw(pcm)
		require.Len(t, out, 1)
		if in == 0x7F {
			assert.Equal(t, byte(0xFF), out[0], "roundtrip for 0x7F")
		} else {
			assert.Equal(t, in, out[0], "roundtrip mismatch for 0x%02X (pcm: %d)", in, pcm[0])
		}
	}
}

func TestResampleAudio(t *testing.T) {
	t.Parallel()
	t.Run("Resample8kTo16k", testResample8kTo16k)
	t.Run("Resample24kTo8k", testResample24kTo8k)
}

func testResample8kTo16k(t *testing.T) {
	t.Parallel()
	require.Empty(t, Resample8kTo16k(nil), "empty")
	require.Len(t, Resample8kTo16k([]int16{100}), 2, "single sample")
	require.Len(t, Resample8kTo16k(make([]int16, 160)), 320, "20ms frame")

	input := []int16{1000, 2000, 3000}
	got := Resample8kTo16k(input)
	want := []int16{1000, 1500, 2000, 2500, 3000, 3000}
	require.Len(t, got, len(want))
	for i := range got {
		assert.Equal(t, want[i], got[i], "got[%d]", i)
	}
}

func testResample24kTo8k(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		input   []int16
		wantLen int
	}{
		{name: "empty", input: nil, wantLen: 0},
		{name: "less than 3 samples", input: []int16{100, 200}, wantLen: 0},
		{name: "standard 20ms frame (480 samples)", input: make([]int16, 480), wantLen: 160},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Resample24kTo8k(tc.input)
			require.Len(t, got, tc.wantLen, "Resample24kTo8k()")
		})
	}

	t.Run("downsample average values", func(t *testing.T) {
		t.Parallel()
		input := []int16{100, 200, 300, 400, 500, 600, 700, 800, 900}
		got := Resample24kTo8k(input)
		want := []int16{200, 500, 800}
		require.Len(t, got, len(want))
		for i := range got {
			assert.Equal(t, want[i], got[i], "got[%d]", i)
		}
	})
}

func TestPCM16LEByteConversions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		samples []int16
	}{
		{name: "empty", samples: []int16{}},
		{name: "single positive", samples: []int16{42}},
		{name: "negative and peak values", samples: []int16{-32124, 0, 32124, -1, 1}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := PCM16ToLEBytes(tc.samples)
			require.Len(t, b, len(tc.samples)*2)
			roundtrip := LEBytesToPCM16(b)
			require.Len(t, roundtrip, len(tc.samples))
			for i := range roundtrip {
				require.Equal(t, tc.samples[i], roundtrip[i], "roundtrip[%d]", i)
			}
		})
	}

	t.Run("odd byte count truncated", func(t *testing.T) {
		t.Parallel()
		oddBytes := []byte{0x01, 0x02, 0x03}
		res := LEBytesToPCM16(oddBytes)
		require.Len(t, res, 1)
	})
}

func TestComputeRMS(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		samples []int16
		wantRMS float64
	}{
		{name: "empty", samples: nil, wantRMS: 0.0},
		{name: "all zero", samples: []int16{0, 0, 0, 0}, wantRMS: 0.0},
		{name: "constant positive", samples: []int16{100, 100, 100, 100}, wantRMS: 100.0},
		{name: "square wave +100 and -100", samples: []int16{100, -100, 100, -100}, wantRMS: 100.0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ComputeRMS(tc.samples)
			require.InDelta(t, tc.wantRMS, got, 1e-6, "ComputeRMS()")
		})
	}
}

func TestEncodePCM16WAV(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		samples    []int16
		sampleRate int
		wantLen    int
	}{
		{name: "empty samples", samples: nil, sampleRate: 8000, wantLen: 0},
		{name: "default sample rate when non-positive", samples: []int16{100, -100}, sampleRate: 0, wantLen: 48},
		{name: "explicit 8kHz mono frame", samples: []int16{1000, -1000, 0}, sampleRate: 8000, wantLen: 50},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wav := EncodePCM16WAV(tc.samples, tc.sampleRate)
			require.Len(t, wav, tc.wantLen, "EncodePCM16WAV()")
			if tc.wantLen > 0 {
				require.Equal(t, "RIFF", string(wav[0:4]), "WAV header marker")
				require.Equal(t, "WAVE", string(wav[8:12]), "WAV header marker")
				require.Equal(t, "data", string(wav[36:40]), "WAV header marker")
			}
		})
	}

	require.Equal(t, int16(32767), ClampInt16(40000), "ClampInt16(40000)")
	require.Equal(t, int16(-32768), ClampInt16(-40000), "ClampInt16(-40000)")
}

type dtmfTestCase struct {
	name        string
	sequence    string
	wantLen     int
	wantErr     bool
	checkTone   bool
	checkSilent bool
}

func TestSynthesizeDTMFMuLaw(t *testing.T) {
	t.Parallel()
	tests := []dtmfTestCase{
		{
			name:     "empty sequence",
			sequence: "",
			wantLen:  0,
			wantErr:  false,
		},
		{
			name:        "single digit 1",
			sequence:    "1",
			wantLen:     1760,
			wantErr:     false,
			checkTone:   true,
			checkSilent: true,
		},
		{
			name:        "short pause w",
			sequence:    "w",
			wantLen:     4000,
			wantErr:     false,
			checkSilent: true,
		},
		{
			name:        "long pause W",
			sequence:    "W",
			wantLen:     8000,
			wantErr:     false,
			checkSilent: true,
		},
		{
			name:      "mixed sequence 12*#w9",
			sequence:  "12*#w9",
			wantLen:   12800,
			wantErr:   false,
			checkTone: true,
		},
		{
			name:     "lowercase letters a-d allowed",
			sequence: "abcd",
			wantLen:  4 * 1760,
			wantErr:  false,
		},
		{
			name:     "invalid character Z",
			sequence: "Z",
			wantErr:  true,
		},
		{
			name:     "invalid character inside sequence",
			sequence: "123?456",
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSynthesizeDTMFMuLawCase(t, tc)
		})
	}

	t.Run("lowercase matches uppercase output", func(t *testing.T) {
		t.Parallel()
		upper, err1 := SynthesizeDTMFMuLaw("ABCD")
		lower, err2 := SynthesizeDTMFMuLaw("abcd")
		require.NoError(t, err1)
		require.NoError(t, err2)
		assert.Equal(t, upper, lower, "expected upper and lower DTMF synthesis to produce identical audio")
	})
}

func runSynthesizeDTMFMuLawCase(t *testing.T, tc dtmfTestCase) {
	t.Helper()
	got, err := SynthesizeDTMFMuLaw(tc.sequence)
	if tc.wantErr {
		require.Error(t, err, "SynthesizeDTMFMuLaw(%q)", tc.sequence)
		return
	}
	require.NoError(t, err, "SynthesizeDTMFMuLaw(%q)", tc.sequence)
	require.Len(t, got, tc.wantLen, "SynthesizeDTMFMuLaw(%q)", tc.sequence)

	if tc.checkTone && len(got) >= 1280 {
		tonePCM := MuLawToPCM16(got[:1280])
		rms := ComputeRMS(tonePCM)
		assert.GreaterOrEqual(t, rms, 1000.0, "tone RMS, expected non-silent dual-tone energy (>1000)")
	}

	if tc.checkSilent {
		checkDTMFSilence(t, tc.sequence, got)
	}
}

func checkDTMFSilence(t *testing.T, seq string, got []byte) {
	t.Helper()
	if seq == "w" || seq == "W" {
		assertSilenceBytes(t, got, 0, len(got), "pause byte")
		return
	}
	if len(got) >= 1760 {
		assertSilenceBytes(t, got, 1280, 1760, "inter-digit silence byte")
	}
}

func assertSilenceBytes(t *testing.T, got []byte, start, end int, desc string) {
	t.Helper()
	for i := start; i < end; i++ {
		require.Equal(t, byte(0xFF), got[i], "%s at %d", desc, i)
	}
}

type amdAudioFrame struct {
	rms    float64
	ms     int
	repeat int
}

func TestAMDGreetingController_InboundFrames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		threshold    float64
		frames       []amdAudioFrame
		wantAction   AMDAction
		wantReleased bool
		wantSubNone  bool
	}{
		{
			name:      "human greeting cadence (300ms speech + 600ms silence) releases immediately",
			threshold: 0.015,
			frames: []amdAudioFrame{
				{rms: 0.05, ms: 20, repeat: 15},
				{rms: 0.001, ms: 20, repeat: 30},
			},
			wantAction:   AMDActionReleaseGreeting,
			wantReleased: true,
			wantSubNone:  true,
		},
		{
			name:      "2500ms timeout releases without continuous machine speech",
			threshold: 0.015,
			frames: []amdAudioFrame{
				{rms: 0.001, ms: 20, repeat: 125},
			},
			wantAction:   AMDActionReleaseGreeting,
			wantReleased: true,
		},
		{
			name:      "continuous loud speech over 2000ms reaching 2500ms does not release on timeout",
			threshold: 0.015,
			frames: []amdAudioFrame{
				{rms: 0.08, ms: 20, repeat: 125},
			},
			wantAction:   AMDActionNone,
			wantReleased: false,
		},
		{
			name:      "inbound frame with cumulative timestamp input",
			threshold: 0.015,
			frames: []amdAudioFrame{
				{rms: 0.05, ms: 300, repeat: 1},
				{rms: 0.001, ms: 900, repeat: 1},
			},
			wantAction:   AMDActionReleaseGreeting,
			wantReleased: true,
		},
		{
			name:      "zero threshold defaults to standard threshold",
			threshold: 0,
			frames: []amdAudioFrame{
				{rms: 0.001, ms: 20, repeat: 1},
			},
			wantAction:   AMDActionNone,
			wantReleased: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := NewAMDGreetingController(tc.threshold)
			var lastAction AMDAction

			for _, f := range tc.frames {
				for range f.repeat {
					lastAction = ctrl.OnInboundFrame(f.rms, f.ms)
				}
			}

			require.Equal(t, tc.wantAction, lastAction, "lastAction")
			require.Equal(t, tc.wantReleased, ctrl.IsReleased(), "IsReleased()")
			if tc.wantSubNone {
				require.Equal(t, AMDActionNone, ctrl.OnInboundFrame(0.001, 20), "subsequent action")
			}
		})
	}
}

func TestAMDGreetingController_Webhooks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		conversationActive bool
		events             []string
		wantActions        []AMDAction
		wantState          AMDState
		wantReleased       bool
	}{
		{
			name:         "webhook human releases greeting and repeated call returns none",
			events:       []string{"human", "human"},
			wantActions:  []AMDAction{AMDActionReleaseGreeting, AMDActionNone},
			wantState:    AMDStateReleased,
			wantReleased: true,
		},
		{
			name:         "webhook unknown releases greeting while holding",
			events:       []string{"unknown"},
			wantActions:  []AMDAction{AMDActionReleaseGreeting},
			wantState:    AMDStateReleased,
			wantReleased: true,
		},
		{
			name:         "webhook machine_start switches to voicemail even after release",
			events:       []string{"unknown", "machine_start"},
			wantActions:  []AMDAction{AMDActionReleaseGreeting, AMDActionSwitchToVoicemail},
			wantState:    AMDStateMachineDetected,
			wantReleased: true,
		},
		{
			name:         "webhook machine_end_beep speaks voicemail and hangs up",
			events:       []string{"machine_start", "machine_end_beep"},
			wantActions:  []AMDAction{AMDActionSwitchToVoicemail, AMDActionSpeakVoicemailAndHangup},
			wantState:    AMDStateVoicemailReady,
			wantReleased: true,
		},
		{
			name:         "webhook machine_end_silence speaks voicemail and hangs up",
			events:       []string{"machine_end_silence"},
			wantActions:  []AMDAction{AMDActionSpeakVoicemailAndHangup},
			wantState:    AMDStateVoicemailReady,
			wantReleased: true,
		},
		{
			name:         "webhook machine_end_other after release is ignored",
			events:       []string{"human", "machine_end_other"},
			wantActions:  []AMDAction{AMDActionReleaseGreeting, AMDActionNone},
			wantState:    AMDStateReleased,
			wantReleased: true,
		},
		{
			name:               "late machine webhook during active conversation is ignored",
			conversationActive: true,
			events:             []string{"machine_end_beep", "machine_start"},
			wantActions:        []AMDAction{AMDActionNone, AMDActionNone},
			wantState:          AMDStateHolding,
			wantReleased:       false,
		},
		{
			name:         "webhook unrecognized returns none",
			events:       []string{"unrecognized_event_type"},
			wantActions:  []AMDAction{AMDActionNone},
			wantState:    AMDStateHolding,
			wantReleased: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := NewAMDGreetingController(0.015)
			if tc.conversationActive {
				ctrl.MarkConversationActive()
			}

			for i, evt := range tc.events {
				act := ctrl.OnAMDWebhook(evt)
				if i < len(tc.wantActions) {
					require.Equal(t, tc.wantActions[i], act, "event %d (%s)", i, evt)
				}
			}

			require.Equal(t, tc.wantState, ctrl.State(), "State()")
			require.Equal(t, tc.wantReleased, ctrl.IsReleased(), "IsReleased()")
		})
	}
}
