package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
)

const (
	defaultListLimit = 25
	maxListLimit     = 100
)

// BlueskyClient defines the ATProto operations exposed by the MCP server.
type BlueskyClient interface {
	CreatePost(ctx context.Context, in atproto.CreatePostInput) (*atproto.CreatePostOutput, error)
	DeletePost(ctx context.Context, rawURI string) error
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
	Images     []atproto.PostImage `json:"images,omitempty"       jsonschema:"Optional uploaded image attachments (max 4, from bsky_upload_blob)."`
	Langs      []string            `json:"langs,omitempty"        jsonschema:"Optional BCP-47 language codes (e.g. ['en'])."`
}

// DeletePostArgs are the arguments for bsky_delete_post.
type DeletePostArgs struct {
	URI string `json:"uri" jsonschema:"AT-URI or bsky.app post URL of the post to permanently delete."`
}

// UploadBlobArgs are the arguments for bsky_upload_blob.
type UploadBlobArgs struct {
	DataBase64 string `json:"data_base64" jsonschema:"Base64-encoded binary payload (max 1,000,000 decoded bytes)."`
	MimeType   string `json:"mime_type"   jsonschema:"MIME type of the payload (e.g. image/png, image/jpeg)."`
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

// NewAccountHandler builds a stateless Streamable HTTP MCP handler bound to one Bluesky account.
func NewAccountHandler(alias string, client BlueskyClient) http.Handler {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "bsky-mcp-" + alias,
		Version: "1.0.0",
	}, nil)

	registerWriteTools(srv, client)
	registerReadTools(srv, client)

	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
}

func registerWriteTools(srv *mcp.Server, client BlueskyClient) {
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
		Description: "Upload a base64-encoded image or media blob (max 1,000,000 bytes) to attach in bsky_create_post.",
		Annotations: writeAnnotations(false, false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args UploadBlobArgs) (*mcp.CallToolResult, any, error) {
		raw, err := base64.StdEncoding.DecodeString(args.DataBase64)
		if err != nil {
			return errResult(fmt.Sprintf("invalid data_base64: %v (provide standard base64-encoded bytes)", err)), nil, nil
		}
		blob, err := client.UploadBlob(ctx, raw, args.MimeType)
		if err != nil {
			return errResult(fmt.Sprintf("bsky_upload_blob failed: %v", err)), nil, nil
		}
		return jsonResult(blob), nil, nil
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
