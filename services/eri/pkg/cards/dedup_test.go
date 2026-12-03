package cards

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pubsub"
)

func TestCardSendNonceAndSessionClientIdempotent(t *testing.T) {
	t.Parallel()

	n1 := cardSendNonce("turn:abc", 0)
	n3 := cardSendNonce("turn:abc", 1)
	n4 := cardSendNonce("turn:def", 0)
	if n1 == "" || len(n1) > 25 {
		t.Fatalf("nonce length = %d, want 1..25", len(n1))
	}
	if n1 == n3 || n1 == n4 {
		t.Fatalf("nonce collision: n1=%q n3=%q n4=%q", n1, n3, n4)
	}
	if NewSessionClient(nil) != nil {
		t.Fatal("NewSessionClient(nil) = non-nil, want nil")
	}

	dg, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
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
	if err != nil {
		t.Fatalf("ChannelMessageSendIdempotent: %v", err)
	}
	if msg == nil || msg.ID != "created-42" {
		t.Fatalf("msg = %+v, want ID created-42", msg)
	}
	if gotMethod != http.MethodPost || !strings.HasSuffix(gotPath, "/channels/chan-99/messages") {
		t.Fatalf("request = %s %s, want POST .../channels/chan-99/messages", gotMethod, gotPath)
	}
	if gotBody["nonce"] != n1 {
		t.Fatalf("payload nonce = %v, want %q", gotBody["nonce"], n1)
	}
	if gotBody["enforce_nonce"] != true {
		t.Fatalf("payload enforce_nonce = %v, want true", gotBody["enforce_nonce"])
	}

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
	if _, err = client.ChannelMessageSendIdempotent("chan-99", &discordgo.MessageSend{}, n1, true); err == nil {
		t.Fatal("expected JSON unmarshal error on invalid Discord response")
	}
}

func TestConsumer_404RecoverySkipsRepostOnStaleMessageID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsub.NewMemoryBus()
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
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}
	if _, err = store.UpsertCard(ctx, "turn:stale404", cardwire.UpsertCardRequest{
		ChannelID:       "888",
		Header:          "### Stale 404",
		LegacyMessageID: "old-msg",
	}); err != nil {
		t.Fatalf("UpsertCard: %v", err)
	}
	staleBundle, err := store.GetCardWithSteps(ctx, "turn:stale404")
	if err != nil {
		t.Fatalf("GetCardWithSteps: %v", err)
	}
	// Simulate another pod concurrently sinking and recording a newer message_id.
	if err = store.RecordDelivery(ctx, "turn:stale404", "newer-msg", 1); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}

	err = consumer.deliver(ctx, staleBundle.Card, RenderBundle(staleBundle, time.Now()))
	if !errors.Is(err, errCardStateChanged) {
		t.Fatalf("deliver err = %v, want errCardStateChanged", err)
	}
	if len(disc.sends) != 0 {
		t.Fatalf("sends = %d, want 0 when ClearMessageID CAS loses", len(disc.sends))
	}
	// handleDeliveryError naks with short delay so a retry applies latest state to newer-msg.
	raw, marshalErr := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:stale404"})
	if marshalErr != nil {
		t.Fatalf("marshal poke: %v", marshalErr)
	}
	retryMsg := &fakeMsg{data: raw}
	if handleErr := handleDeliveryError(retryMsg, "turn:stale404", err); handleErr != nil {
		t.Fatalf("handleDeliveryError: %v", handleErr)
	}
	if !retryMsg.nacked || retryMsg.nakDelay != minRateLimitDelay {
		t.Fatalf("retryMsg = (nacked=%v, delay=%v), want (true, %v)", retryMsg.nacked, retryMsg.nakDelay, minRateLimitDelay)
	}
	// Retry reloads newer-msg and edits it in place without creating a duplicate.
	msg2 := &fakeMsg{data: raw}
	if err = consumer.handleMessage(ctx, msg2); err != nil || !msg2.acked {
		t.Fatalf("retry handleMessage = (err=%v, acked=%v)", err, msg2.acked)
	}
	if len(disc.sends) != 0 {
		t.Fatalf("sends after retry = %d, want 0", len(disc.sends))
	}
	latest, err := store.GetCardWithSteps(ctx, "turn:stale404")
	if err != nil {
		t.Fatalf("GetCardWithSteps latest: %v", err)
	}
	if latest.Card.MessageID != "newer-msg" {
		t.Fatalf("MessageID = %q, want newer-msg preserved", latest.Card.MessageID)
	}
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
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &dedupeNonceDiscord{fakeDiscord: &fakeDiscord{}, byNonce: make(map[string]string)}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: -1,
	})
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}
	if _, err = store.UpsertCard(ctx, "turn:dedupe-edit", cardwire.UpsertCardRequest{
		ChannelID: "999",
		Header:    "### In Progress",
	}); err != nil {
		t.Fatalf("UpsertCard: %v", err)
	}
	// Simulate first pod sending the initial payload to Discord and crashing before RecordDelivery.
	nonce := cardSendNonce("turn:dedupe-edit", 0)
	firstMsg, err := disc.ChannelMessageSendIdempotent("999", &discordgo.MessageSend{
		Components: []discordgo.MessageComponent{&discordgo.TextDisplay{Content: "### In Progress"}},
	}, nonce, true)
	if err != nil {
		t.Fatalf("initial send: %v", err)
	}

	// Card advances to finalized state while message_id is still empty in Postgres.
	now := time.Now().UTC()
	if _, err = store.UpsertCard(ctx, "turn:dedupe-edit", cardwire.UpsertCardRequest{
		ChannelID:   "999",
		Header:      "### Completed",
		CompletedAt: &now,
	}); err != nil {
		t.Fatalf("UpsertCard finalized: %v", err)
	}

	raw, marshalErr := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:dedupe-edit"})
	if marshalErr != nil {
		t.Fatalf("marshal poke: %v", marshalErr)
	}
	m := &fakeMsg{data: raw}
	if err = consumer.handleMessage(ctx, m); err != nil || !m.acked {
		t.Fatalf("handleMessage = (err=%v, acked=%v)", err, m.acked)
	}
	if len(disc.sends) != 1 {
		t.Fatalf("sends = %d, want 1 (deduplicated)", len(disc.sends))
	}
	if len(disc.edits) != 1 || disc.edits[0].ID != firstMsg.ID {
		t.Fatalf("edits = %+v, want 1 edit targeting %q", disc.edits, firstMsg.ID)
	}
	if got := extractContainerText(*disc.edits[0].Components); !strings.Contains(got, "### Completed") {
		t.Fatalf("edited content = %q, want finalized header", got)
	}
}
