package chaos

import (
	"testing"
)

func TestProcWrappers_Forwarding(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	port, err := AllocatePort(ctx)
	if err != nil || port <= 0 {
		t.Fatalf("AllocatePort = (%d, %v), want positive port", port, err)
	}

	if _, startErr := StartProcess(ctx, ProcessConfig{}); startErr == nil {
		t.Fatal("expected StartProcess error for empty ProcessConfig")
	}

	bins, err := ResolveAndBuildBinaries(ctx, nil, "", "", "/tmp/crucible-prebuilt")
	if err != nil || len(bins) != 1 || bins[0] != "/tmp/crucible-prebuilt" {
		t.Fatalf("ResolveAndBuildBinaries = (%v, %v), want [/tmp/crucible-prebuilt]", bins, err)
	}
}
