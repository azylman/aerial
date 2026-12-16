package queue

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"
	"golang.org/x/sync/singleflight"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

// ChannelSnapshot holds immutable channel metadata to avoid cross-goroutine pointer races.
type ChannelSnapshot struct {
	ID       string
	GuildID  string
	Name     string
	ParentID string
	IsThread bool
}

var (
	channelCacheMu   sync.RWMutex
	channelCache     = make(map[string]ChannelSnapshot)
	restSingleFlight singleflight.Group
	restCooldownMu   sync.RWMutex
	restCooldown     = make(map[string]time.Time)
)

func isRESTInCooldown(key string) bool {
	restCooldownMu.RLock()
	expiry, exists := restCooldown[key]
	restCooldownMu.RUnlock()
	return exists && time.Now().Before(expiry)
}

func setRESTCooldown(key string, duration time.Duration) {
	restCooldownMu.Lock()
	defer restCooldownMu.Unlock()
	if len(restCooldown) > 128 {
		now := time.Now()
		for k, exp := range restCooldown {
			if now.After(exp) {
				delete(restCooldown, k)
			}
		}
	}
	restCooldown[key] = time.Now().Add(duration)
}

// CacheDiscordChannel stores an immutable snapshot of a discordgo.Channel.
func CacheDiscordChannel(ch *discordgo.Channel) {
	if ch == nil || ch.ID == "" {
		return
	}
	channelCacheMu.Lock()
	defer channelCacheMu.Unlock()
	guildID := ch.GuildID
	if guildID == "" && ch.ParentID != "" {
		if parentSnap, ok := channelCache[ch.ParentID]; ok {
			guildID = parentSnap.GuildID
		}
	}
	channelCache[ch.ID] = ChannelSnapshot{ID: ch.ID, GuildID: guildID, Name: ch.Name, ParentID: ch.ParentID, IsThread: ch.IsThread()}
}

// InvalidateChannelCache removes a channel from the internal cache.
func InvalidateChannelCache(channelID string) {
	channelCacheMu.Lock()
	delete(channelCache, channelID)
	channelCacheMu.Unlock()
}

// GetCachedChannel returns a cached channel snapshot if available.
func GetCachedChannel(channelID string) (ChannelSnapshot, bool) {
	channelCacheMu.RLock()
	snap, ok := channelCache[channelID]
	channelCacheMu.RUnlock()
	return snap, ok
}

func fetchAndCacheRESTChannel(s *discordgo.Session, channelID string) (ChannelSnapshot, bool) {
	if s.Token == "" || !discordutil.IsSnowflake(channelID) {
		return ChannelSnapshot{}, false
	}
	res, err, _ := restSingleFlight.Do(channelID, func() (any, error) { return s.Channel(channelID) })
	if err != nil {
		return ChannelSnapshot{}, false
	}
	ch, ok := res.(*discordgo.Channel)
	if !ok || ch == nil {
		return ChannelSnapshot{}, false
	}
	CacheDiscordChannel(ch)
	if s.State != nil {
		if err := s.State.ChannelAdd(ch); err != nil {
			log.Printf("[Queue] Notice: channel state cache update: %v", err)
		}
	}
	return GetCachedChannel(channelID)
}

func resolveChannelSnapshot(s *discordgo.Session, channelID string) (ChannelSnapshot, bool) {
	if channelID == "" {
		return ChannelSnapshot{}, false
	}
	if snap, ok := GetCachedChannel(channelID); ok {
		return snap, true
	}
	if s == nil {
		return ChannelSnapshot{}, false
	}
	if s.State != nil {
		if ch, err := s.State.Channel(channelID); err == nil && ch != nil {
			CacheDiscordChannel(ch)
			return GetCachedChannel(channelID)
		}
	}
	return fetchAndCacheRESTChannel(s, channelID)
}

// ResolveChannelAndThread resolves a Discord channel or thread to its effective channel ID,
// effective channel name, thread boolean flag, and thread name (if applicable).
func ResolveChannelAndThread(s *discordgo.Session, channelID string) (string, string, bool, string) {
	if channelID == "" {
		return "", "", false, ""
	}
	snap, ok := resolveChannelSnapshot(s, channelID)
	if !ok {
		return channelID, "", false, ""
	}
	if snap.IsThread {
		if snap.ParentID != "" {
			parentSnap, _ := resolveChannelSnapshot(s, snap.ParentID)
			return snap.ParentID, parentSnap.Name, true, snap.Name
		}
		return snap.ID, snap.Name, true, snap.Name
	}
	return snap.ID, snap.Name, false, ""
}

