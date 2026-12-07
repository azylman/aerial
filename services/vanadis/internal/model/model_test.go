package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mkBuild(id, threadID, title, objective, status string) VanadisBuild {
	return VanadisBuild{ID: id, ThreadID: threadID, Tier: 2, Title: title, Objective: objective, Status: status}
}

func mkChunk(id, buildID string, idx int, title, instr, effort, status string) VanadisChunk {
	return VanadisChunk{ID: id, BuildID: buildID, ChunkIndex: idx, Mode: "pr", Repo: "aerial", Title: title, Instructions: instr, Effort: effort, Status: status, TargetFiles: []string{}, TargetSymbols: []string{}, AcceptanceCriteria: []string{}, DependsOn: []string{}}
}

func TestClassifyAndSummarizeBuildEntry(t *testing.T) {
	t.Parallel()
	classifyTests := []struct {
		name        string
		buildStatus string
		chunks      []VanadisChunk
		expected    string
	}{
		{"completed status", "completed", nil, "completed"},
		{"merged status", "merged", nil, "completed"},
		{"failed status", "failed", nil, "completed"},
		{"cancelled status", "cancelled", nil, "completed"},
		{"canceled status uppercase", "CANCELED", nil, "completed"},
		{"queued status", "queued", nil, "queued"},
		{"pending status", "pending", nil, "queued"},
		{"running with empty chunks", "running", []VanadisChunk{}, "running"},
		{"running with all pending chunks", "running", []VanadisChunk{mkChunk("c1", "", 0, "", "", "", "pending"), mkChunk("c2", "", 1, "", "", "", "pending")}, "queued"},
		{"running with mixed chunks", "running", []VanadisChunk{mkChunk("c1", "", 0, "", "", "", "pending"), mkChunk("c2", "", 1, "", "", "", "running")}, "running"},
		{"running with completed chunk", "running", []VanadisChunk{mkChunk("c1", "", 0, "", "", "", "completed"), mkChunk("c2", "", 1, "", "", "", "pending")}, "running"},
	}
	for _, tc := range classifyTests {
		t.Run("classify_"+tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expected, ClassifyBuildQueueState(tc.buildStatus, tc.chunks), "ClassifyBuildQueueState(%q, chunks)", tc.buildStatus)
		})
	}
	b := mkBuild("b-sum", "100", "Title", "Obj", "running")
	b.CreatedAt = time.Unix(1760000000, 0)
	c1 := mkChunk("c-sum-1", "b-sum", 0, "Chunk 1", "inst", "low", "running")
	c1.StartedAt = time.Unix(1760000100, 0)
	c2 := mkChunk("c-sum-2", "b-sum", 1, "Chunk 2", "inst", "high", "pending")
	c2.StartedAt = time.Unix(1760000200, 0)
	c2.CompletedAt = time.Unix(1760000300, 0)
	entry := SummarizeBuildEntry(b, []VanadisChunk{c1, c2})
	require.Equal(t, "b-sum", entry.ID)
	require.Equal(t, 2, entry.TotalChunks)
	require.Equal(t, "running", entry.QueueState)
	require.Len(t, entry.Chunks, 2)
	require.True(t, entry.Chunks[0].StartedAt.Equal(c1.StartedAt), "chunk 0 StartedAt = %v", entry.Chunks[0].StartedAt)
	require.True(t, entry.Chunks[1].CompletedAt.Equal(c2.CompletedAt), "chunk 1 CompletedAt = %v", entry.Chunks[1].CompletedAt)
	require.Equal(t, "low", entry.Chunks[0].Effort)
	require.Equal(t, "high", entry.Chunks[1].Effort)
}

func TestSummarizeBuildEntryCounts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		status        string
		chunkStatuses []string
		wantQueue     string
		wantCompleted int
		wantRunning   int
		wantPending   int
		wantFailed    int
		wantTotal     int
	}{
		{name: "nil chunks", status: "completed", chunkStatuses: nil, wantQueue: "completed", wantTotal: 0},
		{name: "all terminal", status: "completed", chunkStatuses: []string{"completed", "merged", "failed"}, wantQueue: "completed", wantCompleted: 2, wantFailed: 1, wantTotal: 3},
		{name: "running mix", status: "running", chunkStatuses: []string{"coding", "pr_opened", "deploying", "pending", "unknown"}, wantQueue: "running", wantRunning: 3, wantPending: 1, wantTotal: 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := mkBuild("b-1", "100", "T", "O", tc.status)
			var chunks []VanadisChunk
			for i, st := range tc.chunkStatuses {
				c := mkChunk("c-1", "b-1", i, "T", "I", "medium", st)
				chunks = append(chunks, c)
			}
			entry := SummarizeBuildEntry(b, chunks)
			assert.Equal(t, tc.wantQueue, entry.QueueState, "QueueState")
			assert.Equal(t, tc.wantCompleted, entry.CompletedChunks, "CompletedChunks")
			assert.Equal(t, tc.wantRunning, entry.RunningChunks, "RunningChunks")
			assert.Equal(t, tc.wantPending, entry.PendingChunks, "PendingChunks")
			assert.Equal(t, tc.wantFailed, entry.FailedChunks, "FailedChunks")
			assert.Equal(t, tc.wantTotal, entry.TotalChunks, "TotalChunks")
			assert.NotNil(t, entry.Chunks, "SummarizeBuildEntry().Chunks")
		})
	}
}

