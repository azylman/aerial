package widget

import (
	"reflect"
	"testing"
)

func TestAnalyzeChunkBuildChecks_BatchedJobName(t *testing.T) {
	t.Parallel()
	checks := map[string]string{
		"Build & Push Images to GHCR (eri, haro)": "passed",
		"Run Service Unit Tests":                  "passed",
	}
	gotJobs, passed, total, passedCount, failed := analyzeChunkBuildChecks(checks)
	wantJobs := []string{"eri", "haro"}
	if !reflect.DeepEqual(gotJobs, wantJobs) {
		t.Fatalf("checkJobs = %v, want %v", gotJobs, wantJobs)
	}
	if !passed["eri"] || !passed["haro"] {
		t.Fatalf("passedBuildJobs = %v, want eri and haro true", passed)
	}
	if total != 2 || passedCount != 2 || failed != 0 {
		t.Fatalf("counts = (%d, %d, %d), want (2, 2, 0)", total, passedCount, failed)
	}
}
