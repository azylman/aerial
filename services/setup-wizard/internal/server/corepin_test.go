package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

const (
	testCoreSHA1 = "0123456789abcdef0123456789abcdef01234567"
	testCoreSHA2 = "fedcba9876543210fedcba9876543210fedcba98"
	testCoreSHA3 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestHTTPCorePinFetcher_Valid(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"commit":"` + testCoreSHA1 + `","tags":{"TAG_AERIAL_ERI":"` + testCoreSHA2 + `","TAG_AERIAL_BSKY_MCP":"` + testCoreSHA3 + `"}}`))
	}))
	t.Cleanup(srv.Close)

	fetcher := NewHTTPCorePinFetcher(srv.URL, srv.Client())
	snap, err := fetcher.FetchCorePin(t.Context())
	require.NoError(t, err)
	assert.Equal(t, testCoreSHA1, snap.Commit)
	assert.Equal(t, map[string]string{
		"TAG_AERIAL_ERI":      testCoreSHA2,
		"TAG_AERIAL_BSKY_MCP": testCoreSHA3,
	}, snap.Tags)
}

func TestHTTPCorePinFetcher_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{
			name:    "non-200 status",
			status:  http.StatusNotFound,
			body:    `not found`,
			wantErr: "HTTP 404",
		},
		{
			name:    "invalid json",
			status:  http.StatusOK,
			body:    `{bad`,
			wantErr: "decode core pin lockfile",
		},
		{
			name:    "invalid commit sha",
			status:  http.StatusOK,
			body:    `{"commit":"not-a-sha","tags":{"TAG_AERIAL_ERI":"` + testCoreSHA1 + `"}}`,
			wantErr: "40-char lowercase hex SHA",
		},
		{
			name:    "uppercase commit sha rejected",
			status:  http.StatusOK,
			body:    `{"commit":"` + strings.ToUpper(testCoreSHA1) + `","tags":{"TAG_AERIAL_ERI":"` + testCoreSHA1 + `"}}`,
			wantErr: "40-char lowercase hex SHA",
		},
		{
			name:    "empty tags rejected",
			status:  http.StatusOK,
			body:    `{"commit":"` + testCoreSHA1 + `","tags":{}}`,
			wantErr: "must not be empty",
		},
		{
			name:    "invalid tag key rejected",
			status:  http.StatusOK,
			body:    `{"commit":"` + testCoreSHA1 + `","tags":{"BAD_KEY":"` + testCoreSHA1 + `"}}`,
			wantErr: "invalid core pin tag key",
		},
		{
			name:    "invalid tag sha rejected",
			status:  http.StatusOK,
			body:    `{"commit":"` + testCoreSHA1 + `","tags":{"TAG_AERIAL_ERI":"latest"}}`,
			wantErr: "invalid core pin SHA",
		},
		{
			name:    "oversized body rejected",
			status:  http.StatusOK,
			body:    strings.Repeat("a", maxCorePinBodyBytes+64),
			wantErr: "exceeds 1 MiB",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			fetcher := NewHTTPCorePinFetcher(srv.URL, srv.Client())
			_, err := fetcher.FetchCorePin(t.Context())
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestHTTPCorePinFetcher_EmptyURL(t *testing.T) {
	t.Parallel()

	fetcher := NewHTTPCorePinFetcher("  ", nil)
	_, err := fetcher.FetchCorePin(t.Context())
	require.Error(t, err)
	assert.ErrorContains(t, err, "URL is required")

	badFetcher := NewHTTPCorePinFetcher("://bad-url", nil)
	_, err = badFetcher.FetchCorePin(t.Context())
	require.Error(t, err)
	assert.ErrorContains(t, err, "build core pin request")
}

func TestPatchClusterOverridesCorePin_FallbackAndNoOpDocuments(t *testing.T) {
	t.Parallel()

	// GitRepository/aerial without branch inserts commit right under ref:.
	noBranch := "kind: GitRepository\nmetadata:\n  name: aerial\nspec:\n  ref:\n    tag: v1\n"
	got, changed := PatchClusterOverridesCorePin(noBranch, testCoreSHA1)
	require.True(t, changed)
	assert.Contains(t, got, "  ref:\n    commit: \""+testCoreSHA1+"\"")

	// GitRepository/aerial without ref: is a no-op.
	noRef := "kind: GitRepository\nmetadata:\n  name: aerial\nspec:\n  interval: 5m\n"
	got, changed = PatchClusterOverridesCorePin(noRef, testCoreSHA1)
	assert.False(t, changed)
	assert.Equal(t, noRef, got)

	// Kustomization/aerial-core with substitute: but no AERIAL_CONFIG_REPO_URL inserts under substitute:.
	noAnchor := "kind: Kustomization\nmetadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      FOO: bar\n"
	got, changed = PatchClusterOverridesCorePin(noAnchor, testCoreSHA1)
	require.True(t, changed)
	assert.Contains(t, got, "    substitute:\n      AERIAL_CORE_REF: \""+testCoreSHA1+"\"")

	// Kustomization/aerial-core without substitute: or substituteFrom: is a no-op.
	noPostBuild := "kind: Kustomization\nmetadata:\n  name: aerial-core\nspec:\n  prune: true\n"
	got, changed = PatchClusterOverridesCorePin(noPostBuild, testCoreSHA1)
	assert.False(t, changed)
	assert.Equal(t, noPostBuild, got)

	// Unrelated document is untouched.
	unrelated := "kind: ConfigMap\nmetadata:\n  name: other\ndata:\n  a: b\n"
	got, changed = PatchClusterOverridesCorePin(unrelated, testCoreSHA1)
	assert.False(t, changed)
	assert.Equal(t, unrelated, got)
}

func TestRenderCorePinConfigMap(t *testing.T) {
	t.Parallel()

	rendered := RenderCorePinConfigMap(map[string]string{
		"TAG_AERIAL_VANADIS": testCoreSHA2,
		"TAG_AERIAL_ERI":     testCoreSHA1,
	})

	// Keys must be sorted lexicographically.
	eriIdx := strings.Index(rendered, "TAG_AERIAL_ERI:")
	vanadisIdx := strings.Index(rendered, "TAG_AERIAL_VANADIS:")
	require.Greater(t, eriIdx, 0)
	require.Greater(t, vanadisIdx, eriIdx)

	var cm struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name        string            `yaml:"name"`
			Namespace   string            `yaml:"namespace"`
			Annotations map[string]string `yaml:"annotations"`
			Labels      map[string]string `yaml:"labels"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(rendered), &cm))
	assert.Equal(t, "v1", cm.APIVersion)
	assert.Equal(t, "ConfigMap", cm.Kind)
	assert.Equal(t, "aerial-core-pin", cm.Metadata.Name)
	assert.Equal(t, "flux-system", cm.Metadata.Namespace)
	assert.Equal(t, "disabled", cm.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
	assert.Equal(t, "Enabled", cm.Metadata.Labels["reconcile.fluxcd.io/watch"])
	assert.Equal(t, map[string]string{
		"TAG_AERIAL_ERI":     testCoreSHA1,
		"TAG_AERIAL_VANADIS": testCoreSHA2,
	}, cm.Data)
}

