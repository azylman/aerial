package widget

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

const errDomain = "vanadis-restate.widget"

const (
	configCacheTTL         = 1 * time.Minute
	channelResolveCacheTTL = 5 * time.Minute
)

// DiscordWidgetSender is the Discord REST surface DeliverDirectMessageWithAgent sends through.
type DiscordWidgetSender interface {
	ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error)
}

type cachedResolvedChannel struct {
	id        string
	expiresAt time.Time
}

type cachedChannelMeta struct {
	ch        *discordgo.Channel
	expiresAt time.Time
}

type cachedConfigEntry struct {
	cfg    *rawConfigFile
	readAt time.Time
}

// DiscordWidgetDeliverer sends agent direct messages and resolves build threads directly via Discord REST.
type DiscordWidgetDeliverer struct {
	session               *discordgo.Session
	agentSenders          map[string]DiscordWidgetSender
	configPath            string
	nowFn                 func() time.Time
	channelPolicyResolver func(channelID string) (noBuildUpdates bool, systemChannel string)
	channelResolver       func(nameOrID string) (string, error)

	configMu      sync.RWMutex
	cachedConfigs map[string]cachedConfigEntry

	resolvedMu       sync.RWMutex
	resolvedChannels map[string]cachedResolvedChannel

	channelMetaMu    sync.RWMutex
	channelMetaCache map[string]cachedChannelMeta

	channelLocks sync.Map
}

// normalizeRunnerAgent lowercases and trims a runner's AGENT_NAME, mapping "" to the default agent.
func normalizeRunnerAgent(agent string) string {
	clean := strings.ToLower(strings.TrimSpace(agent))
	if clean == "" {
		return defaultAgent
	}
	return clean
}

// discoverAgentTokens loads every DISCORD_TOKEN_<AGENT> entry from environ, then keys the plain
// DISCORD_TOKEN (or DISCORD_BOT_TOKEN) under the runner's own normalized agent unless an explicit
// entry exists. environ uses os.Environ's KEY=VALUE form; the caller owns reading the process env.
func discoverAgentTokens(runnerAgent string, environ []string) map[string]string {
	tokens := discordutil.AgentTokensFromEnv(environ)
	owner := normalizeRunnerAgent(runnerAgent)
	if _, ok := tokens[owner]; ok {
		return tokens
	}
	plain := make(map[string]string)
	for _, env := range environ {
		key, rawVal, ok := strings.Cut(env, "=")
		if ok && (key == "DISCORD_TOKEN" || key == "DISCORD_BOT_TOKEN") {
			if val := strings.TrimSpace(rawVal); val != "" {
				plain[key] = val
			}
		}
	}
	if t := plain["DISCORD_TOKEN"]; t != "" {
		tokens[owner] = t
	} else if t := plain["DISCORD_BOT_TOKEN"]; t != "" {
		tokens[owner] = t
	}
	return tokens
}

// NewDiscordWidgetDeliverer constructs a DiscordWidgetDeliverer for the runner agent agentName.
// The explicit token (or DISCORD_TOKEN in environ) is keyed under the normalized agentName and
// becomes the deliverer's default session; DISCORD_TOKEN_<AGENT> entries in environ stay available
// per agent. configPath is the channel-policy config.yaml; empty disables channel policy lookups.
func NewDiscordWidgetDeliverer(agentName, token string, environ []string, configPath string) (*DiscordWidgetDeliverer, error) {
	owner := normalizeRunnerAgent(agentName)
	tokens := discoverAgentTokens(owner, environ)
	cleanToken := strings.TrimSpace(token)
	if cleanToken != "" {
		tokens[owner] = cleanToken
	}
	cfgPath := strings.TrimSpace(configPath)

	agentSenders := make(map[string]DiscordWidgetSender)
	var defaultSess *discordgo.Session
	for agent, tok := range tokens {
		botToken := tok
		if !strings.HasPrefix(botToken, "Bot ") {
			botToken = "Bot " + botToken
		}
		sess, err := discordgo.New(botToken)
		if err != nil {
			continue
		}
		agentSenders[agent] = sess
		if agent == owner {
			defaultSess = sess
		}
	}

	return &DiscordWidgetDeliverer{
		session:          defaultSess,
		agentSenders:     agentSenders,
		configPath:       cfgPath,
		cachedConfigs:    make(map[string]cachedConfigEntry),
		resolvedChannels: make(map[string]cachedResolvedChannel),
		channelMetaCache: make(map[string]cachedChannelMeta),
	}, nil
}