type parseChunkCase struct {
	name        string
	buildID     string
	raw         []CreateChunkInput
	wantErr     string
	wantCount   int
	wantFirstID string
	wantRepo    string
	wantEffort  string
	wantDepends []string
	wantMode    string
	wantLastDep []string
}

func checkParsedChunks(t *testing.T, got []VanadisChunk, tc parseChunkCase, now time.Time) {
	t.Helper()
	require.Len(t, got, tc.wantCount, "ParseCreateBuildChunks() count")
	first := got[0]
	assert.Equal(t, tc.wantFirstID, first.ID, "first chunk ID")
	assert.Equal(t, tc.wantRepo, first.Repo, "first chunk Repo")
	assert.Equal(t, tc.wantEffort, first.Effort, "first chunk Effort")
	assert.Equal(t, tc.wantMode, first.Mode, "first chunk Mode")
	if len(tc.wantDepends) == 0 {
		assert.Empty(t, first.DependsOn, "first chunk DependsOn")
	} else {
		assert.Equal(t, tc.wantDepends, first.DependsOn, "first chunk DependsOn")
	}
	assert.Equal(t, strings.TrimSpace(tc.raw[0].Title), first.Title, "first chunk title not trimmed")
	assert.Equal(t, strings.TrimSpace(tc.raw[0].Instructions), first.Instructions, "first chunk instructions not trimmed")
	assert.True(t, first.CreatedAt.Equal(now), "first chunk CreatedAt = %v, want %v", first.CreatedAt, now)
	assert.True(t, first.UpdatedAt.Equal(now), "first chunk UpdatedAt = %v, want %v", first.UpdatedAt, now)
	assert.True(t, first.StartedAt.IsZero(), "first chunk StartedAt = %v, want zero", first.StartedAt)
	assert.Equal(t, tc.buildID, first.BuildID, "first chunk BuildID")
	assert.Equal(t, 0, first.ChunkIndex, "first chunk ChunkIndex")
	if tc.wantLastDep != nil {
		assert.Equal(t, tc.wantLastDep, got[len(got)-1].DependsOn, "last chunk DependsOn")
	}
}

