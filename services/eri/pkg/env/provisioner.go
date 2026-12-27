package env

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

// errDomain is the oops domain for errors raised by this package.
const errDomain = "eri.env"

// sharedAgentsSkillsDir is the built-in skills tree on the read-only engine checkout.
const sharedAgentsSkillsDir = "/share/aerial/.agents/skills"

// Provisioner manages filesystem provisioning and synchronization of ~/.gemini runtime environments.
type Provisioner struct {
	homeDir              string
	dataDir              string
	customSkillsDir      string
	superpowersDir       string
	agentsSkillsDir      string
	aerialRulesDir       string
	configRulesDir       string
	hooksDir             string
	customHooksDir       string
	oauthTokenSourcePath string
	codexAuthSourcePath  string
	museAuthSourcePath   string
	claudeAuthJSON       string
	mcpProxy             *MCPProxyRoutes
	approvalsURL         string

	mu sync.Mutex
}

// EnsureEngineHome links persistent engine assets for a runtime home, including symlinking
// /data/runtimes/<rt>/.config to /data/brain/<rt>/.config so persistent configuration
// (e.g. LINK_AUTH_FILE at .config/link-cli-nodejs/config.json) survives pod-local emptyDir rotations.
func (p *Provisioner) EnsureEngineHome(runtimeHome string) error {
	if p == nil {
		return nil
	}
	cleanRuntimeHome := filepath.Clean(runtimeHome)
	if cleanRuntimeHome == "" || cleanRuntimeHome == "." {
		return nil
	}
	if p.dataDir == "" {
		return nil
	}

	rt := filepath.Base(cleanRuntimeHome)
	// Persistent canonical .config directory under /data/brain/<rt>/.config
	canonicalConfig := filepath.Join(p.dataDir, "brain", rt, ".config")
	if err := os.MkdirAll(canonicalConfig, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create persistent config dir %q", canonicalConfig)
	}

	runtimeConfig := filepath.Join(cleanRuntimeHome, ".config")
	cleanCanonical := filepath.Clean(canonicalConfig)
	if filepath.Clean(runtimeConfig) == cleanCanonical {
		return nil
	}

	if prepareSharedTargetDir(runtimeConfig, cleanCanonical) {
		return nil
	}

	if err := os.MkdirAll(cleanRuntimeHome, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create runtime home %q", cleanRuntimeHome)
	}

	if err := symlinkRuntimeAsset(canonicalConfig, runtimeConfig); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to link persistent .config %s -> %s", runtimeConfig, canonicalConfig)
	}
	return nil
}

var (
	statOptSkills    = os.Stat
	statAgentsSkills = os.Stat
)

// New creates a Provisioner targeting the given homeDir and dataDir.
func New(homeDir, dataDir string, sources config.CredentialSources) (*Provisioner, error) {
	if err := ValidateCredentialSources(sources); err != nil {
		return nil, err
	}
	skillsDir := "/opt/skills"
	if _, err := statOptSkills(skillsDir); err != nil {
		if _, errLegacy := statOptSkills("/opt/superpowers/skills"); errLegacy == nil {
			skillsDir = "/opt/superpowers/skills"
		}
	}
	agentsSkillsDir := sharedAgentsSkillsDir
	if fi, err := statAgentsSkills(agentsSkillsDir); err != nil || !fi.IsDir() {
		agentsSkillsDir = "/app/.agents/skills"
	}
	return &Provisioner{
		homeDir:              strings.TrimSpace(homeDir),
		dataDir:              strings.TrimSpace(dataDir),
		customSkillsDir:      "/share/aerial-config/custom-skills",
		superpowersDir:       skillsDir,
		agentsSkillsDir:      agentsSkillsDir,
		aerialRulesDir:       "/share/aerial/rules",
		configRulesDir:       "/share/aerial-config/rules",
		hooksDir:             "/share/aerial/scripts/hooks",
		customHooksDir:       "/share/aerial-config/custom-hooks",
		oauthTokenSourcePath: strings.TrimSpace(sources.OAuth.Path),
		codexAuthSourcePath:  strings.TrimSpace(sources.Codex.Path),
		museAuthSourcePath:   strings.TrimSpace(sources.Muse.Path),
	}, nil
}

