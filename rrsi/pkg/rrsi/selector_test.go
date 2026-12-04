package rrsi

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComputeParetoFrontier(t *testing.T) {
	t.Parallel()

	candA := CandidateRecord{
		ID:       "cand-a",
		Accepted: true,
		EngineScores: map[string]EngineScore{
			"agy":    {Engine: "agy", PassedCount: 9, SkillLoaded: true, ReplayPassed: true},
			"claude": {Engine: "claude", PassedCount: 8, SkillLoaded: true, ReplayPassed: true},
		},
	}
	candB := CandidateRecord{
		ID:       "cand-b",
		Accepted: true,
		EngineScores: map[string]EngineScore{
			"agy":    {Engine: "agy", PassedCount: 8, SkillLoaded: true, ReplayPassed: true},
			"claude": {Engine: "claude", PassedCount: 8, SkillLoaded: true, ReplayPassed: true},
		},
	}
	candC := CandidateRecord{
		ID:       "cand-c",
		Accepted: true,
		EngineScores: map[string]EngineScore{
			"agy":    {Engine: "agy", PassedCount: 7, SkillLoaded: true, ReplayPassed: true},
			"claude": {Engine: "claude", PassedCount: 10, SkillLoaded: true, ReplayPassed: true},
		},
	}
	candRejected := CandidateRecord{
		ID:       "cand-rejected",
		Accepted: false,
		EngineScores: map[string]EngineScore{
			"agy":    {Engine: "agy", PassedCount: 10, SkillLoaded: true, ReplayPassed: true},
			"claude": {Engine: "claude", PassedCount: 10, SkillLoaded: true, ReplayPassed: true},
		},
	}

	tests := []struct {
		name           string
		records        []CandidateRecord
		engines        []string
		wantFrontier   []string
		wantDominatedB []string
		wantEngines    []string
	}{
		{
			name:           "multi_engine_frontier_and_dominance",
			records:        []CandidateRecord{candC, candB, candA, candRejected},
			engines:        []string{"claude", "agy", "agy"},
			wantFrontier:   []string{"cand-a", "cand-c"},
			wantDominatedB: []string{"cand-a"},
			wantEngines:    []string{"agy", "claude"},
		},
		{
			name:           "auto_discover_engines",
			records:        []CandidateRecord{candA, candB},
			engines:        nil,
			wantFrontier:   []string{"cand-a"},
			wantDominatedB: []string{"cand-a"},
			wantEngines:    []string{"agy", "claude"},
		},
		{
			name:         "no_accepted_records",
			records:      []CandidateRecord{candRejected},
			engines:      []string{"agy"},
			wantFrontier: []string{},
			wantEngines:  []string{"agy"},
		},
		{
			name: "duplicate_id_latest_record_wins",
			records: []CandidateRecord{
				{
					ID:       "cand-b",
					Accepted: true,
					EngineScores: map[string]EngineScore{
						"agy":    {Engine: "agy", PassedCount: 10, SkillLoaded: true, ReplayPassed: true},
						"claude": {Engine: "claude", PassedCount: 10, SkillLoaded: true, ReplayPassed: true},
					},
				},
				candB,
				candA,
			},
			engines:        []string{"agy", "claude"},
			wantFrontier:   []string{"cand-a"},
			wantDominatedB: []string{"cand-a"},
			wantEngines:    []string{"agy", "claude"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ComputeParetoFrontier(tc.records, tc.engines)
			if !slices.Equal(got.Engines, tc.wantEngines) {
				require.FailNowf(t, "test failed", "engines=%v, want %v", got.Engines, tc.wantEngines)
			}
			if !slices.Equal(got.FrontierIDs, tc.wantFrontier) {
				require.FailNowf(t, "test failed", "frontier=%v, want %v", got.FrontierIDs, tc.wantFrontier)
			}
			if len(tc.wantDominatedB) > 0 {
				if !slices.Equal(got.DominatedBy["cand-b"], tc.wantDominatedB) {
					require.FailNowf(t, "test failed", "dominated_by[cand-b]=%v, want %v", got.DominatedBy["cand-b"], tc.wantDominatedB)
				}
			}
		})
	}
}
