package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type deadlineCapturingCorePinFetcher struct {
	snap        CorePinSnapshot
	err         error
	hasDeadline bool
	deadline    time.Time
}

func (f *deadlineCapturingCorePinFetcher) FetchCorePin(ctx context.Context) (CorePinSnapshot, error) {
	f.deadline, f.hasDeadline = ctx.Deadline()
	if f.err != nil {
		return CorePinSnapshot{}, f.err
	}
	return f.snap, nil
}

func seedWizardUpdateRequest(t *testing.T, k8s *fakeK8s, req SystemUpdateRequest) {
	t.Helper()
	raw, err := json.Marshal(req)
	require.NoError(t, err)
	if k8s.wizardState == nil {
		k8s.wizardState = make(map[string][]byte)
	}
	k8s.wizardState[systemUpdateRequestKey] = raw
}

func readStoredUpdateRequest(t *testing.T, k8s *fakeK8s) SystemUpdateRequest {
	t.Helper()
	raw, ok := k8s.wizardState[systemUpdateRequestKey]
	require.True(t, ok, "expected system_update_request key in wizard state")
	var req SystemUpdateRequest
	require.NoError(t, json.Unmarshal(raw, &req))
	return req
}

func newCorePinTestServer(k8s K8sClient, corePin CorePinFetcher, gh *fakeGitHubApp, now func() time.Time) *Server {
	return NewServer(Deps{
		K8s:                     k8s,
		CorePin:                 corePin,
		GitHubApp:               gh,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
		Now:                     now,
	})
}

func TestRequestSystemUpdate_EnumValidation(t *testing.T) {
	t.Parallel()

	invalidActions := []struct {
		name   string
		action SystemUpdateAction
	}{
		{name: "empty action", action: ""},
		{name: "uppercase core", action: "UPDATE_CORE"},
		{name: "unknown action", action: "update_everything"},
		{name: "shell command", action: "update_core; rm -rf /"},
	}

	for _, tc := range invalidActions {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{
				wizardState: map[string][]byte{
					"DISCORD_DEFAULT_CHANNEL_ID": []byte("123456"),
				},
			}
			s := NewServer(Deps{K8s: k8s})

			req, code, err := s.requestSystemUpdate(t.Context(), tc.action, "assistant")
			assert.Nil(t, req)
			assert.Equal(t, http.StatusBadRequest, code)
			require.ErrorContains(t, err, "invalid system update action")
			assert.NotContains(t, k8s.wizardState, systemUpdateRequestKey)
			assert.Equal(t, []byte("123456"), k8s.wizardState["DISCORD_DEFAULT_CHANNEL_ID"])
		})
	}
}

func TestRequestSystemUpdate_QueuedActionsPreserveOtherKeys(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		action      SystemUpdateAction
		requestedBy string
		wantActor   string
	}{
		{name: "update_vm", action: SystemUpdateActionVM, requestedBy: "discord:admin", wantActor: "discord:admin"},
		{name: "update_desktop", action: SystemUpdateActionDesktop, requestedBy: "  ", wantActor: "unknown"},
		{name: "update_all", action: SystemUpdateActionAll, requestedBy: "mcp:updates", wantActor: "mcp:updates"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{
				wizardState: map[string][]byte{
					"DISCORD_DEFAULT_CHANNEL_ID": []byte("100200300"),
					"GITHUB_APP_ID":              []byte("12345"),
				},
			}
			s := NewServer(Deps{
				K8s: k8s,
				Now: func() time.Time { return baseNow },
			})

			got, code, err := s.requestSystemUpdate(t.Context(), tc.action, tc.requestedBy)
			require.NoError(t, err)
			assert.Equal(t, http.StatusAccepted, code)
			require.NotNil(t, got)
			assert.True(t, len(got.ID) > 4)
			assert.Equal(t, tc.action, got.Action)
			assert.Equal(t, SystemUpdateStatusPending, got.Status)
			assert.Equal(t, tc.wantActor, got.RequestedBy)
			assert.Equal(t, baseNow, got.CreatedAt)
			assert.Equal(t, baseNow, got.UpdatedAt)
			assert.Equal(t, baseNow.Add(24*time.Hour), got.ExpiresAt)
			assert.Nil(t, got.LeaseExpiresAt)
			assert.Nil(t, got.StartedAt)
			assert.Nil(t, got.FinishedAt)

			stored := readStoredUpdateRequest(t, k8s)
			assert.Equal(t, *got, stored)
			assert.Equal(t, []byte("100200300"), k8s.wizardState["DISCORD_DEFAULT_CHANNEL_ID"])
			assert.Equal(t, []byte("12345"), k8s.wizardState["GITHUB_APP_ID"])
		})
	}
}

