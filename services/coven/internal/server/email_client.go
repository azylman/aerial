package server

import (
	"context"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/samber/oops"

	mcpclient "github.com/azylman/aerial/pkg/mcpkit/client"
	"github.com/azylman/aerial/pkg/tracing"
)

const (
	defaultEmailMCPTimeout  = 60 * time.Second
	gmailAttachmentsMarker  = "--- ATTACHMENTS ---"
	gmailMessageBlockPrefix = "=== Message "
	gmailMessageBlockSuffix = " ==="
)

var (
	numberedPrefixRe = regexp.MustCompile(`^\d+\.\s+`)
	pageTokenRe      = regexp.MustCompile(`page_token=['"]([^'"]+)['"]`)
)

// EmailMessageHeader holds metadata for a single message returned by Gmail search.
type EmailMessageHeader struct {
	MessageID string
	ThreadID  string
	Subject   string
	From      string
	DateRaw   string
	Date      time.Time
}

// EmailThreadMessage holds a single message inside a Gmail thread.
type EmailThreadMessage struct {
	From    string
	To      string
	Cc      string
	Subject string
	Date    string
	Body    string
}

// EmailThread holds the parsed content of a Gmail thread.
type EmailThread struct {
	ThreadID string
	Subject  string
	Messages []EmailThreadMessage
}

// EmailClient fetches Gmail search results and thread contents.
type EmailClient interface {
	SearchMessages(ctx context.Context, userEmail, query string, pageSize int, pageToken string) ([]EmailMessageHeader, string, error)
	GetThreadContent(ctx context.Context, userEmail, threadID string) (*EmailThread, error)
	Close() error
}

// MCPEmailClient implements EmailClient over google-mcp's Streamable HTTP MCP endpoint.
type MCPEmailClient struct {
	client *mcpclient.Client
}

// NewMCPEmailClient constructs an MCPEmailClient backed by pkg/mcpkit/client.
func NewMCPEmailClient(mcpURL string, httpClient *http.Client) *MCPEmailClient {
	if httpClient == nil {
		httpClient = tracing.Client(&http.Client{Timeout: defaultEmailMCPTimeout})
	}
	return &MCPEmailClient{
		client: mcpclient.NewClient(strings.TrimSpace(mcpURL), "coven", httpClient),
	}
}

// SearchMessages calls google-mcp's search_gmail_messages tool and parses the formatted text response.
func (c *MCPEmailClient) SearchMessages(ctx context.Context, userEmail, query string, pageSize int, pageToken string) ([]EmailMessageHeader, string, error) {
	if strings.TrimSpace(userEmail) == "" {
		return nil, "", oops.In(errDomain).New("user email is required")
	}
	args := map[string]any{
		"user_google_email": userEmail,
		"query":             query,
		"include_headers":   true,
		"page_size":         pageSize,
	}
	if pageToken != "" {
		args["page_token"] = pageToken
	}
	text, err := c.client.CallTool(ctx, "search_gmail_messages", args)
	if err != nil {
		return nil, "", oops.In(errDomain).With("query", query).Wrapf(err, "search_gmail_messages failed")
	}
	headers, nextToken := parseGmailSearchResponse(text)
	return headers, nextToken, nil
}

// GetThreadContent calls google-mcp's get_gmail_thread_content tool and parses the formatted text response.
func (c *MCPEmailClient) GetThreadContent(ctx context.Context, userEmail, threadID string) (*EmailThread, error) {
	if strings.TrimSpace(userEmail) == "" {
		return nil, oops.In(errDomain).New("user email is required")
	}
	if strings.TrimSpace(threadID) == "" {
		return nil, oops.In(errDomain).New("thread ID is required")
	}
	args := map[string]any{
		"user_google_email": userEmail,
		"thread_id":         threadID,
		"body_format":       "text",
		"include_analysis":  false,
	}
	text, err := c.client.CallTool(ctx, "get_gmail_thread_content", args)
	if err != nil {
		return nil, oops.In(errDomain).With("thread_id", threadID).Wrapf(err, "get_gmail_thread_content failed")
	}
	return parseGmailThreadResponse(text, threadID), nil
}

// Close terminates the underlying MCP client session.
func (c *MCPEmailClient) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}

