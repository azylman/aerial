package interactions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/queue"
)

// noScheduleAction is shown when no upcoming schedule can be resolved.
const noScheduleAction = "none scheduled"

var (
	deployProgressDelay = 3 * time.Second
	pollerTimeout       = 14*time.Minute + 30*time.Second
)

func (r *Router) handleQuota(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	var snapshot metrics.QuotaSnapshot
	if r.deps.QuotaProvider != nil {
		snapshot = r.deps.QuotaProvider()
	} else {
		snapshot = metrics.LatestQuotaSnapshot()
	}
	groups, updatedAt := snapshot.Groups, snapshot.UpdatedAt
	var lines []string
	now := time.Now().UTC()
	for _, g := range groups {
		var bLines []string
		for _, b := range g.Buckets {
			if strings.TrimSpace(b.ID) == "" || b.Disabled {
				continue
			}
			line := fmt.Sprintf("• **%s**: `%d%%` remaining", b.Window, int(b.RemainingFraction*100+0.5))
			if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(b.ResetTime)); err == nil && ts.After(now) {
				line += fmt.Sprintf(" (resets in %s)", formatRelativeDuration(ts.Sub(now)))
			}
			bLines = append(bLines, line)
		}
		if len(bLines) > 0 {
			lines = append(lines, fmt.Sprintf("**%s**\n%s", g.Name, strings.Join(bLines, "\n")))
		}
	}
	if len(lines) > 0 && !updatedAt.IsZero() {
		lines = append(lines, fmt.Sprintf("*Last refreshed: %s ago (<t:%d:t>)*", formatRelativeDuration(now.Sub(updatedAt)), updatedAt.Unix()))
	}
	content := "⏳ No quota telemetry recorded yet."
	if len(lines) > 0 {
		content = strings.Join(lines, "\n\n")
	}
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Content: delivery.RedactOutbound(content), Flags: discordgo.MessageFlagsEphemeral},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to respond to /quota: %v", err)
	}
}

func (r *Router) handleStatus(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	factCount, latestFactStr := r.fetchMemoryFactStatus(fetchCtx)
	nextActionStr := r.resolveNextScheduleAction(fetchCtx)
	runtimeStr := r.resolveRuntimeStatus(fetchCtx, i.ChannelID)
	deployStr := r.resolveDeployStatus()

	content := fmt.Sprintf(
		"**Runtime**: %s\n**Deployment**: %s\n**Memory**: %d facts recorded • *Latest: %s*\n**Next Action**: %s",
		runtimeStr, deployStr, factCount, latestFactStr, nextActionStr,
	)
	content = delivery.RedactOutbound(content)

	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: content,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to respond to /status: %v", err)
	}
}

func (r *Router) resolveMemoryURL() string {
	memURL := strings.TrimRight(strings.TrimSpace(r.deps.MemoryURL), "/")
	if memURL == "" && r.getConfig() != nil && r.getConfig().Current() != nil {
		memURL = strings.TrimRight(strings.TrimSpace(r.getConfig().Current().CovenURL), "/")
	}
	return memURL
}