func TestRequestSystemUpdate_ConflictOnActiveRequest(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	activeLease := baseNow.Add(10 * time.Minute)
	cases := []struct {
		name     string
		existing SystemUpdateRequest
	}{
		{
			name: "pending request blocks new request",
			existing: SystemUpdateRequest{
				ID:        "upd-existing-pending",
				Action:    SystemUpdateActionVM,
				Status:    SystemUpdateStatusPending,
				CreatedAt: baseNow.Add(-time.Hour),
				UpdatedAt: baseNow.Add(-time.Hour),
				ExpiresAt: baseNow.Add(23 * time.Hour),
			},
		},
		{
			name: "active running request blocks new request",
			existing: SystemUpdateRequest{
				ID:             "upd-existing-running",
				Action:         SystemUpdateActionAll,
				Status:         SystemUpdateStatusRunning,
				CreatedAt:      baseNow.Add(-5 * time.Minute),
				UpdatedAt:      baseNow.Add(-time.Minute),
				ExpiresAt:      baseNow.Add(23 * time.Hour),
				LeaseExpiresAt: &activeLease,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{}
			seedWizardUpdateRequest(t, k8s, tc.existing)
			s := NewServer(Deps{
				K8s: k8s,
				Now: func() time.Time { return baseNow },
			})

			got, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionDesktop, "discord:admin")
			assert.Nil(t, got)
			assert.Equal(t, http.StatusConflict, code)
			require.ErrorContains(t, err, tc.existing.ID)
		})
	}
}

func TestRequestSystemUpdate_CoreOfflineExecutionAndTimeout(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
		wizardState: map[string][]byte{
			"DISCORD_DEFAULT_CHANNEL_ID": []byte("999"),
		},
	}
	fetcher := &deadlineCapturingCorePinFetcher{
		snap: CorePinSnapshot{
			Commit: testCoreSHA3,
			Tags: map[string]string{
				"TAG_AERIAL_ERI":         testCoreSHA3,
				"TAG_AERIAL_ERI_RESTATE": testCoreSHA3,
			},
			Checkpoints: []CorePinCheckpoint{
				{
					Commit: testCoreSHA2,
					Tags: map[string]string{
						"TAG_AERIAL_ERI":         testCoreSHA2,
						"TAG_AERIAL_ERI_RESTATE": testCoreSHA1,
					},
					Reason: "schema-step",
				},
			},
		},
	}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			clusterOverridesPath:  testPinnedOverridesYAML,
			corePinPath:           RenderCorePinConfigMap(map[string]string{"TAG_AERIAL_ERI": testCoreSHA1, "TAG_AERIAL_ERI_RESTATE": testCoreSHA1}),
			kustomizationYAMLPath: testBaseKustomizationYAML,
		},
		pr: githubapp.PRResult{
			DirectCommit: true,
			HTMLURL:      "https://github.com/acme/aerial-config/commit/cp-offline",
		},
	}
	s := newCorePinTestServer(k8s, fetcher, gh, func() time.Time { return baseNow })

	// No host_seen_at -> host_online is false, yet update_core succeeds directly.
	statusBefore, statusCode, statusErr := s.getSystemUpdateStatus(t.Context())
	require.NoError(t, statusErr)
	assert.Equal(t, http.StatusOK, statusCode)
	assert.False(t, statusBefore.HostOnline)
	assert.Nil(t, statusBefore.HostLastSeenAt)
	assert.True(t, statusBefore.CorePin.UpdateAvailable)

	got, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionCore, "discord:admin")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	require.NotNil(t, got)
	assert.True(t, fetcher.hasDeadline)
	assert.InDelta(t, 60.0, time.Until(fetcher.deadline).Seconds(), 5.0)
	assert.Equal(t, SystemUpdateStatusCompleted, got.Status)
	assert.Equal(t, 1, got.PendingCheckpoints)
	assert.Nil(t, got.LeaseExpiresAt)
	require.NotNil(t, got.StartedAt)
	require.NotNil(t, got.FinishedAt)
	require.NotNil(t, got.CorePinResult)
	assert.True(t, got.CorePinResult.Updated)
	assert.Equal(t, testCoreSHA2, got.CorePinResult.NextCommit)
	assert.Contains(t, got.Summary, "1 checkpoint(s) remaining")
	assert.Equal(t, []byte("999"), k8s.wizardState["DISCORD_DEFAULT_CHANNEL_ID"])

	stored := readStoredUpdateRequest(t, k8s)
	assert.Equal(t, SystemUpdateStatusCompleted, stored.Status)
	assert.Equal(t, got.ID, stored.ID)
}

