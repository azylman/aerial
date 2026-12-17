package cards

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pubsubtest"
)

func TestCardSendNonceAndSessionClientIdempotent(t *testing.T) {
	t.Parallel()

	n1 := cardSendNonce("turn:abc", 0)
	n3 := cardSendNonce("turn:abc", 1)
	n4 := cardSendNonce("turn:def", 0)
	require.NotEqual(t, "", n1, "nonce length")
	require.LessOrEqual(t, len(n1), 25, "nonce length")
	require.NotEqual(t, n3, n1, "nonce collision")
	require.NotEqual(t, n4, n1, "nonce collision")
	require.True(t, NewSessionClient(nil) == nil, "NewSessionClient(nil) must return a nil interface")

	dg, err := discordgo.New("Bot test-token")
	require.NoError(t, err, "discordgo.New")
	var gotBody map[string]any
	var gotMethod, gotPath string
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			raw, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				return nil, readErr
			}
			if unmarshalErr := json.Unmarshal(raw, &gotBody); unmarshalErr != nil {
				return nil, unmarshalErr
			}
			hdr := make(http.Header)
			hdr.Set("Content-Type", "application/json")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     hdr,
				Body:       io.NopCloser(strings.NewReader(`{"id":"created-42"}`)),
				Request:    r,
			}, nil
		}),
	}

	client := NewSessionClient(dg)
	msg, err := client.ChannelMessageSendIdempotent("chan-99", &discordgo.MessageSend{
		Flags:           discordgo.MessageFlagsIsComponentsV2 | discordgo.MessageFlagsSuppressNotifications,
		Components:      []discordgo.MessageComponent{&discordgo.TextDisplay{Content: "hello"}},
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, n1, true)
	require.NoError(t, err, "ChannelMessageSendIdempotent")
	require.NotNil(t, msg, "msg")
	require.Equal(t, "created-42", msg.ID, "msg")
	require.Equal(t, http.MethodPost, gotMethod, "request")
	require.True(t, strings.HasSuffix(gotPath, "/channels/chan-99/messages"), "request")
	require.Equal(t, n1, gotBody["nonce"], "payload nonce")
	require.Equal(t, true, gotBody["enforce_nonce"], "payload enforce_nonce")

	// Invalid JSON response returns a decode error.
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hdr := make(http.Header)
			hdr.Set("Content-Type", "application/json")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     hdr,
				Body:       io.NopCloser(strings.NewReader(`not-json`)),
				Request:    r,
			}, nil
		}),
	}
	_, err = client.ChannelMessageSendIdempotent("chan-99", &discordgo.MessageSend{}, n1, true)
	require.Error(t, err, "expected JSON unmarshal error on invalid Discord response")
}

func TestConsumer_404RecoverySkipsRepostOnStaleMessageID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{
		editErrs: []error{
			&discordgo.RESTError{
				Response: &http.Response{StatusCode: http.StatusNotFound},
				Message:  &discordgo.APIErrorMessage{Code: discordUnknownMsgID, Message: "Unknown Message"},
			},
		},
	}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: -1,
	})
	require.NoError(t, err, "NewConsumer")
	_, err = store.UpsertCard(ctx, "turn:stale404", cardwire.UpsertCardRequest{
		ChannelID:       "888",
		Header:          "### Stale 404",
		LegacyMessageID: "old-msg",
	})
	require.NoError(t, err, "UpsertCard")
	staleBundle, err := store.GetCardWithSteps(ctx, "turn:stale404")
	require.NoError(t, err, "GetCardWithSteps")
	// Simulate another pod concurrently sinking and recording a newer message_id.
	err = store.RecordDelivery(ctx, "turn:stale404", "newer-msg", 1, 1)
	require.NoError(t, err, "RecordDelivery")

	err = consumer.deliver(ctx, staleBundle.Card, RenderBundle(staleBundle, time.Now()), staleBundle.Card.RenderRequestedSeq)
	require.ErrorIs(t, err, errCardStateChanged, "deliver err")
	require.Empty(t, disc.sends, "sends")
	// handleDeliveryError naks with short delay so a retry applies latest state to newer-msg.
	raw, marshalErr := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:stale404"})
	require.NoError(t, marshalErr, "marshal poke")
	retryMsg := &fakeMsg{data: raw}
	handleErr := consumer.handleDeliveryError(ctx, retryMsg, "turn:stale404", staleBundle.Card.RenderRequestedSeq, err)
	require.NoError(t, handleErr, "handleDeliveryError")
	require.True(t, retryMsg.nacked, "retryMsg")
	require.Equal(t, minRateLimitDelay, retryMsg.nakDelay, "retryMsg")
	// Retry reloads newer-msg and edits it in place without creating a duplicate.
	msg2 := &fakeMsg{data: raw}
	err = consumer.handleMessage(ctx, msg2)
	require.NoError(t, err, "retry handleMessage = (err=%v, acked=%v)", err, msg2.acked)
	require.True(t, msg2.acked, "retry handleMessage")
	require.Empty(t, disc.sends, "sends after retry")
	latest, err := store.GetCardWithSteps(ctx, "turn:stale404")
	require.NoError(t, err, "GetCardWithSteps latest")
	require.Equal(t, "newer-msg", latest.Card.MessageID, "MessageID")
}

