package env

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

const (
	// MaxRuleFileSizeBytes is the maximum allowed byte length for compiled runtime rules
	// in ~/.gemini/rules/ to prevent silent Antigravity prompt truncation (23 KB hard ceiling).
	MaxRuleFileSizeBytes = 23 * 1024

	// MaxSourceRuleFileSizeBytes is the maximum allowed byte length for source rule files,
	// leaving buffer for YAML frontmatter and header wrapping.
	MaxSourceRuleFileSizeBytes = 23040
)

// RuleTarget specifies the destination execution environment for compiled rules.
type RuleTarget string

const (
	TargetDiscord   RuleTarget = "discord"
	TargetVoice     RuleTarget = "voice"
	TargetEphemeral RuleTarget = "ephemeral"
)

var (
	allRuntimeTargets = []RuleTarget{TargetDiscord, TargetVoice, TargetEphemeral}

	systemRulesMu       sync.Mutex
	renameRulesDir      = os.Rename
	symlinkRuntimeAsset = os.Symlink

	// DefaultAerialRulesPaths specifies standard search roots for aerial system rules in priority order.
	DefaultAerialRulesPaths = []string{
		"/share/aerial/rules", "./rules", "../rules", "/app/rules", "../../rules", "../../../rules",
	}

	// DefaultConfigRulesPaths specifies standard search roots for aerial-config user rules in priority order.
	DefaultConfigRulesPaths = []string{
		"/share/aerial-config/rules", "./aerial-config/rules", "../aerial-config/rules", "../../aerial-config/rules", "../../../aerial-config/rules",
	}
)

type ruleSourceFile struct {
	path     string
	filename string
	content  string
	prefix   string
}

// resolveDir checks the configured path and fallback candidates for an existing directory.
func resolveDir(configured string, candidates []string) string {
	if configured != "" {
		if fi, err := os.Stat(configured); err == nil && fi.IsDir() {
			return configured
		}
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			return c
		}
	}
	return configured
}

// discoverRuleFiles collects .md files from a subfolder (e.g. "common" or target) in lexical order.
func discoverRuleFiles(dir, subfolder, prefix string) ([]ruleSourceFile, error) {
	if dir == "" {
		return nil, nil
	}
	targetDir := filepath.Join(dir, subfolder)
	fi, statErr := os.Stat(targetDir)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return nil, nil
		}
		return nil, oops.In(errDomain).Wrapf(statErr, "failed to read rules directory %s", targetDir)
	}
	if !fi.IsDir() {
		return nil, oops.In(errDomain).Errorf("failed to read rules directory %s: not a directory", targetDir)
	}
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to read rules directory %s", targetDir)
	}

	var files []ruleSourceFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		fullPath := filepath.Join(targetDir, e.Name())
		data, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			return nil, oops.In(errDomain).Wrapf(readErr, "failed to read rule file %s", fullPath)
		}
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) == 0 {
			// Torn read during git sync
			return nil, oops.In(errDomain).Errorf("source rule file %s is empty (possible git sync torn read)", fullPath)
		}
		if len(data) > MaxSourceRuleFileSizeBytes {
			return nil, oops.In(errDomain).Errorf("rule file %s exceeds %d bytes (%d bytes)", fullPath, MaxSourceRuleFileSizeBytes, len(data))
		}

		content := string(data)
		// Ensure standard YAML frontmatter trigger: always_on is present
		if !strings.HasPrefix(content, "---") {
			desc := strings.TrimSuffix(e.Name(), ".md")
			content = fmt.Sprintf("---\ndescription: %s\ntrigger: always_on\n---\n\n%s\n", desc, content)
		}

		files = append(files, ruleSourceFile{
			path:     fullPath,
			filename: e.Name(),
			content:  content,
			prefix:   prefix,
		})
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].filename < files[j].filename
	})
	return files, nil
}

func discoverDiscordEngineRules(aerialDir, configDir, eng string) ([]ruleSourceFile, []ruleSourceFile, error) {
	if eng == "" {
		return nil, nil, nil
	}
	aerialEngine, err := discoverRuleFiles(aerialDir, filepath.Join("discord", eng), fmt.Sprintf("25_aerial_discord_%s_", eng))
	if err != nil {
		return nil, nil, err
	}
	configEngine, err := discoverRuleFiles(configDir, filepath.Join("discord", eng), fmt.Sprintf("35_user_discord_%s_", eng))
	if err != nil {
		return nil, nil, err
	}
	return aerialEngine, configEngine, nil
}

