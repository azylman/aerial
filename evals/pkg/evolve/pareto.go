package evolve

import (
	"slices"
)

// ParetoResult holds the multi-engine Pareto frontier and dominance relationships.
type ParetoResult struct {
	Engines     []string            `json:"engines"`
	FrontierIDs []string            `json:"frontier_ids"`
	DominatedBy map[string][]string `json:"dominated_by,omitempty"`
}

// ComputeParetoFrontier filters records to accepted candidates and computes the non-dominated
// Pareto frontier across the objective vector: per-engine PassedCount, total SkillLoaded count,
// and total ReplayPassed count.
func ComputeParetoFrontier(records []CandidateRecord, engines []string) ParetoResult {
	// Deduplicate by candidate ID using latest-record-wins.
	latestIdx := make(map[string]int, len(records))
	for i, rec := range records {
		latestIdx[rec.ID] = i
	}

	var accepted []CandidateRecord
	for i, rec := range records {
		if latestIdx[rec.ID] == i && rec.Accepted {
			accepted = append(accepted, rec)
		}
	}

	resolvedEngines := resolveEngines(accepted, engines)
	result := ParetoResult{
		Engines:     resolvedEngines,
		FrontierIDs: []string{},
		DominatedBy: make(map[string][]string),
	}
	if len(accepted) == 0 {
		return result
	}

	vectors := make([][]int, len(accepted))
	for i, rec := range accepted {
		vectors[i] = objectiveVector(rec, resolvedEngines)
	}

	for i, candB := range accepted {
		var dominators []string
		for j, candA := range accepted {
			if i == j {
				continue
			}
			if dominates(vectors[j], vectors[i]) {
				dominators = append(dominators, candA.ID)
			}
		}
		if len(dominators) == 0 {
			result.FrontierIDs = append(result.FrontierIDs, candB.ID)
		} else {
			slices.Sort(dominators)
			result.DominatedBy[candB.ID] = slices.Compact(dominators)
		}
	}

	slices.Sort(result.FrontierIDs)
	return result
}

func resolveEngines(accepted []CandidateRecord, requested []string) []string {
	if len(requested) > 0 {
		out := slices.Clone(requested)
		slices.Sort(out)
		return slices.Compact(out)
	}
	seen := make(map[string]struct{})
	for _, rec := range accepted {
		for engine := range rec.EngineScores {
			seen[engine] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for engine := range seen {
		out = append(out, engine)
	}
	slices.Sort(out)
	return out
}

func objectiveVector(rec CandidateRecord, engines []string) []int {
	vec := make([]int, len(engines)+2)
	skillLoadedCount := 0
	replayPassedCount := 0
	for i, engine := range engines {
		score := rec.EngineScores[engine]
		vec[i] = score.PassedCount
		if score.SkillLoaded {
			skillLoadedCount++
		}
		if score.ReplayPassed {
			replayPassedCount++
		}
	}
	vec[len(engines)] = skillLoadedCount
	vec[len(engines)+1] = replayPassedCount
	return vec
}

func dominates(a, b []int) bool {
	strictlyBetter := false
	for i := range a {
		if a[i] < b[i] {
			return false
		}
		if a[i] > b[i] {
			strictlyBetter = true
		}
	}
	return strictlyBetter
}
