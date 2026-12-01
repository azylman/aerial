package executor

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsGateAggregatorCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		checkName string
		want      bool
	}{
		{"ci gate", true},
		{"CI GATE", true},
		{"  ci gate  ", true},
		{"build gate", true},
		{"lint gate", true},
		{"test gate", true},
		{"ci", false},
		{"gatekeeper", false},
		{"unit tests", false},
		{"", false},
	}
	for _, tc := range tests {
		t.Run(tc.checkName, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsGateAggregatorCheck(tc.checkName))
		})
	}
}

func TestCIRemediationDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		chunkID   string
		headSHA   string
		failCount int
		want      string
	}{
		{"legacy format with head sha", "c1", "abcdef123456", 1, "vanadis-c1-cifail-abcdef123456-1"},
		{"legacy format normalized head sha", "c1", "  ABCDEF123456  ", 2, "vanadis-c1-cifail-abcdef123456-2"},
		{"legacy format empty sha", "c1", "", 3, "vanadis-c1-cifail-3"},
		{"legacy format whitespace only sha", " c1 ", "   ", 4, "vanadis-c1-cifail-4"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CIRemediationDispatchID(tc.chunkID, tc.headSHA, tc.failCount))
		})
	}
}

func TestCIRemediationResumeDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		chunkID   string
		headSHA   string
		failCount int
		want      string
	}{
		{"with head sha", "c1", "abcdef123456", 1, "vanadis-c1-cifail-abcdef123456-1-resume-1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CIRemediationResumeDispatchID(tc.chunkID, tc.headSHA, tc.failCount))
		})
	}
}

func TestParseCIRemediationDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		chunkID     string
		dispatchID  string
		wantSHA     string
		wantAttempt int
		wantResume  bool
		wantOK      bool
	}{
		{"round trips head sha form", "c1", CIRemediationDispatchID("c1", "ABCDEF123456", 2), "abcdef123456", 2, false, true},
		{"round trips head sha resume form", "c1", CIRemediationResumeDispatchID("c1", "ABCDEF123456", 2), "abcdef123456", 2, true, true},
		{"round trips sha-less form", "c1", CIRemediationDispatchID("c1", "", 3), "", 3, false, true},
		{"round trips sha-less resume form", "c1", CIRemediationResumeDispatchID("c1", "", 3), "", 3, true, true},
		{"round trips hyphenated chunk id", "silent-fixup-backstop", CIRemediationDispatchID("silent-fixup-backstop", "0f45d92", 5), "0f45d92", 5, false, true},
		{"round trips hyphenated chunk id resume", "silent-fixup-backstop", CIRemediationResumeDispatchID("silent-fixup-backstop", "0f45d92", 5), "0f45d92", 5, true, true},
		{"round trips hyphenated chunk id sha-less", "fix-ci-loop", CIRemediationDispatchID("fix-ci-loop", " ", 1), "", 1, false, true},
		{"trims chunk and dispatch whitespace", " c1 ", " vanadis-c1-cifail-abc-4 ", "abc", 4, false, true},
		{"trims whitespace on resume form", " c1 ", " vanadis-c1-cifail-abc-4-resume-1 ", "abc", 4, true, true},
		{"resume-2 suffix rejected", "c1", "vanadis-c1-cifail-abc-2-resume-2", "", 0, false, false},
		{"double resume suffix rejected", "c1", "vanadis-c1-cifail-abc-2-resume-1-resume-1", "", 0, false, false},
		{"missing attempt before resume rejected", "c1", "vanadis-c1-cifail-abc--resume-1", "", 0, false, false},
		{"other chunk rejected", "c1", CIRemediationDispatchID("c2", "abc", 1), "", 0, false, false},
		{"chunk id prefix of another chunk rejected", "fix", CIRemediationDispatchID("fix-ci", "abc", 1), "", 0, false, false},
		{"conflict dispatch rejected", "c1", ConflictRemediationDispatchID("c1", "abc"), "", 0, false, false},
		{"launch dispatch rejected", "c1", "vanadis-c1-turn-0", "", 0, false, false},
		{"non-numeric attempt rejected", "c1", "vanadis-c1-cifail-abc-x", "", 0, false, false},
		{"zero attempt rejected", "c1", "vanadis-c1-cifail-abc-0", "", 0, false, false},
		{"padded attempt rejected", "c1", "vanadis-c1-cifail-abc-01", "", 0, false, false},
		{"empty sha segment rejected", "c1", "vanadis-c1-cifail--1", "", 0, false, false},
		{"hyphenated sha rejected", "c1", "vanadis-c1-cifail-ab-cd-1", "", 0, false, false},
		{"empty chunk rejected", "", "vanadis--cifail-abc-1", "", 0, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sha, attempt, isResume, ok := ParseCIRemediationDispatchID(tc.chunkID, tc.dispatchID)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantSHA, sha)
			assert.Equal(t, tc.wantAttempt, attempt)
			assert.Equal(t, tc.wantResume, isResume)
		})
	}
}

func TestConflictRemediationDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		chunkID string
		headSHA string
		want    string
	}{
		{"legacy format with head sha", "c1", "abcdef123456", "vanadis-conflict-c1-abcdef1"},
		{"legacy format normalized head sha", "c1", "  ABCDEF123456  ", "vanadis-conflict-c1-abcdef1"},
		{"legacy format short sha", "c1", "abc", "vanadis-conflict-c1-abc"},
		{"legacy format empty sha", "c1", "", "vanadis-conflict-c1"},
		{"legacy format whitespace sha", " c1 ", "   ", "vanadis-conflict-c1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ConflictRemediationDispatchID(tc.chunkID, tc.headSHA))
		})
	}
}

func TestConflictRemediationResumeDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		chunkID string
		headSHA string
		want    string
	}{
		{"with head sha", "c1", "abcdef123456", "vanadis-conflict-c1-abcdef1-resume-1"},
		{"without head sha", "c1", "", "vanadis-conflict-c1-resume-1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ConflictRemediationResumeDispatchID(tc.chunkID, tc.headSHA))
		})
	}
}

func TestParseConflictRemediationDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		chunkID    string
		dispatchID string
		wantSHA    string
		wantResume bool
		wantOK     bool
	}{
		{"round trips head sha form", "c1", ConflictRemediationDispatchID("c1", "ABCDEF123456"), "abcdef1", false, true},
		{"round trips head sha resume form", "c1", ConflictRemediationResumeDispatchID("c1", "ABCDEF123456"), "abcdef1", true, true},
		{"round trips sha-less form", "c1", ConflictRemediationDispatchID("c1", ""), "", false, true},
		{"round trips sha-less resume form", "c1", ConflictRemediationResumeDispatchID("c1", ""), "", true, true},
		{"round trips hyphenated chunk id", "fix-conflict-1", ConflictRemediationDispatchID("fix-conflict-1", "0f45d92abc"), "0f45d92", false, true},
		{"round trips hyphenated chunk id resume", "fix-conflict-1", ConflictRemediationResumeDispatchID("fix-conflict-1", "0f45d92abc"), "0f45d92", true, true},
		{"trims chunk and dispatch whitespace", " c1 ", " vanadis-conflict-c1-abc1234 ", "abc1234", false, true},
		{"trims whitespace on resume form", " c1 ", " vanadis-conflict-c1-abc1234-resume-1 ", "abc1234", true, true},
		{"resume-2 suffix rejected", "c1", "vanadis-conflict-c1-abc1234-resume-2", "", false, false},
		{"double resume suffix rejected", "c1", "vanadis-conflict-c1-abc1234-resume-1-resume-1", "", false, false},
		{"empty sha after hyphen rejected", "c1", "vanadis-conflict-c1-", "", false, false},
		{"empty sha before resume rejected", "c1", "vanadis-conflict-c1--resume-1", "", false, false},
		{"hyphenated sha rejected", "c1", "vanadis-conflict-c1-ab-cd", "", false, false},
		{"other chunk rejected", "c1", ConflictRemediationDispatchID("c2", "abcdef1"), "", false, false},
		{"chunk id prefix of another chunk rejected", "fix", ConflictRemediationDispatchID("fix-ci", "abcdef1"), "", false, false},
		{"chunk id suffix without hyphen rejected", "fix", "vanadis-conflict-fix2", "", false, false},
		{"cifail dispatch rejected", "c1", CIRemediationDispatchID("c1", "abcdef1", 1), "", false, false},
		{"launch dispatch rejected", "c1", "vanadis-c1-turn-0", "", false, false},
		{"empty chunk rejected", "", "vanadis-conflict--abcdef1", "", false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sha, isResume, ok := ParseConflictRemediationDispatchID(tc.chunkID, tc.dispatchID)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantSHA, sha)
			assert.Equal(t, tc.wantResume, isResume)
		})
	}
}
