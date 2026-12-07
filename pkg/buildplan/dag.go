// This file holds the pure build-DAG math for Vanadis multi-chunk builds:
// explicit dependency normalization, Kahn cycle detection, transitive
// closure, and concurrent same-repo disjoint target-file validation.
// It has zero Restate dependency so the graph rules stay independently
// testable from the reconciliation engine. This is the single copy of the
// build-DAG rules.

package buildplan

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/oops"
)

// Status literals mirrored from the build package. They stay package-private
// so the wire values live in exactly one place per package; behavior must
// match internal/build/requests.go and internal/build/build.go.
const (
	dagStatusCompleted = "completed"
	dagStatusFailed    = "failed"
	dagStatusCancelled = "cancelled"
	dagStatusMerged    = "merged"
	dagStatusDeploying = "deploying"
)

// NormalizeAndValidateBuildDAG validates the build DAG: explicit depends_on arrays, Kahn's cycle detection, and concurrent same-repo disjoint target_files.
func NormalizeAndValidateBuildDAG(chunks []VanadisChunk) ([]VanadisChunk, error) {
	if len(chunks) == 0 {
		return chunks, nil
	}
	out := make([]VanadisChunk, len(chunks))
	copy(out, chunks)

	idMap := make(map[string]int, len(out))
	for i, c := range out {
		cid := strings.TrimSpace(c.ID)
		if cid == "" {
			return nil, oops.In(errDomain).Errorf("%w: chunk[%d] id cannot be empty", ErrInvalidBuildInput, i)
		}
		if _, exists := idMap[cid]; exists {
			return nil, oops.In(errDomain).With("chunk_id", cid).Errorf("%w: duplicate chunk id %q", ErrInvalidBuildInput, cid)
		}
		idMap[cid] = i
	}

	if err := ResolveChunkDependencies(out, idMap); err != nil {
		return nil, err
	}

	if err := CheckKahnDAGCycles(out, idMap); err != nil {
		return nil, err
	}

	reach := BuildTransitiveClosure(out, idMap)
	if err := ValidateConcurrentDisjointPRChunks(out, reach); err != nil {
		return nil, err
	}

	return out, nil
}

// ResolveChunkDependencies normalizes each chunk's DependsOn entries to
// canonical chunk IDs (accepting index strings) and rejects empty,
// unknown, self, or implicit dependencies.
func ResolveChunkDependencies(out []VanadisChunk, idMap map[string]int) error {
	for i := range out {
		if out[i].DependsOn == nil {
			return oops.In(errDomain).With("chunk_id", out[i].ID).Errorf("%w: chunk %q must explicitly specify depends_on", ErrInvalidBuildInput, out[i].ID)
		}
		normalizedDeps := make([]string, 0, len(out[i].DependsOn))
		seenDeps := make(map[string]bool, len(out[i].DependsOn))
		for _, rawDep := range out[i].DependsOn {
			dep := strings.TrimSpace(rawDep)
			if dep == "" {
				return oops.In(errDomain).With("chunk_id", out[i].ID).Errorf("%w: chunk %q has empty dependency reference", ErrInvalidBuildInput, out[i].ID)
			}
			targetID, ok := resolveDepTargetID(out, idMap, out[i].BuildID, dep)
			if !ok {
				return oops.In(errDomain).With("chunk_id", out[i].ID).Errorf("%w: chunk %q references unknown dependency %q", ErrInvalidBuildInput, out[i].ID, dep)
			}
			if targetID == out[i].ID {
				return oops.In(errDomain).With("chunk_id", out[i].ID).Errorf("%w: chunk %q cannot depend on itself", ErrInvalidBuildInput, out[i].ID)
			}
			if !seenDeps[targetID] {
				seenDeps[targetID] = true
				normalizedDeps = append(normalizedDeps, targetID)
			}
		}
		out[i].DependsOn = normalizedDeps
	}
	return nil
}

func resolveDepTargetID(out []VanadisChunk, idMap map[string]int, buildID, dep string) (string, bool) {
	if idx, ok := idMap[dep]; ok {
		return out[idx].ID, true
	}
	if buildID != "" {
		if idx, ok := idMap[buildID+"-"+dep]; ok {
			return out[idx].ID, true
		}
	}
	if idx, err := strconv.Atoi(dep); err == nil && idx >= 0 && idx < len(out) {
		return out[idx].ID, true
	}
	return "", false
}

