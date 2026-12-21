package queue

import (
	"fmt"
	"strings"
	"time"
	// Embed fallback timezone database.
	_ "time/tzdata"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/classifier"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

func resolveMessageEffort(m db.Message) string {
	effort := strings.ToLower(strings.TrimSpace(m.Effort))
	switch effort {
	case config.EffortMedium, config.EffortLow, config.EffortHigh:
		return effort
	}
	if effort != "" {
		return config.EffortHigh
	}
	model := strings.ToLower(strings.TrimSpace(m.Model))
	if strings.Contains(model, "medium") {
		return config.EffortMedium
	}
	if strings.Contains(model, "flash") {
		return config.EffortLow
	}
	return config.EffortHigh
}

// FormatSingleDiscordPrompt formats a single structured Discord message into the canonical <USER_REQUEST> prompt envelope JIT.
func FormatSingleDiscordPrompt(m db.Message, tzOpt ...string) string {
	var sb strings.Builder
	isDiscord := isDiscordMessage(m)
	if isDiscord {
		sb.WriteString("<USER_REQUEST>\nHere's a message someone sent you from Discord:\n\n")
	} else {
		sb.WriteString("<USER_REQUEST>\nHere's an internal system or scheduled prompt:\n\n")
	}
	channelID := m.ChannelID
	if channelID == "" {
		channelID = m.ThreadID
	}
	fmt.Fprintf(&sb, "- id: %s\n- channel_id: %s\n", m.ID, channelID)
	if clean := sanitizePromptHeaderField(m.ChannelName); clean != "" {
		if !strings.HasPrefix(clean, "#") {
			clean = "#" + clean
		}
		fmt.Fprintf(&sb, "- channel_name: %q\n", clean)
	}
	fmt.Fprintf(&sb, "- thread_id: %s\n", m.ThreadID)
	if clean := sanitizePromptHeaderField(m.ThreadName); clean != "" {
		fmt.Fprintf(&sb, "- thread_name: %q\n", clean)
	}
	if strings.TrimSpace(m.GuildID) != "" {
		fmt.Fprintf(&sb, "- guild_id: %s\n", m.GuildID)
	}
	fmt.Fprintf(&sb, "- author_id: %s\n- author_username: %s\n", m.AuthorID, sanitizePromptHeaderField(m.AuthorName))
	if cleanGlobal := sanitizePromptHeaderField(m.AuthorGlobalName); cleanGlobal != "" {
		fmt.Fprintf(&sb, "- author_global_name: %s\n", cleanGlobal)
	}
	fmt.Fprintf(&sb, "- author_bot: %t\n- is_admin: %t\n", m.AuthorBot, m.IsAdmin || !isDiscord)
	writeDiscordPromptReply(&sb, m)
	fmt.Fprintf(&sb, "- content: %s\n", sanitizer.SanitizePromptTags(m.Content))
	ts := resolvePromptTimestamp(m.CreatedAt, tzOpt...)
	closingInstruction := "It will be delivered directly to Discord. Keep responses proportional to the turn; for routine actions or things just discussed, confirm briefly without echoing tool IDs, exact timestamps, or context already in thread."
	fmt.Fprintf(&sb, "- timestamp: %s\n", ts.Format(time.RFC3339))
	writeDiscordPromptSlices(&sb, m)
	fmt.Fprintf(&sb, "\nOnly formulate and output your final response once all immediate work is complete. %s\n</USER_REQUEST>", closingInstruction)
	return sb.String()
}

func writeDiscordPromptReply(sb *strings.Builder, m db.Message) {
	if m.ReplyingToAuthor == "" && m.ReplyingToContent == "" {
		return
	}
	authorName := m.ReplyingToAuthor
	if authorName == "" {
		authorName = "Unknown"
	} else if !strings.HasPrefix(authorName, "@") && authorName != "Unknown" {
		authorName = "@" + authorName
	}
	fmt.Fprintf(sb, "- replying_to:\n    author: %q\n    content: %q\n", authorName, sanitizer.SanitizePromptTags(m.ReplyingToContent))
}

func resolvePromptTimestamp(ts time.Time, tzOpt ...string) time.Time {
	if ts.IsZero() {
		ts = time.Now()
	}
	if len(tzOpt) > 0 && strings.TrimSpace(tzOpt[0]) != "" {
		if loc, err := time.LoadLocation(strings.TrimSpace(tzOpt[0])); err == nil && loc != nil {
			ts = ts.In(loc)
		}
	}
	return ts
}

func writeDiscordPromptSlices(sb *strings.Builder, m db.Message) {
	for _, kv := range []struct {
		key  string
		vals []string
	}{
		{"mentions", m.Mentions},
		{"mention_user_ids", m.MentionUserIDs},
		{"mention_role_ids", m.MentionRoleIDs},
		{"attachments", m.Attachments},
	} {
		if len(kv.vals) > 0 {
			fmt.Fprintf(sb, "- %s: %v\n", kv.key, kv.vals)
		}
	}
}

func resolveBurstModel(burst []db.Message) string {
	return extractBurstModel(burst)
}

func extractBurstModel(burst []db.Message) string {
	for _, m := range burst {
		if model := strings.TrimSpace(m.Model); model != "" {
			return model
		}
	}
	return ""
}

func resolveBurstEffort(burst []db.Message) string {
	hasLow := false
	for _, m := range burst {
		switch resolveMessageEffort(m) {
		case config.EffortMedium:
			return config.EffortMedium
		case config.EffortLow:
			hasLow = true
		}
	}
	if hasLow {
		return config.EffortLow
	}
	return config.EffortHigh
}

// CoalesceBurstPrompt formats a burst of messages into a single coalesced multi-message prompt turn.
func CoalesceBurstPrompt(burst []db.Message, tzOpt ...string) string {
	if len(burst) == 0 {
		return ""
	}
	if len(burst) == 1 {
		if burst[0].HasStructuredFields() {
			return FormatSingleDiscordPrompt(burst[0], tzOpt...)
		}
		return burst[0].Content
	}
	var loc *time.Location
	if len(tzOpt) > 0 && strings.TrimSpace(tzOpt[0]) != "" {
		if l, err := time.LoadLocation(strings.TrimSpace(tzOpt[0])); err == nil {
			loc = l
		}
	}
	var sb strings.Builder
	sb.WriteString("<USER_REQUEST>\n[Multiple messages received in channel]\n")
	for i, m := range burst {
		author := m.AuthorName
		if author == "" {
			author = "user"
		}
		if !strings.HasPrefix(author, "@") {
			author = "@" + author
		}
		replyTo := classifier.FormatReplyTarget(classifier.ExtractReplyingToAuthor(m))
		ts := m.CreatedAt
		if ts.IsZero() {
			ts = time.Now()
		}
		if loc != nil {
			ts = ts.In(loc)
		}
		content := classifier.AppendAttachments(sanitizer.SanitizePromptTags(m.BodyText()), m.Attachments)
		fmt.Fprintf(&sb, "--- Message %d (by %s%s at %s) ---\n%s\n\n", i+1, author, replyTo, ts.Format("15:04:05"), content)
	}
	sb.WriteString("</USER_REQUEST>")
	return strings.TrimSpace(sb.String())
}

// WakeInfo records ambient classification telemetry and decisions for a message.
type WakeInfo struct {
	IsWake    bool
	Score     float64
	Threshold float64
	Reason    string
}

// BurstPlan encapsulates deterministic partitioning and wake decisions for a burst.
type BurstPlan struct {
	WakeIndex    int
	WakeInfos    []WakeInfo
	IsAllAmbient bool
}

// BurstPlanInput configures the burst execution planner.
type BurstPlanInput struct {
	Burst        []db.Message
	WakeMode     string
	Threshold    float64
	BotUserID    string
	BotRoleIDs   []string
	BotAliases   []string
	HookOverride string
	ClassifierFn func(msgs []db.Message) (score float64, reason string)
}

func normalizeWakeMode(raw string) string {
	wm := strings.ToLower(strings.TrimSpace(raw))
	switch wm {
	case "mentions", "direct":
		return "mention"
	case "always":
		return "all"
	case "ambient", "":
		return "classifier"
	default:
		return wm
	}
}

func isAllBurstHeuristicSkip(burst []db.Message) bool {
	for _, m := range burst {
		if !classifier.IsHeuristicSkip(m.BodyText()) {
			return false
		}
	}
	return true
}

func isBurstDirectedAtOther(burst []db.Message, botUserID string, botRoleIDs, botAliases []string) bool {
	if len(burst) == 0 {
		return false
	}
	hasDirected := false
	directedAuthors := make(map[string]bool)

	for _, m := range burst {
		authorKey := strings.TrimSpace(m.AuthorID)
		if authorKey == "" {
			authorKey = strings.TrimSpace(m.AuthorName)
		}

		switch {
		case isDirectedAtOther(m, botUserID, botRoleIDs, botAliases):
			hasDirected = true
			if authorKey != "" {
				directedAuthors[authorKey] = true
			}
		case classifier.IsHeuristicSkip(m.BodyText()):
			continue
		case authorKey != "" && directedAuthors[authorKey]:
			continue
		default:
			return false
		}
	}
	return hasDirected
}

// PlanBurstExecution evaluates burst-level wake gating across channel and thread modes.
func PlanBurstExecution(input BurstPlanInput) BurstPlan {
	if len(input.Burst) == 0 {
		return BurstPlan{WakeIndex: -1, IsAllAmbient: true}
	}

	wm := normalizeWakeMode(input.WakeMode)
	classify := input.ClassifierFn
	if classify == nil {
		classify = func([]db.Message) (float64, string) { return 0.0, "no classifier configured" }
	}

	threshold := input.Threshold

	switch strings.ToLower(strings.TrimSpace(input.HookOverride)) {
	case "drop":
		return BurstPlan{WakeIndex: -1, IsAllAmbient: true, WakeInfos: fillBurstWakeInfos(len(input.Burst), -1, 0.0, threshold, "hook_drop_override", "hook_drop_override")}
	case "wake":
		return BurstPlan{WakeIndex: 0, IsAllAmbient: false, WakeInfos: fillBurstWakeInfos(len(input.Burst), 0, 1.0, threshold, "hook_wake_override", "hook_wake_trailing")}
	}

	// Pre-scan input.Burst for Tier-1 wake: if any message is Tier-1 wake,
	// record wake reason and return immediately with zero classify calls.
	wakeInfos := make([]WakeInfo, len(input.Burst))
	firstTier1Idx := -1
	for i, m := range input.Burst {
		if isTier1Wake(m, input.BotUserID, input.BotRoleIDs, input.BotAliases) {
			wakeInfos[i] = WakeInfo{IsWake: true, Score: 1.0, Threshold: threshold, Reason: "tier1_mention_or_reply"}
			if firstTier1Idx == -1 {
				firstTier1Idx = i
			}
		} else {
			wakeInfos[i] = WakeInfo{IsWake: false, Score: 0.0, Threshold: threshold, Reason: "ambient_in_wake_burst"}
		}
	}
	if firstTier1Idx != -1 {
		return BurstPlan{WakeIndex: firstTier1Idx, WakeInfos: wakeInfos, IsAllAmbient: false}
	}

	if wm == "all" {
		return BurstPlan{WakeIndex: 0, IsAllAmbient: false, WakeInfos: fillBurstWakeInfos(len(input.Burst), 0, 1.0, 0.0, "all_wake", "all_wake_trailing")}
	}

	if wm == "classifier" {
		if threshold <= 0.0 {
			return BurstPlan{WakeIndex: -1, IsAllAmbient: true, WakeInfos: fillBurstWakeInfos(len(input.Burst), -1, 0.0, threshold, "classifier disabled", "classifier disabled")}
		}
		if isAllBurstHeuristicSkip(input.Burst) {
			return BurstPlan{WakeIndex: -1, IsAllAmbient: true, WakeInfos: fillBurstWakeInfos(len(input.Burst), -1, 0.0, threshold, "heuristic_skip", "heuristic_skip")}
		}
		if isBurstDirectedAtOther(input.Burst, input.BotUserID, input.BotRoleIDs, input.BotAliases) {
			return BurstPlan{WakeIndex: -1, IsAllAmbient: true, WakeInfos: fillBurstWakeInfos(len(input.Burst), -1, 0.0, threshold, "directed_at_other", "directed_at_other")}
		}
		score, reason := classify(input.Burst)
		if score >= threshold {
			return BurstPlan{WakeIndex: 0, IsAllAmbient: false, WakeInfos: fillBurstWakeInfos(len(input.Burst), 0, score, threshold, reason, "burst_ambient")}
		}
		return BurstPlan{WakeIndex: -1, IsAllAmbient: true, WakeInfos: fillBurstWakeInfos(len(input.Burst), -1, score, threshold, reason, reason)}
	}

	// For any other wakeMode (e.g. "mention" with no Tier-1 hit), return all-ambient plan.
	return BurstPlan{WakeIndex: -1, IsAllAmbient: true, WakeInfos: fillBurstWakeInfos(len(input.Burst), -1, 0.0, 0.0, "mention_mode_ambient", "mention_mode_ambient")}
}

func fillBurstWakeInfos(n, wakeIdx int, score, threshold float64, wakeReason, otherReason string) []WakeInfo {
	infos := make([]WakeInfo, n)
	for i := range infos {
		if i == wakeIdx {
			infos[i] = WakeInfo{IsWake: true, Score: score, Threshold: threshold, Reason: wakeReason}
		} else {
			infos[i] = WakeInfo{IsWake: false, Score: score, Threshold: threshold, Reason: otherReason}
		}
	}
	return infos
}

// TurnPromptInput collects pre-fetched context components for deterministic prompt assembly.
type TurnPromptInput struct {
	Burst                  []db.Message
	ThreadSummary          string
	LookbackHistory        []HistoryMessage
	PreviousSessionID      string
	PreviousSessionContext string
	IsColdStart            bool
	IsThread               bool
	ScopeInstructions      string
	ChannelInstructions    string // Deprecated: Use ScopeInstructions
	InjectedHookContext    string
	RelationshipContext    string
	MemoryContext          string
	AlignmentContext       string
	AmbientContext         string
	Timezone               string
	NoProgressCards        bool
}

const noProgressCardsDirective = "- progress_cards: disabled"

// extractBurstProactiveContext collects unique non-empty proactive context blocks from a burst in order.
func extractBurstProactiveContext(burst []db.Message) string {
	seen := make(map[string]struct{}, len(burst))
	parts := make([]string, 0, len(burst))
	for _, m := range burst {
		trimmed := strings.TrimSpace(m.ProactiveContext)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		parts = append(parts, trimmed)
	}
	return strings.Join(parts, "\n\n")
}

// AssembleTurnPrompt deterministically composes the turn prompt in exact top-to-bottom document order.
func AssembleTurnPrompt(input TurnPromptInput) string {
	basePrompt := CoalesceBurstPrompt(input.Burst, input.Timezone)
	if input.NoProgressCards {
		basePrompt = prependPromptLayer(basePrompt, noProgressCardsDirective)
	}
	if proactive := extractBurstProactiveContext(input.Burst); proactive != "" {
		basePrompt = prependPromptLayer(basePrompt, proactive)
	}
	if strings.TrimSpace(input.ThreadSummary) != "" {
		basePrompt = prependPromptLayer(basePrompt, wrapPromptTag(input.ThreadSummary, "<THREAD_SUMMARY>", "</THREAD_SUMMARY>"))
	}
	if len(input.LookbackHistory) > 0 {
		var formattedHist string
		if input.IsThread {
			formattedHist = FormatThreadHistory(input.LookbackHistory, input.Timezone)
		} else {
			formattedHist = FormatChannelHistory(input.LookbackHistory, input.Timezone)
		}
		if formattedHist != "" {
			basePrompt = prependPromptLayer(basePrompt, formattedHist)
		}
	}
	if input.IsColdStart && strings.TrimSpace(input.PreviousSessionID) != "" {
		if prevBlock := FormatPreviousSession(input.PreviousSessionID, input.PreviousSessionContext); prevBlock != "" {
			basePrompt = prependPromptLayer(basePrompt, prevBlock)
		}
	}
	if inst := strings.TrimSpace(input.ScopeInstructions); inst != "" {
		if !strings.HasPrefix(inst, "<SCOPE_INSTRUCTIONS>") {
			inst = fmt.Sprintf("<SCOPE_INSTRUCTIONS>\nScope-specific guidelines for this conversation:\n\n%s\n</SCOPE_INSTRUCTIONS>", inst)
		}
		basePrompt = prependPromptLayer(basePrompt, inst)
	} else if inst := strings.TrimSpace(input.ChannelInstructions); inst != "" {
		if !strings.HasPrefix(inst, "<CHANNEL_INSTRUCTIONS>") && !strings.HasPrefix(inst, "<SCOPE_INSTRUCTIONS>") {
			inst = fmt.Sprintf("<CHANNEL_INSTRUCTIONS>\nChannel-specific guidelines for this conversation:\n\n%s\n</CHANNEL_INSTRUCTIONS>", inst)
		}
		basePrompt = prependPromptLayer(basePrompt, inst)
	}
	if strings.TrimSpace(input.InjectedHookContext) != "" {
		basePrompt = prependPromptLayer(basePrompt, wrapPromptTag(input.InjectedHookContext, "<COORDINATION_CONTEXT>", "</COORDINATION_CONTEXT>"))
	}
	if strings.TrimSpace(input.RelationshipContext) != "" {
		basePrompt = prependPromptLayer(basePrompt, wrapPromptTag(input.RelationshipContext, "<RELATIONSHIP_CONTEXT>", "</RELATIONSHIP_CONTEXT>"))
	}
	if strings.TrimSpace(input.MemoryContext) != "" {
		basePrompt = prependPromptLayer(basePrompt, wrapPromptTag(input.MemoryContext, "<retrieved_memory>", "</retrieved_memory>"))
	}
	if strings.TrimSpace(input.AlignmentContext) != "" {
		basePrompt = prependPromptLayer(basePrompt, wrapPromptTag(input.AlignmentContext, "<ALIGNMENT_CONTEXT>", "</ALIGNMENT_CONTEXT>"))
	}
	if strings.TrimSpace(input.AmbientContext) != "" {
		basePrompt = prependPromptLayer(basePrompt, wrapPromptTag(input.AmbientContext, "<ambient_context>", "</ambient_context>"))
	}
	return strings.TrimSpace(basePrompt)
}

// isDiscordMessage returns true if the message originated from Discord rather than HTTP (/prompt).
func isDiscordMessage(m db.Message) bool {
	return m.AuthorID != httpClientAuthorID
}

func sanitizePromptHeaderField(s string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", "")
	return strings.TrimSpace(sanitizer.SanitizePromptTags(clean))
}

func prependPromptLayer(base, layer string) string {
	if base != "" {
		return layer + "\n\n" + base
	}
	return layer
}

func wrapPromptTag(text, openTag, closeTag string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, openTag) {
		return fmt.Sprintf("%s\n%s\n%s", openTag, trimmed, closeTag)
	}
	return trimmed
}

