package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/testutil"
	"github.com/azylman/aerial/services/haro/internal/tools"
)

func TestServer_ListScheduleRunsMCPTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.NewDB(t)
	srv := NewServer(tools.NewToolHandler(&config.Config{Timezone: "UTC"}, db))
	routes := srv.Routes()

	now := time.Now().UTC()
	_, _, err := store.RecordScheduleRunAndOutcome(ctx, db, model.ScheduleRun{
		ID:           "mcp-run-1",
		Agent:        "aerial",
		ScheduleID:   "sched-mcp-1",
		ScheduleType: model.ScheduleTypeCron,
		Status:       model.StatusCompleted,
		StartedAt:    now.Add(-2 * time.Minute),
	}, false)
	require.NoError(t, err)
	_, _, err = store.RecordScheduleRunAndOutcome(ctx, db, model.ScheduleRun{
		ID:           "mcp-run-2",
		Agent:        "aerial",
		ScheduleID:   "sched-mcp-2",
		ScheduleType: model.ScheduleTypeCron,
		Status:       model.StatusFailed,
		Error:        "upstream error",
		StartedAt:    now.Add(-1 * time.Minute),
	}, false)
	require.NoError(t, err)

	rec := callPreferenceMCPTool(t, routes, "list_schedule_runs", map[string]any{
		"schedule_id": "sched-mcp-2",
		"limit":       5,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "mcp-run-2")
	assert.NotContains(t, rec.Body.String(), "mcp-run-1")
}
