package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/vanadis/internal/model"
	"github.com/azylman/aerial/services/vanadis/internal/storetest"
)

type scriptRow struct {
	vals []any
	err  error
}

func (r *scriptRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	return scanValues(dest, r.vals...)
}

func scanValues(dest []any, vals ...any) error {
	if len(vals) > len(dest) {
		return errors.New("too many values for scan destination")
	}
	for i, v := range vals {
		if v == nil {
			continue
		}
		switch d := dest[i].(type) {
		case *string:
			if s, ok := v.(string); ok {
				*d = s
			}
		case *int:
			if n, ok := v.(int); ok {
				*d = n
			}
		case *int64:
			if n, ok := v.(int64); ok {
				*d = n
			}
		case *bool:
			if b, ok := v.(bool); ok {
				*d = b
			}
		case *sql.NullTime:
			if nt, ok := v.(sql.NullTime); ok {
				*d = nt
			}
		case *time.Time:
			if t, ok := v.(time.Time); ok {
				*d = t
			}
		case *[]string:
			if sl, ok := v.([]string); ok {
				*d = sl
			}
		case *[]byte:
			if bs, ok := v.([]byte); ok {
				*d = bs
			}
		}
	}
	return nil
}

type mockRows struct {
	pgx.Rows

	items            []model.VanadisChunk
	builds           []model.VanadisBuild
	idx              int
	scanErr, rowsErr error
}

func (*mockRows) Close()       {}
func (r *mockRows) Err() error { return r.rowsErr }
func (r *mockRows) Next() bool {
	if len(r.builds) > 0 {
		r.idx++
		return r.idx <= len(r.builds)
	}
	if r.idx < len(r.items) {
		r.idx++
		return true
	}
	return false
}

func mockChunkBytes(c model.VanadisChunk) ([]byte, []byte) {
	rawCIChecks := []byte(`{"lint":"passed"}`)
	if len(c.CIChecks) > 0 {
		if b, err := json.Marshal(c.CIChecks); err == nil {
			rawCIChecks = b
		}
	}
	rawRolloutState := []byte(`{"expected_jobs":["eri"]}`)
	switch c.Title {
	case "bad-json":
		return []byte(`{invalid`), []byte(`{invalid`)
	case "null-json":
		return []byte(`null`), []byte(`{}`)
	default:
		return rawCIChecks, rawRolloutState
	}
}

func (r *mockRows) Scan(dest ...any) error {
	if r.scanErr != nil {
		return r.scanErr
	}
	if len(r.builds) > 0 {
		b := r.builds[r.idx-1]
		return scanValues(dest, b.ID, b.Agent, b.ThreadID, b.Tier, b.Title, b.Objective, b.SharedContext, b.Status, b.StatusMessageID, b.CardKey, b.SinkRequestedSeq, buildplan.MarshalPrepSteps(b.PrepSteps), b.Quiet, b.CreatedAt, b.UpdatedAt)
	}
	if len(r.items) > 0 {
		c := r.items[r.idx-1]
		if len(dest) == 5 {
			return scanValues(dest, c.ID, c.BuildID, c.ChunkIndex, c.Effort, true)
		}
		rawCIChecks, rawRolloutState := mockChunkBytes(c)
		return scanValues(dest, c.ID, c.BuildID, c.ChunkIndex, c.Mode, c.Repo, c.Title, c.Instructions, c.TargetFiles, c.TargetSymbols, c.Effort, c.AcceptanceCriteria, c.Status, c.ActiveStep, c.PRNumber, c.StallNudges, c.DependsOn, c.CIFailCount, rawCIChecks, rawRolloutState, c.Banner, sql.NullTime{Time: c.StartedAt, Valid: !c.StartedAt.IsZero()}, sql.NullTime{Time: c.CompletedAt, Valid: !c.CompletedAt.IsZero()}, c.CreatedAt, c.UpdatedAt)
	}
	return nil
}

