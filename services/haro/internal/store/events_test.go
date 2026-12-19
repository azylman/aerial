package store

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/haro/internal/model"
)

func handleMockEntityStatus(w http.ResponseWriter, key, id string, mockMap map[string]string) {
	if strings.HasSuffix(id, "-500") {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if strings.HasSuffix(id, "-badjson") {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{bad-json"))
		return
	}
	if st, ok := mockMap[id]; ok {
		payload := map[string]any{key: map[string]string{"status": st}}
		if key == "chunk" {
			payload["build"] = map[string]string{"status": "running"}
		}
		httpkit.WriteJSON(w, http.StatusOK, payload)
		return
	}
	http.Error(w, "not found", http.StatusNotFound)
}

// vanadisStatusServer serves /builds/<id> and /chunks/<id> status lookups and records the last
// Authorization header. Ids ending in -500 or -badjson return an error status or a broken body.
type vanadisStatusServer struct {
	URL      string
	mu       sync.Mutex
	lastAuth string
}

func (s *vanadisStatusServer) LastAuth() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAuth
}

// newVanadisStatusServer starts the fake and points the package's Vanadis URL at it until cleanup.
func newVanadisStatusServer(t *testing.T) *vanadisStatusServer {
	t.Helper()
	builds := map[string]string{"b-running": "running", "b-completed": "completed", "b-failed": "failed", "b-cancelled": "cancelled", "b-canceled": "canceled"}
	chunks := map[string]string{"c-pending": "pending", "c-merged": "merged", "c-completed": "completed", "c-failed": "failed"}
	s := &vanadisStatusServer{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.lastAuth = r.Header.Get("Authorization")
		s.mu.Unlock()
		if after, ok := strings.CutPrefix(r.URL.Path, "/builds/"); ok {
			handleMockEntityStatus(w, "build", after, builds)
			return
		}
		if after, ok := strings.CutPrefix(r.URL.Path, "/chunks/"); ok {
			handleMockEntityStatus(w, "chunk", after, chunks)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	s.URL = ts.URL
	setVanadisTestURL(t, ts.URL)
	return s
}

// closedVanadisURL in a row's vanadisURL expands to the URL of a server that was started and closed,
// so the lookup gets connection refused without a fixed port.
const closedVanadisURL = "{closed}"

func newClosedVanadisURL(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.NotFoundHandler())
	ts.Close()
	return ts.URL
}

func setVanadisTestURL(t *testing.T, u string) {
	t.Helper()
	old := GetVanadisURL()
	SetVanadisURL(u)
	t.Cleanup(func() { SetVanadisURL(old) })
}

func setVanadisTestToken(t *testing.T, token string) {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte(token), 0o600), "failed to write mock token file")
	oldTS := GetVanadisTokenSource()
	SetVanadisTokenPath(tokenPath)
	t.Cleanup(func() { SetVanadisTokenSource(oldTS) })
}

