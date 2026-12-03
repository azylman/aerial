package storetest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/vanadis/internal/model"
)

var errStoreBoom = errors.New("boom")

// seededStore holds build b1 (chunk c1) and an orphan chunk c-orphan whose build is missing.
func seededStore(getErr, listErr error) *Store {
	s := New()
	s.Builds["b1"] = Build("b1", "100", "Build One", "obj", "running")
	s.Chunks["b1"] = []model.VanadisChunk{Chunk("c1", "b1", 0, "C1", "I1", "", "pending")}
	s.Chunks["b-gone"] = []model.VanadisChunk{Chunk("c-orphan", "b-gone", 0, "C", "I", "", "pending")}
	s.GetErr, s.ListErr = getErr, listErr
	return s
}

func TestStoreGetBuild(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		getErr     error
		id         string
		wantChunks []string
		wantErr    error
	}{
		{"found", nil, "b1", []string{"c1"}, nil},
		{"missing", nil, "nope", nil, model.ErrBuildNotFound},
		{"injected error", errStoreBoom, "b1", nil, errStoreBoom},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b, chunks, err := seededStore(tc.getErr, nil).GetBuild(context.Background(), tc.id)
			require.ErrorIs(t, err, tc.wantErr)
			if tc.wantErr != nil {
				return
			}
			require.Equal(t, tc.id, b.ID, "GetBuild(%q) build", tc.id)
			require.Equal(t, tc.wantChunks, chunkIDs(chunks), "GetBuild(%q) chunks", tc.id)
		})
	}
}

func TestStoreListBuilds(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		count   int
		limit   int
		listErr error
		wantLen int
		want    []string
		wantErr error
	}{
		{name: "newest first with ID tiebreak", count: 3, limit: 10, wantLen: 3, want: []string{"b2", "b1", "b0"}},
		{name: "limit caps the result", count: 3, limit: 2, wantLen: 2, want: []string{"b2", "b1"}},
		{name: "zero limit defaults to 50", count: 51, limit: 0, wantLen: 50},
		{name: "over 100 defaults to 50", count: 51, limit: 101, wantLen: 50},
		{name: "injected error", listErr: errStoreBoom, wantErr: errStoreBoom},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := New()
			s.ListErr = tc.listErr
			for i := range tc.count {
				b := Build(fmt.Sprintf("b%d", i), "100", "T", "obj", "running")
				b.CreatedAt = base.Add(time.Duration(i/2) * time.Hour)
				s.Builds[b.ID] = b
			}
			entries, err := s.ListBuilds(context.Background(), tc.limit)
			require.ErrorIs(t, err, tc.wantErr, "ListBuilds")
			require.Len(t, entries, tc.wantLen, "ListBuilds")
			if tc.want == nil {
				return
			}
			got := make([]string, len(entries))
			for i, e := range entries {
				got[i] = e.ID
			}
			require.Equal(t, tc.want, got, "ListBuilds")
		})
	}
}

func TestStoreGetChunk(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		getErr    error
		id        string
		wantBuild string
		wantErr   error
	}{
		{"found", nil, "c1", "b1", nil},
		{"chunk missing", nil, "nope", "", model.ErrChunkNotFound},
		{"build missing", nil, "c-orphan", "", model.ErrBuildNotFound},
		{"injected error", errStoreBoom, "c1", "", errStoreBoom},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, b, err := seededStore(tc.getErr, nil).GetChunk(context.Background(), tc.id)
			require.ErrorIs(t, err, tc.wantErr)
			if tc.wantErr == nil {
				require.Equal(t, tc.id, c.ID, "GetChunk(%q) chunk", tc.id)
				require.Equal(t, tc.wantBuild, b.ID, "GetChunk(%q) build", tc.id)
			}
		})
	}
}

func TestStorePreRecordChunkPR(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		preErr     error
		chunkID    string
		prNumber   int
		wantErr    error
		wantStatus string
		wantPR     int
	}{
		{name: "injected error", preErr: errStoreBoom, chunkID: "c1", prNumber: 42, wantErr: errStoreBoom},
		{name: "empty chunk id no-op", chunkID: "", prNumber: 42},
		{name: "nonpositive pr number no-op", chunkID: "c1", prNumber: 0},
		{name: "chunk not found no-op", chunkID: "c-missing", prNumber: 42},
		{name: "updates matching chunk", chunkID: "c1", prNumber: 42, wantStatus: "pr_opened", wantPR: 42},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := seededStore(nil, nil)
			s.PreRecordErr = tc.preErr
			err := s.PreRecordChunkPR(context.Background(), tc.chunkID, "aerial", tc.prNumber)
			require.ErrorIs(t, err, tc.wantErr, "PreRecordChunkPR")
			if tc.wantStatus != "" {
				c, _, getErr := s.GetChunk(context.Background(), tc.chunkID)
				require.NoError(t, getErr, "GetChunk")
				assert.Equal(t, tc.wantStatus, c.Status, "chunk status")
				assert.Equal(t, tc.wantPR, c.PRNumber, "chunk pr")
			}
		})
	}
}

func chunkIDs(chunks []model.VanadisChunk) []string {
	if chunks == nil {
		return nil
	}
	ids := make([]string, len(chunks))
	for i, c := range chunks {
		ids[i] = c.ID
	}
	return ids
}
