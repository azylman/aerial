package prwire

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// orderedKeys returns the top-level JSON object keys of v in marshaled
// order, comma-joined. Field order is load-bearing: prstate journals these
// bytes and synapse digests them into send Idempotency-Keys.
func orderedKeys(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err, "json.Marshal()")
	dec := json.NewDecoder(bytes.NewReader(raw))
	_, err = dec.Token()
	require.NoError(t, err, "open object")
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		require.NoError(t, err, "read key")
		key, ok := tok.(string)
		require.True(t, ok, "key token = %v, want string", tok)
		keys = append(keys, key)
		var skip json.RawMessage
		require.NoError(t, dec.Decode(&skip), "read value")
	}
	return strings.Join(keys, ",")
}

func TestWireKeyOrder(t *testing.T) {
	t.Parallel()
	pr := 7
	kreq := map[string]KustomizationRequest{"k": {Namespace: "flux-system", RequestedAt: "t"}}
	fact := []PRLifecycleEvent{{Event: "opened", OccurredAt: time.Unix(0, 0).UTC()}}
	policy := &AutoUpdatePolicy{Authors: []string{"a"}, DefaultOwner: true, Collaborators: []CollaboratorAlert{{Author: "a"}}}
	meta := &BuildMetadata{Kind: BuildMetadataFinal}
	tests := []struct {
		name string
		v    any
		want string
	}{
		{name: "zero pr event keeps the frozen key set with agent omitted", v: PREvent{}, want: "event,repo,pr_number,head_sha,merge_sha,check_name,job_name,branch,title,gate_generation,reopen_epoch,unmanaged,build_id"},
		{name: "full pr event puts agent fourth and kustomization and auto_update after build_id", v: PREvent{Agent: "agent-alpha", Kustomization: "k", AutoUpdate: policy, BeforeSHA: "b", TargetID: "t", CheckState: "passed", Jobs: []string{"j"}, DeployedJobs: []string{"j"}, JobState: "running", KustomizationRequests: kreq, DeployedKustomizations: []string{"k"}, Banner: "b", BuildMetadata: meta, EriEffects: []EriEffect{{Kind: EffectEriDirectMessage}}, Facts: fact, ExpectedJobs: []string{"j"}, ObservedReconcileAt: "t"}, want: "event,repo,pr_number,agent,head_sha,merge_sha,check_name,job_name,branch,title,gate_generation,reopen_epoch,unmanaged,build_id,kustomization,auto_update,before_sha,target_id,check_state,jobs,deployed_jobs,job_state,kustomization_requests,deployed_kustomizations,banner,build_metadata,eri_effects,facts,expected_jobs,observed_reconcile_at"},
		{name: "zero repo event has no agent key", v: RepoEvent{}, want: "repo,main_sha,generation,pr_number,head_sha"},
		{name: "full repo event", v: RepoEvent{Kustomization: "k", CheckName: "c", RunID: 1, Attempt: 1, AutoUpdate: policy, Ref: "r", TargetID: "t", Branch: "b", Images: []string{"i"}, Jobs: []string{"j"}, KustomizationRequests: kreq, Facts: fact, DeployFailedFacts: fact}, want: "repo,main_sha,generation,pr_number,head_sha,kustomization,check_name,run_id,attempt,auto_update,ref,target_id,branch,images,jobs,kustomization_requests,facts,deploy_failed_facts"},
		{name: "sha event", v: SHAEvent{}, want: "repo,sha,handler,event"},
		{name: "full eri effect", v: EriEffect{Kind: EffectEriDirectMessage, ChannelID: "c", Content: "x"}, want: "kind,channel_id,content"},
		{name: "zero eri effect", v: EriEffect{}, want: "kind,content"},
		{name: "full auto update policy", v: *policy, want: "authors,default_owner,collaborators"},
		{name: "collaborator alert", v: CollaboratorAlert{}, want: "author,channel_id,mention"},
		{name: "kustomization request", v: KustomizationRequest{}, want: "namespace,requested_at"},
		{name: "build selection", v: BuildSelection{}, want: "service,image_name"},
		{name: "zero build result", v: BuildResult{}, want: "service,image_name,state,pushed,source_attempt"},
		{name: "full build result", v: BuildResult{ImageRefs: []string{"r"}, Digest: "d"}, want: "service,image_name,state,pushed,source_attempt,image_refs,digest"},
		{name: "zero build metadata", v: BuildMetadata{}, want: "version,kind,repository,workflow_path,run_id,run_number,run_attempt,event,source_sha,execution_sha,pr_number,selected"},
		{name: "full build metadata", v: BuildMetadata{PRNumber: &pr, Results: []BuildResult{{}}, Service: "s", ImageName: "i", State: "x", Pushed: true, SourceAttempt: 1, ImageRefs: []string{"r"}, Digest: "d"}, want: "version,kind,repository,workflow_path,run_id,run_number,run_attempt,event,source_sha,execution_sha,pr_number,selected,results,service,image_name,state,pushed,source_attempt,image_refs,digest"},
		{name: "full register request", v: RegisterRequest{Title: "t", Agent: "agent-alpha", BotID: "b", Metadata: map[string]string{"k": "v"}, FallbackTargetID: "f", EnforceOwner: true, ExpectedOwner: "agent-alpha"}, want: "repo,pr_number,branch,head_sha,target_id,title,agent,bot_id,metadata,fallback_target_id,enforce_owner,expected_owner"},
		{name: "register response", v: RegisterResponse{}, want: "target_id,agent,status"},
		{name: "full deploy view", v: DeployView{Agent: "agent-alpha", Jobs: []string{"j"}, DeployedJobs: []string{"j"}, KustomizationRequests: kreq, DeployedKustomizations: []string{"k"}, DeploySuccessPending: true, HasExpectedDeployJobs: true}, want: "found,repo,pr_number,status,branch,head_sha,merge_sha,target_id,agent,jobs,deployed_jobs,kustomization_requests,deployed_kustomizations,deploy_success_pending,has_expected_deploy_jobs"},
		{name: "full retry readiness request", v: RetryReadinessRequest{Agent: "agent-alpha", EnforceOwner: true, ExpectedOwner: "agent-alpha"}, want: "merge_sha,agent,enforce_owner,expected_owner"},
		{name: "full retry readiness response", v: RetryReadinessResponse{Requests: kreq, EffectKey: "e"}, want: "status,kustomization_requests,effect_key"},
		{name: "resolve sha response", v: ResolveSHAResponse{}, want: "pr_number,branch,found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, orderedKeys(t, tc.v), "json keys")
		})
	}
}

func TestIsZeroSHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		sha  string
		want bool
	}{
		{name: "empty", sha: "", want: true},
		{name: "single zero", sha: "0", want: true},
		{name: "forty zeros", sha: "0000000000000000000000000000000000000000", want: true},
		{name: "trailing one", sha: "0000000000000000000000000000000000000001", want: false},
		{name: "real short sha", sha: "abc123", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsZeroSHA(tc.sha), "IsZeroSHA(%q)", tc.sha)
		})
	}
}

func TestWireGoldenRoundTrip(t *testing.T) {
	t.Parallel()
	dm := PREvent{
		Repo: "azylman/mirrormere", PRNumber: 1010, HeadSHA: "def5678", CheckName: "lint",
		Branch: "feature/x", Title: "Fix lint", Unmanaged: true, Agent: "aerial",
		EriEffects: []EriEffect{{Kind: EffectEriDirectMessage, ChannelID: "111111111111111111", Content: "<@42> CI check lint failed on mirrormere#1010"}},
	}
	dmBare := dm
	dmBare.EriEffects = nil
	au := RepoEvent{
		Repo: "azylman/mirrormere", PRNumber: 1010, HeadSHA: "def5678", CheckName: "CI Gate",
		AutoUpdate: &AutoUpdatePolicy{
			Authors: []string{"aerial-bot", "dependabot[bot]"}, DefaultOwner: true,
			Collaborators: []CollaboratorAlert{{Author: "octo", ChannelID: "111111111111111111", Mention: "<@42>"}},
		},
	}
	tests := []struct {
		name    string
		fixture string
		want    any
		bare    any
	}{
		{name: "collaborator DM pr event", fixture: "eri_effect_wire.json", want: dm, bare: dmBare},
		{name: "auto-update repo event", fixture: "github_effect_wire.json", want: au, bare: au},
	}
	toMap := func(t *testing.T, raw []byte) map[string]any {
		t.Helper()
		var m map[string]any
		require.NoError(t, json.Unmarshal(raw, &m), "decode")
		return m
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile("../../testdata/prlifecycle/" + tc.fixture)
			require.NoError(t, err, "read fixture")
			var fx struct {
				Event json.RawMessage `json:"event"`
			}
			err = json.Unmarshal(raw, &fx)
			require.NoError(t, err, "decode fixture")
			wantMap := toMap(t, fx.Event)

			got, err := json.Marshal(tc.want)
			require.NoError(t, err, "marshal")
			assert.Equal(t, wantMap, toMap(t, got), "marshal")

			decoded := reflect.New(reflect.TypeOf(tc.want))
			err = json.Unmarshal(fx.Event, decoded.Interface())
			require.NoError(t, err, "unmarshal")
			assert.Equal(t, tc.want, decoded.Elem().Interface(), "unmarshal")

			delete(wantMap, "eri_effects")
			bare, err := json.Marshal(tc.bare)
			require.NoError(t, err, "marshal bare")
			assert.Equal(t, wantMap, toMap(t, bare), "effect-free marshal")
		})
	}
}

