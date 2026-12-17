// Package haroclient renders generic heartbeat and social event-watch prompts
// and idempotently provisions them against Haro via its HTTP and MCP APIs.
package haroclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"

	agentpkg "github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	errDomain                   = "setup-wizard.haroclient"
	defaultSATokenPath          = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	inboxHeartbeatTitlePrefix   = "Inbox Heartbeat"
	inboxHeartbeatCron          = "*/30 7-22 * * *"
	clusterHeartbeatTitlePrefix = "Cluster & Telemetry Alert"
	clusterHeartbeatCron        = "0 */2 * * *"
	morningBriefTitlePrefix     = "Morning Brief"
	morningBriefCron            = "0 7 * * *"
	weekAheadTitlePrefix        = "Week Ahead"
	weekAheadCron               = "0 16 * * 0"
	maxResponseBytes            = 2 << 20
	socialEventReply            = "post.reply.create"
	socialEventQuote            = "post.quote.create"
	socialEventMention          = "post.mention.create"
	socialEventDM               = "dm.received"
	argChannelID                = "channel_id"
	argEffort                   = "effort"
	argPrompt                   = "prompt"
	effortLow                   = "low"
)

var socialEventTypes = []string{
	socialEventReply,
	socialEventQuote,
	socialEventMention,
	socialEventDM,
}

// GoogleHeartbeatOptions configures the generic inbox & calendar heartbeat prompt and schedule.
type GoogleHeartbeatOptions struct {
	ChannelID      string `json:"channel_id"`
	Timezone       string `json:"timezone,omitempty"`
	PrimaryEmail   string `json:"primary_email"`
	AssistantEmail string `json:"assistant_email,omitempty"`
	EnableGmail    bool   `json:"enable_gmail"`
	EnableCalendar bool   `json:"enable_calendar"`
}

// ClusterHeartbeatOptions configures the generic cluster & telemetry heartbeat schedule.
type ClusterHeartbeatOptions struct {
	ChannelID string `json:"channel_id"`
	Timezone  string `json:"timezone,omitempty"`
}

// MorningBriefOptions configures the generic daily Morning Brief recurring schedule.
type MorningBriefOptions struct {
	ChannelID     string `json:"channel_id"`
	Timezone      string `json:"timezone,omitempty"`
	AssistantName string `json:"assistant_name,omitempty"`
}

// WeekAheadOptions configures the generic weekly Week Ahead recurring schedule.
type WeekAheadOptions struct {
	ChannelID string `json:"channel_id"`
	Timezone  string `json:"timezone,omitempty"`
}

// SocialWatchOptions configures persistent social event watches for a single account.
type SocialWatchOptions struct {
	ChannelID string `json:"channel_id"`
	Source    string `json:"source"`
	Alias     string `json:"alias"`
	Handle    string `json:"handle,omitempty"`
}

