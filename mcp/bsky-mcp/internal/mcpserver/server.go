package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	// Register stdlib image decoders for image.DecodeConfig dimension detection.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/oops"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
)

const (
	errDomain         = "bsky-mcp.mcpserver"
	defaultListLimit  = 25
	maxListLimit      = 100
	maxImageBytes     = 1_000_000
	maxImageRedirects = 3
	imageFetchTimeout = 15 * time.Second
	imageUserAgent    = "bsky-mcp/1.0"
)

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	ulaPrefix   = netip.MustParsePrefix("fc00::/7")
)

// BlueskyClient defines the ATProto operations exposed by the MCP server.
type BlueskyClient interface {
	CreatePost(ctx context.Context, in atproto.CreatePostInput) (*atproto.CreatePostOutput, error)
	DeletePost(ctx context.Context, rawURI string) error
	Follow(ctx context.Context, actor string) (*atproto.FollowOutput, error)
	Unfollow(ctx context.Context, actor string) (*atproto.UnfollowOutput, error)
	UploadBlob(ctx context.Context, data []byte, mimeType string) (*atproto.BlobRef, error)
	GetProfile(ctx context.Context, actor string) (json.RawMessage, error)
	GetAuthorFeed(ctx context.Context, actor string, limit int, cursor string) (json.RawMessage, error)
	GetPostThread(ctx context.Context, rawURI string, depth int) (json.RawMessage, error)
	SearchPosts(ctx context.Context, query string, limit int, sort, author string) (json.RawMessage, error)
	ListNotifications(ctx context.Context, limit int, cursor string) (*atproto.NotificationsResponse, error)
	ListConvos(ctx context.Context, limit int, cursor string) (json.RawMessage, error)
	GetMessages(ctx context.Context, convoID string, limit int, cursor string) (json.RawMessage, error)
	SendMessage(ctx context.Context, in atproto.SendMessageInput) (json.RawMessage, error)
	AcceptConvo(ctx context.Context, convoID string) (json.RawMessage, error)
}

func readOnlyAnnotations() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: new(false),
		IdempotentHint:  true,
		OpenWorldHint:   new(true),
	}
}

func writeAnnotations(destructive, idempotent bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    false,
		DestructiveHint: new(destructive),
		IdempotentHint:  idempotent,
		OpenWorldHint:   new(true),
	}
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultListLimit
	}
	if limit > maxListLimit {
		return maxListLimit
	}
	return limit
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func jsonResult(v any) *mcp.CallToolResult {
	data, err := json.Marshal(v)
	if err != nil {
		return errResult(fmt.Sprintf("failed to encode response: %v", err))
	}
	return textResult(string(data))
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}

// CreatePostArgs are the arguments for bsky_create_post.
type CreatePostArgs struct {
	Text       string              `json:"text"                   jsonschema:"Post text (max 300 characters; URLs, @mentions, and #tags are auto-faceted)."`
	ReplyToURI string              `json:"reply_to_uri,omitempty" jsonschema:"Optional AT-URI or bsky.app post URL to reply to."`
	QuoteURI   string              `json:"quote_uri,omitempty"    jsonschema:"Optional AT-URI or bsky.app post URL to quote."`
	Images     []atproto.PostImage `json:"images,omitempty"       jsonschema:"Optional uploaded image attachments (max 4). Each item accepts alt, image (BlobRef), and optional aspectRatio ({width, height}) returned by bsky_upload_blob."`
	Langs      []string            `json:"langs,omitempty"        jsonschema:"Optional BCP-47 language codes (e.g. ['en'])."`
}

// UploadBlobOutput is returned by bsky_upload_blob.
type UploadBlobOutput struct {
	Image       *atproto.BlobRef     `json:"image"`
	AspectRatio *atproto.AspectRatio `json:"aspectRatio,omitempty"`
}

func detectAspectRatio(data []byte) *atproto.AspectRatio {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	w, h := cfg.Width, cfg.Height
	if format == "jpeg" {
		if orient := jpegEXIFOrientation(data); orient >= 5 && orient <= 8 {
			w, h = h, w
		}
	}
	return &atproto.AspectRatio{
		Width:  w,
		Height: h,
	}
}

