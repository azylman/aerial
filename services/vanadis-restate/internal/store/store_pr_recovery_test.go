package store

// PR recovery store tests for vanadis-restate.
//
// Covers recoverFailedPR head acceptance rules, failure injection, baseline
// seeding, and head-update tracking against real Postgres rows in each
// test's private database.

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// rcVerified carries the router's verified-head marker.
func rcVerified(verified bool) context.Context {
	return context.WithValue(context.Background(), PrHeadVerifiedContextKey{}, verified)
}

// rcFailNoWrites makes any chunk or build write fail, so a skip that
// attempted a write surfaces as a non-skip error.
var rcFailNoWrites = failStatement("vanadis_chunks", "UPDATE") + failStatement("vanadis_builds", "UPDATE")

// rcOpen seeds build b1 in parent status with chunks and applies sabotage.
func rcOpen(t *testing.T, parent string, chunks []model.VanadisChunk, sabotage string) (*Store, *pgxpool.Pool) {
	t.Helper()
	st, pool := openStore(t)
	seed(t, pool, []model.VanadisBuild{{ID: "b1", ThreadID: "thread-1", Status: parent}}, chunks)
	mustExec(t, pool, sabotage)
	return st, pool
}

// rcOpenStore seeds build b1 in parent status with chunks and applies sabotage, returning only the Store.
func rcOpenStore(t *testing.T, parent string, chunks []model.VanadisChunk, sabotage string) *Store {
	t.Helper()
	st, pool := openStore(t)
	seed(t, pool, []model.VanadisBuild{{ID: "b1", ThreadID: "thread-1", Status: parent}}, chunks)
	mustExec(t, pool, sabotage)
	return st
}

// rcSetStatus moves a stored chunk to status between recovery steps.
func rcSetStatus(t *testing.T, pool *pgxpool.Pool, id, status string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `UPDATE vanadis_chunks SET status = $2 WHERE id = $1`, id, status)
	require.NoError(t, err, "set chunk %s status", id)
}

func TestPostgresVanadisStore_RecoverFailedPR(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, parent, status, mode, head string
		pr                               int
		sibling                          string
		skip                             bool
		unverified                       bool
		mergeSHA                         string
		legacySeed                       bool
	}{
		{"single failure", "failed", "failed", "pr", "new", 12, "completed", false, false, "", false},
		{"running parent", "running", "failed", "pr", "new", 12, "completed", false, false, "", false},
		{"same head", "failed", "failed", "pr", "OLD", 12, "completed", true, false, "", true},
		{"action", "failed", "failed", "action", "new", 12, "completed", true, false, "", false},
		{"unattached", "failed", "failed", "pr", "new", 0, "completed", true, false, "", false},
		{"cancelled parent", "cancelled", "failed", "pr", "new", 12, "completed", true, false, "", false},
		{"completed parent", "completed", "failed", "pr", "new", 12, "completed", true, false, "", false},
		{"cancelled chunk", "failed", "cancelled", "pr", "new", 12, "completed", true, false, "", false},
		{"completed chunk", "failed", "completed", "pr", "new", 12, "completed", true, false, "", false},
		{"unverified new head", "failed", "failed", "pr", "new", 12, "completed", true, true, "", false},
		{"failed after merge", "failed", "failed", "pr", "new", 12, "completed", true, false, "merge", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := model.VanadisChunk{ID: "c1", BuildID: "b1", Repo: "aerial", Status: tc.status, Mode: tc.mode, PRNumber: tc.pr, HeadSHA: "old", MergeSHA: tc.mergeSHA}
			st, pool := rcOpen(t, tc.parent, []model.VanadisChunk{chunk, {ID: "c2", BuildID: "b1", ChunkIndex: 1, Status: tc.sibling}}, "")
			err := st.recoverFailedPR(rcVerified(!tc.unverified), "c1", tc.head)
			if tc.skip && !tc.legacySeed {
				legacyChunk := chunk
				legacyChunk.HeadSHA = ""
				legacy := rcOpenStore(t, tc.parent, []model.VanadisChunk{legacyChunk}, rcFailNoWrites)
				require.ErrorIs(t, legacy.recoverFailedPR(rcVerified(!tc.unverified), "c1", tc.head), ErrPRTransitionSkipped, "legacy")
			}
			if tc.skip {
				require.ErrorIs(t, err, ErrPRTransitionSkipped)
			} else {
				require.NoError(t, err)
			}
			if tc.skip {
				return
			}
			got := loadChunk(t, pool, "c1")
			require.Equal(t, "pr_opened", got.Status, "after recovery chunk status")
			require.Equal(t, tc.head, got.HeadSHA, "after recovery head")
			require.Equal(t, "running", loadBuild(t, pool, "b1").Status, "after recovery build status")
		})
	}
}

