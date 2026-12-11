package progresscard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = rt.target.Scheme
	cloned.URL.Host = rt.target.Host
	cloned.Host = rt.target.Host
	return rt.base.RoundTrip(cloned)
}

func newTestDiscordSession(t *testing.T, srv *httptest.Server) *discordgo.Session {
	t.Helper()
	target, err := url.Parse(srv.URL)
	require.NoError(t, err)
	sess, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	sess.Client = &http.Client{
		Transport: &rewriteTransport{
			target: target,
			base:   srv.Client().Transport,
		},
	}
	return sess
}

func TestEmojiSet_GlyphFallback(t *testing.T) {
	t.Parallel()

	var nilSet *EmojiSet
	assert.Equal(t, "✓", nilSet.Glyph(BadgeDone))
	assert.Equal(t, "▸", nilSet.Glyph(BadgeActive))
	assert.Equal(t, "⑂", nilSet.Glyph(BadgePR))
	assert.Equal(t, "↓", nilSet.Glyph(BadgeDeploy))
	assert.Equal(t, "✕", nilSet.Glyph(BadgeFailed))
	assert.Equal(t, "−", nilSet.Glyph(BadgeCancelled))
	assert.Equal(t, "○", nilSet.Glyph(BadgeQueued))
	assert.Equal(t, "○", nilSet.Glyph("unknown"))

	partial := NewEmojiSet(map[string]string{BadgeDone: "<:ae_done_v4:999>"})
	assert.Equal(t, "<:ae_done_v4:999>", partial.Glyph(BadgeDone))
	assert.Equal(t, "▸", partial.Glyph(BadgeActive))
}

func TestEmojiSet_ComponentEmoji(t *testing.T) {
	t.Parallel()

	var nilSet *EmojiSet
	assert.Nil(t, nilSet.ComponentEmoji(BadgeDone))

	set := NewEmojiSet(map[string]string{
		BadgeDone:      "<:ae_done_v4:101>",
		BadgeActive:    "<a:ae_active_v4:102>",
		BadgeCancelled: "<:ae_cancelled_v4:106>",
		BadgeFailed:    "not-an-emoji",
		BadgePR:        "<:bad_id:abc>",
	})

	assert.Equal(t, &discordgo.ComponentEmoji{Name: "ae_done_v4", ID: "101"}, set.ComponentEmoji(BadgeDone))
	assert.Equal(t, &discordgo.ComponentEmoji{Name: "ae_active_v4", ID: "102", Animated: true}, set.ComponentEmoji(BadgeActive))
	assert.Equal(t, &discordgo.ComponentEmoji{Name: "ae_cancelled_v4", ID: "106"}, set.ComponentEmoji(BadgeCancelled))
	assert.Nil(t, set.ComponentEmoji(BadgeFailed))
	assert.Nil(t, set.ComponentEmoji(BadgePR))
	assert.Nil(t, set.ComponentEmoji(BadgeQueued))
}