func TestParseCreateBuildChunks(t *testing.T) {
	t.Parallel()
	now := time.Unix(1760000000, 0).UTC()
	tests := []parseChunkCase{
		{
			name:    "missing title rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Instructions: "i", DependsOn: []string{}}},
			wantErr: "title and instructions are required",
		},
		{
			name:    "missing instructions rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Title: "t", DependsOn: []string{}}},
			wantErr: "title and instructions are required",
		},
		{
			name:    "invalid id rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "bad id!", Title: "t", Instructions: "i", DependsOn: []string{}}},
			wantErr: "must be 1..120 characters",
		},
		{
			name:    "invalid mode rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Mode: "bogus", Title: "t", Instructions: "i", DependsOn: []string{}}},
			wantErr: "invalid chunk mode",
		},
		{
			name:    "pr missing repo rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Title: "t", Instructions: "i", DependsOn: []string{}}},
			wantErr: "repo is required for pr mode",
		},
		{
			name:    "action with repo rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Mode: "action", Repo: "aerial", Title: "t", Instructions: "i", DependsOn: []string{}}},
			wantErr: "must have empty repo",
		},
		{
			name:    "invalid effort rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", Effort: "huge", DependsOn: []string{}}},
			wantErr: "invalid effort",
		},
		{
			name:    "missing depends_on rejected",
			buildID: "b1",
			raw:     []CreateChunkInput{{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i"}},
			wantErr: "must explicitly specify depends_on",
		},
		{
			name:    "duplicate ids rejected",
			buildID: "b1",
			raw: []CreateChunkInput{
				{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", DependsOn: []string{}},
				{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", DependsOn: []string{}},
			},
			wantErr: "duplicate chunk id",
		},
		{
			name:    "cycle rejected",
			buildID: "b1",
			raw: []CreateChunkInput{
				{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"a.go"}, DependsOn: []string{"c2"}},
				{ID: "c2", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"b.go"}, DependsOn: []string{"c1"}},
			},
			wantErr: "cycle detected",
		},
		{
			name:    "overlapping files rejected",
			buildID: "b1",
			raw: []CreateChunkInput{
				{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"a.go"}, DependsOn: []string{}},
				{ID: "c2", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"a.go"}, DependsOn: []string{}},
			},
			wantErr: "overlapping target_files",
		},
		{
			name:        "minimal pr defaults",
			buildID:     "b1",
			raw:         []CreateChunkInput{{Title: "  t  ", Instructions: "  i  ", Repo: "  aerial  ", DependsOn: []string{}}},
			wantCount:   1,
			wantFirstID: "b1-chunk-1",
			wantRepo:    "aerial",
			wantEffort:  "medium",
			wantDepends: []string{},
			wantMode:    "pr",
		},
		{
			name:        "custom id high effort index dep",
			buildID:     "b1",
			raw:         []CreateChunkInput{{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", Effort: "high", DependsOn: []string{}}},
			wantCount:   1,
			wantFirstID: "b1-c1",
			wantRepo:    "aerial",
			wantEffort:  "medium",
			wantDepends: []string{},
			wantMode:    "pr",
		},
		{
			name:    "low effort chained chunks",
			buildID: "b1",
			raw: []CreateChunkInput{
				{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", Effort: "low", TargetFiles: []string{"a.go"}, DependsOn: []string{}},
				{ID: "c2", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"a.go"}, DependsOn: []string{"0"}},
			},
			wantCount:   2,
			wantFirstID: "b1-c1",
			wantRepo:    "aerial",
			wantEffort:  "low",
			wantDepends: []string{},
			wantMode:    "pr",
			wantLastDep: []string{"b1-c1"},
		},
		{
			name:        "action chunk repo forced empty",
			buildID:     "b1",
			raw:         []CreateChunkInput{{ID: "c1", Mode: "action", Repo: "   ", Title: "t", Instructions: "i", DependsOn: []string{}}},
			wantCount:   1,
			wantFirstID: "b1-c1",
			wantRepo:    "",
			wantEffort:  "medium",
			wantDepends: []string{},
			wantMode:    "action",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseCreateBuildChunks(tc.buildID, now, tc.raw)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "ParseCreateBuildChunks()")
				return
			}
			require.NoError(t, err, "ParseCreateBuildChunks()")

			checkParsedChunks(t, got, tc, now)
		})
	}
}

func TestParseCreateBuildChunks_ChunkIDScoping(t *testing.T) {
	t.Parallel()
	now := time.Unix(1760000000, 0).UTC()
	tests := []parseChunkCase{
		{
			name:    "short depends_on normalizes to scoped chunk id",
			buildID: "b1",
			raw: []CreateChunkInput{
				{ID: "c1", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"a.go"}, DependsOn: []string{}},
				{ID: "c2", Repo: "aerial", Title: "t", Instructions: "i", TargetFiles: []string{"b.go"}, DependsOn: []string{"c1"}},
			},
			wantCount:   2,
			wantFirstID: "b1-c1",
			wantRepo:    "aerial",
			wantEffort:  "medium",
			wantDepends: []string{},
			wantMode:    "pr",
			wantLastDep: []string{"b1-c1"},
		},
		{
			name:    "scoped id exceeding 120 characters rejected",
			buildID: "build-1234567890-abcdef12",
			raw: []CreateChunkInput{
				{ID: strings.Repeat("a", 97), Repo: "aerial", Title: "t", Instructions: "i", DependsOn: []string{}},
			},
			wantErr: "must be 1..120 characters",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseCreateBuildChunks(tc.buildID, now, tc.raw)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "ParseCreateBuildChunks()")
				return
			}
			require.NoError(t, err, "ParseCreateBuildChunks()")

			checkParsedChunks(t, got, tc, now)
		})
	}
}

func TestApplyScopedChunkIDs(t *testing.T) {
	t.Parallel()
	inputs := []CreateChunkInput{
		{ID: "c1", Title: "first", DependsOn: []string{}},
		{ID: "c2", Title: "second", DependsOn: []string{"c1"}},
	}
	chunks := []VanadisChunk{
		{ID: "b1-c1", DependsOn: []string{}},
		{ID: "b1-c2", DependsOn: []string{"b1-c1"}},
	}

	got := ApplyScopedChunkIDs(inputs, chunks)
	require.Len(t, got, 2)
	assert.Equal(t, "b1-c1", got[0].ID)
	assert.Equal(t, []string{}, got[0].DependsOn)
	assert.Equal(t, "b1-c2", got[1].ID)
	assert.Equal(t, []string{"b1-c1"}, got[1].DependsOn)
	assert.Equal(t, "c1", inputs[0].ID, "ApplyScopedChunkIDs must not mutate input slice")
}
