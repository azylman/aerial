package buildplan

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
)

var (
	jsonCreatedAt = time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	jsonUpdatedAt = time.Date(2026, 11, 21, 11, 30, 0, 0, time.UTC)
)

const fullChunkJSON = `{"id":"c1","build_id":"build-1","chunk_index":2,"mode":"pr","repo":"aerial",` +
	`"title":"T","instructions":"do it","target_files":["a.go"],"target_symbols":["Sym"],"effort":"low",` +
	`"acceptance_criteria":["green"],"status":"merged","active_step":"running tests","pr_number":42,"stall_nudges":1,"depends_on":["c0"],` +
	`"ci_fail_count":3,"ci_checks":{"test":"success"},"head_sha":"h1","remediated_sha":"r1","merge_sha":"m1",` +
	`"rollout_state":{"expected_jobs":["eri"],"started_jobs":["eri"],"deployed_jobs":["eri"],` +
	`"job_states":{"eri":"deployed"}},"banner":"b",` +
	`"started_at":"2026-11-21T10:00:00Z",` +
	`"completed_at":"2026-11-21T11:30:00Z","created_at":"2026-11-21T10:00:00Z","updated_at":"2026-11-21T11:30:00Z"}`

const zeroChunkJSON = `{"id":"","build_id":"","chunk_index":0,"mode":"","title":"","instructions":"",` +
	`"target_files":null,"target_symbols":null,"effort":"","acceptance_criteria":null,"status":"",` +
	`"depends_on":null,"ci_fail_count":0,"started_at":"0001-01-01T00:00:00Z","completed_at":"0001-01-01T00:00:00Z",` +
	`"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}`

func assertJSONRoundTrip[T any](t *testing.T, val T, wantJSON string) {
	t.Helper()
	got, err := json.Marshal(val)
	require.NoError(t, err, "Marshal")
	require.Equal(t, wantJSON, string(got), "Marshal")
	var back T
	require.NoError(t, json.Unmarshal([]byte(wantJSON), &back), "Unmarshal")
	require.Equal(t, val, back, "round trip")
}

func TestVanadisChunkJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		chunk    VanadisChunk
		wantJSON string
	}{
		{
			name: "fully populated",
			chunk: VanadisChunk{
				ID: "c1", BuildID: "build-1", ChunkIndex: 2, Mode: "pr", Repo: "aerial", Title: "T",
				Instructions: "do it", TargetFiles: []string{"a.go"}, TargetSymbols: []string{"Sym"}, Effort: "low",
				AcceptanceCriteria: []string{"green"}, Status: "merged", ActiveStep: "running tests", PRNumber: 42, StallNudges: 1,
				DependsOn: []string{"c0"}, CIFailCount: 3, CIChecks: map[string]string{"test": "success"},
				HeadSHA: "h1", RemediatedSHA: "r1", MergeSHA: "m1",
				RolloutState: &prwire.PRRolloutState{
					ExpectedJobs: []string{"eri"}, StartedJobs: []string{"eri"}, DeployedJobs: []string{"eri"},
					JobStates: map[string]string{"eri": "deployed"},
				},
				Banner:    "b",
				StartedAt: jsonCreatedAt, CompletedAt: jsonUpdatedAt, CreatedAt: jsonCreatedAt, UpdatedAt: jsonUpdatedAt,
			},
			wantJSON: fullChunkJSON,
		},
		{name: "zero value omits omitempty fields", chunk: VanadisChunk{}, wantJSON: zeroChunkJSON},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertJSONRoundTrip(t, tc.chunk, tc.wantJSON)
		})
	}
}

func TestVanadisBuildJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		build    VanadisBuild
		wantJSON string
	}{
		{
			name: "fully populated",
			build: VanadisBuild{
				ID: "build-1", Agent: "beta", ThreadID: "123", Tier: 3, Title: "T",
				Objective: "O", SharedContext: "S", Status: "running", StatusMessageID: "456",
				PrepSteps: []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "Inspect schema"},
					{Stage: progresscard.StageDone, Label: "Draft plan"},
				}, Quiet: true,
				CreatedAt: jsonCreatedAt, UpdatedAt: jsonUpdatedAt,
			},
			wantJSON: `{"id":"build-1","agent":"beta","thread_id":"123","tier":3,"title":"T",` +
				`"objective":"O","shared_context":"S","status":"running","status_message_id":"456",` +
				`"prep_steps":[{"stage":"done","label":"Inspect schema"},{"stage":"done","label":"Draft plan"}],"quiet":true,` +
				`"created_at":"2026-11-21T10:00:00Z","updated_at":"2026-11-21T11:30:00Z"}`,
		},
		{
			name:  "zero value",
			build: VanadisBuild{},
			wantJSON: `{"id":"","thread_id":"","tier":0,"title":"","objective":"","status":"",` +
				`"quiet":false,"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertJSONRoundTrip(t, tc.build, tc.wantJSON)
		})
	}
}

func TestIsValidVanadisChunkID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		id    string
		valid bool
	}{
		{name: "simple", id: "abc", valid: true},
		{name: "complex", id: "Abc-123_XZ", valid: true},
		{name: "padded", id: "  abc  ", valid: true},
		{name: "empty", id: "", valid: false},
		{name: "blank", id: "   ", valid: false},
		{name: "too long", id: strings.Repeat("a", 121), valid: false},
		{name: "max length", id: strings.Repeat("a", 120), valid: true},
		{name: "slash", id: "a/b", valid: false},
		{name: "space", id: "a b", valid: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.valid, IsValidVanadisChunkID(tc.id), "IsValidVanadisChunkID(%q)", tc.id)
		})
	}
}

func TestScopeChunkID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		buildID    string
		rawID      string
		chunkIndex int
		want       string
	}{
		{name: "omitted_id_with_build", buildID: "build-1", rawID: "", chunkIndex: 0, want: "build-1-chunk-1"},
		{name: "omitted_id_nonzero_index", buildID: "build-1", rawID: "", chunkIndex: 2, want: "build-1-chunk-3"},
		{name: "omitted_id_empty_build", buildID: "", rawID: "", chunkIndex: 0, want: "chunk-1"},
		{name: "short_id_scoped", buildID: "build-1", rawID: "step-a", chunkIndex: 0, want: "build-1-step-a"},
		{name: "already_prefixed_idempotent", buildID: "build-1", rawID: "build-1-step-a", chunkIndex: 0, want: "build-1-step-a"},
		{name: "empty_build_preserves_raw", buildID: "", rawID: "step-a", chunkIndex: 0, want: "step-a"},
		{name: "whitespace_trimmed_short_id", buildID: "  build-1  ", rawID: "  step-a  ", chunkIndex: 0, want: "build-1-step-a"},
		{name: "whitespace_trimmed_omitted_id", buildID: "  build-1  ", rawID: "   ", chunkIndex: 1, want: "build-1-chunk-2"},
		{name: "whitespace_trimmed_already_prefixed", buildID: "  build-1  ", rawID: "  build-1-step-a  ", chunkIndex: 0, want: "build-1-step-a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ScopeChunkID(tc.buildID, tc.rawID, tc.chunkIndex), "ScopeChunkID(%q, %q, %d)", tc.buildID, tc.rawID, tc.chunkIndex)
		})
	}
}

func TestGenerateBuildID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, wantPrefix string
		wantParts        int
		wantSuffixLen    int
	}{
		{name: "build-<unix>-<8hex>", wantPrefix: "build-", wantParts: 3, wantSuffixLen: 8},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			id := GenerateBuildID()
			parts := strings.Split(id, "-")
			require.True(t, strings.HasPrefix(id, tc.wantPrefix), "GenerateBuildID() = %q, want prefix %q", id, tc.wantPrefix)
			require.Len(t, parts, tc.wantParts, "GenerateBuildID() = %q", id)
			require.Len(t, parts[len(parts)-1], tc.wantSuffixLen, "GenerateBuildID() = %q", id)
		})
	}
}

func TestNormalizeRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, repo, want string
	}{
		{name: "empty", repo: "", want: ""},
		{name: "trims", repo: "  aerial  ", want: "aerial"},
		{name: "keeps owner", repo: "azylman/aerial", want: "azylman/aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, TrimRepo(tc.repo), "TrimRepo(%q)", tc.repo)
		})
	}
}

func TestNormalizeChunkMode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, raw, want, wantErr string
	}{
		{name: "empty defaults to pr", raw: "", want: "pr"},
		{name: "pr", raw: "pr", want: "pr"},
		{name: "pr case insensitive", raw: "PR", want: "pr"},
		{name: "pr trims", raw: "  pr  ", want: "pr"},
		{name: "action", raw: "action", want: "action"},
		{name: "action mixed case", raw: "Action", want: "action"},
		{name: "invalid", raw: "nope", wantErr: `invalid chunk mode "nope": must be 'pr' or 'action'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeChunkMode(tc.raw)
			assert.Equal(t, tc.want, got, "NormalizeChunkMode(%q)", tc.raw)
			assert.Equal(t, tc.wantErr, errString(err), "NormalizeChunkMode(%q) error", tc.raw)
		})
	}
}