// NewFromConfig creates a Provisioner using the directories configured in cfg.
func NewFromConfig(cfg *config.Config) (*Provisioner, error) {
	if cfg == nil {
		return nil, &CredentialError{Err: oops.In(errDomain).New("credential configuration is required")}
	}
	cur := cfg.Current()
	return New(cur.GeminiHomeDir, cur.DataDir, cur.CredentialSources)
}

type CredentialError struct{ Err error }

func (e *CredentialError) Error() string { return e.Err.Error() }
func (e *CredentialError) Unwrap() error { return e.Err }
func ValidateCredentialSources(sources config.CredentialSources) error {
	if err := sources.Validate(); err != nil {
		return &CredentialError{Err: err}
	}
	for _, entry := range []struct {
		name   string
		source config.CredentialSource
	}{
		{"oauth", sources.OAuth}, {"codex", sources.Codex},
	} {
		if entry.source.Disabled {
			continue
		}
		if _, err := os.ReadFile(strings.TrimSpace(entry.source.Path)); err != nil {
			return &CredentialError{Err: oops.In(errDomain).Wrapf(err, "credential_sources.%s", entry.name)}
		}
	}
	if !sources.Muse.Disabled && strings.TrimSpace(sources.Muse.Path) != "" {
		if _, err := os.ReadFile(strings.TrimSpace(sources.Muse.Path)); err != nil {
			return &CredentialError{Err: oops.In(errDomain).Wrapf(err, "credential_sources.muse")}
		}
	}
	return nil
}

// WithMCPProxy routes the agents' HTTP MCP servers through eri's tracing proxy; nil (tracing
// disabled) writes MCP configs verbatim.
func (p *Provisioner) WithMCPProxy(routes *MCPProxyRoutes) *Provisioner {
	if p != nil {
		p.mcpProxy = routes
	}
	return p
}

// WithApprovalsURL configures the eri base URL used to inject the built-in approvals MCP server
// into Discord target MCP configs.
func (p *Provisioner) WithApprovalsURL(eriURL string) *Provisioner {
	if p != nil {
		p.approvalsURL = strings.TrimRight(strings.TrimSpace(eriURL), "/")
	}
	return p
}

// WithClaudeAuthJSON configures optional full Claude OAuth credentials JSON
// (from CLAUDE_CODE_OAUTH_TOKEN) to seed into .claude/.credentials.json.
// Legacy raw bearer tokens are ignored here and continue to flow via env.
func (p *Provisioner) WithClaudeAuthJSON(raw string) *Provisioner {
	if p != nil {
		p.mu.Lock()
		p.claudeAuthJSON = strings.TrimSpace(raw)
		p.mu.Unlock()
	}
	return p
}

func (p *Provisioner) runtimeHomeDir(t RuleTarget) string {
	return filepath.Join(p.dataDir, "runtimes", string(t))
}

func fileMissingOrEmpty(path string) bool {
	data, err := os.ReadFile(path)
	return err != nil || strings.TrimSpace(string(data)) == ""
}

func formatJetskiState(installID string) string {
	return fmt.Sprintf(`post_onboarding:  {
  completed_steps:  POST_ONBOARDING_STEP_TYPE_MANAGER_WELCOME
  completed_steps:  POST_ONBOARDING_STEP_TYPE_USAGE_MODE
  completed_steps:  POST_ONBOARDING_STEP_TYPE_AGENT_CONFIGURATION
  completed_steps:  POST_ONBOARDING_STEP_TYPE_ADD_WORKSPACE
}
installation_uuid:  %q
migrations:  {
  key:  3
  value:  MIGRATION_STATUS_COMPLETED
}
migrations:  {
  key:  4
  value:  MIGRATION_STATUS_COMPLETED
}
migrations:  {
  key:  5
  value:  MIGRATION_STATUS_COMPLETED
}
`, installID)
}