func jpegEXIFOrientation(data []byte) int {
	for pos := 2; pos+4 <= len(data) && data[pos] == 0xFF; {
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos+2 >= len(data) {
			return 0
		}
		marker := data[pos]
		pos++
		if marker == 0xD9 || marker == 0xDA || marker == 0x00 {
			return 0
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			return 0
		}
		if marker == 0xE1 && segLen >= 8 && bytes.HasPrefix(data[pos+2:pos+segLen], []byte("Exif\x00\x00")) {
			return parseTIFFOrientation(data[pos+8 : pos+segLen])
		}
		pos += segLen
	}
	return 0
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder = binary.BigEndian
	if tiff[0] == 'I' && tiff[1] == 'I' {
		order = binary.LittleEndian
	} else if tiff[0] != 'M' || tiff[1] != 'M' {
		return 0
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0
	}
	ifdOff := int(order.Uint32(tiff[4:8]))
	if ifdOff < 8 || ifdOff+2 > len(tiff) {
		return 0
	}
	numEntries := int(order.Uint16(tiff[ifdOff : ifdOff+2]))
	for i := range numEntries {
		entryOff := ifdOff + 2 + i*12
		if entryOff+12 > len(tiff) {
			return 0
		}
		if order.Uint16(tiff[entryOff:entryOff+2]) == 0x0112 {
			if order.Uint16(tiff[entryOff+2:entryOff+4]) == 3 && order.Uint32(tiff[entryOff+4:entryOff+8]) == 1 {
				return int(order.Uint16(tiff[entryOff+8 : entryOff+10]))
			}
			return 0
		}
	}
	return 0
}

// DeletePostArgs are the arguments for bsky_delete_post.
type DeletePostArgs struct {
	URI string `json:"uri" jsonschema:"AT-URI or bsky.app post URL of the post to permanently delete."`
}

// FollowArgs are the arguments for bsky_follow.
type FollowArgs struct {
	Actor string `json:"actor" jsonschema:"Handle (with or without leading @) or DID of the Bluesky account to follow."`
}

// UnfollowArgs are the arguments for bsky_unfollow.
type UnfollowArgs struct {
	Actor string `json:"actor" jsonschema:"Handle (with or without leading @) or DID of the Bluesky account to unfollow."`
}

// UploadBlobArgs are the arguments for bsky_upload_blob.
type UploadBlobArgs struct {
	DataBase64 string `json:"data_base64,omitempty" jsonschema:"Base64-encoded binary payload (max 1,000,000 decoded bytes). Supply either data_base64 or image_url, not both."`
	ImageURL   string `json:"image_url,omitempty"   jsonschema:"HTTPS URL of an image to fetch server-side and upload (max 1,000,000 bytes). Supply either image_url or data_base64, not both."`
	MimeType   string `json:"mime_type,omitempty"   jsonschema:"MIME type of the payload (e.g. image/png, image/jpeg). Required for data_base64; optional override for image_url."`
}

// SendDMArgs are the arguments for bsky_send_dm.
type SendDMArgs struct {
	Text            string `json:"text"                       jsonschema:"Direct message text to send."`
	ConvoID         string `json:"convo_id,omitempty"         jsonschema:"Existing conversation ID (omit to resolve via recipient_handle or recipient_did)."`
	RecipientHandle string `json:"recipient_handle,omitempty" jsonschema:"Recipient Bluesky handle when convo_id is omitted."`
	RecipientDID    string `json:"recipient_did,omitempty"    jsonschema:"Recipient DID when convo_id is omitted."`
}

// AcceptConvoArgs are the arguments for bsky_accept_convo.
type AcceptConvoArgs struct {
	ConvoID string `json:"convo_id" jsonschema:"Pending conversation ID to accept."`
}

// GetProfileArgs are the arguments for bsky_get_profile.
type GetProfileArgs struct {
	Actor string `json:"actor,omitempty" jsonschema:"Handle or DID to inspect; defaults to the bound account."`
}

// GetAuthorFeedArgs are the arguments for bsky_get_author_feed.
type GetAuthorFeedArgs struct {
	Actor  string `json:"actor,omitempty"  jsonschema:"Handle or DID whose feed to fetch; defaults to the bound account."`
	Limit  int    `json:"limit,omitempty"  jsonschema:"Maximum items to return (default 25, max 100)."`
	Cursor string `json:"cursor,omitempty" jsonschema:"Pagination cursor from a previous response."`
}

// GetPostThreadArgs are the arguments for bsky_get_post_thread.
type GetPostThreadArgs struct {
	URI   string `json:"uri"             jsonschema:"AT-URI or bsky.app post URL to fetch."`
	Depth int    `json:"depth,omitempty" jsonschema:"Optional reply depth to fetch."`
}

