package grafana_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestGrafanaDashboards(t *testing.T) {
	t.Parallel()

	matches, err := filepath.Glob(filepath.Join("dashboards", "*.json"))
	if err != nil {
		t.Fatalf("glob dashboards: %v", err)
	}
	if len(matches) == 0 {
		t.Fatal("no dashboard JSON files found in dashboards/*.json")
	}
	sort.Strings(matches)

	for _, path := range matches {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			var v any
			if err := json.Unmarshal(data, &v); err != nil {
				t.Fatalf("invalid JSON in %s: %v", path, err)
			}
		})
	}
}