type mockDB struct {
	queryRowFn func(ctx context.Context, query string, args ...any) pgx.Row
	queryFn    func(ctx context.Context, query string, args ...any) (pgx.Rows, error)
	execFn     func(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error)
	beginFn    func(ctx context.Context) (pgx.Tx, error)
}

func (db *mockDB) Exec(ctx context.Context, s string, a ...any) (pgconn.CommandTag, error) {
	if db.execFn != nil {
		return db.execFn(ctx, s, a...)
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (db *mockDB) Query(ctx context.Context, s string, a ...any) (pgx.Rows, error) {
	if db.queryFn != nil {
		return checkedQuery(s)(db.queryFn(ctx, s, a...))
	}
	return &mockRows{}, nil
}

func (db *mockDB) QueryRow(ctx context.Context, s string, a ...any) pgx.Row {
	if db.queryRowFn != nil {
		return checkedQueryRow(s, db.queryRowFn(ctx, s, a...))
	}
	return &scriptRow{}
}

// sqlTopLevel walks sql and calls visit for every byte outside string literals
// and parentheses, stopping early when visit returns false.
func sqlTopLevel(query string, visit func(i int) bool) {
	depth, inStr := 0, false
	for i := range len(query) {
		switch c := query[i]; {
		case c == '\'':
			inStr = !inStr
		case inStr:
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth == 0 && !visit(i):
			return
		}
	}
}

// sqlKeywordAt reports whether upper holds the keyword w as a whole word at i.
func sqlKeywordAt(upper string, i int, w string) bool {
	ident := func(j int) bool {
		if j < 0 || j >= len(upper) {
			return false
		}
		c := upper[j]
		return c == '_' || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	}
	return strings.HasPrefix(upper[i:], w) && !ident(i-1) && !ident(i+len(w))
}

// selectedColumnCount returns how many columns sql yields: the top-level
// RETURNING list when present, else the top-level SELECT list. Commas nested in
// parentheses or string literals do not split columns. It returns 0 when sql
// yields no column list (plain INSERT/UPDATE/DELETE).
func selectedColumnCount(query string) int {
	upper := strings.ToUpper(query)
	var start int
	end := len(query)
	selectEnd, fromAt, returningEnd := -1, -1, -1
	sqlTopLevel(upper, func(i int) bool {
		switch {
		case selectEnd < 0 && sqlKeywordAt(upper, i, "SELECT"):
			selectEnd = i + len("SELECT")
		case selectEnd >= 0 && fromAt < 0 && sqlKeywordAt(upper, i, "FROM"):
			fromAt = i
		case sqlKeywordAt(upper, i, "RETURNING"):
			returningEnd = i + len("RETURNING")
		}
		return true
	})
	switch {
	case returningEnd >= 0:
		start = returningEnd
	case selectEnd >= 0:
		start = selectEnd
		if fromAt >= 0 {
			end = fromAt
		}
	default:
		return 0
	}
	list := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(query[start:end]), ";"))
	if list == "" {
		return 0
	}
	cols := 1
	sqlTopLevel(list, func(i int) bool {
		if list[i] == ',' {
			cols++
		}
		return true
	})
	return cols
}

// checkColumnCount rejects a Scan whose destination count differs from the
// columns the SQL selects, mirroring pgx's column-count mismatch error.
func checkColumnCount(cols int, dest []any) error {
	if cols > 0 && cols != len(dest) {
		return fmt.Errorf("number of field descriptions must equal number of destinations, got %d and %d", cols, len(dest))
	}
	return nil
}

// columnCheckedRow wraps a scripted pgx.Row with its SQL's selected column count.
type columnCheckedRow struct {
	pgx.Row

	cols int
}

func (r columnCheckedRow) Scan(dest ...any) error {
	if err := checkColumnCount(r.cols, dest); err != nil {
		return err
	}
	return r.Row.Scan(dest...)
}

// columnCheckedRows wraps scripted pgx.Rows with their SQL's selected column count.
type columnCheckedRows struct {
	pgx.Rows

	cols int
}

