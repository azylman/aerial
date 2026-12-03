// Package widget renders the Discord build card and Flux/Kustomization/job rollout status.
package widget

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// Status vocabulary mirrored from the executor frozen copies; values stay byte-identical.
const (
	chunkModeAction       = "action"
	defaultAgent          = "aerial"
	statusRunning         = "running"
	statusOpen            = "open"
	statusPROpened        = "pr_opened"
	statusMerged          = "merged"
	statusSynced          = "synced"
	statusDeploying       = "deploying"
	statusDeployed        = "deployed"
	statusCompleted       = "completed"
	statusFailed          = "failed"
	statusCancelled       = "cancelled"
	dispatchStatusSuccess = "success"
)

// BuildSyncWidgetRequest formats the Discord tracker widget request for a build.
func BuildSyncWidgetRequest(build model.VanadisBuild, chunks []model.VanadisChunk, deployUIURL ...string) ericlient.StatusWidgetRequest {
	widgetStatus := strutil.FirstNonEmpty(NormalizeWidgetStatus(build.Status), statusRunning)
	baseURL := strutil.FirstNonEmpty(deployUIURL...)
	ordered := orderWidgetChunks(chunks)
	wChunks := make([]ericlient.StatusWidgetChunk, len(ordered))
	for i, c := range ordered {
		wChunks[i] = BuildStatusWidgetChunk(c, baseURL)
	}
	agent := strings.TrimSpace(build.Agent)
	if agent == "" {
		agent = defaultAgent
	}
	return ericlient.StatusWidgetRequest{
		Agent:     agent,
		ChannelID: build.ThreadID,
		MessageID: build.StatusMessageID,
		ID:        build.ID,
		Tier:      build.Tier,
		Title:     strutil.FirstNonEmpty(strings.TrimSpace(build.Title), build.Objective),
		Status:    widgetStatus,
		SkipSink:  build.Quiet,
		PrepSteps: slices.Clone(build.PrepSteps),
		Chunks:    wChunks,
		StartedAt: build.CreatedAt,
	}
}

// BuildUpsertCardRequest projects a Vanadis build and its chunks onto eri's
// normalized PUT /internal/cards/{card_key} payload, marking any prep:* steps
// as done while keeping chunk:* steps ordered after them.
func BuildUpsertCardRequest(owner string, build model.VanadisBuild, chunks []model.VanadisChunk, _ string, now time.Time, deployUIURL ...string) cardwire.UpsertCardRequest {
	widgetReq := BuildSyncWidgetRequest(build, chunks, deployUIURL...)
	steps := make([]cardwire.UpsertCardStep, 0, len(widgetReq.PrepSteps)+len(widgetReq.Chunks))
	for i, prep := range widgetReq.PrepSteps {
		label := strings.TrimSpace(prep.Label)
		if label == "" {
			continue
		}
		var startedAt, completedAt *time.Time
		if !prep.StartedAt.IsZero() {
			t := prep.StartedAt.UTC()
			startedAt = &t
		}
		if !prep.CompletedAt.IsZero() {
			t := prep.CompletedAt.UTC()
			completedAt = &t
		}
		steps = append(steps, cardwire.UpsertCardStep{
			StepKey:     fmt.Sprintf("prep:%d", i),
			Position:    i,
			Stage:       cardwire.CardStageDone,
			Badge:       prep.Badge,
			Tag:         prep.Tag,
			Label:       label,
			ClearLines:  true,
			StartedAt:   startedAt,
			CompletedAt: completedAt,
		})
	}
	for _, c := range widgetReq.Chunks {
		step := buildWidgetChunkStep(owner, c)
		var startedAt, completedAt *time.Time
		if !step.StartedAt.IsZero() {
			t := step.StartedAt.UTC()
			startedAt = &t
		}
		if !step.CompletedAt.IsZero() {
			t := step.CompletedAt.UTC()
			completedAt = &t
		}
		proseLine := ""
		if len(step.SubLines) > 0 {
			proseLine = step.SubLines[0]
		}
		clearLines := proseLine == "" && (c.Status == statusOpen || c.Status == statusPROpened || c.Status == statusPending)
		steps = append(steps, cardwire.UpsertCardStep{
			StepKey:     "chunk:" + strings.TrimSpace(c.ID),
			Position:    1000 + c.Index,
			Stage:       cardStepStage(c.Status),
			Badge:       step.Badge,
			Tag:         step.Tag,
			Label:       step.Label,
			ProseLine:   proseLine,
			ClearLines:  clearLines,
			LinkLabel:   step.LinkLabel,
			LinkURL:     step.LinkURL,
			StartedAt:   startedAt,
			CompletedAt: completedAt,
		})
	}
	var startedAt, completedAt *time.Time
	if s := resolveWidgetStartedAt(widgetReq); !s.IsZero() {
		t := s.UTC()
		startedAt = &t
	}
	if isWidgetCompleted(widgetReq) {
		t := resolveWidgetCompletedAt(widgetReq, now).UTC()
		completedAt = &t
	}
	return cardwire.UpsertCardRequest{
		Agent:             widgetReq.Agent,
		ChannelID:         widgetReq.ChannelID,
		Header:            buildWidgetHeaderText(widgetReq),
		Banner:            "",
		AccentColor:       AccentColor(widgetReq.Status),
		StartedAt:         startedAt,
		CompletedAt:       completedAt,
		LegacyMessageID:   strings.TrimSpace(build.StatusMessageID),
		Steps:             steps,
		ReplaceSteps:      false,
		PruneMissingSteps: true,
		Source:            "vanadis-restate",
	}
}