func seedOAuthToken(srcPath, configDir string) error {
	if srcPath == "" {
		return nil
	}
	srcData, err := os.ReadFile(srcPath)
	if err != nil {
		return &CredentialError{Err: oops.In(errDomain).Wrapf(err, "failed to read oauth source")}
	}
	if len(bytes.TrimSpace(srcData)) == 0 {
		return nil
	}
	tokenDest := filepath.Join(configDir, "antigravity-oauth-token")
	seedSHAPath := filepath.Join(configDir, ".antigravity-oauth-token.seed-sha256")
	srcSHA := fmt.Sprintf("%x", sha256.Sum256(srcData))
	destMissingOrEmpty := fileMissingOrEmpty(tokenDest)

	seedData, sErr := os.ReadFile(seedSHAPath)
	if !destMissingOrEmpty {
		if errors.Is(sErr, os.ErrNotExist) {
			if err := os.WriteFile(seedSHAPath, []byte(srcSHA+"\n"), 0o600); err != nil {
				return oops.In(errDomain).Wrapf(err, "failed to write %s", seedSHAPath)
			}
			return nil
		}
		if sErr == nil && strings.TrimSpace(string(seedData)) == srcSHA {
			return nil
		}
	}
	if err := os.WriteFile(tokenDest, srcData, 0o600); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to seed antigravity-oauth-token")
	}
	if err := os.WriteFile(seedSHAPath, []byte(srcSHA+"\n"), 0o600); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to write %s", seedSHAPath)
	}
	return nil
}

func (p *Provisioner) provisionOAuthState(configDir string) error {
	p.mu.Lock()
	srcPath := p.oauthTokenSourcePath
	p.mu.Unlock()

	if err := seedOAuthToken(srcPath, configDir); err != nil {
		return err
	}

	installIDPath := filepath.Join(configDir, "installation_id")
	var installID string
	if existingID, err := os.ReadFile(installIDPath); err == nil && strings.TrimSpace(string(existingID)) != "" {
		installID = strings.TrimSpace(string(existingID))
	} else {
		installID = uuid.New().String()
		if err := os.WriteFile(installIDPath, []byte(installID+"\n"), 0o600); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to write installation_id")
		}
	}

	jetskiPath := filepath.Join(configDir, "jetski_state.pbtxt")
	if fileMissingOrEmpty(jetskiPath) {
		if err := os.WriteFile(jetskiPath, []byte(formatJetskiState(installID)), 0o600); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to write jetski_state.pbtxt")
		}
	}

	return nil
}

func seedAuthData(srcData []byte, canonicalDir, destAuthPath, seedSHAPath string) error {
	if len(bytes.TrimSpace(srcData)) == 0 {
		return nil
	}
	srcSHA := fmt.Sprintf("%x", sha256.Sum256(srcData))
	destMissingOrEmpty := fileMissingOrEmpty(destAuthPath)

	var seedSHADiffers bool
	if seedData, sErr := os.ReadFile(seedSHAPath); sErr != nil || strings.TrimSpace(string(seedData)) != srcSHA {
		seedSHADiffers = true
	}

	if !destMissingOrEmpty && !seedSHADiffers {
		return nil
	}
	if err := os.MkdirAll(canonicalDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create auth dir %s", canonicalDir)
	}
	if err := os.WriteFile(destAuthPath, srcData, 0o600); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to write %s", destAuthPath)
	}
	if err := os.WriteFile(seedSHAPath, []byte(srcSHA+"\n"), 0o600); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to write %s", seedSHAPath)
	}
	return nil
}

func seedCodexAuth(srcPath, canonicalCodexDir, destAuthPath, seedSHAPath string) error {
	if srcPath == "" {
		return nil
	}
	srcData, err := os.ReadFile(srcPath)
	if err != nil {
		return &CredentialError{Err: oops.In(errDomain).Wrapf(err, "failed to read codex auth source")}
	}
	return seedAuthData(srcData, canonicalCodexDir, destAuthPath, seedSHAPath)
}