func TestRequestSystemUpdate_CoreAlreadyUpToDateAndFailureRecovery(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)

	t.Run("already up to date", func(t *testing.T) {
		t.Parallel()
		tags := map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}
		k8s := &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
		}
		gh := &fakeGitHubApp{
			existingFiles: map[string]string{
				clusterOverridesPath:  testPinnedOverridesYAML,
				corePinPath:           RenderCorePinConfigMap(tags),
				kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n  - core-pin.yaml\n",
			},
		}
		s := newCorePinTestServer(k8s, &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA1, Tags: tags}}, gh, func() time.Time { return baseNow })

		got, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionCore, "discord:admin")
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, SystemUpdateStatusCompleted, got.Status)
		assert.Contains(t, got.Summary, "already up to date")
	})

	t.Run("failure persists failed status so queue stays unblocked", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
		}
		s := newCorePinTestServer(k8s, &fakeCorePinFetcher{err: errors.New("lockfile down")}, &fakeGitHubApp{}, func() time.Time { return baseNow })

		got, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionCore, "discord:admin")
		require.ErrorContains(t, err, "lockfile down")
		assert.Equal(t, http.StatusBadGateway, code)
		require.NotNil(t, got)
		assert.Equal(t, SystemUpdateStatusFailed, got.Status)
		assert.Contains(t, got.Error, "lockfile down")
		assert.NotNil(t, got.FinishedAt)
		assert.Nil(t, got.LeaseExpiresAt)

		// Next queued request succeeds because failed update_core did not wedge the queue.
		queued, qCode, qErr := s.requestSystemUpdate(t.Context(), SystemUpdateActionVM, "discord:admin")
		require.NoError(t, qErr)
		assert.Equal(t, http.StatusAccepted, qCode)
		assert.Equal(t, SystemUpdateStatusPending, queued.Status)
	})
}

func TestSystemUpdate_PendingExpiry24Hours(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{}
	s := NewServer(Deps{
		K8s: k8s,
		Now: func() time.Time { return now },
	})

	created, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionVM, "discord:admin")
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, code)

	// Just before 24h: still pending.
	now = now.Add(24*time.Hour - time.Second)
	status, _, err := s.getSystemUpdateStatus(t.Context())
	require.NoError(t, err)
	require.NotNil(t, status.ActiveRequest)
	assert.Equal(t, SystemUpdateStatusPending, status.ActiveRequest.Status)
	assert.Nil(t, status.LastRequest)

	// At 24h: lazily expired and persisted.
	now = now.Add(time.Second)
	status, _, err = s.getSystemUpdateStatus(t.Context())
	require.NoError(t, err)
	assert.Nil(t, status.ActiveRequest)
	require.NotNil(t, status.LastRequest)
	assert.Equal(t, created.ID, status.LastRequest.ID)
	assert.Equal(t, SystemUpdateStatusExpired, status.LastRequest.Status)
	assert.NotNil(t, status.LastRequest.FinishedAt)
	assert.Equal(t, SystemUpdateStatusExpired, readStoredUpdateRequest(t, k8s).Status)

	// New request can now be queued cleanly.
	next, nextCode, nextErr := s.requestSystemUpdate(t.Context(), SystemUpdateActionDesktop, "discord:admin")
	require.NoError(t, nextErr)
	assert.Equal(t, http.StatusAccepted, nextCode)
	assert.Equal(t, SystemUpdateStatusPending, next.Status)
}

