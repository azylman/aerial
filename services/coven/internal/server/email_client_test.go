package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGmailMCPServer struct {
	httpSrv        *httptest.Server
	lastSearchArgs map[string]any
	lastThreadArgs map[string]any
}

func addFakeGmailTool(t *testing.T, srv *mcp.Server, name, desc, resp string, isErr bool, dst *map[string]any) {
	t.Helper()
	srv.AddTool(&mcp.Tool{
		Name:        name,
		Description: desc,
		InputSchema: map[string]any{"type": "object"},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			assert.NoError(t, json.Unmarshal(req.Params.Arguments, &args))
		}
		*dst = args
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: resp}},
			IsError: isErr,
		}, nil
	})
}

func newFakeGmailMCPServer(t *testing.T, searchResp, threadResp string, searchErr, threadErr bool) *fakeGmailMCPServer {
	t.Helper()

	fake := &fakeGmailMCPServer{}

	srv := mcp.NewServer(&mcp.Implementation{Name: "google-mcp-test", Version: "2.2.1"}, nil)
	addFakeGmailTool(t, srv, "search_gmail_messages", "Search Gmail messages", searchResp, searchErr, &fake.lastSearchArgs)
	addFakeGmailTool(t, srv, "get_gmail_thread_content", "Get Gmail thread content", threadResp, threadErr, &fake.lastThreadArgs)

	handler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	fake.httpSrv = httptest.NewServer(handler)
	t.Cleanup(fake.httpSrv.Close)
	return fake
}

func TestMCPEmailClient_SearchMessages(t *testing.T) {
	t.Parallel()

	const fixture = `Found 2 messages matching query:

1. Message ID: msg-101
   Subject: Quarterly planning sync
   From: Alice Example <alice@example.com>
   Date: Tue, 15 Dec 2026 10:30:00 -0800
   Labels: INBOX, CATEGORY_PERSONAL
   Thread ID: thr-201

2. Message ID: msg-102
   Subject: Re: Roof inspection
   From: Bob Builder <bob@contractor.example>
   Date: Wed, 16 Dec 2026 14:45:00 +0000
   Labels: SENT
   Thread ID: thr-202

Next page available: use page_token='tok-next-99' to fetch more results.`

	fake := newFakeGmailMCPServer(t, fixture, "", false, false)
	client := NewMCPEmailClient(fake.httpSrv.URL, fake.httpSrv.Client())
	t.Cleanup(func() { assert.NoError(t, client.Close()) })

	headers, nextToken, err := client.SearchMessages(t.Context(), "user@example.com", "in:sent newer_than:7d", 25, "tok-prev-1")
	require.NoError(t, err)
	assert.Equal(t, "tok-next-99", nextToken)
	require.Len(t, headers, 2)

	assert.Equal(t, "msg-101", headers[0].MessageID)
	assert.Equal(t, "thr-201", headers[0].ThreadID)
	assert.Equal(t, "Quarterly planning sync", headers[0].Subject)
	assert.Equal(t, "Alice Example <alice@example.com>", headers[0].From)
	assert.Equal(t, "Tue, 15 Dec 2026 10:30:00 -0800", headers[0].DateRaw)
	assert.True(t, headers[0].Date.Equal(time.Date(2026, 12, 15, 18, 30, 0, 0, time.UTC)))

	assert.Equal(t, "msg-102", headers[1].MessageID)
	assert.Equal(t, "thr-202", headers[1].ThreadID)
	assert.True(t, headers[1].Date.Equal(time.Date(2026, 12, 16, 14, 45, 0, 0, time.UTC)))

	require.NotNil(t, fake.lastSearchArgs)
	assert.Equal(t, "user@example.com", fake.lastSearchArgs["user_google_email"])
	assert.Equal(t, "in:sent newer_than:7d", fake.lastSearchArgs["query"])
	assert.Equal(t, true, fake.lastSearchArgs["include_headers"])
	assert.Equal(t, float64(25), fake.lastSearchArgs["page_size"])
	assert.Equal(t, "tok-prev-1", fake.lastSearchArgs["page_token"])
}