// configPathForAgent resolves the config path for the requested agent:
// empty or default agent ("aerial") returns d.configPath; other agents probe
// services/<agent>/config.yaml next to configPath, falling back to d.configPath.
func (d *DiscordWidgetDeliverer) configPathForAgent(agent string) string {
	if d == nil || d.configPath == "" {
		return ""
	}
	cleanAgent := normalizeRunnerAgent(agent)
	if cleanAgent == defaultAgent {
		return d.configPath
	}
	agentCfgPath := filepath.Join(filepath.Dir(d.configPath), "services", cleanAgent, "config.yaml")
	info, err := os.Stat(agentCfgPath)
	if err == nil && !info.IsDir() && info.Size() > 0 {
		return agentCfgPath
	}
	return d.configPath
}

// sessionForAgent returns the *discordgo.Session for the requested agent from
// agentSenders if present, falling back to d.session.
func (d *DiscordWidgetDeliverer) sessionForAgent(agent string) *discordgo.Session {
	if d == nil {
		return nil
	}
	clean := normalizeRunnerAgent(agent)
	d.configMu.RLock()
	s, ok := d.agentSenders[clean]
	d.configMu.RUnlock()
	if ok && !isNilSender(s) {
		if sess, ok := s.(*discordgo.Session); ok && sess != nil {
			return sess
		}
	}
	return d.session
}

// ErrNoSenderForAgent means no Discord sender is configured for the requested agent. Delivery never
// falls back to another agent's bot; callers surface it so the Restate step retries loudly.
var ErrNoSenderForAgent = errors.New("no discord sender configured for agent")

// senderForAgent returns the sender keyed under agent ("" is the default agent), or
// ErrNoSenderForAgent. It never substitutes another agent's sender.
func (d *DiscordWidgetDeliverer) senderForAgent(agent string) (DiscordWidgetSender, error) {
	clean := strings.ToLower(strings.TrimSpace(agent))
	if clean == "" {
		clean = defaultAgent
	}
	if d == nil {
		return nil, oops.In(errDomain).Errorf("%w %q", ErrNoSenderForAgent, clean)
	}
	d.configMu.RLock()
	s, ok := d.agentSenders[clean]
	d.configMu.RUnlock()
	if !ok || isNilSender(s) {
		return nil, oops.In(errDomain).Errorf("%w %q", ErrNoSenderForAgent, clean)
	}
	return s, nil
}

const (
	statusCoding       = "coding"
	statusCIFailed     = "ci_failed"
	statusConflict     = "conflict"
	statusDeployFailed = "deploy_failed"
	statusError        = "error"
	statusClosed       = "closed"
	statusPaused       = "paused"
	statusStalled      = "stalled"
	statusPending      = "pending"
)

type channelConfigData struct {
	NoProgressCards bool   `yaml:"no_progress_cards"`
	Mode            string `yaml:"mode"`
}

type rawConfigFile struct {
	SystemChannel string                       `yaml:"system_channel"`
	Channels      map[string]channelConfigData `yaml:"channels"`
}

func matchChannelPolicy(key string, channels map[string]channelConfigData) bool {
	clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(key), "#"))
	if clean == "" {
		return false
	}
	for k, v := range channels {
		if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(k), "#")) == clean {
			return v.NoProgressCards
		}
	}
	return false
}

func (d *DiscordWidgetDeliverer) getCachedChannelMeta(channelID string, now time.Time) (*discordgo.Channel, bool) {
	d.channelMetaMu.RLock()
	defer d.channelMetaMu.RUnlock()
	if d.channelMetaCache == nil {
		return nil, false
	}
	entry, ok := d.channelMetaCache[channelID]
	if !ok || now.After(entry.expiresAt) {
		return nil, false
	}
	return entry.ch, true
}

func (d *DiscordWidgetDeliverer) setCachedChannelMeta(channelID string, ch *discordgo.Channel, now time.Time) {
	d.channelMetaMu.Lock()
	defer d.channelMetaMu.Unlock()
	if d.channelMetaCache == nil {
		d.channelMetaCache = make(map[string]cachedChannelMeta)
	}
	d.channelMetaCache[channelID] = cachedChannelMeta{
		ch:        ch,
		expiresAt: now.Add(channelResolveCacheTTL),
	}
}

func (d *DiscordWidgetDeliverer) lookupSessionChannel(agent, channelID string) *discordgo.Channel {
	sess := d.sessionForAgent(agent)
	if sess == nil {
		return nil
	}
	if sess.State != nil {
		if ch, err := sess.State.Channel(channelID); err == nil && ch != nil {
			return ch
		}
	}
	if ch, err := sess.Channel(channelID); err == nil && ch != nil {
		return ch
	}
	return nil
}