func (p *Provisioner) compileTargetRules(target RuleTarget, engine ...string) ([]ruleSourceFile, error) {
	aerialDir := resolveDir(p.aerialRulesDir, DefaultAerialRulesPaths)
	configDir := resolveDir(p.configRulesDir, DefaultConfigRulesPaths)

	// 1. Common rules from aerial: prefix 00_aerial_common_
	aerialCommon, err := discoverRuleFiles(aerialDir, "common", "00_aerial_common_")
	if err != nil {
		return nil, err
	}

	// 2. Common rules from aerial-config: prefix 10_user_common_
	configCommon, err := discoverRuleFiles(configDir, "common", "10_user_common_")
	if err != nil {
		return nil, err
	}

	// Lobotomy Guardrail: if 0 common rule files discovered across both, abort!
	if len(aerialCommon)+len(configCommon) == 0 {
		return nil, oops.In(errDomain).Errorf("rules compilation aborted: common rules directory has 0 files (potential mount or git sync failure)")
	}

	// 3. Persona rules from aerial and aerial-config:
	// Loaded for conversational runtimes (Discord, Voice), omitted for Ephemeral to maintain lean execution.
	var aerialPersona, configPersona []ruleSourceFile
	if target != TargetEphemeral {
		aerialPersona, err = discoverRuleFiles(aerialDir, "persona", "05_aerial_persona_")
		if err != nil {
			return nil, err
		}
		configPersona, err = discoverRuleFiles(configDir, "persona", "15_user_persona_")
		if err != nil {
			return nil, err
		}
	} else {
		// Transitional backward compatibility: if legacy persona file still resides in common, omit it for ephemeral
		var filteredConfigCommon []ruleSourceFile
		for _, r := range configCommon {
			if !strings.Contains(r.filename, "persona") {
				filteredConfigCommon = append(filteredConfigCommon, r)
			}
		}
		configCommon = filteredConfigCommon
	}

	// 4. Target rules from aerial: prefix 20_aerial_<target>_
	aerialTarget, err := discoverRuleFiles(aerialDir, string(target), fmt.Sprintf("20_aerial_%s_", target))
	if err != nil {
		return nil, err
	}

	// 4b. Engine-specific target rules from aerial and aerial-config:
	// prefix 25_aerial_discord_<eng>_ and 35_user_discord_<eng>_
	var aerialEngineTarget, configEngineTarget []ruleSourceFile
	if target == TargetDiscord && len(engine) > 0 {
		var engErr error
		eng := strings.ToLower(strings.TrimSpace(engine[0]))
		aerialEngineTarget, configEngineTarget, engErr = discoverDiscordEngineRules(aerialDir, configDir, eng)
		if engErr != nil {
			return nil, engErr
		}
	}

	// 5. Target rules from aerial-config: prefix 30_user_<target>_
	configTarget, err := discoverRuleFiles(configDir, string(target), fmt.Sprintf("30_user_%s_", target))
	if err != nil {
		return nil, err
	}

	var allRules []ruleSourceFile
	for _, set := range [][]ruleSourceFile{
		aerialCommon,
		aerialPersona,
		configCommon,
		configPersona,
		aerialTarget,
		aerialEngineTarget,
		configTarget,
		configEngineTarget,
	} {
		allRules = append(allRules, set...)
	}

	return allRules, nil
}

