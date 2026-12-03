package mediastream

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/oops"
	"google.golang.org/genai"

	"github.com/azylman/aerial/services/prospera/internal/audio"
	"github.com/azylman/aerial/services/prospera/internal/gemini"
	"github.com/azylman/aerial/services/prospera/internal/model"
)

// toolFieldStatus is the tool-response payload key for the outcome status.
const toolFieldStatus = "status"

func (s *MediaStreamSession) recordToolCall(ctx context.Context, fc *genai.FunctionCall) {
	if s.store == nil || fc == nil {
		return
	}
	var rawArgs json.RawMessage
	if len(fc.Args) > 0 {
		encoded, err := json.Marshal(fc.Args)
		if err != nil {
			slog.WarnContext(ctx, "prospera: marshal tool args err", "tool", fc.Name, "error", err)
		} else {
			rawArgs = encoded
		}
	}
	if err := s.store.AppendTranscriptTurn(ctx, s.callID, model.TranscriptTurn{
		Role:       model.RoleToolCall,
		Timestamp:  time.Now().UTC(),
		ToolCallID: fc.ID,
		ToolName:   fc.Name,
		ToolArgs:   rawArgs,
	}); err != nil {
		slog.ErrorContext(ctx, "prospera: append tool_call transcript turn err", "tool", fc.Name, "error", err)
	}
}

func (s *MediaStreamSession) recordToolResult(ctx context.Context, callID, name, resultText, toolErr string) {
	if s.store == nil {
		return
	}
	if err := s.store.AppendTranscriptTurn(ctx, s.callID, model.TranscriptTurn{
		Role:       model.RoleToolResult,
		Text:       resultText,
		Timestamp:  time.Now().UTC(),
		ToolCallID: callID,
		ToolName:   name,
		ToolError:  toolErr,
	}); err != nil {
		slog.ErrorContext(ctx, "prospera: append tool_result transcript turn err", "tool", name, "error", err)
	}
}

