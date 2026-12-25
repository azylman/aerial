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
	"sync"
	"time"

	"github.com/samber/oops"

	agentpkg "github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	errDomain                     = "setup-wizard.haroclient"
	defaultSATokenPath            = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	inboxHeartbeatTitlePrefix     = "Inbox Heartbeat"
	inboxHeartbeatCron            = "*/30 7-22 * * *"
	tripPrepTitlePrefix           = "Trip Prep"
	tripPrepCron                  = "0 9 * * *"
	workFollowThroughTitlePrefix  = "Work Follow-Through"
	workFollowThroughCron         = "0 10,16 * * 1-5"
	moneyRenewalsTitlePrefix      = "Money & Renewals"
	moneyRenewalsCron             = "0 11 * * *"
	deliveryTrackingTitlePrefix   = "Delivery Tracking"
	deliveryTrackingCron          = "0 9,15,20 * * *"
	mixUpsTitlePrefix             = "Mix-Ups & Contradictions"
	mixUpsCron                    = "0 8,14,20 * * *"
	clusterHeartbeatTitlePrefix   = "Cluster & Telemetry Alert"
	clusterHeartbeatCron          = "0 */2 * * *"
	morningBriefTitlePrefix       = "Morning Brief"
	morningBriefCron              = "0 7 * * *"
	weekAheadTitlePrefix          = "Week Ahead"
	weekAheadCron                 = "0 16 * * 0"
	lovedOnesOccasionsTitlePrefix = "Loved Ones & Occasions"
	lovedOnesOccasionsCron        = "0 9 * * *"
	householdProjectsTitlePrefix  = "Household Projects"
	householdProjectsCron         = "0 10 * * 0,3"
	maxResponseBytes              = 2 << 20
	socialEventReply              = "post.reply.create"
	socialEventQuote              = "post.quote.create"
	socialEventMention            = "post.mention.create"
	socialEventDM                 = "dm.received"
	argChannelID                  = "channel_id"
	argEffort                     = "effort"
	argPrompt                     = "prompt"
	effortLow                     = "low"
)