// BuildInboxCalendarHeartbeatPrompt renders a zero-PII heartbeat prompt for
// Gmail and Google Calendar monitoring.
func BuildInboxCalendarHeartbeatPrompt(opts GoogleHeartbeatOptions) string {
	var b strings.Builder
	b.WriteString("Run a silent periodic check for actionable inbox and calendar updates. Stay completely silent if nothing requires attention.\n")
	b.WriteString("\n## Preferences & Deduplication\n")
	b.WriteString("- Obey <PROACTIVE_PREFERENCES> (`user_explicit` strictly overrides `dream_inferred`).\n")
	b.WriteString("- Read <WATCH_STATE> and persist dedup/`last_notified` keys via `set_watch_state` so you only escalate on net-new items or material changes.\n")
	b.WriteString(localizeTimezoneLine(opts.Timezone))

	if opts.EnableGmail {
		primary := strings.TrimSpace(opts.PrimaryEmail)
		assistant := strings.TrimSpace(opts.AssistantEmail)
		b.WriteString("\n## Gmail Check\n")
		b.WriteString("- Use <HEARTBEAT_WATERMARK> to query unread mail with `is:unread after:<last_successful_check_unix>` (fallback `is:unread newer_than:2h` if no watermark is present).\n")
		if primary != "" {
			fmt.Fprintf(&b, "- Check primary inbox `%s` with transactional > promotional filtering: ignore routine receipts, marketing, newsletters, and recruiting.\n", primary)
		} else {
			b.WriteString("- Check the primary inbox with transactional > promotional filtering: ignore routine receipts, marketing, newsletters, and recruiting.\n")
		}
		b.WriteString("- Retain financial and delivery carve-outs: trial expirations, auto-renewals, price hikes, refunds, invoices, and delivery exceptions (delayed, customs hold, signature required, failed delivery).\n")
		b.WriteString("- Batch-fetch human or actionable messages via `get_gmail_messages_content_batch`, then inspect the entire thread including Sent messages via `get_gmail_thread_content` before alerting or drafting. An unanswered message or quiet thread does not establish a commitment.\n")
		b.WriteString("- Preserve read/unread state, reply only from the receiving account/thread, and never draft or send to `no-reply@` addresses.\n")
		b.WriteString("- Name any mailbox that fails to read (unreadable != free).\n")
		if assistant != "" {
			fmt.Fprintf(&b, "- In parallel, check assistant inbox `%s` with a pro-notification bias (ignoring only obvious spam/junk).\n", assistant)
		}
	}

	if opts.EnableCalendar {
		b.WriteString("\n## Calendar Check\n")
		b.WriteString("- Run a 48h lookahead via `get_events` across configured calendars in parallel. Name any calendar that fails to read (unreadable != free).\n")
		b.WriteString("- Stay silent on routine events; surface only edge-triggered actionable items: overlapping events or conflicting tentative holds, flights/trains within 24h, events conflicting with an out-of-town trip or delivery, duplicate bookings, and cross-source record contradictions requiring >=2 confirming sources (state which source is authoritative and why; suppress if already resolved).\n")
		b.WriteString("- Missing locations or meeting links are NOT a reason to alert.\n")
	}

	b.WriteString("\n## Actionability & Approval Policy\n")
	b.WriteString("- For future time-sensitive follow-ups, autonomously schedule a one-shot reminder via `scheduler/schedule_once` (always checking `scheduler/list_schedules` first to avoid duplicates).\n")
	b.WriteString("- For any side-effecting resolution (sending external comms, modifying events, replying to emails), stage a concrete `approvals/stage_approval` card with specific concrete buttons plus `Dismiss` (`actions: []`), a deterministic `idempotency_key`, bounded `ttl_seconds`, and the verbatim proposed message body.\n")

	return b.String()
}

// BuildClusterTelemetryHeartbeatPrompt renders a generic, zero-PII cluster
// health and telemetry heartbeat prompt using VictoriaMetrics and VictoriaLogs.
func BuildClusterTelemetryHeartbeatPrompt() string {
	return strings.TrimSpace(`
Run a silent periodic cluster health and telemetry check. Stay completely silent if everything is healthy.

## VictoriaMetrics Alerts
- Check active firing alerts via the `+"`alerts`"+` tool (or `+"`ALERTS{alertstate=\"firing\"}`"+`).
- Ignore resolved blips or already-acknowledged benign noise.

## VictoriaLogs Container Error Spikes
- Query container error counts since <HEARTBEAT_WATERMARK> using `+"`stats_query`"+` with query `+"`_time:2h level:error | stats by (kubernetes.container_name) count() as err_count`"+` and `+"`time: <Current Check Started At RFC3339>`"+`.
- Sample detailed log lines via `+"`query`"+` only on net-new error spikes or crash loops.
- Ignore benign background noise and transient resolved blips.

## Reporting
- When an alert is firing or a net-new error spike is detected, report the affected service, alert or error count, and concise supporting evidence.
`) + "\n"
}