func TestCleanRepoName(t *testing.T) {
	t.Parallel()
	type row struct {
		label string
		repo  string
		out   string
	}
	newRow := func(label, repo, out string) row {
		return row{label: label, repo: repo, out: out}
	}
	cases := []row{
		newRow("empty", "", ""),
		newRow("bare repo", "aerial", "aerial"),
		newRow("owner and repo", "azylman/aerial", "aerial"),
		newRow("nested path", "org/team/repo", "repo"),
		newRow("trimmed whitespace", "  azylman/mirrormere  ", "mirrormere"),
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, c.out, CleanRepoName(c.repo), "CleanRepoName(%q)", c.repo)
		})
	}
}

func TestTruncatePromptDetails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		input    string
		maxRunes []int
		want     string
	}{
		{name: "short string unchanged", input: "simple error", want: "simple error"},
		{name: "replaces triple backticks", input: "bad ```text``` here", want: "bad '''text''' here"},
		{name: "custom limit truncates", input: "1234567890", maxRunes: []int{5}, want: "12345... (truncated)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, TruncatePromptDetails(tc.input, tc.maxRunes...), "TruncatePromptDetails()")
		})
	}
}

func TestFormatErrorDetailsBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		header    string
		details   string
		extraLine string
		footer    string
		want      string
	}{
		{
			name:      "header only when details empty",
			header:    "Error occurred",
			details:   "",
			extraLine: "",
			footer:    "",
			want:      "Error occurred",
		},
		{
			name:      "full block",
			header:    "Command failed",
			details:   "exit status 1",
			extraLine: "Please retry.",
			footer:    "Run ID: 123",
			want:      "Command failed\nError details:\n```\nexit status 1\n```\nPlease retry.\nRun ID: 123",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatErrorDetailsBlock(tc.header, tc.details, tc.extraLine, tc.footer), "FormatErrorDetailsBlock()")
		})
	}
}