func (p *Provisioner) symlinkAuthFileToRuntimes(destPath, relDir, fileName string) {
	if p.dataDir == "" {
		return
	}
	if _, err := os.Stat(destPath); err != nil {
		return
	}
	primaryDir := filepath.Join(p.homeDir, relDir)
	ignore(os.MkdirAll(primaryDir, 0o755))
	p.linkOrCopyAsset(destPath, filepath.Join(primaryDir, fileName))

	for _, target := range allRuntimeTargets {
		rtDir := filepath.Join(p.runtimeHomeDir(target), relDir)
		ignore(os.MkdirAll(rtDir, 0o755))
		p.linkOrCopyAsset(destPath, filepath.Join(rtDir, fileName))
	}
}

func (p *Provisioner) symlinkCodexAuthToRuntimes(destAuthPath string) {
	p.symlinkAuthFileToRuntimes(destAuthPath, ".codex", "auth.json")
}

func (p *Provisioner) resolveCanonicalDir(relDataDir, relHomeDir string) string {
	if p.dataDir != "" {
		return filepath.Join(p.dataDir, relDataDir)
	}
	return filepath.Join(p.homeDir, relHomeDir)
}

func (*Provisioner) seedAndLinkAuth(srcPath, canonicalDir string, symlinkFn func(string)) error {
	destAuthPath := filepath.Join(canonicalDir, "auth.json")
	seedSHAPath := filepath.Join(canonicalDir, ".auth.seed-sha256")
	if err := seedCodexAuth(srcPath, canonicalDir, destAuthPath, seedSHAPath); err != nil {
		return err
	}
	symlinkFn(destAuthPath)
	return nil
}

// ResolveCodexAuthDir returns the canonical directory holding Codex auth.json:
// <dataDir>/codex-auth when dataDir is set and that mount directory exists,
// <dataDir>/codex when dataDir is set otherwise, and <homeDir>/.codex when dataDir is empty.
func ResolveCodexAuthDir(dataDir, homeDir string) string {
	if dataDir != "" {
		sharedDir := filepath.Join(dataDir, "codex-auth")
		if fi, err := os.Stat(sharedDir); err == nil && fi.IsDir() {
			return sharedDir
		}
		return filepath.Join(dataDir, "codex")
	}
	return filepath.Join(homeDir, ".codex")
}

func (p *Provisioner) resolveCodexAuthDir() string {
	return ResolveCodexAuthDir(p.dataDir, p.homeDir)
}