func TestSystemUpdate_RunningLeaseExpiryAndCancelRecovery(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{}
	s := NewServer(Deps{
		K8s: k8s,
		Now: func() time.Time { return now },
	})

	created, _, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionAll, "discord:admin")
	require.NoError(t, err)

	claimed, code, err := s.claimSystemUpdate(t.Context(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, SystemUpdateStatusRunning, claimed.Status)
	require.NotNil(t, claimed.LeaseExpiresAt)
	assert.Equal(t, now.Add(45*time.Minute), *claimed.LeaseExpiresAt)

	// Active lease: cancel rejected with 409 Conflict.
	now = now.Add(44*time.Minute + 59*time.Second)
	cancelled, cCode, cErr := s.cancelSystemUpdate(t.Context(), created.ID)
	assert.Nil(t, cancelled)
	assert.Equal(t, http.StatusConflict, cCode)
	require.ErrorContains(t, cErr, "active running")

	// Expired lease: cancel succeeds to recover wedged queue.
	now = now.Add(time.Second)
	cancelled, cCode, cErr = s.cancelSystemUpdate(t.Context(), created.ID)
	require.NoError(t, cErr)
	assert.Equal(t, http.StatusOK, cCode)
	assert.Equal(t, SystemUpdateStatusCancelled, cancelled.Status)
	assert.Nil(t, cancelled.LeaseExpiresAt)
	assert.NotNil(t, cancelled.FinishedAt)
	assert.Equal(t, SystemUpdateStatusCancelled, readStoredUpdateRequest(t, k8s).Status)

	// Expired running request is also transitioned on poll and report.
	t.Run("poll expires stale running lease", func(t *testing.T) {
		t.Parallel()
		tNow := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
		expiredLease := tNow.Add(-time.Minute)
		pk8s := &fakeK8s{}
		seedWizardUpdateRequest(t, pk8s, SystemUpdateRequest{
			ID:             "upd-stale-run",
			Action:         SystemUpdateActionVM,
			Status:         SystemUpdateStatusRunning,
			CreatedAt:      tNow.Add(-time.Hour),
			UpdatedAt:      tNow.Add(-46 * time.Minute),
			ExpiresAt:      tNow.Add(23 * time.Hour),
			LeaseExpiresAt: &expiredLease,
		})
		ps := NewServer(Deps{K8s: pk8s, Now: func() time.Time { return tNow }})

		pending, pCode, pErr := ps.pollPendingSystemUpdate(t.Context())
		require.NoError(t, pErr)
		assert.Equal(t, http.StatusOK, pCode)
		assert.Nil(t, pending)
		assert.Equal(t, SystemUpdateStatusExpired, readStoredUpdateRequest(t, pk8s).Status)
	})
}

func TestCancelSystemUpdate_ErrorsAndPendingSuccess(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		hasReq     bool
		stored     SystemUpdateRequest
		cancelID   string
		wantStatus int
	}{
		{name: "empty id", cancelID: "  ", wantStatus: http.StatusBadRequest},
		{name: "no request", hasReq: false, cancelID: "upd-missing", wantStatus: http.StatusNotFound},
		{
			name:   "mismatched id",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:        "upd-current",
				Action:    SystemUpdateActionVM,
				Status:    SystemUpdateStatusPending,
				ExpiresAt: now.Add(time.Hour),
			},
			cancelID:   "upd-other",
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:   "completed request conflict",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:     "upd-done",
				Action: SystemUpdateActionVM,
				Status: SystemUpdateStatusCompleted,
			},
			cancelID:   "upd-done",
			wantStatus: http.StatusConflict,
		},
		{
			name:   "expired pending request expires and returns 409",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:        "upd-exp-pend",
				Action:    SystemUpdateActionVM,
				Status:    SystemUpdateStatusPending,
				ExpiresAt: now.Add(-time.Second),
			},
			cancelID:   "upd-exp-pend",
			wantStatus: http.StatusConflict,
		},
		{
			name:   "pending request cancelled",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:        "upd-pend",
				Action:    SystemUpdateActionDesktop,
				Status:    SystemUpdateStatusPending,
				ExpiresAt: now.Add(time.Hour),
			},
			cancelID:   "upd-pend",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{}
			if tc.hasReq {
				seedWizardUpdateRequest(t, k8s, tc.stored)
			}
			s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})

			got, code, err := s.cancelSystemUpdate(t.Context(), tc.cancelID)
			assert.Equal(t, tc.wantStatus, code)
			if tc.wantStatus == http.StatusOK {
				require.NoError(t, err)
				assert.Equal(t, SystemUpdateStatusCancelled, got.Status)
				assert.NotNil(t, got.FinishedAt)
			} else {
				assert.Nil(t, got)
				require.Error(t, err)
				if tc.stored.ID == "upd-exp-pend" {
					assert.Equal(t, SystemUpdateStatusExpired, readStoredUpdateRequest(t, k8s).Status)
				}
			}
		})
	}
}