// CheckKahnDAGCycles rejects dependency graphs that contain a cycle.
func CheckKahnDAGCycles(out []VanadisChunk, idMap map[string]int) error {
	N := len(out)
	inDegree := make([]int, N)
	adj := make([][]int, N)
	for v := range N {
		inDegree[v] = len(out[v].DependsOn)
		for _, depID := range out[v].DependsOn {
			u := idMap[depID]
			adj[u] = append(adj[u], v)
		}
	}

	queue := make([]int, 0, N)
	for i := range N {
		if inDegree[i] == 0 {
			queue = append(queue, i)
		}
	}

	visitedCount := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visitedCount++
		for _, v := range adj[u] {
			inDegree[v]--
			if inDegree[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if visitedCount != N {
		return oops.In(errDomain).Errorf("%w: cycle detected in chunk dependencies", ErrInvalidBuildInput)
	}
	return nil
}

// BuildTransitiveClosure computes reachability over the dependency DAG.
func BuildTransitiveClosure(out []VanadisChunk, idMap map[string]int) [][]bool {
	N := len(out)
	reach := make([][]bool, N)
	for i := range N {
		reach[i] = make([]bool, N)
	}
	for i := range N {
		for _, depID := range out[i].DependsOn {
			u := idMap[depID]
			reach[u][i] = true
		}
	}
	for k := range N {
		for i := range N {
			if reach[i][k] {
				for j := range N {
					if reach[k][j] {
						reach[i][j] = true
					}
				}
			}
		}
	}
	return reach
}

// ValidateConcurrentDisjointPRChunks requires concurrent same-repo PR chunks
// to declare disjoint target_files.
func ValidateConcurrentDisjointPRChunks(out []VanadisChunk, reach [][]bool) error {
	for i, chunkI := range out {
		if IsTerminalChunkStatus(chunkI.Status) {
			continue
		}
		modeI, err := NormalizeChunkMode(chunkI.Mode)
		if err != nil || modeI != "pr" {
			continue
		}
		repoI := TrimRepo(chunkI.Repo)
		for j := i + 1; j < len(out); j++ {
			chunkJ := out[j]
			if IsTerminalChunkStatus(chunkJ.Status) {
				continue
			}
			modeJ, err := NormalizeChunkMode(chunkJ.Mode)
			if err != nil || modeJ != "pr" {
				continue
			}
			repoJ := TrimRepo(chunkJ.Repo)
			if !strings.EqualFold(repoI, repoJ) {
				continue
			}
			if (i < len(reach) && j < len(reach[i]) && reach[i][j]) || (j < len(reach) && i < len(reach[j]) && reach[j][i]) {
				continue
			}
			if err := CheckDisjointFiles(chunkI, chunkJ, repoI); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckDisjointFiles rejects two chunks that claim the same target file.
func CheckDisjointFiles(a, b VanadisChunk, repo string) error {
	if len(a.TargetFiles) == 0 {
		return oops.In(errDomain).With("chunk_id", a.ID).With("repo", repo).Errorf("%w: concurrent PR chunk %q on repo %q must specify target_files", ErrInvalidBuildInput, a.ID, repo)
	}
	if len(b.TargetFiles) == 0 {
		return oops.In(errDomain).With("chunk_id", b.ID).With("repo", repo).Errorf("%w: concurrent PR chunk %q on repo %q must specify target_files", ErrInvalidBuildInput, b.ID, repo)
	}
	filesA := make(map[string]bool, len(a.TargetFiles))
	for _, f := range a.TargetFiles {
		normF := filepath.Clean(strings.TrimSpace(f))
		if normF != "" && normF != "." {
			filesA[normF] = true
		}
	}
	for _, f := range b.TargetFiles {
		normF := filepath.Clean(strings.TrimSpace(f))
		if normF != "" && normF != "." && filesA[normF] {
			return oops.In(errDomain).With("repo", repo).Errorf("%w: concurrent PR chunks %q and %q on repo %q have overlapping target_files: %s", ErrInvalidBuildInput, a.ID, b.ID, repo, normF)
		}
	}
	return nil
}

// ValidateCreateBuildInputs rejects empty build fields, malformed chunks,
// and invalid DAGs before a build is persisted.
func ValidateCreateBuildInputs(buildID, threadID, objective string, chunks []VanadisChunk) error {
	if buildID == "" || threadID == "" || objective == "" {
		return oops.In(errDomain).New("build id, thread_id, and objective cannot be empty")
	}
	for i, c := range chunks {
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Title) == "" || strings.TrimSpace(c.Instructions) == "" {
			return oops.In(errDomain).Errorf("chunk[%d] id, title, and instructions cannot be empty", i)
		}
		if !IsValidVanadisChunkID(strings.TrimSpace(c.ID)) {
			return oops.In(errDomain).Errorf("chunks[%d].id must be 1..120 characters of [a-zA-Z0-9_-]", i)
		}
		if cb := strings.TrimSpace(c.BuildID); cb != "" && cb != buildID {
			return oops.In(errDomain).With("build_id", buildID).Errorf("chunk[%d] build_id %q does not match build id %q", i, cb, buildID)
		}
		if err := ValidateChunkModeAndRepo(i, c.Mode, c.Repo, c.TargetFiles, c.TargetSymbols); err != nil {
			return err
		}
		if _, err := NormalizeChunkEffort(c.Effort); err != nil {
			return oops.In(errDomain).Errorf("chunk[%d] %w", i, err)
		}
	}
	if _, err := NormalizeAndValidateBuildDAG(chunks); err != nil {
		return err
	}
	return nil
}

// IsTerminalChunkStatus reports whether a chunk status ends dependency and
// disjoint-file obligations.
func IsTerminalChunkStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case dagStatusMerged, dagStatusCompleted, dagStatusFailed, dagStatusCancelled:
		return true
	default:
		return false
	}
}

// IsTerminalBuildStatus reports whether a build status is terminal (completed, failed, cancelled).
func IsTerminalBuildStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case dagStatusCompleted, dagStatusFailed, dagStatusCancelled:
		return true
	default:
		return false
	}
}

