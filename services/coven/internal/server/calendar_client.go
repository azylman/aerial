package server

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"

	mcpclient "github.com/azylman/aerial/pkg/mcpkit/client"
	"github.com/azylman/aerial/pkg/tracing"
)

const (
	defaultCalendarMCPTimeout = 60 * time.Second
	calendarUserEmailArg      = "user_google_email"
)

var (
	paginationTimeMinRe = regexp.MustCompile(`(?m)^Pagination time_min:\s*(\S+)`)
	calendarIDLineRe    = regexp.MustCompile(`^ {2}ID: (\S+) \| Link: https?://\S+$`)
)

// CalendarAttendee represents a single attendee parsed from google-mcp Attendee Details.
type CalendarAttendee struct {
	Email     string
	Status    string
	Organizer bool
	Optional  bool
}

// CalendarEvent represents a parsed Google Calendar event returned by google-mcp get_events.
type CalendarEvent struct {
	ID               string
	RecurringEventID string
	CalendarID       string
	Summary          string
	Description      string
	Location         string
	EventType        string
	Status           string
	Start            string
	End              string
	Recurrence       string
	Organizer        string
	Attendees        []CalendarAttendee
}

// CalendarClient fetches Google Calendar events via google-mcp.
type CalendarClient interface {
	ListEvents(ctx context.Context, userEmail, calendarID string, singleEvents bool, timeMin, timeMax string, maxResults int, pageToken string) ([]CalendarEvent, string, string, error)
	Close() error
}

// MCPCalendarClient implements CalendarClient over google-mcp's Streamable HTTP MCP endpoint.
type MCPCalendarClient struct {
	client *mcpclient.Client
}

// NewMCPCalendarClient constructs an MCPCalendarClient backed by pkg/mcpkit/client.
func NewMCPCalendarClient(mcpURL string, httpClient *http.Client) *MCPCalendarClient {
	if httpClient == nil {
		httpClient = tracing.Client(&http.Client{Timeout: defaultCalendarMCPTimeout})
	}
	return &MCPCalendarClient{
		client: mcpclient.NewClient(strings.TrimSpace(mcpURL), "coven", httpClient),
	}
}

// ListEvents calls google-mcp's get_events tool with detailed=true and parses the formatted text response.
func (c *MCPCalendarClient) ListEvents(ctx context.Context, userEmail, calendarID string, singleEvents bool, timeMin, timeMax string, maxResults int, pageToken string) ([]CalendarEvent, string, string, error) {
	if strings.TrimSpace(userEmail) == "" {
		return nil, "", "", oops.In(errDomain).New("user email is required")
	}
	calID := strings.TrimSpace(calendarID)
	if calID == "" {
		calID = "primary"
	}
	args := map[string]any{
		calendarUserEmailArg: userEmail,
		"calendar_id":        calID,
		"detailed":           true,
		"single_events":      singleEvents,
	}
	if maxResults > 0 {
		args["max_results"] = maxResults
	}
	if strings.TrimSpace(timeMin) != "" {
		args["time_min"] = strings.TrimSpace(timeMin)
	}
	if strings.TrimSpace(timeMax) != "" {
		args["time_max"] = strings.TrimSpace(timeMax)
	}
	if strings.TrimSpace(pageToken) != "" {
		args["page_token"] = strings.TrimSpace(pageToken)
	}

	text, err := c.client.CallTool(ctx, "get_events", args)
	if err != nil {
		return nil, "", "", oops.In(errDomain).With("calendar_id", calID).Wrapf(err, "get_events failed")
	}

	events, nextToken, pagTimeMin := parseCalendarEventsResponse(text, calID)
	return events, nextToken, pagTimeMin, nil
}

// Close terminates the underlying MCP client session.
func (c *MCPCalendarClient) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}

func parseCalendarEventHeader(line string) (summary, start, end string, ok bool) {
	if !strings.HasPrefix(line, `- "`) || !strings.HasSuffix(line, ")") {
		return "", "", "", false
	}
	const startsMarker = `" (Starts: `
	idx := strings.LastIndex(line, startsMarker)
	if idx < 3 {
		return "", "", "", false
	}
	summary = line[3:idx]
	timePart := line[idx+len(startsMarker) : len(line)-1]
	startStr, endStr, found := strings.Cut(timePart, ", Ends: ")
	if !found {
		return "", "", "", false
	}
	return summary, strings.TrimSpace(startStr), strings.TrimSpace(endStr), true
}

func parseCalendarAttendeeLine(raw string) (CalendarAttendee, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return CalendarAttendee{}, false
	}
	emailPart, rest, ok := strings.Cut(trimmed, ":")
	if !ok {
		return CalendarAttendee{}, false
	}
	email := strings.TrimSpace(emailPart)
	if !strings.Contains(email, "@") {
		return CalendarAttendee{}, false
	}
	rest = strings.TrimSpace(rest)
	fields := strings.Fields(rest)
	status := ""
	if len(fields) > 0 {
		status = fields[0]
	}
	lowerRest := strings.ToLower(rest)
	return CalendarAttendee{
		Email:     email,
		Status:    status,
		Organizer: strings.Contains(lowerRest, "(organizer)"),
		Optional:  strings.Contains(lowerRest, "(optional)"),
	}, true
}

type calendarResponseParser struct {
	calendarID        string
	lines             []string
	events            []CalendarEvent
	cur               *CalendarEvent
	blockEndIDIdx     int
	blockLastLocIdx   int
	descLines         []string
	inDescription     bool
	inAttendeeDetails bool
}

func parseCalendarIDLine(line string) (string, bool) {
	m := calendarIDLineRe.FindStringSubmatch(line)
	if len(m) != 2 {
		return "", false
	}
	return m[1], true
}

