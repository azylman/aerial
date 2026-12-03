package widget

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnalyzeChunkBuildChecks_BatchedJobName(t *testing.T) {
	t.Parallel()
	checks := map[string]string{
		"Build & Push Images to GHCR (eri, haro)": "passed",
		"Run Service Unit Tests":                  "passed",
	}
	gotJobs, passed, total, passedCount, failed := analyzeChunkBuildChecks(checks)
	wantJobs := []string{"eri", "haro"}
	require.Equal(t, wantJobs, gotJobs, "checkJobs")
	require.True(t, passed["eri"] && passed["haro"], "passedBuildJobs = %v, want eri and haro true", passed)
	require.Equal(t, []int{2, 2, 0}, []int{total, passedCount, failed}, "counts")
}