func cardStepStage(status string) string {
	norm := strings.ToLower(strings.TrimSpace(status))
	switch norm {
	case statusFailed, statusDeployFailed, statusError:
		return cardwire.CardStageFailed
	}
	switch widgetChunkStage(status) {
	case widgetStageDone:
		return cardwire.CardStageDone
	case widgetStageInProgress:
		return cardwire.CardStageInProgress
	default:
		return cardwire.CardStagePending
	}
}

// Widget lifecycle stages, in top-to-bottom render order.
const (
	widgetStageDone = iota
	widgetStageInProgress
	widgetStagePending
)

// isWidgetChunkDone reports whether a chunk status belongs to the widget's done stage.
func isWidgetChunkDone(status string) bool {
	switch NormalizeWidgetStatus(status) {
	case statusMerged, statusSynced, statusDeployed, statusCompleted, dispatchStatusSuccess, statusCancelled, statusClosed:
		return true
	default:
		return false
	}
}

// widgetChunkStage ranks a chunk status as done, in-progress, or pending.
// Failed-type statuses stay in-progress so they remain visible in the live area.
func widgetChunkStage(status string) int {
	switch norm := NormalizeWidgetStatus(status); {
	case isWidgetChunkDone(norm):
		return widgetStageDone
	case norm == "" || norm == statusPending:
		return widgetStagePending
	default:
		return widgetStageInProgress
	}
}

// compareWidgetTimes orders non-zero times ascending, with zero times last.
func compareWidgetTimes(a, b time.Time) int {
	switch {
	case a.IsZero() && b.IsZero():
		return 0
	case a.IsZero():
		return 1
	case b.IsZero():
		return -1
	default:
		return a.Compare(b)
	}
}

// widgetChunkDepths returns each chunk's longest DependsOn path from a root.
// Unknown dependency IDs are ignored; cycles resolve the revisited node to depth 0.
func widgetChunkDepths(chunks []model.VanadisChunk) map[string]int {
	byID := make(map[string]model.VanadisChunk, len(chunks))
	for _, c := range chunks {
		byID[c.ID] = c
	}
	depths := make(map[string]int, len(chunks))
	visiting := make(map[string]bool, len(chunks))
	var depthOf func(id string) int
	depthOf = func(id string) int {
		if d, ok := depths[id]; ok {
			return d
		}
		if visiting[id] {
			return 0
		}
		visiting[id] = true
		depth := 0
		for _, dep := range byID[id].DependsOn {
			if _, ok := byID[dep]; !ok {
				continue
			}
			depth = max(depth, depthOf(dep)+1)
		}
		visiting[id] = false
		depths[id] = depth
		return depth
	}
	for _, c := range chunks {
		depthOf(c.ID)
	}
	return depths
}