func localizeTimezoneLine(tz string) string {
	if trimmed := strings.TrimSpace(tz); trimmed != "" {
		return fmt.Sprintf("- Localize all times and dates to %s.\n", trimmed)
	}
	return "- Localize all times and dates to the configured timezone.\n"
}

// BuildMorningBriefPrompt renders a generic, zero-PII daily morning briefing
// prompt summarizing priority mail, today's calendar, and open tasks/approvals.
func BuildMorningBriefPrompt(opts MorningBriefOptions) string {
	var b strings.Builder
	if name := strings.TrimSpace(opts.AssistantName); name != "" {
		fmt.Fprintf(&b, "You are %s. Deliver a concise daily morning briefing.\n", name)
	} else {
		b.WriteString("Deliver a concise daily morning briefing.\n")
	}

	b.WriteString("\n## Preferences & Deduplication\n")
	b.WriteString("- Obey <PROACTIVE_PREFERENCES> (`user_explicit` strictly overrides `dream_inferred`).\n")
	b.WriteString("- Check <WATCH_STATE> and skip already-alerted items unless they have materially changed.\n")

	b.WriteString("\n## What to Include\n")
	b.WriteString("1. **Needs reply or decision today**: Check overnight arrivals since 10:00 PM local time, unanswered human threads >24h, and stalled vendor/project threads >3d. Inspect the full thread including Sent messages via `get_gmail_thread_content`, preserve read/unread state, retain financial and delivery carve-outs (trial expirations, auto-renewals, price hikes, refunds, invoices, delivery exceptions), and name any unreadable mailbox or calendar.\n")
	b.WriteString("2. **Today's schedule & transitions**: Summarize today's events, flagging overlaps, tentative holds as potential conflicts, DST shifts, tight travel buffers, and destination timezones, plus a 14-day trip lookahead for upcoming travel missing a flight or hotel half.\n")
	b.WriteString("3. **Tasks & pending approvals**: Surface due or overdue Google Tasks and pending `approvals/list_approvals` cards.\n")

	b.WriteString("\n## Formatting & Timezone\n")
	b.WriteString(localizeTimezoneLine(opts.Timezone))
	b.WriteString("- Keep the summary scannable and concise; if nothing is scheduled or urgent, send a brief all-clear note.\n")

	return b.String()
}

// BuildWeekAheadPrompt renders a generic, zero-PII Sunday evening Week Ahead
// planning prompt covering the next 7 days of calendar and 14 days of travel.
func BuildWeekAheadPrompt(opts WeekAheadOptions) string {
	return strings.TrimSpace(`
Run a silent weekly Week Ahead planning check. Stay completely silent if nothing needs prep.

## Preferences & Deduplication
- Obey <PROACTIVE_PREFERENCES> (`+"`user_explicit`"+` strictly overrides `+"`dream_inferred`"+`).
- Read <WATCH_STATE> and persist notified highlight keys via `+"`set_watch_state`"+` so already-surfaced items are not repeated unless materially changed.

## What to Scan
- **Next 7 days of Google Calendar**: Flag conflicts, tentative holds, DST transitions, tight travel buffers, and out-of-town blocks. Name any unreadable calendar.
- **Next 14 days of trips**: Cross-check calendar events and Gmail confirmations for destination timezones and missing flight or hotel halves.
- **Next 14 days of loved ones & occasions**: Check Google Calendar and memory/entity facts for upcoming birthdays, anniversaries, or milestones. Apply strict restraint—an occasion alone is not a reason to pitch a gift or plan unless context warrants it; otherwise surface only a quiet heads-up.
- **Household & personal projects**: Check Google Tasks, active schedules, and memory for stalled or upcoming non-engineering household/personal projects (e.g. permits, home maintenance, personal errands) needing a next step this week. Skip software/engineering work tracked elsewhere, and suppress anything already resolved in another thread.
- **Tasks, schedules, memory & approvals**: Review due Google Tasks, active schedules, relevant memory, and pending `+"`approvals/list_approvals`"+` cards.

## Formatting & Timezone
`) + "\n" + localizeTimezoneLine(opts.Timezone) + "- If anything needs prep, output one scannable day-by-day plan with at most 3 top highlights.\n"
}

