package k8s_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func fluxDocByKindName(t *testing.T, docs []map[string]any, kind, name string) map[string]any {
	t.Helper()
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		if d["kind"] == kind && meta["name"] == name {
			return d
		}
	}
	require.FailNowf(t, "missing resource", "%s/%s not found", kind, name)
	return nil
}

func fluxMap(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	require.True(t, ok, "%s must be a mapping", key)
	return v
}

func requirePruneDisabled(t *testing.T, doc map[string]any) {
	t.Helper()
	ann := fluxMap(t, fluxMap(t, doc, "metadata"), "annotations")
	require.Equal(t, "disabled", ann["kustomize.toolkit.fluxcd.io/prune"])
}

// testFluxOperatorAndInstance checks wiring and policy, not tunable literals:
// the operator ships in the layer aerial-operators applies (and waits on),
// aerial-infra depends on that Kustomization, and nothing can prune them.
func testFluxOperatorAndInstance(t *testing.T) {
	ops := decodeYAMLDocs[map[string]any](t, "operators/core/operators-core.yaml")

	repo := fluxDocByKindName(t, ops, "HelmRepository", "flux-operator")
	requirePruneDisabled(t, repo)
	repoMeta := fluxMap(t, repo, "metadata")

	hr := fluxDocByKindName(t, ops, "HelmRelease", "flux-operator")
	requirePruneDisabled(t, hr)
	src := fluxMap(t, fluxMap(t, fluxMap(t, fluxMap(t, hr, "spec"), "chart"), "spec"), "sourceRef")
	require.Equal(t, repo["kind"], src["kind"])
	require.Equal(t, repoMeta["name"], src["name"])
	require.Equal(t, repoMeta["namespace"], src["namespace"])

	infra := decodeYAMLDocs[map[string]any](t, "infra/flux-instance.yaml")
	fi := fluxDocByKindName(t, infra, "FluxInstance", "flux")
	requirePruneDisabled(t, fi)
	require.NotContains(t, fluxMap(t, fi, "spec"), "sync")

	// The FluxInstance CRD comes from the operator HelmRelease, so aerial-infra
	// must depend on the Kustomization that applies the operator layer.
	boot := decodeYAMLDocs[map[string]any](t, "bootstrap/preboot-flux.yaml")
	opsKs := fluxDocByKindName(t, boot, "Kustomization", "aerial-operators")
	require.Equal(t, "./k8s/operators/core", fluxMap(t, opsKs, "spec")["path"])
	require.Equal(t, true, fluxMap(t, opsKs, "spec")["wait"])
	infraKs := fluxDocByKindName(t, boot, "Kustomization", "aerial-infra")
	require.Equal(t, "./k8s/infra", fluxMap(t, infraKs, "spec")["path"])
	raw, _ := fluxMap(t, infraKs, "spec")["dependsOn"].([]any)
	deps := make([]string, 0, len(raw))
	for _, d := range raw {
		m, ok := d.(map[string]any)
		require.True(t, ok, "dependsOn entry must be a mapping")
		name, ok := m["name"].(string)
		require.True(t, ok, "dependsOn name must be a string")
		deps = append(deps, name)
	}
	require.Contains(t, deps, "aerial-operators")
}