// orderWidgetChunks returns a copy of chunks ordered done -> in-progress -> pending.
// Done chunks sort by CompletedAt, in-progress by StartedAt, pending by DAG depth;
// ChunkIndex then ID break every tie. The input slice is never mutated.
func orderWidgetChunks(chunks []model.VanadisChunk) []model.VanadisChunk {
	ordered := slices.Clone(chunks)
	depths := widgetChunkDepths(chunks)
	slices.SortStableFunc(ordered, func(a, b model.VanadisChunk) int {
		stageA, stageB := widgetChunkStage(a.Status), widgetChunkStage(b.Status)
		if c := cmp.Compare(stageA, stageB); c != 0 {
			return c
		}
		var c int
		switch stageA {
		case widgetStageDone:
			c = compareWidgetTimes(a.CompletedAt, b.CompletedAt)
		case widgetStageInProgress:
			c = compareWidgetTimes(a.StartedAt, b.StartedAt)
		default:
			c = cmp.Compare(depths[a.ID], depths[b.ID])
		}
		if c != 0 {
			return c
		}
		if c := cmp.Compare(a.ChunkIndex, b.ChunkIndex); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return ordered
}

// BuildStatusWidgetChunk formats a single chunk for the Discord tracker widget.
func BuildStatusWidgetChunk(c model.VanadisChunk, deployUIURL ...string) ericlient.StatusWidgetChunk {
	baseURL := strutil.FirstNonEmpty(deployUIURL...)
	// Action chunks have no repository unless a repair PR is attached; PR chunks default to aerial.
	chunkRepo := ""
	if c.Mode != chunkModeAction || c.PRNumber > 0 {
		chunkRepo = strutil.FirstNonEmpty(c.Repo, "aerial")
	}
	chunkStatus := NormalizeWidgetStatus(c.Status)
	activeStep := FormatChunkActiveStep(c, baseURL)
	if activeStep == "" && !isChunkTerminal(chunkStatus) {
		activeStep = strings.TrimSpace(c.ActiveStep)
	}
	return ericlient.StatusWidgetChunk{
		ID:                     c.ID,
		Index:                  c.ChunkIndex,
		Mode:                   c.Mode,
		Repo:                   chunkRepo,
		Title:                  c.Title,
		Status:                 chunkStatus,
		ActiveStep:             activeStep,
		PRNumber:               c.PRNumber,
		DeployRemediationCount: c.DeployRemediationCount,
		StartedAt:              c.StartedAt,
		CompletedAt:            c.CompletedAt,
		UpdatedAt:              c.UpdatedAt,
	}
}

// NormalizeWidgetStatus maps lifecycle states to widget display statuses.
func NormalizeWidgetStatus(status string) string {
	s := strings.ToLower(strings.TrimSpace(status))
	switch s {
	case "coding", statusRunning:
		return statusRunning
	case statusPROpened, statusOpen:
		return statusOpen
	case statusCompleted, "deployed":
		return statusCompleted
	case statusMerged:
		return statusMerged
	case statusFailed, "crashed", "timeout":
		return statusFailed
	case statusCancelled:
		return statusCancelled
	default:
		return s
	}
}

var buildJobRegex = regexp.MustCompile(`(?i)Build\s*(?:&|and)\s*(?:Push|Publish)(?:\s+(?:Sidecar\s+)?(?:Container\s+)?Images?(?:\s+to\s+GHCR)?)?\s*\(([^)]+)\)`)

func buildJobServices(checkName string) []string {
	raw := strings.TrimSpace(append(buildJobRegex.FindStringSubmatch(checkName), "", "")[1])
	if raw == "" || strings.Contains(raw, "${{") {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if svc := strings.TrimSpace(part); svc != "" && !strings.Contains(svc, "${{") {
			out = append(out, svc)
		}
	}
	return out
}

func dedupeTrimmedStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, it := range items {
		clean := strings.TrimSpace(it)
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, clean)
	}
	return out
}

const (
	statusPassed       = "passed"
	mergeQueueCheckKey = "_merge_queue"
)

func parseMergeQueuePosition(raw string) (pos, total int, ok bool) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, "/")
	if len(parts) != 2 {
		return 0, 0, false
	}
	p, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	t, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	if p >= 1 && t >= 2 && p <= t {
		return p, t, true
	}
	return 0, 0, false
}

func formatOpenCIChecks(checks map[string]string) string {
	var total, passed, failed int
	for checkName, state := range checks {
		if strings.HasPrefix(checkName, "_") {
			continue
		}
		s := strings.ToLower(strings.TrimSpace(state))
		switch s {
		case statusPassed, dispatchStatusSuccess:
			passed++
			total++
		case statusFailed, "failure":
			failed++
			total++
		default:
			if s != "" {
				total++
			}
		}
	}
	if total == 0 {
		return ""
	}
	if failed > 0 {
		if pos, qTotal, ok := parseMergeQueuePosition(checks[mergeQueueCheckKey]); ok {
			return fmt.Sprintf("Waiting on CI (%d/%d passed · %d failed · #%d of %d in merge queue)", passed, total, failed, pos, qTotal)
		}
		return fmt.Sprintf("Waiting on CI (%d/%d passed · %d failed)", passed, total, failed)
	}
	if pos, qTotal, ok := parseMergeQueuePosition(checks[mergeQueueCheckKey]); ok {
		switch {
		case passed == total && pos == 1:
			return fmt.Sprintf("Updating branch with main (#1 of %d)", qTotal)
		case passed == total && pos > 1:
			return fmt.Sprintf("Waiting in merge queue (#%d of %d)", pos, qTotal)
		case passed < total:
			return fmt.Sprintf("Waiting on CI (%d/%d passed · #%d of %d in merge queue)", passed, total, pos, qTotal)
		}
	}
	return fmt.Sprintf("Waiting on CI (%d/%d passed)", passed, total)
}

