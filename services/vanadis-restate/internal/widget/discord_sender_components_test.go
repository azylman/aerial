package widget

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

func TestAccentColorAndStatusBadgeTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status     string
		expectHex  int
		expectIcon string
	}{
		{"completed", 0x2D8A5A, progresscard.BadgeDone},
		{"deployed", 0x2D8A5A, progresscard.BadgeDone},
		{"failed", 0xC53048, progresscard.BadgeFailed},
		{"ci_failed", 0xC53048, progresscard.BadgeFailed},
		{"cancelled", 0x4A4D5A, progresscard.BadgeCancelled},
		{"running", 0x2B6CB0, progresscard.BadgeActive},
		{"coding", 0x2B6CB0, progresscard.BadgeActive},
		{"pr_opened", 0x2B6CB0, progresscard.BadgePR},
		{"open", 0x2B6CB0, progresscard.BadgePR},
		{"merged", 0x2B6CB0, progresscard.BadgeDeploy},
		{"synced", 0x6B46C1, progresscard.BadgeDeploy},
		{"deploying", 0x6B46C1, progresscard.BadgeDeploy},
		{"pending", 0x2B6CB0, progresscard.BadgeQueued},
	}

	for _, tc := range tests {
		t.Run(tc.status, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expectHex, AccentColor(tc.status))
			assert.Equal(t, tc.expectIcon, statusBadge(tc.status))
		})
	}
}

func TestBuildWidgetHeaderTextTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		req  ericlient.StatusWidgetRequest
		want string
	}{
		{
			name: "build with title omits legacy wrench",
			req:  ericlient.StatusWidgetRequest{ID: "build-123", Title: "Option E Cards"},
			want: "## Option E Cards",
		},
		{
			name: "build without title uses default",
			req:  ericlient.StatusWidgetRequest{ID: "build-123"},
			want: "## Vanadis Build",
		},
		{
			name: "single pr with number omits legacy wrench",
			req: ericlient.StatusWidgetRequest{
				ID:     "pr-1",
				Title:  "Fix bug",
				Chunks: []ericlient.StatusWidgetChunk{{Repo: "aerial", PRNumber: 42}},
			},
			want: "## Pull Request #42 · `aerial`\nFix bug",
		},
		{
			name: "single pr without number omits legacy wrench",
			req: ericlient.StatusWidgetRequest{
				ID:     "pr-2",
				Title:  "Draft PR",
				Chunks: []ericlient.StatusWidgetChunk{{Repo: "mirrormere"}},
			},
			want: "## Pull Request · `mirrormere`\nDraft PR",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, buildWidgetHeaderText(tc.req))
		})
	}
}
