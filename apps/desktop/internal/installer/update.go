package installer

import (
	"context"
	"strconv"
	"strings"
)

// DesktopUpdateInfo describes the result of checking the GitHub Releases feed
// for a newer Aerial Desktop release.
type DesktopUpdateInfo struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	ReleaseURL      string `json:"release_url,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
}

// VMUpdateInfo describes the result of checking the GitHub Releases feed
// for a newer Aerial VM runtime image release.
type VMUpdateInfo struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
}

func parseSemver(raw string) ([3]int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "desktop/")
	s = strings.TrimPrefix(s, "vm/")
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return [3]int{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, part := range parts {
		if part == "" {
			return [3]int{}, false
		}
		for j := 0; j < len(part); j++ {
			if part[j] < '0' || part[j] > '9' {
				return [3]int{}, false
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// CompareSemver compares two SemVer strings (stripping optional "desktop/", "vm/", and "v" prefixes).
// It returns -1 when current < latest, 0 when equal or unparseable, and 1 when current > latest.
func CompareSemver(current, latest string) int {
	a, okA := parseSemver(current)
	b, okB := parseSemver(latest)
	if !okA || !okB {
		return 0
	}
	for i := range a {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func (f *ReleaseFetcher) releaseTagURL(tag string) string {
	base := strings.TrimRight(f.baseURL, "/")
	if prefix, ok := strings.CutSuffix(base, "/releases/download"); ok {
		return prefix + "/releases/tag/" + tag
	}
	return base + "/releases/tag/" + tag
}

// CheckDesktopUpdate queries the GitHub Releases Atom feed for the newest stable
// desktop/v* release and reports whether an update is available relative to currentVersion.
func (f *ReleaseFetcher) CheckDesktopUpdate(ctx context.Context, currentVersion string) (DesktopUpdateInfo, error) {
	trimmedCurrent := strings.TrimSpace(currentVersion)
	info := DesktopUpdateInfo{
		CurrentVersion: trimmedCurrent,
	}

	feed, err := f.fetchReleasesFeed(ctx)
	if err != nil {
		return DesktopUpdateInfo{}, err
	}

	var latestTag string
	for _, entry := range feed.Entries {
		tag := extractAtomReleaseTag(entry.ID)
		if tag == "" {
			continue
		}
		suffix, ok := strings.CutPrefix(tag, "desktop/v")
		if !ok || strings.Contains(suffix, "-") {
			continue
		}
		if _, valid := parseSemver(suffix); !valid {
			continue
		}
		if latestTag == "" || CompareSemver(latestTag, tag) < 0 {
			latestTag = tag
		}
	}
	if latestTag == "" {
		return info, nil
	}

	info.LatestVersion = latestTag
	info.ReleaseURL = f.releaseTagURL(latestTag)
	if trimmedCurrent != "" && !strings.EqualFold(trimmedCurrent, "dev") {
		if _, valid := parseSemver(trimmedCurrent); valid && CompareSemver(trimmedCurrent, latestTag) < 0 {
			info.UpdateAvailable = true
		}
	}
	return info, nil
}

// CheckVMUpdate queries the GitHub Releases Atom feed for the newest stable
// vm/v* release and reports whether an update is available relative to currentVersion.
func (f *ReleaseFetcher) CheckVMUpdate(ctx context.Context, currentVersion string) (VMUpdateInfo, error) {
	trimmedCurrent := strings.TrimSpace(currentVersion)
	info := VMUpdateInfo{
		CurrentVersion: trimmedCurrent,
	}

	latestTag, err := f.ResolveLatestVMVersion(ctx)
	if err != nil {
		return VMUpdateInfo{}, err
	}

	info.LatestVersion = latestTag
	if trimmedCurrent != "" &&
		!strings.EqualFold(trimmedCurrent, "dev") &&
		!strings.EqualFold(trimmedCurrent, "latest") {
		if _, valid := parseSemver(trimmedCurrent); valid && CompareSemver(trimmedCurrent, latestTag) < 0 {
			info.UpdateAvailable = true
		}
	}
	return info, nil
}