func (*Provisioner) atomicSwapRulesDir(rules []ruleSourceFile, targetDir string) error {
	parentDir := filepath.Dir(targetDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return err
	}

	randSuffix := uuid.New().String()[:8]
	stagingDir := filepath.Join(parentDir, ".rules.tmp."+randSuffix)
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return err
	}
	defer func() {
		ignore(os.RemoveAll(stagingDir))
	}()

	for _, r := range rules {
		destName := r.prefix + r.filename
		destPath := filepath.Join(stagingDir, destName)
		if err := os.WriteFile(destPath, []byte(r.content), 0o644); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to write rule file %s in staging", destName)
		}
	}

	// Verify staging has files
	entries, err := os.ReadDir(stagingDir)
	if err != nil || len(entries) == 0 {
		return oops.In(errDomain).Errorf("staging rules directory is empty, aborting swap")
	}

	// Atomic directory swap
	backupDir := filepath.Join(parentDir, ".rules.backup."+randSuffix)
	hasActive := false
	if fi, statErr := os.Stat(targetDir); statErr == nil {
		if !fi.IsDir() {
			return oops.In(errDomain).Errorf("target rules path %s is not a directory", targetDir)
		}
		hasActive = true
		if renErr := renameRulesDir(targetDir, backupDir); renErr != nil {
			return oops.In(errDomain).Wrapf(renErr, "failed to backup existing rules dir")
		}
	}

	if renErr := renameRulesDir(stagingDir, targetDir); renErr != nil {
		if hasActive {
			if rbErr := renameRulesDir(backupDir, targetDir); rbErr != nil {
				log.Printf("[Env] ERROR: failed to restore backup rules dir %s -> %s: %v", backupDir, targetDir, rbErr)
			}
		}
		return oops.In(errDomain).Wrapf(renErr, "failed to move staging rules to target dir")
	}

	if hasActive {
		ignore(os.RemoveAll(backupDir))
	}
	return nil
}

func (p *Provisioner) syncRulesToDir(rules []ruleSourceFile, geminiDir string) error {
	if err := os.MkdirAll(geminiDir, 0o755); err != nil {
		return err
	}

	primaryRulesDir := filepath.Join(geminiDir, "rules")
	configRulesDir := filepath.Join(geminiDir, "config", "rules")

	// Atomically swap primary rules directory
	if err := p.atomicSwapRulesDir(rules, primaryRulesDir); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to swap primary rules")
	}

	// Atomically swap config rules directory (for compatibility)
	if err := p.atomicSwapRulesDir(rules, configRulesDir); err != nil {
		log.Printf("[Env] Warning: failed to swap config rules: %v", err)
	}

	return nil
}

func (p *Provisioner) linkOrCopyAsset(src, dst string) {
	if _, err := os.Stat(src); err != nil {
		return
	}
	if rErr := os.Remove(dst); rErr != nil && !os.IsNotExist(rErr) {
		log.Printf("[Env] Warning: failed to remove %s before link: %v", dst, rErr)
	}
	if sErr := symlinkRuntimeAsset(src, dst); sErr == nil {
		return
	}
	data, rErr := os.ReadFile(src)
	if rErr != nil {
		log.Printf("[Env] Warning: failed to read %s for runtime copy: %v", src, rErr)
		return
	}
	if wErr := p.writeAtomic(dst, string(data)); wErr != nil {
		log.Printf("[Env] Warning: failed to copy %s to runtime: %v", src, wErr)
	}
}

func stripRuleFrontmatter(content string) string {
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "---") {
		after := trimmed[3:]
		if _, body, found := strings.Cut(after, "---"); found {
			return strings.TrimSpace(body)
		}
	}
	return trimmed
}

func (p *Provisioner) syncClaudeMD(rules []ruleSourceFile, claudeDir string) error {
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		return err
	}
	var stripped []string
	for _, r := range rules {
		body := stripRuleFrontmatter(r.content)
		if body != "" {
			stripped = append(stripped, body)
		}
	}
	claudeMDContent := strings.Join(stripped, "\n\n")
	targetPath := filepath.Join(claudeDir, "CLAUDE.md")
	return p.writeAtomic(targetPath, claudeMDContent)
}

func (p *Provisioner) syncCodexMD(rules []ruleSourceFile, codexDir string) error {
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		return err
	}
	var stripped []string
	for _, r := range rules {
		body := stripRuleFrontmatter(r.content)
		if body != "" {
			stripped = append(stripped, body)
		}
	}
	codexMDContent := strings.Join(stripped, "\n\n")
	targetPath := filepath.Join(codexDir, "AGENTS.md")
	return p.writeAtomic(targetPath, codexMDContent)
}

