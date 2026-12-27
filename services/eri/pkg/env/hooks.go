package env

import (
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Default canonical claude settings.json hooks configuration.
const defaultCanonicalClaudeSettingsJSON = `{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "hook-guard pre-invocation"
          }
        ]
      }
    ],
    "PreToolUse": [
      {
        "matcher": ".*",
        "hooks": [
          {
            "type": "command",
            "command": "hook-guard all"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "matcher": "Edit|MultiEdit|Write",
        "hooks": [
          {
            "type": "command",
            "command": "hook-guard post-batch"
          }
        ]
      }
    ]
  }
}`

// Default canonical codex hooks.json hooks configuration.
const defaultCanonicalCodexHooksJSON = `{
  "hooks": {
    "UserPromptSubmit": [
      {
        "type": "command",
        "command": "/usr/local/bin/hook-guard pre-invocation",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/hook-guard pre-invocation"
          }
        ]
      }
    ],
    "PreToolUse": [
      {
        "matcher": ".*",
        "type": "command",
        "command": "/usr/local/bin/hook-guard all",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/hook-guard all"
          }
        ]
      }
    ]
  }
}`

// Default canonical hooks.json payload used when external file is absent.
const defaultCanonicalHooksJSON = `{"share-guard":{"PreToolUse":[{"matcher":"replace_file_content|write_to_file|edit_file|write_file|run_command","hooks":[{"type":"command","command":"hook-guard share","timeout":5}]}]},"live-state-guard":{"PreToolUse":[{"matcher":"replace_file_content|write_to_file|edit_file|write_file|run_command","hooks":[{"type":"command","command":"hook-guard live-state","timeout":5}]}]},"schedule-guard":{"PreToolUse":[{"matcher":"schedule|run_command|manage_task|manage_subagents|view_file|read_file","hooks":[{"type":"command","command":"hook-guard schedule","timeout":5}]}]},"batch-guard":{"PreInvocation":[{"type":"command","command":"hook-guard pre-invocation","timeout":5}],"PreToolUse":[{"matcher":"view_file|read_file|replace_file_content|write_to_file|edit_file|write_file|run_command","hooks":[{"type":"command","command":"hook-guard batch","timeout":5}]}],"PostToolUse":[{"matcher":"replace_file_content|write_to_file|edit_file|write_file","hooks":[{"type":"command","command":"hook-guard post-batch","timeout":5}]}]},"search-guard":{"PreToolUse":[{"matcher":"run_command|call_mcp_tool","hooks":[{"type":"command","command":"hook-guard search","timeout":5}]}]},"commit-guard":{"PreToolUse":[{"matcher":"run_command|call_mcp_tool","hooks":[{"type":"command","command":"hook-guard commit","timeout":5}]}]},"tool-profile-guard":{"PreToolUse":[{"matcher":".*","hooks":[{"type":"command","command":"hook-guard tool-profile","timeout":5}]}]},"trace-announce":{"PreToolUse":[{"matcher":"call_mcp_tool","hooks":[{"type":"command","command":"hook-guard trace","timeout":5}]}]},"custom-hooks":{"PreToolUse":[{"matcher":".*","hooks":[{"type":"command","command":"hook-guard custom","timeout":5}]}]}}`

// DefaultHooksSearchPaths defines priority search roots for hook assets.
var DefaultHooksSearchPaths = []string{
	"/share/aerial/scripts/hooks", "/app/scripts/hooks", "./scripts/hooks", "../scripts/hooks", "../../scripts/hooks", "../../../scripts/hooks", "../../../../scripts/hooks",
}

func (p *Provisioner) copyHookScriptsToTarget(hooksDir, targetHooksScriptsDir string) {
	if hooksDir == "" {
		return
	}
	if err := os.MkdirAll(targetHooksScriptsDir, 0o755); err != nil {
		log.Printf("[Env] Warning: failed to mkdir %s for hook scripts: %v", targetHooksScriptsDir, err)
		return
	}

	entries, err := os.ReadDir(hooksDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == "hooks.json" {
			continue
		}
		srcPath := filepath.Join(hooksDir, entry.Name())
		dstPath := filepath.Join(targetHooksScriptsDir, entry.Name())

		scriptData, rErr := os.ReadFile(srcPath)
		if rErr != nil {
			continue
		}
		if wErr := p.writeAtomic(dstPath, string(scriptData)); wErr != nil {
			log.Printf("[Env] Warning: failed to write hook script %s: %v", dstPath, wErr)
		} else {
			ignore(os.Chmod(dstPath, 0o755))
		}
	}
}

func (p *Provisioner) provisionTargetHooks(targetGemini, hooksJSONContent, hooksDir string) {
	configDir := filepath.Join(targetGemini, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		log.Printf("[Env] Warning: failed to mkdir %s for hooks: %v", configDir, err)
		return
	}

	// Write hooks.json
	targetHooksJSON := filepath.Join(configDir, "hooks.json")
	if err := p.writeAtomic(targetHooksJSON, hooksJSONContent); err != nil {
		log.Printf("[Env] Warning: failed to write hooks.json to %s: %v", targetHooksJSON, err)
	}

	// Copy hook scripts if source directory exists
	targetHooksScriptsDir := filepath.Join(configDir, "hooks")
	p.copyHookScriptsToTarget(hooksDir, targetHooksScriptsDir)
}

func (p *Provisioner) provisionTargetClaudeSettings(claudeDir string) {
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		log.Printf("[Env] Warning: failed to mkdir %s for claude settings: %v", claudeDir, err)
		return
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	if err := p.writeAtomic(settingsPath, defaultCanonicalClaudeSettingsJSON); err != nil {
		log.Printf("[Env] Warning: failed to write settings.json to %s: %v", claudeDir, err)
	}
}

func (p *Provisioner) provisionTargetCodexHooks(codexDir string) {
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		log.Printf("[Env] Warning: failed to mkdir %s for codex hooks: %v", codexDir, err)
		return
	}
	hooksPath := filepath.Join(codexDir, "hooks.json")
	if err := p.writeAtomic(hooksPath, defaultCanonicalCodexHooksJSON); err != nil {
		log.Printf("[Env] Warning: failed to write hooks.json to %s: %v", codexDir, err)
	}
}