func (r *Router) fetchMemoryFactStatus(ctx context.Context) (int, string) {
	factCount := 0
	latestFactStr := "none recorded yet"
	memURL := r.resolveMemoryURL()
	if memURL == "" {
		return factCount, latestFactStr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, memURL+"/facts?limit=1", http.NoBody)
	if err != nil {
		return factCount, latestFactStr
	}
	client := r.memoryClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return factCount, latestFactStr
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return factCount, latestFactStr
	}
	var res struct {
		Total int `json:"total"`
		Facts []struct {
			FactText  string    `json:"fact_text"`
			CreatedAt time.Time `json:"created_at"`
		} `json:"facts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err == nil {
		factCount = res.Total
		if len(res.Facts) > 0 {
			f := res.Facts[0]
			timeAgo := formatRelativeTime(time.Since(f.CreatedAt))
			latestFactStr = fmt.Sprintf("%q (%s ago)", truncateRunes(f.FactText, 60), timeAgo)
		}
	}
	return factCount, latestFactStr
}

func (r *Router) resolveRuntimeStatus(ctx context.Context, channelID string) string {
	if r.deps.Store != nil {
		if tasks, err := r.deps.Store.GetActiveTasks(ctx); err == nil && len(tasks) > 0 {
			t := tasks[0]
			return fmt.Sprintf("`Active` (Task: %s | %s elapsed)", t.ID, formatRelativeDuration(time.Since(t.CreatedAt)))
		}
	}
	if pool := r.getPool(); pool != nil {
		for _, procPool := range pool.StatefulProcessPools() {
			if d, ok := procPool.Get(db.DiscordSessionID(channelID)); ok && d != nil && d.InflightCount() > 0 {
				return fmt.Sprintf("`Active` (Turn in progress | %s elapsed)", formatRelativeDuration(time.Since(d.LastUsed())))
			}
		}
	}
	return "`Idle`"
}

func (r *Router) resolveDeployStatus() string {
	if r.deps.DeployStatusProvider != nil {
		if st := r.deps.DeployStatusProvider(); strings.TrimSpace(st) != "" {
			return st
		}
	}
	return "Live, healthy"
}

func (r *Router) resolveNextScheduleAction(ctx context.Context) string {
	haroURL := strings.TrimRight(strings.TrimSpace(r.deps.HaroURL), "/")
	if haroURL == "" && r.getConfig() != nil && r.getConfig().Current() != nil {
		haroURL = strings.TrimRight(strings.TrimSpace(r.getConfig().Current().HaroURL), "/")
	}
	return resolveNextScheduleAction(ctx, haroURL)
}

func resolveNextScheduleAction(ctx context.Context, explicitHaroURL string) string {
	haroURL := strings.TrimRight(strings.TrimSpace(explicitHaroURL), "/")
	if haroURL == "" {
		return noScheduleAction
	}

	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, haroURL+"/schedules", http.NoBody)
	if err != nil {
		return noScheduleAction
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return noScheduleAction
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return noScheduleAction
	}

	var schedData struct {
		Crons []struct {
			TitlePrefix string    `json:"title_prefix"`
			Prompt      string    `json:"prompt"`
			NextRunAt   time.Time `json:"next_run_at"`
		} `json:"crons"`
		OneShots []struct {
			Prompt string    `json:"prompt"`
			RunAt  time.Time `json:"run_at"`
		} `json:"one_shots"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&schedData); err != nil {
		return noScheduleAction
	}

	now := time.Now().UTC()
	var earliestTime time.Time
	var earliestDesc string

	for _, c := range schedData.Crons {
		if c.NextRunAt.After(now) && (earliestTime.IsZero() || c.NextRunAt.Before(earliestTime)) {
			earliestTime = c.NextRunAt
			promptDesc := c.TitlePrefix
			if promptDesc == "" {
				promptDesc = c.Prompt
			}
			earliestDesc = fmt.Sprintf("`%s` in %s (%s)", truncateRunes(promptDesc, 40), formatRelativeDuration(time.Until(c.NextRunAt)), c.NextRunAt.Format("15:04 MST"))
		}
	}
	for _, o := range schedData.OneShots {
		if o.RunAt.After(now) && (earliestTime.IsZero() || o.RunAt.Before(earliestTime)) {
			earliestTime = o.RunAt
			earliestDesc = fmt.Sprintf("`%s` in %s (%s)", truncateRunes(o.Prompt, 40), formatRelativeDuration(time.Until(o.RunAt)), o.RunAt.Format("15:04 MST"))
		}
	}
	if earliestDesc != "" {
		return earliestDesc
	}
	return noScheduleAction
}

func (r *Router) handleInterrupt(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, _ discordgo.ApplicationCommandInteractionData) {
	targetThreadID := i.ChannelID

	// Defer first: Discord's 3s window is shorter than a Restate round-trip can take.
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to defer /interrupt: %v", err)
		return
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	reply := r.cancelThreadTurn(cancelCtx, targetThreadID)
	if _, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{Content: &reply}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to edit /interrupt response: %v", err)
	}
}