func (p *Provisioner) provisionRuntimeSharedAssets(runtimeHome string) {
	runtimeGemini := filepath.Join(runtimeHome, ".gemini")
	primaryGemini := filepath.Join(p.homeDir, ".gemini")

	ignore(os.MkdirAll(filepath.Join(runtimeGemini, "antigravity-cli"), 0o755))
	ignore(os.MkdirAll(filepath.Join(runtimeGemini, "config"), 0o755))

	primarySettings := filepath.Join(primaryGemini, "antigravity-cli", "settings.json")
	targetSettings := filepath.Join(runtimeGemini, "antigravity-cli", "settings.json")
	if _, err := os.Stat(primarySettings); err == nil {
		if data, rErr := os.ReadFile(primarySettings); rErr == nil {
			if err := p.writeAtomic(targetSettings, string(data)); err != nil {
				log.Printf("[Env] Warning: failed to write target settings: %v", err)
			}
		}
	}

	// Share authentication credentials and CLI state across isolated runtimes
	sharedCliFiles := []string{
		"antigravity-oauth-token",
		"mcp_oauth_tokens.json",
		"installation_id",
		"jetski_state.pbtxt",
	}
	for _, fname := range sharedCliFiles {
		p.linkOrCopyAsset(
			filepath.Join(primaryGemini, "antigravity-cli", fname),
			filepath.Join(runtimeGemini, "antigravity-cli", fname),
		)
	}
	p.linkOrCopyAsset(
		filepath.Join(primaryGemini, "mcp_oauth_tokens.json"),
		filepath.Join(runtimeGemini, "mcp_oauth_tokens.json"),
	)

	if p.dataDir != "" && filepath.Clean(runtimeHome) == filepath.Clean(p.runtimeHomeDir(TargetEphemeral)) {
		isolateEphemeralSessionStorage(runtimeHome, runtimeGemini)
		return
	}
	if p.dataDir != "" && IsProfileRuntimeHome(runtimeHome) {
		p.provisionProfileSessionStorage(runtimeHome, runtimeGemini)
		return
	}
	if p.dataDir != "" && filepath.Clean(runtimeHome) == filepath.Clean(p.runtimeHomeDir(TargetVoice)) {
		p.provisionVoiceSessionStorage(runtimeHome, runtimeGemini)
		if err := p.EnsureEngineHome(runtimeHome); err != nil {
			log.Printf("[Env] Warning: failed to ensure engine home for %s: %v", runtimeHome, err)
		}
		return
	}

	// Unify brain transcripts and conversations across runtimes into shared storage
	canonicalBrain := filepath.Join(p.dataDir, "brain")
	canonicalConversations := filepath.Join(p.dataDir, "conversations")
	if p.dataDir == "" {
		canonicalBrain = filepath.Join(primaryGemini, "antigravity-cli", "brain")
		canonicalConversations = filepath.Join(primaryGemini, "antigravity-cli", "conversations")
	}
	ignore(os.MkdirAll(canonicalBrain, 0o755))
	ignore(os.MkdirAll(canonicalConversations, 0o755))
	p.linkSharedSessionStorage(runtimeGemini, canonicalBrain, canonicalConversations)
	if err := p.EnsureEngineHome(runtimeHome); err != nil {
		log.Printf("[Env] Warning: failed to ensure engine home for %s: %v", runtimeHome, err)
	}

	// Unify claude projects across runtimes into shared storage
	if p.dataDir != "" {
		canonicalClaudeProjects := filepath.Join(p.dataDir, "claude", "projects")
		ignore(os.MkdirAll(canonicalClaudeProjects, 0o755))
		runtimeClaude := filepath.Join(runtimeHome, ".claude")
		ignore(os.MkdirAll(runtimeClaude, 0o755))
		runtimeProjects := filepath.Join(runtimeClaude, "projects")
		prepareSharedTargetDir(runtimeProjects, filepath.Clean(canonicalClaudeProjects))
		if sErr := symlinkRuntimeAsset(canonicalClaudeProjects, runtimeProjects); sErr != nil {
			log.Printf("[Env] Warning: failed to link shared claude projects %s -> %s: %v", runtimeProjects, canonicalClaudeProjects, sErr)
		}

		canonicalCodexSessions := filepath.Join(p.dataDir, "codex", "sessions")
		ignore(os.MkdirAll(canonicalCodexSessions, 0o755))
		runtimeCodex := filepath.Join(runtimeHome, ".codex")
		ignore(os.MkdirAll(runtimeCodex, 0o755))
		runtimeSessions := filepath.Join(runtimeCodex, "sessions")
		prepareSharedTargetDir(runtimeSessions, filepath.Clean(canonicalCodexSessions))
		if sErr := symlinkRuntimeAsset(canonicalCodexSessions, runtimeSessions); sErr != nil {
			log.Printf("[Env] Warning: failed to link shared codex sessions %s -> %s: %v", runtimeSessions, canonicalCodexSessions, sErr)
		}

		canonicalCodexAuth := filepath.Join(p.dataDir, "codex", "auth.json")
		if _, err := os.Stat(canonicalCodexAuth); err == nil {
			p.linkOrCopyAsset(canonicalCodexAuth, filepath.Join(runtimeCodex, "auth.json"))
		}

		canonicalMuseSessions := filepath.Join(p.dataDir, "muse", "sessions")
		ignore(os.MkdirAll(canonicalMuseSessions, 0o755))
		runtimeMuseSessions := filepath.Join(runtimeHome, ".local", "share", "muse", "sessions")
		ignore(os.MkdirAll(filepath.Dir(runtimeMuseSessions), 0o755))
		prepareSharedTargetDir(runtimeMuseSessions, filepath.Clean(canonicalMuseSessions))
		if sErr := symlinkRuntimeAsset(canonicalMuseSessions, runtimeMuseSessions); sErr != nil {
			log.Printf("[Env] Warning: failed to link shared muse sessions %s -> %s: %v", runtimeMuseSessions, canonicalMuseSessions, sErr)
		}
	}
}