// BuildSocialWatchPrompts returns deterministic event-watch prompts for
// reply, quote, mention, and DM events on a social account.
func BuildSocialWatchPrompts(source, alias, handle string) map[string]string {
	src := strings.ToLower(strings.TrimSpace(source))
	acct := strings.TrimSpace(alias)
	display := strings.TrimSpace(handle)
	if display == "" {
		display = acct
	}

	interactivePrompt := func(eventLabel string) string {
		return fmt.Sprintf(
			"An incoming %s %s arrived for account %q (%s). Quote the incoming post verbatim, draft a concise suggested reply, and stage an `approvals/stage_approval` card with a Send Reply button plus Dismiss. Never auto-post without explicit user approval.",
			src, eventLabel, acct, display,
		)
	}

	return map[string]string{
		socialEventReply:   interactivePrompt("reply"),
		socialEventQuote:   interactivePrompt("quote post"),
		socialEventMention: interactivePrompt("mention"),
		socialEventDM: fmt.Sprintf(
			"An incoming %s direct message arrived for account %q (%s). Summarize the sender and message clearly for the user. Never auto-reply to direct messages.",
			src, acct, display,
		),
	}
}

// Client provisions schedules and event watches against Haro.
type Client struct {
	baseURL     string
	saTokenPath string
	httpClient  *http.Client
}

// NewClient constructs a Haro client with explicit dependencies.
func NewClient(baseURL, saTokenPath string, httpClient *http.Client) *Client {
	tokenPath := strings.TrimSpace(saTokenPath)
	if tokenPath == "" {
		tokenPath = defaultSATokenPath
	}
	client := httpClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{},
			Timeout:   15 * time.Second,
		}
	}
	return &Client{
		baseURL:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		saTokenPath: tokenPath,
		httpClient:  client,
	}
}

type scheduleSummary struct {
	ID          string `json:"id"`
	TitlePrefix string `json:"title_prefix"`
	ChannelID   string `json:"channel_id"`
	Silent      bool   `json:"silent"`
}

// DefaultChannelID returns the first valid 17-20 digit Discord snowflake channel ID
// from Haro's configured recurring schedules (preferring the cluster telemetry alert,
// then other silent schedules, then any recurring schedule), or "" if none exists.
func (c *Client) DefaultChannelID(ctx context.Context) (string, error) {
	env, err := c.fetchSchedules(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range env.Crons {
		if strings.TrimSpace(s.TitlePrefix) == clusterHeartbeatTitlePrefix {
			if ch := strings.TrimSpace(s.ChannelID); isSnowflake(ch) {
				return ch, nil
			}
		}
	}
	for _, s := range env.Crons {
		if s.Silent {
			if ch := strings.TrimSpace(s.ChannelID); isSnowflake(ch) {
				return ch, nil
			}
		}
	}
	for _, s := range env.Crons {
		if ch := strings.TrimSpace(s.ChannelID); isSnowflake(ch) {
			return ch, nil
		}
	}
	return "", nil
}

func isSnowflake(s string) bool {
	if len(s) < 17 || len(s) > 20 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ProvisionInboxHeartbeat idempotently creates or updates the "Inbox Heartbeat" schedule in Haro.
func (c *Client) ProvisionInboxHeartbeat(ctx context.Context, opts GoogleHeartbeatOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for inbox heartbeat")
	}
	if !opts.EnableGmail && !opts.EnableCalendar {
		return oops.In(errDomain).New("at least one of enable_gmail or enable_calendar must be true")
	}
	prompt := BuildInboxCalendarHeartbeatPrompt(opts)
	return c.upsertHeartbeat(ctx, inboxHeartbeatTitlePrefix, inboxHeartbeatCron, channelID, strings.TrimSpace(opts.Timezone), prompt)
}

// ProvisionClusterTelemetryHeartbeat idempotently creates or updates the
// "Cluster & Telemetry Alert" schedule in Haro.
func (c *Client) ProvisionClusterTelemetryHeartbeat(ctx context.Context, opts ClusterHeartbeatOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for cluster telemetry heartbeat")
	}
	prompt := BuildClusterTelemetryHeartbeatPrompt()
	return c.upsertHeartbeat(ctx, clusterHeartbeatTitlePrefix, clusterHeartbeatCron, channelID, strings.TrimSpace(opts.Timezone), prompt)
}

