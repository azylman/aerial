package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
)

const (
	maxCorePinBodyBytes = 1 << 20
	corePinPath         = "k8s/core-pin.yaml"
	kindKustomization   = "Kustomization"
)

var (
	corePinSHAPattern    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	corePinTagKeyPattern = regexp.MustCompile(`^TAG_AERIAL_[A-Z0-9_]+$`)
)

// CorePinCheckpoint represents a required intermediate upgrade stop recorded in core-images.json.
type CorePinCheckpoint struct {
	Commit string            `json:"commit"`
	Tags   map[string]string `json:"tags"`
	Reason string            `json:"reason,omitempty"`
}

// CorePinSnapshot represents the lockfile published on the aerial image-tags branch.
type CorePinSnapshot struct {
	Commit      string              `json:"commit"`
	Tags        map[string]string   `json:"tags"`
	Checkpoints []CorePinCheckpoint `json:"checkpoints,omitempty"`
	History     []string            `json:"history,omitempty"`
}

// CorePinFetcher retrieves the current core commit and per-service image SHA pins.
type CorePinFetcher interface {
	FetchCorePin(ctx context.Context) (CorePinSnapshot, error)
}

// HTTPCorePinFetcher fetches and validates core-images.json over HTTP.
type HTTPCorePinFetcher struct {
	url        string
	httpClient *http.Client
}

// NewHTTPCorePinFetcher constructs an HTTPCorePinFetcher with an explicit HTTP transport.
func NewHTTPCorePinFetcher(rawURL string, client *http.Client) *HTTPCorePinFetcher {
	hc := client
	if hc == nil {
		hc = &http.Client{
			Transport: &http.Transport{},
			Timeout:   defaultHTTPTimeout,
		}
	}
	return &HTTPCorePinFetcher{
		url:        strings.TrimSpace(rawURL),
		httpClient: hc,
	}
}