func TestClaimSystemUpdate_Errors(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	activeLease := now.Add(time.Hour)
	cases := []struct {
		name       string
		hasReq     bool
		stored     SystemUpdateRequest
		claimID    string
		wantStatus int
	}{
		{name: "empty id", claimID: "", wantStatus: http.StatusBadRequest},
		{name: "missing request returns 412", claimID: "upd-none", wantStatus: http.StatusPreconditionFailed},
		{
			name:   "id mismatch returns 412",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:        "upd-real",
				Action:    SystemUpdateActionVM,
				Status:    SystemUpdateStatusPending,
				ExpiresAt: now.Add(time.Hour),
			},
			claimID:    "upd-wrong",
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:   "expired pending returns 409",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:        "upd-expired",
				Action:    SystemUpdateActionVM,
				Status:    SystemUpdateStatusPending,
				ExpiresAt: now.Add(-time.Second),
			},
			claimID:    "upd-expired",
			wantStatus: http.StatusConflict,
		},
		{
			name:   "already running returns 409",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:             "upd-run",
				Action:         SystemUpdateActionVM,
				Status:         SystemUpdateStatusRunning,
				ExpiresAt:      now.Add(time.Hour),
				LeaseExpiresAt: &activeLease,
			},
			claimID:    "upd-run",
			wantStatus: http.StatusConflict,
		},
		{
			name:   "already completed returns 409",
			hasReq: true,
			stored: SystemUpdateRequest{
				ID:     "upd-done",
				Action: SystemUpdateActionVM,
				Status: SystemUpdateStatusCompleted,
			},
			claimID:    "upd-done",
			wantStatus: http.StatusConflict,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{}
			if tc.hasReq {
				seedWizardUpdateRequest(t, k8s, tc.stored)
			}
			s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})

			got, code, err := s.claimSystemUpdate(t.Context(), tc.claimID)
			assert.Nil(t, got)
			assert.Equal(t, tc.wantStatus, code)
			require.Error(t, err)
			if tc.stored.ID == "upd-expired" {
				assert.Equal(t, SystemUpdateStatusExpired, readStoredUpdateRequest(t, k8s).Status)
			}
		})
	}
}

func TestReportSystemUpdate_FencingAndLifecycle(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{}
	s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})

	created, _, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionAll, "discord:admin")
	require.NoError(t, err)

	// Reporting before claim returns 409.
	_, code, err := s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{
		ID:     created.ID,
		Status: SystemUpdateStatusRunning,
	})
	assert.Equal(t, http.StatusConflict, code)
	require.Error(t, err)

	_, _, err = s.claimSystemUpdate(t.Context(), created.ID)
	require.NoError(t, err)

	// Validation errors.
	_, code, err = s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{ID: "", Status: SystemUpdateStatusRunning})
	assert.Equal(t, http.StatusBadRequest, code)
	require.Error(t, err)

	_, code, err = s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{ID: created.ID, Status: SystemUpdateStatusPending})
	assert.Equal(t, http.StatusBadRequest, code)
	require.Error(t, err)

	// Fenced ID mismatch returns 412.
	_, code, err = s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{ID: "upd-stale", Status: SystemUpdateStatusCompleted})
	assert.Equal(t, http.StatusPreconditionFailed, code)
	require.Error(t, err)

	// Running heartbeat extends lease and updates summary.
	now = now.Add(20 * time.Minute)
	hb, code, err := s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{
		ID:                 created.ID,
		Status:             SystemUpdateStatusRunning,
		Summary:            "VM updated; applying Core pin",
		PendingCheckpoints: 2,
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, SystemUpdateStatusRunning, hb.Status)
	assert.Equal(t, "VM updated; applying Core pin", hb.Summary)
	assert.Equal(t, 2, hb.PendingCheckpoints)
	require.NotNil(t, hb.LeaseExpiresAt)
	assert.Equal(t, now.Add(45*time.Minute), *hb.LeaseExpiresAt)

	// Completing preserves summary when omitted, records core_pin_result, clears lease.
	now = now.Add(5 * time.Minute)
	done, code, err := s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{
		ID:                 created.ID,
		Status:             SystemUpdateStatusCompleted,
		Error:              "",
		PendingCheckpoints: 0,
		CorePinResult:      &CorePinUpdateResult{Updated: true, CurrentCommit: testCoreSHA1, LatestCommit: testCoreSHA2},
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, SystemUpdateStatusCompleted, done.Status)
	assert.Equal(t, "VM updated; applying Core pin", done.Summary)
	assert.Equal(t, 0, done.PendingCheckpoints)
	require.NotNil(t, done.CorePinResult)
	assert.Equal(t, testCoreSHA2, done.CorePinResult.LatestCommit)
	assert.Nil(t, done.LeaseExpiresAt)
	require.NotNil(t, done.FinishedAt)

	// Late report on terminal request returns 409.
	_, code, err = s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{
		ID:     created.ID,
		Status: SystemUpdateStatusFailed,
		Error:  "late failure",
	})
	assert.Equal(t, http.StatusConflict, code)
	require.Error(t, err)
}