func TestDeployAndWorkflowWireJSONRoundTrip(t *testing.T) {
	t.Parallel()
	fact := &PRLifecycleEvent{
		Event:      "check_updated",
		Repo:       "azylman/aerial",
		PRNumber:   42,
		HeadSHA:    "abc123",
		OccurredAt: time.Unix(1700000000, 0).UTC(),
	}
	tests := []struct {
		name     string
		input    any
		wantKeys string
	}{
		{
			name: "flux involved object",
			input: FluxInvolvedObject{
				Kind:      "Kustomization",
				Name:      "aerial-core",
				Namespace: "flux-system",
			},
			wantKeys: "kind,name,namespace",
		},
		{
			name:     "zero deploy alert event",
			input:    DeployAlertEvent{},
			wantKeys: "event,status,source_kind,repo,commit_sha,job_name,details,target_id,pr_number",
		},
		{
			name: "full deploy alert event",
			input: DeployAlertEvent{
				Event:           "kustomization_reconcile",
				Status:          "failed",
				SourceKind:      "Kustomization",
				Repo:            "azylman/aerial",
				CommitSHA:       "deadbeef",
				JobName:         "eri",
				Details:         "health check failed",
				TargetID:        "1234567890",
				PRNumber:        42,
				ExpectedJobs:    []string{"eri", "synapse"},
				InvolvedObject:  &FluxInvolvedObject{Kind: "Kustomization", Name: "aerial-core", Namespace: "flux-system"},
				SystemChannelID: "9999999999",
			},
			wantKeys: "event,status,source_kind,repo,commit_sha,job_name,details,target_id,pr_number,expected_jobs,involved_object,system_channel_id",
		},
		{
			name: "main workflow run event",
			input: MainWorkflowRunEvent{
				Repo:         "azylman/aerial",
				HeadSHA:      "abc123",
				Branch:       "main",
				WorkflowName: "Release",
				WorkflowPath: ".github/workflows/release.yml",
				Event:        "push",
				Status:       "completed",
				Conclusion:   "success",
				PRNumber:     42,
				RunID:        987654,
				RunAttempt:   2,
				DefaultOwner: true,
			},
			wantKeys: "repo,head_sha,branch,workflow_name,workflow_path,event,status,conclusion,pr_number,run_id,run_attempt,default_owner",
		},
		{
			name:     "zero build metadata refresh event",
			input:    BuildMetadataRefreshEvent{},
			wantKeys: "repo,head_sha,workflow_path,event,pr_number,run_id,run_attempt",
		},
		{
			name: "full build metadata refresh event",
			input: BuildMetadataRefreshEvent{
				Repo:             "azylman/aerial",
				HeadSHA:          "abc123",
				WorkflowPath:     ".github/workflows/build.yml",
				Event:            "pull_request",
				PRNumber:         42,
				RunID:            112233,
				RunAttempt:       1,
				CheckUpdatedFact: fact,
			},
			wantKeys: "repo,head_sha,workflow_path,event,pr_number,run_id,run_attempt,check_updated_fact",
		},
		{
			name: "check rollout request",
			input: CheckRolloutRequest{
				Generation: 3,
				PollSeq:    7,
			},
			wantKeys: "generation,poll_seq",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantKeys, orderedKeys(t, tc.input), "json key order")
			raw, err := json.Marshal(tc.input)
			require.NoError(t, err, "json.Marshal")

			dst := reflect.New(reflect.TypeOf(tc.input))
			err = json.Unmarshal(raw, dst.Interface())
			require.NoError(t, err, "json.Unmarshal")
			assert.Equal(t, tc.input, dst.Elem().Interface(), "round-trip equality")
		})
	}
}