// SearchPostsArgs are the arguments for bsky_search_posts.
type SearchPostsArgs struct {
	Query  string `json:"query"            jsonschema:"Search query string."`
	Limit  int    `json:"limit,omitempty"  jsonschema:"Maximum results to return (default 25, max 100)."`
	Sort   string `json:"sort,omitempty"   jsonschema:"Sort order: top or latest."`
	Author string `json:"author,omitempty" jsonschema:"Optional handle or DID filter."`
}

// ListNotificationsArgs are the arguments for bsky_list_notifications.
type ListNotificationsArgs struct {
	Limit  int    `json:"limit,omitempty"  jsonschema:"Maximum notifications to return (default 25, max 100)."`
	Cursor string `json:"cursor,omitempty" jsonschema:"Pagination cursor from a previous response."`
}

// ListConvosArgs are the arguments for bsky_list_convos.
type ListConvosArgs struct {
	Limit  int    `json:"limit,omitempty"  jsonschema:"Maximum conversations to return (default 25, max 100)."`
	Cursor string `json:"cursor,omitempty" jsonschema:"Pagination cursor from a previous response."`
}

// GetMessagesArgs are the arguments for bsky_get_messages.
type GetMessagesArgs struct {
	ConvoID string `json:"convo_id"         jsonschema:"Conversation ID whose messages to fetch."`
	Limit   int    `json:"limit,omitempty"  jsonschema:"Maximum messages to return (default 25, max 100)."`
	Cursor  string `json:"cursor,omitempty" jsonschema:"Pagination cursor from a previous response."`
}

// ImageFetcher downloads an image from a remote HTTPS URL and returns its bytes and MIME type.
type ImageFetcher func(ctx context.Context, rawURL, mimeOverride string) ([]byte, string, error)

// ValidatePublicIP rejects any IP that is not a global unicast public address
// (blocking loopback, private, link-local unicast/multicast, unspecified,
// multicast, CGNAT 100.64.0.0/10, and IPv6 ULA fc00::/7).
func ValidatePublicIP(addr netip.Addr) error {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return oops.In(errDomain).New("invalid IP address")
	}
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsUnspecified() ||
		addr.IsMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		!addr.IsGlobalUnicast() ||
		cgnatPrefix.Contains(addr) ||
		ulaPrefix.Contains(addr) {
		return oops.In(errDomain).With("ip", addr.String()).Errorf("blocked non-public IP address: %s", addr.String())
	}
	return nil
}

func validateImageURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "invalid image_url")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, oops.In(errDomain).With("scheme", u.Scheme).Errorf("image_url must use https scheme, got %q", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, oops.In(errDomain).New("image_url must include a host")
	}
	return u, nil
}

func safeDialControl(validateIP func(netip.Addr) error) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "invalid dial address %q", address)
		}
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "invalid resolved IP %q", host)
		}
		return validateIP(addr)
	}
}

func resolveImageMIME(mimeOverride, headerCT string, data []byte) (string, error) {
	candidate := strings.TrimSpace(mimeOverride)
	if candidate == "" {
		candidate = strings.TrimSpace(headerCT)
	}
	if candidate != "" {
		if mediaType, _, err := mime.ParseMediaType(candidate); err == nil && mediaType != "" {
			candidate = mediaType
		}
	}
	if candidate == "" {
		detected := http.DetectContentType(data)
		if mediaType, _, err := mime.ParseMediaType(detected); err == nil && mediaType != "" {
			candidate = mediaType
		} else {
			candidate = detected
		}
	}
	if !strings.HasPrefix(strings.ToLower(candidate), "image/") {
		return "", oops.In(errDomain).With("mime_type", candidate).Errorf("image_url must resolve to an image/* MIME type, got %q", candidate)
	}
	return candidate, nil
}