func TestValidateLiveEventTarget(t *testing.T) {
	db := openStoreTestDB(t)
	ctx := context.Background()
	tests := []struct {
		name            string
		source          string
		target          string
		token           string
		vanadisURL      string
		noVanadis       bool
		wantAuth        string
		wantErr         bool
		wantErrContains string
	}{
		{name: "vanadis_build running", source: "vanadis_build", target: "b-running"},
		{name: "vanadis_build bearer auth", source: "vanadis_build", target: "b-running", token: "mock-token-build", wantAuth: "Bearer mock-token-build"},
		{name: "vanadis_build completed", source: "vanadis_build", target: "b-completed", wantErr: true},
		{name: "vanadis_build failed", source: "vanadis_build", target: "b-failed", wantErr: true},
		{name: "vanadis_build cancelled", source: "vanadis_build", target: "b-cancelled", wantErr: true},
		{name: "vanadis_build canceled", source: "vanadis_build", target: "b-canceled", wantErr: true},
		{name: "vanadis_build not found", source: "vanadis_build", target: "b-missing", wantErr: true},
		{name: "vanadis_build 500 error", source: "vanadis_build", target: "b-500", wantErr: true},
		{name: "vanadis_build bad json", source: "vanadis_build", target: "b-badjson", wantErr: true},
		{name: "vanadis_chunk pending", source: "vanadis_chunk", target: "c-pending"},
		{name: "vanadis_chunk bearer auth", source: "vanadis_chunk", target: "c-pending", token: "mock-token-chunk", wantAuth: "Bearer mock-token-chunk"},
		{name: "vanadis_chunk merged", source: "vanadis_chunk", target: "c-merged", wantErr: true},
		{name: "vanadis_chunk completed", source: "vanadis_chunk", target: "c-completed", wantErr: true},
		{name: "vanadis_chunk failed", source: "vanadis_chunk", target: "c-failed", wantErr: true},
		{name: "vanadis_chunk not found", source: "vanadis_chunk", target: "c-missing", wantErr: true},
		{name: "vanadis_chunk 500 error", source: "vanadis_chunk", target: "c-500", wantErr: true},
		{name: "vanadis_chunk bad json", source: "vanadis_chunk", target: "c-badjson", wantErr: true},
		{name: "empty target", source: "vanadis_build", target: "   ", wantErr: true},
		{name: "other source flux", source: "flux", target: "example-org/repo"},
		{name: "other source github", source: "github", target: "example-org/repo:main"},
		{name: "other source nomad", source: "nomad", target: "app-alpha"},
		{name: "vanadis URL not configured build", source: "vanadis_build", target: "b-running", noVanadis: true, wantErr: true, wantErrContains: "vanadis URL is not configured"},
		{name: "vanadis URL not configured chunk", source: "vanadis_chunk", target: "c-pending", noVanadis: true, wantErr: true, wantErrContains: "vanadis URL is not configured"},
		{name: "vanadis unreachable build", source: "vanadis_build", target: "b-running", vanadisURL: closedVanadisURL, wantErr: true, wantErrContains: "failed to query"},
		{name: "vanadis malformed URL build", source: "vanadis_build", target: "b-running", vanadisURL: "://bad-url", wantErr: true, wantErrContains: "create vanadis build request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newVanadisStatusServer(t)
			if tc.token != "" {
				setVanadisTestToken(t, tc.token)
			}
			if tc.vanadisURL != "" || tc.noVanadis {
				setVanadisTestURL(t, strings.ReplaceAll(tc.vanadisURL, closedVanadisURL, newClosedVanadisURL(t)))
			}
			err := ValidateLiveEventTarget(ctx, db, tc.source, tc.target)
			if tc.wantErr {
				require.Error(t, err, "ValidateLiveEventTarget(%q, %q)", tc.source, tc.target)
			} else {
				require.NoError(t, err, "ValidateLiveEventTarget(%q, %q)", tc.source, tc.target)
			}
			if tc.wantErrContains != "" {
				require.ErrorContains(t, err, tc.wantErrContains, "ValidateLiveEventTarget(%q, %q)", tc.source, tc.target)
			}
			if tc.wantAuth != "" {
				require.Equal(t, tc.wantAuth, srv.LastAuth(), "ValidateLiveEventTarget(%q, %q) auth header", tc.source, tc.target)
			}
		})
	}
}

func seedEventTriggers(ctx context.Context, t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC()
	triggers := []model.EventTrigger{
		{ID: "et-1", ChannelID: "111111111111111111", Source: "flux", Target: "example-org/repo", EventType: "sync_success", Prompt: "Flux sync finished", Effort: "low", CreatedAt: now},
		{ID: "et-2", ChannelID: "222222222222222222", Source: "vanadis_build", Target: "b-running", EventType: "completed", Prompt: "Build completed", CreatedAt: now},
		{ID: "et-3", ChannelID: "111111111111111111", Source: "nomad", Target: "app-alpha", EventType: "deploy_success", Prompt: "App deployed", CreatedAt: now},
		{ID: "et-4", ChannelID: "111111111111111111", Source: "nomad", Target: "app-alpha", EventType: "deploy_success", Prompt: "App deployed with defaults", Effort: "invalid-effort"},
		{ID: "et-5", ChannelID: "111111111111111111", Source: "camera", Target: "garage", EventType: "person_arrived", Prompt: "Standing camera watch garage", Effort: "medium", CreatedAt: now, Persistent: true},
		{ID: "et-6", ChannelID: "111111111111111111", Source: "camera", Target: "garage", EventType: "person_arrived", Prompt: "One-shot camera watch", Effort: "low", CreatedAt: now.Add(time.Second)},
	}
	for i, trig := range triggers {
		require.NoError(t, InsertEventTrigger(ctx, db, trig), "InsertEventTrigger %d failed", i+1)
	}
}