func TestPatchClusterOverridesCorePin_MixedIndentAndIdempotent(t *testing.T) {
	t.Parallel()

	input := `# Cluster overrides
apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: aerial
  namespace: flux-system
spec:
  interval: 5m
  url: https://github.com/azylman/aerial.git
  ref:
    branch: main
---
# Infra uses 6-space substituteFrom list indent
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
---
# Migrate uses 6-space substituteFrom list indent
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-migrate
  namespace: flux-system
spec:
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
---
# Core uses 4-space substituteFrom list indent
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  postBuild:
    substituteFrom:
    - kind: ConfigMap
      name: aerial-image-tags
      optional: true
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`

	patched, changed := PatchClusterOverridesCorePin(input, testCoreSHA1)
	require.True(t, changed)

	// Comments preserved.
	assert.Contains(t, patched, "# Cluster overrides")
	assert.Contains(t, patched, "# Infra uses 6-space substituteFrom list indent")
	assert.Contains(t, patched, "# Migrate uses 6-space substituteFrom list indent")
	assert.Contains(t, patched, "# Core uses 4-space substituteFrom list indent")

	docs := strings.Split(patched, "\n---\n")
	require.Len(t, docs, 4)

	// Doc 0: GitRepository/aerial has branch + commit.
	assert.Contains(t, docs[0], "    branch: main\n    commit: \""+testCoreSHA1+"\"")

	// Doc 1: aerial-infra preserves 6-space indent and places aerial-core-pin before aerial-image-tags.
	assert.Contains(t, docs[1], "      - kind: ConfigMap\n        name: aerial-core-pin\n        optional: true\n      - kind: ConfigMap\n        name: aerial-image-tags")

	// Doc 2: aerial-migrate preserves 6-space indent and places aerial-core-pin before aerial-image-tags.
	assert.Contains(t, docs[2], "      - kind: ConfigMap\n        name: aerial-core-pin\n        optional: true\n      - kind: ConfigMap\n        name: aerial-image-tags")

	// Doc 3: aerial-core preserves 4-space indent, places aerial-core-pin before aerial-image-tags, and sets AERIAL_CORE_REF.
	assert.Contains(t, docs[3], "    - kind: ConfigMap\n      name: aerial-core-pin\n      optional: true\n    - kind: ConfigMap\n      name: aerial-image-tags")
	assert.Contains(t, docs[3], "      AERIAL_CORE_REF: \""+testCoreSHA1+"\"")

	// Idempotent when run again with the same commit.
	again, changedAgain := PatchClusterOverridesCorePin(patched, testCoreSHA1)
	assert.False(t, changedAgain)
	assert.Equal(t, patched, again)

	// Updating to a new commit updates commit and AERIAL_CORE_REF in place without duplicating substituteFrom.
	updated, changedUpdated := PatchClusterOverridesCorePin(patched, testCoreSHA2)
	require.True(t, changedUpdated)
	assert.Contains(t, updated, `commit: "`+testCoreSHA2+`"`)
	assert.Contains(t, updated, `AERIAL_CORE_REF: "`+testCoreSHA2+`"`)
	assert.NotContains(t, updated, testCoreSHA1)
	assert.Equal(t, 3, strings.Count(updated, "name: aerial-core-pin"))
}

type parsedOverrideDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Interval  string `yaml:"interval"`
		Timeout   string `yaml:"timeout"`
		Path      string `yaml:"path"`
		Prune     bool   `yaml:"prune"`
		Wait      bool   `yaml:"wait"`
		DependsOn []struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"dependsOn"`
		SourceRef struct {
			Kind string `yaml:"kind"`
			Name string `yaml:"name"`
		} `yaml:"sourceRef"`
		PostBuild struct {
			Substitute     map[string]string `yaml:"substitute"`
			SubstituteFrom []struct {
				Kind     string `yaml:"kind"`
				Name     string `yaml:"name"`
				Optional bool   `yaml:"optional"`
			} `yaml:"substituteFrom"`
		} `yaml:"postBuild"`
	} `yaml:"spec"`
}

func decodeAllOverrideDocs(t *testing.T, raw string) []parsedOverrideDoc {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(raw))
	var docs []parsedOverrideDoc
	for {
		var doc parsedOverrideDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if doc.Kind == "" && doc.Metadata.Name == "" {
			continue
		}
		docs = append(docs, doc)
	}
	return docs
}

type aerialMigrateUpgradeCase struct {
	name              string
	input             string
	wantDocNames      []string
	wantMigrateCount  int
	wantCoreDependsOn []string
	wantMigrateReg    string
	wantMigrateIntv   string
	wantComment       string
	wantSnippet       string
}

func assertAerialMigrateUpgrade(t *testing.T, tc aerialMigrateUpgradeCase) {
	t.Helper()

	patched, changed := PatchClusterOverridesCorePin(tc.input, testCoreSHA1)
	require.True(t, changed)

	if tc.wantComment != "" {
		assert.Contains(t, patched, tc.wantComment)
	}
	if tc.wantSnippet != "" {
		assert.Contains(t, patched, tc.wantSnippet)
	}

	docs := decodeAllOverrideDocs(t, patched)
	gotNames := make([]string, 0, len(docs))
	migrateCount := 0
	var migrateDoc, coreDoc parsedOverrideDoc
	for _, d := range docs {
		gotNames = append(gotNames, d.Metadata.Name)
		if d.Kind == kindKustomization && d.Metadata.Name == kustAerialMigrate {
			migrateCount++
			migrateDoc = d
		}
		if d.Kind == kindKustomization && d.Metadata.Name == kustAerialCore {
			coreDoc = d
		}
	}
	assert.Equal(t, tc.wantDocNames, gotNames)
	assert.Equal(t, tc.wantMigrateCount, migrateCount)

	if tc.wantMigrateCount > 0 {
		assert.Equal(t, "flux-system", migrateDoc.Metadata.Namespace)
		assert.Equal(t, "./k8s/migrate", migrateDoc.Spec.Path)
		assert.Equal(t, "GitRepository", migrateDoc.Spec.SourceRef.Kind)
		assert.Equal(t, "aerial", migrateDoc.Spec.SourceRef.Name)
		assert.Equal(t, tc.wantMigrateIntv, migrateDoc.Spec.Interval)
		require.Len(t, migrateDoc.Spec.DependsOn, 1)
		assert.Equal(t, kustAerialInfra, migrateDoc.Spec.DependsOn[0].Name)
		assert.Equal(t, tc.wantMigrateReg, migrateDoc.Spec.PostBuild.Substitute["IMAGE_REGISTRY"])
		require.Len(t, migrateDoc.Spec.PostBuild.SubstituteFrom, 2)
		assert.Equal(t, "aerial-core-pin", migrateDoc.Spec.PostBuild.SubstituteFrom[0].Name)
		assert.True(t, migrateDoc.Spec.PostBuild.SubstituteFrom[0].Optional)
		assert.Equal(t, "aerial-image-tags", migrateDoc.Spec.PostBuild.SubstituteFrom[1].Name)
	}

	gotDeps := make([]string, 0, len(coreDoc.Spec.DependsOn))
	for _, dep := range coreDoc.Spec.DependsOn {
		gotDeps = append(gotDeps, dep.Name)
	}
	if len(tc.wantCoreDependsOn) == 0 {
		assert.Empty(t, gotDeps)
	} else {
		assert.Equal(t, tc.wantCoreDependsOn, gotDeps)
	}

	// Second pass with the same commit must be a no-op.
	again, changedAgain := PatchClusterOverridesCorePin(patched, testCoreSHA1)
	assert.False(t, changedAgain)
	assert.Equal(t, patched, again)

	// Advancing to a new commit must not duplicate aerial-migrate or dependsOn entries.
	updated, changedUpdated := PatchClusterOverridesCorePin(patched, testCoreSHA2)
	require.True(t, changedUpdated)
	updatedDocs := decodeAllOverrideDocs(t, updated)
	updatedNames := make([]string, 0, len(updatedDocs))
	for _, d := range updatedDocs {
		updatedNames = append(updatedNames, d.Metadata.Name)
	}
	assert.Equal(t, tc.wantDocNames, updatedNames)
}

const (
	testPreDec18OverridesYAML = `apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: aerial
  namespace: flux-system