func (r columnCheckedRows) Scan(dest ...any) error {
	if err := checkColumnCount(r.cols, dest); err != nil {
		return err
	}
	return r.Rows.Scan(dest...)
}

// checkedQuery and checkedQueryRow apply the column-count check to whatever a
// scripted mock returns, so every store test catches SQL/Scan drift.
func checkedQuery(query string) func(pgx.Rows, error) (pgx.Rows, error) {
	return func(rows pgx.Rows, err error) (pgx.Rows, error) {
		if err != nil || rows == nil {
			return rows, err
		}
		return columnCheckedRows{Rows: rows, cols: selectedColumnCount(query)}, nil
	}
}

func checkedQueryRow(query string, row pgx.Row) pgx.Row {
	if row == nil {
		return nil
	}
	return columnCheckedRow{Row: row, cols: selectedColumnCount(query)}
}

func (db *mockDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if db.beginFn != nil {
		return db.beginFn(ctx)
	}
	return nil, errors.New("begin not implemented")
}

type bareStore struct{ store *PostgresVanadisStore }

var (
	nilReceiver = &bareStore{}
	nilDB       = &bareStore{store: &PostgresVanadisStore{}}
)

type execCall struct {
	query string
	args  []any
}

type dbScript struct {
	bare         *bareStore
	buildVals    []any
	buildErr     error
	builds       []model.VanadisBuild
	buildsErr    error
	buildScanErr error
	buildRowsErr error
	chunks       []model.VanadisChunk
	chunksErr    error
	chunkScanErr error
	chunkRowsErr error
	execErr      error
	recordedExec *[]execCall
}