// provisionVoiceSessionStorage links voice runtime session storage to persistent /data/voice-sessions/...
// on the shared volume, keeping voice sessions isolated from /data/brain while persisting across pod restarts.
func (p *Provisioner) provisionVoiceSessionStorage(runtimeHome, runtimeGemini string) {
	voiceData := filepath.Join(p.dataDir, "voice-sessions")
	voiceBrain := filepath.Join(voiceData, ".gemini", "antigravity-cli", "brain")
	voiceConversations := filepath.Join(voiceData, ".gemini", "antigravity-cli", "conversations")
	ignore(os.MkdirAll(voiceBrain, 0o755))
	ignore(os.MkdirAll(voiceConversations, 0o755))

	p.linkSharedSessionStorage(runtimeGemini, voiceBrain, voiceConversations)

	engineLinks := []struct {
		voiceDir string
		rtDir    string
	}{
		{filepath.Join(voiceData, "claude", "projects"), filepath.Join(runtimeHome, ".claude", "projects")},
		{filepath.Join(voiceData, "codex", "sessions"), filepath.Join(runtimeHome, ".codex", "sessions")},
		{filepath.Join(voiceData, "muse", "sessions"), filepath.Join(runtimeHome, ".local", "share", "muse", "sessions")},
	}
	for _, l := range engineLinks {
		ignore(os.MkdirAll(l.voiceDir, 0o755))
		ignore(os.MkdirAll(filepath.Dir(l.rtDir), 0o755))
		prepareSharedTargetDir(l.rtDir, filepath.Clean(l.voiceDir))
		if sErr := symlinkRuntimeAsset(l.voiceDir, l.rtDir); sErr != nil {
			log.Printf("[Env] Warning: failed to link voice session dir %s -> %s: %v", l.rtDir, l.voiceDir, sErr)
		}
	}

	canonicalCodexAuth := filepath.Join(p.dataDir, "codex", "auth.json")
	if _, err := os.Stat(canonicalCodexAuth); err == nil {
		p.linkOrCopyAsset(canonicalCodexAuth, filepath.Join(runtimeHome, ".codex", "auth.json"))
	}
}

func (p *Provisioner) provisionProfileSessionStorage(runtimeHome, runtimeGemini string) {
	isolateEphemeralSessionStorage(runtimeHome, runtimeGemini)
	canonicalCodexAuth := filepath.Join(p.resolveCodexAuthDir(), "auth.json")
	if _, err := os.Stat(canonicalCodexAuth); err == nil {
		p.linkOrCopyAsset(canonicalCodexAuth, filepath.Join(runtimeHome, ".codex", "auth.json"))
	}
	canonicalMuseAuth := filepath.Join(p.resolveCanonicalDir("muse", filepath.Join(".config", "muse")), "auth.json")
	if _, err := os.Stat(canonicalMuseAuth); err == nil {
		p.linkOrCopyAsset(canonicalMuseAuth, filepath.Join(runtimeHome, ".config", "muse", "auth.json"))
	}
}