spec:
  interval: 3m
  url: https://github.com/azylman/aerial.git
  ref:
    branch: main
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-operators
  interval: 30m
  postBuild:
    substitute:
      IMAGE_REGISTRY: ghcr.io/azylman
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
---
# Keep core comment attached
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-operators
    - name: aerial-infra # postgres + nats
      namespace: flux-system
    # gateway API must be ready
    - name: gateway-api-crds
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testCompactPreDec18OverridesYAML = `apiVersion: source.toolkit.fluxcd.io/v1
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
  name: aerial-infra
  namespace: flux-system
spec:
  dependsOn:
  - name: aerial-operators
  interval: 5m
  postBuild:
    substituteFrom:
    - kind: ConfigMap
      name: aerial-image-tags
      optional: true
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn:
  - name: aerial-operators
  - name: aerial-infra
  postBuild:
    substituteFrom:
    - kind: ConfigMap
      name: aerial-image-tags
      optional: true
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testNoDependsOnOverridesYAML = `apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testEmptyDependsOnOverridesYAML = `apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  interval: 10m
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn: []
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testExistingMigrateDepOverridesYAML = `apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  interval: 15m
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-infra
    - name: "aerial-migrate" # already listed
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testNoInfraDepOverridesYAML = `apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  interval: 5m
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-operators
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testCoreFirstOverridesYAML = `apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-infra
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-infra
  namespace: flux-system
