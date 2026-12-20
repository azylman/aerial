package server

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
)

const defaultImageRegistry = "ghcr.io/azylman"

type prepullTarget struct {
	jobName string
	image   string
}

func resolveImageRegistry(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return defaultImageRegistry
	}
	return trimmed
}

func buildAddonPrepullAllowlist(registry string) map[string]prepullTarget {
	reg := resolveImageRegistry(registry)
	return map[string]prepullTarget{
		addonGoogle: {
			jobName: "prepull-google-mcp",
			image:   "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1",
		},
		addonBluesky: {
			jobName: "prepull-bsky-mcp",
			image:   reg + "/aerial-bsky-mcp:latest",
		},
		addonTwilio: {
			jobName: "prepull-prospera",
			image:   reg + "/aerial-prospera:latest",
		},
		addonTailscaleFunnel: {
			jobName: "prepull-tailscale-funnel",
			image:   "ghcr.io/tailscale/tailscale:v1.106.4",
		},
	}
}

func (s *Server) imageRegistry() string {
	if strings.TrimSpace(s.deps.ImageRegistry) != "" {
		return s.deps.ImageRegistry
	}
	return os.Getenv("IMAGE_REGISTRY")
}

func (s *Server) handlePrepullAddons(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Addons []string `json:"addons"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	allowlist := buildAddonPrepullAllowlist(s.imageRegistry())
	triggered := make([]string, 0, len(req.Addons))
	seen := make(map[string]struct{}, len(req.Addons))
	for _, raw := range req.Addons {
		name := strings.ToLower(strings.TrimSpace(raw))
		target, ok := allowlist[name]
		if !ok {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if s.deps.K8s != nil {
			if err := s.deps.K8s.PrepullImage(r.Context(), target.jobName, target.image); err != nil {
				slog.WarnContext(r.Context(), "best-effort addon image prepull failed", "addon", name, "job_name", target.jobName, "error", err)
			}
		}
		triggered = append(triggered, name)
	}
	writeJSON(w, http.StatusOK, map[string]any{"triggered": triggered})
}
