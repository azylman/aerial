package build

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

// verdictFaults fails GetBuild from call failFrom (0 never) and
// CompleteActionChunk with completeErr.
func verdictFaults(failFrom int, completeErr error) map[string]error {
	errs := map[string]error{"CompleteActionChunk": completeErr}
	if failFrom > 0 {
		errs["GetBuild"] = errors.New("postgres unavailable")
	}
	return errs
}

type completeChunkCase struct {
	name             string
	noStore          bool
	buildStatus      string
	chunks           []model.VanadisChunk
	req              CompleteChunkRequest
	calls            int
	getBuildFailFrom int
	completeErr      error
	want             CompleteChunkResponse
	wantErrText      string
	wantTerminal     bool
	wantRetriable    bool
	wantChunk        string
	wantBuild        string
	wantWidgetSyncs  int
	wantEvent        string
}

func TestBuildObject_CompleteChunk(t *testing.T) {
	t.Parallel()
	running := model.VanadisChunk{ID: "c1", BuildID: "b1", ChunkIndex: 1, Mode: "action", Status: "running"}
	opened := model.VanadisChunk{ID: "c2", BuildID: "b1", ChunkIndex: 2, Mode: "pr", Status: "pr_opened", PRNumber: 7}
	done := model.VanadisChunk{ID: "c0", BuildID: "b1", ChunkIndex: 0, Mode: "action", Status: "completed"}
	verdict := CompleteChunkRequest{BuildID: "b1", ChunkID: "c1", DispatchID: "vanadis-c1-turn-0", Summary: "Verified live.\nAll checks green."}
	tests := []completeChunkCase{
		{name: "verdict completes running chunk without card banner", buildStatus: "running", chunks: []model.VanadisChunk{done, running, opened}, req: verdict, calls: 1, want: CompleteChunkResponse{Status: "completed", BuildID: "b1", ChunkID: "c1", Completed: true}, wantChunk: "completed", wantBuild: "running", wantWidgetSyncs: 2, wantEvent: "aerial.events.vanadis_chunk.completed"},
		{name: "last verdict completes build", buildStatus: "running", chunks: []model.VanadisChunk{done, running}, req: verdict, calls: 1, want: CompleteChunkResponse{Status: "completed", BuildID: "b1", ChunkID: "c1", Completed: true}, wantChunk: "completed", wantBuild: "completed", wantWidgetSyncs: 1, wantEvent: "aerial.events.vanadis_chunk.completed"},
		{name: "repeat verdict reports already completed", buildStatus: "running", chunks: []model.VanadisChunk{done, running, opened}, req: verdict, calls: 2, want: CompleteChunkResponse{Status: "already_completed", BuildID: "b1", ChunkID: "c1", Completed: true}, wantChunk: "completed", wantBuild: "running", wantWidgetSyncs: 2, wantEvent: "aerial.events.vanadis_chunk.completed"},
		{name: "padded fields are trimmed", buildStatus: "running", chunks: []model.VanadisChunk{done, running, opened}, calls: 1, req: CompleteChunkRequest{BuildID: " b1 ", ChunkID: " c1 ", DispatchID: " vanadis-c1-turn-0 ", Summary: "  ok  "}, want: CompleteChunkResponse{Status: "completed", BuildID: "b1", ChunkID: "c1", Completed: true}, wantChunk: "completed", wantBuild: "running", wantWidgetSyncs: 2, wantEvent: "aerial.events.vanadis_chunk.completed"},
		{name: "missing authority", noStore: true, req: verdict, calls: 1, wantTerminal: true},
		{name: "build key mismatch", buildStatus: "running", chunks: []model.VanadisChunk{running}, calls: 1, req: CompleteChunkRequest{BuildID: "b2", ChunkID: "c1", DispatchID: "vanadis-c1-turn-0", Summary: "ok"}, wantErrText: "invalid vanadis build input", wantTerminal: true, wantChunk: "running", wantBuild: "running"},
		{name: "blank dispatch", buildStatus: "running", chunks: []model.VanadisChunk{running}, calls: 1, req: CompleteChunkRequest{BuildID: "b1", ChunkID: "c1", DispatchID: " ", Summary: "ok"}, wantErrText: "invalid vanadis build input", wantTerminal: true, wantChunk: "running", wantBuild: "running"},
		{name: "blank summary", buildStatus: "running", chunks: []model.VanadisChunk{running}, calls: 1, req: CompleteChunkRequest{BuildID: "b1", ChunkID: "c1", DispatchID: "vanadis-c1-turn-0", Summary: "  "}, wantErrText: "invalid vanadis build input", wantTerminal: true, wantChunk: "running", wantBuild: "running"},
		{name: "summary over limit", buildStatus: "running", chunks: []model.VanadisChunk{running}, calls: 1, req: CompleteChunkRequest{BuildID: "b1", ChunkID: "c1", DispatchID: "vanadis-c1-turn-0", Summary: strings.Repeat("é", 4001)}, wantErrText: "invalid vanadis build input", wantTerminal: true, wantChunk: "running", wantBuild: "running"},
		{name: "chunk outside build", buildStatus: "running", chunks: []model.VanadisChunk{done}, req: verdict, calls: 1, wantErrText: "invalid vanadis build input", wantTerminal: true, wantBuild: "running"},
		{name: "pr mode chunk refused", buildStatus: "running", chunks: []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "pr", Status: "running"}}, req: verdict, calls: 1, wantErrText: "invalid vanadis build input", wantTerminal: true, wantChunk: "running", wantBuild: "running"},
		{name: "stale dispatch conflicts", buildStatus: "running", chunks: []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "action", Status: "running", StallNudges: 1}}, req: verdict, calls: 1, wantErrText: "vanadis build state conflict", wantTerminal: true, wantChunk: "running", wantBuild: "running"},
		{name: "failed chunk conflicts", buildStatus: "failed", chunks: []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "action", Status: "failed"}}, req: verdict, calls: 1, wantErrText: "vanadis build state conflict", wantTerminal: true, wantChunk: "failed", wantBuild: "failed"},
		{name: "repair pr in flight conflicts", buildStatus: "running", chunks: []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "action", Status: "deploying", PRNumber: 9}}, req: verdict, calls: 1, wantErrText: "repair PR not deployed yet", wantTerminal: true, wantChunk: "deploying", wantBuild: "running"},
		{name: "verdict completes chunk after repair deployed", buildStatus: "running", chunks: []model.VanadisChunk{done, {ID: "c1", BuildID: "b1", ChunkIndex: 1, Mode: "action", Status: "running", PRNumber: 9}}, req: verdict, calls: 1, want: CompleteChunkResponse{Status: "completed", BuildID: "b1", ChunkID: "c1", Completed: true}, wantChunk: "completed", wantBuild: "completed", wantWidgetSyncs: 1, wantEvent: "aerial.events.vanadis_chunk.completed"},
		{name: "store read error retries", buildStatus: "running", chunks: []model.VanadisChunk{running}, req: verdict, calls: 1, getBuildFailFrom: 1, wantRetriable: true, wantChunk: "running", wantBuild: "running"},
		{name: "completion write error retries", buildStatus: "running", chunks: []model.VanadisChunk{running}, req: verdict, calls: 1, completeErr: errors.New("tx aborted"), wantRetriable: true, wantChunk: "running", wantBuild: "running"},
		{name: "transition read error after verdict", buildStatus: "running", chunks: []model.VanadisChunk{done, running, opened}, req: verdict, calls: 1, getBuildFailFrom: 2, wantRetriable: true, wantChunk: "completed", wantBuild: "running"},
		{name: "effects read error after transition", buildStatus: "running", chunks: []model.VanadisChunk{done, running, opened}, req: verdict, calls: 1, getBuildFailFrom: 4, wantRetriable: true, wantChunk: "completed", wantBuild: "running", wantWidgetSyncs: 1, wantEvent: "aerial.events.vanadis_chunk.completed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := &fakeStore{builds: []model.VanadisBuild{{ID: "b1", ThreadID: "th-1", Status: tc.buildStatus, Quiet: true}}, chunks: slices.Clone(tc.chunks), errs: verdictFaults(tc.getBuildFailFrom, tc.completeErr), failFrom: map[string]int{"GetBuild": tc.getBuildFailFrom}}
			widgetSyncs := 0
			eri := &mockEriClient{widgetFn: func(_ context.Context, _ executor.StatusWidgetRequest) (string, error) {
				widgetSyncs++
				return "w1", nil
			}}
			bus := &mockBusExecutor{}
			var authority store.VanadisStore = st
			if tc.noStore {
				authority = nil
			}
			bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return newFakeObjectRuntime("b1") }).WithAuthority(authority, executor.NewExecutor(t.TempDir(), eri, bus, "", "azylman", nil))
			var got CompleteChunkResponse
			var err error
			for range tc.calls {
				got, err = bo.CompleteChunk(nil, tc.req)
			}
			assertCompleteChunk(t, tc, got, err, st, eri, bus, widgetSyncs)
		})
	}
}