// ResolveEffectiveChannel resolves a Discord channel or thread to its effective channel ID and name.
func ResolveEffectiveChannel(s *discordgo.Session, channelID string) (string, string, bool) {
	effID, effName, isThread, _ := ResolveChannelAndThread(s, channelID)
	return effID, effName, isThread
}

var guildMemberFetcher = func(sess *discordgo.Session, guildID string, userID string) (*discordgo.Member, error) {
	if sess == nil || (sess.Client == nil && sess.Token == "") {
		return nil, oops.In(errDomain).Errorf("uninitialized test session")
	}
	return sess.GuildMember(guildID, userID)
}

var botUserFetcher = func(sess *discordgo.Session) (*discordgo.User, error) {
	return sess.User("@me")
}

// ResolveBotUserID returns the bot's Discord user ID from session state, lazily
// fetching User("@me") via REST when state.User is nil and REST is configured.
func ResolveBotUserID(sess *discordgo.Session) string {
	if sess == nil || sess.State == nil {
		return ""
	}
	sess.State.RLock()
	u := sess.State.User
	sess.State.RUnlock()
	if u != nil {
		return u.ID
	}
	if sess.Token == "" || sess.Client == nil {
		return ""
	}
	sfKey := fmt.Sprintf("bot_user:%p", sess)
	if isRESTInCooldown(sfKey) {
		return ""
	}
	res, sfErr, _ := restSingleFlight.Do(sfKey, func() (any, error) {
		fetched, err := botUserFetcher(sess)
		if err != nil {
			return nil, err
		}
		if fetched == nil {
			return nil, oops.In(errDomain).Errorf("empty bot user response")
		}
		sess.State.Lock()
		if sess.State.User == nil {
			sess.State.User = fetched
		} else {
			fetched = sess.State.User
		}
		sess.State.Unlock()
		return fetched.ID, nil
	})
	if sfErr != nil {
		setRESTCooldown(sfKey, 30*time.Second)
		return ""
	}
	if id, ok := res.(string); ok {
		return id
	}
	return ""
}

func addNonEmptyRoles(roleSet map[string]bool, roles []string) {
	for _, rID := range roles {
		if rID != "" {
			roleSet[rID] = true
		}
	}
}

func isBotNamedRole(r *discordgo.Role, botUsername string) bool {
	if r == nil || botUsername == "" {
		return false
	}
	return strings.EqualFold(r.Name, botUsername)
}

type stateGuildSnapshot struct {
	id          string
	roles       []*discordgo.Role
	memberRoles []string
	hasMember   bool
}

func snapshotStateGuildsAndBotUsername(sess *discordgo.Session, guildID, botUserID string) ([]stateGuildSnapshot, string) {
	sess.State.RLock()
	defer sess.State.RUnlock()

	botUsername := ""
	if sess.State.User != nil {
		botUsername = sess.State.User.Username
	}
	var sourceGuilds []*discordgo.Guild
	if guildID != "" {
		for _, g := range sess.State.Guilds {
			if g != nil && g.ID == guildID {
				sourceGuilds = []*discordgo.Guild{g}
				break
			}
		}
	} else {
		sourceGuilds = sess.State.Guilds
	}
	snapshots := make([]stateGuildSnapshot, 0, len(sourceGuilds))
	for _, g := range sourceGuilds {
		if g == nil {
			continue
		}
		snap := stateGuildSnapshot{
			id:    g.ID,
			roles: append([]*discordgo.Role(nil), g.Roles...),
		}
		if botUserID != "" {
			for _, m := range g.Members {
				if m != nil && m.User != nil && m.User.ID == botUserID {
					snap.hasMember = true
					snap.memberRoles = append([]string(nil), m.Roles...)
					break
				}
			}
		}
		snapshots = append(snapshots, snap)
	}
	return snapshots, botUsername
}