func resolveBurstPoolKey(burst []db.Message) (PoolKey, error) {
	falseVal := false
	return ResolvePoolKey(&falseVal, resolveBurstEffort(burst))
}

func fallbackEffortForModel(model string, isEphem bool) string {
	switch {
	case strings.Contains(model, "medium"):
		return config.EffortMedium
	case strings.Contains(model, "flash"):
		return config.EffortLow
	case strings.Contains(model, "pro"):
		return config.EffortHigh
	case isEphem:
		return config.EffortMedium
	default:
		return config.EffortLow
	}
}

func resolveDispatchEffort(d db.Dispatch, isEphem bool) string {
	eff := strings.ToLower(strings.TrimSpace(d.Effort))
	if eff == "" {
		eff = fallbackEffortForModel(strings.ToLower(strings.TrimSpace(d.Model)), isEphem)
	}
	if isEphem && eff == config.EffortHigh {
		eff = config.EffortMedium
	}
	switch eff {
	case config.EffortLow, config.EffortMedium, config.EffortHigh:
		return eff
	default:
		if isEphem {
			return config.EffortMedium
		}
		return config.EffortLow
	}
}

func (te *turnExecution) resolveExecutionPool() (runner.AgentPool, PoolKey, error) {
	var k PoolKey
	var err error
	if te != nil {
		if profileName := te.toolProfile(); profileName != "" {
			eff, _ := te.turnEffortAndModel()
			profileCfg, ok := te.lookupToolProfile(profileName)
			if !ok {
				return nil, PoolKey{Ephemeral: true, Effort: eff}, oops.In(errDomain).With("tool_profile", profileName).Errorf("queue: unknown tool_profile %q", profileName)
			}
			te.activeSessionMu.Lock()
			te.toolProfileAllowed = formatToolProfileAllowed(profileCfg)
			te.activeSessionMu.Unlock()
			return te.pool.resolveProfilePool(profileName, profileCfg, eff)
		}
		isEphem := te.isDispatch() && (te.isEphemeral || strings.TrimSpace(te.dispatch.SessionID) == "")
		eff, _ := te.turnEffortAndModel()
		k, err = ResolvePoolKey(&isEphem, eff)
	} else {
		var burst []db.Message
		k, err = resolveBurstPoolKey(burst)
	}
	if err != nil {
		return nil, k, err
	}
	if te == nil || te.pool == nil {
		return nil, k, nil
	}
	if pool := te.pool.Pool(k); pool != nil {
		return pool, k, nil
	}
	if altKey := (PoolKey{Ephemeral: true, Effort: k.Effort}); te.pool.Pool(altKey) != nil {
		return te.pool.Pool(altKey), k, nil
	}
	te.logf("[Worker] Notice: pool for %+v is nil, falling back to primary processPool for thread %s", k, te.threadID)
	return te.pool.Pool(PoolKey{Ephemeral: false, Effort: config.EffortHigh}), k, nil
}

// sessionIDLookup is the slice of a daemon-backed pool that reports a thread's live CLI session ID.
type sessionIDLookup interface {
	SessionIDFor(threadID string) (string, bool)
}

// liveDaemonSessionID returns the session ID of the live daemon for threadID, trying the raw ID,
// its normalized Discord session form, and the ID without the "discord-" prefix.
func liveDaemonSessionID(pool runner.AgentPool, threadID string) (string, bool) {
	lookup, ok := pool.(sessionIDLookup)
	if !ok || threadID == "" {
		return "", false
	}
	keys := []string{threadID}
	if norm := db.DiscordSessionID(threadID); norm != threadID {
		keys = append(keys, norm)
	}
	if trimmed := strings.TrimPrefix(threadID, "discord-"); trimmed != threadID && trimmed != "" {
		keys = append(keys, trimmed)
	}
	for _, k := range keys {
		if id, ok := lookup.SessionIDFor(k); ok {
			return id, true
		}
	}
	return "", false
}