func parseCodexAuthRefresh(data []byte) (time.Time, bool) {
	var doc struct {
		LastRefresh string `json:"last_refresh"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return time.Time{}, false
	}
	raw := strings.TrimSpace(doc.LastRefresh)
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func writeAuthFileAtomic(dstPath string, data []byte) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "create auth dir %s", dir)
	}
	tmpFile, err := os.CreateTemp(dir, ".auth.tmp-*")
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "create temp auth file in %s", dir)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			ignore(os.Remove(tmpPath))
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		return errors.Join(oops.In(errDomain).Wrapf(err, "chmod temp auth file"), tmpFile.Close())
	}
	if _, err := tmpFile.Write(data); err != nil {
		return errors.Join(oops.In(errDomain).Wrapf(err, "write temp auth file"), tmpFile.Close())
	}
	if err := tmpFile.Close(); err != nil {
		return oops.In(errDomain).Wrapf(err, "close temp auth file")
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return oops.In(errDomain).Wrapf(err, "rename promoted auth file to %s", dstPath)
	}
	cleanupTmp = false
	return nil
}

// PromoteNewerCodexAuth atomically promotes the newest regular-file candidate auth.json
// whose RFC3339 last_refresh timestamp is strictly newer than canonicalAuthPath.
func PromoteNewerCodexAuth(canonicalAuthPath string, candidatePaths ...string) error {
	return promoteNewerCodexAuth(canonicalAuthPath, candidatePaths...)
}

func promoteNewerAuthFile(canonicalPath string, parseVersion func([]byte) (int64, bool), candidatePaths ...string) (bool, error) {
	cleanCanonical := filepath.Clean(canonicalPath)

	var canonicalVer int64
	var hasCanonical bool
	if canonicalData, err := os.ReadFile(cleanCanonical); err == nil {
		canonicalVer, hasCanonical = parseVersion(canonicalData)
	}

	var bestVer int64
	var bestData []byte
	var hasBest bool
	for _, candidate := range candidatePaths {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		cleanCand := filepath.Clean(candidate)
		if cleanCand == cleanCanonical {
			continue
		}
		fi, err := os.Lstat(cleanCand)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(cleanCand)
		if err != nil {
			continue
		}
		candVer, ok := parseVersion(data)
		if !ok {
			continue
		}
		if !hasBest {
			if !hasCanonical || candVer > canonicalVer {
				bestVer, bestData, hasBest = candVer, data, true
			}
		} else if candVer > bestVer {
			bestVer, bestData = candVer, data
		}
	}
	if !hasBest {
		return false, nil
	}
	if err := writeAuthFileAtomic(cleanCanonical, bestData); err != nil {
		return false, err
	}
	return true, nil
}

func promoteNewerCodexAuth(canonicalAuthPath string, candidatePaths ...string) error {
	_, err := promoteNewerAuthFile(canonicalAuthPath, func(data []byte) (int64, bool) {
		t, ok := parseCodexAuthRefresh(data)
		if !ok {
			return 0, false
		}
		return t.UnixNano(), true
	}, candidatePaths...)
	return err
}

func (p *Provisioner) provisionCodexAuthState() error {
	if p == nil || p.homeDir == "" {
		return nil
	}

	p.mu.Lock()
	srcPath := p.codexAuthSourcePath
	p.mu.Unlock()

	canonicalDir := p.resolveCodexAuthDir()
	destAuthPath := filepath.Join(canonicalDir, "auth.json")
	candidates := []string{filepath.Join(p.homeDir, ".codex", "auth.json")}
	if p.dataDir != "" {
		for _, target := range allRuntimeTargets {
			candidates = append(candidates, filepath.Join(p.runtimeHomeDir(target), ".codex", "auth.json"))
		}
	}
	if err := promoteNewerCodexAuth(destAuthPath, candidates...); err != nil {
		return err
	}

	return p.seedAndLinkAuth(srcPath, canonicalDir, p.symlinkCodexAuthToRuntimes)
}

func (p *Provisioner) symlinkMuseAuthToRuntimes(destAuthPath string) {
	if p.dataDir == "" {
		return
	}
	if _, err := os.Stat(destAuthPath); err != nil {
		return
	}
	primaryMuseDir := filepath.Join(p.homeDir, ".config", "muse")
	ignore(os.MkdirAll(primaryMuseDir, 0o755))
	p.linkOrCopyAsset(destAuthPath, filepath.Join(primaryMuseDir, "auth.json"))

	for _, target := range allRuntimeTargets {
		rtMuseDir := filepath.Join(p.runtimeHomeDir(target), ".config", "muse")
		ignore(os.MkdirAll(rtMuseDir, 0o755))
		p.linkOrCopyAsset(destAuthPath, filepath.Join(rtMuseDir, "auth.json"))
	}
}

func (p *Provisioner) provisionMuseAuthState() error {
	if p == nil || p.homeDir == "" {
		return nil
	}

	p.mu.Lock()
	srcPath := p.museAuthSourcePath
	p.mu.Unlock()

	return p.seedAndLinkAuth(srcPath, p.resolveCanonicalDir("muse", filepath.Join(".config", "muse")), p.symlinkMuseAuthToRuntimes)
}

func parseClaudeCredentialsExpiry(data []byte) (int64, bool) {
	var doc struct {
		ClaudeAiOauth struct {
			AccessToken string `json:"accessToken"`
			ExpiresAt   int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return 0, false
	}
	if strings.TrimSpace(doc.ClaudeAiOauth.AccessToken) == "" {
		return 0, false
	}
	return doc.ClaudeAiOauth.ExpiresAt, true
}

func promoteNewerClaudeCredentials(canonicalPath string, candidatePaths ...string) (bool, error) {
	return promoteNewerAuthFile(canonicalPath, func(data []byte) (int64, bool) {
		exp, ok := parseClaudeCredentialsExpiry(data)
		if !ok || exp <= 0 {
			return 0, false
		}
		return exp, true
	}, candidatePaths...)
}

func (p *Provisioner) symlinkClaudeCredentialsToRuntimes(destPath string) {
	p.symlinkAuthFileToRuntimes(destPath, ".claude", ".credentials.json")
}

func (p *Provisioner) claudeCandidatePaths() []string {
	candidates := []string{filepath.Join(p.homeDir, ".claude", ".credentials.json")}
	if p.dataDir != "" {
		for _, target := range allRuntimeTargets {
			candidates = append(candidates, filepath.Join(p.runtimeHomeDir(target), ".claude", ".credentials.json"))
		}
	}
	return candidates
}

// SyncRefreshedClaudeCredentials promotes any runtime .credentials.json that was
// replaced by a newer atomic rename into the persistent canonical store and
// re-links all runtime directories to share that single file.
func (p *Provisioner) SyncRefreshedClaudeCredentials() error {
	if p == nil || p.homeDir == "" || p.dataDir == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.HasPrefix(p.claudeAuthJSON, "{") {
		return nil
	}
	if _, ok := parseClaudeCredentialsExpiry([]byte(p.claudeAuthJSON)); !ok {
		return nil
	}
	canonicalDir := p.resolveCanonicalDir("claude", ".claude")
	destPath := filepath.Join(canonicalDir, ".credentials.json")
	candidates := p.claudeCandidatePaths()
	promoted, err := promoteNewerClaudeCredentials(destPath, candidates...)
	if err != nil {
		return err
	}
	diverged := promoted
	if !diverged {
		cleanDest := filepath.Clean(destPath)
		for _, cand := range candidates {
			if filepath.Clean(cand) == cleanDest {
				continue
			}
			if fi, lErr := os.Lstat(cand); lErr == nil && fi.Mode().IsRegular() {
				diverged = true
				break
			}
		}
	}
	if diverged {
		p.symlinkClaudeCredentialsToRuntimes(destPath)
	}
	return nil
}

func (p *Provisioner) provisionClaudeAuthState() error {
	if p == nil || p.homeDir == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	raw := p.claudeAuthJSON
	if !strings.HasPrefix(raw, "{") {
		return nil
	}
	if _, ok := parseClaudeCredentialsExpiry([]byte(raw)); !ok {
		return nil
	}
	canonicalDir := p.resolveCanonicalDir("claude", ".claude")
	destPath := filepath.Join(canonicalDir, ".credentials.json")
	if _, err := promoteNewerClaudeCredentials(destPath, p.claudeCandidatePaths()...); err != nil {
		return err
	}
	seedSHAPath := filepath.Join(canonicalDir, ".credentials.seed-sha256")
	if err := seedAuthData([]byte(raw), canonicalDir, destPath, seedSHAPath); err != nil {
		return err
	}
	p.symlinkClaudeCredentialsToRuntimes(destPath)
	return nil
}

func (p *Provisioner) applyOAuthSettings(settings map[string]any, configDir, settingsPath string) error {
	// OAuth / ADC mode: modelProvider must NOT be set to "gemini"
	if mp, exists := settings["modelProvider"]; exists {
		log.Printf("Purging modelProvider=%v from %s (OAuth/ADC mode requires omitting modelProvider)", mp, settingsPath)
		delete(settings, "modelProvider")
	}
	delete(settings, "apiKey")
	if _, exists := settings["useG1Credits"]; !exists {
		settings["useG1Credits"] = true
	}
	if _, exists := settings["trustedWorkspaces"]; !exists {
		settings["trustedWorkspaces"] = []string{"/app"}
	}
	return p.provisionOAuthState(configDir)
}

// SyncSettings writes ~/.gemini/antigravity-cli/settings.json matching the authentication mode.
func (p *Provisioner) SyncSettings(apiKey, model string) error {
	if p == nil || p.homeDir == "" {
		return nil
	}
	configDir := filepath.Join(p.homeDir, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create config directory")
	}

	settingsPath := filepath.Join(configDir, "settings.json")
	settings := make(map[string]any)

	if data, err := os.ReadFile(settingsPath); err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			log.Printf("Corrupted settings.json detected at %s, recreating: %v", settingsPath, err)
			settings = make(map[string]any)
		}
	}

	if apiKey == "" {
		if err := p.applyOAuthSettings(settings, configDir, settingsPath); err != nil {
			return err
		}
	} else {
		// API Key authentication mode
		settings["apiKey"] = apiKey
		settings["modelProvider"] = "gemini"
	}

	if model != "" {
		settings["model"] = model
	}

	updatedData, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to marshal settings.json")
	}

	return p.writeAtomic(settingsPath, string(updatedData))
}

// Sync provisions all runtime requirements into ~/.gemini based on current configuration.
func (p *Provisioner) Sync(ctx context.Context, cfg *config.Config) error {
	if p == nil || p.homeDir == "" {
		return nil
	}
	var cur *config.ConfigData
	if cfg != nil {
		cur = cfg.Current()
		_ = cfg.Engine()
	} else {
		cur = config.DefaultConfigData()
	}

	if cfg != nil {
		if err := ValidateCredentialSources(cur.CredentialSources); err != nil {
			return err
		}
		p.mu.Lock()
		p.oauthTokenSourcePath = strings.TrimSpace(cur.CredentialSources.OAuth.Path)
		p.codexAuthSourcePath = strings.TrimSpace(cur.CredentialSources.Codex.Path)
		p.museAuthSourcePath = strings.TrimSpace(cur.CredentialSources.Muse.Path)
		p.mu.Unlock()
	}
	if err := p.SyncSettings(cur.APIKey, cur.Model); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync settings")
	}

	if err := p.provisionCodexAuthState(); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to provision codex auth state")
	}

	if err := p.provisionMuseAuthState(); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to provision muse auth state")
	}

	if err := p.provisionClaudeAuthState(); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to provision claude auth state")
	}

	if err := p.SyncRules(); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync rules")
	}

	if err := p.SyncMCP(ctx, cfg); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync mcp config")
	}

	if err := p.SyncSkills(); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync skills")
	}

	if err := p.SyncHooks(); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync hooks")
	}

	p.pruneAgyLogDirs()

	return nil
}

func (p *Provisioner) pruneAgyLogDirs() {
	if p == nil {
		return
	}
	var roots []string
	if p.homeDir != "" {
		roots = append(roots, p.homeDir)
	}
	if p.dataDir != "" {
		for _, target := range allRuntimeTargets {
			roots = append(roots, p.runtimeHomeDir(target))
		}
	}
	for _, root := range roots {
		logDir := filepath.Join(root, ".gemini", "antigravity-cli", "log")
		fi, err := os.Lstat(logDir)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			continue
		}
		entries, err := os.ReadDir(logDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "cli-") && strings.HasSuffix(entry.Name(), ".log") {
				ignore(os.Remove(filepath.Join(logDir, entry.Name())))
			}
		}
	}
}

func (*Provisioner) writeAtomic(targetPath, content string) error {
	return writeAtomicWithMode(targetPath, content, 0o600)
}

func writeAtomicWithMode(targetPath, content string, mode os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	pattern := fmt.Sprintf(".%s.tmp.*", filepath.Base(targetPath))
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	tmpName := f.Name()
	defer func() {
		ignore(os.Remove(tmpName))
	}()

	if _, err := f.WriteString(content); err != nil {
		ignore(f.Close())
		return err
	}
	if err := f.Chmod(mode); err != nil {
		ignore(f.Close())
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpName, targetPath); err != nil {
		ignore(os.Remove(targetPath))
		return os.Rename(tmpName, targetPath)
	}
	return nil
}

func ignore(err error) {
	if err != nil {
		return
	}
}