spec:
  interval: 5m
`
	testModernOverridesYAML = `apiVersion: source.toolkit.fluxcd.io/v1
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
  name: aerial-infra
  namespace: flux-system
spec:
  interval: 5m
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-migrate
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-infra
  interval: 5m
  sourceRef:
    kind: GitRepository
    name: aerial
  path: ./k8s/migrate
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  dependsOn:
    - name: aerial-infra
    - name: aerial-migrate
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
	testCoreOnlyOverridesYAML = `apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: aerial-core
  namespace: flux-system
spec:
  postBuild:
    substitute:
      AERIAL_CONFIG_REPO_URL: https://github.com/acme/aerial-config.git
`
)

func TestPatchClusterOverridesCorePin_AerialMigrateUpgrade(t *testing.T) {
	t.Parallel()

	tests := []aerialMigrateUpgradeCase{
		{
			name:              "pre-dec18 inserts aerial-migrate and updates aerial-core dependsOn preserving comments and 6-space indent",
			input:             testPreDec18OverridesYAML,
			wantDocNames:      []string{"aerial", "aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-operators", "aerial-infra", "aerial-migrate", "gateway-api-crds"},
			wantMigrateReg:    "ghcr.io/azylman",
			wantMigrateIntv:   "30m",
			wantComment:       "# Keep core comment attached",
			wantSnippet:       "      - kind: ConfigMap\n        name: aerial-core-pin\n        optional: true\n      - kind: ConfigMap\n        name: aerial-image-tags",
		},
		{
			name:              "compact yaml.v3 indent matches 2-space dependsOn and 4-space substituteFrom without IMAGE_REGISTRY",
			input:             testCompactPreDec18OverridesYAML,
			wantDocNames:      []string{"aerial", "aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-operators", "aerial-infra", "aerial-migrate"},
			wantMigrateReg:    "",
			wantMigrateIntv:   "5m",
			wantSnippet:       "  dependsOn:\n  - name: aerial-infra\n",
		},
		{
			name:              "pre-dec18 aerial-core without dependsOn gets dependsOn inserted",
			input:             testNoDependsOnOverridesYAML,
			wantDocNames:      []string{"aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-migrate"},
			wantMigrateIntv:   "30m",
		},
		{
			name:              "pre-dec18 aerial-core with empty flow dependsOn expands to block list",
			input:             testEmptyDependsOnOverridesYAML,
			wantDocNames:      []string{"aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-migrate"},
			wantMigrateIntv:   "10m",
		},
		{
			name:              "pre-dec18 aerial-core with existing aerial-migrate dependsOn does not duplicate entry",
			input:             testExistingMigrateDepOverridesYAML,
			wantDocNames:      []string{"aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-infra", "aerial-migrate"},
			wantMigrateIntv:   "15m",
		},
		{
			name:              "pre-dec18 aerial-core with dependsOn lacking aerial-infra appends aerial-migrate",
			input:             testNoInfraDepOverridesYAML,
			wantDocNames:      []string{"aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-operators", "aerial-migrate"},
			wantMigrateIntv:   "5m",
		},
		{
			name:              "aerial-core at document index zero inserts separator cleanly before aerial-core",
			input:             testCoreFirstOverridesYAML,
			wantDocNames:      []string{"aerial-migrate", "aerial-core", "aerial-infra"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-infra", "aerial-migrate"},
			wantMigrateIntv:   "5m",
		},
		{
			name:              "modern overrides with aerial-migrate stays unchanged aside from commit and core-pin",
			input:             testModernOverridesYAML,
			wantDocNames:      []string{"aerial", "aerial-infra", "aerial-migrate", "aerial-core"},
			wantMigrateCount:  1,
			wantCoreDependsOn: []string{"aerial-infra", "aerial-migrate"},
			wantMigrateIntv:   "5m",
		},
		{
			name:             "overrides missing aerial-infra does not insert aerial-migrate",
			input:            testCoreOnlyOverridesYAML,
			wantDocNames:     []string{"aerial-core"},
			wantMigrateCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertAerialMigrateUpgrade(t, tc)
		})
	}
}

