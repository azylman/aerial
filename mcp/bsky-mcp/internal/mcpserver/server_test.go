package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
	"github.com/azylman/aerial/mcp/bsky-mcp/internal/mcpserver"
)

type stubClient struct {
	mu            sync.Mutex
	err           error
	blobData      []byte
	blobMime      string
	feedLimit     int
	searchLimit   int
	searchSort    string
	searchAuthor  string
	dmInput       atproto.SendMessageInput
	followActor   string
	unfollowActor string
}

func (s *stubClient) CreatePost(_ context.Context, _ atproto.CreatePostInput) (*atproto.CreatePostOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &atproto.CreatePostOutput{URI: "at://did:plc:1/app.bsky.feed.post/1", CID: "cid1", URL: "https://bsky.app/profile/a/post/1"}, nil
}

func (s *stubClient) DeletePost(_ context.Context, _ string) error { return s.err }

func (s *stubClient) Follow(_ context.Context, actor string) (*atproto.FollowOutput, error) {
	s.mu.Lock()
	s.followActor = actor
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return &atproto.FollowOutput{
		URI:        "at://did:plc:1/app.bsky.graph.follow/f1",
		CID:        "cid-f1",
		SubjectDID: "did:plc:target",
	}, nil
}

func (s *stubClient) Unfollow(_ context.Context, actor string) (*atproto.UnfollowOutput, error) {
	s.mu.Lock()
	s.unfollowActor = actor
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return &atproto.UnfollowOutput{
		Unfollowed: true,
		URI:        "at://did:plc:1/app.bsky.graph.follow/f1",
		SubjectDID: "did:plc:target",
	}, nil
}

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

func TestAccountHandler_ListsAll14Tools(t *testing.T) {
	t.Parallel()

	sess := connectTestMCP(t, &stubClient{})
	res, err := sess.ListTools(t.Context(), &mcp.ListToolsParams{})
	require.NoError(t, err)

	names := make([]string, 0, len(res.Tools))
	byName := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		byName[tool.Name] = tool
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
		"bsky_follow",
		"bsky_unfollow",
		"bsky_get_profile",
		"bsky_get_author_feed",
		"bsky_get_post_thread",
		"bsky_search_posts",
		"bsky_list_notifications",
		"bsky_list_convos",
		"bsky_get_messages",
	}, names)

	assert.False(t, byName["bsky_follow"].Annotations.ReadOnlyHint)
	assert.False(t, *byName["bsky_follow"].Annotations.DestructiveHint)
	assert.True(t, byName["bsky_follow"].Annotations.IdempotentHint)

	assert.False(t, byName["bsky_unfollow"].Annotations.ReadOnlyHint)
	assert.True(t, *byName["bsky_unfollow"].Annotations.DestructiveHint)
	assert.True(t, byName["bsky_unfollow"].Annotations.IdempotentHint)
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
		{"bsky_follow", map[string]any{"actor": "alice.example.com"}},
		{"bsky_unfollow", map[string]any{"actor": "bob.example.com"}},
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
		if tc.name == "bsky_upload_blob" {
			tcText, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok)
			var out mcpserver.UploadBlobOutput
			require.NoError(t, json.Unmarshal([]byte(tcText.Text), &out))
			require.NotNil(t, out.Image)
			assert.Nil(t, out.AspectRatio)
		}
	}

	assert.Equal(t, []byte("abc"), stub.blobData)
	assert.Equal(t, "image/png", stub.blobMime)
	assert.Equal(t, 100, stub.feedLimit)
	assert.Equal(t, 25, stub.searchLimit)
	assert.Equal(t, "latest", stub.searchSort)
	assert.Equal(t, "alice.example.com", stub.searchAuthor)
	assert.Equal(t, atproto.SendMessageInput{Text: "yo", ConvoID: "c1", RecipientDID: "did:plc:peer"}, stub.dmInput)
	assert.Equal(t, "alice.example.com", stub.followActor)
	assert.Equal(t, "bob.example.com", stub.unfollowActor)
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
		{"bsky_follow", map[string]any{"actor": "alice.example.com"}, "bsky_follow failed: upstream boom"},
		{"bsky_unfollow", map[string]any{"actor": "bob.example.com"}, "bsky_unfollow failed: upstream boom"},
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