func isolateEphemeralSessionStorage(runtimeHome, runtimeGemini string) {
	for _, dir := range []string{
		filepath.Join(runtimeGemini, "antigravity-cli", "brain"),
		filepath.Join(runtimeGemini, "brain"),
		filepath.Join(runtimeGemini, "antigravity-cli", "conversations"),
		filepath.Join(runtimeGemini, "conversations"),
		filepath.Join(runtimeHome, ".claude", "projects"),
		filepath.Join(runtimeHome, ".codex", "sessions"),
		filepath.Join(runtimeHome, ".local", "share", "muse", "sessions"),
	} {
		if fi, err := os.Lstat(dir); err == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir()) {
			ignore(os.Remove(dir))
		}
		ignore(os.MkdirAll(dir, 0o755))
	}
}

func migrateExistingSessionDir(targetDir, canonicalDir string) {
	if entries, rErr := os.ReadDir(targetDir); rErr == nil {
		for _, entry := range entries {
			src := filepath.Join(targetDir, entry.Name())
			dst := filepath.Join(canonicalDir, entry.Name())
			if _, dErr := os.Stat(dst); os.IsNotExist(dErr) {
				ignore(os.Rename(src, dst))
			}
		}
	}
	ignore(os.RemoveAll(targetDir))
}

func prepareSharedTargetDir(targetDir, cleanCanonical string) bool {
	fi, err := os.Lstat(targetDir)
	if err != nil {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		if linkTarget, rErr := os.Readlink(targetDir); rErr == nil && filepath.Clean(linkTarget) == cleanCanonical {
			return true
		}
		ignore(os.Remove(targetDir))
		return false
	}
	if fi.IsDir() {
		migrateExistingSessionDir(targetDir, cleanCanonical)
		return false
	}
	ignore(os.Remove(targetDir))
	return false
}

func (*Provisioner) linkSharedSessionStorage(targetGemini, canonicalBrain, canonicalConversations string) {
	shared := []struct {
		targetRel string
		canonical string
	}{
		{targetRel: filepath.Join("antigravity-cli", "brain"), canonical: canonicalBrain},
		{targetRel: "brain", canonical: canonicalBrain},
		{targetRel: filepath.Join("antigravity-cli", "conversations"), canonical: canonicalConversations},
		{targetRel: "conversations", canonical: canonicalConversations},
	}

	for _, item := range shared {
		targetDir := filepath.Join(targetGemini, item.targetRel)
		cleanTarget := filepath.Clean(targetDir)
		cleanCanonical := filepath.Clean(item.canonical)
		if cleanTarget == cleanCanonical {
			continue
		}

		if prepareSharedTargetDir(targetDir, cleanCanonical) {
			continue
		}

		// Ensure parent directory exists (e.g. targetGemini/antigravity-cli)
		ignore(os.MkdirAll(filepath.Dir(targetDir), 0o755))

		if sErr := symlinkRuntimeAsset(item.canonical, targetDir); sErr != nil {
			log.Printf("[Env] Warning: failed to link shared storage %s -> %s: %v", targetDir, item.canonical, sErr)
		}
	}
}

