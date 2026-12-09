package alerts

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

type recordingBus struct {
	pubsub.Bus

	mu        sync.Mutex
	publishes []string
	events    []pubsub.ExternalEvent
	pubErr    error
}

func (b *recordingBus) Publish(ctx context.Context, subject, msgID string, payload any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pubErr != nil {
		return b.pubErr
	}
	b.publishes = append(b.publishes, subject)
	if ev, ok := payload.(pubsub.ExternalEvent); ok {
		b.events = append(b.events, ev)
	}
	return nil
}

func (b *recordingBus) publishCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.publishes)
}

func (b *recordingBus) lastEvent() (pubsub.ExternalEvent, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.events) == 0 {
		return pubsub.ExternalEvent{}, false
	}
	return b.events[len(b.events)-1], true
}

func TestTracker(t *testing.T) {
	t.Parallel()
	var tr Tracker
	fp := "test-fingerprint"

	require.True(t, tr.MarkFiring(fp), "first MarkFiring should return true")
	require.False(t, tr.MarkFiring(fp), "second MarkFiring should return false")

	tr.ClearFiring(fp)
	require.True(t, tr.MarkFiring(fp), "MarkFiring after ClearFiring should return true")
}

func TestVMAlertFingerprint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		labels map[string]string
		want   string
	}{
		{name: "nil labels", labels: nil, want: "unknown"},
		{name: "empty labels", labels: map[string]string{}, want: "unknown"},
		{name: "single pair", labels: map[string]string{"alertname": "PostgresDeadlocks"}, want: "9:alertname=17:PostgresDeadlocks;"},
		{name: "multiple pairs sorted", labels: map[string]string{"severity": "critical", "alertname": "PostgresDeadlocks", "job": "postgres-cnpg"}, want: "9:alertname=17:PostgresDeadlocks;3:job=13:postgres-cnpg;8:severity=8:critical;"},
		{name: "separator inside a value stays length-prefixed", labels: map[string]string{"alertname": "A", "instance": "x,job=y", "severity": "critical"}, want: "9:alertname=1:A;8:instance=7:x,job=y;8:severity=8:critical;"},
		{name: "split labels differ from the joined value", labels: map[string]string{"alertname": "A", "instance": "x", "job": "y", "severity": "critical"}, want: "9:alertname=1:A;8:instance=1:x;3:job=1:y;8:severity=8:critical;"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, VMAlertFingerprint(tc.labels), "VMAlertFingerprint()")
		})
	}
}

func TestIsVMAlertResolved(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		alert VMAlertNotification
		want  bool
	}{
		{name: "status resolved lowercase", alert: VMAlertNotification{Status: "resolved"}, want: true},
		{name: "status RESOLVED uppercase", alert: VMAlertNotification{Status: "RESOLVED"}, want: true},
		{name: "status firing is not resolved", alert: VMAlertNotification{Status: "firing"}, want: false},
		{name: "empty status with zero endsAt is not resolved", alert: VMAlertNotification{StartsAt: now.Add(-10 * time.Minute)}, want: false},
		{name: "empty status with endsAt in future is not resolved", alert: VMAlertNotification{StartsAt: now.Add(-10 * time.Minute), EndsAt: now.Add(10 * time.Minute)}, want: false},
		{name: "empty status with endsAt before startsAt is resolved", alert: VMAlertNotification{StartsAt: now.Add(10 * time.Minute), EndsAt: now}, want: true},
		{name: "empty status with endsAt equal to startsAt is resolved", alert: VMAlertNotification{StartsAt: now.Add(-5 * time.Minute), EndsAt: now.Add(-5 * time.Minute)}, want: true},
		{name: "empty status with endsAt in past is resolved", alert: VMAlertNotification{StartsAt: now.Add(-10 * time.Minute), EndsAt: now.Add(-1 * time.Minute)}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsVMAlertResolved(tc.alert, now), "IsVMAlertResolved()")
		})
	}
}

func TestFormatVMAlertMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		alert VMAlertNotification
		want  string
	}{
		{name: "defaults with no labels or annotations", alert: VMAlertNotification{}, want: "🚨 **[ALERT: UnnamedAlert]** (warning)"},
		{name: "custom alertname and severity with summary", alert: VMAlertNotification{Labels: map[string]string{"alertname": "PostgresDeadlocks", "severity": "critical"}, Annotations: map[string]string{"summary": "deadlocks detected"}}, want: "🚨 **[ALERT: PostgresDeadlocks]** (critical)\ndeadlocks detected"},
		{name: "falls back to description if summary empty", alert: VMAlertNotification{Labels: map[string]string{"alertname": "PostgresDeadlocks", "severity": "critical"}, Annotations: map[string]string{"description": "postgres deadlock description"}}, want: "🚨 **[ALERT: PostgresDeadlocks]** (critical)\npostgres deadlock description"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, FormatVMAlertMessage(tc.alert), "FormatVMAlertMessage()")
		})
	}
}

func TestFireEventTriggers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		targets          []string
		contextHeader    string
		wantFired        int
		wantHeaderSubstr string
	}{
		{
			name:    "empty targets is no-op",
			targets: nil,
		},
		{
			name:    "whitespace targets is no-op",
			targets: []string{"   ", ""},
		},
		{
			name:             "fires triggers via bus with context header",
			targets:          []string{"acme/aerial"},
			contextHeader:    "GitHub ci_passed on acme/aerial",
			wantFired:        1,
			wantHeaderSubstr: "GitHub ci_passed on acme/aerial",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recBus := &recordingBus{}
			FireEventTriggers(context.Background(), recBus, "github", tc.targets, "ci_passed", tc.contextHeader)

			require.Equal(t, tc.wantFired, recBus.publishCount(), "FireEventTriggers() fired")
			if tc.wantHeaderSubstr != "" && recBus.publishCount() > 0 {
				ev, ok := recBus.lastEvent()
				require.True(t, ok, "expected recorded bus event")
				require.Contains(t, ev.ContextHeader, tc.wantHeaderSubstr, "contextHeader")
			}
		})
	}

	// Test bus == nil and publish error branches
	FireEventTriggers(context.Background(), nil, "github", []string{"aerial"}, "ci_passed", "header")
	errBus := &recordingBus{pubErr: errors.New("bus fail")}
	FireEventTriggers(context.Background(), errBus, "github", []string{"aerial"}, "ci_passed", "header")
}

func TestEvaluateEventTriggers(t *testing.T) {
	t.Parallel()
	recBus := &recordingBus{}
	ctx := context.Background()

	// Empty source or eventType is no-op
	require.NoError(t, EvaluateEventTriggers(ctx, recBus, "", "ci_passed", []string{"repo"}, "header"))
	require.NoError(t, EvaluateEventTriggers(ctx, recBus, "src", "", []string{"repo"}, "header"))
	require.Error(t, EvaluateEventTriggers(ctx, nil, "src", "ci_passed", []string{"repo"}, "header"), "expected error on nil bus")
}

func TestEvaluateFluxEventTriggers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		evt           model.DeployEvent
		wantFired     bool
		wantTarget    string
		wantEventType string
	}{
		{
			name: "unsupported event ignored",
			evt: model.DeployEvent{
				Event: "sync_started",
				Repo:  "acme/aerial",
			},
			wantFired: false,
		},
		{
			name: "empty repo ignored",
			evt: model.DeployEvent{
				Event: "sync_success",
				Repo:  "",
			},
			wantFired: false,
		},
		{
			name: "sync_success fires with generated prompt",
			evt: model.DeployEvent{
				Event: "sync_success",
				Repo:  "acme/aerial",
			},
			wantFired:     true,
			wantTarget:    "acme/aerial",
			wantEventType: "sync_success",
		},
		{
			name: "sync_failed with details includes details in prompt",
			evt: model.DeployEvent{
				Event:   "sync_failed",
				Repo:    "acme/mirrormere",
				Details: "kustomization failed to apply",
			},
			wantFired:     true,
			wantTarget:    "acme/mirrormere",
			wantEventType: "sync_failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recBus := &recordingBus{}
			EvaluateFluxEventTriggers(context.Background(), recBus, tc.evt)

			if !tc.wantFired {
				require.Equal(t, 0, recBus.publishCount(), "expected 0 bus events")
				return
			}
			require.Equal(t, 1, recBus.publishCount(), "expected 1 bus event")
			ev, ok := recBus.lastEvent()
			require.True(t, ok, "expected recorded bus event")
			require.Equal(t, "flux", ev.Source, "ev")
			require.Equal(t, tc.wantEventType, ev.EventType, "ev")
			require.Equal(t, []string{tc.wantTarget}, ev.Targets, "ev.Targets")
		})
	}
}

