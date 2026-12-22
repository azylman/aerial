package gemini

import (
	"context"
	"log/slog"
	"strings"

	"github.com/samber/oops"
	"google.golang.org/genai"
)

// errDomain is the oops domain for errors built in this package.
const errDomain = "prospera.gemini"

// ArgDigits is the tool argument name for DTMF digit sequences.
const ArgDigits = "digits"

// ArgQuery is the tool argument name for calendar/memory search queries.
const ArgQuery = "query"

// EndCallToolName is the Gemini function declaration name that ends the call.
const EndCallToolName = "end_call"

// defaultSilenceDurationMs is the non-speech silence duration before Gemini Live
// commits end-of-speech. Pairing a 700ms window with EndSensitivityLow prevents
// brief mid-sentence pauses ("um...") from triggering premature interruptions.
const defaultSilenceDurationMs int32 = 700

// LiveSession is the subset of *genai.Session used by the Prospera media bridge.
type LiveSession interface {
	Receive() (*genai.LiveServerMessage, error)
	SendRealtimeInput(input genai.LiveRealtimeInput) error
	SendClientContent(input genai.LiveClientContentInput) error
	SendToolResponse(input genai.LiveToolResponseInput) error
	Close() error
}

var _ LiveSession = (*genai.Session)(nil)

// LiveDialer connects a Gemini Live session for a model and configuration.
type LiveDialer func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (LiveSession, error)

// BuildLiveConnectConfig constructs the Gemini Live session configuration with a configurable
// voice (defaulting to Kore), language code (defaulting to en-US), and the 4 bounded tools.
func BuildLiveConnectConfig(model, systemPrompt string, opts ...string) *genai.LiveConnectConfig {
	voiceName := "Kore"
	if len(opts) > 0 && strings.TrimSpace(opts[0]) != "" {
		voiceName = strings.TrimSpace(opts[0])
	}
	languageCode := "en-US"
	if len(opts) > 1 && strings.TrimSpace(opts[1]) != "" {
		languageCode = strings.TrimSpace(opts[1])
	}

	tools := []*genai.Tool{
		{
			FunctionDeclarations: []*genai.FunctionDeclaration{
				{
					Name:        "send_dtmf",
					Description: "Send DTMF touch-tones during the call for interactive phone menus (IVR)",
					Parameters: &genai.Schema{
						Type: genai.TypeObject,
						Properties: map[string]*genai.Schema{
							ArgDigits: {
								Type:        genai.TypeString,
								Description: "Sequence of DTMF digits 0-9, *, #, and w for 500ms pause",
							},
						},
						Required: []string{ArgDigits},
					},
				},
				{
					Name:        "consult_calendar",
					Description: "Consult the owner's calendar for events, commitments, or schedule availability when the brief allows date/time flexibility or requires checking whether a proposed slot is free. Do not call if the task is strictly limited to a fixed date/time and alternative dates are not permitted.",
					Parameters: &genai.Schema{
						Type: genai.TypeObject,
						Properties: map[string]*genai.Schema{
							ArgQuery: {
								Type:        genai.TypeString,
								Description: "Keywords or topic to search on calendar",
							},
							"start_iso": {
								Type:        genai.TypeString,
								Description: "Optional ISO 8601 start timestamp filter",
							},
							"end_iso": {
								Type:        genai.TypeString,
								Description: "Optional ISO 8601 end timestamp filter",
							},
						},
						Required: []string{ArgQuery},
					},
				},
				{
					Name:        "consult_memory",
					Description: "Consult the owner's long-term memory for personal or household facts, preferences, restrictions, or details not explicitly provided in the call brief. MUST be called whenever asked about any detail not in the brief—never assume 'none' without checking. Craft broad, recall-oriented queries using general category keywords, household or topic terms, and semantic synonyms for the underlying topic rather than a narrow literal phrase from the question, and do NOT prefix the owner's or subject's name.",
					Parameters: &genai.Schema{
						Type: genai.TypeObject,
						Properties: map[string]*genai.Schema{
							ArgQuery: {
								Type:        genai.TypeString,
								Description: "Broad, recall-oriented search query using general category keywords, household or topic terms, and semantic synonyms for the topic, rather than a narrow verbatim phrase; do NOT prefix the owner's or subject's name",
							},
						},
						Required: []string{ArgQuery},
					},
				},
				{
					Name:        EndCallToolName,
					Description: "Politely hang up and conclude the phone call once the errand or conversation is done",
					Parameters: &genai.Schema{
						Type: genai.TypeObject,
						Properties: map[string]*genai.Schema{
							"reason": {
								Type:        genai.TypeString,
								Description: "Short explanation of why the call concluded",
							},
						},
					},
				},
			},
		},
	}

	cfg := &genai.LiveConnectConfig{
		ResponseModalities: []genai.Modality{genai.ModalityAudio},
		SpeechConfig: &genai.SpeechConfig{
			VoiceConfig: &genai.VoiceConfig{
				PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
					VoiceName: voiceName,
				},
			},
			LanguageCode: languageCode,
		},
		InputAudioTranscription: &genai.AudioTranscriptionConfig{
			LanguageCodes: []string{languageCode},
		},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{
			LanguageCodes: []string{languageCode},
		},
		RealtimeInputConfig: &genai.RealtimeInputConfig{
			AutomaticActivityDetection: &genai.AutomaticActivityDetection{
				EndOfSpeechSensitivity: genai.EndSensitivityLow,
				SilenceDurationMs:      new(defaultSilenceDurationMs),
			},
		},
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{genai.NewPartFromText(systemPrompt)},
		},
		Tools: tools,
	}
	if strings.Contains(model, "native-audio") {
		cfg.EnableAffectiveDialog = new(true)
	}
	return cfg
}