func TestReportSystemUpdate_ExpiredLeaseRejected(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	expiredLease := now.Add(-time.Second)
	k8s := &fakeK8s{}
	seedWizardUpdateRequest(t, k8s, SystemUpdateRequest{
		ID:             "upd-exp-lease",
		Action:         SystemUpdateActionDesktop,
		Status:         SystemUpdateStatusRunning,
		ExpiresAt:      now.Add(23 * time.Hour),
		LeaseExpiresAt: &expiredLease,
	})
	s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})

	got, code, err := s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{
		ID:     "upd-exp-lease",
		Status: SystemUpdateStatusRunning,
		Error:  "still alive",
	})
	assert.Nil(t, got)
	assert.Equal(t, http.StatusConflict, code)
	require.ErrorContains(t, err, "expired")
	assert.Equal(t, SystemUpdateStatusExpired, readStoredUpdateRequest(t, k8s).Status)
}

func TestSystemUpdate_HostOnlineFreshness(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			"KEEP_ME": []byte("yes"),
		},
	}
	s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})

	pending, code, err := s.pollPendingSystemUpdate(t.Context())
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Nil(t, pending)
	assert.Equal(t, []byte("2026-12-21T16:00:00Z"), k8s.wizardState[systemUpdateHostSeenAtKey])
	assert.Equal(t, []byte("yes"), k8s.wizardState["KEEP_ME"])

	// 59s -> online.
	now = now.Add(59 * time.Second)
	status, _, err := s.getSystemUpdateStatus(t.Context())
	require.NoError(t, err)
	assert.True(t, status.HostOnline)
	require.NotNil(t, status.HostLastSeenAt)

	// 60s -> still online.
	now = now.Add(time.Second)
	status, _, err = s.getSystemUpdateStatus(t.Context())
	require.NoError(t, err)
	assert.True(t, status.HostOnline)

	// 61s -> offline.
	now = now.Add(time.Second)
	status, _, err = s.getSystemUpdateStatus(t.Context())
	require.NoError(t, err)
	assert.False(t, status.HostOnline)
}

func TestSystemUpdate_MalformedWizardStateAndK8sFailures(t *testing.T) {
	t.Parallel()

	t.Run("malformed json in wizard state is ignored gracefully", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{
			wizardState: map[string][]byte{
				systemUpdateRequestKey:    []byte("{not-json"),
				systemUpdateHostSeenAtKey: []byte("not-a-timestamp"),
			},
		}
		s := NewServer(Deps{K8s: k8s})

		status, code, err := s.getSystemUpdateStatus(t.Context())
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, code)
		assert.False(t, status.HostOnline)
		assert.Nil(t, status.HostLastSeenAt)
		assert.Nil(t, status.ActiveRequest)
		assert.Nil(t, status.LastRequest)
	})

	t.Run("nil k8s returns 503", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{})

		_, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionVM, "x")
		assert.Equal(t, http.StatusServiceUnavailable, code)
		require.Error(t, err)

		_, code, err = s.cancelSystemUpdate(t.Context(), "upd-1")
		assert.Equal(t, http.StatusServiceUnavailable, code)
		require.Error(t, err)

		_, code, err = s.pollPendingSystemUpdate(t.Context())
		assert.Equal(t, http.StatusServiceUnavailable, code)
		require.Error(t, err)

		_, code, err = s.claimSystemUpdate(t.Context(), "upd-1")
		assert.Equal(t, http.StatusServiceUnavailable, code)
		require.Error(t, err)

		_, code, err = s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{ID: "upd-1", Status: SystemUpdateStatusRunning})
		assert.Equal(t, http.StatusServiceUnavailable, code)
		require.Error(t, err)
	})

	t.Run("k8s read and write failures return 502", func(t *testing.T) {
		t.Parallel()
		readFail := &fakeK8s{getWizardStateErr: errors.New("k8s down")}
		sr := NewServer(Deps{K8s: readFail})

		_, code, err := sr.getSystemUpdateStatus(t.Context())
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sr.requestSystemUpdate(t.Context(), SystemUpdateActionVM, "x")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sr.cancelSystemUpdate(t.Context(), "upd-1")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sr.pollPendingSystemUpdate(t.Context())
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sr.claimSystemUpdate(t.Context(), "upd-1")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sr.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{ID: "upd-1", Status: SystemUpdateStatusRunning})
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)

		now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
		writeFail := &fakeK8s{applyWizardStateErr: errors.New("patch denied")}
		seedWizardUpdateRequest(t, writeFail, SystemUpdateRequest{
			ID:        "upd-w",
			Action:    SystemUpdateActionVM,
			Status:    SystemUpdateStatusPending,
			ExpiresAt: now.Add(-time.Second),
		})
		sw := NewServer(Deps{K8s: writeFail, Now: func() time.Time { return now }})

		_, code, err = sw.getSystemUpdateStatus(t.Context())
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sw.pollPendingSystemUpdate(t.Context())
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sw.claimSystemUpdate(t.Context(), "upd-w")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sw.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{ID: "upd-w", Status: SystemUpdateStatusRunning})
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sw.cancelSystemUpdate(t.Context(), "upd-w")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)

		writeFail2 := &fakeK8s{applyWizardStateErr: errors.New("patch denied")}
		sw2 := NewServer(Deps{K8s: writeFail2, Now: func() time.Time { return now }})
		_, code, err = sw2.requestSystemUpdate(t.Context(), SystemUpdateActionVM, "x")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
		_, code, err = sw2.requestSystemUpdate(t.Context(), SystemUpdateActionCore, "x")
		assert.Equal(t, http.StatusBadGateway, code)
		require.Error(t, err)
	})
}