func collectStateBotRoles(guilds []stateGuildSnapshot, botUsername string, roleSet map[string]bool) bool {
	foundMemberInState := false
	for _, g := range guilds {
		if g.hasMember {
			foundMemberInState = true
			addNonEmptyRoles(roleSet, g.memberRoles)
		}
		for _, r := range g.roles {
			if isBotNamedRole(r, botUsername) {
				roleSet[r.ID] = true
			}
		}
	}
	return foundMemberInState
}

func fetchAndCacheBotMemberRoles(sess *discordgo.Session, guildID, botUserID string, roleSet map[string]bool) {
	if botUserID == "" || guildID == "" || sess == nil {
		return
	}
	sfKey := fmt.Sprintf("bot_member:%s:%s", guildID, botUserID)
	if isRESTInCooldown(sfKey) {
		return
	}
	res, sfErr, _ := restSingleFlight.Do(sfKey, func() (any, error) {
		m, err := guildMemberFetcher(sess, guildID, botUserID)
		if err != nil || m == nil {
			return nil, err
		}
		if m.GuildID == "" {
			m.GuildID = guildID
		}
		roles := append([]string(nil), m.Roles...)
		if m.User != nil && sess.State != nil {
			if _, gErr := sess.State.Guild(guildID); gErr != nil {
				if addErr := sess.State.GuildAdd(&discordgo.Guild{ID: guildID}); addErr != nil {
					_ = addErr
				}
			}
			if err := sess.State.MemberAdd(m); err != nil {
				// best effort state cache update
				_ = err
			}
		}
		return roles, nil
	})
	if sfErr != nil {
		setRESTCooldown(sfKey, 30*time.Second)
		return
	}
	if fetchedRoles, ok := res.([]string); ok {
		addNonEmptyRoles(roleSet, fetchedRoles)
	}
}

// ResolveBotRoleIDs returns all role IDs associated with the bot in the given guild.
func ResolveBotRoleIDs(sess *discordgo.Session, guildID string, botUserID string) []string {
	if sess == nil || sess.State == nil {
		return nil
	}
	roleSet := make(map[string]bool)
	guilds, botUsername := snapshotStateGuildsAndBotUsername(sess, guildID, botUserID)
	foundMemberInState := collectStateBotRoles(guilds, botUsername, roleSet)
	if !foundMemberInState {
		fetchAndCacheBotMemberRoles(sess, guildID, botUserID, roleSet)
	}

	res := make([]string, 0, len(roleSet))
	for rID := range roleSet {
		res = append(res, rID)
	}
	sort.Strings(res)
	return res
}

func sessionBotNames(sess *discordgo.Session) (username, globalName string) {
	if sess == nil || sess.State == nil {
		return "", ""
	}
	sess.State.RLock()
	defer sess.State.RUnlock()
	if sess.State.User == nil {
		return "", ""
	}
	return strings.TrimSpace(sess.State.User.Username), strings.TrimSpace(sess.State.User.GlobalName)
}

// ResolveBotAliases returns deduplicated lowercase wake aliases derived from the
// bot's Discord identity (Username, GlobalName) and any configured identifiers
// (such as bot_id or agent name). It never falls back to a hardcoded bot name.
func ResolveBotAliases(sess *discordgo.Session, configuredNames ...string) []string {
	username, globalName := sessionBotNames(sess)
	raw := make([]string, 0, 2+len(configuredNames))
	raw = append(raw, username, globalName)
	raw = append(raw, configuredNames...)

	seen := make(map[string]struct{}, len(raw))
	aliases := make([]string, 0, len(raw))
	for _, name := range raw {
		trimmed := strings.ToLower(strings.TrimSpace(name))
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		aliases = append(aliases, trimmed)
	}
	return aliases
}

// ResolveBotDisplayName returns the preferred human-readable name for the bot,
// preferring the hydrated Discord username/global name before configured identifiers.
func ResolveBotDisplayName(sess *discordgo.Session, configuredNames ...string) string {
	username, globalName := sessionBotNames(sess)
	if username != "" {
		return username
	}
	if globalName != "" {
		return globalName
	}
	for _, name := range configuredNames {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func isTier1Wake(m db.Message, botUserID string, botRoleIDs, botAliases []string) bool {
	if m.AuthorID == httpClientAuthorID {
		return true
	}
	mentionIDs := append(slices.Clone(m.MentionUserIDs), m.MentionRoleIDs...)
	candidates := append(slices.Clone(m.Mentions), m.ReplyingToAuthor)
	var rawContent string
	if !m.HasStructuredFields() {
		rawContent = m.Content
	}
	if matchesWakeIdentity(rawContent, mentionIDs, botRoleIDs, botUserID, botAliases) {
		return true
	}
	for _, text := range candidates {
		if matchesMentionOrAuthor(text, botUserID, botRoleIDs, botAliases) {
			return true
		}
	}
	return false
}

func isNonUnknownTarget(raw string) bool {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.Trim(raw, "\"'")), "@"))
	return trimmed != "" && !strings.EqualFold(trimmed, "unknown")
}

