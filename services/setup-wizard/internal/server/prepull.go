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

// buildAddonPrepullAllowlist returns only shell-bearing third-party addon images.
// First-party Go addon images (aerial-bsky-mcp, aerial-prospera) are small
// distroless images without /bin/sh, so PrepullImage's `sh -c "exit 0"` command
// would fail with BackoffLimitExceeded.
func buildAddonPrepullAllowlist(_ string) map[string]prepullTarget {
	return map[string]prepullTarget{
		addonGoogle: {
			jobName: "prepull-google-mcp",
			image:   "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1",
		},
		addonTailscaleFunnel: {
			jobName: "prepull-tailscale-funnel",
			image:   "ghcr.io/tailscale/tailscale:v1.106.4",
		},
	}
}

func (s *Server) handlePrepullAddons(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Addons []string `json:"addons"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	allowlist := buildAddonPrepullAllowlist("")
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