func (d *DiscordWidgetDeliverer) findChannel(agent, channelID string, now ...time.Time) *discordgo.Channel {
	currentTime := d.now()
	if len(now) > 0 && !now[0].IsZero() {
		currentTime = now[0]
	}
	if cachedCh, ok := d.getCachedChannelMeta(channelID, currentTime); ok {
		return cachedCh
	}
	ch := d.lookupSessionChannel(agent, channelID)
	d.setCachedChannelMeta(channelID, ch, currentTime)
	return ch
}

func (d *DiscordWidgetDeliverer) checkNoProgressCards(agent, channelID string, channels map[string]channelConfigData, now ...time.Time) bool {
	if matchChannelPolicy(channelID, channels) {
		return true
	}
	ch := d.findChannel(agent, channelID, now...)
	if ch == nil {
		return false
	}
	if matchChannelPolicy(ch.Name, channels) || matchChannelPolicy(ch.ID, channels) {
		return true
	}
	if !ch.IsThread() || ch.ParentID == "" {
		return false
	}
	if matchChannelPolicy(ch.ParentID, channels) {
		return true
	}
	parentCh := d.findChannel(agent, ch.ParentID, now...)
	if parentCh != nil && (matchChannelPolicy(parentCh.Name, channels) || matchChannelPolicy(parentCh.ID, channels)) {
		return true
	}
	return false
}

func (d *DiscordWidgetDeliverer) now() time.Time {
	if d != nil && d.nowFn != nil {
		return d.nowFn()
	}
	return time.Now()
}

func (d *DiscordWidgetDeliverer) getCachedChannelID(target string, now time.Time) (string, bool) {
	d.resolvedMu.RLock()
	defer d.resolvedMu.RUnlock()
	if d.resolvedChannels == nil {
		return "", false
	}
	entry, ok := d.resolvedChannels[target]
	if !ok || now.After(entry.expiresAt) {
		return "", false
	}
	return entry.id, true
}

func (d *DiscordWidgetDeliverer) setCachedChannelID(target, id string, now time.Time) {
	d.resolvedMu.Lock()
	defer d.resolvedMu.Unlock()
	if d.resolvedChannels == nil {
		d.resolvedChannels = make(map[string]cachedResolvedChannel)
	}
	d.resolvedChannels[target] = cachedResolvedChannel{
		id:        id,
		expiresAt: now.Add(channelResolveCacheTTL),
	}
}

func (d *DiscordWidgetDeliverer) resolveChannelID(agent, targetNameOrID, fallback string, now ...time.Time) string {
	target := strings.TrimSpace(targetNameOrID)
	target = strings.TrimPrefix(target, "#")
	if target == "" {
		return fallback
	}
	if discordutil.IsSnowflake(strings.TrimSpace(target)) {
		return target
	}
	currentTime := d.now()
	if len(now) > 0 && !now[0].IsZero() {
		currentTime = now[0]
	}
	cacheKey := normalizeRunnerAgent(agent) + ":" + target
	if cachedID, ok := d.getCachedChannelID(cacheKey, currentTime); ok {
		return cachedID
	}
	if d.channelResolver != nil {
		if id, err := d.channelResolver(target); err == nil && discordutil.IsSnowflake(strings.TrimSpace(id)) {
			d.setCachedChannelID(cacheKey, id, currentTime)
			return id
		}
		return fallback
	}
	if id := d.resolveGuildChannelID(agent, target); id != "" {
		d.setCachedChannelID(cacheKey, id, currentTime)
		return id
	}
	return fallback
}

func (d *DiscordWidgetDeliverer) resolveGuildChannelID(agent, target string) string {
	sess := d.sessionForAgent(agent)
	if sess == nil {
		return ""
	}
	if sess.State != nil {
		for _, g := range sess.State.Guilds {
			for _, ch := range g.Channels {
				if strings.EqualFold(ch.Name, target) {
					return ch.ID
				}
			}
		}
	}
	userGuilds, err := sess.UserGuilds(100, "", "", false)
	if err != nil {
		return ""
	}
	for _, g := range userGuilds {
		channels, err := sess.GuildChannels(g.ID)
		if err != nil {
			continue
		}
		for _, ch := range channels {
			if strings.EqualFold(ch.Name, target) {
				return ch.ID
			}
		}
	}
	return ""
}