// FetchCorePin fetches, bounds, decodes, and validates core-images.json.
func (f *HTTPCorePinFetcher) FetchCorePin(ctx context.Context) (CorePinSnapshot, error) {
	if f.url == "" {
		return CorePinSnapshot{}, oops.In(errDomain).New("core pin URL is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, http.NoBody)
	if err != nil {
		return CorePinSnapshot{}, oops.In(errDomain).Wrapf(err, "build core pin request")
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return CorePinSnapshot{}, oops.In(errDomain).Wrapf(err, "fetch core pin lockfile")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return CorePinSnapshot{}, oops.In(errDomain).
			With("status_code", resp.StatusCode).
			Errorf("core pin lockfile returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCorePinBodyBytes+1))
	if err != nil {
		return CorePinSnapshot{}, oops.In(errDomain).Wrapf(err, "read core pin lockfile")
	}
	if len(body) > maxCorePinBodyBytes {
		return CorePinSnapshot{}, oops.In(errDomain).New("core pin lockfile exceeds 1 MiB limit")
	}

	var snap CorePinSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return CorePinSnapshot{}, oops.In(errDomain).Wrapf(err, "decode core pin lockfile")
	}
	if err := validateCorePinSnapshot(snap); err != nil {
		return CorePinSnapshot{}, err
	}
	return snap, nil
}

func validateCorePinTags(tags map[string]string, scope string) error {
	if len(tags) == 0 {
		return oops.In(errDomain).Errorf("%s tags must not be empty", scope)
	}
	for k, v := range tags {
		if !corePinTagKeyPattern.MatchString(k) {
			return oops.In(errDomain).With("tag_key", k).Errorf("invalid %s tag key %q", scope, k)
		}
		if !corePinSHAPattern.MatchString(v) {
			return oops.In(errDomain).With("tag_key", k).With("tag_value", v).Errorf("invalid %s SHA for %q", scope, k)
		}
	}
	return nil
}

func validateCorePinSnapshot(snap CorePinSnapshot) error {
	if !corePinSHAPattern.MatchString(snap.Commit) {
		return oops.In(errDomain).With("commit", snap.Commit).New("core pin commit must be a 40-char lowercase hex SHA")
	}
	if err := validateCorePinTags(snap.Tags, "core pin"); err != nil {
		return err
	}
	for i, cp := range snap.Checkpoints {
		if !corePinSHAPattern.MatchString(cp.Commit) {
			return oops.In(errDomain).With("checkpoint_index", i).With("commit", cp.Commit).New("core pin checkpoint commit must be a 40-char lowercase hex SHA")
		}
		if err := validateCorePinTags(cp.Tags, "core pin checkpoint"); err != nil {
			return err
		}
	}
	for i, h := range snap.History {
		if !corePinSHAPattern.MatchString(h) {
			return oops.In(errDomain).With("history_index", i).With("commit", h).New("core pin history commit must be a 40-char lowercase hex SHA")
		}
	}
	return nil
}

func pendingCorePinCheckpoints(currentCommit string, snap CorePinSnapshot) []CorePinCheckpoint {
	historyPos := make(map[string]int, len(snap.History))
	for i, h := range snap.History {
		if _, exists := historyPos[h]; !exists {
			historyPos[h] = i
		}
	}

	if curPos, known := historyPos[currentCommit]; known {
		var pending []CorePinCheckpoint
		for _, cp := range snap.Checkpoints {
			if cp.Commit == currentCommit || cp.Commit == snap.Commit {
				continue
			}
			if cpPos, cpKnown := historyPos[cp.Commit]; cpKnown && cpPos <= curPos {
				continue
			}
			pending = append(pending, cp)
		}
		return pending
	}

	startIdx := 0
	for i, cp := range snap.Checkpoints {
		if cp.Commit == currentCommit {
			startIdx = i + 1
			break
		}
	}
	var pending []CorePinCheckpoint
	for _, cp := range snap.Checkpoints[startIdx:] {
		if cp.Commit == currentCommit || cp.Commit == snap.Commit {
			continue
		}
		pending = append(pending, cp)
	}
	return pending
}

// ResolveNextCorePinTarget returns the earliest required upgrade checkpoint
// after currentCommit (when currentCommit is not already at or past all
// checkpoints), or snap itself when no intermediate checkpoint applies.
func ResolveNextCorePinTarget(currentCommit string, snap CorePinSnapshot) (CorePinSnapshot, int) {
	if len(snap.Checkpoints) == 0 || currentCommit == snap.Commit {
		return snap, 0
	}

	pending := pendingCorePinCheckpoints(currentCommit, snap)
	if len(pending) == 0 {
		return snap, 0
	}

	next := pending[0]
	return CorePinSnapshot{
		Commit: next.Commit,
		Tags:   next.Tags,
	}, len(pending)
}

// RenderCorePinConfigMap renders ConfigMap/aerial-core-pin in namespace flux-system
// with kustomize.toolkit.fluxcd.io/substitute: disabled and lexicographically sorted keys.
func RenderCorePinConfigMap(tags map[string]string) string {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	lines := make([]string, 0, 9+len(keys))
	lines = append(lines,
		"apiVersion: v1",
		"kind: ConfigMap",
		"metadata:",
		"  name: aerial-core-pin",
		"  namespace: flux-system",
		"  annotations:",
		"    kustomize.toolkit.fluxcd.io/substitute: disabled",
		"data:",
	)
	for _, k := range keys {
		lines = append(lines, "  "+k+": "+strconv.Quote(tags[k]))
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

// PatchClusterOverridesCorePin updates a multi-document k8s/cluster-overrides.yaml
// in place while preserving comments and mixed indentation:
//   - GitRepository/aerial: sets ref.commit alongside ref.branch
//   - Kustomization/aerial-core: sets AERIAL_CORE_REF in postBuild.substitute
//   - Kustomization/aerial-infra, Kustomization/aerial-migrate, and Kustomization/aerial-core:
//     idempotently inserts ConfigMap/aerial-core-pin (optional: true) immediately before
//     aerial-image-tags in postBuild.substituteFrom.
func PatchClusterOverridesCorePin(existingYAML, commitSHA string) (string, bool) {
	lines := strings.Split(existingYAML, "\n")

	var out []string
	var doc []string
	flushDoc := func() {
		if len(doc) == 0 {
			return
		}
		out = append(out, patchCorePinDocLines(doc, commitSHA)...)
		doc = nil
	}

	for _, line := range lines {
		if strings.TrimSpace(line) == "---" {
			flushDoc()
			out = append(out, line)
			continue
		}
		doc = append(doc, line)
	}
	flushDoc()

	result := strings.Join(out, "\n")
	return result, result != existingYAML
}

func leadingWhitespace(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func docKindAndName(docLines []string) (string, string) {
	var kind, name string
	inMetadata := false
	metaIndent := 0
	for _, line := range docLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(leadingWhitespace(line))
		if indent == 0 {
			inMetadata = trimmed == "metadata:"
			metaIndent = 0
			if v, ok := strings.CutPrefix(trimmed, "kind:"); ok {
				kind = strings.TrimSpace(v)
			}
			continue
		}
		if !inMetadata {
			continue
		}
		if metaIndent > 0 && indent <= metaIndent {
			inMetadata = false
			continue
		}
		if metaIndent == 0 {
			metaIndent = indent
		}
		if indent == metaIndent {
			if v, ok := strings.CutPrefix(trimmed, "name:"); ok {
				name = strings.TrimSpace(v)
			}
		}
	}
	return kind, name
}

func patchCorePinDocLines(docLines []string, commitSHA string) []string {
	kind, name := docKindAndName(docLines)
	switch {
	case kind == "GitRepository" && name == "aerial":
		return patchGitRepoAerialCommit(docLines, commitSHA)
	case kind == kindKustomization && name == "aerial-core":
		patched := patchAerialCoreRef(docLines, commitSHA)
		return patchSubstituteFromCorePin(patched)
	case kind == kindKustomization && (name == "aerial-infra" || name == "aerial-migrate"):
		return patchSubstituteFromCorePin(docLines)
	default:
		return docLines
	}
}

func patchGitRepoAerialCommit(docLines []string, commitSHA string) []string {
	commitLine := "commit: " + strconv.Quote(commitSHA)
	refIdx := -1
	refIndent := -1
	branchIdx := -1
	branchIndent := ""

	out := slices.Clone(docLines)
	for i, line := range out {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indentStr := leadingWhitespace(line)
		indent := len(indentStr)

		if refIdx < 0 {
			if trimmed == "ref:" {
				refIdx = i
				refIndent = indent
			}
			continue
		}
		if indent <= refIndent {
			break
		}
		if strings.HasPrefix(trimmed, "commit:") {
			out[i] = indentStr + commitLine
			return out
		}
		if strings.HasPrefix(trimmed, "branch:") && branchIdx < 0 {
			branchIdx = i
			branchIndent = indentStr
		}
	}

	if refIdx < 0 {
		return out
	}
	if branchIdx >= 0 {
		return slices.Insert(out, branchIdx+1, branchIndent+commitLine)
	}
	return slices.Insert(out, refIdx+1, leadingWhitespace(out[refIdx])+"  "+commitLine)
}

func patchAerialCoreRef(docLines []string, commitSHA string) []string {
	coreRefLine := "AERIAL_CORE_REF: " + strconv.Quote(commitSHA)
	out := slices.Clone(docLines)

	anchorIdx := -1
	subIdx := -1
	for i, line := range out {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indentStr := leadingWhitespace(line)
		if strings.HasPrefix(trimmed, "AERIAL_CORE_REF:") {
			out[i] = indentStr + coreRefLine
			return out
		}
		if strings.HasPrefix(trimmed, "AERIAL_CONFIG_REPO_URL:") && anchorIdx < 0 {
			anchorIdx = i
		}
		if trimmed == "substitute:" && subIdx < 0 {
			subIdx = i
		}
	}

	switch {
	case anchorIdx >= 0:
		return slices.Insert(out, anchorIdx+1, leadingWhitespace(out[anchorIdx])+coreRefLine)
	case subIdx >= 0:
		return slices.Insert(out, subIdx+1, leadingWhitespace(out[subIdx])+"  "+coreRefLine)
	default:
		return out
	}
}

func patchSubstituteFromCorePin(docLines []string) []string {
	subFromIdx := -1
	subFromIndent := -1
	imageTagsIdx := -1

	for i, line := range docLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(leadingWhitespace(line))
		if subFromIdx < 0 {
			if trimmed == "substituteFrom:" {
				subFromIdx = i
				subFromIndent = indent
			}
			continue
		}
		if indent < subFromIndent || (indent == subFromIndent && !strings.HasPrefix(trimmed, "-")) {
			break
		}
		if trimmed == "name: aerial-core-pin" || trimmed == "- name: aerial-core-pin" {
			return docLines
		}
		if (trimmed == "name: aerial-image-tags" || trimmed == "- name: aerial-image-tags") && imageTagsIdx < 0 {
			imageTagsIdx = i
		}
	}

	if imageTagsIdx < 0 {
		return docLines
	}

	insertIdx, itemIndent := findSubstituteFromItemStart(docLines, subFromIdx, imageTagsIdx)
	entry := []string{
		itemIndent + "- kind: ConfigMap",
		itemIndent + "  name: aerial-core-pin",
		itemIndent + "  optional: true",
	}
	return slices.Insert(slices.Clone(docLines), insertIdx, entry...)
}

func findSubstituteFromItemStart(docLines []string, subFromIdx, imageTagsIdx int) (int, string) {
	if strings.HasPrefix(strings.TrimSpace(docLines[imageTagsIdx]), "-") {
		return imageTagsIdx, leadingWhitespace(docLines[imageTagsIdx])
	}
	for j := imageTagsIdx - 1; j > subFromIdx; j-- {
		t := strings.TrimSpace(docLines[j])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "-") {
			return j, leadingWhitespace(docLines[j])
		}
	}
	return imageTagsIdx, leadingWhitespace(docLines[imageTagsIdx])
}

func (*Server) applyBootstrapCorePin(
	prefetched bootstrapPrefetch,
	overridesChanged bool,
	files map[string]string,
	resp map[string]any,
) (bool, error) {
	if !prefetched.corePinFetched {
		return overridesChanged, nil
	}
	if prefetched.corePinErr != nil {
		resp["core_pin_warning"] = "Could not fetch core image pin lockfile; cluster will track aerial main until pinned manually."
		return overridesChanged, nil //nolint:nilerr // core pin fetch failure is non-fatal; warning recorded in response
	}
	snap := prefetched.corePinSnap

	if prefetched.overridesExist {
		baseOverrides := prefetched.existingOverrides
		if current, ok := files[clusterOverridesPath]; ok {
			baseOverrides = current
		}
		if pinnedOverrides, changed := PatchClusterOverridesCorePin(baseOverrides, snap.Commit); changed {
			files[clusterOverridesPath] = pinnedOverrides
			overridesChanged = true
		}
	}

	resp["core_pin_commit"] = snap.Commit

	if prefetched.kustErr != nil {
		return overridesChanged, prefetched.kustErr
	}
	if !prefetched.kustExists {
		resp["core_pin_warning"] = "Could not locate k8s/kustomization.yaml; skipped writing k8s/core-pin.yaml."
		return overridesChanged, nil
	}

	mergedKust, kustChanged, err := addons.MergeKustomizationResources(prefetched.existingKust, []string{"core-pin.yaml"})
	if err != nil {
		resp["core_pin_warning"] = "Could not update k8s/kustomization.yaml; skipped writing k8s/core-pin.yaml."
		return overridesChanged, nil //nolint:nilerr // kustomization merge failure is non-fatal; warning recorded in response
	}
	files[corePinPath] = RenderCorePinConfigMap(snap.Tags)
	if kustChanged {
		files[kustomizationYAMLPath] = mergedKust
	}
	return overridesChanged, nil
}

// ExtractCurrentCorePinCommit extracts AERIAL_CORE_REF from Kustomization/aerial-core
// postBuild.substitute, falling back to ref.commit in GitRepository/aerial.
// Returns "" if the cluster is unpinned or the YAML cannot be parsed.
func ExtractCurrentCorePinCommit(overridesYAML string) string {
	if strings.TrimSpace(overridesYAML) == "" {
		return ""
	}
	dec := yaml.NewDecoder(strings.NewReader(overridesYAML))
	var coreRef, gitCommit string
	for {
		var doc struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				Ref struct {
					Commit string `yaml:"commit"`
				} `yaml:"ref"`
				PostBuild struct {
					Substitute map[string]any `yaml:"substitute"`
				} `yaml:"postBuild"`
			} `yaml:"spec"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		switch {
		case doc.Kind == kindKustomization && doc.Metadata.Name == "aerial-core":
			if raw, ok := doc.Spec.PostBuild.Substitute["AERIAL_CORE_REF"].(string); ok {
				if v := strings.TrimSpace(raw); v != "" {
					coreRef = v
				}
			}
		case doc.Kind == "GitRepository" && doc.Metadata.Name == "aerial":
			if v := strings.TrimSpace(doc.Spec.Ref.Commit); v != "" {
				gitCommit = v
			}
		}
	}
	if coreRef != "" {
		return coreRef
	}
	return gitCommit
}

// ExtractCurrentCorePinTags parses data map entries matching TAG_AERIAL_* from
// ConfigMap/aerial-core-pin YAML. Returns an empty map if absent or unparseable.
func ExtractCurrentCorePinTags(corePinYAML string) map[string]string {
	out := make(map[string]string)
	if strings.TrimSpace(corePinYAML) == "" {
		return out
	}
	var cm struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal([]byte(corePinYAML), &cm); err != nil {
		return out
	}
	if cm.Kind != "ConfigMap" || cm.Metadata.Name != "aerial-core-pin" {
		return out
	}
	for k, v := range cm.Data {
		if corePinTagKeyPattern.MatchString(k) {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				out[k] = trimmed
			}
		}
	}
	return out
}

// DiffCorePinTags returns lexicographically sorted service names (lowercase,
// hyphenated from TAG_AERIAL_* keys) whose SHA changed or was newly added.
func DiffCorePinTags(current, latest map[string]string) []string {
	var changed []string
	for k, latestSHA := range latest {
		if !strings.HasPrefix(k, "TAG_AERIAL_") {
			continue
		}
		if current[k] != latestSHA {
			svc := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(k, "TAG_AERIAL_"), "_", "-"))
			changed = append(changed, svc)
		}
	}
	slices.Sort(changed)
	return changed
}