func TestListEventTriggersByChannel(t *testing.T) {
	db := openStoreTestDB(t)
	ctx := context.Background()
	seedEventTriggers(ctx, t, db)
	tests := []struct {
		name      string
		channelID string
		wantCount int
	}{
		{"list all", "", 6},
		{"list channel 1", "111111111111111111", 5},
		{"list channel 2", "222222222222222222", 1},
		{"list non-existent channel", "999999999999999999", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ListEventTriggers(ctx, db, tc.channelID)
			require.NoError(t, err, "ListEventTriggers")
			require.Len(t, res, tc.wantCount, "ListEventTriggers count")
		})
	}
}

// TestDeleteEventTrigger rows run in order against one database ("already deleted" follows "existing").
func TestDeleteEventTrigger(t *testing.T) {
	db := openStoreTestDB(t)
	ctx := context.Background()
	seedEventTriggers(ctx, t, db)
	tests := []struct {
		name       string
		id         string
		wantDelete bool
		wantErr    bool
	}{
		{"delete existing", "et-1", true, false},
		{"delete already deleted", "et-1", false, false},
		{"delete non-existent", "et-missing", false, false},
		{"delete empty id", "", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			deleted, err := DeleteEventTrigger(ctx, db, tc.id)
			if tc.wantErr {
				require.Error(t, err, "DeleteEventTrigger(%q)", tc.id)
			} else {
				require.NoError(t, err, "DeleteEventTrigger(%q)", tc.id)
			}
			require.Equal(t, tc.wantDelete, deleted, "DeleteEventTrigger(%q) deleted", tc.id)
		})
	}
}

func TestDeleteScheduleEventTrigger(t *testing.T) {
	db := openStoreTestDB(t)
	ctx := context.Background()
	seedEventTriggers(ctx, t, db)
	tests := []struct {
		name       string
		id         string
		wantDelete bool
	}{
		{"delete trigger via DeleteSchedule", "et-2", true},
		{"delete non-existent via DeleteSchedule", "et-missing-2", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			deleted, err := DeleteSchedule(ctx, db, tc.id)
			require.NoError(t, err, "DeleteSchedule")
			require.Equal(t, tc.wantDelete, deleted, "DeleteSchedule deleted")
		})
	}
}

func TestInsertEventTriggerErrors(t *testing.T) {
	tests := []struct {
		name    string
		trigger model.EventTrigger
		nilDB   bool
		wantErr string
	}{
		{"nil db errors", model.EventTrigger{ID: "e-1"}, true, "database is nil"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			database := db
			if tc.nilDB {
				database = nil
			}
			err := InsertEventTrigger(context.Background(), database, tc.trigger)
			assert.ErrorContains(t, err, tc.wantErr, "InsertEventTrigger")
		})
	}
}

func TestListEventTriggersErrors(t *testing.T) {
	tests := []struct {
		name      string
		channelID string
		nilDB     bool
		dropTable bool
		wantErr   string
	}{
		{"nil db errors", "", true, false, "database is nil"},
		{"missing table fails query", "", false, true, `relation "event_triggers" does not exist`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			if tc.dropTable {
				_, err := db.ExecContext(ctx, `DROP TABLE event_triggers`)
				require.NoError(t, err, "drop table")
			}
			database := db
			if tc.nilDB {
				database = nil
			}
			_, err := ListEventTriggers(ctx, database, tc.channelID)
			assert.ErrorContains(t, err, tc.wantErr, "ListEventTriggers")
		})
	}
}

