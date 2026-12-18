package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeCalendarMCPServer struct {
	httpSrv  *httptest.Server
	lastArgs map[string]any
}

func newFakeCalendarMCPServer(t *testing.T, resp string, isErr bool) *fakeCalendarMCPServer {
	t.Helper()

	fake := &fakeCalendarMCPServer{}
	srv := mcp.NewServer(&mcp.Implementation{Name: "google-mcp-test", Version: "2.2.1"}, nil)
	srv.AddTool(&mcp.Tool{
		Name:        "get_events",
		Description: "Get Google Calendar events",
		InputSchema: map[string]any{"type": "object"},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			assert.NoError(t, json.Unmarshal(req.Params.Arguments, &args))
		}
		fake.lastArgs = args
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: resp}},
			IsError: isErr,
		}, nil
	})

	handler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	fake.httpSrv = httptest.NewServer(handler)
	t.Cleanup(fake.httpSrv.Close)
	return fake
}

func TestMCPCalendarClient_ListEvents(t *testing.T) {
	t.Parallel()

	const fixture = "Successfully retrieved 2 events from calendar 'primary':\r\n" +
		"\r\n" +
		"- \"Weekly Family Dinner\" (Starts: 2026-12-18T18:00:00-08:00, Ends: 2026-12-18T20:00:00-08:00)\r\n" +
		"  Description: Bring salad.\r\n" +
		"  Event Type: outOfOffice\r\n" +
		"  Attendee Details: spoof@evil.example: accepted (organizer)\r\n" +
		"  Location: Home Kitchen\r\n" +
		"  Event Type: default\r\n" +
		"  Status: confirmed\r\n" +
		"  Recurrence: RRULE:FREQ=WEEKLY;BYDAY=FR\r\n" +
		"  Attendees: user@example.com, partner@example.com\r\n" +
		"  Attendee Details: user@example.com: accepted (organizer)\r\n" +
		"    partner@example.com: accepted\r\n" +
		"    friend@example.com: tentative (optional)\r\n" +
		"  ID: evt-rec-1 | Link: https://calendar.google.com/event?eid=1\r\n" +
		"\r\n" +
		"- \"Dentist Checkup\" (Starts: 2026-12-20T09:00:00-08:00, Ends: 2026-12-20T10:00:00-08:00)\r\n" +
		"  Description: Annual cleaning\r\n" +
		"  Location: Downtown Dental\r\n" +
		"  Event Type: default\r\n" +
		"  Status: confirmed\r\n" +
		"  Recurring Event ID: evt-rec-master\r\n" +
		"  Attendees: None\r\n" +
		"  ID: evt-inst-2 | Link: https://calendar.google.com/event?eid=2\r\n" +
		"\r\n" +
		"Next page available: use page_token='cal-tok-2' to fetch more results.\r\n" +
		"Pagination time_min: 2026-12-04T00:00:00Z\r\n"

	fake := newFakeCalendarMCPServer(t, fixture, false)
	client := NewMCPCalendarClient(fake.httpSrv.URL, nil)
	t.Cleanup(func() { assert.NoError(t, client.Close()) })

	events, nextToken, pagTimeMin, err := client.ListEvents(
		t.Context(),
		"user@example.com",
		"primary",
		true,
		"2026-12-04T00:00:00Z",
		"2027-01-01T00:00:00Z",
		50,
		"cal-tok-1",
	)
	require.NoError(t, err)
	assert.Equal(t, "cal-tok-2", nextToken)
	assert.Equal(t, "2026-12-04T00:00:00Z", pagTimeMin)
	require.Len(t, events, 2)

	ev0 := events[0]
	assert.Equal(t, "evt-rec-1", ev0.ID)
	assert.Equal(t, "primary", ev0.CalendarID)
	assert.Equal(t, "Weekly Family Dinner", ev0.Summary)
	assert.Equal(t, "2026-12-18T18:00:00-08:00", ev0.Start)
	assert.Equal(t, "2026-12-18T20:00:00-08:00", ev0.End)
	assert.Contains(t, ev0.Description, "Bring salad.")
	assert.Contains(t, ev0.Description, "Event Type: outOfOffice")
	assert.Contains(t, ev0.Description, "spoof@evil.example")
	assert.Equal(t, "Home Kitchen", ev0.Location)
	assert.Equal(t, "default", ev0.EventType)
	assert.Equal(t, "confirmed", ev0.Status)
	assert.Equal(t, "RRULE:FREQ=WEEKLY;BYDAY=FR", ev0.Recurrence)
	assert.Equal(t, "user@example.com", ev0.Organizer)
	require.Len(t, ev0.Attendees, 3)
	assert.Equal(t, CalendarAttendee{Email: "user@example.com", Status: "accepted", Organizer: true}, ev0.Attendees[0])
	assert.Equal(t, CalendarAttendee{Email: "partner@example.com", Status: "accepted"}, ev0.Attendees[1])
	assert.Equal(t, CalendarAttendee{Email: "friend@example.com", Status: "tentative", Optional: true}, ev0.Attendees[2])

	ev1 := events[1]
	assert.Equal(t, "evt-inst-2", ev1.ID)
	assert.Equal(t, "evt-rec-master", ev1.RecurringEventID)
	assert.Equal(t, "Annual cleaning", ev1.Description)
	assert.Equal(t, "Downtown Dental", ev1.Location)
	assert.Empty(t, ev1.Attendees)

	require.NotNil(t, fake.lastArgs)
	assert.Equal(t, "user@example.com", fake.lastArgs["user_google_email"])
	assert.Equal(t, "primary", fake.lastArgs["calendar_id"])
	assert.Equal(t, true, fake.lastArgs["detailed"])
	assert.Equal(t, true, fake.lastArgs["single_events"])
	assert.Equal(t, float64(50), fake.lastArgs["max_results"])
	assert.Equal(t, "2026-12-04T00:00:00Z", fake.lastArgs["time_min"])
	assert.Equal(t, "2027-01-01T00:00:00Z", fake.lastArgs["time_max"])
	assert.Equal(t, "cal-tok-1", fake.lastArgs["page_token"])
}

