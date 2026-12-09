package atproto_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
)

func makeTestJWT(exp time.Time) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256"}`))
	pl := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix())))
	return hdr + "." + pl + ".sig"
}

func newMockPDS(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *atproto.Client) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := atproto.NewClient(srv.URL, "bot.example.com", "app-pass-123", srv.Client())
	return srv, client
}

func wantFacet(start, end int, featureType, key, val string) map[string]any {
	return map[string]any{
		"index": map[string]any{"byteStart": float64(start), "byteEnd": float64(end)},
		"features": []any{
			map[string]any{"$type": featureType, key: val},
		},
	}
}

func writeRaw(w http.ResponseWriter, body string) {
	if _, err := w.Write([]byte(body)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func TestSession_CreateRefreshAndPDSDiscovery(t *testing.T) {
	t.Parallel()

	var pdsHits atomic.Int32
	pdsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pdsHits.Add(1)
		switch r.URL.Path {
		case "/xrpc/app.bsky.actor.getProfile":
			if r.Header.Get("Authorization") == "Bearer expired-tok" {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "ExpiredToken", "message": "expired"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"handle": "bot.example.com"})
		case "/xrpc/com.atproto.server.refreshSession":
			assert.Equal(t, "Bearer ref-1", r.Header.Get("Authorization"))
			writeJSON(w, http.StatusOK, map[string]any{
				"did":        "did:plc:bot123",
				"handle":     "bot.example.com",
				"accessJwt":  makeTestJWT(time.Now().Add(time.Hour)),
				"refreshJwt": "ref-2",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(pdsSrv.Close)

	entrySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/xrpc/com.atproto.server.createSession", r.URL.Path)
		writeJSON(w, http.StatusOK, map[string]any{
			"did":        "did:plc:bot123",
			"handle":     "bot.example.com",
			"accessJwt":  "expired-tok",
			"refreshJwt": "ref-1",
			"didDoc": map[string]any{
				"service": []map[string]string{
					{"id": "#atproto_pds", "type": "AtprotoPersonalDataServer", "serviceEndpoint": pdsSrv.URL},
				},
			},
		})
	}))
	t.Cleanup(entrySrv.Close)

	client := atproto.NewClient(entrySrv.URL, "bot.example.com", "pw", entrySrv.Client())
	assert.Equal(t, "bot.example.com", client.Handle())

	did, err := client.SessionDID(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "did:plc:bot123", did)

	raw, err := client.GetProfile(t.Context(), "")
	require.NoError(t, err)
	assert.JSONEq(t, `{"handle":"bot.example.com"}`, string(raw))
	assert.GreaterOrEqual(t, pdsHits.Load(), int32(3))
}

func TestSession_RefreshFallbackToCreate(t *testing.T) {
	t.Parallel()

	var createCalls atomic.Int32
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			n := createCalls.Add(1)
			tok := "tok-1"
			if n > 1 {
				tok = makeTestJWT(time.Now().Add(time.Hour))
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"did":        "did:plc:bot",
				"accessJwt":  tok,
				"refreshJwt": "ref-bad",
			})
		case "/xrpc/com.atproto.server.refreshSession":
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "ExpiredToken", "message": "refresh expired"})
		case "/xrpc/app.bsky.actor.getProfile":
			if r.Header.Get("Authorization") == "Bearer tok-1" {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "ExpiredToken", "message": "access expired"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"did": "did:plc:bot"})
		}
	})

	raw, err := client.GetProfile(t.Context(), "other.example.com")
	require.NoError(t, err)
	assert.JSONEq(t, `{"did":"did:plc:bot"}`, string(raw))
	assert.Equal(t, int32(2), createCalls.Load())
}