func TestPostgresVanadisStore_RecoverFailedPRFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		closed     bool
		sabotage   string
		wantErrSub string
	}{
		{name: "begin", closed: true, wantErrSub: "closed pool"},
		{name: "lookup", sabotage: `ALTER TABLE vanadis_chunks RENAME COLUMN build_id TO build_ref;`, wantErrSub: "build_id"},
		{name: "parent", sabotage: `ALTER TABLE vanadis_builds RENAME COLUMN quiet TO quiet_x;`, wantErrSub: "quiet"},
		{name: "chunks", sabotage: `ALTER TABLE vanadis_chunks RENAME COLUMN banner TO banner_x;`, wantErrSub: "banner"},
		{name: "chunk write", sabotage: failStatement("vanadis_chunks", "UPDATE"), wantErrSub: "sabotaged UPDATE on vanadis_chunks"},
		{name: "parent write", sabotage: failStatement("vanadis_builds", "UPDATE"), wantErrSub: "sabotaged UPDATE on vanadis_builds"},
		{name: "commit", sabotage: failCommit("vanadis_builds", "UPDATE"), wantErrSub: "sabotaged UPDATE on vanadis_builds"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", PRNumber: 12, Status: "failed", HeadSHA: "old"}
			st, pool := rcOpen(t, "failed", []model.VanadisChunk{chunk}, tc.sabotage)
			if tc.closed {
				pool.Close()
			}
			err := st.recoverFailedPR(rcVerified(true), "c1", "new")
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrPRTransitionSkipped)
			require.ErrorContains(t, err, tc.wantErrSub)
		})
	}
}

// A failed sibling no longer blocks reopening the parent, so the first
// recovery writes the parent; that write's failure must roll back the chunk
// head update too.
func TestPostgresVanadisStore_RecoverFailedPRParentWriteRollsBack(t *testing.T) {
	t.Parallel()
	chunks := []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "pr", PRNumber: 12, Status: "failed", HeadSHA: "old"}, {ID: "c2", BuildID: "b1", ChunkIndex: 1, Mode: "pr", PRNumber: 13, Status: "failed", HeadSHA: "old"}}
	st, pool := rcOpen(t, "failed", chunks, failStatement("vanadis_builds", "UPDATE"))
	err := st.recoverFailedPR(rcVerified(true), "c1", "new")
	require.ErrorContains(t, err, "sabotaged UPDATE on vanadis_builds", "recoverFailedPR, want parent write failure")
	parent := loadBuild(t, pool, "b1").Status
	for _, id := range []string{"c1", "c2"} {
		c := loadChunk(t, pool, id)
		require.Equal(t, "failed", parent, "after rollback parent")
		require.Equal(t, "failed", c.Status, "after rollback chunk %s status", id)
		require.Equal(t, "old", c.HeadSHA, "after rollback chunk %s head", id)
	}
}

func TestPostgresVanadisStore_PRRecoveryHeadUpdates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, nextStatus string
		skip             bool
	}{
		{"open while sibling failed", "pr_opened", false},
		{"ci failure while sibling failed", "ci_failed", false},
		{"conflict while sibling failed", "conflict", false},
		{"deployment failure remains post-merge", "deploy_failed", true},
		{"merged remains terminal", "merged", true},
		{"cancelled remains terminal", "cancelled", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunks := []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "pr", PRNumber: 12, Status: "failed", HeadSHA: "h1", DeployRemediationCount: 2}, {ID: "c2", BuildID: "b1", ChunkIndex: 1, Mode: "pr", PRNumber: 13, Status: "failed", HeadSHA: "h1"}}
			st, pool := rcOpen(t, "failed", chunks, "")
			require.NoError(t, st.recoverFailedPR(rcVerified(true), "c1", "h2"))
			require.Equal(t, 2, loadChunk(t, pool, "c1").DeployRemediationCount, "DeployRemediationCount after recovery")
			rcSetStatus(t, pool, "c1", tc.nextStatus)
			err := st.recoverFailedPR(rcVerified(true), "c1", "h3")
			if tc.skip {
				require.ErrorIs(t, err, ErrPRTransitionSkipped, "head update")
			} else {
				require.NoError(t, err, "head update")
			}
			wantHead := "h3"
			if tc.skip {
				wantHead = "h2"
			}
			rcAssertRunningHead(t, pool, wantHead)
			require.NoError(t, st.recoverFailedPR(rcVerified(true), "c2", "h2"))
			rcAssertRunningHead(t, pool, wantHead)
		})
	}
}

// rcAssertRunningHead checks b1 is running and c1 stores wantHead.
func rcAssertRunningHead(t *testing.T, pool *pgxpool.Pool, wantHead string) {
	t.Helper()
	require.Equal(t, "running", loadBuild(t, pool, "b1").Status, "parent status")
	require.Equal(t, wantHead, loadChunk(t, pool, "c1").HeadSHA, "c1 head")
}