func TestGetEventTrigger_Errors(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	_ = db.Close()
	_, err := GetEventTrigger(context.Background(), db, "et-1")
	assert.Error(t, err, "expected error on closed db")
	_, err = GetEventTrigger(context.Background(), nil, "et-1")
	assert.Error(t, err, "expected error on nil db")
	db2 := openStoreTestDB(t)
	_, err = GetEventTrigger(context.Background(), db2, "")
	assert.Error(t, err, "expected error on empty id")
}

func TestQueryMatchingEventTriggers_Errors(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	_ = db.Close()
	_, err := QueryMatchingEventTriggers(context.Background(), db, "source", []string{"target"}, "type")
	assert.Error(t, err, "expected error on closed db")
	_, err = QueryMatchingEventTriggers(context.Background(), nil, "source", []string{"target"}, "type")
	assert.Error(t, err, "expected error on nil db")
	db2 := openStoreTestDB(t)
	res, err := QueryMatchingEventTriggers(context.Background(), db2, "", nil, "")
	assert.NoError(t, err, "expected nil err on empty filter")
	assert.Nil(t, res, "expected nil result on empty filter")
}

func TestConsumeEventTrigger_Errors(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	_ = db.Close()
	_, err := ConsumeEventTrigger(context.Background(), db, "et-1")
	assert.Error(t, err, "expected error on closed db")
	_, err = ConsumeEventTrigger(context.Background(), nil, "et-1")
	assert.Error(t, err, "expected error on nil db")
	db2 := openStoreTestDB(t)
	_, err = ConsumeEventTrigger(context.Background(), db2, "")
	assert.Error(t, err, "expected error on empty id")
}

func TestValidateLiveEventTarget_NilDB(t *testing.T) {
	t.Parallel()
	assert.Error(t, ValidateLiveEventTarget(context.Background(), nil, "flux", "target"), "expected error on nil db")
}

func TestBuildEventTriggerFilterArgs(t *testing.T) {
	tests := []struct {
		name             string
		source           string
		targets          []string
		eventType        string
		wantPlaceholders string
		wantArgs         []any
		wantOK           bool
	}{
		{"empty source rejects", "", []string{"garage"}, "person_arrived", "", nil, false},
		{"empty event type rejects", "camera", []string{"garage"}, "", "", nil, false},
		{"nil targets rejects", "camera", nil, "person_arrived", "", nil, false},
		{"blank targets reject", "camera", []string{"", "   "}, "person_arrived", "", nil, false},
		{"single target builds", "camera", []string{"garage"}, "person_arrived", "$3", []any{"camera", "person_arrived", "garage"}, true},
		{"trims lowercases dedups", "Camera", []string{" garage ", "garage", "", "driveway"}, " Person_Arrived ", "$3, $4", []any{"camera", "person_arrived", "garage", "driveway"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			placeholders, args, ok := BuildEventTriggerFilterArgs(tc.source, tc.targets, tc.eventType)
			assert.Equal(t, tc.wantPlaceholders, placeholders, "BuildEventTriggerFilterArgs(%q, %q, %q) placeholders", tc.source, tc.targets, tc.eventType)
			assert.Equal(t, tc.wantArgs, args, "BuildEventTriggerFilterArgs(%q, %q, %q) args", tc.source, tc.targets, tc.eventType)
			assert.Equal(t, tc.wantOK, ok, "BuildEventTriggerFilterArgs(%q, %q, %q) ok", tc.source, tc.targets, tc.eventType)
		})
	}
}

func TestVanadisURL_Precedence(t *testing.T) {
	oldVanadis := GetVanadisURL()
	defer SetVanadisURL(oldVanadis)

	tests := []struct {
		name    string
		setURL  string
		wantURL string
	}{
		{"trailing slash stripped from explicit", "http://explicit.vanadis/api/", "http://explicit.vanadis/api"},
		{"empty when not configured", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			SetVanadisURL(tc.setURL)
			got := GetVanadisURL()
			assert.Equal(t, tc.wantURL, got, "GetVanadisURL()")
		})
	}
}