func (s dbScript) open() *PostgresVanadisStore {
	if s.bare != nil {
		return s.bare.store
	}
	queryRow := func(context.Context, string, ...any) pgx.Row {
		if s.buildErr != nil {
			return &scriptRow{err: s.buildErr}
		}
		return &scriptRow{vals: s.buildVals}
	}
	query := func(_ context.Context, query string, _ ...any) (pgx.Rows, error) {
		if strings.Contains(query, "vanadis_builds") {
			if s.buildsErr != nil {
				return nil, s.buildsErr
			}
			return &mockRows{builds: s.builds, scanErr: s.buildScanErr, rowsErr: s.buildRowsErr}, nil
		}
		if s.chunksErr != nil {
			return nil, s.chunksErr
		}
		return &mockRows{items: s.chunks, scanErr: s.chunkScanErr, rowsErr: s.chunkRowsErr}, nil
	}
	exec := func(_ context.Context, query string, args ...any) (pgconn.CommandTag, error) {
		if s.recordedExec != nil {
			*s.recordedExec = append(*s.recordedExec, execCall{query: query, args: args})
		}
		if s.execErr != nil {
			return pgconn.CommandTag{}, s.execErr
		}
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	return &PostgresVanadisStore{db: &mockDB{queryRowFn: queryRow, queryFn: query, execFn: exec}}
}

func buildVals(b model.VanadisBuild) []any {
	return []any{b.ID, b.Agent, b.ThreadID, b.Tier, b.Title, b.Objective, b.SharedContext, b.Status, b.StatusMessageID, b.CardKey, b.SinkRequestedSeq, buildplan.MarshalPrepSteps(b.PrepSteps), b.Quiet, b.CreatedAt, b.UpdatedAt}
}

type getBuildCase struct {
	name        string
	bare        *bareStore
	buildID     string
	build       model.VanadisBuild
	buildErr    error
	chunks      []model.VanadisChunk
	chunksErr   error
	scanErr     error
	rowsErr     error
	wantErr     bool
	wantErrIs   error
	wantChunks  int
	wantNilMaps bool
}

func TestGetBuild(t *testing.T) {
	t.Parallel()
	pop := storetest.Build("b-1", "thread-1", "Build Title", "Objective", "running")
	tests := []getBuildCase{
		{name: "nil receiver errors", bare: nilReceiver, buildID: "b-1", wantErr: true},
		{name: "nil db errors", bare: nilDB, buildID: "b-1", wantErr: true},
		{name: "empty build id errors", buildID: "   ", wantErr: true},
		{name: "missing build maps to not found", buildID: "b-404", buildErr: pgx.ErrNoRows, wantErrIs: model.ErrBuildNotFound},
		{name: "build query error propagates", buildID: "b-err", buildErr: errors.New("db down"), wantErr: true},
		{name: "chunks query error propagates", buildID: "b-1", build: pop, chunksErr: errors.New("chunks down"), wantErr: true},
		{name: "chunk scan error propagates", buildID: "b-1", build: pop, chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "T", "I", "", "")}, scanErr: errors.New("scan down"), wantErr: true},
		{name: "chunk rows error propagates", buildID: "b-1", build: pop, chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "T", "I", "", "")}, rowsErr: errors.New("rows down"), wantErr: true},
		{name: "success scans build and chunks", buildID: "b-1", build: pop, chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "T1", "I1", "medium", ""), storetest.Chunk("c-2", "b-1", 1, "T2", "I2", "low", "")}, wantChunks: 2},
		{name: "null json leaves maps nil", buildID: "b-1", build: pop, chunks: []model.VanadisChunk{storetest.Chunk("c-9", "b-1", 0, "null-json", "I", "medium", "")}, wantChunks: 1, wantNilMaps: true},
		{name: "invalid json leaves maps nil", buildID: "b-1", build: pop, chunks: []model.VanadisChunk{storetest.Chunk("c-10", "b-1", 0, "bad-json", "I", "medium", "")}, wantChunks: 1, wantNilMaps: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := dbScript{bare: tc.bare, buildVals: buildVals(tc.build), buildErr: tc.buildErr, chunks: tc.chunks, chunksErr: tc.chunksErr, chunkScanErr: tc.scanErr, chunkRowsErr: tc.rowsErr}.open()
			gotB, gotC, err := s.GetBuild(context.Background(), tc.buildID)
			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("err = %v, want %v", err, tc.wantErrIs)
				}
				return
			}
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotB.ID != tc.build.ID || len(gotC) != tc.wantChunks {
				t.Errorf("GetBuild = build %q chunks %d, want build %q chunks %d", gotB.ID, len(gotC), tc.build.ID, tc.wantChunks)
			}
			if tc.wantNilMaps && len(gotC) > 0 && (gotC[0].CIChecks != nil || gotC[0].RolloutState != nil) {
				t.Errorf("GetBuild chunk maps = %+v / %+v, want nil", gotC[0].CIChecks, gotC[0].RolloutState)
			}
		})
	}
}

func TestGetBuild_PrepSteps(t *testing.T) {
	t.Parallel()
	b := storetest.Build("b-1", "thread-1", "Build Title", "Objective", "running")
	b.PrepSteps = []progresscard.Step{
		{Stage: progresscard.StageDone, Label: "Inspect schema"},
		{Stage: progresscard.StageDone, Label: "Draft plan"},
	}
	s := dbScript{buildVals: buildVals(b), chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "T1", "I1", "medium", "")}}.open()
	gotB, _, err := s.GetBuild(context.Background(), "b-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fmt.Sprint(gotB.PrepSteps) != fmt.Sprint(b.PrepSteps) {
		t.Errorf("GetBuild PrepSteps = %v, want %v", gotB.PrepSteps, b.PrepSteps)
	}
}

type listBuildsCase struct {
	name       string
	bare       *bareStore
	limit      int
	builds     []model.VanadisBuild
	buildsErr  error
	scanErr    error
	rowsErr    error
	chunks     []model.VanadisChunk
	chunksErr  error
	wantErr    bool
	wantTotal  int
	wantLimit  int
	wantStates []string
}