func TestExtractCheckRunHeadBranch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		wantBranch string
	}{
		{
			name:       "empty body returns empty",
			body:       "",
			wantBranch: "",
		},
		{
			name:       "invalid json returns empty",
			body:       "{invalid",
			wantBranch: "",
		},
		{
			name:       "valid check_run body extracts branch with refs/heads/ stripped",
			body:       `{"check_run":{"check_suite":{"head_branch":"refs/heads/feat/awesome-feature"}}}`,
			wantBranch: "feat/awesome-feature",
		},
		{
			name:       "valid check_run body extracts bare branch",
			body:       `{"check_run":{"check_suite":{"head_branch":"main"}}}`,
			wantBranch: "main",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ExtractCheckRunHeadBranch([]byte(tc.body))
			require.Equal(t, tc.wantBranch, got, "ExtractCheckRunHeadBranch()")
		})
	}
}

func TestExtractWorkflowRunMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		body        string
		wantFile    string
		wantRunID   int64
		wantName    string
		wantHTMLURL string
	}{
		{
			name: "empty body returns zero values",
			body: "",
		},
		{
			name: "invalid json returns zero values",
			body: "{invalid",
		},
		{
			name:        "valid workflow_run extracts basename, id, name, and html_url",
			body:        `{"workflow_run":{"path":".github/workflows/local-vm-image.yml","id":48383395641,"name":"Local VM Image","html_url":"https://github.com/azylman/aerial/actions/runs/48383395641"}}`,
			wantFile:    "local-vm-image.yml",
			wantRunID:   48383395641,
			wantName:    "Local VM Image",
			wantHTMLURL: "https://github.com/azylman/aerial/actions/runs/48383395641",
		},
		{
			name:      "dot path is rejected",
			body:      `{"workflow_run":{"path":".","id":123}}`,
			wantRunID: 123,
		},
		{
			name:      "slash path is rejected",
			body:      `{"workflow_run":{"path":"/","id":123}}`,
			wantRunID: 123,
		},
		{
			name:      "trailing slash path is rejected",
			body:      `{"workflow_run":{"path":".github/workflows/","id":123}}`,
			wantRunID: 123,
		},
		{
			name:     "non-positive run id is rejected",
			body:     `{"workflow_run":{"path":"ci.yml","id":0}}`,
			wantFile: "ci.yml",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotFile, gotID, gotName, gotURL := ExtractWorkflowRunMetadata([]byte(tc.body))
			require.Equal(t, tc.wantFile, gotFile, "workflowFile")
			require.Equal(t, tc.wantRunID, gotID, "runID")
			require.Equal(t, tc.wantName, gotName, "workflowName")
			require.Equal(t, tc.wantHTMLURL, gotURL, "htmlURL")
		})
	}
}