// NewImageFetcher builds an SSRF-safe HTTPS image fetcher using an optional base transport and IP validator.
func NewImageFetcher(baseTransport *http.Transport, validateIP func(netip.Addr) error) ImageFetcher {
	var tr *http.Transport
	if baseTransport != nil {
		tr = baseTransport.Clone()
	} else {
		tr = &http.Transport{}
	}
	if validateIP != nil {
		tr.DialContext = (&net.Dialer{
			Timeout:   imageFetchTimeout,
			KeepAlive: 30 * time.Second,
			Control:   safeDialControl(validateIP),
		}).DialContext
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   imageFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxImageRedirects {
				return oops.In(errDomain).Errorf("image_url exceeded maximum redirects (%d)", maxImageRedirects)
			}
			if _, err := validateImageURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}

	return func(ctx context.Context, rawURL, mimeOverride string) ([]byte, string, error) {
		u, err := validateImageURL(rawURL)
		if err != nil {
			return nil, "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
		if err != nil {
			return nil, "", oops.In(errDomain).Wrapf(err, "failed to build image_url request")
		}
		req.Header.Set("User-Agent", imageUserAgent)

		resp, err := client.Do(req)
		if err != nil {
			return nil, "", oops.In(errDomain).Wrapf(err, "failed to fetch image_url")
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			return nil, "", oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("image_url returned HTTP %d", resp.StatusCode)
		}

		data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
		if err != nil {
			return nil, "", oops.In(errDomain).Wrapf(err, "failed to read image_url response body")
		}
		if len(data) == 0 {
			return nil, "", oops.In(errDomain).New("image_url returned empty response body")
		}
		if len(data) > maxImageBytes {
			return nil, "", oops.In(errDomain).With("max_bytes", maxImageBytes).Errorf("image_url response exceeds maximum size of %d bytes", maxImageBytes)
		}

		resolvedMIME, err := resolveImageMIME(mimeOverride, resp.Header.Get("Content-Type"), data)
		if err != nil {
			return nil, "", err
		}
		return data, resolvedMIME, nil
	}
}

func defaultImageFetcher() ImageFetcher {
	return NewImageFetcher(nil, ValidatePublicIP)
}

// NewAccountHandler builds a stateless Streamable HTTP MCP handler bound to one Bluesky account.
func NewAccountHandler(alias string, client BlueskyClient) http.Handler {
	return NewAccountHandlerWithFetcher(alias, client, defaultImageFetcher())
}

// NewAccountHandlerWithFetcher builds an account handler with a custom image fetcher.
func NewAccountHandlerWithFetcher(alias string, client BlueskyClient, fetcher ImageFetcher) http.Handler {
	if fetcher == nil {
		fetcher = defaultImageFetcher()
	}
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "bsky-mcp-" + alias,
		Version: "1.0.0",
	}, nil)

	registerWriteTools(srv, client, fetcher)
	registerReadTools(srv, client)

	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
}