func normalizeLineEndings(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func parseGmailSearchResponse(text string) ([]EmailMessageHeader, string) {
	normalized := normalizeLineEndings(text)

	var nextPageToken string
	if m := pageTokenRe.FindStringSubmatch(normalized); len(m) == 2 {
		nextPageToken = m[1]
	}

	var headers []EmailMessageHeader
	var cur *EmailMessageHeader
	flush := func() {
		if cur != nil && cur.MessageID != "" {
			headers = append(headers, *cur)
		}
		cur = nil
	}

	for line := range strings.SplitSeq(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		unnumbered := numberedPrefixRe.ReplaceAllString(trimmed, "")
		if val, ok := strings.CutPrefix(unnumbered, "Message ID:"); ok {
			flush()
			cur = &EmailMessageHeader{
				MessageID: strings.TrimSpace(val),
			}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(unnumbered, "Thread ID:"):
			cur.ThreadID = strings.TrimSpace(strings.TrimPrefix(unnumbered, "Thread ID:"))
		case strings.HasPrefix(unnumbered, "Subject:"):
			cur.Subject = strings.TrimSpace(strings.TrimPrefix(unnumbered, "Subject:"))
		case strings.HasPrefix(unnumbered, "From:"):
			cur.From = strings.TrimSpace(strings.TrimPrefix(unnumbered, "From:"))
		case strings.HasPrefix(unnumbered, "Date:"):
			cur.DateRaw = strings.TrimSpace(strings.TrimPrefix(unnumbered, "Date:"))
			if parsed, err := mail.ParseDate(cur.DateRaw); err == nil {
				cur.Date = parsed
			}
		}
	}
	flush()

	return headers, nextPageToken
}

func isGmailMessageDelimiter(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, gmailMessageBlockPrefix) && strings.HasSuffix(trimmed, gmailMessageBlockSuffix)
}

func parseGmailThreadResponse(text, fallbackThreadID string) *EmailThread {
	normalized := normalizeLineEndings(text)
	thread := &EmailThread{
		ThreadID: fallbackThreadID,
	}

	lines := strings.Split(normalized, "\n")
	idx := 0
	for idx < len(lines) && !isGmailMessageDelimiter(lines[idx]) {
		trimmed := strings.TrimSpace(lines[idx])
		if val, ok := strings.CutPrefix(trimmed, "Thread ID:"); ok {
			if id := strings.TrimSpace(val); id != "" {
				thread.ThreadID = id
			}
		} else if val, ok := strings.CutPrefix(trimmed, "Subject:"); ok {
			thread.Subject = strings.TrimSpace(val)
		}
		idx++
	}

	for idx < len(lines) {
		if !isGmailMessageDelimiter(lines[idx]) {
			idx++
			continue
		}
		idx++
		blockStart := idx
		for idx < len(lines) && !isGmailMessageDelimiter(lines[idx]) {
			idx++
		}
		msg := parseGmailThreadMessageBlock(lines[blockStart:idx])
		thread.Messages = append(thread.Messages, msg)
	}

	return thread
}

func parseGmailThreadMessageBlock(lines []string) EmailThreadMessage {
	var msg EmailThreadMessage
	bodyStart := len(lines)

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			bodyStart = i + 1
			break
		}
		switch {
		case strings.HasPrefix(line, "From:"):
			msg.From = strings.TrimSpace(strings.TrimPrefix(line, "From:"))
		case strings.HasPrefix(line, "To:"):
			msg.To = strings.TrimSpace(strings.TrimPrefix(line, "To:"))
		case strings.HasPrefix(line, "Cc:"):
			msg.Cc = strings.TrimSpace(strings.TrimPrefix(line, "Cc:"))
		case strings.HasPrefix(line, "Subject:"):
			msg.Subject = strings.TrimSpace(strings.TrimPrefix(line, "Subject:"))
		case strings.HasPrefix(line, "Date:"):
			msg.Date = strings.TrimSpace(strings.TrimPrefix(line, "Date:"))
		case strings.HasPrefix(line, "Message-ID:"):
			// Header acknowledged; not needed on EmailThreadMessage.
		default:
			bodyStart = i
			goto parseBody
		}
	}

parseBody:
	if bodyStart < len(lines) {
		var bodyLines []string
		for _, line := range lines[bodyStart:] {
			if strings.TrimSpace(line) == gmailAttachmentsMarker {
				break
			}
			bodyLines = append(bodyLines, line)
		}
		msg.Body = strings.TrimSpace(strings.Join(bodyLines, "\n"))
	}

	return msg
}