func isDirectedAtOther(m db.Message, botUserID string, botRoleIDs, botAliases []string) bool {
	if m.AuthorID == httpClientAuthorID || isTier1Wake(m, botUserID, botRoleIDs, botAliases) {
		return false
	}
	if m.HasStructuredFields() {
		if len(m.MentionUserIDs) > 0 || len(m.MentionRoleIDs) > 0 {
			return true
		}
		for _, mention := range m.Mentions {
			if strings.TrimSpace(mention) != "" {
				return true
			}
		}
		return isNonUnknownTarget(m.ReplyingToAuthor)
	}

	if !strings.Contains(m.Content, "<USER_REQUEST>") && strings.Contains(m.Content, "<@") {
		return true
	}
	return false
}

func matchesMentionOrAuthor(text, botID string, roleIDs, aliases []string) bool {
	normalized := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.Trim(text, "\"'")), "@"))
	if normalized == "" {
		return false
	}
	for _, a := range aliases {
		if trimmed := strings.TrimSpace(a); trimmed != "" && strings.EqualFold(normalized, trimmed) {
			return true
		}
	}
	if trimmed := strings.TrimSpace(botID); trimmed != "" && normalized == trimmed {
		return true
	}
	for _, rID := range roleIDs {
		if trimmed := strings.TrimSpace(rID); trimmed != "" && normalized == trimmed {
			return true
		}
	}
	return false
}

func hasRoleOrAliasOverlap(mentionIDs, roleIDs, aliases []string) bool {
	for _, rID := range roleIDs {
		if rID != "" && (slices.Contains(mentionIDs, rID) || slices.Contains(aliases, rID)) {
			return true
		}
	}
	for _, a := range aliases {
		if a != "" && (slices.Contains(roleIDs, a) || slices.Contains(mentionIDs, a)) {
			return true
		}
	}
	return false
}

func matchesRawContentMentions(content string, roleIDs []string, botID string, aliases []string) bool {
	if content == "" || strings.Contains(content, "<USER_REQUEST>") {
		return false
	}
	if botID != "" && (strings.Contains(content, "<@"+botID+">") || strings.Contains(content, "<@!"+botID+">")) {
		return true
	}
	for _, rID := range roleIDs {
		if rID != "" && strings.Contains(content, "<@&"+rID+">") {
			return true
		}
	}
	contentLower := strings.ToLower(content)
	for _, a := range aliases {
		if strings.Contains(contentLower, "<@"+a) || strings.Contains(contentLower, "<@!"+a) {
			return true
		}
	}
	return false
}

func matchesWakeIdentity(content string, mentionIDs, roleIDs []string, botID string, aliases []string) bool {
	if botID != "" && slices.Contains(mentionIDs, botID) {
		return true
	}
	if hasRoleOrAliasOverlap(mentionIDs, roleIDs, aliases) {
		return true
	}
	return matchesRawContentMentions(content, roleIDs, botID, aliases)
}

// FormatThreadTitle formats the thread title for a thread trigger, clamped to at most 100 runes.
// Inputs are redacted before clamping so a secret straddling the limit cannot leave a fragment.
func FormatThreadTitle(titlePrefix, prompt string, now time.Time) string {
	titlePrefix, prompt = delivery.RedactOutbound(titlePrefix), delivery.RedactOutbound(prompt)
	dateStr := now.Format("Jan 02, 2006")
	trimmed := strings.TrimSpace(titlePrefix)
	var title string
	switch {
	case trimmed != "":
		title = fmt.Sprintf("%s – %s", trimmed, dateStr)
	case strings.TrimSpace(prompt) != "":
		clean := db.CleanTaskSummary(prompt)
		title = fmt.Sprintf("%s – %s", clean, dateStr)
	default:
		title = "Scheduled Routine – " + dateStr
	}
	runes := []rune(title)
	if len(runes) > 100 {
		runes = append(runes[:97], []rune("...")...)
	}
	return string(runes)
}

