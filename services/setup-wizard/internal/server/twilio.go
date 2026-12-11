package server

import (
	"context"
	"strings"
)

func (s *Server) maybeWireTwilioWebhooks(ctx context.Context, name string, req configureAddonRequest, resp map[string]any) {
	if name != addonTwilio || s.deps.Twilio == nil {
		return
	}
	authToken := strings.TrimSpace(req.Secrets["TWILIO_AUTH_TOKEN"])
	if authToken == "" {
		authToken = s.readInfisicalSecret(ctx, req.ProjectID, "TWILIO_AUTH_TOKEN")
	}
	if authToken == "" || strings.TrimSpace(req.TwilioAccountSID) == "" || strings.TrimSpace(req.TwilioFromNumber) == "" || strings.TrimSpace(req.PublicWebhookBaseURL) == "" {
		return
	}
	res, err := s.deps.Twilio.WirePhoneNumberWebhooks(ctx, req.TwilioAccountSID, authToken, req.TwilioFromNumber, req.PublicWebhookBaseURL)
	if err != nil {
		resp["twilio_webhooks_status"] = "error"
		resp["twilio_webhooks_error"] = err.Error()
		return
	}
	resp["twilio_webhooks_status"] = "wired"
	resp["callback_urls"] = []string{res.VoiceURL, res.SMSURL}
}

func (s *Server) readInfisicalSecret(ctx context.Context, projectID, key string) string {
	getter, ok := s.resolveInfisicalClient(ctx).(secretGetter)
	if !ok || getter == nil {
		return ""
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = s.resolveProjectID(ctx, "")
	}
	if pid == "" {
		return ""
	}
	val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, key)
	if err != nil || !found {
		return ""
	}
	return strings.TrimSpace(val)
}
