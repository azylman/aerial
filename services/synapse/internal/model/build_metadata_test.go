package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsBuildMetadataCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		check string
		want  bool
	}{
		{"manifest check", "build-metadata", true},
		{"result check", "build-metadata-result", true},
		{"other check", "roborev", false},
		{"case differs", "Build-Metadata", false},
		{"empty", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsBuildMetadataCheck(tc.check), "IsBuildMetadataCheck(%q)", tc.check)
		})
	}
}