// IsPRDependencyCodeReady reports whether a chunk's code is available to
// dependent PR chunks (completed code, or merged/deploying PRs).
func IsPRDependencyCodeReady(other VanadisChunk) bool {
	status := strings.ToLower(strings.TrimSpace(other.Status))
	if status == dagStatusCompleted {
		return true
	}
	if strings.ToLower(strings.TrimSpace(other.Mode)) == "pr" {
		switch status {
		case dagStatusMerged, dagStatusDeploying:
			return true
		}
	}
	return false
}

// CheckChunkDependenciesReady verifies every declared dependency of chunk
// has reached a launchable state for the chunk's mode.
func CheckChunkDependenciesReady(chunk VanadisChunk, chunks []VanadisChunk) error {
	for _, depID := range chunk.DependsOn {
		depReady := false
		for _, other := range chunks {
			if other.ID == depID {
				if strings.ToLower(strings.TrimSpace(chunk.Mode)) == "pr" {
					depReady = IsPRDependencyCodeReady(other)
				} else {
					depReady = strings.EqualFold(strings.TrimSpace(other.Status), "completed")
				}
				break
			}
		}
		if !depReady {
			return oops.In(errDomain).With("chunk_id", chunk.ID).Errorf("chunk %s dependency %s is not yet completed", chunk.ID, depID)
		}
	}
	return nil
}

// ValidateUpdateChunkDAG substitutes updated into existing, validates the entire DAG, and returns the normalized depends_on.
func ValidateUpdateChunkDAG(existing []VanadisChunk, updatedIdx int, updated VanadisChunk) ([]string, error) {
	candidateChunks := make([]VanadisChunk, len(existing))
	copy(candidateChunks, existing)
	candidateChunks[updatedIdx] = updated

	validated, err := NormalizeAndValidateBuildDAG(candidateChunks)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("%w: %w", ErrInvalidBuildInput, err)
	}
	return validated[updatedIdx].DependsOn, nil
}

// ValidateAppendChunksDAG combines existing chunks with appended chunks, validates the DAG, and returns the appended chunks with normalized depends_on.
func ValidateAppendChunksDAG(existing []VanadisChunk, appended []VanadisChunk) ([]VanadisChunk, error) {
	allChunks := make([]VanadisChunk, 0, len(existing)+len(appended))
	allChunks = append(allChunks, existing...)
	allChunks = append(allChunks, appended...)

	validatedAll, err := NormalizeAndValidateBuildDAG(allChunks)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("%w: %w", ErrInvalidBuildInput, err)
	}
	out := make([]VanadisChunk, len(appended))
	copy(out, appended)
	for i := range out {
		out[i].DependsOn = validatedAll[len(existing)+i].DependsOn
	}
	return out, nil
}

// RelinkDependenciesAfterRemoval rewrites dependencies in remaining after removedID is deleted,
// removing removedID and replacing it with removedDeps.
func RelinkDependenciesAfterRemoval(remaining []VanadisChunk, removedID string, removedDeps []string) {
	for i := range remaining {
		c := &remaining[i]
		if !slices.Contains(c.DependsOn, removedID) {
			continue
		}
		newDeps := make([]string, 0, len(c.DependsOn)+len(removedDeps))
		seen := make(map[string]bool)
		for _, dep := range c.DependsOn {
			if dep == removedID {
				for _, rd := range removedDeps {
					if rd != c.ID && !seen[rd] {
						seen[rd] = true
						newDeps = append(newDeps, rd)
					}
				}
			} else if !seen[dep] {
				seen[dep] = true
				newDeps = append(newDeps, dep)
			}
		}
		c.DependsOn = newDeps
	}
}