// ProvisionMorningBrief idempotently creates or updates the daily
// "Morning Brief" recurring schedule in Haro.
func (c *Client) ProvisionMorningBrief(ctx context.Context, opts MorningBriefOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for morning brief")
	}
	prompt := BuildMorningBriefPrompt(opts)
	env, err := c.fetchSchedules(ctx)
	if err != nil {
		return err
	}
	return c.upsertSchedule(
		ctx,
		env.Crons,
		morningBriefTitlePrefix,
		morningBriefCron,
		channelID,
		strings.TrimSpace(opts.Timezone),
		prompt,
		false,
	)
}

// ProvisionWeekAhead idempotently creates or updates the silent weekly
// "Week Ahead" recurring schedule in Haro.
func (c *Client) ProvisionWeekAhead(ctx context.Context, opts WeekAheadOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for week ahead")
	}
	prompt := BuildWeekAheadPrompt(opts)
	return c.upsertHeartbeat(ctx, weekAheadTitlePrefix, weekAheadCron, channelID, strings.TrimSpace(opts.Timezone), prompt)
}

func (c *Client) upsertHeartbeat(ctx context.Context, titlePrefix, cronExpr, channelID, timezone, prompt string) error {
	env, err := c.fetchSchedules(ctx)
	if err != nil {
		return err
	}
	return c.upsertSchedule(
		ctx,
		env.Crons,
		titlePrefix,
		cronExpr,
		channelID,
		timezone,
		prompt,
		true,
	)
}

func (c *Client) upsertSchedule(
	ctx context.Context,
	existing []scheduleSummary,
	titlePrefix, cronExpr, channelID, timezone, prompt string,
	silent bool,
) error {
	args := map[string]any{
		argChannelID:      channelID,
		"cron_expression": cronExpr,
		argEffort:         effortLow,
		"title_prefix":    titlePrefix,
		argPrompt:         prompt,
	}
	if silent {
		args["silent"] = true
	}
	if timezone != "" {
		args["timezone"] = timezone
	}
	for _, s := range existing {
		if strings.TrimSpace(s.TitlePrefix) == titlePrefix && strings.TrimSpace(s.ID) != "" {
			args["schedule_id"] = s.ID
			_, callErr := c.callMCPTool(ctx, "update_cron_schedule", args)
			return callErr
		}
	}
	args["agent"] = agentpkg.Default
	_, err := c.callMCPTool(ctx, "schedule_recurring", args)
	return err
}

