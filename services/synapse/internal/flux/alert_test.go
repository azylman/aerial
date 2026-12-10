package flux

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/synapse/internal/model"
)

type translateFluxAlertCase struct {
	name       string
	alert      model.FluxAlertEvent
	wantOK     bool
	wantEvent  string
	wantStatus string
	wantJob    string
	wantRepo   string
	wantSHA    string
	wantDetail string
	wantKind   string
}

func translateFluxAlertGitRepoCases(now time.Time) []translateFluxAlertCase {
	return []translateFluxAlertCase{
		{
			name: "GitRepository NewArtifact maps to sync_success",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "GitRepository", Name: "aerial-config", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "NewArtifact",
				Message:        "stored new artifact for commit 'main@sha1:1234567890abcdef'",
				Metadata:       map[string]string{"revision": "main@sha1:1234567890abcdef"},
			},
			wantOK:     true,
			wantKind:   "GitRepository",
			wantEvent:  "sync_success",
			wantStatus: "success",
			wantJob:    "git-sync",
			wantRepo:   "aerial",
			wantSHA:    "1234567890abcdef",
			wantDetail: "stored new artifact for commit 'main@sha1:1234567890abcdef'",
		},
		{
			name: "GitRepository GitOperationSucceeded maps to sync_success",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "GitRepository", Name: "aerial", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "GitOperationSucceeded",
				Message:        "sync succeeded",
				Metadata:       map[string]string{"revision": "sha1:abcdef1234567890"},
			},
			wantOK:     true,
			wantKind:   "GitRepository",
			wantEvent:  "sync_success",
			wantStatus: "success",
			wantJob:    "git-sync",
			wantRepo:   "aerial",
			wantSHA:    "abcdef1234567890",
			wantDetail: "sync succeeded",
		},
		{
			name: "GitRepository GitOperationFailed maps to sync_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "GitRepository", Name: "aerial", Namespace: "flux-system"},
				Severity:       "error",
				Timestamp:      now,
				Reason:         "GitOperationFailed",
				Message:        "authentication failed",
			},
			wantOK:     true,
			wantKind:   "GitRepository",
			wantEvent:  "sync_failed",
			wantStatus: "failed",
			wantJob:    "git-sync",
			wantRepo:   "aerial",
			wantDetail: "authentication failed",
		},
		{
			name: "GitRepository severity error without reason maps to sync_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "GitRepository", Name: "aerial", Namespace: "flux-system"},
				Severity:       "error",
				Timestamp:      now,
				Reason:         "UnknownFailure",
				Message:        "clone timeout",
			},
			wantOK:     true,
			wantKind:   "GitRepository",
			wantEvent:  "sync_failed",
			wantStatus: "failed",
			wantJob:    "git-sync",
			wantRepo:   "aerial",
			wantDetail: "clone timeout",
		},
		{
			name: "GitRepository unknown reason ignored",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "GitRepository", Name: "aerial", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "Progressing",
			},
			wantOK: false,
		},
	}
}

func translateFluxAlertKustomizationSuccessCases(now time.Time) []translateFluxAlertCase {
	return []translateFluxAlertCase{
		{
			name: "Kustomization Progressing maps to deploy_started",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "Progressing",
				Message:        "reconciling",
				Metadata:       map[string]string{"revision": "main@sha1:1111222233334444"},
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_started",
			wantStatus: "started",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantSHA:    "1111222233334444",
			wantDetail: "reconciling",
		},
		{
			name: "Kustomization ReconciliationSucceeded maps to deploy_success",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "ReconciliationSucceeded",
				Message:        "applied revision",
				Metadata:       map[string]string{"revision": "main@sha1:5555666677778888"},
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_success",
			wantStatus: "success",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantSHA:    "5555666677778888",
			wantDetail: "applied revision",
		},
	}
}

func translateFluxAlertKustomizationFailureCases(now time.Time) []translateFluxAlertCase {
	return []translateFluxAlertCase{
		{
			name: "Kustomization ReconciliationFailed maps to deploy_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "error",
				Timestamp:      now,
				Reason:         "ReconciliationFailed",
				Message:        "dry-run failed",
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_failed",
			wantStatus: "failed",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantDetail: "dry-run failed",
		},
		{
			name: "Kustomization HealthCheckFailed maps to deploy_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "HealthCheckFailed",
				Message:        "readiness probe timed out",
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_failed",
			wantStatus: "failed",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantDetail: "readiness probe timed out",
		},
		{
			name: "Kustomization BuildFailed maps to deploy_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "BuildFailed",
				Message:        "kustomize build error",
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_failed",
			wantStatus: "failed",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantDetail: "kustomize build error",
		},
		{
			name: "Kustomization ArtifactFailed maps to deploy_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "ArtifactFailed",
				Message:        "artifact not found",
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_failed",
			wantStatus: "failed",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantDetail: "artifact not found",
		},
		{
			name: "Kustomization ValidationFailed maps to deploy_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "ValidationFailed",
				Message:        "schema validation error",
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_failed",
			wantStatus: "failed",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantDetail: "schema validation error",
		},
		{
			name: "Kustomization severity error without failure reason maps to deploy_failed",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "error",
				Timestamp:      now,
				Reason:         "CustomErrorReason",
				Message:        "unspecified error",
			},
			wantOK:     true,
			wantKind:   "Kustomization",
			wantEvent:  "deploy_failed",
			wantStatus: "failed",
			wantJob:    "synapse",
			wantRepo:   "aerial",
			wantDetail: "unspecified error",
		},
		{
			name: "Kustomization unknown reason ignored",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Kustomization", Name: "synapse", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "UnknownReason",
			},
			wantOK: false,
		},
		{
			name: "Unsupported Kind ignored",
			alert: model.FluxAlertEvent{
				InvolvedObject: model.FluxInvolvedObject{Kind: "Receiver", Name: "generic", Namespace: "flux-system"},
				Severity:       "info",
				Timestamp:      now,
				Reason:         "NewArtifact",
			},
			wantOK: false,
		},
	}
}