func registerWriteTools(srv *mcp.Server, client BlueskyClient, fetchImage ImageFetcher) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_create_post",
		Description: "Publish a Bluesky post (or reply/quote/image post) from this bound account. Use bsky_upload_blob first when attaching images.",
		Annotations: writeAnnotations(false, false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args CreatePostArgs) (*mcp.CallToolResult, any, error) {
		out, err := client.CreatePost(ctx, atproto.CreatePostInput{
			Text:       args.Text,
			ReplyToURI: args.ReplyToURI,
			QuoteURI:   args.QuoteURI,
			Images:     args.Images,
			Langs:      args.Langs,
		})
		if err != nil {
			return errResult(fmt.Sprintf("bsky_create_post failed: %v", err)), nil, nil
		}
		return jsonResult(out), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_delete_post",
		Description: "Permanently delete a Bluesky post owned by this bound account.",
		Annotations: writeAnnotations(true, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args DeletePostArgs) (*mcp.CallToolResult, any, error) {
		if err := client.DeletePost(ctx, args.URI); err != nil {
			return errResult(fmt.Sprintf("bsky_delete_post failed: %v", err)), nil, nil
		}
		return jsonResult(map[string]any{"deleted": true, "uri": args.URI}), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_upload_blob",
		Description: "Upload an image or media blob (max 1,000,000 bytes) from either data_base64 or an HTTPS image_url to attach in bsky_create_post. Returns {\"image\": BlobRef, \"aspectRatio\": {\"width\": int, \"height\": int}} (aspectRatio omitted if dimensions cannot be detected) matching PostImage fields for bsky_create_post.images[].",
		Annotations: writeAnnotations(false, false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args UploadBlobArgs) (*mcp.CallToolResult, any, error) {
		hasData := strings.TrimSpace(args.DataBase64) != ""
		hasURL := strings.TrimSpace(args.ImageURL) != ""
		if hasData == hasURL {
			return errResult("bsky_upload_blob requires exactly one of data_base64 or image_url"), nil, nil
		}

		var (
			raw      []byte
			mimeType string
			err      error
		)
		if hasData {
			raw, err = base64.StdEncoding.DecodeString(args.DataBase64)
			if err != nil {
				return errResult(fmt.Sprintf("invalid data_base64: %v (provide standard base64-encoded bytes)", err)), nil, nil
			}
			mimeType = args.MimeType
		} else {
			raw, mimeType, err = fetchImage(ctx, strings.TrimSpace(args.ImageURL), strings.TrimSpace(args.MimeType))
			if err != nil {
				return errResult(fmt.Sprintf("failed to fetch image_url: %v", err)), nil, nil
			}
		}

		blob, err := client.UploadBlob(ctx, raw, mimeType)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_upload_blob failed: %v", err)), nil, nil
		}
		return jsonResult(UploadBlobOutput{
			Image:       blob,
			AspectRatio: detectAspectRatio(raw),
		}), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_send_dm",
		Description: "Send a Bluesky direct message. Supply convo_id from bsky_list_convos, or supply recipient_handle/recipient_did to resolve the conversation.",
		Annotations: writeAnnotations(false, false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args SendDMArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.SendMessage(ctx, atproto.SendMessageInput{
			Text:            args.Text,
			ConvoID:         args.ConvoID,
			RecipientHandle: args.RecipientHandle,
			RecipientDID:    args.RecipientDID,
		})
		if err != nil {
			return errResult(fmt.Sprintf("bsky_send_dm failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_accept_convo",
		Description: "Accept a pending Bluesky direct message conversation request.",
		Annotations: writeAnnotations(false, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args AcceptConvoArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.AcceptConvo(ctx, args.ConvoID)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_accept_convo failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_follow",
		Description: "Follow a Bluesky account by handle or DID (idempotent; returns the existing follow URI if already following). Use bsky_unfollow to unfollow, or bsky_get_profile to inspect an account first.",
		Annotations: writeAnnotations(false, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args FollowArgs) (*mcp.CallToolResult, any, error) {
		out, err := client.Follow(ctx, args.Actor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_follow failed: %v", err)), nil, nil
		}
		return jsonResult(out), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_unfollow",
		Description: "Unfollow a Bluesky account by handle or DID (idempotent; no-op if not currently following). Use bsky_follow to follow an account.",
		Annotations: writeAnnotations(true, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args UnfollowArgs) (*mcp.CallToolResult, any, error) {
		out, err := client.Unfollow(ctx, args.Actor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_unfollow failed: %v", err)), nil, nil
		}
		return jsonResult(out), nil, nil
	})
}

func registerReadTools(srv *mcp.Server, client BlueskyClient) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_get_profile",
		Description: "Fetch a Bluesky actor profile (defaults to the bound account). Use bsky_get_author_feed to read posts.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args GetProfileArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.GetProfile(ctx, args.Actor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_get_profile failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_get_author_feed",
		Description: "List recent posts by an actor (defaults to the bound account). Use bsky_get_post_thread to inspect replies.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args GetAuthorFeedArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.GetAuthorFeed(ctx, args.Actor, clampLimit(args.Limit), args.Cursor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_get_author_feed failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_get_post_thread",
		Description: "Fetch a post and its reply thread from an AT-URI or bsky.app post URL.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args GetPostThreadArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.GetPostThread(ctx, args.URI, args.Depth)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_get_post_thread failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_search_posts",
		Description: "Search Bluesky posts by keyword, optionally filtered by sort order or author.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args SearchPostsArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.SearchPosts(ctx, args.Query, clampLimit(args.Limit), args.Sort, args.Author)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_search_posts failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_list_notifications",
		Description: "List recent notifications (replies, quotes, mentions, likes) for the bound account.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListNotificationsArgs) (*mcp.CallToolResult, any, error) {
		resp, err := client.ListNotifications(ctx, clampLimit(args.Limit), args.Cursor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_list_notifications failed: %v", err)), nil, nil
		}
		return jsonResult(resp), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_list_convos",
		Description: "List Bluesky direct message conversations for the bound account. Use bsky_get_messages to read a conversation.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListConvosArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.ListConvos(ctx, clampLimit(args.Limit), args.Cursor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_list_convos failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bsky_get_messages",
		Description: "Read messages in a Bluesky direct message conversation identified by convo_id.",
		Annotations: readOnlyAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args GetMessagesArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.GetMessages(ctx, args.ConvoID, clampLimit(args.Limit), args.Cursor)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_get_messages failed: %v", err)), nil, nil
		}
		return textResult(string(raw)), nil, nil
	})
}