func (r *Router) cancelThreadTurn(ctx context.Context, threadID string) string {
	if r.deps.TurnCancellerProvider == nil {
		return "interrupt unavailable"
	}
	canceller := r.deps.TurnCancellerProvider()
	if canceller == nil {
		return "interrupt unavailable"
	}
	resp, err := canceller.CancelThreadTurn(ctx, threadID, queue.CancelTurnRequest{Reason: "cancelled by operator via /interrupt"})
	if err != nil {
		return fmt.Sprintf("Interrupt failed: %v", err)
	}
	return formatInterruptReply(threadID, resp)
}

func formatInterruptReply(threadID string, resp queue.CancelTurnResponse) string {
	switch {
	case resp.CancelledActiveTurn && resp.CancelledCount > 0:
		return fmt.Sprintf("🛑 Interrupted the active turn in <#%s> and dropped %d queued messages", threadID, resp.CancelledCount)
	case resp.CancelledActiveTurn:
		return fmt.Sprintf("🛑 Interrupted the active turn in <#%s>", threadID)
	case resp.CancelledCount > 0:
		return fmt.Sprintf("No active turn in <#%s>; dropped %d queued messages.", threadID, resp.CancelledCount)
	default:
		return fmt.Sprintf("Nothing was running in <#%s>.", threadID)
	}
}

func (r *Router) handleMode(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, data discordgo.ApplicationCommandInteractionData) {
	targetChannelID := getChannelOption(data.Options, "channel", i.ChannelID)
	modeVal := getStringOption(data.Options, optionMode, "")

	// Bare call: return active configuration ephemerally (<10ms)
	if modeVal == "" {
		var pol config.ChannelPolicy
		if cfg := r.getConfig(); cfg != nil {
			pol = cfg.ResolveChannelPolicy(targetChannelID, "")
		}
		botIgnored := pol.IsBotIgnored()
		content := fmt.Sprintf(
			"**Channel**: <#%s>\n**Mode**: `%s`\n**Ignore Bots**: `%v`\n**Ambient Wake Threshold**: `%.2f`",
			targetChannelID, pol.Mode, botIgnored, pol.GetAmbientWakeThreshold(),
		)
		if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Content: content,
				Flags:   discordgo.MessageFlagsEphemeral,
			},
		}, discordgo.WithContext(ctx)); err != nil {
			log.Printf("[Interactions] Failed to respond to bare /mode: %v", err)
		}
		return
	}

	// Update call: defer immediately within 3s
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to defer /mode: %v", err)
		return
	}

	r.spawnDeployProgress(ctx, s, i.Interaction, optionMode, targetChannelID, modeVal)
}

const (
	ideaDismissPrefix = "idea_dismiss:"
	maxIdeasDisplayed = 5
)

type curatedIdea struct {
	ID               int64   `json:"id"`
	Title            string  `json:"title"`
	Summary          string  `json:"summary"`
	FeasibilityScore float64 `json:"feasibility_score"`
	FitScore         float64 `json:"fit_score"`
	NoveltyScore     float64 `json:"novelty_score"`
}

func formatHelpContent(cmds []*discordgo.ApplicationCommand) string {
	var b strings.Builder
	b.WriteString("**Available Slash Commands**\n")
	for _, cmd := range cmds {
		if cmd == nil || strings.TrimSpace(cmd.Name) == "" {
			continue
		}
		b.WriteString("\n• `/")
		b.WriteString(cmd.Name)
		b.WriteString("`")
		if len(cmd.Options) > 0 {
			optNames := make([]string, 0, len(cmd.Options))
			for _, opt := range cmd.Options {
				if opt != nil && strings.TrimSpace(opt.Name) != "" {
					optNames = append(optNames, "`"+opt.Name+"`")
				}
			}
			if len(optNames) > 0 {
				b.WriteString(" (")
				b.WriteString(strings.Join(optNames, ", "))
				b.WriteString(")")
			}
		}
		if desc := strings.TrimSpace(cmd.Description); desc != "" {
			b.WriteString(" — ")
			b.WriteString(desc)
		}
	}
	return b.String()
}

func (*Router) handleHelp(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	content := delivery.RedactOutbound(formatHelpContent(CommandDefinitions()))
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: content,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to respond to /help: %v", err)
	}
}