func translateFluxAlertKustomizationCases(now time.Time) []translateFluxAlertCase {
	return append(translateFluxAlertKustomizationSuccessCases(now), translateFluxAlertKustomizationFailureCases(now)...)
}

func assertTranslatedDeployEvent(t *testing.T, tc translateFluxAlertCase, got model.DeployEvent) {
	t.Helper()
	assert.Equal(t, tc.wantEvent, got.Event, "Event")
	assert.Equal(t, tc.wantStatus, got.Status, "Status")
	assert.Equal(t, tc.wantJob, got.JobName, "JobName")
	assert.Equal(t, tc.wantRepo, got.Repo, "Repo")
	assert.Equal(t, tc.wantSHA, got.CommitSHA, "CommitSHA")
	assert.Equal(t, tc.wantDetail, got.Details, "Details")
	assert.Equal(t, tc.wantKind, got.SourceKind, "SourceKind")
	assert.False(t, got.Timestamp.IsZero(), "Timestamp is zero, expected set timestamp")
}

func TestTranslateFluxAlertToDeployEvent(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 6, 18, 0, 0, 0, time.UTC)
	tests := append(translateFluxAlertGitRepoCases(now), translateFluxAlertKustomizationCases(now)...)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := TranslateFluxAlertToDeployEvent(tc.alert)
			require.Equal(t, tc.wantOK, ok, "TranslateFluxAlertToDeployEvent() ok")
			if tc.wantOK {
				assertTranslatedDeployEvent(t, tc, got)
			}
		})
	}

	// Zero timestamp fallback
	zeroAlert := model.FluxAlertEvent{
		InvolvedObject: model.FluxInvolvedObject{Kind: "GitRepository", Name: "aerial"},
		Reason:         "NewArtifact",
	}
	evt, ok := TranslateFluxAlertToDeployEvent(zeroAlert)
	assert.True(t, ok, "expected ok=true and non-zero timestamp for zero-time alert")
	assert.False(t, evt.Timestamp.IsZero(), "expected ok=true and non-zero timestamp for zero-time alert")
}

func TestAlertPayloadRepoAndResolveFluxRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		alert    model.FluxAlertEvent
		wantP    string
		wantRepo string
	}{
		{
			name:     "explicit repo field",
			alert:    model.FluxAlertEvent{Repo: "acme/custom"},
			wantP:    "acme/custom",
			wantRepo: "acme/custom",
		},
		{
			name:     "metadata repo field",
			alert:    model.FluxAlertEvent{Metadata: map[string]string{"repo": "acme/meta"}},
			wantP:    "acme/meta",
			wantRepo: "acme/meta",
		},
		{
			name:     "empty repo falls back to the bare default repo",
			alert:    model.FluxAlertEvent{},
			wantP:    "",
			wantRepo: "aerial",
		},
		{
			name:     "bare payload repo passes through",
			alert:    model.FluxAlertEvent{Repo: " mirrormere "},
			wantP:    "mirrormere",
			wantRepo: "mirrormere",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotP := AlertPayloadRepo(tc.alert)
			assert.Equal(t, tc.wantP, gotP, "AlertPayloadRepo()")
			gotRepo := ResolveFluxRepo(tc.alert)
			assert.Equal(t, tc.wantRepo, gotRepo, "ResolveFluxRepo()")
		})
	}
}

func TestIsFluxFailureReason(t *testing.T) {
	t.Parallel()
	failures := []string{"ReconciliationFailed", "HealthCheckFailed", "BuildFailed", "ArtifactFailed", "ValidationFailed"}
	for _, reason := range failures {
		assert.True(t, IsFluxFailureReason(reason), "expected IsFluxFailureReason(%q) = true", reason)
	}
	for _, reason := range []string{"Progressing", "ReconciliationSucceeded", ""} {
		assert.False(t, IsFluxFailureReason(reason), "expected IsFluxFailureReason to return false for non-failures")
	}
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