func connectTestMCPWithFetcher(t *testing.T, client mcpserver.BlueskyClient, fetcher mcpserver.ImageFetcher) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(mcpserver.NewAccountHandlerWithFetcher("test", client, fetcher))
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

func TestValidatePublicIP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		addr    netip.Addr
		wantErr bool
	}{
		{name: "public_ipv4", addr: netip.AddrFrom4([4]byte{1, 1, 1, 1}), wantErr: false},
		{name: "public_ipv6", addr: netip.MustParseAddr("2606:4700:4700::1111"), wantErr: false},
		{name: "loopback_v4", addr: netip.AddrFrom4([4]byte{127, 0, 0, 1}), wantErr: true},
		{name: "loopback_v6", addr: netip.MustParseAddr("::1"), wantErr: true},
		{name: "mapped_loopback", addr: netip.AddrFrom16([16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 127, 0, 0, 1}), wantErr: true},
		{name: "private_10", addr: netip.AddrFrom4([4]byte{10, 0, 0, 1}), wantErr: true},
		{name: "private_172", addr: netip.AddrFrom4([4]byte{172, 16, 0, 1}), wantErr: true},
		{name: "private_192", addr: netip.AddrFrom4([4]byte{192, 168, 1, 1}), wantErr: true},
		{name: "link_local_v4", addr: netip.AddrFrom4([4]byte{169, 254, 169, 254}), wantErr: true},
		{name: "link_local_v6", addr: netip.MustParseAddr("fe80::1"), wantErr: true},
		{name: "link_local_multicast_v4", addr: netip.AddrFrom4([4]byte{224, 0, 0, 1}), wantErr: true},
		{name: "link_local_multicast_v6", addr: netip.MustParseAddr("ff02::1"), wantErr: true},
		{name: "unspecified_v4", addr: netip.AddrFrom4([4]byte{0, 0, 0, 0}), wantErr: true},
		{name: "unspecified_v6", addr: netip.MustParseAddr("::"), wantErr: true},
		{name: "multicast_v4", addr: netip.AddrFrom4([4]byte{224, 0, 1, 1}), wantErr: true},
		{name: "cgnat_start", addr: netip.AddrFrom4([4]byte{100, 64, 0, 1}), wantErr: true},
		{name: "cgnat_end", addr: netip.AddrFrom4([4]byte{100, 127, 255, 254}), wantErr: true},
		{name: "ula_fc00", addr: netip.MustParseAddr("fc00::1"), wantErr: true},
		{name: "ula_fd00", addr: netip.MustParseAddr("fd12:3456::1"), wantErr: true},
		{name: "invalid_zero_addr", addr: netip.Addr{}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := mcpserver.ValidatePublicIP(tc.addr)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestUploadBlob_ValidationErrors(t *testing.T) {
	t.Parallel()

	sess := connectTestMCPWithFetcher(t, &stubClient{}, nil)
	b64 := base64.StdEncoding.EncodeToString([]byte("abc"))

	tests := []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{
			name:    "neither_set",
			args:    map[string]any{"mime_type": "image/png"},
			wantErr: "requires exactly one of data_base64 or image_url",
		},
		{
			name:    "both_set",
			args:    map[string]any{"data_base64": b64, "image_url": "https://example.com/a.png"},
			wantErr: "requires exactly one of data_base64 or image_url",
		},
		{
			name:    "http_scheme_rejected",
			args:    map[string]any{"image_url": "http://example.com/a.png"},
			wantErr: "must use https scheme",
		},
		{
			name:    "file_scheme_rejected",
			args:    map[string]any{"image_url": "file:///etc/passwd"},
			wantErr: "must use https scheme",
		},
		{
			name:    "empty_host_rejected",
			args:    map[string]any{"image_url": "https:///a.png"},
			wantErr: "must include a host",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "bsky_upload_blob",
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

func TestUploadBlob_ImageURL_Success(t *testing.T) {
	t.Parallel()

	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")
	var gotUA string
	var uaMu sync.Mutex

	imgSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uaMu.Lock()
		gotUA = r.Header.Get("User-Agent")
		uaMu.Unlock()

		switch r.URL.Path {
		case "/header.png":
			w.Header().Set("Content-Type", "image/png; charset=binary")
			_, _ = w.Write(pngBytes)
		case "/override.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(pngBytes)
		case "/sniff":
			w.Header()["Content-Type"] = nil
			_, _ = w.Write(pngBytes)
		case "/r1":
			http.Redirect(w, r, "/r2", http.StatusFound)
		case "/r2":
			http.Redirect(w, r, "/r3", http.StatusFound)
		case "/r3":
			http.Redirect(w, r, "/header.png", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(imgSrv.Close)

	tlsTr, ok := imgSrv.Client().Transport.(*http.Transport)
	require.True(t, ok)
	fetcher := mcpserver.NewImageFetcher(tlsTr, nil)

	tests := []struct {
		name     string
		path     string
		mimeArg  string
		wantMIME string
	}{
		{name: "from_header", path: "/header.png", wantMIME: "image/png"},
		{name: "from_override", path: "/override.bin", mimeArg: "image/webp", wantMIME: "image/webp"},
		{name: "from_sniff", path: "/sniff", wantMIME: "image/png"},
		{name: "three_redirects", path: "/r1", wantMIME: "image/png"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stub := &stubClient{}
			sess := connectTestMCPWithFetcher(t, stub, fetcher)

			args := map[string]any{"image_url": imgSrv.URL + tc.path}
			if tc.mimeArg != "" {
				args["mime_type"] = tc.mimeArg
			}
			res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "bsky_upload_blob",
				Arguments: args,
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)
			assert.Equal(t, pngBytes, stub.blobData)
			assert.Equal(t, tc.wantMIME, stub.blobMime)
			require.NotEmpty(t, res.Content)
			tcText, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok)
			var rawOut map[string]any
			require.NoError(t, json.Unmarshal([]byte(tcText.Text), &rawOut))
			assert.Contains(t, rawOut, "image")
			assert.NotContains(t, rawOut, "aspectRatio")
		})
	}

	t.Cleanup(func() {
		uaMu.Lock()
		defer uaMu.Unlock()
		assert.Equal(t, "bsky-mcp/1.0", gotUA)
	})
}

func TestUploadBlob_DetectAspectRatio(t *testing.T) {
	t.Parallel()

	encodePNG := func(w, h int) []byte {
		var buf bytes.Buffer
		require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))))
		return buf.Bytes()
	}
	encodeJPEG := func(w, h int) []byte {
		var buf bytes.Buffer
		require.NoError(t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil))
		return buf.Bytes()
	}
	encodeGIF := func(w, h int) []byte {
		var buf bytes.Buffer
		pal := color.Palette{color.Black, color.White}
		require.NoError(t, gif.Encode(&buf, image.NewPaletted(image.Rect(0, 0, w, h), pal), nil))
		return buf.Bytes()
	}

	tests := []struct {
		name     string
		data     []byte
		mimeType string
		wantAR   *atproto.AspectRatio
	}{
		{
			name:     "png_landscape",
			data:     encodePNG(120, 80),
			mimeType: "image/png",
			wantAR:   &atproto.AspectRatio{Width: 120, Height: 80},
		},
		{
			name:     "jpeg_portrait",
			data:     encodeJPEG(64, 96),
			mimeType: "image/jpeg",
			wantAR:   &atproto.AspectRatio{Width: 64, Height: 96},
		},
		{
			name:     "gif_wide",
			data:     encodeGIF(32, 16),
			mimeType: "image/gif",
			wantAR:   &atproto.AspectRatio{Width: 32, Height: 16},
		},
		{
			name:     "webp_unrecognized_omitted",
			data:     []byte("RIFF\x00\x00\x00\x00WEBPVP8 "),
			mimeType: "image/webp",
			wantAR:   nil,
		},
		{
			name:     "corrupt_bytes_omitted",
			data:     []byte("not-an-image"),
			mimeType: "image/png",
			wantAR:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stub := &stubClient{}
			sess := connectTestMCP(t, stub)

			res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "bsky_upload_blob",
				Arguments: map[string]any{
					"data_base64": base64.StdEncoding.EncodeToString(tc.data),
					"mime_type":   tc.mimeType,
				},
			})
			require.NoError(t, err)
			require.False(t, res.IsError)
			require.NotEmpty(t, res.Content)

			tcText, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok)

			var out mcpserver.UploadBlobOutput
			require.NoError(t, json.Unmarshal([]byte(tcText.Text), &out))
			require.NotNil(t, out.Image)
			assert.Equal(t, tc.mimeType, out.Image.MimeType)
			assert.Equal(t, len(tc.data), out.Image.Size)
			assert.Equal(t, tc.wantAR, out.AspectRatio)

			var raw map[string]any
			require.NoError(t, json.Unmarshal([]byte(tcText.Text), &raw))
			if tc.wantAR == nil {
				assert.NotContains(t, raw, "aspectRatio")
			} else {
				assert.Contains(t, raw, "aspectRatio")
			}
		})
	}
}

