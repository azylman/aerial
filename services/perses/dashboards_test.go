package perses_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type persesDashboard struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name    string `json:"name"`
		Project string `json:"project"`
	} `json:"metadata"`
	Spec struct {
		Panels map[string]persesPanel `json:"panels"`
	} `json:"spec"`
}

type persesPanel struct {
	Spec struct {
		Queries []persesQuery `json:"queries"`
	} `json:"spec"`
}

type persesQuery struct {
	Spec struct {
		Plugin struct {
			Spec struct {
				Query string `json:"query"`
			} `json:"spec"`
		} `json:"plugin"`
	} `json:"spec"`
}

func TestPersesDashboards(t *testing.T) {
	t.Parallel()

	matches, err := filepath.Glob(filepath.Join("dashboards", "*.json"))
	require.NoError(t, err, "glob dashboards")
	require.NotEmpty(t, matches, "no dashboard JSON files found in dashboards/*.json")
	sort.Strings(matches)

	for _, path := range matches {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(path)
			require.NoError(t, err, "read %s", path)

			var doc persesDashboard
			require.NoError(t, json.Unmarshal(data, &doc), "invalid JSON in %s", path)
			require.Equal(t, "Dashboard", doc.Kind, "kind in %s", path)
			require.Equal(t, "aerial", doc.Metadata.Project, "metadata.project in %s", path)
			require.NotEmpty(t, doc.Metadata.Name, "metadata.name in %s", path)
			expectedName := strings.TrimSuffix(filepath.Base(path), ".json")
			require.Equal(t, expectedName, doc.Metadata.Name, "metadata.name should match filename stem in %s", path)
			require.NotEmpty(t, doc.Spec.Panels, "spec.panels in %s", path)

			for panelID, panel := range doc.Spec.Panels {
				require.NotEmpty(t, panel.Spec.Queries, "panel %s has no queries in %s", panelID, path)
				for i, q := range panel.Spec.Queries {
					expr := strings.TrimSpace(q.Spec.Plugin.Spec.Query)
					require.NotEmpty(t, expr, "panel %s query %d is empty in %s", panelID, i, path)
					require.NotContains(t, expr, "migration_from_grafana_not_supported", "panel %s query %d has migration placeholder in %s", panelID, i, path)
				}
			}
		})
	}
}
