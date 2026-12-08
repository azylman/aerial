package restateclient

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/restatedev/sdk-go/ingress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/approvals"
)

func TestRestateIngressClient_ApprovalMethodsAnd412Conflict(t *testing.T) {
	t.Parallel()

	var lastPath, lastIdemKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastIdemKey = r.Header.Get("Idempotency-Key")
		switch r.URL.Path {
		case "/ApprovalObject/conflict-1/Choose":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte(`{"message":"approval already completed"}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(approvals.Approval{
				ID:     "appr-1",
				Status: approvals.StatusPending,
			})
		}
	}))
	t.Cleanup(srv.Close)

	client := NewRestateIngressClient(srv.URL, "aerial", srv.Client())

	out, err := client.StageApproval(t.Context(), "appr-1", approvals.StageRequest{
		ID:        "appr-1",
		ChannelID: "123",
		Title:     "Test",
	}, "approval:appr-1:stage")
	require.NoError(t, err)
	assert.Equal(t, "appr-1", out.ID)
	assert.Equal(t, "/ApprovalObject/appr-1/Stage", lastPath)
	assert.Equal(t, "approval:appr-1:stage", lastIdemKey)

	_, err = client.CancelApproval(t.Context(), "appr-1", approvals.CancelRequest{ApprovalID: "appr-1"}, "approval:appr-1:cancel")
	require.NoError(t, err)
	assert.Equal(t, "/ApprovalObject/appr-1/Cancel", lastPath)
	assert.Equal(t, "approval:appr-1:cancel", lastIdemKey)

	_, err = client.ChooseApproval(t.Context(), "conflict-1", approvals.ChooseRequest{
		ApprovalID: "conflict-1",
		OptionID:   "approve",
		DecidedBy:  "alex",
	}, "approval:conflict-1:choose:int-1")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrApprovalConflict)

	statusErr, ok := errors.AsType[*ActorStatusError](err)
	require.True(t, ok)
	assert.Equal(t, http.StatusPreconditionFailed, statusErr.HTTPStatusCode())
	assert.Contains(t, statusErr.Message, "approval already completed")

	ie, ok := errors.AsType[ingress.Error](err)
	require.True(t, ok)
	assert.Equal(t, http.StatusPreconditionFailed, int(ie.Code()))

	require.NoError(t, client.RefreshApprovalCard(t.Context(), "appr-1"))
	assert.Equal(t, "/ApprovalObject/appr-1/RefreshCard", lastPath)
}