// BuildAudioInput wraps 16kHz PCM audio bytes in a LiveRealtimeInput message.
func BuildAudioInput(pcm16LEBytes []byte) genai.LiveRealtimeInput {
	return genai.LiveRealtimeInput{
		Audio: &genai.Blob{
			MIMEType: "audio/pcm;rate=16000",
			Data:     pcm16LEBytes,
		},
	}
}

// BuildClientContent constructs a mid-call steer or instruction turn.
func BuildClientContent(text, role string) genai.LiveClientContentInput {
	if role == "" {
		role = genai.RoleUser
	}
	return genai.LiveClientContentInput{
		Turns: []*genai.Content{
			{
				Role:  role,
				Parts: []*genai.Part{genai.NewPartFromText(text)},
			},
		},
		TurnComplete: new(true),
	}
}

// BuildToolResponse wraps the output of a function call in a LiveToolResponseInput message.
func BuildToolResponse(callID, name string, output map[string]any) genai.LiveToolResponseInput {
	return genai.LiveToolResponseInput{
		FunctionResponses: []*genai.FunctionResponse{
			{
				ID:       callID,
				Name:     name,
				Response: output,
			},
		},
	}
}

// ConnectLive connects to the Gemini Live WebSocket endpoint via the official GenAI SDK.
// Because genai.Live.Connect uses websocket.DefaultDialer.Dial without ctx propagation,
// ConnectLive enforces ctx cancellation and deadlines around the connect handshake.
func ConnectLive(ctx context.Context, apiKey, baseURL, model string, cfg *genai.LiveConnectConfig) (LiveSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "gemini live connect")
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{
			BaseURL:    baseURL,
			APIVersion: "v1alpha",
		},
	})
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "gemini live client")
	}

	type connectResult struct {
		sess *genai.Session
		err  error
	}
	resCh := make(chan connectResult, 1)
	go func() {
		sess, connErr := client.Live.Connect(ctx, model, cfg)
		resCh <- connectResult{sess: sess, err: connErr}
	}()

	select {
	case <-ctx.Done():
		go func() {
			if res := <-resCh; res.sess != nil {
				if closeErr := res.sess.Close(); closeErr != nil {
					slog.Warn("prospera: close canceled gemini live session err", "error", closeErr)
				}
			}
		}()
		return nil, oops.In(errDomain).Wrapf(ctx.Err(), "gemini live connect")
	case res := <-resCh:
		if res.err != nil {
			return nil, oops.In(errDomain).Wrapf(res.err, "gemini live connect")
		}
		return res.sess, nil
	}
}