func analyzeChunkBuildChecks(checks map[string]string) (checkJobs []string, passedBuildJobs map[string]bool, total, passed, failed int) {
	matchedServices := make(map[string]struct{})
	passedBuildJobs = make(map[string]bool)

	for checkName, state := range checks {
		if strings.HasPrefix(checkName, "_") {
			continue
		}
		s := strings.ToLower(strings.TrimSpace(state))
		switch s {
		case statusPassed, dispatchStatusSuccess:
			passed++
			total++
		case statusFailed, "failure":
			failed++
			total++
		default:
			if s != "" {
				total++
			}
		}

		for _, svc := range buildJobServices(checkName) {
			matchedServices[svc] = struct{}{}
			if s == statusPassed || s == dispatchStatusSuccess {
				passedBuildJobs[strings.ToLower(svc)] = true
			}
		}
	}

	if len(matchedServices) > 0 {
		for svc := range matchedServices {
			checkJobs = append(checkJobs, svc)
		}
		sort.Strings(checkJobs)
		checkJobs = dedupeTrimmedStrings(checkJobs)
	}
	return checkJobs, passedBuildJobs, total, passed, failed
}

func formatDeployTargetLabel(name, kind, deployUIURL string) string {
	base := strings.TrimRight(strings.TrimSpace(deployUIURL), "/")
	if base == "" {
		return fmt.Sprintf("`%s`", name)
	}
	cleanName := strings.TrimSpace(name)
	var route string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "kustomization":
		route = fmt.Sprintf("%s/c/main/flux/kustomize/kustomizations/flux-system/%s", base, cleanName)
	default:
		switch strings.ToLower(cleanName) {
		case "git-sync":
			route = base + "/c/main/flux/sources"
		case "github-runner":
			route = base + "/c/main/flux/helmreleases"
		default:
			route = fmt.Sprintf("%s/c/main/deployments/default/%s", base, cleanName)
		}
	}
	return fmt.Sprintf("[`%s`](%s)", name, route)
}

func formatSingleJobRolloutState(job, cleanStatus string, deployedSet, startedSet map[string]bool, jobStates map[string]string, passedBuildJobs map[string]bool, hasStartedJobs bool, deployUIURL ...string) string {
	baseURL := strutil.FirstNonEmpty(deployUIURL...)
	label := formatDeployTargetLabel(job, "job", baseURL)
	jKey := strings.ToLower(strings.TrimSpace(job))
	switch {
	case deployedSet[jKey]:
		return label + " · healthy"
	case startedSet[jKey] && strings.EqualFold(jobStates[jKey], "verifying_health"):
		return label + " · verifying health"
	case startedSet[jKey]:
		return label + " · starting"
	case (!hasStartedJobs && cleanStatus == statusDeploying) || passedBuildJobs[jKey]:
		return label + " · starting"
	default:
		return label + " · building image"
	}
}

// FormatPerJobRolloutStatus renders per-job rollout lines for a deploying chunk.
func FormatPerJobRolloutStatus(allJobs []string, cleanStatus string, startedJobs, deployedJobs []string, jobStates map[string]string, passedBuildJobs map[string]bool, deployUIURL ...string) string {
	baseURL := strutil.FirstNonEmpty(deployUIURL...)
	deployedSet := make(map[string]bool, len(deployedJobs))
	for _, j := range deployedJobs {
		deployedSet[strings.ToLower(strings.TrimSpace(j))] = true
	}
	startedSet := make(map[string]bool, len(startedJobs))
	for _, j := range startedJobs {
		startedSet[strings.ToLower(strings.TrimSpace(j))] = true
	}
	hasStartedJobs := len(startedJobs) > 0

	lines := make([]string, 0, len(allJobs))
	for _, j := range allJobs {
		lines = append(lines, formatSingleJobRolloutState(j, cleanStatus, deployedSet, startedSet, jobStates, passedBuildJobs, hasStartedJobs, baseURL))
	}
	return strings.Join(lines, "\n")
}