func findBlockBounds(lines []string, startIdx int) (endIDIdx, lastLocIdx int) {
	endIDIdx = -1
	lastLocIdx = -1
	for i := startIdx; i < len(lines); i++ {
		if _, _, _, ok := parseCalendarEventHeader(lines[i]); ok {
			break
		}
		if _, ok := parseCalendarIDLine(lines[i]); ok {
			endIDIdx = i
		}
	}
	for i := startIdx; i < endIDIdx; i++ {
		if strings.HasPrefix(lines[i], "  Location:") {
			lastLocIdx = i
		}
	}
	return endIDIdx, lastLocIdx
}

func (p *calendarResponseParser) finalizeDescription() {
	if p.inDescription && p.cur != nil {
		p.cur.Description = strings.TrimSpace(strings.Join(p.descLines, "\n"))
	}
	p.descLines = nil
	p.inDescription = false
}

func (p *calendarResponseParser) flush() {
	if p.cur == nil {
		return
	}
	p.finalizeDescription()
	if p.cur.ID != "" {
		p.events = append(p.events, *p.cur)
	}
	p.cur = nil
	p.blockEndIDIdx = -1
	p.blockLastLocIdx = -1
	p.inAttendeeDetails = false
}

func (p *calendarResponseParser) addAttendee(raw string) {
	att, ok := parseCalendarAttendeeLine(raw)
	if !ok {
		return
	}
	p.cur.Attendees = append(p.cur.Attendees, att)
	if att.Organizer && p.cur.Organizer == "" {
		p.cur.Organizer = att.Email
	}
}

func (p *calendarResponseParser) parseDescriptionLine(idx int, line string) {
	if idx == p.blockLastLocIdx {
		if val, ok := strings.CutPrefix(line, "  Location:"); ok {
			p.finalizeDescription()
			p.cur.Location = strings.TrimSpace(val)
			return
		}
	}
	if idx == p.blockEndIDIdx {
		if id, ok := parseCalendarIDLine(line); ok {
			p.finalizeDescription()
			p.cur.ID = id
			p.flush()
			return
		}
	}
	p.descLines = append(p.descLines, line)
}

func (p *calendarResponseParser) parseFieldLine(idx int, line string) {
	switch {
	case strings.HasPrefix(line, "  Description:"):
		p.inDescription = true
		first := strings.TrimPrefix(strings.TrimPrefix(line, "  Description:"), " ")
		p.descLines = []string{first}
	case strings.HasPrefix(line, "  Location:"):
		p.cur.Location = strings.TrimSpace(strings.TrimPrefix(line, "  Location:"))
	case strings.HasPrefix(line, "  Event Type:"):
		p.cur.EventType = strings.TrimSpace(strings.TrimPrefix(line, "  Event Type:"))
	case strings.HasPrefix(line, "  Status:"):
		p.cur.Status = strings.TrimSpace(strings.TrimPrefix(line, "  Status:"))
	case strings.HasPrefix(line, "  Recurrence:"):
		p.cur.Recurrence = strings.TrimSpace(strings.TrimPrefix(line, "  Recurrence:"))
	case strings.HasPrefix(line, "  Recurring Event ID:"):
		p.cur.RecurringEventID = strings.TrimSpace(strings.TrimPrefix(line, "  Recurring Event ID:"))
	case strings.HasPrefix(line, "  Attendee Details:"):
		p.inAttendeeDetails = true
		p.addAttendee(strings.TrimPrefix(line, "  Attendee Details:"))
	case idx == p.blockEndIDIdx:
		if id, ok := parseCalendarIDLine(line); ok {
			p.cur.ID = id
			p.flush()
		}
	}
}

func (p *calendarResponseParser) parseLine(idx int, line string) {
	if p.inDescription {
		p.parseDescriptionLine(idx, line)
		return
	}
	if p.cur == nil {
		if summary, start, end, ok := parseCalendarEventHeader(line); ok {
			p.cur = &CalendarEvent{
				CalendarID: p.calendarID,
				Summary:    summary,
				Start:      start,
				End:        end,
			}
			p.blockEndIDIdx, p.blockLastLocIdx = findBlockBounds(p.lines, idx+1)
		}
		return
	}
	if p.inAttendeeDetails && strings.HasPrefix(line, "    ") {
		p.addAttendee(line)
		return
	}
	p.inAttendeeDetails = false
	p.parseFieldLine(idx, line)
}

func parseCalendarEventsResponse(text, calendarID string) ([]CalendarEvent, string, string) {
	normalized := normalizeLineEndings(text)
	lines := strings.Split(normalized, "\n")

	lastGlobalIDIdx := -1
	for i, line := range slices.Backward(lines) {
		if _, ok := parseCalendarIDLine(line); ok {
			lastGlobalIDIdx = i
			break
		}
	}
	footer := normalized
	if lastGlobalIDIdx >= 0 {
		footer = strings.Join(lines[lastGlobalIDIdx+1:], "\n")
	}

	var nextPageToken string
	if m := pageTokenRe.FindStringSubmatch(footer); len(m) == 2 {
		nextPageToken = m[1]
	}
	var paginationTimeMin string
	if m := paginationTimeMinRe.FindStringSubmatch(footer); len(m) == 2 {
		paginationTimeMin = strings.TrimSpace(m[1])
	}

	p := &calendarResponseParser{
		calendarID:      calendarID,
		lines:           lines,
		blockEndIDIdx:   -1,
		blockLastLocIdx: -1,
	}
	for i, line := range lines {
		p.parseLine(i, line)
	}
	p.flush()

	return p.events, nextPageToken, paginationTimeMin
}
