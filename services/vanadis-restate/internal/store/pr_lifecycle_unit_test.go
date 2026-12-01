package store

import (
	"testing"

	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

func TestSharedDeployJob_BatchedBuildPushJobName(t *testing.T) {
	t.Parallel()
	batchedA := model.VanadisChunk{
		CIChecks: map[string]string{"Build & Push Images to GHCR (eri, haro)": "passed"},
	}
	batchedMatch := model.VanadisChunk{
		CIChecks: map[string]string{"Build & Push Images to GHCR (haro, synapse)": "passed"},
	}
	batchedDisjoint := model.VanadisChunk{
		CIChecks: map[string]string{"Build & Push Images to GHCR (console, docs)": "passed"},
	}
	legacySingle := model.VanadisChunk{
		CIChecks: map[string]string{"Build & Push Images to GHCR (eri)": "passed"},
	}

	if !sharedDeployJob(batchedA, batchedMatch) {
		t.Fatal("expected batched chunks sharing haro to match")
	}
	if !sharedDeployJob(batchedA, legacySingle) {
		t.Fatal("expected batched chunk and legacy single-service chunk sharing eri to match")
	}
	if sharedDeployJob(batchedA, batchedDisjoint) {
		t.Fatal("expected disjoint batched chunks not to match")
	}
}