func TestEmojiCache_ProvisioningAndCaching(t *testing.T) {
	t.Parallel()

	var appCalls atomic.Int32
	var listCalls atomic.Int32
	var createCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me"):
			appCalls.Add(1)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "1234567890"}))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/1234567890/emojis"):
			listCalls.Add(1)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]string{
					{"id": "1001", "name": "ae_done_v4"},
				},
			}))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/applications/1234567890/emojis"):
			n := createCalls.Add(1)
			var body struct {
				Name  string `json:"name"`
				Image string `json:"image"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.True(t, strings.HasPrefix(body.Image, "data:image/png;base64,"))
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{
				"id":   "200" + string('0'+n),
				"name": body.Name,
			}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := newTestDiscordSession(t, srv)
	cache := NewEmojiCache()

	set := cache.Resolve(context.Background(), "aerial", sess)
	require.NotNil(t, set)
	assert.Equal(t, "<:ae_done_v4:1001>", set.Glyph(BadgeDone))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeActive), "<:ae_active_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgePR), "<:ae_pr_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeDeploy), "<:ae_deploy_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeFailed), "<:ae_failed_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeCancelled), "<:ae_cancelled_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeQueued), "<:ae_queued_v4:"))
	assert.Equal(t, int32(1), appCalls.Load())
	assert.Equal(t, int32(1), listCalls.Load())
	assert.Equal(t, int32(6), createCalls.Load())

	// Second call hits cache without any REST calls.
	set2 := cache.Resolve(context.Background(), "aerial", sess)
	assert.Equal(t, set, set2)
	assert.Equal(t, int32(1), appCalls.Load())
	assert.Equal(t, int32(1), listCalls.Load())
	assert.Equal(t, int32(6), createCalls.Load())
}

func TestEmojiCache_MultiPodCreateRaceRelistsOnce(t *testing.T) {
	t.Parallel()

	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "555"}))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/555/emojis"):
			if listCalls.Add(1) == 1 {
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": []any{}}))
				return
			}
			// Second list returns all 7 emojis created by a racing pod.
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]string{
					{"id": "1", "name": "ae_done_v4"},
					{"id": "2", "name": "ae_active_v4"},
					{"id": "3", "name": "ae_pr_v4"},
					{"id": "4", "name": "ae_deploy_v4"},
					{"id": "5", "name": "ae_failed_v4"},
					{"id": "6", "name": "ae_cancelled_v4"},
					{"id": "7", "name": "ae_queued_v4"},
				},
			}))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/applications/555/emojis"):
			w.WriteHeader(http.StatusBadRequest)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"message": "duplicate name"}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := newTestDiscordSession(t, srv)
	cache := NewEmojiCache()

	set := cache.Resolve(context.Background(), "bot-race", sess)
	require.NotNil(t, set)
	assert.Equal(t, "<:ae_done_v4:1>", set.Glyph(BadgeDone))
	assert.Equal(t, "<:ae_cancelled_v4:6>", set.Glyph(BadgeCancelled))
	assert.Equal(t, "<:ae_queued_v4:7>", set.Glyph(BadgeQueued))
	assert.Equal(t, int32(2), listCalls.Load())
}

func TestEmojiCache_RateLimitFailsFastWithBackoff(t *testing.T) {
	t.Parallel()

	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me") {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "555"}))
			return
		}
		listCalls.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"message":     "You are being rate limited.",
			"retry_after": 60,
			"global":      false,
		}))
	}))
	defer srv.Close()

	sess := newTestDiscordSession(t, srv)
	var mu sync.Mutex
	now := time.Unix(1795082400, 0).UTC()
	cache := NewEmojiCache()
	cache.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	start := time.Now()
	got := cache.Resolve(context.Background(), "bot-429", sess)
	elapsed := time.Since(start)
	assert.Nil(t, got)
	assert.Less(t, elapsed, time.Second, "429 must fail fast without retrying")
	assert.Equal(t, int32(1), listCalls.Load())

	// Within 60s backoff window, no additional REST call is made.
	assert.Nil(t, cache.Resolve(context.Background(), "bot-429", sess))
	assert.Equal(t, int32(1), listCalls.Load())

	// After 60s backoff expires, another attempt is made.
	mu.Lock()
	now = now.Add(61 * time.Second)
	mu.Unlock()
	assert.Nil(t, cache.Resolve(context.Background(), "bot-429", sess))
	assert.Equal(t, int32(2), listCalls.Load())
}

func TestEmojiCache_ProvisionRetries429AndPopulatesCache(t *testing.T) {
	t.Parallel()

	var appCalls atomic.Int32
	var listCalls atomic.Int32
	var createCalls atomic.Int32
	var rateLimitedOnce atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me"):
			appCalls.Add(1)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "777"}))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/777/emojis"):
			listCalls.Add(1)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": []any{}}))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/applications/777/emojis"):
			if rateLimitedOnce.CompareAndSwap(false, true) {
				w.Header().Set("Retry-After", "0.01")
				w.WriteHeader(http.StatusTooManyRequests)
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
					"message":     "You are being rate limited.",
					"retry_after": 0.01,
					"global":      false,
				}))
				return
			}
			n := createCalls.Add(1)
			var body struct {
				Name  string `json:"name"`
				Image string `json:"image"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{
				"id":   "300" + string('0'+n),
				"name": body.Name,
			}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := newTestDiscordSession(t, srv)
	cache := NewEmojiCache()

	set := cache.Provision(context.Background(), "fresh-bot", sess)
	require.NotNil(t, set)
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeDone), "<:ae_done_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeActive), "<:ae_active_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgePR), "<:ae_pr_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeDeploy), "<:ae_deploy_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeFailed), "<:ae_failed_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeCancelled), "<:ae_cancelled_v4:"))
	assert.True(t, strings.HasPrefix(set.Glyph(BadgeQueued), "<:ae_queued_v4:"))
	assert.Equal(t, int32(1), appCalls.Load())
	assert.Equal(t, int32(1), listCalls.Load())
	assert.Equal(t, int32(7), createCalls.Load())

	// Subsequent Resolve hits cache with zero REST calls.
	resolved := cache.Resolve(context.Background(), "fresh-bot", sess)
	assert.Equal(t, set, resolved)
	assert.Equal(t, int32(1), appCalls.Load())
	assert.Equal(t, int32(1), listCalls.Load())
	assert.Equal(t, int32(7), createCalls.Load())
}