func seedGetEventTriggerTest(ctx context.Context, t *testing.T, db *sql.DB, id, agent string, updated bool, now time.Time) {
	t.Helper()
	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: id, ChannelID: "ch", Source: "flux", Target: "t", EventType: "ev", Prompt: "p", CreatedAt: now, Agent: agent}), "InsertEventTrigger")
	if updated {
		_, err := db.ExecContext(ctx, "UPDATE event_triggers SET updated_at = CURRENT_TIMESTAMP WHERE id = $1", id)
		require.NoError(t, err, "set updated_at")
	}
}

func checkGetEventTriggerResult(t *testing.T, trig *model.EventTrigger, wantAgent string, wantUpdated bool) {
	t.Helper()
	assert.Equal(t, wantAgent, trig.Agent, "trig.Agent")
	if wantUpdated && assert.NotNil(t, trig.UpdatedAt, "trig.UpdatedAt") {
		assert.False(t, trig.UpdatedAt.IsZero(), "trig.UpdatedAt = %v, want valid timestamp", trig.UpdatedAt)
	}
}

func TestGetEventTrigger(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		name        string
		id          string
		seed        bool
		seedUpdated bool
		seedAgent   string
		nilDB       bool
		wantAgent   string
		wantUpdated bool
		wantErr     string
	}{
		{name: "found trigger", id: "et-found", seed: true, seedAgent: "agent-alpha", wantAgent: "agent-alpha"},
		{name: "trigger with db updated_at read back", id: "et-updated", seed: true, seedUpdated: true, seedAgent: "aerial", wantAgent: "aerial", wantUpdated: true},
		{name: "empty id errors", id: "   ", wantErr: "id cannot be empty"},
		{name: "nil db errors", id: "et-1", nilDB: true, wantErr: "database is nil"},
		{name: "not found trigger", id: "et-missing", wantErr: `event watch "et-missing" not found`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			if tc.seed {
				seedGetEventTriggerTest(ctx, t, db, tc.id, tc.seedAgent, tc.seedUpdated, now)
			}
			database := db
			if tc.nilDB {
				database = nil
			}
			trig, err := GetEventTrigger(ctx, database, tc.id)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "GetEventTrigger")
				return
			}
			require.NoError(t, err, "GetEventTrigger")
			checkGetEventTriggerResult(t, trig, tc.wantAgent, tc.wantUpdated)
		})
	}
}

func TestListEventTriggers_MultiAgent(t *testing.T) {
	now := time.Now().UTC()
	db := openStoreTestDB(t)
	ctx := context.Background()

	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: "et-a", ChannelID: "ch", Source: "flux", Target: "t1", EventType: "ev", Prompt: "p1", CreatedAt: now, Agent: "agent-alpha"}), "InsertEventTrigger et-a")
	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: "et-b", ChannelID: "ch", Source: "flux", Target: "t2", EventType: "ev", Prompt: "p2", CreatedAt: now, Agent: "agent-beta"}), "InsertEventTrigger et-b")

	tests := []struct {
		name        string
		agentFilter string
		wantCount   int
	}{
		{"filter agent-alpha", "agent-alpha", 1},
		{"filter agent-beta", "agent-beta", 1},
		{"wildcard all", "*", 2},
		{"empty all", "", 2},
		{"non-existent", "agent-none", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ListEventTriggers(ctx, db, "ch", tc.agentFilter)
			require.NoError(t, err, "ListEventTriggers")
			assert.Len(t, got, tc.wantCount, "ListEventTriggers count")
		})
	}
}