func TestUploadBlob_ImageURL_SSRFAndErrors(t *testing.T) {
	t.Parallel()

	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")
	oversized := bytes.Repeat([]byte("a"), 1_000_001)

	imgSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/not-found":
			http.Error(w, "nope", http.StatusNotFound)
		case "/empty":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
		case "/too-big":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(oversized)
		case "/html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>hi</html>"))
		case "/to-http":
			http.Redirect(w, r, "http://example.com/a.png", http.StatusFound)
		case "/r1":
			http.Redirect(w, r, "/r2", http.StatusFound)
		case "/r2":
			http.Redirect(w, r, "/r3", http.StatusFound)
		case "/r3":
			http.Redirect(w, r, "/r4", http.StatusFound)
		case "/r4":
			http.Redirect(w, r, "/ok.png", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(imgSrv.Close)

	tlsTr, ok := imgSrv.Client().Transport.(*http.Transport)
	require.True(t, ok)

	t.Run("ssrf_blocks_loopback", func(t *testing.T) {
		t.Parallel()
		ssrfFetcher := mcpserver.NewImageFetcher(tlsTr, mcpserver.ValidatePublicIP)
		sess := connectTestMCPWithFetcher(t, &stubClient{}, ssrfFetcher)

		res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "bsky_upload_blob",
			Arguments: map[string]any{"image_url": imgSrv.URL + "/ok.png"},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		tcText, ok := res.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		assert.Contains(t, tcText.Text, "blocked non-public IP address")
	})

	fetcher := mcpserver.NewImageFetcher(tlsTr, nil)
	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{name: "non_200_status", path: "/not-found", wantErr: "returned HTTP 404"},
		{name: "empty_body", path: "/empty", wantErr: "empty response body"},
		{name: "oversized_body", path: "/too-big", wantErr: "exceeds maximum size"},
		{name: "non_image_mime", path: "/html", wantErr: "image/* MIME type"},
		{name: "redirect_to_http", path: "/to-http", wantErr: "must use https scheme"},
		{name: "too_many_redirects", path: "/r1", wantErr: "exceeded maximum redirects"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sess := connectTestMCPWithFetcher(t, &stubClient{}, fetcher)
			res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "bsky_upload_blob",
				Arguments: map[string]any{"image_url": imgSrv.URL + tc.path},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			tcText, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok)
			assert.Contains(t, tcText.Text, tc.wantErr)
		})
	}
}
