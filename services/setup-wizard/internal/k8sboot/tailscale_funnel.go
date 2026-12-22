package k8sboot

import (
	"regexp"
	"slices"
	"strings"
)

var (
	tsNetFQDNInLinePattern = regexp.MustCompile(`[a-z0-9-]+(?:\.[a-z0-9-]+)+\.ts\.net`)

	invalidAuthKeyPatterns = []string{
		"invalid key",
		"api key not valid",
		"api key does not exist",
		"invalid authkey",
		"authkey expired",
		"authkey is invalid",
		"authkey not found",
		"key has expired",
		"already used",
		"401 unauthorized",
	}
	funnelNotEnabledPatterns = []string{
		"funnel not available",
		"funnel is not enabled",
		"https is not enabled",
		"not able to issue tls certs",
		"ensure that https is enabled",
		"magicdns must be enabled",
		"magicdns is not enabled",
		"not allowed to enable funnel",
		"missing funnel nodeattrs",
	}
)

// ClassifyTailscaleFunnelLog inspects tailscale-funnel container logs and returns
// a structured error code and user-facing message when a known failure is detected.
func ClassifyTailscaleFunnelLog(logText string) (string, string) {
	return classifyTailscaleFunnelLogForFQDN(logText, "")
}

// lineTargetsOtherTSNetFQDN returns true when a log line names one or more
// .ts.net hostnames and none of them match currentFQDN, preventing stale
// errors emitted during a hostname rename from masking a healthy current node.
func lineTargetsOtherTSNetFQDN(lineLower, currentFQDNLower string) bool {
	if currentFQDNLower == "" {
		return false
	}
	matches := tsNetFQDNInLinePattern.FindAllString(lineLower, -1)
	if len(matches) == 0 {
		return false
	}
	return !slices.Contains(matches, currentFQDNLower)
}

func classifyTailscaleFunnelLogForFQDN(logText, currentFQDN string) (string, string) {
	lower := strings.ToLower(logText)
	if strings.TrimSpace(lower) == "" {
		return "", ""
	}
	for _, pat := range invalidAuthKeyPatterns {
		if strings.Contains(lower, pat) {
			return FunnelErrorInvalidAuthKey, "Tailscale rejected the auth key (invalid, expired, or already used). Generate a new Reusable auth key in the Tailscale Admin Console and retry."
		}
	}
	fqdnLower := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(currentFQDN)), ".")
	for line := range strings.SplitSeq(lower, "\n") {
		for _, pat := range funnelNotEnabledPatterns {
			if strings.Contains(line, pat) {
				if lineTargetsOtherTSNetFQDN(line, fqdnLower) {
					break
				}
				return FunnelErrorFunnelNotEnabled, "Tailscale Funnel is not enabled for this tailnet. Enable MagicDNS and HTTPS Certificates in Tailscale DNS settings, then retry."
			}
		}
	}
	return "", ""
}