func (p *Provisioner) linkPrimarySharedAssets(primaryClaude, primaryCodex string) {
	primaryGemini := filepath.Join(p.homeDir, ".gemini")
	canonicalBrain := filepath.Join(p.dataDir, "brain")
	canonicalConversations := filepath.Join(p.dataDir, "conversations")
	ignore(os.MkdirAll(canonicalBrain, 0o755))
	ignore(os.MkdirAll(canonicalConversations, 0o755))
	p.linkSharedSessionStorage(primaryGemini, canonicalBrain, canonicalConversations)

	canonicalClaudeProjects := filepath.Join(p.dataDir, "claude", "projects")
	ignore(os.MkdirAll(canonicalClaudeProjects, 0o755))
	ignore(os.MkdirAll(primaryClaude, 0o755))
	primaryProjects := filepath.Join(primaryClaude, "projects")
	prepareSharedTargetDir(primaryProjects, filepath.Clean(canonicalClaudeProjects))
	if sErr := symlinkRuntimeAsset(canonicalClaudeProjects, primaryProjects); sErr != nil {
		log.Printf("[Env] Warning: failed to link shared claude projects %s -> %s: %v", primaryProjects, canonicalClaudeProjects, sErr)
	}

	canonicalCodexSessions := filepath.Join(p.dataDir, "codex", "sessions")
	ignore(os.MkdirAll(canonicalCodexSessions, 0o755))
	ignore(os.MkdirAll(primaryCodex, 0o755))
	primaryCodexSessions := filepath.Join(primaryCodex, "sessions")
	prepareSharedTargetDir(primaryCodexSessions, filepath.Clean(canonicalCodexSessions))
	if sErr := symlinkRuntimeAsset(canonicalCodexSessions, primaryCodexSessions); sErr != nil {
		log.Printf("[Env] Warning: failed to link shared codex sessions %s -> %s: %v", primaryCodexSessions, canonicalCodexSessions, sErr)
	}

	canonicalMuseSessions := filepath.Join(p.dataDir, "muse", "sessions")
	ignore(os.MkdirAll(canonicalMuseSessions, 0o755))
	primaryMuseSessions := filepath.Join(p.homeDir, ".local", "share", "muse", "sessions")
	ignore(os.MkdirAll(filepath.Dir(primaryMuseSessions), 0o755))
	prepareSharedTargetDir(primaryMuseSessions, filepath.Clean(canonicalMuseSessions))
	if sErr := symlinkRuntimeAsset(canonicalMuseSessions, primaryMuseSessions); sErr != nil {
		log.Printf("[Env] Warning: failed to link shared muse sessions %s -> %s: %v", primaryMuseSessions, canonicalMuseSessions, sErr)
	}
}

func (p *Provisioner) compileDiscordEngineRules() (map[string][]ruleSourceFile, error) {
	engines := []string{
		config.EngineAgy,
		config.EngineClaude,
		config.EngineCodex,
		config.EngineMuse,
	}
	compiled := make(map[string][]ruleSourceFile, len(engines))
	for _, eng := range engines {
		rules, err := p.compileTargetRules(TargetDiscord, eng)
		if err != nil {
			return nil, err
		}
		compiled[eng] = rules
	}
	return compiled, nil
}

func (p *Provisioner) syncPrimaryRulesAssets(discordEngineRules map[string][]ruleSourceFile) {
	primaryClaude := filepath.Join(p.homeDir, ".claude")
	if p.dataDir == "" {
		if err := p.syncClaudeMD(discordEngineRules[config.EngineClaude], primaryClaude); err != nil {
			log.Printf("[Env] Warning: failed to sync primary CLAUDE.md: %v", err)
		}
	} else {
		// Runtime homes own CLAUDE.md. Claude pools run with Cwd=dataDir, so a
		// primary CLAUDE.md under that cwd would load a second time as project memory.
		if err := os.Remove(filepath.Join(primaryClaude, "CLAUDE.md")); err != nil && !os.IsNotExist(err) {
			log.Printf("[Env] Warning: failed to remove stale primary CLAUDE.md: %v", err)
		}
	}
	primaryCodex := filepath.Join(p.homeDir, ".codex")
	if p.dataDir == "" {
		if err := p.syncCodexMD(discordEngineRules[config.EngineCodex], primaryCodex); err != nil {
			log.Printf("[Env] Warning: failed to sync primary AGENTS.md: %v", err)
		}
	} else {
		if err := os.Remove(filepath.Join(primaryCodex, "AGENTS.md")); err != nil && !os.IsNotExist(err) {
			log.Printf("[Env] Warning: failed to remove stale primary AGENTS.md: %v", err)
		}
	}
	primaryMuse := filepath.Join(p.homeDir, ".config", "muse")
	if p.dataDir == "" {
		if err := p.syncCodexMD(discordEngineRules[config.EngineMuse], primaryMuse); err != nil {
			log.Printf("[Env] Warning: failed to sync primary muse AGENTS.md: %v", err)
		}
	} else {
		if err := os.Remove(filepath.Join(primaryMuse, "AGENTS.md")); err != nil && !os.IsNotExist(err) {
			log.Printf("[Env] Warning: failed to remove stale primary muse AGENTS.md: %v", err)
		}
	}
	if p.dataDir != "" {
		p.linkPrimarySharedAssets(primaryClaude, primaryCodex)
	}
}