// ShouldCreateThread determines whether a new public Discord thread should be created.
func ShouldCreateThread(isAlreadyThread bool, channelMode string) bool {
	return !isAlreadyThread && strings.ToLower(strings.TrimSpace(channelMode)) != "channel"
}

// IsBuildCompletionPrompt reports whether prompt represents a Continuous Delivery deployment
// or Vanadis build completion notice.
func IsBuildCompletionPrompt(prompt string) bool {
	if strings.Contains(prompt, "Continuous Delivery deployment completed for job") {
		return true
	}
	if strings.Contains(prompt, "Vanadis build ") && strings.Contains(prompt, " completed") {
		return true
	}
	pLower := strings.ToLower(prompt)
	return strings.Contains(pLower, "continuous delivery deployment completed for job") ||
		(strings.Contains(pLower, "vanadis build ") && strings.Contains(pLower, " completed"))
}

func (p *WorkerPool) redirectChannelIfNoProgressCardsWithSession(sess *discordgo.Session, channelID string) string {
	if p == nil || channelID == "" {
		return channelID
	}
	if sess == nil {
		sess = p.getDiscordSession()
	}
	effID, effName, _, _ := ResolveChannelAndThread(sess, channelID)
	policy := p.resolveChannelPolicy(effID, effName)
	if !policy.NoProgressCards && channelID != effID && channelID != "" {
		if targetPolicy := p.resolveChannelPolicy(channelID, ""); targetPolicy.NoProgressCards {
			policy.NoProgressCards = true
		}
	}
	if !policy.NoProgressCards {
		return channelID
	}
	sysChan := p.systemChannel()
	if sysChan == "" {
		return channelID
	}
	if sysChanID, err := p.ResolveChannelID(sysChan); err == nil && sysChanID != "" && discordutil.IsSnowflake(sysChanID) {
		return sysChanID
	}
	return channelID
}

// RedirectChannelIfNoProgressCards redirects channelID to the configured system channel snowflake
// if the target channel or its parent channel has NoProgressCards enabled.
func (p *WorkerPool) RedirectChannelIfNoProgressCards(channelID string) string {
	return p.redirectChannelIfNoProgressCardsWithSession(nil, channelID)
}

// RedirectBuildPrompt redirects channelID to the configured system channel if prompt is a build
// or deployment completion notice and the channel's policy has NoProgressCards set.
func (p *WorkerPool) RedirectBuildPrompt(channelID, prompt string) string {
	if !IsBuildCompletionPrompt(prompt) {
		return channelID
	}
	return p.RedirectChannelIfNoProgressCards(channelID)
}

// ResolveTargetThread resolves a target Discord thread for a prompt, auto-creating a thread
// if channel policy permits and the target is not already a thread.
func (p *WorkerPool) ResolveTargetThread(channelID, title, prompt string, now time.Time) string {
	if p == nil || channelID == "" {
		return channelID
	}
	channelID = p.RedirectBuildPrompt(channelID, prompt)
	sess := p.getDiscordSession()
	snap, ok := resolveChannelSnapshot(sess, channelID)
	var policy config.ChannelPolicy
	if p.cfg.ResolveChannelPolicy != nil {
		policy = p.cfg.ResolveChannelPolicy(channelID, snap.Name)
	} else {
		policy = config.ActiveConfig().ResolveChannelPolicy(channelID, snap.Name)
	}
	if !ShouldCreateThread(ok && snap.IsThread, policy.Mode) {
		return channelID
	}
	threadTitle := FormatThreadTitle(title, prompt, now)
	if p.createThreadFn != nil {
		if tid, err := p.createThreadFn(channelID, threadTitle); err == nil && tid != "" {
			return tid
		}
		return channelID
	}
	if sess != nil && sess.Token != "" {
		if ch, err := delivery.StartThread(sess, channelID, threadTitle); err == nil && ch != nil && ch.ID != "" {
			CacheDiscordChannel(ch)
			return ch.ID
		}
	}
	return channelID
}