func TestCreatePost_FacetsReplyQuoteAndImages(t *testing.T) {
	t.Parallel()

	var capturedRecord map[string]any
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/com.atproto.identity.resolveHandle":
			handle := r.URL.Query().Get("handle")
			if handle == "alice.example.com" {
				writeJSON(w, http.StatusOK, map[string]string{"did": "did:plc:alice"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "InvalidRequest", "message": "not found"})
		case "/xrpc/app.bsky.feed.getPosts":
			uri := r.URL.Query().Get("uris")
			if strings.HasSuffix(uri, "/parent1") {
				writeJSON(w, http.StatusOK, map[string]any{
					"posts": []map[string]any{{
						"uri": uri,
						"cid": "cid-parent",
						"record": map[string]any{
							"reply": map[string]any{
								"root": map[string]string{"uri": "at://did:plc:root/app.bsky.feed.post/r0", "cid": "cid-root"},
							},
						},
					}},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"posts": []map[string]any{{"uri": uri, "cid": "cid-quote"}},
			})
		case "/xrpc/com.atproto.repo.createRecord":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			capturedRecord, _ = body["record"].(map[string]any)
			writeJSON(w, http.StatusOK, map[string]string{
				"uri": "at://did:plc:bot/app.bsky.feed.post/3knew",
				"cid": "cid-new",
			})
		}
	})

	text := "🔥 Hey @alice.example.com check https://example.com/a. #golang"
	out, err := client.CreatePost(t.Context(), atproto.CreatePostInput{
		Text:       text,
		ReplyToURI: "https://bsky.app/profile/alice.example.com/post/parent1",
		QuoteURI:   "at://did:plc:alice/app.bsky.feed.post/quote1",
		Images: []atproto.PostImage{{
			Alt: "demo",
			Image: atproto.BlobRef{
				Type:     "blob",
				Ref:      map[string]string{"$link": "bafy123"},
				MimeType: "image/png",
				Size:     42,
			},
			AspectRatio: &atproto.AspectRatio{Width: 1600, Height: 900},
		}},
		Langs: []string{"en"},
	})
	require.NoError(t, err)
	assert.Equal(t, "at://did:plc:bot/app.bsky.feed.post/3knew", out.URI)
	assert.Equal(t, "cid-new", out.CID)
	assert.Equal(t, "https://bsky.app/profile/bot.example.com/post/3knew", out.URL)

	facets, ok := capturedRecord["facets"].([]any)
	require.True(t, ok)
	require.Len(t, facets, 3)

	// "🔥" (4 bytes) + " Hey " (5 bytes) = 9
	// "@alice.example.com" = 18 bytes -> [9, 27]
	// " check " (7 bytes) = 34
	// "https://example.com/a" = 21 bytes -> [34, 55] (trailing '.' excluded)
	// ". " (2 bytes) = 57
	// "#golang" = 7 bytes -> [57, 64]
	wantFacets := []any{
		wantFacet(34, 55, "app.bsky.richtext.facet#link", "uri", "https://example.com/a"),
		wantFacet(9, 27, "app.bsky.richtext.facet#mention", "did", "did:plc:alice"),
		wantFacet(57, 64, "app.bsky.richtext.facet#tag", "tag", "golang"),
	}
	assert.Equal(t, wantFacets, facets)

	embed, ok := capturedRecord["embed"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "app.bsky.embed.recordWithMedia", embed["$type"])
	media, ok := embed["media"].(map[string]any)
	require.True(t, ok)
	images, ok := media["images"].([]any)
	require.True(t, ok)
	require.Len(t, images, 1)
	img0, ok := images[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"width": float64(1600), "height": float64(900)}, img0["aspectRatio"])

	reply, ok := capturedRecord["reply"].(map[string]any)
	require.True(t, ok)
	root, ok := reply["root"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "cid-root", root["cid"])
}

func TestCreatePost_ValidationAndEmbedVariants(t *testing.T) {
	t.Parallel()

	var lastRecord map[string]any
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/app.bsky.feed.getPosts":
			writeJSON(w, http.StatusOK, map[string]any{
				"posts": []map[string]any{{"uri": r.URL.Query().Get("uris"), "cid": "cid-1"}},
			})
		case "/xrpc/com.atproto.repo.createRecord":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			lastRecord, _ = body["record"].(map[string]any)
			writeJSON(w, http.StatusOK, map[string]string{
				"uri": "at://did:plc:bot/app.bsky.feed.post/r1",
				"cid": "cid-r1",
			})
		}
	})

	_, err := client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "   "})
	require.ErrorContains(t, err, "post text is required")

	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: strings.Repeat("a", 301)})
	require.ErrorContains(t, err, "300 character limit")

	// 300 multi-rune grapheme clusters (ZWJ family emoji + flag emoji + subdivision tag flag) are within the 300-grapheme limit.
	graphemeText := strings.Repeat("👨‍👩‍👧‍👦", 100) + strings.Repeat("🇺🇸", 100) + strings.Repeat("🏴󠁧󠁢󠁥󠁮󠁧󠁿", 100)
	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: graphemeText})
	require.NoError(t, err)

	// 301 grapheme clusters are rejected.
	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: graphemeText + "!"})
	require.ErrorContains(t, err, "300 character limit")

	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{
		Text:   "too many",
		Images: make([]atproto.PostImage, 5),
	})
	require.ErrorContains(t, err, "at most 4 images")

	for _, badAR := range []atproto.AspectRatio{
		{Width: 0, Height: 100},
		{Width: 100, Height: 0},
		{Width: -1, Height: 100},
		{Width: 100, Height: -5},
	} {
		ar := badAR
		_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{
			Text:   "bad aspect ratio",
			Images: []atproto.PostImage{{Alt: "pic", AspectRatio: &ar}},
		})
		require.ErrorContains(t, err, "aspectRatio width and height must be positive")
	}

	// Quote-only embed
	out, err := client.CreatePost(t.Context(), atproto.CreatePostInput{
		Text:     "quoting",
		QuoteURI: "at://did:plc:a/app.bsky.feed.post/1",
	})
	require.NoError(t, err)
	assert.Equal(t, "cid-r1", out.CID)
	embed, ok := lastRecord["embed"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "app.bsky.embed.record", embed["$type"])

	// Images-only embed + reply to root post (no existing root -> root == parent)
	out, err = client.CreatePost(t.Context(), atproto.CreatePostInput{
		Text:       "reply with pic",
		ReplyToURI: "at://did:plc:a/app.bsky.feed.post/1",
		Images:     []atproto.PostImage{{Alt: "pic"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "cid-r1", out.CID)
	embed, ok = lastRecord["embed"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "app.bsky.embed.images", embed["$type"])
	imgs, ok := embed["images"].([]any)
	require.True(t, ok)
	require.Len(t, imgs, 1)
	imgMap, ok := imgs[0].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, imgMap, "aspectRatio")
	reply, ok := lastRecord["reply"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, reply["parent"], reply["root"])
}

func TestDeletePostAndUploadBlob(t *testing.T) {
	t.Parallel()

	var deletedRkey string
	var uploadedMime string
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/com.atproto.repo.deleteRecord":
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			deletedRkey = body["rkey"]
			writeJSON(w, http.StatusOK, map[string]any{})
		case "/xrpc/com.atproto.repo.uploadBlob":
			uploadedMime = r.Header.Get("Content-Type")
			b, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			writeJSON(w, http.StatusOK, map[string]any{
				"blob": map[string]any{
					"$type":    "blob",
					"ref":      map[string]string{"$link": "bafyblob"},
					"mimeType": uploadedMime,
					"size":     len(b),
				},
			})
		}
	})

	require.NoError(t, client.DeletePost(t.Context(), "at://did:plc:bot/app.bsky.feed.post/rkey42"))
	assert.Equal(t, "rkey42", deletedRkey)

	require.ErrorContains(t, client.DeletePost(t.Context(), "at://only-one"), "invalid at-uri")
	require.ErrorContains(t, client.DeletePost(t.Context(), "at://did:plc:bot/app.bsky.graph.follow/rkey1"), "cannot delete non-post collection")
	require.ErrorContains(t, client.DeletePost(t.Context(), "at://did:plc:bot/app.bsky.actor.profile/self"), "cannot delete non-post collection")

	blob, err := client.UploadBlob(t.Context(), []byte("png-bytes"), "image/png")
	require.NoError(t, err)
	assert.Equal(t, "image/png", blob.MimeType)
	assert.Equal(t, 9, blob.Size)

	_, err = client.UploadBlob(t.Context(), nil, "image/png")
	require.ErrorContains(t, err, "blob data is required")

	_, err = client.UploadBlob(t.Context(), make([]byte, 1_000_001), "image/png")
	require.ErrorContains(t, err, "exceeds 1000000 byte limit")

	_, err = client.UploadBlob(t.Context(), []byte("x"), "")
	require.ErrorContains(t, err, "mime_type is required")
}