func TestListBuilds(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	b1, b2 := storetest.Build("b-1", "100", "", "", "running"), storetest.Build("b-2", "101", "", "", "completed")
	b1.CreatedAt, b2.CreatedAt = now.Add(-time.Hour), now.Add(-2*time.Hour)
	tests := []listBuildsCase{
		{name: "nil receiver errors", bare: nilReceiver, wantErr: true},
		{name: "nil db errors", bare: nilDB, wantErr: true},
		{name: "builds query error propagates", buildsErr: errors.New("builds down"), wantErr: true},
		{name: "build scan error propagates", builds: []model.VanadisBuild{b1}, scanErr: errors.New("scan down"), wantErr: true},
		{name: "build rows error propagates", builds: []model.VanadisBuild{b1}, rowsErr: errors.New("rows down"), wantErr: true},
		{name: "empty builds returns empty entries", wantTotal: 0},
		{name: "chunks query error propagates", builds: []model.VanadisBuild{b1}, chunksErr: errors.New("chunks down"), wantErr: true},
		{name: "success groups chunks by build", builds: []model.VanadisBuild{b1, b2}, chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "C1", "", "", "running"), storetest.Chunk("c-3", "b-2", 0, "C3", "", "", "merged")}, wantTotal: 2, wantStates: []string{"running", "completed"}},
		{name: "nonpositive limit clamps to default", limit: 0, builds: []model.VanadisBuild{b1}, chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "C1", "", "", "running")}, wantTotal: 1, wantLimit: 50},
		{name: "oversize limit clamps to default", limit: 500, builds: []model.VanadisBuild{b1}, chunks: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "C1", "", "", "running")}, wantTotal: 1, wantLimit: 50},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runListBuildsCase(t, tc)
		})
	}
}

func captureBuildLimit(s *PostgresVanadisStore, wantLimit int, gotLimit *any) {
	if wantLimit == 0 || s == nil {
		return
	}
	db, ok := s.db.(*mockDB)
	if !ok {
		return
	}
	inner := db.queryFn
	db.queryFn = func(ctx context.Context, query string, args ...any) (pgx.Rows, error) {
		if strings.Contains(query, "vanadis_builds") && len(args) > 0 {
			*gotLimit = args[0]
		}
		return inner(ctx, query, args...)
	}
}

func runListBuildsCase(t *testing.T, tc listBuildsCase) {
	t.Helper()
	s := dbScript{bare: tc.bare, builds: tc.builds, buildsErr: tc.buildsErr, buildScanErr: tc.scanErr, buildRowsErr: tc.rowsErr, chunks: tc.chunks, chunksErr: tc.chunksErr}.open()
	var gotLimit any
	captureBuildLimit(s, tc.wantLimit, &gotLimit)
	got, err := s.ListBuilds(context.Background(), tc.limit)
	if tc.wantErr {
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != tc.wantTotal {
		t.Fatalf("ListBuilds entries = %d, want %d", len(got), tc.wantTotal)
	}
	if tc.wantLimit != 0 && gotLimit != tc.wantLimit {
		t.Errorf("ListBuilds limit = %v, want %d", gotLimit, tc.wantLimit)
	}
	checkQueueStates(t, got, tc.wantStates)
}

func checkQueueStates(t *testing.T, got []model.VanadisBuildEntry, want []string) {
	t.Helper()
	for i := range want {
		if got[i].QueueState != want[i] {
			t.Errorf("entries[%d].QueueState = %q, want %q", i, got[i].QueueState, want[i])
		}
	}
}

type getChunkCase struct {
	name      string
	bare      *bareStore
	chunkID   string
	chunks    []model.VanadisChunk
	queryErr  error
	scanErr   error
	rowsErr   error
	build     model.VanadisBuild
	buildErr  error
	wantErr   bool
	wantErrIs error
	wantChunk string
	wantBuild string
}

func TestGetChunk(t *testing.T) {
	t.Parallel()
	c1 := []model.VanadisChunk{{ID: "c1", BuildID: "b1", Title: "Chunk Title"}}
	tests := []getChunkCase{
		{name: "nil receiver errors", bare: nilReceiver, chunkID: "c1", wantErr: true},
		{name: "nil db errors", bare: nilDB, chunkID: "c1", wantErr: true},
		{name: "empty chunk id errors", chunkID: "  ", wantErr: true},
		{name: "query error propagates", chunkID: "c1", queryErr: errors.New("query down"), wantErr: true},
		{name: "scan error propagates", chunkID: "c1", chunks: c1, scanErr: errors.New("scan down"), wantErr: true},
		{name: "rows error propagates", chunkID: "c1", chunks: c1, rowsErr: errors.New("rows down"), wantErr: true},
		{name: "missing chunk maps to not found", chunkID: "c1", wantErrIs: model.ErrChunkNotFound},
		{name: "missing build maps to not found", chunkID: "c1", chunks: c1, buildErr: pgx.ErrNoRows, wantErrIs: model.ErrBuildNotFound},
		{name: "build query error propagates", chunkID: "c1", chunks: c1, buildErr: errors.New("build down"), wantErr: true},
		{name: "success returns chunk and build", chunkID: "c1", chunks: c1, build: storetest.Build("b1", "", "Build Title", "", ""), wantChunk: "c1", wantBuild: "b1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := dbScript{bare: tc.bare, buildVals: buildVals(tc.build), buildErr: tc.buildErr, chunks: tc.chunks, chunksErr: tc.queryErr, chunkScanErr: tc.scanErr, chunkRowsErr: tc.rowsErr}.open()
			c, b, err := s.GetChunk(context.Background(), tc.chunkID)
			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("err = %v, want %v", err, tc.wantErrIs)
				}
				return
			}
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.ID != tc.wantChunk || b.ID != tc.wantBuild {
				t.Errorf("GetChunk = chunk %q build %q, want chunk %q build %q", c.ID, b.ID, tc.wantChunk, tc.wantBuild)
			}
		})
	}
}

