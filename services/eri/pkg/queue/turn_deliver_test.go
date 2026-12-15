package queue

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

func TestDeliverBurstResponse(t *testing.T) {
	t.Parallel()

	t.Run("PassesNonceKeyAndSwallowsPermanentErrors", func(t *testing.T) {
		t.Parallel()
		var gotOpts delivery.SendOptions
		var gotText string
		pool := NewWorkerPool(WorkerPoolConfig{
			DeliveryWithOptionsFunc: func(_ *discordgo.Session, _, text string, opts delivery.SendOptions) error {
				gotText = text
				gotOpts = opts
				return nil
			},
		})
		err := pool.DeliverBurstResponse(context.Background(), DeliverRequest{
			ThreadID:     "123456789012345678",
			TurnID:       "turn-nonce-1",
			ResponseText: "hello nonce",
		})
		require.NoError(t, err)
		assert.Equal(t, "hello nonce", gotText)
		assert.Equal(t, "turn-nonce-1", gotOpts.NonceKey)

		permPool := NewWorkerPool(WorkerPoolConfig{
			DeliveryWithOptionsFunc: func(_ *discordgo.Session, _, _ string, _ delivery.SendOptions) error {
				return &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}}
			},
		})
		require.NoError(t, permPool.DeliverBurstResponse(context.Background(), DeliverRequest{
			ThreadID:     "123456789012345678",
			TurnID:       "turn-perm-1",
			ResponseText: "blocked",
		}))
	})

	t.Run("TransientErrorReturnedForRestateRetry", func(t *testing.T) {
		t.Parallel()
		transient := &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusBadGateway}}
		pool := NewWorkerPool(WorkerPoolConfig{
			DeliveryWithOptionsFunc: func(_ *discordgo.Session, _, _ string, _ delivery.SendOptions) error {
				return transient
			},
		})
		err := pool.DeliverBurstResponse(context.Background(), DeliverRequest{
			ThreadID:     "123456789012345678",
			TurnID:       "turn-retry-1",
			ResponseText: "retry me",
		})
		require.ErrorIs(t, err, transient)
		assert.False(t, restate.IsTerminalError(err))
	})

	t.Run("ExpiredDeadlineSkipsSendBeforeDiscordCall", func(t *testing.T) {
		t.Parallel()
		var called bool
		pool := NewWorkerPool(WorkerPoolConfig{
			DeliveryWithOptionsFunc: func(_ *discordgo.Session, _, _ string, _ delivery.SendOptions) error {
				called = true
				return &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusBadGateway}}
			},
		})
		err := pool.DeliverBurstResponse(context.Background(), DeliverRequest{
			ThreadID:     "123456789012345678",
			TurnID:       "turn-expired-1",
			ResponseText: "give up after window",
			DeadlineUnix: time.Now().UTC().Add(-1 * time.Second).Unix(),
		})
		require.NoError(t, err)
		assert.False(t, called, "expired delivery retry must not re-post chunks to Discord")
	})

	t.Run("PostgresOutageDoesNotBlockDelivery", func(t *testing.T) {
		t.Parallel()
		var gotReplyTo string
		var called bool
		pool := NewWorkerPool(WorkerPoolConfig{
			Store: openStepDB(t, stepFixture{
				msgs:    []db.Message{stepMsg("100000000000000001", db.StatusProcessing, 0, 0)},
				closeDB: true,
			}).store,
			DeliveryWithOptionsFunc: func(_ *discordgo.Session, _, _ string, opts delivery.SendOptions) error {
				called = true
				gotReplyTo = opts.ReplyToMessageID
				return nil
			},
		})
		err := pool.DeliverBurstResponse(context.Background(), DeliverRequest{
			ThreadID:     "123456789012345678",
			TurnID:       "turn-db-down",
			IDs:          []string{"100000000000000001"},
			ResponseText: "delivered despite db outage",
		})
		require.NoError(t, err)
		assert.True(t, called)
		assert.Empty(t, gotReplyTo)
	})
}
