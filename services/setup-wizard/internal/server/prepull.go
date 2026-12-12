package server

import (
	"log/slog"
	"net/http"
	"strings"
)

type prepullTarget struct {
	jobName string
	image   string
}

var addonPrepullAllowlist = map[string]prepullTarget{
	addonGoogle: {
		jobName: "prepull-google-mcp",
		image:   "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1",
	},
	addonBluesky: {
		jobName: "prepull-bsky-mcp",
		image:   "ghcr.io/azylman/aerial-bsky-mcp:latest",
	},
	addonTwilio: {
		jobName: "prepull-prospera",
		image:   "ghcr.io/azylman/aerial-prospera:latest",
	},
	addonTailscaleFunnel: {
		jobName: "prepull-tailscale-funnel",
		image:   "ghcr.io/tailscale/tailscale:v1.106.4",
	},
}

func (s *Server) handlePrepullAddons(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Addons []string `json:"addons"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	triggered := make([]string, 0, len(req.Addons))
	seen := make(map[string]struct{}, len(req.Addons))
	for _, raw := range req.Addons {
		name := strings.ToLower(strings.TrimSpace(raw))
		target, ok := addonPrepullAllowlist[name]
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
