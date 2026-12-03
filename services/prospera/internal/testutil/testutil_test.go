package testutil

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/prospera/internal/model"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func TestSetUpTestStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := SetUpTestStore(t)
	call := model.VoiceCall{CallID: "call-alpha", Direction: "outbound", State: "queued", FromNumber: "+15105550100", ToNumber: "+15105550101"}
	require.NoError(t, st.CreateOutboundCall(ctx, call, 1), "CreateOutboundCall()")
	got, err := st.GetCall(ctx, "call-alpha")
	require.NoError(t, err, "GetCall()")
	assert.Equal(t, "+15105550101", got.ToNumber, "GetCall().ToNumber")
	assert.Equal(t, "queued", got.State, "GetCall().State")
}