func TestMCPEmailClient_GetThreadContent(t *testing.T) {
	t.Parallel()

	const fixture = "Thread ID: thr-500\r\n" +
		"Subject: Dentist appointment\r\n" +
		"Messages: 2\r\n" +
		"\r\n" +
		"=== Message 1 ===\r\n" +
		"From: Clinic Desk <desk@dental.example>\r\n" +
		"Date: Mon, 14 Dec 2026 09:00:00 -0800\r\n" +
		"To: user@example.com\r\n" +
		"Cc: [not present in Gmail response]\r\n" +
		"Message-ID: <m1@dental.example>\r\n" +
		"Subject: Dentist appointment\r\n" +
		"\r\n" +
		"Your annual cleaning is confirmed for January 5.\r\n" +
		"\r\n" +
		"--- ATTACHMENTS ---\r\n" +
		"1. intake.pdf (application/pdf, 42KB)\r\n" +
		"=== Message 2 ===\r\n" +
		"From: user@example.com\r\n" +
		"Date: Mon, 14 Dec 2026 09:15:00 -0800\r\n" +
		"To: desk@dental.example\r\n" +
		"Cc: partner@example.com\r\n" +
		"Message-ID: <m2@example.com>\r\n" +
		"Subject: Re: Dentist appointment\r\n" +
		"\r\n" +
		"Thanks, see you then!\r\n" +
		"\r\n" +
		"> Your annual cleaning is confirmed for January 5.\r\n" +
		"\r\n" +
		"--- ATTACHMENTS ---\r\n" +
		"1. calendar.ics (text/calendar, 2KB)\r\n"

	fake := newFakeGmailMCPServer(t, "", fixture, false, false)
	client := NewMCPEmailClient(fake.httpSrv.URL, fake.httpSrv.Client())
	t.Cleanup(func() { assert.NoError(t, client.Close()) })

	thread, err := client.GetThreadContent(t.Context(), "user@example.com", "thr-500")
	require.NoError(t, err)
	require.NotNil(t, thread)
	assert.Equal(t, "thr-500", thread.ThreadID)
	assert.Equal(t, "Dentist appointment", thread.Subject)
	require.Len(t, thread.Messages, 2)

	assert.Equal(t, "Clinic Desk <desk@dental.example>", thread.Messages[0].From)
	assert.Equal(t, "user@example.com", thread.Messages[0].To)
	assert.Equal(t, "[not present in Gmail response]", thread.Messages[0].Cc)
	assert.Equal(t, "Your annual cleaning is confirmed for January 5.", thread.Messages[0].Body)
	assert.NotContains(t, thread.Messages[0].Body, "ATTACHMENTS")
	assert.NotContains(t, thread.Messages[0].Body, "intake.pdf")

	assert.Equal(t, "user@example.com", thread.Messages[1].From)
	assert.Equal(t, "partner@example.com", thread.Messages[1].Cc)
	assert.Equal(t, "Thanks, see you then!\n\n> Your annual cleaning is confirmed for January 5.", thread.Messages[1].Body)
	assert.NotContains(t, thread.Messages[1].Body, "calendar.ics")

	require.NotNil(t, fake.lastThreadArgs)
	assert.Equal(t, "user@example.com", fake.lastThreadArgs["user_google_email"])
	assert.Equal(t, "thr-500", fake.lastThreadArgs["thread_id"])
	assert.Equal(t, "text", fake.lastThreadArgs["body_format"])
	assert.Equal(t, false, fake.lastThreadArgs["include_analysis"])
}

func TestMCPEmailClient_ErrorsAndValidation(t *testing.T) {
	t.Parallel()

	fake := newFakeGmailMCPServer(t, "OAuth token expired", "Thread not found", true, true)
	client := NewMCPEmailClient(fake.httpSrv.URL, fake.httpSrv.Client())
	t.Cleanup(func() { assert.NoError(t, client.Close()) })

	_, _, err := client.SearchMessages(t.Context(), "", "in:sent", 10, "")
	require.Error(t, err)
	assert.ErrorContains(t, err, "user email is required")

	_, err = client.GetThreadContent(t.Context(), "", "thr-1")
	require.Error(t, err)
	assert.ErrorContains(t, err, "user email is required")

	_, err = client.GetThreadContent(t.Context(), "user@example.com", "")
	require.Error(t, err)
	assert.ErrorContains(t, err, "thread ID is required")

	_, _, err = client.SearchMessages(t.Context(), "user@example.com", "in:sent", 10, "")
	require.Error(t, err)
	assert.ErrorContains(t, err, "search_gmail_messages failed")

	_, err = client.GetThreadContent(t.Context(), "user@example.com", "thr-404")
	require.Error(t, err)
	assert.ErrorContains(t, err, "get_gmail_thread_content failed")
}

func TestMCPEmailClient_DefaultHTTPClientAndNilClose(t *testing.T) {
	t.Parallel()

	var nilClient *MCPEmailClient
	require.NoError(t, nilClient.Close())

	client := NewMCPEmailClient("http://127.0.0.1:1/mcp", nil)
	require.NoError(t, client.Close())
}

func TestParseGmailSearchResponse_MalformedDatesAndEmpty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		input         string
		wantCount     int
		wantNextToken string
		wantZeroDate  bool
	}{
		{
			name:      "empty response",
			input:     "No messages found.",
			wantCount: 0,
		},
		{
			name: "malformed date leaves zero time",
			input: `1. Message ID: m-bad-date
Subject: Hello
From: sender@example.com
Date: not-a-valid-date
Thread ID: t-bad-date`,
			wantCount:    1,
			wantZeroDate: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			headers, next := parseGmailSearchResponse(tc.input)
			assert.Len(t, headers, tc.wantCount)
			assert.Equal(t, tc.wantNextToken, next)
			if tc.wantZeroDate && len(headers) > 0 {
				assert.True(t, headers[0].Date.IsZero())
			}
		})
	}
}

func TestParseGmailThreadResponse_NoBlankLineBeforeBody(t *testing.T) {
	t.Parallel()

	raw := "=== Message 1 ===\nFrom: alice@example.com\nImmediate body line without blank separator."
	thread := parseGmailThreadResponse(raw, "thr-fallback")
	assert.Equal(t, "thr-fallback", thread.ThreadID)
	require.Len(t, thread.Messages, 1)
	assert.Equal(t, "alice@example.com", thread.Messages[0].From)
	assert.Equal(t, "Immediate body line without blank separator.", thread.Messages[0].Body)
}