func (p *Provisioner) syncRuntimeTargetRules(
	target RuleTarget,
	discordEngineRules map[string][]ruleSourceFile,
	voiceRules, ephemeralRules []ruleSourceFile,
) {
	home := p.runtimeHomeDir(target)

	var geminiRules, claudeRules, codexRules, museRules []ruleSourceFile
	switch target {
	case TargetDiscord:
		geminiRules = discordEngineRules[config.EngineAgy]
		claudeRules = discordEngineRules[config.EngineClaude]
		codexRules = discordEngineRules[config.EngineCodex]
		museRules = discordEngineRules[config.EngineMuse]
	case TargetVoice:
		geminiRules = voiceRules
		claudeRules = voiceRules
		codexRules = voiceRules
		museRules = voiceRules
	case TargetEphemeral:
		geminiRules = ephemeralRules
		claudeRules = ephemeralRules
		codexRules = ephemeralRules
		museRules = ephemeralRules
	}

	gemini := filepath.Join(home, ".gemini")
	if err := p.syncRulesToDir(geminiRules, gemini); err != nil {
		log.Printf("[Env] Warning: failed to sync rules to %s runtime: %v", target, err)
	}
	p.provisionRuntimeSharedAssets(home)
	claudeDir := filepath.Join(home, ".claude")
	if err := p.syncClaudeMD(claudeRules, claudeDir); err != nil {
		log.Printf("[Env] Warning: failed to sync %s runtime CLAUDE.md: %v", target, err)
	}
	codexDir := filepath.Join(home, ".codex")
	if err := p.syncCodexMD(codexRules, codexDir); err != nil {
		log.Printf("[Env] Warning: failed to sync %s runtime AGENTS.md: %v", target, err)
	}
	museDir := filepath.Join(home, ".config", "muse")
	if err := p.syncCodexMD(museRules, museDir); err != nil {
		log.Printf("[Env] Warning: failed to sync %s runtime muse AGENTS.md: %v", target, err)
	}
}

// SyncRules compiles the modular rules into target runtime directories and primary home.
func (p *Provisioner) SyncRules() error {
	if p == nil || p.homeDir == "" {
		return nil
	}
	systemRulesMu.Lock()
	defer systemRulesMu.Unlock()

	// 1. Pre-compile Discord rules across all supported engines
	discordEngineRules, dErr := p.compileDiscordEngineRules()
	if dErr != nil {
		log.Printf("[Env] ERROR: Failed to compile Discord engine rules: %v; retaining existing rules", dErr)
		return dErr
	}
	agyRules := discordEngineRules[config.EngineAgy]

	// 2. Compile Voice target rules
	voiceRules, vErr := p.compileTargetRules(TargetVoice)
	if vErr != nil {
		log.Printf("[Env] ERROR: Failed to compile Voice rules: %v; retaining existing rules", vErr)
		return vErr
	}

	// 3. Compile Ephemeral target rules
	ephemeralRules, eErr := p.compileTargetRules(TargetEphemeral)
	if eErr != nil {
		log.Printf("[Env] ERROR: Failed to compile Ephemeral rules: %v; retaining existing rules", eErr)
		return eErr
	}

	// 4. Sync to primary homeDir (.gemini) with agy Discord target as default
	primaryGemini := filepath.Join(p.homeDir, ".gemini")
	if err := p.syncRulesToDir(agyRules, primaryGemini); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync rules to primary home")
	}
	log.Printf("[Env] Configured modular rules in %s (target: discord, engine: agy)", primaryGemini)
	p.syncPrimaryRulesAssets(discordEngineRules)

	// 5. If dataDir is configured, provision isolated runtimes for discord, voice, and ephemeral
	if p.dataDir != "" {
		for _, target := range allRuntimeTargets {
			p.syncRuntimeTargetRules(target, discordEngineRules, voiceRules, ephemeralRules)
		}
	}

	return nil
}