type scanChunksCase struct {
	name          string
	items         []model.VanadisChunk
	scanErr       error
	rowsErr       error
	wantTotal     int
	wantEffort    string
	wantChecks    bool
	wantHeadSHA   string
	wantRemedSHA  string
	wantMergeSHA  string
	wantCheckKeys []string
	wantOmitKeys  []string
}

func assertScannedChunk(t *testing.T, tc scanChunksCase, got model.VanadisChunk, start, complete time.Time) {
	t.Helper()
	if got.Effort != tc.wantEffort {
		t.Errorf("ScanChunks effort = %q, want %q", got.Effort, tc.wantEffort)
	}
	if tc.wantChecks && (got.CIChecks == nil || got.RolloutState == nil || !got.StartedAt.Equal(start) || !got.CompletedAt.Equal(complete)) {
		t.Errorf("ScanChunks decoded fields mismatch: %+v", got)
	}
	if tc.wantHeadSHA != "" && got.HeadSHA != tc.wantHeadSHA {
		t.Errorf("HeadSHA = %q, want %q", got.HeadSHA, tc.wantHeadSHA)
	}
	if tc.wantRemedSHA != "" && got.RemediatedSHA != tc.wantRemedSHA {
		t.Errorf("RemediatedSHA = %q, want %q", got.RemediatedSHA, tc.wantRemedSHA)
	}
	if tc.wantMergeSHA != "" && got.MergeSHA != tc.wantMergeSHA {
		t.Errorf("MergeSHA = %q, want %q", got.MergeSHA, tc.wantMergeSHA)
	}
	for _, k := range tc.wantCheckKeys {
		if _, ok := got.CIChecks[k]; !ok {
			t.Errorf("expected CIChecks to contain %q: %+v", k, got.CIChecks)
		}
	}
	for _, k := range tc.wantOmitKeys {
		if _, ok := got.CIChecks[k]; ok {
			t.Errorf("expected CIChecks to omit %q: %+v", k, got.CIChecks)
		}
	}
}