type fakeCorePinFetcher struct {
	snap CorePinSnapshot
	err  error
}

func (f *fakeCorePinFetcher) FetchCorePin(_ context.Context) (CorePinSnapshot, error) {
	if f.err != nil {
		return CorePinSnapshot{}, f.err
	}
	return f.snap, nil
}

func TestServer_BootstrapCorePin(t *testing.T) {
	t.Parallel()

	t.Run("writes core-pin.yaml, registers kustomization, and patches overrides", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{Number: 57, HTMLURL: "https://github.com/myorg/my-config/pull/57"},
			existingFiles: map[string]string{
				clusterOverridesPath:  "apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nmetadata:\n  name: aerial\nspec:\n  ref:\n    branch: main\n---\napiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substituteFrom:\n    - kind: ConfigMap\n      name: aerial-image-tags\n      optional: true\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/your-github-username/aerial-config.git\n",
				kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n",
			},
		}
		srv := NewServer(Deps{
			K8s:       &fakeK8s{},
			GitHubApp: gh,
			CorePin: &fakeCorePinFetcher{
				snap: CorePinSnapshot{
					Commit: testCoreSHA1,
					Tags:   map[string]string{"TAG_AERIAL_ERI": testCoreSHA2},
				},
			},
		})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
			"discord_bot_token":      "tok",
			"config_repo_url":        "https://github.com/myorg/my-config.git",
			"github_app_id":          42,
			"github_installation_id": 77,
			"github_private_key_pem": "PEM",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"core_pin_commit":"`+testCoreSHA1+`"`)
		assert.NotContains(t, rec.Body.String(), `"core_pin_warning"`)
		assert.Contains(t, gh.lastPROpts.Files[clusterOverridesPath], `commit: "`+testCoreSHA1+`"`)
		assert.Contains(t, gh.lastPROpts.Files[clusterOverridesPath], `AERIAL_CORE_REF: "`+testCoreSHA1+`"`)
		assert.Contains(t, gh.lastPROpts.Files[clusterOverridesPath], "name: aerial-core-pin")
		assert.Contains(t, gh.lastPROpts.Files[corePinPath], `TAG_AERIAL_ERI: "`+testCoreSHA2+`"`)
		assert.Contains(t, gh.lastPROpts.Files[kustomizationYAMLPath], "core-pin.yaml")
	})

	t.Run("missing kustomization.yaml records warning and skips core-pin.yaml", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{Number: 58, HTMLURL: "https://github.com/myorg/my-config/pull/58"},
			existingFiles: map[string]string{
				clusterOverridesPath: "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/your-github-username/aerial-config.git\n",
			},
		}
		srv := NewServer(Deps{
			K8s:       &fakeK8s{},
			GitHubApp: gh,
			CorePin: &fakeCorePinFetcher{
				snap: CorePinSnapshot{
					Commit: testCoreSHA1,
					Tags:   map[string]string{"TAG_AERIAL_ERI": testCoreSHA2},
				},
			},
		})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
			"discord_bot_token":      "tok",
			"config_repo_url":        "https://github.com/myorg/my-config.git",
			"github_app_id":          42,
			"github_installation_id": 77,
			"github_private_key_pem": "PEM",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"core_pin_warning"`)
		assert.Contains(t, rec.Body.String(), `"core_pin_commit":"`+testCoreSHA1+`"`)
		assert.NotContains(t, gh.lastPROpts.Files, corePinPath)
	})

	t.Run("fetch failure records warning and continues bootstrap", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{Number: 59, HTMLURL: "https://github.com/myorg/my-config/pull/59"},
			existingFiles: map[string]string{
				clusterOverridesPath: "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/your-github-username/aerial-config.git\n",
			},
		}
		srv := NewServer(Deps{
			K8s:       &fakeK8s{},
			GitHubApp: gh,
			CorePin:   &fakeCorePinFetcher{err: errors.New("upstream unavailable")},
		})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
			"discord_bot_token":      "tok",
			"config_repo_url":        "https://github.com/myorg/my-config.git",
			"github_app_id":          42,
			"github_installation_id": 77,
			"github_private_key_pem": "PEM",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"core_pin_warning"`)
		assert.NotContains(t, rec.Body.String(), `"core_pin_commit"`)
		assert.NotContains(t, gh.lastPROpts.Files, corePinPath)
	})
}

func TestValidateCorePinSnapshot_Checkpoints(t *testing.T) {
	t.Parallel()

	baseTags := map[string]string{"TAG_AERIAL_ERI": testCoreSHA1}

	tests := []struct {
		name    string
		snap    CorePinSnapshot
		wantErr string
	}{
		{
			name: "valid checkpoints",
			snap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags:   map[string]string{"TAG_AERIAL_ERI": testCoreSHA2},
				Checkpoints: []CorePinCheckpoint{
					{Commit: testCoreSHA1, Tags: baseTags, Reason: "migration-boundary"},
				},
			},
		},
		{
			name: "invalid checkpoint commit",
			snap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags:   baseTags,
				Checkpoints: []CorePinCheckpoint{
					{Commit: "not-a-sha", Tags: baseTags},
				},
			},
			wantErr: "checkpoint commit must be a 40-char lowercase hex SHA",
		},
		{
			name: "empty checkpoint tags",
			snap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags:   baseTags,
				Checkpoints: []CorePinCheckpoint{
					{Commit: testCoreSHA1, Tags: map[string]string{}},
				},
			},
			wantErr: "core pin checkpoint tags must not be empty",
		},
		{
			name: "invalid checkpoint tag key",
			snap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags:   baseTags,
				Checkpoints: []CorePinCheckpoint{
					{Commit: testCoreSHA1, Tags: map[string]string{"BAD_KEY": testCoreSHA1}},
				},
			},
			wantErr: "invalid core pin checkpoint tag key",
		},
		{
			name: "invalid checkpoint tag value",
			snap: CorePinSnapshot{
				Commit: testCoreSHA2,
				Tags:   baseTags,
				Checkpoints: []CorePinCheckpoint{
					{Commit: testCoreSHA1, Tags: map[string]string{"TAG_AERIAL_ERI": "short"}},
				},
			},
			wantErr: "invalid core pin checkpoint SHA",
		},
		{
			name: "invalid history commit",
			snap: CorePinSnapshot{
				Commit:  testCoreSHA2,
				Tags:    baseTags,
				History: []string{"bad-sha"},
			},
			wantErr: "core pin history commit must be a 40-char lowercase hex SHA",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := validateCorePinSnapshot(tc.snap)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestResolveNextCorePinTarget(t *testing.T) {
	t.Parallel()

	sha0 := strings.Repeat("0", 40)
	sha1 := strings.Repeat("1", 40)
	shaMid := strings.Repeat("a", 40)
	sha2 := strings.Repeat("2", 40)
	shaPost := strings.Repeat("b", 40)
	sha3 := strings.Repeat("3", 40)

	tags1 := map[string]string{"TAG_AERIAL_ERI": sha1}
	tags2 := map[string]string{"TAG_AERIAL_ERI": sha2}
	tags3 := map[string]string{"TAG_AERIAL_ERI": sha3}

	snapTwoCheckpoints := CorePinSnapshot{
		Commit: sha3,
		Tags:   tags3,
		Checkpoints: []CorePinCheckpoint{
			{Commit: sha1, Tags: tags1, Reason: "step-1"},
			{Commit: sha2, Tags: tags2, Reason: "step-2"},
		},
		History: []string{sha0, sha1, shaMid, sha2, shaPost, sha3},
	}

	tests := []struct {
		name        string
		current     string
		snap        CorePinSnapshot
		wantCommit  string
		wantTags    map[string]string
		wantPending int
	}{
		{
			name:        "no checkpoints returns latest",
			current:     sha0,
			snap:        CorePinSnapshot{Commit: sha3, Tags: tags3},
			wantCommit:  sha3,
			wantTags:    tags3,
			wantPending: 0,
		},
		{
			name:        "already at latest returns latest",
			current:     sha3,
			snap:        snapTwoCheckpoints,
			wantCommit:  sha3,
			wantTags:    tags3,
			wantPending: 0,
		},
		{
			name:        "before all checkpoints returns first checkpoint",
			current:     sha0,
			snap:        snapTwoCheckpoints,
			wantCommit:  sha1,
			wantTags:    tags1,
			wantPending: 2,
		},
		{
			name:        "at first checkpoint advances to second checkpoint",
			current:     sha1,
			snap:        snapTwoCheckpoints,
			wantCommit:  sha2,
			wantTags:    tags2,
			wantPending: 1,
		},
		{
			name:        "non-checkpoint commit between checkpoints advances to second checkpoint",
			current:     shaMid,
			snap:        snapTwoCheckpoints,
			wantCommit:  sha2,
			wantTags:    tags2,
			wantPending: 1,
		},
		{
			name:        "at last checkpoint advances to latest",
			current:     sha2,
			snap:        snapTwoCheckpoints,
			wantCommit:  sha3,
			wantTags:    tags3,
			wantPending: 0,
		},
		{
			name:        "post-checkpoint non-checkpoint commit advances directly to latest without downgrade",
			current:     shaPost,
			snap:        snapTwoCheckpoints,
			wantCommit:  sha3,
			wantTags:    tags3,
			wantPending: 0,
		},
		{
			name:    "checkpoint equal to latest returns latest directly",
			current: sha0,
			snap: CorePinSnapshot{
				Commit: sha1,
				Tags:   tags1,
				Checkpoints: []CorePinCheckpoint{
					{Commit: sha1, Tags: tags1, Reason: "latest-is-checkpoint"},
				},
			},
			wantCommit:  sha1,
			wantTags:    tags1,
			wantPending: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotTarget, gotPending := ResolveNextCorePinTarget(tc.current, tc.snap)
			assert.Equal(t, tc.wantCommit, gotTarget.Commit)
			assert.Equal(t, tc.wantTags, gotTarget.Tags)
			assert.Equal(t, tc.wantPending, gotPending)
		})
	}
}