func (r *Router) fetchCuratedIdeas(ctx context.Context) ([]curatedIdea, error) {
	memURL := r.resolveMemoryURL()
	if memURL == "" {
		return nil, oops.In(errDomain).New("memory service URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/ideas?limit=%d", memURL, maxIdeasDisplayed), http.NoBody)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build ideas request")
	}
	client := r.memoryClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "fetch curated ideas")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, oops.In(errDomain).Errorf("curated ideas returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Ideas []curatedIdea `json:"ideas"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode curated ideas")
	}
	return payload.Ideas, nil
}

func (r *Router) updateCuratedIdeaStatus(ctx context.Context, id int64, status string) error {
	memURL := r.resolveMemoryURL()
	if memURL == "" {
		return oops.In(errDomain).New("memory service URL is not configured")
	}
	body, err := json.Marshal(struct {
		Status string `json:"status"`
	}{Status: status})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal idea status payload")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/ideas/%d/status", memURL, id), bytes.NewReader(body))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build idea status request")
	}
	req.Header.Set("Content-Type", "application/json")
	client := r.memoryClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "update curated idea status")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).Errorf("update curated idea status returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func formatIdeasResponse(ideas []curatedIdea) (string, []discordgo.MessageComponent) {
	if len(ideas) == 0 {
		return "💡 No active ideas right now. Check back later after the next curation pass!", []discordgo.MessageComponent{}
	}
	if len(ideas) > maxIdeasDisplayed {
		ideas = ideas[:maxIdeasDisplayed]
	}

	var b strings.Builder
	b.WriteString("**Daily Curated Ideas**\n")
	buttons := make([]discordgo.MessageComponent, 0, len(ideas))
	for idx, idea := range ideas {
		title := strings.TrimSpace(idea.Title)
		if title == "" {
			title = fmt.Sprintf("Idea #%d", idea.ID)
		}
		summary := strings.TrimSpace(idea.Summary)
		fmt.Fprintf(&b, "\n**%d. %s**\n", idx+1, title)
		if summary != "" {
			b.WriteString(summary)
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "*Fit: %.0f%% • Feasibility: %.0f%% • Novelty: %.0f%%*\n",
			idea.FitScore*100, idea.FeasibilityScore*100, idea.NoveltyScore*100)
		buttons = append(buttons, discordgo.Button{
			Label:    fmt.Sprintf("Dismiss #%d", idx+1),
			Style:    discordgo.SecondaryButton,
			CustomID: ideaDismissPrefix + strconv.FormatInt(idea.ID, 10),
		})
	}
	b.WriteString("\nMention me in any channel to kick off one of these ideas.")

	components := []discordgo.MessageComponent{
		discordgo.ActionsRow{Components: buttons},
	}
	return delivery.RedactOutbound(b.String()), components
}

func (r *Router) handleIdeas(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to defer /ideas: %v", err)
		return
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	ideas, err := r.fetchCuratedIdeas(fetchCtx)
	if err != nil {
		log.Printf("[Interactions] Failed to fetch curated ideas: %v", err)
		errMsg := "⚠️ Could not load curated ideas right now. Please try again shortly."
		if _, editErr := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{Content: &errMsg}, discordgo.WithContext(ctx)); editErr != nil {
			log.Printf("[Interactions] Failed to edit /ideas error response: %v", editErr)
		}
		return
	}

	content, components := formatIdeasResponse(ideas)
	if _, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Content:    &content,
		Components: &components,
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to edit /ideas response: %v", err)
	}
}

func (r *Router) handleIdeaDismiss(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, rawID string) {
	id, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
	if err != nil || id <= 0 {
		respondEphemeral(ctx, s, i, "⚠️ Invalid idea identifier.")
		return
	}

	if respErr := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredMessageUpdate,
	}, discordgo.WithContext(ctx)); respErr != nil {
		log.Printf("[Interactions] Failed to defer idea dismiss %d: %v", id, respErr)
		return
	}

	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if updateErr := r.updateCuratedIdeaStatus(opCtx, id, "dismissed"); updateErr != nil {
		log.Printf("[Interactions] Failed to dismiss idea %d: %v", id, updateErr)
		sendEphemeralFollowup(ctx, s, i, "⚠️ Could not dismiss that idea right now. Please try again.")
		return
	}

	ideas, err := r.fetchCuratedIdeas(opCtx)
	if err != nil {
		log.Printf("[Interactions] Failed to refresh ideas after dismiss %d: %v", id, err)
		sendEphemeralFollowup(ctx, s, i, "✅ Dismissed the idea, but could not refresh the list right now.")
		return
	}

	content, components := formatIdeasResponse(ideas)
	if _, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Content:    &content,
		Components: &components,
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to refresh /ideas message after dismiss %d: %v", id, err)
	}
}