func TestReadAndChatMethods(t *testing.T) {
	t.Parallel()

	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/com.atproto.identity.resolveHandle":
			writeJSON(w, http.StatusOK, map[string]string{"did": "did:plc:peer"})
		case "/xrpc/app.bsky.feed.getAuthorFeed":
			assert.Equal(t, "bot.example.com", r.URL.Query().Get("actor"))
			assert.Equal(t, "10", r.URL.Query().Get("limit"))
			assert.Equal(t, "c1", r.URL.Query().Get("cursor"))
			writeJSON(w, http.StatusOK, map[string]any{"feed": []any{}})
		case "/xrpc/app.bsky.feed.getPostThread":
			assert.Equal(t, "at://did:plc:peer/app.bsky.feed.post/p1", r.URL.Query().Get("uri"))
			assert.Equal(t, "3", r.URL.Query().Get("depth"))
			writeJSON(w, http.StatusOK, map[string]any{"thread": map[string]any{}})
		case "/xrpc/app.bsky.feed.searchPosts":
			assert.Equal(t, "golang", r.URL.Query().Get("q"))
			assert.Equal(t, "latest", r.URL.Query().Get("sort"))
			assert.Equal(t, "peer.example.com", r.URL.Query().Get("author"))
			writeJSON(w, http.StatusOK, map[string]any{"posts": []any{}})
		case "/xrpc/app.bsky.notification.listNotifications":
			writeJSON(w, http.StatusOK, map[string]any{
				"cursor": "nc1",
				"notifications": []map[string]any{{
					"uri":       "at://did:plc:peer/app.bsky.feed.post/n1",
					"reason":    "mention",
					"indexedAt": "2026-01-01T00:00:00Z",
				}},
			})
		case "/xrpc/chat.bsky.convo.listConvos":
			assert.Equal(t, "did:web:api.bsky.chat#bsky_chat", r.Header.Get("Atproto-Proxy"))
			writeJSON(w, http.StatusOK, map[string]any{"convos": []any{}})
		case "/xrpc/chat.bsky.convo.getMessages":
			assert.Equal(t, "did:web:api.bsky.chat#bsky_chat", r.Header.Get("Atproto-Proxy"))
			assert.Equal(t, "convo-1", r.URL.Query().Get("convoId"))
			writeJSON(w, http.StatusOK, map[string]any{"messages": []any{}})
		case "/xrpc/chat.bsky.convo.getConvoForMembers":
			assert.Equal(t, "did:plc:peer", r.URL.Query().Get("members"))
			writeJSON(w, http.StatusOK, map[string]any{"convo": map[string]string{"id": "convo-resolved"}})
		case "/xrpc/chat.bsky.convo.sendMessage":
			assert.Equal(t, "did:web:api.bsky.chat#bsky_chat", r.Header.Get("Atproto-Proxy"))
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			writeJSON(w, http.StatusOK, map[string]any{"id": "msg-1", "convoId": body["convoId"]})
		case "/xrpc/chat.bsky.convo.acceptConvo":
			assert.Equal(t, "did:web:api.bsky.chat#bsky_chat", r.Header.Get("Atproto-Proxy"))
			writeJSON(w, http.StatusOK, map[string]any{"rev": "rev-2"})
		case "/xrpc/chat.bsky.convo.getLog":
			assert.Equal(t, "did:web:api.bsky.chat#bsky_chat", r.Header.Get("Atproto-Proxy"))
			writeJSON(w, http.StatusOK, map[string]any{
				"cursor": "rev-3",
				"logs":   []map[string]any{{"$type": "chat.bsky.convo.defs#logCreateMessage", "rev": "rev-3", "convoId": "convo-1"}},
			})
		}
	})

	feed, err := client.GetAuthorFeed(t.Context(), "", 10, "c1")
	require.NoError(t, err)
	assert.JSONEq(t, `{"feed":[]}`, string(feed))

	thread, err := client.GetPostThread(t.Context(), "https://bsky.app/profile/peer.example.com/post/p1", 3)
	require.NoError(t, err)
	assert.JSONEq(t, `{"thread":{}}`, string(thread))

	posts, err := client.SearchPosts(t.Context(), "golang", 5, "latest", "peer.example.com")
	require.NoError(t, err)
	assert.JSONEq(t, `{"posts":[]}`, string(posts))

	_, err = client.SearchPosts(t.Context(), "", 5, "", "")
	require.ErrorContains(t, err, "search query is required")

	notifs, err := client.ListNotifications(t.Context(), 20, "c0")
	require.NoError(t, err)
	assert.Equal(t, "nc1", notifs.Cursor)
	require.Len(t, notifs.Notifications, 1)

	convos, err := client.ListConvos(t.Context(), 10, "c0")
	require.NoError(t, err)
	assert.JSONEq(t, `{"convos":[]}`, string(convos))

	msgs, err := client.GetMessages(t.Context(), "convo-1", 10, "c0")
	require.NoError(t, err)
	assert.JSONEq(t, `{"messages":[]}`, string(msgs))

	_, err = client.GetMessages(t.Context(), "", 10, "")
	require.ErrorContains(t, err, "convo_id is required")

	sent, err := client.SendMessage(t.Context(), atproto.SendMessageInput{
		Text:            "hello",
		RecipientHandle: "peer.example.com",
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"msg-1","convoId":"convo-resolved"}`, string(sent))

	_, err = client.SendMessage(t.Context(), atproto.SendMessageInput{Text: ""})
	require.ErrorContains(t, err, "message text is required")

	_, err = client.SendMessage(t.Context(), atproto.SendMessageInput{Text: "hi"})
	require.ErrorContains(t, err, "convo_id, recipient_handle, or recipient_did is required")

	accepted, err := client.AcceptConvo(t.Context(), "convo-1")
	require.NoError(t, err)
	assert.JSONEq(t, `{"rev":"rev-2"}`, string(accepted))

	_, err = client.AcceptConvo(t.Context(), "")
	require.ErrorContains(t, err, "convo_id is required")

	logs, err := client.GetLog(t.Context(), "rev-1")
	require.NoError(t, err)
	assert.Equal(t, "rev-3", logs.Cursor)
	require.Len(t, logs.Logs, 1)
}

func TestNormalizePostURI_ErrorsAndXRPCError(t *testing.T) {
	t.Parallel()

	_, client := newMockPDS(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "boom"})
	})

	_, err := client.NormalizePostURI(t.Context(), "")
	require.ErrorContains(t, err, "post uri is required")

	_, err = client.NormalizePostURI(t.Context(), "https://example.com/post/1")
	require.ErrorContains(t, err, "unsupported post uri")

	_, err = client.NormalizePostURI(t.Context(), "https://bsky.app/profile/alice")
	require.ErrorContains(t, err, "invalid bsky.app post URL")

	_, err = client.SessionDID(t.Context())
	require.Error(t, err)
	assert.ErrorContains(t, err, "xrpc status 500: boom")
}

func TestNewClient_NilHTTPClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/xrpc/com.atproto.server.createSession", r.URL.Path)
		writeJSON(w, http.StatusOK, map[string]any{
			"did":       "did:plc:default-client",
			"handle":    "bot.example.com",
			"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
		})
	}))
	t.Cleanup(srv.Close)

	c := atproto.NewClient(srv.URL, "bot.example.com", "pw", nil)
	did, err := c.SessionDID(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "did:plc:default-client", did)
}

func TestCreatePost_FacetsSkipOverlappingURLsAndSupportUnicodeTags(t *testing.T) {
	t.Parallel()

	var capturedRecord map[string]any
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/com.atproto.identity.resolveHandle":
			writeJSON(w, http.StatusOK, map[string]string{"did": "did:plc:alice"})
		case "/xrpc/com.atproto.repo.createRecord":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			capturedRecord, _ = body["record"].(map[string]any)
			writeJSON(w, http.StatusOK, map[string]string{
				"uri": "at://did:plc:bot/app.bsky.feed.post/u1",
				"cid": "cid-u1",
			})
		}
	})

	// URLs containing #intro and /@alice.example.com must NOT emit overlapping tag/mention facets.
	// Standalone #café (NFD with combining mark) must emit a Unicode tag facet with UTF-8 byte offsets.
	text := "See https://example.com/#intro and https://example.com/@alice.example.com #cafe\u0301"
	_, err := client.CreatePost(t.Context(), atproto.CreatePostInput{Text: text})
	require.NoError(t, err)

	facets, ok := capturedRecord["facets"].([]any)
	require.True(t, ok)
	wantFacets := []any{
		wantFacet(4, 30, "app.bsky.richtext.facet#link", "uri", "https://example.com/#intro"),
		wantFacet(35, 73, "app.bsky.richtext.facet#link", "uri", "https://example.com/@alice.example.com"),
		wantFacet(74, 81, "app.bsky.richtext.facet#tag", "tag", "cafe\u0301"),
	}
	assert.Equal(t, wantFacets, facets)
}

func TestSession_InvalidResponsesAndErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "bad json", body: "{not-json", wantErr: "decode session response"},
		{name: "missing did", body: `{"accessJwt":"abc"}`, wantErr: "missing did or accessJwt"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, client := newMockPDS(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				writeRaw(w, tc.body)
			})
			_, err := client.SessionDID(t.Context())
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestMethods_UpstreamErrors(t *testing.T) {
	t.Parallel()

	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/xrpc/com.atproto.server.createSession" {
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Upstream", "message": "failed"})
	})

	_, err := client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "hi"})
	require.ErrorContains(t, err, "createRecord")

	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "hi", ReplyToURI: "at://did:plc:a/app.bsky.feed.post/1"})
	require.ErrorContains(t, err, "resolve reply target")

	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "hi", QuoteURI: "at://did:plc:a/app.bsky.feed.post/1"})
	require.ErrorContains(t, err, "resolve quote target")

	require.ErrorContains(t, client.DeletePost(t.Context(), "at://did:plc:bot/app.bsky.feed.post/1"), "deleteRecord")
	_, err = client.UploadBlob(t.Context(), []byte("x"), "image/png")
	require.ErrorContains(t, err, "uploadBlob")
	_, err = client.GetProfile(t.Context(), "a")
	require.ErrorContains(t, err, "getProfile")
	_, err = client.GetAuthorFeed(t.Context(), "a", 1, "")
	require.ErrorContains(t, err, "getAuthorFeed")
	_, err = client.GetPostThread(t.Context(), "at://did:plc:a/app.bsky.feed.post/1", 1)
	require.ErrorContains(t, err, "getPostThread")
	_, err = client.SearchPosts(t.Context(), "q", 1, "", "")
	require.ErrorContains(t, err, "searchPosts")
	_, err = client.ListNotifications(t.Context(), 1, "")
	require.ErrorContains(t, err, "listNotifications")
	_, err = client.ListConvos(t.Context(), 1, "")
	require.ErrorContains(t, err, "listConvos")
	_, err = client.GetMessages(t.Context(), "c1", 1, "")
	require.ErrorContains(t, err, "getMessages")
	_, err = client.SendMessage(t.Context(), atproto.SendMessageInput{Text: "hi", ConvoID: "c1"})
	require.ErrorContains(t, err, "sendMessage")
	_, err = client.SendMessage(t.Context(), atproto.SendMessageInput{Text: "hi", RecipientDID: "did:plc:peer"})
	require.ErrorContains(t, err, "getConvoForMembers")
	_, err = client.AcceptConvo(t.Context(), "c1")
	require.ErrorContains(t, err, "acceptConvo")
	_, err = client.GetLog(t.Context(), "")
	require.ErrorContains(t, err, "getLog")
}

func TestClient_ValidationAndDecodeErrors(t *testing.T) {
	t.Parallel()

	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/app.bsky.feed.getPosts":
			writeJSON(w, http.StatusOK, map[string]any{"posts": []any{}})
		case "/xrpc/chat.bsky.convo.getConvoForMembers":
			writeJSON(w, http.StatusOK, map[string]any{"convo": map[string]string{"id": ""}})
		case "/xrpc/app.bsky.notification.listNotifications",
			"/xrpc/chat.bsky.convo.getLog",
			"/xrpc/com.atproto.repo.uploadBlob",
			"/xrpc/com.atproto.repo.createRecord":
			w.WriteHeader(http.StatusOK)
			writeRaw(w, "{bad-json")
		}
	})

	_, err := client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "hi", ReplyToURI: "at://did:plc:a/app.bsky.feed.post/1"})
	require.ErrorContains(t, err, "post not found")

	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "hi"})
	require.ErrorContains(t, err, "decode createRecord")

	_, err = client.UploadBlob(t.Context(), []byte("x"), "image/png")
	require.ErrorContains(t, err, "decode uploadBlob")

	_, err = client.ListNotifications(t.Context(), 5, "")
	require.ErrorContains(t, err, "decode listNotifications")

	_, err = client.GetLog(t.Context(), "")
	require.ErrorContains(t, err, "decode getLog")

	_, err = client.SendMessage(t.Context(), atproto.SendMessageInput{Text: "hi", RecipientDID: "did:plc:peer"})
	require.ErrorContains(t, err, "empty convo id")
}

func TestSession_ProactiveRefreshAndNetworkErrors(t *testing.T) {
	t.Parallel()

	var refreshCount atomic.Int32
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":        "did:plc:bot",
				"handle":     "bot.example.com",
				"accessJwt":  makeTestJWT(time.Now().Add(-time.Minute)), // already expired
				"refreshJwt": "ref-1",
			})
		case "/xrpc/com.atproto.server.refreshSession":
			refreshCount.Add(1)
			writeJSON(w, http.StatusOK, map[string]any{
				"did":        "did:plc:bot",
				"handle":     "bot.example.com",
				"accessJwt":  makeTestJWT(time.Now().Add(time.Hour)),
				"refreshJwt": "ref-2",
			})
		case "/xrpc/app.bsky.actor.getProfile":
			writeJSON(w, http.StatusOK, map[string]string{"did": "did:plc:bot"})
		case "/xrpc/app.bsky.feed.getPostThread":
			writeJSON(w, http.StatusOK, map[string]any{"thread": map[string]any{}})
		}
	})

	// First call creates an already-expired session; second call proactively refreshes it.
	_, err := client.SessionDID(t.Context())
	require.NoError(t, err)
	_, err = client.GetProfile(t.Context(), "")
	require.NoError(t, err)
	assert.Equal(t, int32(1), refreshCount.Load())

	// DID passthrough in NormalizePostURI
	_, err = client.GetPostThread(t.Context(), "https://bsky.app/profile/did:plc:peer/post/p1", 1)
	require.NoError(t, err)

	// Invalid URI error paths
	_, err = client.GetPostThread(t.Context(), "not-a-uri", 1)
	require.ErrorContains(t, err, "unsupported post uri")
	require.ErrorContains(t, client.DeletePost(t.Context(), "not-a-uri"), "unsupported post uri")
}

func TestDoRaw_NetworkAndPlainTextErrors(t *testing.T) {
	t.Parallel()

	srv, client := newMockPDS(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeRaw(w, "plain text error")
	})

	_, err := client.GetProfile(t.Context(), "")
	require.ErrorContains(t, err, "plain text error")

	// Close server to trigger network error
	srv.Close()
	_, err = client.GetProfile(t.Context(), "")
	require.ErrorContains(t, err, "http request")
}

func TestResolveHandle_DecodeAndEmptyDID(t *testing.T) {
	t.Parallel()

	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			writeJSON(w, http.StatusOK, map[string]any{
				"did":       "did:plc:bot",
				"handle":    "bot.example.com",
				"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
			})
		case "/xrpc/com.atproto.identity.resolveHandle":
			if r.URL.Query().Get("handle") == "bad.example.com" {
				writeRaw(w, "{bad")
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"did": ""})
		case "/xrpc/app.bsky.feed.getPosts":
			writeRaw(w, "{bad")
		case "/xrpc/chat.bsky.convo.getConvoForMembers":
			writeRaw(w, "{bad")
		}
	})

	_, err := client.NormalizePostURI(t.Context(), "https://bsky.app/profile/bad.example.com/post/1")
	require.ErrorContains(t, err, "decode resolveHandle")

	_, err = client.NormalizePostURI(t.Context(), "https://bsky.app/profile/empty.example.com/post/1")
	require.ErrorContains(t, err, "empty did")

	_, err = client.CreatePost(t.Context(), atproto.CreatePostInput{Text: "hi", ReplyToURI: "at://did:plc:a/app.bsky.feed.post/1"})
	require.ErrorContains(t, err, "decode getPosts")

	_, err = client.SendMessage(t.Context(), atproto.SendMessageInput{Text: "hi", RecipientDID: "did:plc:peer"})
	require.ErrorContains(t, err, "decode getConvoForMembers")
}

func TestForceRefresh_CreateFallbackFails(t *testing.T) {
	t.Parallel()

	var creates atomic.Int32
	_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			if creates.Add(1) == 1 {
				writeJSON(w, http.StatusOK, map[string]any{
					"did":       "did:plc:bot",
					"accessJwt": "a.not-base64!.c",
				})
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "AuthFailed", "message": "bad creds"})
		case "/xrpc/app.bsky.actor.getProfile":
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "ExpiredToken", "message": "expired"})
		}
	})

	_, err := client.GetProfile(t.Context(), "")
	require.ErrorContains(t, err, "bad creds")
}

func TestFollow_SuccessAndIdempotency(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		actor          string
		wantActorQuery string
		profileBody    string
		createStatus   int
		createBody     string
		wantOut        *atproto.FollowOutput
	}{
		{
			name:           "new_follow_by_handle_with_at",
			actor:          "  @alice.example.com  ",
			wantActorQuery: "alice.example.com",
			profileBody:    `{"did":"did:plc:alice","handle":"alice.example.com","viewer":{}}`,
			createStatus:   http.StatusOK,
			createBody:     `{"uri":"at://did:plc:bot/app.bsky.graph.follow/f1","cid":"cid-f1"}`,
			wantOut: &atproto.FollowOutput{
				URI:        "at://did:plc:bot/app.bsky.graph.follow/f1",
				CID:        "cid-f1",
				SubjectDID: "did:plc:alice",
			},
		},
		{
			name:           "new_follow_by_did",
			actor:          "did:plc:bob",
			wantActorQuery: "did:plc:bob",
			profileBody:    `{"did":"did:plc:bob","handle":"bob.example.com"}`,
			createStatus:   http.StatusOK,
			createBody:     `{"uri":"at://did:plc:bot/app.bsky.graph.follow/f2","cid":"cid-f2"}`,
			wantOut: &atproto.FollowOutput{
				URI:        "at://did:plc:bot/app.bsky.graph.follow/f2",
				CID:        "cid-f2",
				SubjectDID: "did:plc:bob",
			},
		},
		{
			name:           "already_following_idempotent",
			actor:          "alice.example.com",
			wantActorQuery: "alice.example.com",
			profileBody:    `{"did":"did:plc:alice","viewer":{"following":"at://did:plc:bot/app.bsky.graph.follow/existing"}}`,
			createStatus:   http.StatusInternalServerError,
			createBody:     `{"message":"should not create duplicate"}`,
			wantOut: &atproto.FollowOutput{
				URI:              "at://did:plc:bot/app.bsky.graph.follow/existing",
				SubjectDID:       "did:plc:alice",
				AlreadyFollowing: true,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var gotRecord map[string]any
			_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/xrpc/com.atproto.server.createSession":
					writeJSON(w, http.StatusOK, map[string]any{
						"did":       "did:plc:bot",
						"handle":    "bot.example.com",
						"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
					})
				case "/xrpc/app.bsky.actor.getProfile":
					assert.Equal(t, tc.wantActorQuery, r.URL.Query().Get("actor"))
					w.Header().Set("Content-Type", "application/json")
					writeRaw(w, tc.profileBody)
				case "/xrpc/com.atproto.repo.createRecord":
					var body map[string]any
					require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					assert.Equal(t, "did:plc:bot", body["repo"])
					assert.Equal(t, "app.bsky.graph.follow", body["collection"])
					gotRecord, _ = body["record"].(map[string]any)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.createStatus)
					writeRaw(w, tc.createBody)
				}
			})

			out, err := client.Follow(t.Context(), tc.actor)
			require.NoError(t, err)
			assert.Equal(t, tc.wantOut, out)
			if !tc.wantOut.AlreadyFollowing {
				require.NotNil(t, gotRecord)
				assert.Equal(t, "app.bsky.graph.follow", gotRecord["$type"])
				assert.Equal(t, tc.wantOut.SubjectDID, gotRecord["subject"])
				assert.NotEmpty(t, gotRecord["createdAt"])
			} else {
				assert.Nil(t, gotRecord)
			}
		})
	}
}

func TestFollow_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		actor         string
		profileStatus int
		profileBody   string
		createStatus  int
		createBody    string
		wantErr       string
	}{
		{name: "empty_actor", actor: "   ", wantErr: "actor is required"},
		{name: "at_only_actor", actor: " @ ", wantErr: "actor is required"},
		{
			name:          "self_follow_rejected",
			actor:         "bot.example.com",
			profileStatus: http.StatusOK,
			profileBody:   `{"did":"did:plc:bot","handle":"bot.example.com"}`,
			wantErr:       "cannot follow self",
		},
		{
			name:          "missing_did_in_profile",
			actor:         "alice.example.com",
			profileStatus: http.StatusOK,
			profileBody:   `{"handle":"alice.example.com"}`,
			wantErr:       "missing did",
		},
		{
			name:          "invalid_profile_json",
			actor:         "alice.example.com",
			profileStatus: http.StatusOK,
			profileBody:   `{bad`,
			wantErr:       "decode getProfile",
		},
		{
			name:          "upstream_get_profile_error",
			actor:         "alice.example.com",
			profileStatus: http.StatusBadRequest,
			profileBody:   `{"error":"InvalidRequest","message":"Profile not found"}`,
			wantErr:       "Profile not found",
		},
		{
			name:          "upstream_create_record_error",
			actor:         "alice.example.com",
			profileStatus: http.StatusOK,
			profileBody:   `{"did":"did:plc:alice"}`,
			createStatus:  http.StatusBadGateway,
			createBody:    `{"error":"Upstream","message":"create failed"}`,
			wantErr:       "createRecord",
		},
		{
			name:          "invalid_create_record_json",
			actor:         "alice.example.com",
			profileStatus: http.StatusOK,
			profileBody:   `{"did":"did:plc:alice"}`,
			createStatus:  http.StatusOK,
			createBody:    `{bad`,
			wantErr:       "decode createRecord",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/xrpc/com.atproto.server.createSession":
					writeJSON(w, http.StatusOK, map[string]any{
						"did":       "did:plc:bot",
						"handle":    "bot.example.com",
						"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
					})
				case "/xrpc/app.bsky.actor.getProfile":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.profileStatus)
					writeRaw(w, tc.profileBody)
				case "/xrpc/com.atproto.repo.createRecord":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.createStatus)
					writeRaw(w, tc.createBody)
				}
			})

			_, err := client.Follow(t.Context(), tc.actor)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestUnfollow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		actor          string
		wantActorQuery string
		profileStatus  int
		profileBody    string
		deleteStatus   int
		deleteBody     string
		wantDelete     map[string]string
		wantOut        *atproto.UnfollowOutput
		wantErr        string
	}{
		{
			name:           "unfollow_success_with_at",
			actor:          " @alice.example.com ",
			wantActorQuery: "alice.example.com",
			profileStatus:  http.StatusOK,
			profileBody:    `{"did":"did:plc:alice","viewer":{"following":"at://did:plc:bot/app.bsky.graph.follow/rkey99"}}`,
			deleteStatus:   http.StatusOK,
			deleteBody:     `{}`,
			wantDelete: map[string]string{
				"repo":       "did:plc:bot",
				"collection": "app.bsky.graph.follow",
				"rkey":       "rkey99",
			},
			wantOut: &atproto.UnfollowOutput{
				Unfollowed: true,
				URI:        "at://did:plc:bot/app.bsky.graph.follow/rkey99",
				SubjectDID: "did:plc:alice",
			},
		},
		{
			name:           "not_following_idempotent",
			actor:          "did:plc:bob",
			wantActorQuery: "did:plc:bob",
			profileStatus:  http.StatusOK,
			profileBody:    `{"did":"did:plc:bob","viewer":{}}`,
			deleteStatus:   http.StatusInternalServerError,
			deleteBody:     `{"message":"should not delete"}`,
			wantOut: &atproto.UnfollowOutput{
				Unfollowed:   false,
				SubjectDID:   "did:plc:bob",
				NotFollowing: true,
			},
		},
		{
			name:    "empty_actor",
			actor:   "",
			wantErr: "actor is required",
		},
		{
			name:           "missing_did_in_profile",
			actor:          "alice.example.com",
			wantActorQuery: "alice.example.com",
			profileStatus:  http.StatusOK,
			profileBody:    `{"handle":"alice.example.com"}`,
			wantErr:        "missing did",
		},
		{
			name:           "upstream_get_profile_error",
			actor:          "alice.example.com",
			wantActorQuery: "alice.example.com",
			profileStatus:  http.StatusBadRequest,
			profileBody:    `{"error":"InvalidRequest","message":"Profile not found"}`,
			wantErr:        "Profile not found",
		},
		{
			name:           "invalid_following_aturi",
			actor:          "alice.example.com",
			wantActorQuery: "alice.example.com",
			profileStatus:  http.StatusOK,
			profileBody:    `{"did":"did:plc:alice","viewer":{"following":"https://bsky.app/profile/alice"}}`,
			wantErr:        "invalid at-uri",
		},
		{
			name:           "wrong_collection_in_following_uri",
			actor:          "alice.example.com",
			wantActorQuery: "alice.example.com",
			profileStatus:  http.StatusOK,
			profileBody:    `{"did":"did:plc:alice","viewer":{"following":"at://did:plc:bot/app.bsky.feed.post/r1"}}`,
			wantErr:        "cannot unfollow non-follow collection",
		},
		{
			name:           "upstream_delete_record_error",
			actor:          "alice.example.com",
			wantActorQuery: "alice.example.com",
			profileStatus:  http.StatusOK,
			profileBody:    `{"did":"did:plc:alice","viewer":{"following":"at://did:plc:bot/app.bsky.graph.follow/r1"}}`,
			deleteStatus:   http.StatusBadGateway,
			deleteBody:     `{"error":"Upstream","message":"delete failed"}`,
			wantErr:        "deleteRecord",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var gotDelete map[string]string
			_, client := newMockPDS(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/xrpc/com.atproto.server.createSession":
					writeJSON(w, http.StatusOK, map[string]any{
						"did":       "did:plc:bot",
						"handle":    "bot.example.com",
						"accessJwt": makeTestJWT(time.Now().Add(time.Hour)),
					})
				case "/xrpc/app.bsky.actor.getProfile":
					assert.Equal(t, tc.wantActorQuery, r.URL.Query().Get("actor"))
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.profileStatus)
					writeRaw(w, tc.profileBody)
				case "/xrpc/com.atproto.repo.deleteRecord":
					require.NoError(t, json.NewDecoder(r.Body).Decode(&gotDelete))
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.deleteStatus)
					writeRaw(w, tc.deleteBody)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			out, err := client.Unfollow(t.Context(), tc.actor)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantOut, out)
			assert.Equal(t, tc.wantDelete, gotDelete)
		})
	}
}
