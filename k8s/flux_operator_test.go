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

func testFluxOperatorAndInstance(t *testing.T) {
	ops := decodeYAMLDocs[map[string]any](t, "operators/operators.yaml")

	repo := fluxDocByKindName(t, ops, "HelmRepository", "flux-operator")
	requirePruneDisabled(t, repo)
	require.Equal(t, "flux-system", fluxMap(t, repo, "metadata")["namespace"])
	rspec := fluxMap(t, repo, "spec")
	require.Equal(t, "oci", rspec["type"])
	require.Equal(t, "oci://ghcr.io/controlplaneio-fluxcd/charts", rspec["url"])
	require.Equal(t, "1h", rspec["interval"])

	hr := fluxDocByKindName(t, ops, "HelmRelease", "flux-operator")
	requirePruneDisabled(t, hr)
	require.Equal(t, "flux-system", fluxMap(t, hr, "metadata")["namespace"])
	hspec := fluxMap(t, hr, "spec")
	chart := fluxMap(t, fluxMap(t, hspec, "chart"), "spec")
	require.Equal(t, "flux-operator", chart["chart"])
	require.Equal(t, "0.65.0", chart["version"])
	src := fluxMap(t, chart, "sourceRef")
	require.Equal(t, "HelmRepository", src["kind"])
	require.Equal(t, "flux-operator", src["name"])
	require.Equal(t, "flux-system", src["namespace"])
	require.Equal(t, "CreateReplace", fluxMap(t, hspec, "install")["crds"])
	require.Equal(t, "CreateReplace", fluxMap(t, hspec, "upgrade")["crds"])

	infra := decodeYAMLDocs[map[string]any](t, "infra/flux-instance.yaml")
	fi := fluxDocByKindName(t, infra, "FluxInstance", "flux")
	require.Equal(t, "fluxcd.controlplane.io/v1", fi["apiVersion"])
	require.Equal(t, "flux-system", fluxMap(t, fi, "metadata")["namespace"])
	requirePruneDisabled(t, fi)
	spec := fluxMap(t, fi, "spec")
	require.NotContains(t, spec, "sync")
	dist := fluxMap(t, spec, "distribution")
	require.Equal(t, "2.10.x", dist["version"])
	require.Equal(t, "ghcr.io/fluxcd", dist["registry"])
	require.ElementsMatch(t,
		[]any{"source-controller", "kustomize-controller", "helm-controller", "notification-controller"},
		spec["components"])
	cluster := fluxMap(t, spec, "cluster")
	require.Equal(t, true, cluster["networkPolicy"])
	require.Equal(t, false, cluster["multitenant"])
}