func (d *DiscordWidgetDeliverer) loadConfigFile(cfgPath string, now time.Time) *rawConfigFile {
	d.configMu.Lock()
	defer d.configMu.Unlock()

	if cfgPath == "" {
		return nil
	}

	if d.cachedConfigs == nil {
		d.cachedConfigs = make(map[string]cachedConfigEntry)
	}

	if entry, ok := d.cachedConfigs[cfgPath]; ok && now.Sub(entry.readAt) < configCacheTTL && entry.cfg != nil {
		return entry.cfg
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil
	}

	var cfg rawConfigFile
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil
	}

	d.cachedConfigs[cfgPath] = cachedConfigEntry{
		cfg:    &cfg,
		readAt: now,
	}
	return &cfg
}

func (d *DiscordWidgetDeliverer) redirectChannelIfNoProgressCards(agent, channelID string, now ...time.Time) string {
	if strings.TrimSpace(channelID) == "" {
		return channelID
	}
	currentTime := d.now()
	if len(now) > 0 && !now[0].IsZero() {
		currentTime = now[0]
	}
	if d.channelPolicyResolver != nil {
		noBuild, sysChan := d.channelPolicyResolver(channelID)
		if !noBuild || sysChan == "" {
			return channelID
		}
		return d.resolveChannelID(agent, sysChan, channelID, currentTime)
	}

	cfgPath := d.configPathForAgent(agent)
	cfg := d.loadConfigFile(cfgPath, currentTime)
	if cfg == nil {
		return channelID
	}

	systemChannel := strings.TrimSpace(cfg.SystemChannel)
	if systemChannel == "" {
		return channelID
	}

	if !d.checkNoProgressCards(agent, channelID, cfg.Channels, currentTime) {
		return channelID
	}

	return d.resolveChannelID(agent, systemChannel, channelID, currentTime)
}

func isNilSender(s DiscordWidgetSender) bool {
	if s == nil {
		return true
	}
	if sess, ok := s.(*discordgo.Session); ok && sess == nil {
		return true
	}
	return false
}

// DeliverDirectMessageWithAgent delivers a direct plain-text channel alert message using the specified agent sender.
func (d *DiscordWidgetDeliverer) DeliverDirectMessageWithAgent(ctx context.Context, agent, channelID, content string) error {
	if d == nil {
		return oops.In(errDomain).New("discord widget deliverer is nil")
	}
	sender, err := d.senderForAgent(agent)
	if err != nil {
		return err
	}

	cleanChannelID := strings.TrimSpace(channelID)
	cleanContent := strings.TrimSpace(content)
	if cleanChannelID == "" || cleanContent == "" {
		return nil
	}

	now := d.now()
	targetChannelID := d.resolveChannelID(agent, d.redirectChannelIfNoProgressCards(agent, cleanChannelID, now), cleanChannelID, now)

	var opts []discordgo.RequestOption
	if ctx != nil {
		opts = append(opts, discordgo.WithContext(ctx))
	}

	lockVal, _ := d.channelLocks.LoadOrStore(targetChannelID, &sync.Mutex{})
	if chLock, ok := lockVal.(*sync.Mutex); ok && chLock != nil {
		chLock.Lock()
		defer chLock.Unlock()
	}

	_, err = sender.ChannelMessageSendComplex(targetChannelID, &discordgo.MessageSend{
		Content:         cleanContent,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, opts...)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to send direct discord message")
	}
	return nil
}

// AccentColor returns the hex color integer for the given status string.
func AccentColor(status string) int {
	return progresscard.AccentColorForStatus(status)
}

func statusBadge(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case statusCoding:
		return progresscard.BadgeActive
	case statusPROpened, statusOpen:
		return progresscard.BadgePR
	default:
		return progresscard.BadgeForStatus(status)
	}
}

// NormalizeRepo returns repo qualified with owner (e.g. "acme/aerial") and
// its short name, the last path segment ("aerial").
func NormalizeRepo(owner, repo string) (fullRepo string, shortRepo string) {
	fullRepo = githubapi.QualifyRepo(owner, repo)
	return fullRepo, fullRepo[strings.LastIndex(fullRepo, "/")+1:]
}

func buildWidgetHeaderText(req ericlient.StatusWidgetRequest) string {
	isBuild := strings.HasPrefix(req.ID, "build-") || len(req.Chunks) > 1 || req.Tier > 0
	if isBuild {
		if trimmedTitle := strings.TrimSpace(req.Title); trimmedTitle != "" {
			return "## " + trimmedTitle
		}
		return "## Vanadis Build"
	}

	prNum := 0
	shortRepo := ""
	if len(req.Chunks) == 1 {
		prNum = req.Chunks[0].PRNumber
		_, shortRepo = NormalizeRepo("", req.Chunks[0].Repo)
	}
	repoTag := shortRepo
	if repoTag == "" {
		repoTag = "aerial"
	}
	if prNum > 0 {
		return fmt.Sprintf("## Pull Request #%d · `%s`\n%s", prNum, repoTag, strings.TrimSpace(req.Title))
	}
	return fmt.Sprintf("## Pull Request · `%s`\n%s", repoTag, strings.TrimSpace(req.Title))
}