// Stable keys for the 8 built-in silent proactive routines.
const (
	RoutineKeyInboxHeartbeat     = "inbox_heartbeat"
	RoutineKeyTripPrep           = "trip_prep"
	RoutineKeyWorkFollowThrough  = "work_follow_through"
	RoutineKeyMoneyRenewals      = "money_renewals"
	RoutineKeyDeliveryTracking   = "delivery_tracking"
	RoutineKeyMixUps             = "mix_ups"
	RoutineKeyLovedOnesOccasions = "loved_ones_occasions"
	RoutineKeyHouseholdProjects  = "household_projects"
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

// RoutineScheduleOptions configures a standalone proactive routine recurring schedule.
type RoutineScheduleOptions struct {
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

const (
	googleUnavailableSilentLine     = "- If Gmail or Google Calendar tools are unavailable, unconfigured, or not authenticated, stay completely silent and do not post an error or alert.\n"
	googleUnavailableSkipSourceLine = "- If Gmail or Google Calendar tools are unavailable, unconfigured, or not authenticated, silently skip the unavailable Google source without posting an error or alert, while still checking `coven` memory and active schedules.\n"
)

// BuildInboxCalendarHeartbeatPrompt renders a zero-PII heartbeat prompt for
// immediate unread human mail and 48h calendar overlap monitoring.
func BuildInboxCalendarHeartbeatPrompt(opts GoogleHeartbeatOptions) string {
	enableGmail := opts.EnableGmail
	enableCalendar := opts.EnableCalendar
	if !enableGmail && !enableCalendar {
		enableGmail = true
		enableCalendar = true
	}

	var b strings.Builder
	b.WriteString("Run a silent periodic check for immediate unread actionable human mail and 48h calendar overlaps. Stay completely silent if nothing requires attention.\n")
	b.WriteString("\n## Preferences & Deduplication\n")
	b.WriteString("- Obey <PROACTIVE_PREFERENCES> (`user_explicit` strictly overrides `dream_inferred`).\n")
	b.WriteString("- Read <WATCH_STATE> and persist dedup/`last_notified` keys via `set_watch_state` so you only escalate on net-new items or material changes.\n")
	b.WriteString(googleUnavailableSilentLine)
	b.WriteString(localizeTimezoneLine(opts.Timezone))

	if enableGmail {
		primary := strings.TrimSpace(opts.PrimaryEmail)
		assistant := strings.TrimSpace(opts.AssistantEmail)
		b.WriteString("\n## Gmail Check\n")
		b.WriteString("- Use <HEARTBEAT_WATERMARK> to query unread mail with `is:unread after:<last_successful_check_unix>` (fallback `is:unread newer_than:2h` if no watermark is present).\n")
		if primary != "" {
			fmt.Fprintf(&b, "- Check primary inbox `%s` and all configured Google accounts (the default account plus any additional connected accounts noted in identity rules or `coven` memory) for immediate actionable human mail only: ignore routine receipts, marketing, newsletters, and recruiting.\n", primary)
		} else {
			b.WriteString("- Check the primary inbox and all configured Google accounts (the default account plus any additional connected accounts noted in identity rules or `coven` memory) for immediate actionable human mail only: ignore routine receipts, marketing, newsletters, and recruiting.\n")
		}
		b.WriteString("- Dedicated schedules own renewals/invoices, delivery exceptions, stalled threads, and cross-source mix-ups; do not duplicate those checks here.\n")
		b.WriteString("- Batch-fetch human or actionable messages via `get_gmail_messages_content_batch`, then inspect the entire thread including Sent messages via `get_gmail_thread_content` before alerting or drafting. An unanswered message or quiet thread does not establish a commitment.\n")
		b.WriteString("- Preserve read/unread state, reply only from the receiving account/thread, and never draft or send to `no-reply@` addresses.\n")
		b.WriteString("- Name any mailbox that fails to read (unreadable != free).\n")
		if assistant != "" {
			fmt.Fprintf(&b, "- In parallel, check assistant inbox `%s` with a pro-notification bias (ignoring only obvious spam/junk).\n", assistant)
		}
	}

	if enableCalendar {
		b.WriteString("\n## Calendar Check\n")
		b.WriteString("- Run a 48h lookahead via `get_events` across all configured Google accounts and calendars in parallel. Name any calendar that fails to read (unreadable != free).\n")
		b.WriteString("- Stay silent on routine events; surface only immediate 48h calendar overlaps (overlapping events or conflicting tentative holds).\n")
		b.WriteString("- Missing locations or meeting links are NOT a reason to alert.\n")
	}

	b.WriteString("\n## Actionability & Approval Policy\n")
	b.WriteString("- For future time-sensitive follow-ups, autonomously schedule a one-shot reminder via `scheduler/schedule_once` (always checking `scheduler/list_schedules` first to avoid duplicates).\n")
	b.WriteString("- For any side-effecting resolution (sending external comms, modifying events, replying to emails), stage a concrete `approvals/stage_approval` card with specific concrete buttons plus `Dismiss` (`actions: []`), a deterministic `idempotency_key`, bounded `ttl_seconds`, and the verbatim proposed message body.\n")
	b.WriteString("- Post routine FYI alerts (such as login/OAuth security notices or informational emails with no recommended outbound write) as plain FYIs rather than staging persistent approval cards.\n")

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
// prompt summarizing priority mail, today's calendar, and open tasks.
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
	b.WriteString("1. **Overnight arrivals**: Check all configured Google accounts (the default account plus any additional connected accounts noted in identity rules or `coven` memory) for overnight arrivals since 10:00 PM local time, ignoring routine receipts, marketing, newsletters, and recruiting. Dedicated schedules own stalled threads, renewals, delivery exceptions, and 14-day trip prep; do not duplicate them here. Inspect the full thread including Sent messages via `get_gmail_thread_content`, preserve read/unread state, and name any unreadable mailbox or calendar.\n")
	b.WriteString("2. **Today's schedule & transitions**: Summarize today's events, flagging overlaps, tentative holds as potential conflicts, DST shifts, tight travel buffers, and destination timezones for travel legs today.\n")
	b.WriteString("3. **Tasks**: Surface Google Tasks due today or overdue within the last 14 days (skip stale tasks overdue more than 14 days).\n")

	b.WriteString("\n## Formatting & Timezone\n")
	b.WriteString(localizeTimezoneLine(opts.Timezone))
	b.WriteString("- Keep the summary scannable and concise; if nothing is scheduled or urgent, send a brief all-clear note.\n")

	return b.String()
}

// BuildWeekAheadPrompt renders a generic, zero-PII Sunday evening Week Ahead
// planning prompt covering the next 7 days of calendar and open tasks.
func BuildWeekAheadPrompt(opts WeekAheadOptions) string {
	return strings.TrimSpace(`
Run a silent weekly Week Ahead planning check. Stay completely silent if nothing needs prep.

## Preferences & Deduplication
- Obey <PROACTIVE_PREFERENCES> (`+"`user_explicit`"+` strictly overrides `+"`dream_inferred`"+`).
- Read <WATCH_STATE> and persist notified highlight keys via `+"`set_watch_state`"+` so already-surfaced items are not repeated unless materially changed.
- If Gmail or Google Calendar tools are unavailable, unconfigured, or not authenticated, silently skip the unavailable Google source without posting an error or alert, while still checking `+"`coven`"+` memory and active schedules.

## What to Scan
- **Next 7 days of Google Calendar**: Flag conflicts, tentative holds, DST transitions, tight travel buffers, and out-of-town blocks. Name any unreadable calendar.
- **Tasks, schedules & memory**: Review Google Tasks due in the next 7 days or overdue within the last 14 days (skip stale tasks overdue more than 14 days), active schedules, and relevant memory.

## Formatting & Timezone
`) + "\n" + localizeTimezoneLine(opts.Timezone) + "- If anything needs prep, output one scannable day-by-day plan with at most 3 top highlights.\n"
}

func configuredInboxLine(opts GoogleHeartbeatOptions) string {
	primary := strings.TrimSpace(opts.PrimaryEmail)
	assistant := strings.TrimSpace(opts.AssistantEmail)
	switch {
	case primary != "" && assistant != "":
		return fmt.Sprintf("- Check all configured Google accounts — including `%s`, `%s`, the default account, and any additional connected accounts noted in identity rules or `coven` memory.\n", primary, assistant)
	case primary != "":
		return fmt.Sprintf("- Check all configured Google accounts — including `%s`, the default account, and any additional connected accounts noted in identity rules or `coven` memory.\n", primary)
	case assistant != "":
		return fmt.Sprintf("- Check all configured Google accounts — including `%s`, the default account, and any additional connected accounts noted in identity rules or `coven` memory.\n", assistant)
	default:
		return "- Check all configured Google accounts (the default account plus any additional connected accounts noted in identity rules or `coven` memory).\n"
	}
}

func buildSilentRoutinePrompt(intro, tz, availabilityGuard, body string) string {
	var b strings.Builder
	b.WriteString(intro)
	b.WriteString("\n\n## Preferences & Deduplication\n")
	b.WriteString("- Obey <PROACTIVE_PREFERENCES> (`user_explicit` strictly overrides `dream_inferred`).\n")
	b.WriteString("- Read <WATCH_STATE> and persist dedup/`last_notified` keys via `set_watch_state` so already-surfaced items are not repeated unless materially changed.\n")
	b.WriteString(availabilityGuard)
	b.WriteString(localizeTimezoneLine(tz))
	b.WriteString(body)
	return b.String()
}

// BuildMixUpsPrompt renders a zero-PII prompt for cross-checking Gmail
// confirmations against Google Calendar for genuine record contradictions.
func BuildMixUpsPrompt(opts GoogleHeartbeatOptions) string {
	return buildSilentRoutinePrompt(
		"Run a silent cross-source check for genuine booking and schedule contradictions across Gmail and Google Calendar. Stay completely silent if no contradiction is found.",
		opts.Timezone,
		googleUnavailableSilentLine,
		"\n## Cross-Source Check (Next 14 Days)\n"+
			configuredInboxLine(opts)+
			"- Cross-check recent Gmail confirmations and threads against Google Calendar over the next 14 days for genuine record contradictions: conflicting booking dates, times, or locations, duplicate reservations, and local appointments colliding with an out-of-town trip or delivery.\n"+
			"- Missing locations or meeting links are NOT a reason to alert.\n"+
			"- Require >=2 confirming sources before alerting, inspect full threads including Sent messages via `get_gmail_thread_content`, state which source is authoritative and why, and suppress if already resolved.\n"+
			"- Preserve read/unread state and name any mailbox or calendar that fails to read (unreadable != free).\n"+
			"\n## Resolution Policy\n"+
			"- Stage concrete `approvals/stage_approval` cards with specific resolution buttons plus `Dismiss` (`actions: []`), a deterministic `idempotency_key`, bounded `ttl_seconds`, and verbatim proposed details.\n",
	)
}

// BuildWorkFollowThroughPrompt renders a zero-PII prompt for surfacing
// unanswered human threads (>24h) and stalled work/project threads (>3d).
func BuildWorkFollowThroughPrompt(opts GoogleHeartbeatOptions) string {
	return buildSilentRoutinePrompt(
		"Run a silent work and project follow-through check on configured inbox(es). Stay completely silent if nothing needs follow-up.",
		opts.Timezone,
		googleUnavailableSilentLine,
		"\n## Thread Scan\n"+
			configuredInboxLine(opts)+
			"- Check for unanswered human threads (>24h) and stalled vendor, contractor, project, or work threads (>3d).\n"+
			"- Ignore recruiting outreach and marketing blasts.\n"+
			"- Inspect the full thread including Sent messages via `get_gmail_thread_content` before alerting or drafting, preserve read/unread state, reply only from the receiving account/thread, and never draft or send to `no-reply@` addresses.\n"+
			"- Name any mailbox that fails to read (unreadable != free).\n"+
			"\n## Approval Policy\n"+
			"- Stage `google/send_gmail_message` via `approvals/stage_approval` with a deterministic `idempotency_key`, `ttl_seconds: 86400`, `output_mode: \"none\"`, a `Dismiss` button (`actions: []`), explicit recipients, and the verbatim quoted message body.\n",
	)
}

// BuildMoneyRenewalsPrompt renders a zero-PII prompt for surfacing financial
// exceptions such as trial expirations, renewals, price hikes, and invoices.
func BuildMoneyRenewalsPrompt(opts GoogleHeartbeatOptions) string {
	return buildSilentRoutinePrompt(
		"Run a silent check for financial exceptions across configured inbox(es). Stay completely silent if nothing requires attention.",
		opts.Timezone,
		googleUnavailableSilentLine,
		"\n## Financial Exception Scan\n"+
			configuredInboxLine(opts)+
			"- Apply transactional > promotional filtering to surface financial exceptions: trial expirations, upcoming auto-renewals, subscription price hikes, refunds, unexpected charges, and unpaid invoices.\n"+
			"- Inspect the full thread including Sent messages via `get_gmail_thread_content` to confirm the item is not already handled or cancelled.\n"+
			"- Preserve read/unread state and name any mailbox that fails to read (unreadable != free).\n",
	)
}

// BuildDeliveryTrackingPrompt renders a zero-PII prompt for surfacing package
// delivery exceptions only.
func BuildDeliveryTrackingPrompt(opts GoogleHeartbeatOptions) string {
	return buildSilentRoutinePrompt(
		"Run a silent check for package delivery exceptions across configured inbox(es). Stay completely silent if there are no exceptions.",
		opts.Timezone,
		googleUnavailableSilentLine,
		"\n## Delivery Exception Scan\n"+
			configuredInboxLine(opts)+
			"- Surface package delivery exceptions ONLY: delayed shipments, customs holds, signature-required notices, address issues, failed deliveries, and return-to-sender.\n"+
			"- Suppress normal order confirmations, shipped notices, routine in-transit updates, and normal delivered receipts.\n"+
			"- Inspect full threads via `get_gmail_thread_content` to verify the issue is not already cleared or delivered.\n"+
			"- Preserve read/unread state and name any mailbox that fails to read (unreadable != free).\n",
	)
}

// BuildTripPrepPrompt renders a zero-PII prompt for 14-day upcoming trip
// preparation across Google Calendar and/or Gmail confirmations.
func BuildTripPrepPrompt(opts GoogleHeartbeatOptions) string {
	enableGmail := opts.EnableGmail
	enableCalendar := opts.EnableCalendar
	if !enableGmail && !enableCalendar {
		enableGmail = true
		enableCalendar = true
	}

	var body strings.Builder
	body.WriteString("\n## Trip Lookahead (Next 14 Days)\n")
	switch {
	case enableGmail && enableCalendar:
		body.WriteString("- Query Google Calendar and Gmail confirmations across the next 14 days for upcoming trips.\n")
		body.WriteString(configuredInboxLine(opts))
	case enableGmail:
		body.WriteString("- Query Gmail confirmations across the next 14 days for upcoming trips.\n")
		body.WriteString(configuredInboxLine(opts))
	default:
		body.WriteString("- Query Google Calendar across all configured Google accounts (the default account plus any additional connected accounts noted in identity rules or `coven` memory) across the next 14 days for upcoming trips.\n")
	}
	body.WriteString("- Flag missing halves (flight without lodging or lodging without transport), destination timezones and DST shifts, 24h flight/train check-in windows, tight airport or departure buffers, and local events colliding with travel dates.\n")
	if enableGmail {
		body.WriteString("- Inspect full threads including Sent messages via `get_gmail_thread_content` and preserve read/unread state.\n")
	}
	body.WriteString("- Name any mailbox or calendar that fails to read (unreadable != free).\n")
	return buildSilentRoutinePrompt(
		"Run a silent 14-day trip preparation check. Stay completely silent if no upcoming trip needs attention.",
		opts.Timezone,
		googleUnavailableSilentLine,
		body.String(),
	)
}

// BuildLovedOnesOccasionsPrompt renders a zero-PII prompt for upcoming
// birthdays, anniversaries, and personal milestones.
func BuildLovedOnesOccasionsPrompt(opts RoutineScheduleOptions) string {
	return buildSilentRoutinePrompt(
		"Run a silent check for upcoming birthdays, anniversaries, and personal milestones within the next 14 days. Stay completely silent if nothing is due.",
		opts.Timezone,
		googleUnavailableSkipSourceLine,
		"\n## Milestones & Restraint\n"+
			"- Check Google Calendar and `coven` memory/entity facts for upcoming birthdays, anniversaries, or personal milestones within the next 14 days.\n"+
			"- Apply strict restraint: an occasion alone is not a reason to pitch a gift, restaurant, or plan unless stored context or open tasks warrant it.\n"+
			"- Preserve surprises in shared channels.\n"+
			"- Send a brief, grounded heads-up at 14d, 7d, and day-of horizons.\n",
	)
}

// BuildHouseholdProjectsPrompt renders a zero-PII prompt for stalled or
// upcoming non-engineering household and personal projects.
func BuildHouseholdProjectsPrompt(opts RoutineScheduleOptions) string {
	return buildSilentRoutinePrompt(
		"Run a silent check for stalled or upcoming non-engineering household and personal projects. Stay completely silent if nothing needs action.",
		opts.Timezone,
		googleUnavailableSkipSourceLine,
		"\n## Project Scan\n"+
			"- Review Google Tasks, active schedules, recent Gmail threads (including Sent messages via `get_gmail_thread_content`), and `coven` memory for stalled or upcoming non-engineering household and personal projects (permits, renovations, contractor follow-ups, household errands).\n"+
			"- Strictly skip software, homelab, or engineering work tracked in `docket` or `vanadis`.\n"+
			"- Suppress items already completed or sent elsewhere, and preserve read/unread state.\n"+
			"- Surface at most 3 concise, action-oriented items.\n",
	)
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
			"An incoming %s %s arrived for account %q (%s). Quote the incoming post verbatim, draft a concise suggested reply, and stage an `approvals/stage_approval` card with `ttl_seconds: 21600` (6 hours) and a Send Reply button plus Dismiss. Never auto-post without explicit user approval.",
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
	provisionMu sync.Mutex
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

type scheduleSpec struct {
	key    string
	title  string
	cron   string
	prompt string
}

// BuiltinProactiveRoutineKeys returns the sorted canonical list of the 8
// built-in silent proactive routine keys.
func BuiltinProactiveRoutineKeys() []string {
	return []string{
		RoutineKeyDeliveryTracking,
		RoutineKeyHouseholdProjects,
		RoutineKeyInboxHeartbeat,
		RoutineKeyLovedOnesOccasions,
		RoutineKeyMixUps,
		RoutineKeyMoneyRenewals,
		RoutineKeyTripPrep,
		RoutineKeyWorkFollowThrough,
	}
}

func googleScheduleSpecs(opts GoogleHeartbeatOptions) []scheduleSpec {
	return []scheduleSpec{
		{
			key:    RoutineKeyInboxHeartbeat,
			title:  inboxHeartbeatTitlePrefix,
			cron:   inboxHeartbeatCron,
			prompt: BuildInboxCalendarHeartbeatPrompt(opts),
		},
		{
			key:    RoutineKeyTripPrep,
			title:  tripPrepTitlePrefix,
			cron:   tripPrepCron,
			prompt: BuildTripPrepPrompt(opts),
		},
		{
			key:    RoutineKeyWorkFollowThrough,
			title:  workFollowThroughTitlePrefix,
			cron:   workFollowThroughCron,
			prompt: BuildWorkFollowThroughPrompt(opts),
		},
		{
			key:    RoutineKeyMoneyRenewals,
			title:  moneyRenewalsTitlePrefix,
			cron:   moneyRenewalsCron,
			prompt: BuildMoneyRenewalsPrompt(opts),
		},
		{
			key:    RoutineKeyDeliveryTracking,
			title:  deliveryTrackingTitlePrefix,
			cron:   deliveryTrackingCron,
			prompt: BuildDeliveryTrackingPrompt(opts),
		},
		{
			key:    RoutineKeyMixUps,
			title:  mixUpsTitlePrefix,
			cron:   mixUpsCron,
			prompt: BuildMixUpsPrompt(opts),
		},
	}
}

func builtinProactiveScheduleSpecs(opts RoutineScheduleOptions) []scheduleSpec {
	googleOpts := GoogleHeartbeatOptions{
		ChannelID:      strings.TrimSpace(opts.ChannelID),
		Timezone:       strings.TrimSpace(opts.Timezone),
		EnableGmail:    true,
		EnableCalendar: true,
	}
	specs := googleScheduleSpecs(googleOpts)
	return append(specs,
		scheduleSpec{
			key:    RoutineKeyLovedOnesOccasions,
			title:  lovedOnesOccasionsTitlePrefix,
			cron:   lovedOnesOccasionsCron,
			prompt: BuildLovedOnesOccasionsPrompt(opts),
		},
		scheduleSpec{
			key:    RoutineKeyHouseholdProjects,
			title:  householdProjectsTitlePrefix,
			cron:   householdProjectsCron,
			prompt: BuildHouseholdProjectsPrompt(opts),
		},
	)
}

func hasSchedule(existing []scheduleSummary, titlePrefix string) bool {
	return slices.ContainsFunc(existing, func(s scheduleSummary) bool {
		return strings.TrimSpace(s.TitlePrefix) == titlePrefix
	})
}

// ProvisionInboxHeartbeat idempotently creates or updates all 6 Google-backed
// silent proactive schedules in Haro in a single fetchSchedules pass.
func (c *Client) ProvisionInboxHeartbeat(ctx context.Context, opts GoogleHeartbeatOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for inbox heartbeat")
	}
	if !opts.EnableGmail && !opts.EnableCalendar {
		return oops.In(errDomain).New("at least one of enable_gmail or enable_calendar must be true")
	}
	c.provisionMu.Lock()
	defer c.provisionMu.Unlock()
	env, err := c.fetchSchedules(ctx)
	if err != nil {
		return err
	}
	tz := strings.TrimSpace(opts.Timezone)
	for _, spec := range googleScheduleSpecs(opts) {
		if err := c.upsertSchedule(ctx, env.Crons, spec.title, spec.cron, channelID, tz, spec.prompt, true); err != nil {
			return err
		}
	}
	return nil
}

// ProvisionProactiveRoutines idempotently provisions all 8 standalone silent
// proactive routines in a single fetchSchedules pass. Existing Google-backed
// schedules are preserved (create-if-missing) so prior email-parameterized
// prompts from Google addon configuration are never overwritten.
func (c *Client) ProvisionProactiveRoutines(ctx context.Context, opts RoutineScheduleOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for proactive routines")
	}
	c.provisionMu.Lock()
	defer c.provisionMu.Unlock()
	env, err := c.fetchSchedules(ctx)
	if err != nil {
		return err
	}
	tz := strings.TrimSpace(opts.Timezone)
	googleOpts := GoogleHeartbeatOptions{
		ChannelID:      channelID,
		Timezone:       tz,
		EnableGmail:    true,
		EnableCalendar: true,
	}
	for _, spec := range googleScheduleSpecs(googleOpts) {
		if hasSchedule(env.Crons, spec.title) {
			continue
		}
		if err := c.upsertSchedule(ctx, env.Crons, spec.title, spec.cron, channelID, tz, spec.prompt, true); err != nil {
			return err
		}
	}
	standalone := []scheduleSpec{
		{
			title:  lovedOnesOccasionsTitlePrefix,
			cron:   lovedOnesOccasionsCron,
			prompt: BuildLovedOnesOccasionsPrompt(opts),
		},
		{
			title:  householdProjectsTitlePrefix,
			cron:   householdProjectsCron,
			prompt: BuildHouseholdProjectsPrompt(opts),
		},
	}
	for _, spec := range standalone {
		if err := c.upsertSchedule(ctx, env.Crons, spec.title, spec.cron, channelID, tz, spec.prompt, true); err != nil {
			return err
		}
	}
	return nil
}

// SeedNewProactiveRoutines idempotently seeds net-new built-in silent proactive
// routines in Haro in a single fetchSchedules pass. Keys in alreadySeeded are
// skipped completely so user-deleted or paused routines are never resurrected.
// Routines already present in Haro are preserved without overwriting, while
// their keys are still returned so callers record them as seeded.
func (c *Client) SeedNewProactiveRoutines(
	ctx context.Context,
	opts RoutineScheduleOptions,
	alreadySeeded map[string]bool,
) ([]string, error) {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return nil, oops.In(errDomain).New("channel_id is required for proactive routines")
	}
	c.provisionMu.Lock()
	defer c.provisionMu.Unlock()
	env, err := c.fetchSchedules(ctx)
	if err != nil {
		return nil, err
	}
	tz := strings.TrimSpace(opts.Timezone)
	var newlySeeded []string
	for _, spec := range builtinProactiveScheduleSpecs(RoutineScheduleOptions{
		ChannelID: channelID,
		Timezone:  tz,
	}) {
		if alreadySeeded[spec.key] {
			continue
		}
		if hasSchedule(env.Crons, spec.title) {
			newlySeeded = append(newlySeeded, spec.key)
			continue
		}
		if err := c.upsertSchedule(ctx, env.Crons, spec.title, spec.cron, channelID, tz, spec.prompt, true); err != nil {
			return nil, err
		}
		newlySeeded = append(newlySeeded, spec.key)
	}
	return newlySeeded, nil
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
	c.provisionMu.Lock()
	defer c.provisionMu.Unlock()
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

// ProvisionLovedOnesOccasions idempotently creates or updates the silent daily
// "Loved Ones & Occasions" recurring schedule in Haro.
func (c *Client) ProvisionLovedOnesOccasions(ctx context.Context, opts RoutineScheduleOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for loved ones occasions")
	}
	prompt := BuildLovedOnesOccasionsPrompt(opts)
	return c.upsertHeartbeat(ctx, lovedOnesOccasionsTitlePrefix, lovedOnesOccasionsCron, channelID, strings.TrimSpace(opts.Timezone), prompt)
}

// ProvisionHouseholdProjects idempotently creates or updates the silent
// "Household Projects" recurring schedule in Haro.
func (c *Client) ProvisionHouseholdProjects(ctx context.Context, opts RoutineScheduleOptions) error {
	channelID := strings.TrimSpace(opts.ChannelID)
	if channelID == "" {
		return oops.In(errDomain).New("channel_id is required for household projects")
	}
	prompt := BuildHouseholdProjectsPrompt(opts)
	return c.upsertHeartbeat(ctx, householdProjectsTitlePrefix, householdProjectsCron, channelID, strings.TrimSpace(opts.Timezone), prompt)
}

func (c *Client) upsertHeartbeat(ctx context.Context, titlePrefix, cronExpr, channelID, timezone, prompt string) error {
	c.provisionMu.Lock()
	defer c.provisionMu.Unlock()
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