func assertCompleteChunk(t *testing.T, tc completeChunkCase, got CompleteChunkResponse, err error, st *fakeStore, eri *mockEriClient, bus *mockBusExecutor, widgetSyncs int) {
	t.Helper()
	wantErr := tc.wantTerminal || tc.wantRetriable
	if (err != nil) != wantErr || got != tc.want {
		t.Fatalf("got=%+v err=%v, want %+v (err=%v)", got, err, tc.want, wantErr)
	}
	if err != nil && restate.IsTerminalError(err) != tc.wantTerminal {
		t.Fatalf("terminal=%v, want %v: %v", restate.IsTerminalError(err), tc.wantTerminal, err)
	}
	if tc.wantErrText != "" && !strings.Contains(err.Error(), tc.wantErrText) {
		t.Fatalf("err=%v, want %q", err, tc.wantErrText)
	}
	if c := st.chunkSnapshot("c1").Status; c != tc.wantChunk {
		t.Fatalf("chunk status=%q, want %q", c, tc.wantChunk)
	}
	if b := st.buildSnapshot("b1").Status; b != tc.wantBuild {
		t.Fatalf("build status=%q, want %q", b, tc.wantBuild)
	}
	if widgetSyncs != tc.wantWidgetSyncs {
		t.Fatalf("widgetSyncs=%d, want %d", widgetSyncs, tc.wantWidgetSyncs)
	}
	if eri.LastWidget != nil && eri.LastWidget.Banner != "" {
		t.Fatalf("widget banner=%q, want empty", eri.LastWidget.Banner)
	}
	if bus.lastSubj != tc.wantEvent {
		t.Fatalf("event=%q, want %q", bus.lastSubj, tc.wantEvent)
	}
}