func TestSystemUpdate_HTTPHandlers(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{}
	s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})
	handler := s.Handler()

	// Missing X-Aerial-Setup header on pending GET returns 403 and does not record heartbeat.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/updates/requests/pending", nil))
	require.Equal(t, http.StatusForbidden, rec.Code)
	assert.NotContains(t, k8s.wizardState, systemUpdateHostSeenAtKey)

	// Empty poll with X-Aerial-Setup header returns {"request":null} and records heartbeat.
	newPendingPollReq := func() *http.Request {
		req := newLocalReq(http.MethodGet, "/api/updates/requests/pending", nil)
		req.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
		return req
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newPendingPollReq())
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"request":null}`, rec.Body.String())
	assert.Equal(t, []byte("2026-12-21T16:00:00Z"), k8s.wizardState[systemUpdateHostSeenAtKey])

	// Queue a pending request and verify poll -> claim -> report.
	created, _, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionVM, "discord:admin")
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newPendingPollReq())
	require.Equal(t, http.StatusOK, rec.Code)
	var pollResp struct {
		Request *SystemUpdateRequest `json:"request"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &pollResp))
	require.NotNil(t, pollResp.Request)
	assert.Equal(t, created.ID, pollResp.Request.ID)

	// CSRF guard blocks mutating requests without X-Aerial-Setup header.
	bareReq := httptest.NewRequest(http.MethodPost, "/api/updates/requests/claim", bytes.NewBufferString(`{"id":"`+created.ID+`"}`))
	bareReq.Host = "setup.lan:8090"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, bareReq)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Malformed JSON on claim and report returns 400.
	badClaim := httptest.NewRequest(http.MethodPost, "/api/updates/requests/claim", bytes.NewBufferString(`{`))
	badClaim.Host = "setup.lan:8090"
	badClaim.Header.Set("Origin", "http://setup.lan:8090")
	badClaim.Header.Set("X-Aerial-Setup", "1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, badClaim)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	badReport := httptest.NewRequest(http.MethodPost, "/api/updates/requests/report", bytes.NewBufferString(`{`))
	badReport.Host = "setup.lan:8090"
	badReport.Header.Set("Origin", "http://setup.lan:8090")
	badReport.Header.Set("X-Aerial-Setup", "1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, badReport)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Valid claim.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/requests/claim", map[string]string{"id": created.ID}))
	require.Equal(t, http.StatusOK, rec.Code)
	var claimed SystemUpdateRequest
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &claimed))
	assert.Equal(t, SystemUpdateStatusRunning, claimed.Status)

	// Fenced report mismatch -> 412.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/requests/report", SystemUpdateReportRequest{
		ID:     "upd-wrong",
		Status: SystemUpdateStatusCompleted,
	}))
	assert.Equal(t, http.StatusPreconditionFailed, rec.Code)

	// Active running DELETE -> 409.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodDelete, "/api/updates/requests/"+created.ID, nil))
	assert.Equal(t, http.StatusConflict, rec.Code)

	// Valid completion report.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/requests/report", SystemUpdateReportRequest{
		ID:      created.ID,
		Status:  SystemUpdateStatusCompleted,
		Summary: "VM updated",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	var finished SystemUpdateRequest
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &finished))
	assert.Equal(t, SystemUpdateStatusCompleted, finished.Status)
	assert.Equal(t, "VM updated", finished.Summary)

	// Queue another request and cancel via DELETE.
	second, _, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionDesktop, "discord:admin")
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodDelete, "/api/updates/requests/"+second.ID, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var cancelled SystemUpdateRequest
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cancelled))
	assert.Equal(t, SystemUpdateStatusCancelled, cancelled.Status)

	// Nil K8s on pending GET returns 503.
	nilServer := NewServer(Deps{})
	rec = httptest.NewRecorder()
	nilServer.Handler().ServeHTTP(rec, newPendingPollReq())
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	// Claiming an unknown ID over HTTP returns 412.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/requests/claim", map[string]string{"id": "upd-unknown"}))
	assert.Equal(t, http.StatusPreconditionFailed, rec.Code)
}