// ProvisionSocialEventWatches idempotently registers persistent social event watches
// for reply, quote, mention, and DM events on a single account.
func (c *Client) ProvisionSocialEventWatches(ctx context.Context, opts SocialWatchOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for social event watches")
	}
	source := strings.ToLower(strings.TrimSpace(opts.Source))
	if source != "bsky" && source != "x" {
		return oops.In(errDomain).With("source", opts.Source).Errorf("unsupported social watch source %q", opts.Source)
	}
	alias := strings.TrimSpace(opts.Alias)
	if alias == "" {
		return oops.In(errDomain).New("alias is required for social event watches")
	}

	existingText, err := c.callMCPTool(ctx, "list_schedules", map[string]any{
		"target_id": channelID,
		"type":      "event_watch",
	})
	if err != nil {
		return err
	}

	prompts := BuildSocialWatchPrompts(source, alias, opts.Handle)
	for _, eventType := range socialEventTypes {
		if watchAlreadyExists(existingText, source, alias, eventType) {
			continue
		}
		_, err := c.callMCPTool(ctx, "watch_event", map[string]any{
			argChannelID: channelID,
			"agent":      agentpkg.Default,
			"source":     source,
			"target":     alias,
			"event_type": eventType,
			"persistent": true,
			argEffort:    effortLow,
			argPrompt:    prompts[eventType],
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type eventWatchEntry struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	EventType string `json:"event_type"`
}

func watchAlreadyExists(rawText, source, target, eventType string) bool {
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return false
	}
	var env struct {
		EventWatches []eventWatchEntry `json:"event_watches"`
	}
	if err := json.Unmarshal([]byte(trimmed), &env); err == nil {
		return slices.ContainsFunc(env.EventWatches, func(e eventWatchEntry) bool {
			return strings.EqualFold(e.Source, source) && e.Target == target && e.EventType == eventType
		})
	}
	return false
}

type schedulesEnvelope struct {
	Crons []scheduleSummary `json:"crons"`
}

func (c *Client) fetchSchedules(ctx context.Context) (schedulesEnvelope, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/schedules", nil)
	if err != nil {
		return schedulesEnvelope{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return schedulesEnvelope{}, oops.In(errDomain).Wrapf(err, "list haro schedules")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return schedulesEnvelope{}, oops.In(errDomain).Wrapf(err, "read haro schedules response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return schedulesEnvelope{}, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("list haro schedules failed with status %d", resp.StatusCode)
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return schedulesEnvelope{}, nil
	}
	var env schedulesEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return schedulesEnvelope{}, oops.In(errDomain).Wrapf(err, "decode haro schedules response")
	}
	return env, nil
}

func (c *Client) callMCPTool(ctx context.Context, toolName string, arguments map[string]any) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": arguments,
		},
	})
	if err != nil {
		return "", oops.In(errDomain).With("tool", toolName).Wrapf(err, "marshal haro mcp request")
	}

	req, err := c.newRequest(ctx, http.MethodPost, "/mcp", payload)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).With("tool", toolName).Wrapf(err, "call haro mcp tool %s", toolName)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", oops.In(errDomain).With("tool", toolName).Wrapf(err, "read haro mcp response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", oops.In(errDomain).With("tool", toolName).With("status_code", resp.StatusCode).Errorf("haro mcp tool %s failed with status %d", toolName, resp.StatusCode)
	}

	var rpcResp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
			Content           []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return "", oops.In(errDomain).With("tool", toolName).Wrapf(err, "decode haro mcp response")
	}
	if rpcResp.Error != nil {
		return "", oops.In(errDomain).With("tool", toolName).Errorf("haro mcp rpc error: %s", rpcResp.Error.Message)
	}
	var texts []string
	for _, item := range rpcResp.Result.Content {
		if item.Text != "" {
			texts = append(texts, item.Text)
		}
	}
	joined := strings.Join(texts, "\n")
	if rpcResp.Result.IsError {
		return "", oops.In(errDomain).With("tool", toolName).Errorf("haro mcp tool %s returned error: %s", toolName, joined)
	}
	if sc := bytes.TrimSpace(rpcResp.Result.StructuredContent); len(sc) > 0 && !bytes.Equal(sc, []byte("null")) {
		return string(sc), nil
	}
	return joined, nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build haro request")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tokenBytes, err := os.ReadFile(c.saTokenPath); err == nil {
		if tok := strings.TrimSpace(string(tokenBytes)); tok != "" {
			sanitizer.RegisterSensitiveTokens(tok)
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	return req, nil
}