func TestEmojiCache_ResolveDuringInFlightProvisionDoesNotBlockOrBackoff(t *testing.T) {
	t.Parallel()

	provisionStarted := make(chan struct{})
	releaseProvision := make(chan struct{})
	var listCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "888"}))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/888/emojis"):
			if listCalls.Add(1) == 1 {
				close(provisionStarted)
				<-releaseProvision
			}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]string{
					{"id": "11", "name": "ae_done_v4"},
					{"id": "12", "name": "ae_active_v4"},
					{"id": "13", "name": "ae_pr_v4"},
					{"id": "14", "name": "ae_deploy_v4"},
					{"id": "15", "name": "ae_failed_v4"},
					{"id": "16", "name": "ae_cancelled_v4"},
					{"id": "17", "name": "ae_queued_v4"},
				},
			}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := newTestDiscordSession(t, srv)
	cache := NewEmojiCache()

	done := make(chan *EmojiSet, 1)
	go func() {
		done <- cache.Provision(context.Background(), "warmup-bot", sess)
	}()

	<-provisionStarted

	// Concurrent Resolve must return nil immediately without blocking or poisoning backoff.
	start := time.Now()
	assert.Nil(t, cache.Resolve(context.Background(), "warmup-bot", sess))
	assert.Less(t, time.Since(start), 200*time.Millisecond)

	// Duplicate concurrent Provision is also a no-op returning nil.
	assert.Nil(t, cache.Provision(context.Background(), "warmup-bot", sess))

	close(releaseProvision)
	provisioned := <-done
	require.NotNil(t, provisioned)

	// Immediately after Provision completes, Resolve observes the cached EmojiSet with zero extra REST calls.
	resolved := cache.Resolve(context.Background(), "warmup-bot", sess)
	require.NotNil(t, resolved)
	assert.Equal(t, "<:ae_done_v4:11>", resolved.Glyph(BadgeDone))
	assert.Equal(t, int32(1), listCalls.Load())
}

func TestEmojiCache_ProvisionFailureRecordsBackoff(t *testing.T) {
	t.Parallel()

	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me") {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "999"}))
			return
		}
		listCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"message": "internal error"}))
	}))
	defer srv.Close()

	sess := newTestDiscordSession(t, srv)
	var mu sync.Mutex
	now := time.Unix(1795082400, 0).UTC()
	cache := NewEmojiCache()
	cache.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	assert.Nil(t, cache.Provision(context.Background(), "err-bot", sess))
	assert.Equal(t, int32(1), listCalls.Load())

	// Within 60s backoff window, Resolve makes no additional REST call.
	assert.Nil(t, cache.Resolve(context.Background(), "err-bot", sess))
	assert.Equal(t, int32(1), listCalls.Load())

	// After 60s backoff expires, Resolve retries.
	mu.Lock()
	now = now.Add(61 * time.Second)
	mu.Unlock()
	assert.Nil(t, cache.Resolve(context.Background(), "err-bot", sess))
	assert.Equal(t, int32(2), listCalls.Load())
}

func TestEmojiCache_ProvisionGuardsAndSyncErrorPaths(t *testing.T) {
	t.Parallel()

	var nilCache *EmojiCache
	assert.Nil(t, nilCache.Provision(context.Background(), "bot", nil))
	assert.Nil(t, nilCache.Resolve(context.Background(), "bot", nil))

	cache := NewEmojiCache()
	assert.Nil(t, cache.Provision(context.Background(), "bot", nil))
	assert.Nil(t, cache.Resolve(context.Background(), "bot", nil))

	// Application("@me") returns HTTP 500.
	srvAppErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvAppErr.Close()
	_, err := syncApplicationEmojis(context.Background(), newTestDiscordSession(t, srvAppErr), emojiRequestTimeout, false)
	assert.ErrorContains(t, err, "fetch discord application @me")

	// Application("@me") returns empty ID.
	srvEmptyID := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": ""}))
	}))
	defer srvEmptyID.Close()
	_, err = syncApplicationEmojis(context.Background(), newTestDiscordSession(t, srvEmptyID), emojiRequestTimeout, false)
	assert.ErrorContains(t, err, "empty id")

	// ApplicationEmojiCreate returns empty ID and re-list does not contain the emoji.
	srvEmptyCreate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "444"}))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/444/emojis"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": []any{}}))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/applications/444/emojis"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "", "name": "ae_done_v4"}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srvEmptyCreate.Close()
	_, err = syncApplicationEmojis(context.Background(), newTestDiscordSession(t, srvEmptyCreate), emojiRequestTimeout, false)
	assert.ErrorContains(t, err, "returned empty id")
}