func TestScanChunks(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 10, 16, 18, 0, 0, 0, time.UTC)
	complete := time.Date(2026, 10, 16, 18, 15, 0, 0, time.UTC)
	timed := storetest.Chunk("c-1", "b-1", 0, "T1", "I1", "", "")
	timed.StartedAt, timed.CompletedAt = start, complete
	tests := []scanChunksCase{
		{name: "empty rows scan to empty", wantTotal: 0},
		{name: "scan error propagates", items: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "T", "I", "", "")}, scanErr: errors.New("scan down")},
		{name: "rows error propagates", items: []model.VanadisChunk{storetest.Chunk("c-1", "b-1", 0, "T", "I", "", "")}, rowsErr: errors.New("rows down")},
		{name: "times and checks decode", items: []model.VanadisChunk{timed}, wantTotal: 1, wantEffort: "medium", wantChecks: true},
		{name: "low effort preserved", items: []model.VanadisChunk{storetest.Chunk("c-2", "b-1", 1, "T2", "I2", "low", "")}, wantTotal: 1, wantEffort: "low"},
		{
			name: "metadata extracted and internal keys stripped",
			items: []model.VanadisChunk{
				{
					ID:     "c-ci",
					Title:  "CI chunk",
					Effort: "medium",
					CIChecks: map[string]string{
						"_head_sha":       "sha-head-123",
						"_remediated_sha": "sha-rem-456",
						"_merge_sha":      "sha-merge-789",
						"_merge_queue":    "enqueued",
						"_internal_debug": "strip-me",
						"test":            "passed",
					},
				},
			},
			wantTotal:     1,
			wantEffort:    "medium",
			wantHeadSHA:   "sha-head-123",
			wantRemedSHA:  "sha-rem-456",
			wantMergeSHA:  "sha-merge-789",
			wantCheckKeys: []string{"_merge_queue", "test"},
			wantOmitKeys:  []string{"_head_sha", "_remediated_sha", "_merge_sha", "_internal_debug"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ScanChunks(&mockRows{items: tc.items, scanErr: tc.scanErr, rowsErr: tc.rowsErr})
			if tc.scanErr != nil || tc.rowsErr != nil {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != tc.wantTotal {
				t.Fatalf("ScanChunks total = %d, want %d", len(got), tc.wantTotal)
			}
			if tc.wantTotal > 0 {
				assertScannedChunk(t, tc, got[0], start, complete)
			}
		})
	}
}

type preRecordChunkPRCase struct {
	name       string
	bare       *bareStore
	chunkID    string
	repo       string
	prNumber   int
	execErr    error
	wantErr    bool
	wantSubstr string
	wantExecs  int
}

func assertPreRecordExec(t *testing.T, call execCall, prNumber int, chunkID, repo string) {
	t.Helper()
	if !strings.Contains(call.query, "UPDATE vanadis_chunks") {
		t.Errorf("exec query %q missing UPDATE vanadis_chunks", call.query)
	}
	if len(call.args) != 3 || call.args[0] != prNumber || call.args[1] != strings.TrimSpace(chunkID) || call.args[2] != strings.TrimSpace(repo) {
		t.Errorf("exec args = %v, want [%v %v %v]", call.args, prNumber, strings.TrimSpace(chunkID), strings.TrimSpace(repo))
	}
}

func TestPreRecordChunkPR(t *testing.T) {
	t.Parallel()
	tests := []preRecordChunkPRCase{
		{name: "nil receiver errors", bare: nilReceiver, chunkID: "c1", repo: "aerial", prNumber: 42, wantErr: true, wantSubstr: "database connection is nil"},
		{name: "nil db errors", bare: nilDB, chunkID: "c1", repo: "aerial", prNumber: 42, wantErr: true, wantSubstr: "database connection is nil"},
		{name: "empty chunk id no-op", chunkID: "   ", repo: "aerial", prNumber: 42},
		{name: "nonpositive pr number no-op", chunkID: "c1", repo: "aerial", prNumber: 0},
		{name: "negative pr number no-op", chunkID: "c1", repo: "aerial", prNumber: -5},
		{name: "exec error propagates", chunkID: "c1", repo: "aerial", prNumber: 42, execErr: errors.New("exec down"), wantErr: true, wantSubstr: "prerecord chunk pr c1 (#42)", wantExecs: 1},
		{name: "success executes update", chunkID: "c1", repo: "aerial", prNumber: 42, wantExecs: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls []execCall
			s := dbScript{bare: tc.bare, execErr: tc.execErr, recordedExec: &calls}.open()
			err := s.PreRecordChunkPR(context.Background(), tc.chunkID, tc.repo, tc.prNumber)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("err %q does not contain %q", err.Error(), tc.wantSubstr)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(calls) != tc.wantExecs {
				t.Fatalf("exec calls = %d, want %d", len(calls), tc.wantExecs)
			}
			if tc.wantExecs > 0 {
				assertPreRecordExec(t, calls[0], tc.prNumber, tc.chunkID, tc.repo)
			}
		})
	}
}