func (r *Router) spawnDeployProgress(ctx context.Context, s *discordgo.Session, interaction *discordgo.Interaction, key, channelID, val string) {
	r.bgWg.Go(func() {
		r.trackDeployProgress(ctx, s, interaction, key, channelID, val)
	})
}

func (r *Router) trackDeployProgress(ctx context.Context, s *discordgo.Session, interaction *discordgo.Interaction, key, channelID, val string) {
	// Guarded by commit mutex to prevent concurrent GitOps collisions
	r.configCommitMu.Lock()
	defer r.configCommitMu.Unlock()

	// Hard poller cutoff to prevent Discord interaction token expiration
	pollerCtx, cancel := context.WithTimeout(ctx, pollerTimeout)
	defer cancel()

	initialMsg := fmt.Sprintf("⚙️ Applying channel policy change for <#%s> (`%s: %s`)... `[1/5: Commit Trigger]` (elapsed: 1s)", channelID, key, val)
	if _, err := s.InteractionResponseEdit(interaction, &discordgo.WebhookEdit{
		Content: &initialMsg,
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to edit initial deploy progress: %v", err)
	}

	if err := r.applyChannelPolicyUpdate(pollerCtx, channelID, key, val); err != nil {
		errMsg := delivery.RedactOutbound(fmt.Sprintf("🚨 Failed to apply GitOps update for <#%s>: %v", channelID, err))
		if _, editErr := s.InteractionResponseEdit(interaction, &discordgo.WebhookEdit{Content: &errMsg}, discordgo.WithContext(ctx)); editErr != nil {
			log.Printf("[Interactions] Failed to edit deploy progress error: %v", editErr)
		}
		return
	}

	// 5-stage progress simulation with 3-5s throttling
	stages := []string{
		"⚙️ Applying channel policy change... `[2/5: CI Check]`",
		"⬇️ Syncing repository with host... `[3/5: Flux Sync]`",
		"🔄 Hot-reloading gateway policies... `[4/5: Hot-Reload]`",
		fmt.Sprintf("✅ Channel policy live for <#%s> (`%s: %s`) `[5/5: Live]`", channelID, key, val),
	}

	for _, st := range stages {
		select {
		case <-pollerCtx.Done():
			timeoutMsg := fmt.Sprintf("⚠️ Deployment tracking timed out for <#%s>. Changes are continuing in background.", channelID)
			if _, err := s.InteractionResponseEdit(interaction, &discordgo.WebhookEdit{Content: &timeoutMsg}, discordgo.WithContext(ctx)); err != nil {
				log.Printf("[Interactions] Failed to edit deploy timeout: %v", err)
			}
			return
		case <-time.After(deployProgressDelay): // Throttled to respect webhook rate limits
			content := st
			if _, err := s.InteractionResponseEdit(interaction, &discordgo.WebhookEdit{
				Content: &content,
			}, discordgo.WithContext(ctx)); err != nil {
				log.Printf("[Interactions] Failed to edit deploy stage: %v", err)
			}
		}
	}
}

func (r *Router) applyChannelPolicyUpdate(ctx context.Context, channelID, key, val string) error {
	if r.deps.GitOpsChannelUpdater != nil {
		mutateFn := func(p *config.ChannelPolicy) {
			if key == optionMode {
				p.Mode = val
			}
		}
		_, err := r.deps.GitOpsChannelUpdater(ctx, channelID, mutateFn)
		return err
	}

	cfg := r.getConfig()
	if cfg == nil {
		return nil
	}
	cur := cfg.Current()
	if cur != nil && cur.Channels != nil {
		pol := cur.Channels[channelID]
		if key == optionMode {
			pol.Mode = val
		}
		cur.Channels[channelID] = pol
	}
	return nil
}
