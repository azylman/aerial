package store

import (
	"testing"

	"github.com/stretchr/testify/require"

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

	require.True(t, sharedDeployJob(batchedA, batchedMatch), "expected batched chunks sharing haro to match")
	require.True(t, sharedDeployJob(batchedA, legacySingle), "expected batched chunk and legacy single-service chunk sharing eri to match")
	require.False(t, sharedDeployJob(batchedA, batchedDisjoint), "expected disjoint batched chunks not to match")
}