func marshalToolPayload(payload map[string]any) string {
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (s *MediaStreamSession) executeToolCall(ctx context.Context, fc *genai.FunctionCall) {
	s.amd.MarkConversationActive()
	s.flushPendingTranscripts(ctx)
	s.recordToolCall(ctx, fc)
	switch fc.Name {
	case "send_dtmf":
		s.toolSendDTMF(ctx, fc)
	case "consult_calendar":
		s.toolConsultCalendar(ctx, fc)
	case "consult_memory":
		s.toolConsultMemory(ctx, fc)
	case gemini.EndCallToolName:
		s.toolEndCall(ctx, fc)
	}
}

func (s *MediaStreamSession) toolSendDTMF(ctx context.Context, fc *genai.FunctionCall) {
	var digits string
	if rawDigits, ok := fc.Args[gemini.ArgDigits].(string); ok {
		digits = rawDigits
	}
	dtmfBytes, err := audio.SynthesizeDTMFMuLaw(digits)
	if err != nil {
		s.recordToolResult(ctx, fc.ID, fc.Name, "", err.Error())
		resp := gemini.BuildToolResponse(fc.ID, fc.Name, map[string]any{"error": err.Error()})
		if sendErr := s.sendGeminiToolResponse(resp); sendErr != nil {
			slog.WarnContext(ctx, "prospera: send tool response err", "error", sendErr)
		}
		return
	}
	s.enqueueOutboundUlaw(dtmfBytes)
	payload := map[string]any{toolFieldStatus: "sent", gemini.ArgDigits: digits}
	s.recordToolResult(ctx, fc.ID, fc.Name, marshalToolPayload(payload), "")
	resp := gemini.BuildToolResponse(fc.ID, fc.Name, payload)
	if sendErr := s.sendGeminiToolResponse(resp); sendErr != nil {
		slog.WarnContext(ctx, "prospera: send tool response err", "error", sendErr)
	}
}

func (s *MediaStreamSession) sendGeminiToolResult(ctx context.Context, callID, name, res string, err error, fallback string) {
	var resp genai.LiveToolResponseInput
	switch {
	case err != nil:
		s.recordToolResult(ctx, callID, name, "", err.Error())
		resp = gemini.BuildToolResponse(callID, name, map[string]any{"error": err.Error()})
	case res != "":
		s.recordToolResult(ctx, callID, name, res, "")
		resp = gemini.BuildToolResponse(callID, name, map[string]any{"result": res})
	default:
		s.recordToolResult(ctx, callID, name, fallback, "")
		resp = gemini.BuildToolResponse(callID, name, map[string]any{"result": fallback})
	}
	if sendErr := s.sendGeminiToolResponse(resp); sendErr != nil {
		slog.WarnContext(ctx, "prospera: send tool response err", "error", sendErr)
	}
}

func (s *MediaStreamSession) toolConsultCalendar(ctx context.Context, fc *genai.FunctionCall) {
	var q, start, end string
	if v, ok := fc.Args[gemini.ArgQuery].(string); ok {
		q = v
	}
	if v, ok := fc.Args["start_iso"].(string); ok {
		start = v
	}
	if v, ok := fc.Args["end_iso"].(string); ok {
		end = v
	}
	if s.consultClient == nil {
		s.sendGeminiToolResult(ctx, fc.ID, fc.Name, "", nil, "Calendar unavailable")
		return
	}
	res, err := s.consultClient.ConsultCalendar(ctx, q, start, end)
	s.sendGeminiToolResult(ctx, fc.ID, fc.Name, res, err, "Calendar unavailable")
}

func (s *MediaStreamSession) toolConsultMemory(ctx context.Context, fc *genai.FunctionCall) {
	var q string
	if v, ok := fc.Args[gemini.ArgQuery].(string); ok {
		q = v
	}
	if s.consultClient == nil {
		s.sendGeminiToolResult(ctx, fc.ID, fc.Name, "", nil, "Memory unavailable")
		return
	}
	res, err := s.consultClient.ConsultMemory(ctx, q)
	s.sendGeminiToolResult(ctx, fc.ID, fc.Name, res, err, "Memory unavailable")
}

func (s *MediaStreamSession) toolEndCall(ctx context.Context, fc *genai.FunctionCall) {
	var reason string
	if v, ok := fc.Args["reason"].(string); ok {
		reason = v
	}
	payload := map[string]any{toolFieldStatus: "ending", "reason": reason}
	s.recordToolResult(ctx, fc.ID, fc.Name, marshalToolPayload(payload), "")
	resp := gemini.BuildToolResponse(fc.ID, fc.Name, payload)
	if sendErr := s.sendGeminiToolResponse(resp); sendErr != nil {
		slog.WarnContext(ctx, "prospera: send tool response err", "error", sendErr)
	}
	s.InitiateHangup(reason)
}

func (s *MediaStreamSession) reconnectGemini(ctx context.Context) bool {
	fallbackModel := "gemini-3.1-flash-live-preview"
	if s.cfg != nil && s.cfg.GeminiFallbackModel != "" {
		fallbackModel = s.cfg.GeminiFallbackModel
	}

	liveCfg := gemini.BuildLiveConnectConfig(fallbackModel, s.systemPrompt, s.voiceName(), s.language)
	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	defer dialCancel()

	newSess, err := s.dialGemini(dialCtx, fallbackModel, liveCfg)
	if err != nil {
		return false
	}

	s.mu.Lock()
	if s.closed || ctx.Err() != nil {
		s.mu.Unlock()
		if closeErr := newSess.Close(); closeErr != nil {
			slog.WarnContext(ctx, "prospera: close stale reconnect gemini session err", "error", closeErr)
		}
		return false
	}
	if s.geminiSession != nil {
		if closeErr := s.geminiSession.Close(); closeErr != nil {
			slog.WarnContext(ctx, "prospera: close prev gemini session err", "error", closeErr)
		}
	}
	s.geminiSession = newSess
	s.mu.Unlock()

	// Replay brief conversation prompt
	reconnectTurn := gemini.BuildClientContent("Connection restored. Continue conversation seamlessly.", "user")
	if err := s.sendGeminiClientContent(reconnectTurn); err != nil {
		return false
	}
	return true
}

func (s *MediaStreamSession) voiceName() string {
	if s.cfg != nil && strings.TrimSpace(s.cfg.GeminiVoiceName) != "" {
		return strings.TrimSpace(s.cfg.GeminiVoiceName)
	}
	return "Kore"
}

func (s *MediaStreamSession) enqueueOutboundUlaw(ulawBytes []byte) {
	const frameSize = 160 // 20ms at 8kHz
	for i := 0; i < len(ulawBytes); i += frameSize {
		end := min(i+frameSize, len(ulawBytes))
		chunk := make([]byte, end-i)
		copy(chunk, ulawBytes[i:end])

		select {
		case s.outboundFrames <- chunk:
		default:
			// Buffer full; discard oldest to avoid unbounded lag
			select {
			case <-s.outboundFrames:
			default:
			}
			s.outboundFrames <- chunk
		}
	}
}

func (s *MediaStreamSession) drainOutboundQueue() {
	for {
		select {
		case <-s.outboundFrames:
		default:
			return
		}
	}
}

func (s *MediaStreamSession) popTalkspurtPayload(firstFrame []byte, inTalkspurt bool) []byte {
	if inTalkspurt {
		return firstFrame
	}
	const prebufferFrames = 3 // 60ms initial cushion at start of each talkspurt
	combined := make([]byte, 0, len(firstFrame)*prebufferFrames)
	combined = append(combined, firstFrame...)
	for i := 1; i < prebufferFrames; i++ {
		select {
		case extra, ok := <-s.outboundFrames:
			if ok && len(extra) > 0 {
				combined = append(combined, extra...)
			}
		default:
			return combined
		}
	}
	return combined
}

func (s *MediaStreamSession) pacerLoop(ctx context.Context) {
	ticker := time.NewTicker(s.pacerInterval)
	defer ticker.Stop()

	inTalkspurt := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			select {
			case frame, ok := <-s.outboundFrames:
				if ok && len(frame) > 0 {
					s.sendTwilioMedia(s.popTalkspurtPayload(frame, inTalkspurt))
					inTalkspurt = true
				}
			default:
				inTalkspurt = false
				s.mu.Lock()
				pending := s.hangupPending && !s.hangupMarkSent
				s.mu.Unlock()
				if pending {
					s.mu.Lock()
					s.hangupMarkSent = true
					s.mu.Unlock()
					s.sendTwilioMark("hangup")
				}
			}
		}
	}
}

