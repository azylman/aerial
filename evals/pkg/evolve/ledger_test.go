package evolve

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLedger_AppendAndLoadRoundTrip(t *testing.T) {
	t.Parallel()

	ledgerPath := filepath.Join(t.TempDir(), "nested", "ledger.jsonl")

	// Missing ledger returns empty without error.
	empty, err := LoadLedger(ledgerPath)
	if err != nil {
		t.Fatalf("LoadLedger missing file error: %v", err)
	}
	if len(empty.Records) != 0 || empty.Path != ledgerPath {
		t.Fatalf("unexpected empty ledger: %+v", empty)
	}

	rec1 := CandidateRecord{
		ID:         "cand-001",
		GitRef:     "eval/cand-001",
		SkillName:  "system-design-resilience",
		Hypothesis: "clarify idempotency keys",
		EngineScores: map[string]EngineScore{
			"agy": {Engine: "agy", PassedCount: 8, SkillLoaded: true, ReplayPassed: true},
		},
		Accepted: true,
	}
	rec2 := CandidateRecord{
		ID:              "cand-002",
		ParentID:        "cand-001",
		GitRef:          "eval/cand-002",
		SkillName:       "system-design-resilience",
		Hypothesis:      "tighten replay rules",
		TargetFailures:  []string{"D9"},
		DiffSummary:     "+10 -2",
		EngineScores:    map[string]EngineScore{"agy": {Engine: "agy", PassedCount: 6}},
		Accepted:        false,
		RejectionReason: "regression on D4",
		CreatedAt:       time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
	}

	if aErr := AppendLedger(ledgerPath, rec1); aErr != nil {
		t.Fatalf("AppendLedger rec1: %v", aErr)
	}
	if aErr := AppendLedger(ledgerPath, rec2); aErr != nil {
		t.Fatalf("AppendLedger rec2: %v", aErr)
	}

	loaded, err := LoadLedger(ledgerPath)
	if err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if len(loaded.Records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(loaded.Records))
	}
	if loaded.Records[0].ID != "cand-001" || loaded.Records[0].CreatedAt.IsZero() {
		t.Fatalf("expected rec1 with populated CreatedAt, got %+v", loaded.Records[0])
	}
	if loaded.Records[1].ID != "cand-002" || loaded.Records[1].ParentID != "cand-001" {
		t.Fatalf("unexpected rec2: %+v", loaded.Records[1])
	}
}

func TestAppendLedger_ValidationErrors(t *testing.T) {
	t.Parallel()

	validPath := filepath.Join(t.TempDir(), "ledger.jsonl")
	tests := []struct {
		name string
		path string
		rec  CandidateRecord
	}{
		{
			name: "empty_path",
			path: "",
			rec:  CandidateRecord{ID: "c1", GitRef: "eval/c1", SkillName: "skill"},
		},
		{
			name: "missing_id",
			path: validPath,
			rec:  CandidateRecord{GitRef: "eval/c1", SkillName: "skill"},
		},
		{
			name: "missing_git_ref",
			path: validPath,
			rec:  CandidateRecord{ID: "c1", SkillName: "skill"},
		},
		{
			name: "missing_skill_name",
			path: validPath,
			rec:  CandidateRecord{ID: "c1", GitRef: "eval/c1"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := AppendLedger(tc.path, tc.rec); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLoadLedger_MalformedAndUnknownFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
	}{
		{
			name:    "invalid_json",
			content: "{not json}\n",
		},
		{
			name:    "unknown_field",
			content: `{"id":"c1","git_ref":"eval/c1","skill_name":"s","extra_field":true}` + "\n",
		},
		{
			name:    "missing_required_field",
			content: `{"id":"c1","skill_name":"s"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := filepath.Join(t.TempDir(), "ledger.jsonl")
			mustWriteFile(t, p, "\n"+tc.content)
			if _, err := LoadLedger(p); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLoadLedger_EmptyPathError(t *testing.T) {
	t.Parallel()

	if _, err := LoadLedger("   "); err == nil {
		t.Fatalf("expected error for empty ledger path")
	}
	if _, err := LoadLedger(t.TempDir()); err == nil {
		t.Fatalf("expected error when ledger path is a directory")
	}
}

func TestAppendLedger_FilesystemErrors(t *testing.T) {
	t.Parallel()

	rec := CandidateRecord{ID: "c1", GitRef: "eval/c1", SkillName: "demo"}

	// Target path is an existing directory.
	if err := AppendLedger(t.TempDir(), rec); err == nil {
		t.Fatalf("expected error when ledger path is a directory")
	}

	// Parent path is an existing regular file.
	blocker := filepath.Join(t.TempDir(), "blocker")
	mustWriteFile(t, blocker, "file")
	if err := AppendLedger(filepath.Join(blocker, "ledger.jsonl"), rec); err == nil {
		t.Fatalf("expected error when parent dir is a regular file")
	}
}

func TestLedger_SkillBytesRoundTripAndBackwardCompat(t *testing.T) {
	t.Parallel()

	ledgerPath := filepath.Join(t.TempDir(), "ledger.jsonl")
	legacyLine := `{"id":"cand-legacy","git_ref":"eval/cand-legacy","skill_name":"demo","hypothesis":"legacy","engine_scores":{},"accepted":true,"created_at":"2026-05-01T00:00:00Z"}` + "\n"
	mustWriteFile(t, ledgerPath, legacyLine)

	if err := AppendLedger(ledgerPath, CandidateRecord{
		ID:           "cand-sized",
		ParentID:     "cand-legacy",
		GitRef:       "eval/cand-sized",
		SkillName:    "demo",
		Hypothesis:   "with size",
		SkillBytes:   4321,
		EngineScores: map[string]EngineScore{},
		Accepted:     true,
	}); err != nil {
		t.Fatalf("AppendLedger: %v", err)
	}

	loaded, err := LoadLedger(ledgerPath)
	if err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if len(loaded.Records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(loaded.Records))
	}
	if loaded.Records[0].SkillBytes != 0 {
		t.Fatalf("legacy record SkillBytes = %d, want 0", loaded.Records[0].SkillBytes)
	}
	if loaded.Records[1].SkillBytes != 4321 {
		t.Fatalf("sized record SkillBytes = %d, want 4321", loaded.Records[1].SkillBytes)
	}
}