const hookKeyMatcher = "matcher"

func defaultMuseHooks() map[string]any {
	return map[string]any{
		"UserPromptSubmit": []any{
			map[string]any{
				mcpKeyType:    mcpKeyCommand,
				mcpKeyCommand: "/usr/local/bin/hook-guard pre-invocation",
				mcpKeyHooks: []any{
					map[string]any{
						mcpKeyType:    mcpKeyCommand,
						mcpKeyCommand: "/usr/local/bin/hook-guard pre-invocation",
					},
				},
			},
		},
		"PreToolUse": []any{
			map[string]any{
				hookKeyMatcher: ".*",
				mcpKeyType:     mcpKeyCommand,
				mcpKeyCommand:  "/usr/local/bin/hook-guard all",
				mcpKeyHooks: []any{
					map[string]any{
						mcpKeyType:    mcpKeyCommand,
						mcpKeyCommand: "/usr/local/bin/hook-guard all",
					},
				},
			},
		},
		"PostToolUse": []any{
			map[string]any{
				hookKeyMatcher: "edit_file|write_file|Edit|MultiEdit|Write",
				mcpKeyType:     mcpKeyCommand,
				mcpKeyCommand:  "/usr/local/bin/hook-guard post-batch",
				mcpKeyHooks: []any{
					map[string]any{
						mcpKeyType:    mcpKeyCommand,
						mcpKeyCommand: "/usr/local/bin/hook-guard post-batch",
					},
				},
			},
		},
	}
}

func (p *Provisioner) provisionTargetMuseHooks(museConfigDir string) {
	if err := os.MkdirAll(museConfigDir, 0o755); err != nil {
		log.Printf("[Env] Warning: failed to mkdir %s for muse hooks: %v", museConfigDir, err)
		return
	}
	settingsPath := filepath.Join(museConfigDir, "settings.json")
	mcpServers := make(map[string]any)
	if data, err := os.ReadFile(settingsPath); err == nil && len(data) > 0 {
		var existing map[string]any
		if uErr := json.Unmarshal(data, &existing); uErr == nil && existing != nil {
			if servers, ok := existing[mcpKeyMCPServers].(map[string]any); ok && servers != nil {
				mcpServers = servers
			}
		}
	}

	settings := map[string]any{
		"schema_version": 1,
		mcpKeyMCPServers: mcpServers,
		mcpKeyHooks:      defaultMuseHooks(),
	}

	payload, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		log.Printf("[Env] Warning: failed to marshal muse settings.json for %s: %v", museConfigDir, err)
		return
	}

	if err := p.writeAtomic(settingsPath, string(payload)); err != nil {
		log.Printf("[Env] Warning: failed to write settings.json to %s: %v", museConfigDir, err)
	}
}

