package rrsi

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/oops"
)

// DefaultMaxTranscriptBytes bounds transcript excerpts when callers pass <= 0.
const DefaultMaxTranscriptBytes = 64 * 1024

// EngineScore captures the normalized evaluation metrics for a single engine trial.
type EngineScore struct {
	Engine            string   `json:"engine"`
	PassedCount       int      `json:"passed_count"`
	FailedCount       int      `json:"failed_count"`
	TotalScenarios    int      `json:"total_scenarios"`
	SkillLoaded       bool     `json:"skill_loaded"`
	ReplayPassed      bool     `json:"replay_passed"`
	DurationMS        int64    `json:"duration_ms"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CacheReadTokens   int64    `json:"cache_read_tokens"`
	FailedScenarioIDs []string `json:"failed_scenario_ids,omitempty"`
}

// TrialUsage mirrors the token usage block emitted in trial-result.json.
type TrialUsage struct {
	InputTokens     int64 `json:"input_tokens"`
	OutputTokens    int64 `json:"output_tokens"`
	ThinkingTokens  int64 `json:"thinking_tokens"`
	CacheReadTokens int64 `json:"cache_read_tokens"`
	TotalTokens     int64 `json:"total_tokens"`
}

// TrialResult mirrors trial-result.json produced by eval-runner.
type TrialResult struct {
	Engine      string     `json:"engine"`
	Mode        string     `json:"mode"`
	Model       string     `json:"model"`
	DurationMS  int64      `json:"duration_ms"`
	ExitCode    int        `json:"exit_code"`
	SkillSHA    string     `json:"skill_sha"`
	SkillLoaded bool       `json:"skill_loaded"`
	Usage       TrialUsage `json:"usage"`
	Error       string     `json:"error,omitempty"`
}

// ScenarioResult mirrors an individual scenario entry in grade.json or chaos-report.json.
type ScenarioResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMS int64  `json:"duration_ms"`
	Detail     string `json:"detail,omitempty"`
}

// GradeReport mirrors grade.json (or legacy chaos-report.json).
type GradeReport struct {
	Spec        string           `json:"spec"`
	Passed      bool             `json:"passed"`
	PassedCount int              `json:"passed_count"`
	FailedCount int              `json:"failed_count"`
	DurationMS  int64            `json:"duration_ms"`
	Scenarios   []ScenarioResult `json:"scenarios"`
}

// TrialSummary aggregates all loaded artifacts for a single <engine>-<mode> trial directory.
type TrialSummary struct {
	DirName           string       `json:"dir_name"`
	Engine            string       `json:"engine"`
	Mode              string       `json:"mode"`
	Result            TrialResult  `json:"result"`
	Grade             *GradeReport `json:"grade,omitempty"`
	GradeSource       string       `json:"grade_source,omitempty"`
	DesignDoc         string       `json:"design_doc,omitempty"`
	TranscriptExcerpt string       `json:"transcript_excerpt,omitempty"`
	Score             EngineScore  `json:"score"`
}

// RunGroupSummary aggregates all trials and per-engine scores in a run-group directory.
type RunGroupSummary struct {
	Dir          string                 `json:"dir"`
	Trials       []TrialSummary         `json:"trials"`
	EngineScores map[string]EngineScore `json:"engine_scores"`
}

// LoadRunGroup scans <engine>-<mode> subdirectories in dir and loads trial artifacts.
func LoadRunGroup(dir string, maxTranscriptBytes int) (RunGroupSummary, error) {
	if strings.TrimSpace(dir) == "" {
		return RunGroupSummary{}, oops.In(errDomain).New("run group directory is required")
	}
	if maxTranscriptBytes <= 0 {
		maxTranscriptBytes = DefaultMaxTranscriptBytes
	}

	summary := RunGroupSummary{
		Dir:          dir,
		EngineScores: make(map[string]EngineScore),
	}
	seenArms := make(map[string]struct{})
	if err := appendTrialsFromDir(dir, 0, maxTranscriptBytes, &summary, seenArms); err != nil {
		return RunGroupSummary{}, err
	}

	sortTrials(summary.Trials)
	return summary, nil
}

// LoadRunGroupByPrefix scans subdirectories under rootDir whose name starts with runPrefix+"-",
// loads any <engine>-<mode> child trial directories inside each matching run directory, and
// aggregates them into a single RunGroupSummary.
func LoadRunGroupByPrefix(rootDir, runPrefix string, maxTranscriptBytes int) (RunGroupSummary, error) {
	if strings.TrimSpace(rootDir) == "" {
		return RunGroupSummary{}, oops.In(errDomain).New("run group root directory is required")
	}
	if strings.TrimSpace(runPrefix) == "" {
		return RunGroupSummary{}, oops.In(errDomain).New("run prefix is required")
	}
	if maxTranscriptBytes <= 0 {
		maxTranscriptBytes = DefaultMaxTranscriptBytes
	}

	entries, err := os.ReadDir(rootDir)
	if err != nil {
		return RunGroupSummary{}, oops.In(errDomain).Errorf("read run group root dir %q: %w", rootDir, err)
	}

	summary := RunGroupSummary{
		Dir:          rootDir,
		EngineScores: make(map[string]EngineScore),
	}
	seenArms := make(map[string]struct{})
	prefix := runPrefix + "-"
	for _, entry := range entries {
		if !isDirOrSymlinkDir(rootDir, entry) || strings.HasPrefix(entry.Name(), ".") || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		if err := appendTrialsFromDir(filepath.Join(rootDir, entry.Name()), 1, maxTranscriptBytes, &summary, seenArms); err != nil {
			return RunGroupSummary{}, err
		}
	}

	sortTrials(summary.Trials)
	return summary, nil
}

func isDirOrSymlinkDir(parentDir string, entry os.DirEntry) bool {
	if entry.IsDir() {
		return true
	}
	if entry.Type()&os.ModeSymlink == 0 {
		return false
	}
	info, err := os.Stat(filepath.Join(parentDir, entry.Name()))
	return err == nil && info.IsDir()
}

func hasTrialArtifacts(dir string) bool {
	for _, name := range []string{"trial-result.json", "grade.json", "chaos-report.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func isKnownTrialMode(mode string) bool {
	return strings.EqualFold(mode, "control") || strings.EqualFold(mode, "treatment")
}

func appendTrialsFromDir(dir string, depth, maxTranscriptBytes int, summary *RunGroupSummary, seenArms map[string]struct{}) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return oops.In(errDomain).Errorf("read run group dir %q: %w", dir, err)
	}
	if hasTrialArtifacts(dir) {
		return nil
	}

	for _, entry := range entries {
		if !isDirOrSymlinkDir(dir, entry) || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		childPath := filepath.Join(dir, entry.Name())
		dirEngine, dirMode, ok := splitTrialDirName(entry.Name())
		hasArtifacts := hasTrialArtifacts(childPath)

		if !hasArtifacts && depth == 0 {
			before := len(summary.Trials)
			if err := appendTrialsFromDir(childPath, depth+1, maxTranscriptBytes, summary, seenArms); err != nil {
				return err
			}
			if len(summary.Trials) > before {
				continue
			}
		}

		if !ok || (!hasArtifacts && !isKnownTrialMode(dirMode)) {
			continue
		}

		trial, err := loadTrialDir(childPath, entry.Name(), dirEngine, dirMode, maxTranscriptBytes)
		if err != nil {
			return err
		}
		if err := appendUniqueTrial(summary, seenArms, trial, dir); err != nil {
			return err
		}
	}
	return nil
}

func appendUniqueTrial(summary *RunGroupSummary, seenArms map[string]struct{}, trial TrialSummary, sourceDir string) error {
	armKey := trial.Engine + "-" + trial.Mode
	if _, dup := seenArms[armKey]; dup {
		return oops.In(errDomain).Errorf("duplicate trial arm %q in %q", armKey, sourceDir)
	}
	seenArms[armKey] = struct{}{}
	summary.Trials = append(summary.Trials, trial)
	if strings.EqualFold(trial.Mode, "treatment") {
		summary.EngineScores[trial.Engine] = trial.Score
	}
	return nil
}

func sortTrials(trials []TrialSummary) {
	slices.SortFunc(trials, func(a, b TrialSummary) int {
		if c := strings.Compare(a.Engine, b.Engine); c != 0 {
			return c
		}
		if c := strings.Compare(a.Mode, b.Mode); c != 0 {
			return c
		}
		return strings.Compare(a.DirName, b.DirName)
	})
}

func splitTrialDirName(name string) (engine, mode string, ok bool) {
	idx := strings.LastIndex(name, "-")
	if idx <= 0 || idx >= len(name)-1 {
		return "", "", false
	}
	return name[:idx], name[idx+1:], true
}

func loadTrialDir(trialPath, dirName, dirEngine, dirMode string, maxTranscriptBytes int) (TrialSummary, error) {
	var res TrialResult
	resultPath := filepath.Join(trialPath, "trial-result.json")
	if data, err := os.ReadFile(resultPath); err == nil {
		if uErr := json.Unmarshal(data, &res); uErr != nil {
			return TrialSummary{}, oops.In(errDomain).Errorf("parse %s: %w", resultPath, uErr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return TrialSummary{}, oops.In(errDomain).Errorf("read %s: %w", resultPath, err)
	}

	engine := res.Engine
	if engine == "" {
		engine = dirEngine
	}
	mode := res.Mode
	if mode == "" {
		mode = dirMode
	}

	grade, gradeSource, err := loadGradeReport(trialPath)
	if err != nil {
		return TrialSummary{}, err
	}

	designDoc, err := readOptionalFile(filepath.Join(trialPath, "DESIGN.md"))
	if err != nil {
		return TrialSummary{}, err
	}

	transcriptExcerpt, err := loadTranscriptExcerpt(filepath.Join(trialPath, "transcript.jsonl"), maxTranscriptBytes)
	if err != nil {
		return TrialSummary{}, err
	}

	score := buildEngineScore(engine, res, grade)

	return TrialSummary{
		DirName:           dirName,
		Engine:            engine,
		Mode:              mode,
		Result:            res,
		Grade:             grade,
		GradeSource:       gradeSource,
		DesignDoc:         strings.TrimSpace(designDoc),
		TranscriptExcerpt: transcriptExcerpt,
		Score:             score,
	}, nil
}

func loadGradeReport(trialPath string) (*GradeReport, string, error) {
	for _, filename := range []string{"grade.json", "chaos-report.json"} {
		fullPath := filepath.Join(trialPath, filename)
		data, err := os.ReadFile(fullPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", oops.In(errDomain).Errorf("read %s: %w", fullPath, err)
		}
		var report GradeReport
		if err := json.Unmarshal(data, &report); err != nil {
			return nil, "", oops.In(errDomain).Errorf("parse %s: %w", fullPath, err)
		}
		return &report, filename, nil
	}
	return nil, "", nil
}

func readOptionalFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", oops.In(errDomain).Errorf("read %s: %w", path, err)
	}
	return string(data), nil
}

func buildEngineScore(engine string, res TrialResult, grade *GradeReport) EngineScore {
	score := EngineScore{
		Engine:          engine,
		SkillLoaded:     res.SkillLoaded,
		DurationMS:      res.DurationMS,
		InputTokens:     res.Usage.InputTokens,
		OutputTokens:    res.Usage.OutputTokens,
		CacheReadTokens: res.Usage.CacheReadTokens,
	}
	if grade == nil {
		return score
	}

	score.PassedCount = grade.PassedCount
	score.FailedCount = grade.FailedCount
	if len(grade.Scenarios) > 0 {
		score.TotalScenarios = len(grade.Scenarios)
	} else {
		score.TotalScenarios = grade.PassedCount + grade.FailedCount
	}

	for _, sc := range grade.Scenarios {
		if !sc.Passed {
			score.FailedScenarioIDs = append(score.FailedScenarioIDs, sc.ID)
		}
		if isReplayScenario(sc.ID) && sc.Passed && isReplayVerified(sc.Detail) {
			score.ReplayPassed = true
		}
	}
	slices.Sort(score.FailedScenarioIDs)
	return score
}

func isReplayScenario(id string) bool {
	return strings.EqualFold(id, "D9") || strings.EqualFold(id, "C9") || strings.EqualFold(id, "Q9") || strings.EqualFold(id, "R10") || strings.EqualFold(id, "F11")
}

func isReplayVerified(detail string) bool {
	return strings.Contains(strings.ToLower(detail), "always-replay passed")
}

func loadTranscriptExcerpt(path string, maxBytes int) (excerpt string, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", oops.In(errDomain).Errorf("open %s: %w", path, err)
	}
	defer func() {
		if cErr := f.Close(); cErr != nil && err == nil {
			err = oops.In(errDomain).Errorf("close %s: %w", path, cErr)
		}
	}()

	allLines, errorIdx, err := readBoundedTranscriptLines(bufio.NewReader(f), maxBytes)
	if err != nil {
		return "", oops.In(errDomain).Errorf("read %s: %w", path, err)
	}
	if len(allLines) == 0 {
		return "", nil
	}

	selected := selectBoundedLines(allLines, errorIdx, maxBytes)
	return strings.Join(selected, "\n"), nil
}

func readBoundedTranscriptLines(r *bufio.Reader, maxLineBytes int) ([]string, []int, error) {
	var (
		allLines []string
		errorIdx []int
	)
	for {
		line, ok, err := readNextBoundedLine(r, maxLineBytes)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			return allLines, errorIdx, nil
		}
		if isErrorTranscriptLine(line) {
			errorIdx = append(errorIdx, len(allLines))
		}
		allLines = append(allLines, line)
	}
}

func readNextBoundedLine(r *bufio.Reader, maxLineBytes int) (string, bool, error) {
	var buf []byte
	for {
		part, isPrefix, err := r.ReadLine()
		if len(part) > 0 && len(buf) < maxLineBytes {
			buf = append(buf, part[:min(len(part), maxLineBytes-len(buf))]...)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return string(buf), len(buf) > 0, nil
			}
			return "", false, err
		}
		if !isPrefix {
			return string(buf), true, nil
		}
	}
}

func isErrorTranscriptLine(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, `"error"`) ||
		strings.Contains(lower, "panic:") ||
		strings.Contains(lower, "failed")
}

func selectBoundedLines(allLines []string, errorIdx []int, maxBytes int) []string {
	chosen := make(map[int]struct{})
	lastIdx := len(allLines) - 1

	hasEarlierErrors := len(errorIdx) > 0 && (len(errorIdx) > 1 || errorIdx[0] != lastIdx)
	tailBudget := maxBytes
	if hasEarlierErrors && maxBytes > 1 {
		tailBudget = maxBytes / 2
	}

	lastLine := allLines[lastIdx]
	if hasEarlierErrors && len(lastLine) > tailBudget {
		lastLine = selectOversizedTailWithErrors(allLines, errorIdx, chosen, lastIdx, maxBytes, tailBudget)
	} else {
		lastLine = selectTailThenErrors(allLines, errorIdx, chosen, lastIdx, maxBytes, tailBudget)
	}

	indices := make([]int, 0, len(chosen))
	for idx := range chosen {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	out := make([]string, 0, len(indices))
	for _, idx := range indices {
		if idx == lastIdx {
			out = append(out, lastLine)
			continue
		}
		out = append(out, allLines[idx])
	}
	return out
}

func selectOversizedTailWithErrors(allLines []string, errorIdx []int, chosen map[int]struct{}, lastIdx, maxBytes, tailBudget int) string {
	used := fillRecentErrors(allLines, errorIdx, chosen, lastIdx, 0, maxBytes-tailBudget)
	rem := maxBytes - used
	if len(chosen) > 0 {
		rem--
	}
	lastLine := allLines[lastIdx]
	if len(lastLine) > rem {
		lastLine = lastLine[:rem]
	}
	chosen[lastIdx] = struct{}{}
	return lastLine
}

func selectTailThenErrors(allLines []string, errorIdx []int, chosen map[int]struct{}, lastIdx, maxBytes, tailBudget int) string {
	lastLine := allLines[lastIdx]
	if len(lastLine) > tailBudget {
		lastLine = lastLine[:tailBudget]
	}
	chosen[lastIdx] = struct{}{}
	used := len(lastLine)

	for i := lastIdx - 1; i >= 0; i-- {
		need := lineByteCost(len(allLines[i]), len(chosen))
		if used+need > tailBudget {
			break
		}
		chosen[i] = struct{}{}
		used += need
	}

	fillRecentErrors(allLines, errorIdx, chosen, lastIdx, used, maxBytes)
	return lastLine
}

func fillRecentErrors(allLines []string, errorIdx []int, chosen map[int]struct{}, skipIdx, used, budget int) int {
	for _, idx := range slices.Backward(errorIdx) {
		if idx == skipIdx {
			continue
		}
		if _, dup := chosen[idx]; dup {
			continue
		}
		need := lineByteCost(len(allLines[idx]), len(chosen))
		if used+need > budget {
			continue
		}
		chosen[idx] = struct{}{}
		used += need
	}
	return used
}

func lineByteCost(lineLen, existingCount int) int {
	if existingCount > 0 {
		return lineLen + 1
	}
	return lineLen
}