func TestNewPostgresVanadisStore(t *testing.T) {
	t.Parallel()
	db := &mockDB{}
	s := NewPostgresVanadisStore(db)
	if s == nil || s.db != db {
		t.Fatalf("NewPostgresVanadisStore() = %+v, want db set", s)
	}
}

func assertActiveStepResult(t *testing.T, err, wantErrIs error, wantErr bool, calls []execCall, wantExecs int, chunkID, activeStep string) {
	t.Helper()
	switch {
	case wantErrIs != nil:
		if !errors.Is(err, wantErrIs) {
			t.Fatalf("err = %v, want %v", err, wantErrIs)
		}
	case wantErr:
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	case err != nil:
		t.Fatalf("unexpected error: %v", err)
	}
	if len(calls) != wantExecs {
		t.Fatalf("exec calls = %d, want %d", len(calls), wantExecs)
	}
	if wantExecs > 0 && (len(calls[0].args) != 2 || calls[0].args[0] != strings.TrimSpace(activeStep) || calls[0].args[1] != strings.TrimSpace(chunkID)) {
		t.Errorf("exec args = %v, want [%q %q]", calls[0].args, strings.TrimSpace(activeStep), strings.TrimSpace(chunkID))
	}
}

func newActiveStepStore(bare *bareStore, rowsAffected int64, execErr error, calls *[]execCall) *PostgresVanadisStore {
	s := dbScript{bare: bare, execErr: execErr, recordedExec: calls}.open()
	if s == nil {
		return nil
	}
	if db, ok := s.db.(*mockDB); ok {
		db.execFn = func(_ context.Context, query string, args ...any) (pgconn.CommandTag, error) {
			*calls = append(*calls, execCall{query: query, args: args})
			if execErr != nil {
				return pgconn.CommandTag{}, execErr
			}
			return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", rowsAffected)), nil
		}
	}
	return s
}

func TestUpdateChunkActiveStep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		bare         *bareStore
		chunkID      string
		activeStep   string
		rowsAffected int64
		execErr      error
		wantErr      bool
		wantErrIs    error
		wantExecs    int
	}{
		{name: "nil receiver errors", bare: nilReceiver, chunkID: "c1", activeStep: "Running tests", wantErr: true},
		{name: "nil db errors", bare: nilDB, chunkID: "c1", activeStep: "Running tests", wantErr: true},
		{name: "empty chunk id errors", chunkID: "   ", activeStep: "Running tests", wantErr: true},
		{name: "missing chunk returns not found", chunkID: "c-404", activeStep: "Running tests", rowsAffected: 0, wantErr: true, wantErrIs: model.ErrChunkNotFound, wantExecs: 1},
		{name: "exec error propagates", chunkID: "c1", activeStep: "Running tests", execErr: errors.New("exec down"), wantErr: true, wantExecs: 1},
		{name: "success updates active step", chunkID: " c1 ", activeStep: "  Running tests  ", rowsAffected: 1, wantExecs: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls []execCall
			s := newActiveStepStore(tc.bare, tc.rowsAffected, tc.execErr, &calls)
			err := s.UpdateChunkActiveStep(context.Background(), tc.chunkID, tc.activeStep)
			assertActiveStepResult(t, err, tc.wantErrIs, tc.wantErr, calls, tc.wantExecs, tc.chunkID, tc.activeStep)
		})
	}
}