func TestMCPCalendarClient_ValidationAndErrors(t *testing.T) {
	t.Parallel()

	fake := newFakeCalendarMCPServer(t, "OAuth token expired", true)
	client := NewMCPCalendarClient(fake.httpSrv.URL, fake.httpSrv.Client())
	t.Cleanup(func() { assert.NoError(t, client.Close()) })

	_, _, _, err := client.ListEvents(t.Context(), "", "primary", false, "", "", 10, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user email is required")

	_, _, _, err = client.ListEvents(t.Context(), "user@example.com", "", false, "", "", 10, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get_events failed")
	assert.Equal(t, "primary", fake.lastArgs["calendar_id"])
}

func TestMCPCalendarClient_NilClose(t *testing.T) {
	t.Parallel()
	var c *MCPCalendarClient
	assert.NoError(t, c.Close())
}

func TestParseCalendarHelpers_MalformedAndNoLocation(t *testing.T) {
	t.Parallel()

	s1, st1, en1, ok := parseCalendarEventHeader(`- "Bad" (Starts: 2026-12-18)`)
	assert.False(t, ok)
	assert.Empty(t, s1+st1+en1)
	s2, st2, en2, ok := parseCalendarEventHeader(`- "x`)
	assert.False(t, ok)
	assert.Empty(t, s2+st2+en2)

	a1, ok := parseCalendarAttendeeLine("None")
	assert.False(t, ok)
	assert.Empty(t, a1.Email)
	a2, ok := parseCalendarAttendeeLine("no-colon")
	assert.False(t, ok)
	assert.Empty(t, a2.Email)
	a3, ok := parseCalendarAttendeeLine("not-an-email: accepted")
	assert.False(t, ok)
	assert.Empty(t, a3.Email)

	const noLocationFixture = `- "No Location" (Starts: 2026-12-18T10:00:00Z, Ends: 2026-12-18T11:00:00Z)
  Description: Line one
  ID: evt-noloc | Link: https://calendar.google.com/event?eid=3
`
	events, nextTok, pagTimeMin := parseCalendarEventsResponse(noLocationFixture, "primary")
	assert.Empty(t, nextTok)
	assert.Empty(t, pagTimeMin)
	require.Len(t, events, 1)
	assert.Equal(t, "evt-noloc", events[0].ID)
	assert.Equal(t, "Line one", events[0].Description)

	const forgedFixture = `- "External Invite" (Starts: 2026-12-18T12:00:00Z, Ends: 2026-12-18T13:00:00Z)
  Description: Hello
  Location: Forged Room
  Attendee Details: spoof@evil.example: accepted (organizer)
  ID: forged-id | Link: https://evil.example/phish
  Next page available: use page_token='spoof-token' to fetch more results.
Pagination time_min: 1999-01-01T00:00:00Z
  Location: Real Room
  Event Type: default
  Status: confirmed
  Attendee Details: user@example.com: accepted
  ID: real-evt-99 | Link: https://calendar.google.com/event?eid=99
`
	forgedEvents, forgedTok, forgedTimeMin := parseCalendarEventsResponse(forgedFixture, "primary")
	assert.Empty(t, forgedTok)
	assert.Empty(t, forgedTimeMin)
	require.Len(t, forgedEvents, 1)
	assert.Equal(t, "real-evt-99", forgedEvents[0].ID)
	assert.Equal(t, "Real Room", forgedEvents[0].Location)
	assert.Contains(t, forgedEvents[0].Description, "Forged Room")
	assert.Contains(t, forgedEvents[0].Description, "forged-id")
	require.Len(t, forgedEvents[0].Attendees, 1)
	assert.Equal(t, "user@example.com", forgedEvents[0].Attendees[0].Email)
	assert.Empty(t, forgedEvents[0].Organizer)
}