func TestResolveGitHubTriggerEventType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		res       *ResolvedGitHubEvent
		wantEvent string
	}{
		{
			name:      "nil res returns empty",
			res:       nil,
			wantEvent: "",
		},
		{
			name: "pull_request closed with merged true returns pr_merged",
			res: &ResolvedGitHubEvent{
				Event:  "pull_request",
				Action: "closed",
				Merged: true,
			},
			wantEvent: "pr_merged",
		},
		{
			name: "pull_request closed unmerged with merge_sha returns empty",
			res: &ResolvedGitHubEvent{
				Event:  "pull_request",
				Action: "closed",
				Merged: false,
			},
			wantEvent: "",
		},
		{
			name: "pull_request opened returns empty",
			res: &ResolvedGitHubEvent{
				Event:  "pull_request",
				Action: "opened",
			},
			wantEvent: "",
		},
		{
			name: "check_run completed success returns ci_passed",
			res: &ResolvedGitHubEvent{
				Event:      "check_run",
				Action:     "completed",
				Conclusion: "success",
			},
			wantEvent: "ci_passed",
		},
		{
			name: "check_run completed failure returns ci_failed",
			res: &ResolvedGitHubEvent{
				Event:      "check_run",
				Action:     "completed",
				Conclusion: "failure",
			},
			wantEvent: "ci_failed",
		},
		{
			name: "check_run completed timed_out returns ci_failed",
			res: &ResolvedGitHubEvent{
				Event:      "check_run",
				Action:     "completed",
				Conclusion: "timed_out",
			},
			wantEvent: "ci_failed",
		},
		{
			name: "check_run in_progress returns empty",
			res: &ResolvedGitHubEvent{
				Event:  "check_run",
				Action: "in_progress",
			},
			wantEvent: "",
		},
		{
			name: "workflow_run completed success returns ci_passed",
			res: &ResolvedGitHubEvent{
				Event:      "workflow_run",
				Action:     "completed",
				Conclusion: "success",
			},
			wantEvent: "ci_passed",
		},
		{
			name: "workflow_run completed cancelled returns empty",
			res: &ResolvedGitHubEvent{
				Event:      "workflow_run",
				Action:     "completed",
				Conclusion: "cancelled",
			},
			wantEvent: "",
		},
		{
			name: "ping event returns empty",
			res: &ResolvedGitHubEvent{
				Event: "ping",
			},
			wantEvent: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ResolveGitHubTriggerEventType(tc.res)
			require.Equal(t, tc.wantEvent, got, "ResolveGitHubTriggerEventType()")
		})
	}
}

func TestEvaluateGitHubEventTriggers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		res               *ResolvedGitHubEvent
		body              string
		wantFired         bool
		wantSource        string
		wantEventType     string
		wantTargets       []string
		wantContextHeader string
	}{
		{
			name:      "nil res is no-op",
			res:       nil,
			wantFired: false,
		},
		{
			name: "empty repo is no-op",
			res: &ResolvedGitHubEvent{
				Event:  "pull_request",
				Action: "closed",
				Repo:   "",
			},
			wantFired: false,
		},
		{
			name: "unsupported event type is no-op",
			res: &ResolvedGitHubEvent{
				Event: "ping",
				Repo:  "acme/aerial",
			},
			wantFired: false,
		},
		{
			name: "pull_request closed with branch builds repo and branch targets",
			res: &ResolvedGitHubEvent{
				Event:  "pull_request",
				Action: "closed",
				Merged: true,
				Repo:   "acme/aerial",
				Branch: "refs/heads/feat/trigger-eval",
			},
			wantFired:     true,
			wantSource:    "github",
			wantEventType: "pr_merged",
			wantTargets:   []string{"acme/aerial", "acme/aerial:feat/trigger-eval"},
		},
		{
			name: "pull_request closed unmerged does not fire",
			res: &ResolvedGitHubEvent{
				Event:  "pull_request",
				Action: "closed",
				Merged: false,
				Repo:   "acme/aerial",
				Branch: "refs/heads/feat/trigger-eval",
			},
			wantFired: false,
		},
		{
			name: "check_run extracts branch from body when res.Branch is empty",
			res: &ResolvedGitHubEvent{
				Event:      "check_run",
				Action:     "completed",
				Conclusion: "success",
				Repo:       " acme/aerial ",
				Branch:     "",
			},
			body:          `{"check_run":{"check_suite":{"head_branch":"refs/heads/feat/auto-extract"}}}`,
			wantFired:     true,
			wantSource:    "github",
			wantEventType: "ci_passed",
			wantTargets:   []string{"acme/aerial", "acme/aerial:feat/auto-extract"},
		},
		{
			name: "workflow_run completed failure with qualified repo",
			res: &ResolvedGitHubEvent{
				Event:      "workflow_run",
				Action:     "completed",
				Conclusion: "failure",
				Repo:       "acme/aerial",
				Branch:     "",
			},
			wantFired:         true,
			wantSource:        "github",
			wantEventType:     "ci_failed",
			wantTargets:       []string{"acme/aerial"},
			wantContextHeader: "GitHub ci_failed on acme/aerial",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recBus := &recordingBus{}
			EvaluateGitHubEventTriggers(context.Background(), recBus, tc.res, []byte(tc.body))

			if !tc.wantFired {
				require.Equal(t, 0, recBus.publishCount(), "expected 0 bus events")
				return
			}
			require.Equal(t, 1, recBus.publishCount(), "expected 1 bus event")
			ev, ok := recBus.lastEvent()
			require.True(t, ok, "expected recorded bus event")
			require.Equal(t, tc.wantSource, ev.Source, "ev")
			require.Equal(t, tc.wantEventType, ev.EventType, "ev")
			if tc.wantContextHeader != "" {
				require.Equal(t, tc.wantContextHeader, ev.ContextHeader, "ev.ContextHeader")
			}

			require.Len(t, ev.Targets, len(tc.wantTargets), "ev.Targets")
			for i, tgt := range tc.wantTargets {
				require.Equal(t, tgt, ev.Targets[i], "ev.Targets[%d]", i)
			}
		})
	}
}