func (s *MediaStreamSession) sendTwilioMedia(frame []byte) {
	s.mu.Lock()
	streamSID := s.streamSID
	s.mu.Unlock()
	if streamSID == "" {
		return
	}
	s.recordOutboundUlaw(frame)

	payload := base64.StdEncoding.EncodeToString(frame)
	msg := map[string]any{
		twilioKeyEvent:     twilioEventMedia,
		twilioKeyStreamSid: streamSID,
		twilioEventMedia: map[string]string{
			"payload": payload,
		},
	}
	s.sendTwilioJSON(msg)
}

func (s *MediaStreamSession) sendTwilioClear() {
	s.mu.Lock()
	streamSID := s.streamSID
	if s.outCursor > s.inCursor && s.inCursor <= len(s.recordedPCM) {
		s.recordedPCM = s.recordedPCM[:s.inCursor]
		s.outCursor = s.inCursor
	}
	s.mu.Unlock()
	if streamSID == "" {
		return
	}

	msg := map[string]any{
		twilioKeyEvent:     "clear",
		twilioKeyStreamSid: streamSID,
	}
	s.sendTwilioJSON(msg)
}

func (s *MediaStreamSession) sendTwilioMark(name string) {
	s.mu.Lock()
	streamSID := s.streamSID
	s.mu.Unlock()
	if streamSID == "" {
		return
	}

	msg := map[string]any{
		twilioKeyEvent:     twilioEventMark,
		twilioKeyStreamSid: streamSID,
		twilioEventMark: map[string]string{
			"name": name,
		},
	}
	s.sendTwilioJSON(msg)
}

func (s *MediaStreamSession) sendTwilioJSON(v any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.twilioConn != nil {
		if err := s.twilioConn.WriteJSON(v); err != nil {
			slog.Warn("prospera: write twilio json err", "error", err)
		}
	}
}

func (s *MediaStreamSession) sendGeminiAudio(input genai.LiveRealtimeInput) error {
	s.geminiWriteMu.Lock()
	defer s.geminiWriteMu.Unlock()
	s.mu.Lock()
	sess := s.geminiSession
	s.mu.Unlock()
	if sess == nil {
		return oops.In(errDomain).New("gemini session is nil")
	}
	return sess.SendRealtimeInput(input)
}

func (s *MediaStreamSession) sendGeminiClientContent(input genai.LiveClientContentInput) error {
	s.geminiWriteMu.Lock()
	defer s.geminiWriteMu.Unlock()
	s.mu.Lock()
	sess := s.geminiSession
	s.mu.Unlock()
	if sess == nil {
		return oops.In(errDomain).New("gemini session is nil")
	}
	return sess.SendClientContent(input)
}

func (s *MediaStreamSession) sendGeminiToolResponse(input genai.LiveToolResponseInput) error {
	s.geminiWriteMu.Lock()
	defer s.geminiWriteMu.Unlock()
	s.mu.Lock()
	sess := s.geminiSession
	s.mu.Unlock()
	if sess == nil {
		return oops.In(errDomain).New("gemini session is nil")
	}
	return sess.SendToolResponse(input)
}
