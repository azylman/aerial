package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func (f *fakeK8s) EnsureLegacyImagePullSecretIfReferenced(_ context.Context, _, _ string) (bool, error) {
	return false, f.err
}

type recordingLegacySecretK8s struct {
	*fakeK8s

	calls   [][2]string
	created bool
	err     error
}

func (r *recordingLegacySecretK8s) EnsureLegacyImagePullSecretIfReferenced(_ context.Context, namespace, secretName string) (bool, error) {
	r.calls = append(r.calls, [2]string{namespace, secretName})
	if r.err != nil {
		return false, r.err
	}
	return r.created, nil
}

const (
	testPinnedOverridesYAML = `apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: aerial
  namespace: flux-system
spec:
  ref:
    branch: main
    commit: "0123456789abcdef0123456789abcdef01234567"
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: "https://github.com/acme/aerial-config.git"
      AERIAL_CORE_REF: "0123456789abcdef0123456789abcdef01234567"
    substituteFrom:
      - kind: ConfigMap
        name: aerial-core-pin
        optional: true
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
`
	testUnpinnedOverridesYAML = `apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: aerial
  namespace: flux-system
spec:
  ref:
    branch: main
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: "https://github.com/acme/aerial-config.git"
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
`
	testBaseKustomizationYAML = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - cluster-overrides.yaml
`
)

func TestExtractCurrentCorePinCommit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "empty",
			yaml: "",
			want: "",
		},
		{
			name: "unpinned",
			yaml: testUnpinnedOverridesYAML,
			want: "",
		},
		{
			name: "prefers AERIAL_CORE_REF over GitRepository commit",
			yaml: "kind: GitRepository\nmetadata:\n  name: aerial\nspec:\n  ref:\n    commit: " + testCoreSHA2 + "\n---\nkind: Kustomization\nmetadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      AERIAL_CORE_REF: " + testCoreSHA1 + "\n",
			want: testCoreSHA1,
		},
		{
			name: "falls back to GitRepository commit when AERIAL_CORE_REF absent",
			yaml: "kind: GitRepository\nmetadata:\n  name: aerial\nspec:\n  ref:\n    commit: " + testCoreSHA2 + "\n",
			want: testCoreSHA2,
		},
		{
			name: "malformed yaml returns empty",
			yaml: ":\t[bad",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractCurrentCorePinCommit(tc.yaml))
		})
	}
}

func TestExtractCurrentCorePinTags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		yaml string
		want map[string]string
	}{
		{
			name: "empty",
			yaml: "",
			want: map[string]string{},
		},
		{
			name: "malformed yaml",
			yaml: ":\t[bad",
			want: map[string]string{},
		},
		{
			name: "wrong configmap name",
			yaml: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: other\ndata:\n  TAG_AERIAL_ERI: " + testCoreSHA1 + "\n",
			want: map[string]string{},
		},
		{
			name: "valid configmap filters non-tag keys",
			yaml: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: aerial-core-pin\ndata:\n  TAG_AERIAL_ERI: " + testCoreSHA1 + "\n  TAG_AERIAL_ERI_RESTATE: " + testCoreSHA2 + "\n  OTHER_KEY: ignored\n",
			want: map[string]string{
				"TAG_AERIAL_ERI":         testCoreSHA1,
				"TAG_AERIAL_ERI_RESTATE": testCoreSHA2,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractCurrentCorePinTags(tc.yaml))
		})
	}
}

func TestDiffCorePinTags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current map[string]string
		latest  map[string]string
		want    []string
	}{
		{
			name:    "identical tags",
			current: map[string]string{"TAG_AERIAL_ERI": testCoreSHA1},
			latest:  map[string]string{"TAG_AERIAL_ERI": testCoreSHA1},
			want:    nil,
		},
		{
			name: "changed and newly added sorted lexicographically",
			current: map[string]string{
				"TAG_AERIAL_ERI":         testCoreSHA1,
				"TAG_AERIAL_ERI_RESTATE": testCoreSHA1,
			},
			latest: map[string]string{
				"TAG_AERIAL_ERI":         testCoreSHA1,
				"TAG_AERIAL_ERI_RESTATE": testCoreSHA2,
				"TAG_AERIAL_BSKY_MCP":    testCoreSHA3,
				"IGNORED_KEY":            testCoreSHA3,
			},
			want: []string{"bsky-mcp", "eri-restate"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, DiffCorePinTags(tc.current, tc.latest))
		})
	}
}

func TestHandleGetCorePinUpdate_GracefulDegradation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		corePin CorePinFetcher
		appID   int64
	}{
		{
			name:    "unconfigured github repo",
			corePin: &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA1, Tags: map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}}},
			appID:   0,
		},
		{
			name:    "nil core pin fetcher",
			corePin: nil,
			appID:   123,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{
				CorePin:                 tc.corePin,
				K8s:                     &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"}},
				GitHubAppID:             tc.appID,
				GitHubAppInstallationID: 456,
				GitHubAppPrivateKeyPEM:  "pem-data",
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/updates/core-pin", nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var got CorePinUpdateStatus
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, CorePinUpdateStatus{Available: false}, got)
		})
	}
}

func TestHandleGetCorePinUpdate_States(t *testing.T) {
	t.Parallel()

	currentCorePinYAML := RenderCorePinConfigMap(map[string]string{
		"TAG_AERIAL_ERI":         testCoreSHA1,
		"TAG_AERIAL_ERI_RESTATE": testCoreSHA1,
	})

	tests := []struct {
		name          string
		overridesYAML string
		corePinYAML   string
		latestSnap    CorePinSnapshot
		want          CorePinUpdateStatus
	}{
		{
			name:          "unpinned cluster is not nagged",
			overridesYAML: testUnpinnedOverridesYAML,
			latestSnap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags:   map[string]string{"TAG_AERIAL_ERI": testCoreSHA2},
			},
			want: CorePinUpdateStatus{
				Available:       true,
				Pinned:          false,
				LatestCommit:    testCoreSHA2,
				UpdateAvailable: false,
			},
		},
		{
			name:          "pinned and up to date",
			overridesYAML: testPinnedOverridesYAML,
			corePinYAML:   currentCorePinYAML,
			latestSnap: CorePinSnapshot{
				Commit: testCoreSHA1,
				Tags: map[string]string{
					"TAG_AERIAL_ERI":         testCoreSHA1,
					"TAG_AERIAL_ERI_RESTATE": testCoreSHA1,
				},
			},
			want: CorePinUpdateStatus{
				Available:       true,
				Pinned:          true,
				CurrentCommit:   testCoreSHA1,
				LatestCommit:    testCoreSHA1,
				UpdateAvailable: false,
			},
		},
		{
			name:          "pinned behind with skill-only commit (0 changed services)",
			overridesYAML: testPinnedOverridesYAML,
			corePinYAML:   currentCorePinYAML,
			latestSnap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags: map[string]string{
					"TAG_AERIAL_ERI":         testCoreSHA1,
					"TAG_AERIAL_ERI_RESTATE": testCoreSHA1,
				},
			},
			want: CorePinUpdateStatus{
				Available:       true,
				Pinned:          true,
				CurrentCommit:   testCoreSHA1,
				LatestCommit:    testCoreSHA2,
				UpdateAvailable: true,
			},
		},
		{
			name:          "pinned behind with multi-service changes",
			overridesYAML: testPinnedOverridesYAML,
			corePinYAML:   currentCorePinYAML,
			latestSnap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags: map[string]string{
					"TAG_AERIAL_ERI":         testCoreSHA1,
					"TAG_AERIAL_ERI_RESTATE": testCoreSHA2,
					"TAG_AERIAL_SYNAPSE":     testCoreSHA3,
				},
			},
			want: CorePinUpdateStatus{
				Available:       true,
				Pinned:          true,
				CurrentCommit:   testCoreSHA1,
				LatestCommit:    testCoreSHA2,
				UpdateAvailable: true,
				ChangedServices: []string{"eri-restate", "synapse"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				clusterOverridesPath: tc.overridesYAML,
			}
			if tc.corePinYAML != "" {
				files[corePinPath] = tc.corePinYAML
			}
			s := NewServer(Deps{
				CorePin:                 &fakeCorePinFetcher{snap: tc.latestSnap},
				GitHubApp:               &fakeGitHubApp{existingFiles: files},
				K8s:                     &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"}},
				GitHubAppID:             123,
				GitHubAppInstallationID: 456,
				GitHubAppPrivateKeyPEM:  "pem-data",
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/updates/core-pin", nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var got CorePinUpdateStatus
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestHandleGetCorePinUpdate_UpstreamErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		fetchErr error
		readErr  error
	}{
		{
			name:     "core pin fetch error",
			fetchErr: errors.New("lockfile unreachable"),
		},
		{
			name:    "github read file error",
			readErr: errors.New("github 502"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{
				CorePin:                 &fakeCorePinFetcher{err: tc.fetchErr, snap: CorePinSnapshot{Commit: testCoreSHA1, Tags: map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}}},
				GitHubApp:               &fakeGitHubApp{readErr: tc.readErr},
				K8s:                     &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"}},
				GitHubAppID:             123,
				GitHubAppInstallationID: 456,
				GitHubAppPrivateKeyPEM:  "pem-data",
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/updates/core-pin", nil))
			assert.Equal(t, http.StatusBadGateway, rec.Code)
		})
	}
}

func TestHandleApplyCorePinUpdate_HappyPath(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			clusterOverridesPath:  testPinnedOverridesYAML,
			corePinPath:           RenderCorePinConfigMap(map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}),
			kustomizationYAMLPath: testBaseKustomizationYAML,
		},
		pr: githubapp.PRResult{
			DirectCommit: true,
			HTMLURL:      "https://github.com/acme/aerial-config/commit/abc123",
		},
	}
	k8s := &recordingLegacySecretK8s{
		fakeK8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
		},
		created: true,
	}
	s := NewServer(Deps{
		CorePin: &fakeCorePinFetcher{snap: CorePinSnapshot{
			Commit: testCoreSHA2,
			Tags: map[string]string{
				"TAG_AERIAL_ERI":         testCoreSHA2,
				"TAG_AERIAL_ERI_RESTATE": testCoreSHA3,
			},
		}},
		GitHubApp:               gh,
		K8s:                     k8s,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/updates/core-pin", http.NoBody)
	req.Host = "setup.lan:8090"
	req.Header.Set("Origin", "http://setup.lan:8090")
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var got CorePinUpdateResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.True(t, got.Updated)
	assert.Equal(t, testCoreSHA1, got.CurrentCommit)
	assert.Equal(t, testCoreSHA2, got.LatestCommit)
	assert.Equal(t, []string{"eri", "eri-restate"}, got.ChangedServices)
	require.NotNil(t, got.PR)
	assert.Equal(t, "https://github.com/acme/aerial-config/commit/abc123", got.PR.HTMLURL)

	assert.True(t, gh.lastPROpts.DirectCommit)
	assert.Equal(t, "setup/core-pin-update", gh.lastPROpts.Branch)
	assert.Equal(t, "Update Aerial core pin to "+testCoreSHA2[:12], gh.lastPROpts.Title)
	assert.Contains(t, gh.lastPROpts.Files[clusterOverridesPath], testCoreSHA2)
	assert.Contains(t, gh.lastPROpts.Files[corePinPath], testCoreSHA3)
	assert.Contains(t, gh.lastPROpts.Files[kustomizationYAMLPath], "core-pin.yaml")
	assert.Equal(t, []string{"aerial-config"}, k8s.reconcileFluxCalls)
	assert.Equal(t, [][2]string{{"default", "ghcr-creds"}}, k8s.calls)
}

func TestHandleApplyCorePinUpdate_AlreadyCurrentNoOp(t *testing.T) {
	t.Parallel()

	tags := map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			clusterOverridesPath:  testPinnedOverridesYAML,
			corePinPath:           RenderCorePinConfigMap(tags),
			kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n  - core-pin.yaml\n",
		},
	}
	k8s := &recordingLegacySecretK8s{
		fakeK8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
		},
		created: true,
	}
	s := NewServer(Deps{
		CorePin:                 &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA1, Tags: tags}},
		GitHubApp:               gh,
		K8s:                     k8s,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/core-pin", map[string]any{}))
	require.Equal(t, http.StatusOK, rec.Code)

	var got CorePinUpdateResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.False(t, got.Updated)
	assert.Equal(t, testCoreSHA1, got.CurrentCommit)
	assert.Equal(t, testCoreSHA1, got.LatestCommit)
	assert.Nil(t, got.PR)
	assert.Empty(t, gh.lastPROpts.Branch)
	assert.Empty(t, k8s.reconcileFluxCalls)
	assert.Equal(t, [][2]string{{"default", "ghcr-creds"}}, k8s.calls)
}

func TestHandleApplyCorePinUpdate_ErrorPaths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		appID      int64
		corePin    CorePinFetcher
		gh         *fakeGitHubApp
		wantStatus int
	}{
		{
			name:       "malformed json returns 400",
			body:       `{`,
			appID:      123,
			corePin:    &fakeCorePinFetcher{},
			gh:         &fakeGitHubApp{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing github config returns 412",
			body:       `{}`,
			appID:      0,
			corePin:    &fakeCorePinFetcher{},
			gh:         &fakeGitHubApp{},
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:       "nil core pin fetcher returns 503",
			body:       `{}`,
			appID:      123,
			corePin:    nil,
			gh:         &fakeGitHubApp{},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "core pin fetch error returns 502",
			body:       `{}`,
			appID:      123,
			corePin:    &fakeCorePinFetcher{err: errors.New("boom")},
			gh:         &fakeGitHubApp{},
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "read file error returns 502",
			body:       `{}`,
			appID:      123,
			corePin:    &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA2, Tags: map[string]string{"TAG_AERIAL_ERI": testCoreSHA2}}},
			gh:         &fakeGitHubApp{readErr: errors.New("read failed")},
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "unpinned cluster returns 412",
			body:       `{}`,
			appID:      123,
			corePin:    &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA2, Tags: map[string]string{"TAG_AERIAL_ERI": testCoreSHA2}}},
			gh:         &fakeGitHubApp{existingFiles: map[string]string{clusterOverridesPath: testUnpinnedOverridesYAML}},
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:       "create config pr error returns 502",
			body:       `{}`,
			appID:      123,
			corePin:    &fakeCorePinFetcher{snap: CorePinSnapshot{Commit: testCoreSHA2, Tags: map[string]string{"TAG_AERIAL_ERI": testCoreSHA2}}},
			gh:         &fakeGitHubApp{existingFiles: map[string]string{clusterOverridesPath: testPinnedOverridesYAML}, prErr: errors.New("pr failed")},
			wantStatus: http.StatusBadGateway,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{
				CorePin:                 tc.corePin,
				GitHubApp:               tc.gh,
				K8s:                     &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"}},
				GitHubAppID:             tc.appID,
				GitHubAppInstallationID: 456,
				GitHubAppPrivateKeyPEM:  "pem-data",
			})
			req := httptest.NewRequest(http.MethodPost, "/api/updates/core-pin", bytes.NewBufferString(tc.body))
			req.Host = "setup.lan:8090"
			req.Header.Set("Origin", "http://setup.lan:8090")
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestHandleCorePinUpdate_CheckpointHopping(t *testing.T) {
	t.Parallel()

	snap := CorePinSnapshot{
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
				Reason: "pre-drop-legacy-table",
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
			HTMLURL:      "https://github.com/acme/aerial-config/commit/cp1",
		},
	}
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
	}
	s := NewServer(Deps{
		CorePin:                 &fakeCorePinFetcher{snap: snap},
		GitHubApp:               gh,
		K8s:                     k8s,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
	})

	// GET reports next_commit = checkpoint and pending_checkpoints = 1.
	getRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(getRec, newLocalReq(http.MethodGet, "/api/updates/core-pin", nil))
	require.Equal(t, http.StatusOK, getRec.Code)

	var status CorePinUpdateStatus
	require.NoError(t, json.Unmarshal(getRec.Body.Bytes(), &status))
	assert.Equal(t, CorePinUpdateStatus{
		Available:          true,
		Pinned:             true,
		CurrentCommit:      testCoreSHA1,
		LatestCommit:       testCoreSHA3,
		NextCommit:         testCoreSHA2,
		PendingCheckpoints: 1,
		UpdateAvailable:    true,
		ChangedServices:    []string{"eri"},
	}, status)

	// POST pins to the checkpoint rather than skipping to latest.
	postRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(postRec, newLocalReq(http.MethodPost, "/api/updates/core-pin", map[string]any{}))
	require.Equal(t, http.StatusOK, postRec.Code)

	var result CorePinUpdateResult
	require.NoError(t, json.Unmarshal(postRec.Body.Bytes(), &result))
	assert.True(t, result.Updated)
	assert.Equal(t, testCoreSHA1, result.CurrentCommit)
	assert.Equal(t, testCoreSHA3, result.LatestCommit)
	assert.Equal(t, testCoreSHA2, result.NextCommit)
	assert.Equal(t, 1, result.PendingCheckpoints)
	assert.Equal(t, []string{"eri"}, result.ChangedServices)
	assert.Equal(t, "Update Aerial core pin to "+testCoreSHA2[:12], gh.lastPROpts.Title)
	assert.Contains(t, gh.lastPROpts.Files[clusterOverridesPath], testCoreSHA2)
	assert.NotContains(t, gh.lastPROpts.Files[clusterOverridesPath], testCoreSHA3)
	assert.Contains(t, gh.lastPROpts.Files[corePinPath], `TAG_AERIAL_ERI: "`+testCoreSHA2+`"`)
	assert.Contains(t, gh.lastPROpts.Files[corePinPath], `TAG_AERIAL_ERI_RESTATE: "`+testCoreSHA1+`"`)
}

func TestHandleApplyCorePinUpdate_LegacySecretErrorDoesNotBlockUpdate(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			clusterOverridesPath:  testPinnedOverridesYAML,
			corePinPath:           RenderCorePinConfigMap(map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}),
			kustomizationYAMLPath: testBaseKustomizationYAML,
		},
		pr: githubapp.PRResult{
			DirectCommit: true,
			HTMLURL:      "https://github.com/acme/aerial-config/commit/abc123",
		},
	}
	recorder := &recordingLegacySecretK8s{
		fakeK8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
		},
		err: errors.New("k8s api temporarily unavailable"),
	}
	s := NewServer(Deps{
		CorePin: &fakeCorePinFetcher{snap: CorePinSnapshot{
			Commit: testCoreSHA2,
			Tags:   map[string]string{"TAG_AERIAL_ERI": testCoreSHA2},
		}},
		GitHubApp:               gh,
		K8s:                     recorder,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/core-pin", map[string]any{}))
	require.Equal(t, http.StatusOK, rec.Code)

	var got CorePinUpdateResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.True(t, got.Updated)
	assert.Equal(t, testCoreSHA2, got.LatestCommit)
	assert.Equal(t, [][2]string{{"default", "ghcr-creds"}}, recorder.calls)
}

func TestHandleApplyCorePinUpdate_NilK8sDoesNotBlockUpdate(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			clusterOverridesPath:  testPinnedOverridesYAML,
			corePinPath:           RenderCorePinConfigMap(map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}),
			kustomizationYAMLPath: testBaseKustomizationYAML,
		},
		pr: githubapp.PRResult{
			DirectCommit: true,
			HTMLURL:      "https://github.com/acme/aerial-config/commit/abc123",
		},
	}
	s := NewServer(Deps{
		CorePin: &fakeCorePinFetcher{snap: CorePinSnapshot{
			Commit: testCoreSHA2,
			Tags:   map[string]string{"TAG_AERIAL_ERI": testCoreSHA2},
		}},
		GitHubApp:               gh,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/updates/core-pin", map[string]any{
		"config_repo_owner": "acme",
		"config_repo_name":  "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)

	var got CorePinUpdateResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.True(t, got.Updated)
	assert.Equal(t, testCoreSHA2, got.LatestCommit)
}