func TestBranchParsersAndChunkID(t *testing.T) {
	t.Parallel()
	t.Run("IsValidChunkID", func(t *testing.T) {
		t.Parallel()
		assert.True(t, IsValidChunkID("chunk-1_a"))
		assert.True(t, IsValidChunkID("  c1  "))
		assert.False(t, IsValidChunkID(""))
		assert.False(t, IsValidChunkID("c1!"))
		assert.False(t, IsValidChunkID(strings.Repeat("a", 121)))
	})

	t.Run("ExtractChunkIDFromBranch", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, repo, branch, want string
		}{
			{name: "empty repo", repo: "", branch: "feat/aerial-pr-vanadis-c1-012345", want: ""},
			{name: "empty branch", repo: "aerial", branch: "", want: ""},
			{name: "standalone branch without vanadis", repo: "aerial", branch: "feat/aerial-pr-20261116-123456", want: ""},
			{name: "valid with refs/heads", repo: "azylman/aerial", branch: "refs/heads/feat/aerial-pr-vanadis-chunk-1-router-a1b2c3", want: "chunk-1-router"},
			{name: "valid bare branch", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-012345", want: "c1"},
			{name: "valid uppercase hex", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-ABCDEF", want: "c1"},
			{name: "git suffix repo", repo: "aerial.git", branch: "feat/aerial-pr-vanadis-c1-012345", want: "c1"},
			{name: "repo containing delimiter and chunk containing delimiter", repo: "owner/demo-pr-vanadis-tools", branch: "feat/demo-pr-vanadis-tools-pr-vanadis-c1-pr-vanadis-2-a1b2c3", want: "c1-pr-vanadis-2"},
			{name: "invalid suffix too short", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-12345", want: ""},
			{name: "invalid suffix too long", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-1234567", want: ""},
			{name: "invalid suffix non-hex", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-12345g", want: ""},
			{name: "no separator after vanadis", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1", want: ""},
			{name: "empty chunk id", repo: "aerial", branch: "feat/aerial-pr-vanadis--123456", want: ""},
			{name: "invalid chunk characters", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1!-012345", want: ""},
			{name: "valid with 17 digit target id", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-t12345678901234567-012345", want: "c1"},
			{name: "valid with 18 digit target id and refs heads", repo: "azylman/aerial", branch: "refs/heads/feat/aerial-pr-vanadis-chunk-1-router-t123456789012345678-a1b2c3", want: "chunk-1-router"},
			{name: "valid with 20 digit target id", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-t12345678901234567890-012345", want: "c1"},
			{name: "non snowflake target id segment kept as chunk id", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-t12345-012345", want: "c1-t12345"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				assert.Equal(t, tc.want, ExtractChunkIDFromBranch(tc.repo, tc.branch))
			})
		}
	})

	t.Run("ExtractTargetIDFromBranch", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, repo, branch, want string
		}{
			{name: "empty repo", repo: "", branch: "feat/aerial-pr-t123456789012345678-012345", want: ""},
			{name: "empty branch", repo: "aerial", branch: "", want: ""},
			{name: "standalone branch without target", repo: "aerial", branch: "feat/aerial-pr-20261116-123456", want: ""},
			{name: "standalone with 17 digit target", repo: "aerial", branch: "feat/aerial-pr-t12345678901234567-012345", want: "12345678901234567"},
			{name: "standalone with 18 digit target", repo: "aerial", branch: "feat/aerial-pr-t123456789012345678-012345", want: "123456789012345678"},
			{name: "standalone with 20 digit target", repo: "aerial", branch: "feat/aerial-pr-t12345678901234567890-012345", want: "12345678901234567890"},
			{name: "standalone branch with timestamp before target id", repo: "aerial", branch: "feat/aerial-pr-20261124203346-t1574989632892829757-8bb0f1", want: "1574989632892829757"},
			{name: "legacy timestamp branch rejected", repo: "aerial", branch: "feat/aerial-pr-t1574989632892829757-20261124203346-8bb0f1", want: ""},
			{name: "standalone with refs heads", repo: "azylman/aerial", branch: "refs/heads/feat/aerial-pr-t123456789012345678-012345", want: "123456789012345678"},
			{name: "vanadis branch with 18 digit target", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-t123456789012345678-012345", want: "123456789012345678"},
			{name: "vanadis branch without target", repo: "aerial", branch: "feat/aerial-pr-vanadis-c1-012345", want: ""},
			{name: "target too short 16 digits", repo: "aerial", branch: "feat/aerial-pr-t1234567890123456-012345", want: ""},
			{name: "target too long 21 digits", repo: "aerial", branch: "feat/aerial-pr-t123456789012345678901-012345", want: ""},
			{name: "non numeric target", repo: "aerial", branch: "feat/aerial-pr-t12345678901234567a-012345", want: ""},
			{name: "invalid suffix non-hex", repo: "aerial", branch: "feat/aerial-pr-t123456789012345678-12345g", want: ""},
			{name: "invalid suffix too short", repo: "aerial", branch: "feat/aerial-pr-t123456789012345678-12345", want: ""},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				assert.Equal(t, tc.want, ExtractTargetIDFromBranch(tc.repo, tc.branch))
			})
		}
	})
}

func TestCleanRevisionSHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "branch@sha1", raw: "main@sha1:1234abcd", want: "1234abcd"},
		{name: "sha1 prefix", raw: "sha1:1234abcd", want: "1234abcd"},
		{name: "branch@sha", raw: "main@1234abcd", want: "1234abcd"},
		{name: "tag colon", raw: "tag:v1.0.0", want: "v1.0.0"},
		{name: "bare sha", raw: "  1234abcd  ", want: "1234abcd"},
		{name: "empty", raw: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CleanRevisionSHA(tc.raw))
		})
	}
}

func TestFormatCollaboratorPRTarget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		repo    string
		prTitle string
		branch  string
		headSHA string
		want    string
	}{
		{name: "full pr target formatted with markdown link and metadata", repo: "acme/widgets", prTitle: "feat: add feature", branch: "refs/heads/feat/something", headSHA: "abcdef1234567890", want: `[acme/widgets#42](https://github.com/acme/widgets/pull/42) ("feat: add feature", branch: feat/something, commit: abcdef1)`},
		{name: "missing repo falls back to plain pr format", want: "PR #42"},
		{name: "repo without extra metadata formats plain link", repo: "acme/widgets", want: "[acme/widgets#42](https://github.com/acme/widgets/pull/42)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatCollaboratorPRTarget(tc.repo, 42, tc.prTitle, tc.branch, tc.headSHA))
		})
	}
}