func (p *Provisioner) resolveHooksSource() (string, string) {
	hooksDir := resolveDir(p.hooksDir, DefaultHooksSearchPaths)
	if fi, err := os.Stat(hooksDir); err != nil || !fi.IsDir() {
		hooksDir = ""
	}
	hooksJSONContent := defaultCanonicalHooksJSON
	if hooksDir != "" {
		sourceHooksJSON := filepath.Join(hooksDir, "hooks.json")
		if data, err := os.ReadFile(sourceHooksJSON); err == nil && strings.TrimSpace(string(data)) != "" {
			hooksJSONContent = string(data)
		}
	}
	return hooksJSONContent, hooksDir
}

func collectCustomHooks(srcDir string) (map[string]os.FileMode, bool) {
	allowed := make(map[string]os.FileMode)
	if srcDir == "" {
		return allowed, true
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return allowed, true
		}
		log.Printf("[Env] Warning: failed to read custom hooks dir %s: %v", srcDir, err)
		return nil, false
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || name == "hooks.json" {
			continue
		}
		srcPath := filepath.Join(srcDir, name)
		fi, sErr := os.Stat(srcPath)
		if sErr != nil {
			if !errors.Is(sErr, os.ErrNotExist) {
				log.Printf("[Env] Warning: failed to stat custom hook %s: %v", srcPath, sErr)
				return nil, false
			}
			continue
		}
		if fi.IsDir() {
			continue
		}
		allowed[name] = fi.Mode().Perm()
	}
	return allowed, true
}

func pruneDirExcept(dir string, keep map[string]os.FileMode) {
	existing, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range existing {
		if _, ok := keep[entry.Name()]; !ok {
			ignore(os.Remove(filepath.Join(dir, entry.Name())))
		}
	}
}

func (*Provisioner) reconcileCustomHooks(srcDir, dstDir string) {
	allowed, ok := collectCustomHooks(srcDir)
	if !ok {
		return
	}
	if len(allowed) == 0 {
		pruneDirExcept(dstDir, allowed)
		return
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		log.Printf("[Env] Warning: failed to mkdir %s for custom hooks: %v", dstDir, err)
		return
	}
	pruneDirExcept(dstDir, allowed)

	for _, name := range slices.Sorted(maps.Keys(allowed)) {
		mode := allowed[name]
		srcPath := filepath.Join(srcDir, name)
		dstPath := filepath.Join(dstDir, name)
		data, rErr := os.ReadFile(srcPath)
		if rErr != nil {
			log.Printf("[Env] Warning: failed to read custom hook script %s: %v", srcPath, rErr)
			continue
		}
		if wErr := writeAtomicWithMode(dstPath, string(data), mode); wErr != nil {
			log.Printf("[Env] Warning: failed to write custom hook script %s: %v", dstPath, wErr)
		}
	}
}

func (p *Provisioner) syncHooksForHome(home, hooksJSONContent, hooksDir string) {
	p.provisionTargetHooks(filepath.Join(home, ".gemini"), hooksJSONContent, hooksDir)
	p.reconcileCustomHooks(p.customHooksDir, filepath.Join(home, ".gemini", "config", "hooks", "custom"))
	p.provisionTargetClaudeSettings(filepath.Join(home, ".claude"))
	p.provisionTargetCodexHooks(filepath.Join(home, ".codex"))
	p.provisionTargetMuseHooks(filepath.Join(home, ".config", "muse"))
}

func (p *Provisioner) profileRuntimeHomes() []string {
	if p.dataDir == "" {
		return nil
	}
	runtimesDir := filepath.Join(p.dataDir, "runtimes")
	entries, err := os.ReadDir(runtimesDir)
	if err != nil {
		return nil
	}
	var homes []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ProfileRuntimePrefix) {
			homes = append(homes, filepath.Join(runtimesDir, entry.Name()))
		}
	}
	return homes
}

// SyncHooks provisions hooks.json and executable hook scripts into primary ~/.gemini and all runtime targets.
func (p *Provisioner) SyncHooks() error {
	if p == nil || p.homeDir == "" {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	hooksJSONContent, hooksDir := p.resolveHooksSource()

	homes := []string{p.homeDir}
	if p.dataDir != "" {
		for _, target := range allRuntimeTargets {
			homes = append(homes, p.runtimeHomeDir(target))
		}
		homes = append(homes, p.profileRuntimeHomes()...)
	}
	for _, home := range homes {
		p.syncHooksForHome(home, hooksJSONContent, hooksDir)
	}

	log.Printf("[Env] Synchronized lifecycle hooks across %d runtime targets", len(homes))
	return nil
}
