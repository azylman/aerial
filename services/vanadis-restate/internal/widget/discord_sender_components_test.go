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
		{"completed", 0xA6E3A1, progresscard.BadgeDone},
		{"deployed", 0xA6E3A1, progresscard.BadgeDone},
		{"failed", 0xF38BA8, progresscard.BadgeFailed},
		{"ci_failed", 0xF38BA8, progresscard.BadgeFailed},
		{"cancelled", 0xF9E2AF, progresscard.BadgeQueued},
		{"running", 0xCBA6F7, progresscard.BadgeActive},
		{"coding", 0xCBA6F7, progresscard.BadgeActive},
		{"pr_opened", 0xCBA6F7, progresscard.BadgePR},
		{"open", 0xCBA6F7, progresscard.BadgePR},
		{"merged", 0xCBA6F7, progresscard.BadgeDeploy},
		{"synced", 0x89B4FA, progresscard.BadgeDeploy},
		{"deploying", 0x89B4FA, progresscard.BadgeDeploy},
		{"pending", 0xCBA6F7, progresscard.BadgeQueued},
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