func isChunkTerminal(status string) bool {
	norm := strings.ToLower(strings.TrimSpace(status))
	switch norm {
	case statusDeployed, statusCompleted, dispatchStatusSuccess, statusFailed, statusClosed, statusError, statusCancelled, statusMerged, statusSynced:
		return true
	default:
		return false
	}
}

func widgetRowStage(status string) progresscard.Stage {
	norm := strings.ToLower(strings.TrimSpace(status))
	switch norm {
	case statusFailed, statusDeployFailed, statusError:
		return progresscard.StageFailed
	}
	switch widgetChunkStage(status) {
	case widgetStageDone:
		return progresscard.StageDone
	case widgetStageInProgress:
		return progresscard.StageInProgress
	default:
		return progresscard.StagePending
	}
}

func isChunkActiveForRuntime(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case statusRunning, statusCoding, statusPROpened, statusOpen, statusDeploying, statusCIFailed, statusConflict, statusDeployFailed:
		return true
	default:
		return false
	}
}

func buildWidgetChunkStep(owner string, c ericlient.StatusWidgetChunk) progresscard.Step {
	badge := statusBadge(c.Status)
	fullRepo, shortRepo := NormalizeRepo(owner, c.Repo)
	tag := shortRepo
	if c.Mode == chunkModeAction && c.PRNumber == 0 && strings.TrimSpace(c.Repo) == "" {
		tag = ""
	} else if tag == "" {
		tag = "aerial"
	}

	var startedAt, completedAt time.Time
	if !c.StartedAt.IsZero() {
		if isChunkTerminal(c.Status) {
			startedAt = c.StartedAt
			completedAt = c.CompletedAt
			if completedAt.IsZero() {
				completedAt = c.UpdatedAt
			}
		} else if isChunkActiveForRuntime(c.Status) {
			startedAt = c.StartedAt
		}
	}

	var subLines []string
	normStatus := strings.ToLower(strings.TrimSpace(c.Status))
	if (!isChunkTerminal(c.Status) || normStatus == statusFailed || normStatus == statusError) && strings.TrimSpace(c.ActiveStep) != "" {
		subLines = []string{c.ActiveStep}
	}

	step := progresscard.Step{
		Stage:       widgetRowStage(c.Status),
		Badge:       badge,
		Tag:         tag,
		Label:       strings.TrimSpace(c.Title),
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		SubLines:    subLines,
	}
	if c.PRNumber > 0 && fullRepo != "" {
		step.LinkLabel = fmt.Sprintf("PR #%d ↗", c.PRNumber)
		if c.DeployRemediationCount > 0 {
			step.LinkLabel = fmt.Sprintf("PR #%d ↗ (fix #%d)", c.PRNumber, c.DeployRemediationCount)
		}
		step.LinkURL = fmt.Sprintf("https://github.com/%s/pull/%d", fullRepo, c.PRNumber)
	}
	return step
}

func resolveWidgetStartedAt(req ericlient.StatusWidgetRequest) time.Time {
	started := req.StartedAt
	for _, c := range req.Chunks {
		if !c.StartedAt.IsZero() && (started.IsZero() || c.StartedAt.Before(started)) {
			started = c.StartedAt
		}
	}
	return started
}

func isWidgetCompleted(req ericlient.StatusWidgetRequest) bool {
	status := strings.ToLower(strings.TrimSpace(req.Status))
	switch status {
	case statusCancelled:
		return true
	case statusRunning, statusCoding, statusPROpened, statusOpen, statusDeploying, statusPending, statusPaused, statusStalled, "":
		return false
	}

	for _, c := range req.Chunks {
		if !isChunkTerminal(c.Status) {
			return false
		}
	}
	return true
}

func resolveWidgetCompletedAt(req ericlient.StatusWidgetRequest, now time.Time) time.Time {
	var latest time.Time
	for _, c := range req.Chunks {
		end := c.CompletedAt
		if end.IsZero() {
			end = c.UpdatedAt
		}
		if !end.IsZero() && end.After(latest) {
			latest = end
		}
	}
	if !latest.IsZero() {
		return latest
	}
	return now
}
