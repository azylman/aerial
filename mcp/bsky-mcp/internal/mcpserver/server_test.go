package mcpserver_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
	"github.com/azylman/aerial/mcp/bsky-mcp/internal/mcpserver"
)

type stubClient struct {
	mu           sync.Mutex
	err          error
	blobData     []byte
	blobMime     string
	feedLimit    int
	searchLimit  int
	searchSort   string
	searchAuthor string
	dmInput      atproto.SendMessageInput
}

func (s *stubClient) CreatePost(_ context.Context, _ atproto.CreatePostInput) (*atproto.CreatePostOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &atproto.CreatePostOutput{URI: "at://did:plc:1/app.bsky.feed.post/1", CID: "cid1", URL: "https://bsky.app/profile/a/post/1"}, nil
}

func (s *stubClient) DeletePost(_ context.Context, _ string) error { return s.err }

func (s *stubClient) UploadBlob(_ context.Context, data []byte, mime string) (*atproto.BlobRef, error) {
	s.mu.Lock()
	s.blobData = append([]byte(nil), data...)
	s.blobMime = mime
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return &atproto.BlobRef{Type: "blob", MimeType: mime, Size: len(data)}, nil
}

func (s *stubClient) GetProfile(_ context.Context, _ string) (json.RawMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"handle":"a.example.com"}`), nil
}

func (s *stubClient) GetAuthorFeed(_ context.Context, _ string, limit int, _ string) (json.RawMessage, error) {
	s.mu.Lock()
	s.feedLimit = limit
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"feed":[]}`), nil
}

func (s *stubClient) GetPostThread(_ context.Context, _ string, _ int) (json.RawMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"thread":{}}`), nil
}

func (s *stubClient) SearchPosts(_ context.Context, _ string, limit int, sort, author string) (json.RawMessage, error) {
	s.mu.Lock()
	s.searchLimit = limit
	s.searchSort = sort
	s.searchAuthor = author
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"posts":[]}`), nil
}

func (s *stubClient) ListNotifications(_ context.Context, _ int, _ string) (*atproto.NotificationsResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &atproto.NotificationsResponse{Cursor: "c1"}, nil
}

func (s *stubClient) ListConvos(_ context.Context, _ int, _ string) (json.RawMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"convos":[]}`), nil
}

func (s *stubClient) GetMessages(_ context.Context, _ string, _ int, _ string) (json.RawMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"messages":[]}`), nil
}

