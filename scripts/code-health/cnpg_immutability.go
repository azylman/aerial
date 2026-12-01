package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	cnpgDocSplitRegex   = regexp.MustCompile(`(?m)^---\s*$`)
	cnpgAPIVersionRegex = regexp.MustCompile(`(?m)^\s*apiVersion:\s*["']?postgresql\.cnpg\.io/v1`)
	cnpgKindRegex       = regexp.MustCompile(`(?m)^\s*kind:\s*["']?(Database|ScheduledBackup)["']?\s*$`)
	cnpgMetadataRegex   = regexp.MustCompile(`(?m)^\s*metadata:\s*\n((?:[ \t]+[^\n]*\n?)*)`)
	cnpgNameRegex       = regexp.MustCompile(`(?m)^\s+name:\s*["']?([^"'\s]+)`)
	cnpgNamespaceRegex  = regexp.MustCompile(`(?m)^\s+namespace:\s*["']?([^"'\s]+)`)
	cnpgSpecRegex       = regexp.MustCompile(`(?m)^\s*spec:\s*\n((?:[ \t]+[^\n]*\n?)*)`)
	cnpgClusterRegex    = regexp.MustCompile(`(?m)^\s+cluster:\s*\n(?:\s+[^\n]*\n)*?\s+name:\s*["']?([^"'\s]+)`)
)

type cnpgResourceKey struct {
	kind      string
	namespace string
	name      string
}

func parseCNPGResources(content string) map[cnpgResourceKey]string {
	resources := make(map[cnpgResourceKey]string)
	for _, doc := range cnpgDocSplitRegex.Split(content, -1) {
		if !cnpgAPIVersionRegex.MatchString(doc) {
			continue
		}
		kindMatch := cnpgKindRegex.FindStringSubmatch(doc)
		if len(kindMatch) < 2 {
			continue
		}
		metaMatch := cnpgMetadataRegex.FindStringSubmatch(doc)
		if len(metaMatch) < 2 {
			continue
		}
		nameMatch := cnpgNameRegex.FindStringSubmatch(metaMatch[1])
		if len(nameMatch) < 2 {
			continue
		}
		namespace := "default"
		if nsMatch := cnpgNamespaceRegex.FindStringSubmatch(metaMatch[1]); len(nsMatch) >= 2 {
			namespace = strings.TrimSpace(nsMatch[1])
		}
		specMatch := cnpgSpecRegex.FindStringSubmatch(doc)
		if len(specMatch) < 2 {
			continue
		}
		clusterMatch := cnpgClusterRegex.FindStringSubmatch(specMatch[1])
		if len(clusterMatch) < 2 {
			continue
		}
		key := cnpgResourceKey{
			kind:      strings.TrimSpace(kindMatch[1]),
			namespace: namespace,
			name:      strings.TrimSpace(nameMatch[1]),
		}
		resources[key] = strings.TrimSpace(clusterMatch[1])
	}
	return resources
}

func checkCNPGImmutability(absRoot string) []string {
	if _, err := exec.LookPath("git"); err != nil {
		return nil
	}
	ctx := context.Background()
	if err := exec.CommandContext(ctx, "git", "-C", absRoot, "rev-parse", "--verify", "origin/main").Run(); err != nil {
		return nil
	}

	matches, err := filepath.Glob(filepath.Join(absRoot, "k8s", "*.yaml"))
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Strings(matches)

	var violations []string
	for _, yamlPath := range matches {
		data, err := os.ReadFile(yamlPath)
		if err != nil {
			continue
		}
		current := parseCNPGResources(string(data))
		if len(current) == 0 {
			continue
		}
		baseName := filepath.Base(yamlPath)
		out, err := exec.CommandContext(ctx, "git", "-C", absRoot, "show", "origin/main:k8s/"+baseName).Output()
		if err != nil {
			continue
		}
		base := parseCNPGResources(string(out))
		relPath, err := filepath.Rel(absRoot, yamlPath)
		if err != nil {
			relPath = filepath.Join("k8s", baseName)
		}
		relPath = filepath.ToSlash(relPath)

		keys := make([]cnpgResourceKey, 0, len(current))
		for k := range current {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].kind != keys[j].kind {
				return keys[i].kind < keys[j].kind
			}
			if keys[i].namespace != keys[j].namespace {
				return keys[i].namespace < keys[j].namespace
			}
			return keys[i].name < keys[j].name
		})
		for _, key := range keys {
			baseCluster, ok := base[key]
			if !ok {
				continue
			}
			curCluster := current[key]
			if curCluster != baseCluster {
				violations = append(violations, fmt.Sprintf(
					"%s: %s '%s/%s' changes spec.cluster.name from '%s' to '%s'. spec.cluster.name is immutable on CloudNativePG Database/ScheduledBackup CRDs and a new resource name must be used.",
					relPath, key.kind, key.namespace, key.name, baseCluster, curCluster,
				))
			}
		}
	}
	return violations
}
