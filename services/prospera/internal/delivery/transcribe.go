package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/samber/oops"
	"google.golang.org/genai"

	"github.com/azylman/aerial/services/prospera/internal/config"
)

func resolveRESTModel(cfg *config.Config) string {
	if cfg != nil && cfg.GeminiFallbackModel != "" && !strings.Contains(cfg.GeminiFallbackModel, "live") {
		return cfg.GeminiFallbackModel
	}
	return "gemini-3.5-flash-lite"
}

func (r *Reporter) newGeminiClient(ctx context.Context, cfg *config.Config) (*genai.Client, error) {
	if cfg == nil || strings.TrimSpace(cfg.GeminiAPIKey) == "" {
		return nil, oops.In(errDomain).Errorf("reporter: gemini api key not configured")
	}
	return genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:     cfg.GeminiAPIKey,
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: r.externalClient,
		HTTPOptions: genai.HTTPOptions{
			BaseURL:    r.geminiBaseURL,
			APIVersion: "v1beta",
		},
	})
}

func (r *Reporter) generateGeminiSummary(ctx context.Context, cfg *config.Config, prompt string) (string, error) {
	client, err := r.newGeminiClient(ctx, cfg)
	if err != nil {
		return "", err
	}

	resp, err := client.Models.GenerateContent(ctx, resolveRESTModel(cfg), genai.Text(prompt), &genai.GenerateContentConfig{})
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "reporter: generate gemini summary")
	}

	text := resp.Text()
	if strings.TrimSpace(text) == "" {
		return "", oops.In(errDomain).Errorf("reporter: no text in gemini candidate")
	}
	return text, nil
}

func (r *Reporter) transcribeAudio(ctx context.Context, cfg *config.Config, audioBytes []byte, contentType string) (string, error) {
	// First attempt: Whisper STT endpoint
	if cfg != nil && strings.TrimSpace(cfg.WhisperURL) != "" {
		text, err := r.transcribeViaWhisper(ctx, cfg, audioBytes)
		if err == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
	}

	// Fallback attempt: Gemini Flash inline audio transcription
	if cfg != nil && strings.TrimSpace(cfg.GeminiAPIKey) != "" {
		text, err := r.transcribeViaGeminiFlash(ctx, cfg, audioBytes, contentType)
		if err == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
	}

	return "", oops.In(errDomain).Errorf("reporter: all transcription backends failed")
}

func (r *Reporter) transcribeViaWhisper(ctx context.Context, cfg *config.Config, audioBytes []byte) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", "voicemail.wav")
	if err != nil {
		return "", err
	}
	if _, err = part.Write(audioBytes); err != nil {
		return "", err
	}
	if err = writer.WriteField("model", "whisper-1"); err != nil {
		return "", err
	}
	if err = writer.Close(); err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(cfg.WhisperURL, "/") + "/v1/audio/transcriptions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := r.externalClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", oops.In(errDomain).Errorf("whisper returned status %d", resp.StatusCode)
	}

	var res struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", err
	}
	return res.Text, nil
}

func (r *Reporter) transcribeViaGeminiFlash(ctx context.Context, cfg *config.Config, audioBytes []byte, contentType string) (string, error) {
	client, err := r.newGeminiClient(ctx, cfg)
	if err != nil {
		return "", err
	}

	content := genai.NewContentFromParts([]*genai.Part{
		genai.NewPartFromBytes(audioBytes, contentType),
		genai.NewPartFromText("Please transcribe this voicemail audio recording verbatim. Output only the transcript."),
	}, genai.RoleUser)

	resp, err := client.Models.GenerateContent(ctx, resolveRESTModel(cfg), []*genai.Content{content}, &genai.GenerateContentConfig{})
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "reporter: transcribe via gemini flash")
	}

	text := resp.Text()
	if strings.TrimSpace(text) == "" {
		return "", oops.In(errDomain).Errorf("gemini returned no transcription text")
	}
	return text, nil
}