func (s *stubClient) SendMessage(_ context.Context, in atproto.SendMessageInput) (json.RawMessage, error) {
	s.mu.Lock()
	s.dmInput = in
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"id":"m1"}`), nil
}

func (s *stubClient) AcceptConvo(_ context.Context, _ string) (json.RawMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	return json.RawMessage(`{"rev":"r1"}`), nil
}

func connectTestMCP(t *testing.T, client mcpserver.BlueskyClient) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(mcpserver.NewAccountHandler("test", client))
	t.Cleanup(srv.Close)

	mc := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	sess, err := mc.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   srv.URL,
		HTTPClient: srv.Client(),
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func TestAccountHandler_ListsAll12Tools(t *testing.T) {
	t.Parallel()

	sess := connectTestMCP(t, &stubClient{})
	res, err := sess.ListTools(t.Context(), &mcp.ListToolsParams{})
	require.NoError(t, err)

	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		require.NotNil(t, tool.Annotations, "tool %s missing annotations", tool.Name)
		require.NotNil(t, tool.Annotations.DestructiveHint)
		require.NotNil(t, tool.Annotations.OpenWorldHint)
	}

	assert.ElementsMatch(t, []string{
		"bsky_create_post",
		"bsky_delete_post",
		"bsky_upload_blob",
		"bsky_send_dm",
		"bsky_accept_convo",
		"bsky_get_profile",
		"bsky_get_author_feed",
		"bsky_get_post_thread",
		"bsky_search_posts",
		"bsky_list_notifications",
		"bsky_list_convos",
		"bsky_get_messages",
	}, names)
}

func TestAccountHandler_AllToolsSuccess(t *testing.T) {
	t.Parallel()

	stub := &stubClient{}
	sess := connectTestMCP(t, stub)
	b64 := base64.StdEncoding.EncodeToString([]byte("abc"))

	calls := []struct {
		name string
		args map[string]any
	}{
		{"bsky_create_post", map[string]any{"text": "hello"}},
		{"bsky_delete_post", map[string]any{"uri": "at://did:plc:1/app.bsky.feed.post/1"}},
		{"bsky_upload_blob", map[string]any{"data_base64": b64, "mime_type": "image/png"}},
		{"bsky_send_dm", map[string]any{"text": "yo", "convo_id": "c1", "recipient_did": "did:plc:peer"}},
		{"bsky_accept_convo", map[string]any{"convo_id": "c1"}},
		{"bsky_get_profile", map[string]any{}},
		{"bsky_get_author_feed", map[string]any{"limit": 500}},
		{"bsky_get_post_thread", map[string]any{"uri": "at://did:plc:1/app.bsky.feed.post/1"}},
		{"bsky_search_posts", map[string]any{"query": "go", "sort": "latest", "author": "alice.example.com"}},
		{"bsky_list_notifications", map[string]any{}},
		{"bsky_list_convos", map[string]any{}},
		{"bsky_get_messages", map[string]any{"convo_id": "c1"}},
	}

	for _, tc := range calls {
		res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      tc.name,
			Arguments: tc.args,
		})
		require.NoError(t, err, "tool %s", tc.name)
		assert.False(t, res.IsError, "tool %s", tc.name)
		require.NotEmpty(t, res.Content, "tool %s", tc.name)
	}

	assert.Equal(t, []byte("abc"), stub.blobData)
	assert.Equal(t, "image/png", stub.blobMime)
	assert.Equal(t, 100, stub.feedLimit)
	assert.Equal(t, 25, stub.searchLimit)
	assert.Equal(t, "latest", stub.searchSort)
	assert.Equal(t, "alice.example.com", stub.searchAuthor)
	assert.Equal(t, atproto.SendMessageInput{Text: "yo", ConvoID: "c1", RecipientDID: "did:plc:peer"}, stub.dmInput)
}

func TestAccountHandler_AllToolsInBandError(t *testing.T) {
	t.Parallel()

	sess := connectTestMCP(t, &stubClient{err: errors.New("upstream boom")})
	b64 := base64.StdEncoding.EncodeToString([]byte("abc"))

	calls := []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{"bsky_create_post", map[string]any{"text": "hello"}, "bsky_create_post failed: upstream boom"},
		{"bsky_delete_post", map[string]any{"uri": "at://did:plc:1/app.bsky.feed.post/1"}, "bsky_delete_post failed: upstream boom"},
		{"bsky_upload_blob", map[string]any{"data_base64": "!!!not-base64!!!", "mime_type": "image/png"}, "invalid data_base64"},
		{"bsky_upload_blob", map[string]any{"data_base64": b64, "mime_type": "image/png"}, "bsky_upload_blob failed: upstream boom"},
		{"bsky_send_dm", map[string]any{"text": "yo", "convo_id": "c1"}, "bsky_send_dm failed: upstream boom"},
		{"bsky_accept_convo", map[string]any{"convo_id": "c1"}, "bsky_accept_convo failed: upstream boom"},
		{"bsky_get_profile", map[string]any{}, "bsky_get_profile failed: upstream boom"},
		{"bsky_get_author_feed", map[string]any{}, "bsky_get_author_feed failed: upstream boom"},
		{"bsky_get_post_thread", map[string]any{"uri": "at://did:plc:1/app.bsky.feed.post/1"}, "bsky_get_post_thread failed: upstream boom"},
		{"bsky_search_posts", map[string]any{"query": "go"}, "bsky_search_posts failed: upstream boom"},
		{"bsky_list_notifications", map[string]any{}, "bsky_list_notifications failed: upstream boom"},
		{"bsky_list_convos", map[string]any{}, "bsky_list_convos failed: upstream boom"},
		{"bsky_get_messages", map[string]any{"convo_id": "c1"}, "bsky_get_messages failed: upstream boom"},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      tc.name,
				Arguments: tc.args,
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			require.NotEmpty(t, res.Content)
			tcText, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok)
			assert.Contains(t, tcText.Text, tc.wantErr)
		})
	}
}