type nthFailWizardStateK8s struct {
	*fakeK8s

	getCalls        int
	applyCalls      int
	failGetOnCall   int
	failApplyOnCall int
	failErr         error
}

func (f *nthFailWizardStateK8s) GetWizardState(ctx context.Context) (map[string]string, error) {
	f.getCalls++
	if f.failGetOnCall > 0 && f.getCalls == f.failGetOnCall {
		return nil, f.failErr
	}
	return f.fakeK8s.GetWizardState(ctx)
}

func (f *nthFailWizardStateK8s) ApplyWizardState(ctx context.Context, data map[string][]byte) error {
	f.applyCalls++
	if f.failApplyOnCall > 0 && f.applyCalls == f.failApplyOnCall {
		return f.failErr
	}
	return f.fakeK8s.ApplyWizardState(ctx, data)
}

func TestGetSystemUpdateStatus_PropagatesCorePinError(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
	}
	s := newCorePinTestServer(k8s, &fakeCorePinFetcher{err: errors.New("core pin 502")}, &fakeGitHubApp{}, func() time.Time { return now })

	_, code, err := s.getSystemUpdateStatus(t.Context())
	assert.Equal(t, http.StatusBadGateway, code)
	require.ErrorContains(t, err, "core pin 502")
}

func TestClaimAndReportSystemUpdate_PersistFailures(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{applyWizardStateErr: errors.New("write denied")}
	seedWizardUpdateRequest(t, k8s, SystemUpdateRequest{
		ID:        "upd-save-claim",
		Action:    SystemUpdateActionVM,
		Status:    SystemUpdateStatusPending,
		ExpiresAt: now.Add(time.Hour),
	})
	s := NewServer(Deps{K8s: k8s, Now: func() time.Time { return now }})

	_, code, err := s.claimSystemUpdate(t.Context(), "upd-save-claim")
	assert.Equal(t, http.StatusBadGateway, code)
	require.ErrorContains(t, err, "write denied")

	activeLease := now.Add(time.Hour)
	seedWizardUpdateRequest(t, k8s, SystemUpdateRequest{
		ID:             "upd-save-report",
		Action:         SystemUpdateActionVM,
		Status:         SystemUpdateStatusRunning,
		ExpiresAt:      now.Add(time.Hour),
		LeaseExpiresAt: &activeLease,
	})
	_, code, err = s.reportSystemUpdate(t.Context(), SystemUpdateReportRequest{
		ID:     "upd-save-report",
		Status: SystemUpdateStatusCompleted,
	})
	assert.Equal(t, http.StatusBadGateway, code)
	require.ErrorContains(t, err, "write denied")
}

func TestRequestSystemUpdate_CoreFinalizeWriteFailure(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	tags := map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			clusterOverridesPath:  testPinnedOverridesYAML,
			corePinPath:           RenderCorePinConfigMap(tags),
			kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n  - core-pin.yaml\n",
		},
	}
	k8sSuccess := &nthFailWizardStateK8s{
		fakeK8s:         &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"}},
		failGetOnCall:   2,
		failApplyOnCall: 2,
		failErr:         errors.New("finalize write failed"),
	}
	s := newCorePinTestServer(k8sSuccess, &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA1, Tags: tags}}, gh, func() time.Time { return now })
	_, code, err := s.requestSystemUpdate(t.Context(), SystemUpdateActionCore, "discord:admin")
	assert.Equal(t, http.StatusBadGateway, code)
	require.ErrorContains(t, err, "finalize write failed")

	k8sFail := &nthFailWizardStateK8s{
		fakeK8s:         &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"}},
		failApplyOnCall: 2,
		failErr:         errors.New("finalize write failed"),
	}
	sf := newCorePinTestServer(k8sFail, &fakeCorePinFetcher{err: errors.New("lockfile unavailable")}, &fakeGitHubApp{}, func() time.Time { return now })
	_, code, err = sf.requestSystemUpdate(t.Context(), SystemUpdateActionCore, "discord:admin")
	assert.Equal(t, http.StatusBadGateway, code)
	require.ErrorContains(t, err, "lockfile unavailable")
}