type dedupeNonceDiscord struct {
	*fakeDiscord

	byNonce map[string]string
}

func (d *dedupeNonceDiscord) ChannelMessageSendIdempotent(channelID string, data *discordgo.MessageSend, nonce string, enforceNonce bool, opts ...discordgo.RequestOption) (*discordgo.Message, error) {
	if enforceNonce {
		if existingID, ok := d.byNonce[nonce]; ok {
			return &discordgo.Message{ID: existingID}, nil
		}
	}
	msg, err := d.fakeDiscord.ChannelMessageSendIdempotent(channelID, data, nonce, enforceNonce, opts...)
	if err == nil && enforceNonce && msg != nil {
		d.byNonce[nonce] = msg.ID
	}
	return msg, nil
}

func TestConsumer_DeduplicatedNonceSendAppliesLatestComponents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &dedupeNonceDiscord{fakeDiscord: &fakeDiscord{}, byNonce: make(map[string]string)}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: -1,
	})
	require.NoError(t, err, "NewConsumer")
	_, err = store.UpsertCard(ctx, "turn:dedupe-edit", cardwire.UpsertCardRequest{
		ChannelID: "999",
		Header:    "### In Progress",
	})
	require.NoError(t, err, "UpsertCard")
	// Simulate first pod sending the initial payload to Discord and crashing before RecordDelivery.
	nonce := cardSendNonce("turn:dedupe-edit", 0)
	firstMsg, err := disc.ChannelMessageSendIdempotent("999", &discordgo.MessageSend{
		Components: []discordgo.MessageComponent{&discordgo.TextDisplay{Content: "### In Progress"}},
	}, nonce, true)
	require.NoError(t, err, "initial send")

	// Card advances to finalized state while message_id is still empty in Postgres.
	now := time.Now().UTC()
	_, err = store.UpsertCard(ctx, "turn:dedupe-edit", cardwire.UpsertCardRequest{
		ChannelID:   "999",
		Header:      "### Completed",
		CompletedAt: &now,
	})
	require.NoError(t, err, "UpsertCard finalized")

	raw, marshalErr := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:dedupe-edit"})
	require.NoError(t, marshalErr, "marshal poke")
	m := &fakeMsg{data: raw}
	err = consumer.handleMessage(ctx, m)
	require.NoError(t, err, "handleMessage = (err=%v, acked=%v)", err, m.acked)
	require.True(t, m.acked, "handleMessage")
	require.Len(t, disc.sends, 1, "sends")
	require.Len(t, disc.edits, 1, "edits")
	require.Equal(t, firstMsg.ID, disc.edits[0].ID, "edits")
	got := extractContainerText(*disc.edits[0].Components)
	require.Contains(t, got, "### Completed", "edited content")
}