func TestNormalizeChunkEffort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, raw, want, wantErr string
	}{
		{name: "empty defaults to medium", raw: "", want: "medium"},
		{name: "whitespace defaults to medium", raw: "   ", want: "medium"},
		{name: "low", raw: "low", want: "low"},
		{name: "low mixed case", raw: " LOW ", want: "low"},
		{name: "medium", raw: "medium", want: "medium"},
		{name: "medium mixed case", raw: "Medium", want: "medium"},
		{name: "high caps to medium", raw: "high", want: "medium"},
		{name: "high uppercase caps to medium", raw: " HIGH ", want: "medium"},
		{name: "invalid", raw: "bogus", wantErr: `invalid chunk effort "bogus": must be 'low', 'medium', or 'high'`},
		{name: "invalid urgent", raw: "urgent", wantErr: `invalid chunk effort "urgent": must be 'low', 'medium', or 'high'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeChunkEffort(tc.raw)
			assert.Equal(t, tc.want, got, "NormalizeChunkEffort(%q)", tc.raw)
			assert.Equal(t, tc.wantErr, errString(err), "NormalizeChunkEffort(%q) error", tc.raw)
		})
	}
}

func TestValidateChunkModeAndRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		mode, repo     string
		files, symbols []string
		wantErr        string
	}{
		{name: "default mode with repo", mode: "", repo: "aerial"},
		{name: "pr mode valid", mode: "pr", repo: "aerial"},
		{name: "action mode valid", mode: "action"},
		{name: "invalid mode", mode: "invalid", repo: "aerial", wantErr: `chunk[0] invalid chunk mode "invalid": must be 'pr' or 'action'`},
		{name: "pr blank repo", mode: "pr", repo: "   ", wantErr: "chunk[0] repo is required for pr mode"},
		{name: "action with repo", mode: "action", repo: "aerial", wantErr: "chunk[0] action chunk must have empty repo"},
		{name: "action with files", mode: "action", files: []string{"a.go"}, wantErr: "chunk[0] action chunk must not specify target_files"},
		{name: "action with symbols", mode: "action", symbols: []string{"Sym"}, wantErr: "chunk[0] action chunk must not specify target_symbols"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := errString(ValidateChunkModeAndRepo(0, tc.mode, tc.repo, tc.files, tc.symbols))
			assert.Equal(t, tc.wantErr, got, "ValidateChunkModeAndRepo(%q, %q) error", tc.mode, tc.repo)
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestNonNilSlice(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		input    []string
		wantLen  int
		wantVals []string
	}{
		{name: "nil becomes empty", input: nil, wantLen: 0, wantVals: []string{}},
		{name: "empty stays empty", input: []string{}, wantLen: 0, wantVals: []string{}},
		{name: "values preserved", input: []string{"a", "b"}, wantLen: 2, wantVals: []string{"a", "b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NonNilSlice(tc.input)
			require.NotNil(t, got, "NonNilSlice(%v)", tc.input)
			require.Len(t, got, tc.wantLen, "NonNilSlice(%v)", tc.input)
			for i, want := range tc.wantVals {
				assert.Equal(t, want, got[i], "NonNilSlice(%v)[%d]", tc.input, i)
			}
		})
	}
}

func TestResolveChunkRef(t *testing.T) {
	t.Parallel()
	chunks := []VanadisChunk{
		{ID: "chunk-a", ChunkIndex: 0},
		{ID: "chunk-b", ChunkIndex: 1},
		{ID: "10", ChunkIndex: 2},
		{ID: "build-1-scoped", BuildID: "build-1", ChunkIndex: 3},
		{ID: "build-1-ambig", BuildID: "build-1", ChunkIndex: 4},
		{ID: "ambig", BuildID: "build-1", ChunkIndex: 5},
		{ID: "-no-build", BuildID: "", ChunkIndex: 6},
	}
	tests := []struct {
		name     string
		chunks   []VanadisChunk
		chunkRef string
		wantIdx  int
	}{
		{"empty_ref", chunks, "", -1},
		{"whitespace_ref", chunks, "   ", -1},
		{"match_id_exact", chunks, "chunk-a", 0},
		{"match_id_with_whitespace", chunks, "  chunk-b  ", 1},
		{"match_index_string", chunks, "0", 0},
		{"match_index_second", chunks, "1", 1},
		{"match_id_takes_precedence_over_index", chunks, "10", 2},
		{"match_short_id_fallback", chunks, "scoped", 3},
		{"match_short_id_fallback_trimmed", chunks, "  scoped  ", 3},
		{"exact_wins_over_short_id_fallback", chunks, "ambig", 5},
		{"empty_build_id_does_not_match_dash_prefix", chunks, "no-build", -1},
		{"no_match_index_out_of_bounds", chunks, "99", -1},
		{"no_match_unknown_id", chunks, "unknown", -1},
		{"empty_slice", nil, "chunk-a", -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantIdx, ResolveChunkRef(tc.chunks, tc.chunkRef), "ResolveChunkRef()")
		})
	}
}

func TestApplyRawChunkCIChecks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                   string
		raw                    []byte
		wantHead               string
		wantDeployRemediations int
		wantChecks             map[string]string
	}{
		{name: "empty raw", raw: nil},
		{name: "json null", raw: []byte("null")},
		{name: "empty json object", raw: []byte("{}")},
		{
			name:       "valid checks with private fields",
			raw:        []byte(`{"_head_sha":"h1","_merge_queue":"q1","unit-tests":"success"}`),
			wantHead:   "h1",
			wantChecks: map[string]string{"_merge_queue": "q1", "unit-tests": "success"},
		},
		{
			name:                   "positive deploy remediations parsed and stripped",
			raw:                    []byte(`{"_head_sha":"h1","_deploy_remediations":"2","unit-tests":"success"}`),
			wantHead:               "h1",
			wantDeployRemediations: 2,
			wantChecks:             map[string]string{"unit-tests": "success"},
		},
		{
			name:                   "trimmed deploy remediations parsed",
			raw:                    []byte(`{"_deploy_remediations":" 3 "}`),
			wantDeployRemediations: 3,
		},
		{
			name: "zero deploy remediations ignored",
			raw:  []byte(`{"_deploy_remediations":"0"}`),
		},
		{
			name: "negative deploy remediations ignored",
			raw:  []byte(`{"_deploy_remediations":"-1"}`),
		},
		{
			name: "non-numeric deploy remediations ignored",
			raw:  []byte(`{"_deploy_remediations":"abc"}`),
		},
		{name: "malformed json ignored", raw: []byte(`{invalid`)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var c VanadisChunk
			ApplyRawChunkCIChecks(&c, tc.raw)
			assert.Equal(t, tc.wantHead, c.HeadSHA, "HeadSHA")
			assert.Equal(t, tc.wantDeployRemediations, c.DeployRemediationCount, "DeployRemediationCount")
			assert.Equal(t, tc.wantChecks, c.CIChecks, "CIChecks")
		})
	}
}

func TestValidateUpdateChunkInput(t *testing.T) {
	t.Parallel()
	prMode := "pr"
	badMode := "unknown"
	emptyMode := ""
	tests := []struct {
		name       string
		buildID    string
		chunkRef   string
		req        UpdateChunkRequest
		wantEffort string
		wantErr    string
	}{
		{name: "empty build id", buildID: "", chunkRef: "c1", req: UpdateChunkRequest{Title: "T"}, wantErr: "build id and chunk ref are required"},
		{name: "empty chunk ref", buildID: "b1", chunkRef: "", req: UpdateChunkRequest{Title: "T"}, wantErr: "build id and chunk ref are required"},
		{name: "no updated fields", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{}, wantErr: "build id, chunk ref, and at least one updated field are required"},
		{name: "empty string mode", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{Mode: &emptyMode}, wantErr: "mode cannot be empty string (must be 'pr' or 'action')"},
		{name: "invalid mode", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{Mode: &badMode}, wantErr: `invalid chunk mode "unknown": must be 'pr' or 'action'`},
		{name: "invalid effort", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{Effort: "extreme", Title: "T"}, wantErr: `invalid chunk effort "extreme": must be 'low', 'medium', or 'high'`},
		{name: "valid with normalized effort", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{Mode: &prMode, Effort: "LOW"}, wantEffort: "low"},
		{name: "valid with populated target files", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{TargetFiles: []string{"main.go"}}},
		{name: "empty slice target files rejected", buildID: "b1", chunkRef: "c1", req: UpdateChunkRequest{TargetFiles: []string{}}, wantErr: "build id, chunk ref, and at least one updated field are required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotEffort, err := ValidateUpdateChunkInput(tc.buildID, tc.chunkRef, tc.req)
			assert.Equal(t, tc.wantEffort, gotEffort, "ValidateUpdateChunkInput() effort")
			assert.Equal(t, tc.wantErr, errString(err), "ValidateUpdateChunkInput() error")
		})
	}
}

func TestValidateSteerChunkInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		buildID  string
		chunkRef string
		prompt   string
		wantErr  string
	}{
		{
			name:     "valid input",
			buildID:  "build-1",
			chunkRef: "chunk-a",
			prompt:   "steer me",
			wantErr:  "",
		},
		{
			name:     "valid input with whitespace padding",
			buildID:  "  build-1  ",
			chunkRef: "  0  ",
			prompt:   "  change direction  ",
			wantErr:  "",
		},
		{
			name:     "empty build id",
			buildID:  "",
			chunkRef: "chunk-a",
			prompt:   "steer me",
			wantErr:  "build id is required",
		},
		{
			name:     "whitespace build id",
			buildID:  "   ",
			chunkRef: "chunk-a",
			prompt:   "steer me",
			wantErr:  "build id is required",
		},
		{
			name:     "empty chunk ref",
			buildID:  "build-1",
			chunkRef: "",
			prompt:   "steer me",
			wantErr:  "chunk ref is required",
		},
		{
			name:     "whitespace chunk ref",
			buildID:  "build-1",
			chunkRef: "  \t ",
			prompt:   "steer me",
			wantErr:  "chunk ref is required",
		},
		{
			name:     "empty prompt",
			buildID:  "build-1",
			chunkRef: "chunk-a",
			prompt:   "",
			wantErr:  "prompt is required",
		},
		{
			name:     "whitespace prompt",
			buildID:  "build-1",
			chunkRef: "chunk-a",
			prompt:   "   \n  ",
			wantErr:  "prompt is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateSteerChunkInput(tc.buildID, tc.chunkRef, tc.prompt)
			assert.Equal(t, tc.wantErr, errString(err), "ValidateSteerChunkInput(%q, %q, %q)", tc.buildID, tc.chunkRef, tc.prompt)
		})
	}
}

func TestSanitizePrepSteps(t *testing.T) {
	t.Parallel()
	longStep := progresscard.Step{Stage: progresscard.StageDone, Label: strings.Repeat("x", 130)}
	many := make([]progresscard.Step, 15)
	for i := range many {
		many[i] = progresscard.Step{Stage: progresscard.StageDone, Label: fmt.Sprintf("step-%d", i+1)}
	}
	tests := []struct {
		name string
		in   []progresscard.Step
		want []progresscard.Step
	}{
		{name: "nil input", in: nil, want: nil},
		{name: "all blank", in: []progresscard.Step{{Label: ""}, {Label: "  \t "}}, want: nil},
		{
			name: "trims label and tag, drops empties, clears sublines and links",
			in: []progresscard.Step{
				{Stage: progresscard.StageDone, Tag: "  aerial ", Label: "  Inspect schema ", SubLines: []string{"extra"}, LinkLabel: "PR", LinkURL: "https://example.com"},
				{Label: ""},
				{Stage: progresscard.Stage(99), Label: "  Author plan\n"},
			},
			want: []progresscard.Step{
				{Stage: progresscard.StageDone, Tag: "aerial", Label: "Inspect schema"},
				{Stage: progresscard.StageDone, Label: "Author plan"},
			},
		},
		{
			name: "collapses internal newlines and tabs",
			in:   []progresscard.Step{{Stage: progresscard.StageInProgress, Label: "Inspect schema\r\nDraft\tplan"}},
			want: []progresscard.Step{{Stage: progresscard.StageInProgress, Label: "Inspect schema Draft plan"}},
		},
		{
			name: "caps each item to 120 runes",
			in:   []progresscard.Step{longStep},
			want: []progresscard.Step{{Stage: progresscard.StageDone, Label: strings.Repeat("x", 120)}},
		},
		{name: "caps slice to 12 items", in: many, want: many[:12]},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SanitizePrepSteps(tc.in)
			assert.Equal(t, tc.want, got, "SanitizePrepSteps")
		})
	}
}

func TestUnmarshalAndMarshalPrepSteps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		raw         string
		wantSteps   []progresscard.Step
		wantMarshal string
	}{
		{name: "empty bytes", raw: "", wantSteps: nil, wantMarshal: "[]"},
		{name: "null json", raw: "null", wantSteps: nil, wantMarshal: "[]"},
		{name: "empty array", raw: "[]", wantSteps: nil, wantMarshal: "[]"},
		{name: "invalid json", raw: "{bad", wantSteps: nil, wantMarshal: "[]"},
		{
			name:        "legacy string array decodes to nil",
			raw:         `["Step A","Step B"]`,
			wantSteps:   nil,
			wantMarshal: "[]",
		},
		{
			name:        "mixed legacy and structured array decodes to nil",
			raw:         `["Step A",{"stage":"done","label":"Step B"}]`,
			wantSteps:   nil,
			wantMarshal: "[]",
		},
		{
			name:        "blank labels decode to nil",
			raw:         `[{"stage":"done","label":"   "}]`,
			wantSteps:   nil,
			wantMarshal: "[]",
		},
		{
			name: "structured step array round-trips",
			raw:  `[{"stage":"done","label":"Step A"},{"stage":"in_progress","tag":"aerial","label":"Step B"}]`,
			wantSteps: []progresscard.Step{
				{Stage: progresscard.StageDone, Label: "Step A"},
				{Stage: progresscard.StageInProgress, Tag: "aerial", Label: "Step B"},
			},
			wantMarshal: `[{"stage":"done","label":"Step A"},{"stage":"in_progress","tag":"aerial","label":"Step B"}]`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := UnmarshalPrepSteps([]byte(tc.raw))
			assert.Equal(t, tc.wantSteps, got, "UnmarshalPrepSteps(%q)", tc.raw)
			assert.Equal(t, tc.wantMarshal, string(MarshalPrepSteps(got)), "MarshalPrepSteps(%#v)", got)
		})
	}
}

func TestVanadisBuild_PrepStepsJSON(t *testing.T) {
	t.Parallel()
	raw := `{"build":{"id":"b-1","thread_id":"th-1","tier":2,"title":"T","objective":"O","status":"running","prep_steps":[{"stage":"done","label":"Inspect"},{"stage":"in_progress","label":"Build"}]}}`
	var state struct {
		Build VanadisBuild `json:"build"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &state), "Unmarshal structured state")
	want := []progresscard.Step{
		{Stage: progresscard.StageDone, Label: "Inspect"},
		{Stage: progresscard.StageInProgress, Label: "Build"},
	}
	require.Equal(t, want, state.Build.PrepSteps, "PrepSteps")

	legacy := `{"build":{"id":"b-1","thread_id":"th-1","tier":2,"title":"T","objective":"O","status":"running","prep_steps":["Inspect","Build"]}}`
	var legacyState struct {
		Build VanadisBuild `json:"build"`
	}
	assert.Error(t, json.Unmarshal([]byte(legacy), &legacyState), "Unmarshal legacy string prep_steps")
}
