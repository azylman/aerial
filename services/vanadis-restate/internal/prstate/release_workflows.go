package prstate

import "strings"

// releaseWorkflowJobName maps main-branch release and base-image workflow paths
// in azylman/aerial to their canonical rollout job names.
func releaseWorkflowJobName(repo, workflowPath string) (string, bool) {
	if !strings.EqualFold(strings.TrimSpace(repo), "azylman/aerial") {
		return "", false
	}
	switch strings.TrimSpace(workflowPath) {
	case ".github/workflows/desktop-macos-release.yml":
		return "desktop-macos-release", true
	case ".github/workflows/local-vm-image.yml":
		return "local-vm-image", true
	case ".github/workflows/base-images.yml":
		return "base-images", true
	default:
		return "", false
	}
}