// FormatKustomizationRolloutStatus renders kustomization rollout lines for a deploying chunk.
func FormatKustomizationRolloutStatus(cleanStatus string, kustomizationStatuses map[string]string, deployUIURL ...string) (string, bool) {
	if cleanStatus != statusDeploying {
		return "", false
	}
	baseURL := strutil.FirstNonEmpty(deployUIURL...)
	names := make([]string, 0, len(kustomizationStatuses))
	for name := range kustomizationStatuses {
		names = append(names, name)
	}
	sort.Strings(names)
	lines := make([]string, 0, len(names))
	for _, name := range names {
		status := strings.ToLower(strings.TrimSpace(kustomizationStatuses[name]))
		state := "rolling out"
		if status == statusDeployed || status == "healthy" || status == "rolled_out" {
			state = "rolled out"
		}
		label := formatDeployTargetLabel(name, "kustomization", baseURL)
		lines = append(lines, label+" · "+state)
	}
	return strings.Join(lines, "\n"), true
}

func resolveCandidateJobs(rs *prwire.PRRolloutState, checkJobs []string) []string {
	if rs == nil {
		return checkJobs
	}
	combined := append(append(append([]string(nil), rs.ExpectedJobs...), rs.StartedJobs...), rs.DeployedJobs...)
	if candidateJobs := dedupeTrimmedStrings(combined); len(candidateJobs) > 0 {
		sort.Strings(candidateJobs)
		return candidateJobs
	}
	return checkJobs
}

func formatRecoverableFailureStep(cleanStatus, banner, activeStep string) (string, bool) {
	if cleanStatus != statusCIFailed && cleanStatus != statusConflict && cleanStatus != statusDeployFailed {
		return "", false
	}
	base := "Remediation in progress"
	if trimmed := strings.TrimSpace(banner); trimmed != "" {
		if strings.Contains(strings.ToLower(trimmed), "waiting for remaining ci jobs") {
			base = trimmed
		} else {
			base = trimmed + " — remediation in progress"
		}
	}
	if trimmedStep := strings.TrimSpace(activeStep); trimmedStep != "" {
		return base + "\n" + trimmedStep, true
	}
	return base, true
}

const maxTerminalFailureStepRunes = 240

func formatTerminalFailureStep(cleanStatus, banner string) (string, bool) {
	if cleanStatus != statusFailed && cleanStatus != statusError {
		return "", false
	}
	collapsed := strings.Join(strings.Fields(banner), " ")
	if runes := []rune(collapsed); len(runes) > maxTerminalFailureStepRunes {
		collapsed = string(runes[:maxTerminalFailureStepRunes-1]) + "…"
	}
	return collapsed, true
}

// FormatChunkActiveStep formats the step string for a chunk in a widget.
func FormatChunkActiveStep(chunk model.VanadisChunk, deployUIURL ...string) string {
	baseURL := strutil.FirstNonEmpty(deployUIURL...)
	cleanStatus := strings.ToLower(strings.TrimSpace(chunk.Status))
	if step, ok := formatRecoverableFailureStep(cleanStatus, chunk.Banner, chunk.ActiveStep); ok {
		return step
	}
	if step, ok := formatTerminalFailureStep(cleanStatus, chunk.Banner); ok {
		return step
	}
	if cleanStatus == statusOpen || cleanStatus == statusPROpened {
		if len(chunk.CIChecks) > 0 {
			return formatOpenCIChecks(chunk.CIChecks)
		}
		return ""
	}
	if cleanStatus != statusMerged && cleanStatus != statusSynced && cleanStatus != statusDeploying {
		return ""
	}

	checkJobs, passedBuildJobs, total, passed, failed := analyzeChunkBuildChecks(chunk.CIChecks)
	if failed > 0 {
		return ""
	}

	if chunk.RolloutState != nil && len(chunk.RolloutState.KustomizationStatuses) > 0 {
		if rollout, ok := FormatKustomizationRolloutStatus(cleanStatus, chunk.RolloutState.KustomizationStatuses, baseURL); ok {
			return rollout
		}
	}

	allJobs := resolveCandidateJobs(chunk.RolloutState, checkJobs)
	if len(allJobs) > 0 {
		var startedJobs, deployedJobs []string
		var jobStates map[string]string
		if chunk.RolloutState != nil {
			startedJobs = chunk.RolloutState.StartedJobs
			deployedJobs = chunk.RolloutState.DeployedJobs
			jobStates = chunk.RolloutState.JobStates
		}
		return FormatPerJobRolloutStatus(allJobs, cleanStatus, startedJobs, deployedJobs, jobStates, passedBuildJobs, baseURL)
	}

	if (cleanStatus == statusMerged || cleanStatus == statusSynced) && total > 0 && failed == 0 {
		return fmt.Sprintf("Building container images (%d/%d completed)", passed, total)
	}

	if cleanStatus == statusDeploying {
		return "Deploying to cluster"
	}

	return ""
}