func TestQueryMatchingEventTriggers(t *testing.T) {
	now := time.Now().UTC()
	db := openStoreTestDB(t)
	ctx := context.Background()

	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: "et-q1", ChannelID: "ch", Source: "flux", Target: "t1", EventType: "sync_success", Prompt: "p1", CreatedAt: now}), "InsertEventTrigger et-q1")
	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: "et-q2", ChannelID: "ch", Source: "flux", Target: "t2", EventType: "sync_success", Prompt: "p2", CreatedAt: now, Persistent: true}), "InsertEventTrigger et-q2")

	tests := []struct {
		name      string
		nilDB     bool
		source    string
		targets   []string
		eventType string
		wantCount int
		wantErr   bool
	}{
		{name: "matching single target", source: "flux", targets: []string{"t1"}, eventType: "sync_success", wantCount: 1},
		{name: "matching multiple targets", source: "flux", targets: []string{"t1", "t2"}, eventType: "sync_success", wantCount: 2},
		{name: "no match", source: "flux", targets: []string{"other"}, eventType: "sync_success", wantCount: 0},
		{name: "empty targets", source: "flux", targets: nil, eventType: "sync_success", wantCount: 0},
		{name: "nil db errors", nilDB: true, source: "flux", targets: []string{"t1"}, eventType: "sync_success", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			database := db
			if tc.nilDB {
				database = nil
			}
			got, err := QueryMatchingEventTriggers(ctx, database, tc.source, tc.targets, tc.eventType)
			if tc.wantErr {
				require.Error(t, err, "QueryMatchingEventTriggers()")
				return
			}
			require.NoError(t, err, "QueryMatchingEventTriggers()")
			assert.Len(t, got, tc.wantCount, "triggers")
		})
	}
}

func TestConsumeEventTrigger(t *testing.T) {
	now := time.Now().UTC()
	db := openStoreTestDB(t)
	ctx := context.Background()

	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: "et-c1", ChannelID: "ch", Source: "flux", Target: "t1", EventType: "sync_success", Prompt: "p1", CreatedAt: now}), "InsertEventTrigger et-c1")
	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: "et-c2", ChannelID: "ch", Source: "flux", Target: "t2", EventType: "sync_success", Prompt: "p2", CreatedAt: now, Persistent: true}), "InsertEventTrigger et-c2")

	tests := []struct {
		name        string
		nilDB       bool
		id          string
		wantSuccess bool
		wantErr     bool
	}{
		{name: "consume non-persistent deletes trigger", id: "et-c1", wantSuccess: true},
		{name: "consuming already consumed returns false", id: "et-c1", wantSuccess: false},
		{name: "consume persistent leaves trigger untouched", id: "et-c2", wantSuccess: false},
		{name: "non-existent trigger returns false", id: "non-existent", wantSuccess: false},
		{name: "empty id returns error", id: "   ", wantErr: true},
		{name: "nil db returns error", nilDB: true, id: "et-c2", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			database := db
			if tc.nilDB {
				database = nil
			}
			ok, err := ConsumeEventTrigger(ctx, database, tc.id)
			if tc.wantErr {
				require.Error(t, err, "ConsumeEventTrigger()")
				return
			}
			require.NoError(t, err, "ConsumeEventTrigger()")
			assert.Equal(t, tc.wantSuccess, ok, "ConsumeEventTrigger()")
		})
	}
}

func TestEventTrigger_ToolProfileRoundTrip(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()

	trig := model.EventTrigger{
		ID:          "et-profile-1",
		Agent:       "aerial",
		ChannelID:   "1562847268833337377",
		Source:      "x",
		Target:      "main",
		EventType:   "mention",
		Prompt:      "triage mention",
		Effort:      model.EffortLow,
		CreatedAt:   now,
		Persistent:  true,
		Silent:      true,
		ToolProfile: " readonly_social ",
	}
	require.NoError(t, InsertEventTrigger(ctx, db, trig))

	got, err := GetEventTrigger(ctx, db, "et-profile-1")
	require.NoError(t, err)
	assert.Equal(t, "readonly_social", got.ToolProfile)

	listed, err := ListEventTriggers(ctx, db, "1562847268833337377", "aerial")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "readonly_social", listed[0].ToolProfile)

	matched, err := QueryMatchingEventTriggers(ctx, db, "x", []string{"main"}, "mention")
	require.NoError(t, err)
	require.Len(t, matched, 1)
	assert.Equal(t, "readonly_social", matched[0].ToolProfile)

	got.ToolProfile = "triage-v2"
	require.NoError(t, UpdateEventTrigger(ctx, db, *got))
	updated, err := GetEventTrigger(ctx, db, "et-profile-1")
	require.NoError(t, err)
	assert.Equal(t, "triage-v2", updated.ToolProfile)
}