func TestEvaluateGitHubEventTriggers_WorkflowRunScoping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		res               *ResolvedGitHubEvent
		body              string
		wantTargets       []string
		wantContextHeader string
	}{
		{
			name: "workflow_run completed success emits workflow and run targets with enriched header",
			res: &ResolvedGitHubEvent{
				Event:      "workflow_run",
				Action:     "completed",
				Conclusion: "success",
				Repo:       "azylman/aerial",
				Branch:     "main",
			},
			body:              `{"workflow_run":{"path":".github/workflows/local-vm-image.yml","id":48383395641,"name":"Local VM Image","html_url":"https://github.com/azylman/aerial/actions/runs/48383395641"}}`,
			wantTargets:       []string{"azylman/aerial", "azylman/aerial:main", "azylman/aerial:workflow:local-vm-image.yml", "azylman/aerial:run:48383395641"},
			wantContextHeader: "GitHub ci_passed on azylman/aerial:main (Local VM Image: https://github.com/azylman/aerial/actions/runs/48383395641)",
		},
		{
			name: "workflow_run falls back to workflowFile when name is empty",
			res: &ResolvedGitHubEvent{
				Event:      "workflow_run",
				Action:     "completed",
				Conclusion: "failure",
				Repo:       "azylman/aerial",
				Branch:     "main",
			},
			body:              `{"workflow_run":{"path":".github/workflows/ci.yml","id":999}}`,
			wantTargets:       []string{"azylman/aerial", "azylman/aerial:main", "azylman/aerial:workflow:ci.yml", "azylman/aerial:run:999"},
			wantContextHeader: "GitHub ci_failed on azylman/aerial:main (ci.yml)",
		},
		{
			name: "check_run never emits workflow or run targets",
			res: &ResolvedGitHubEvent{
				Event:      "check_run",
				Action:     "completed",
				Conclusion: "success",
				Repo:       "azylman/aerial",
				Branch:     "main",
			},
			body:              `{"workflow_run":{"path":".github/workflows/ci.yml","id":999}}`,
			wantTargets:       []string{"azylman/aerial", "azylman/aerial:main"},
			wantContextHeader: "GitHub ci_passed on azylman/aerial:main",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recBus := &recordingBus{}
			EvaluateGitHubEventTriggers(context.Background(), recBus, tc.res, []byte(tc.body))
			require.Equal(t, 1, recBus.publishCount(), "expected 1 bus event")
			ev, ok := recBus.lastEvent()
			require.True(t, ok, "expected recorded bus event")
			require.Equal(t, tc.wantContextHeader, ev.ContextHeader, "ev.ContextHeader")
			require.Equal(t, tc.wantTargets, ev.Targets, "ev.Targets")
		})
	}
}
