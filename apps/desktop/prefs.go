package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/oops"
)

const (
	launchAgentLabel = "io.aerial.desktop"
)

// PendingDesktopUpdate records an in-flight desktop self-update initiated by a queued request
// so the relaunched Desktop instance can report the outcome back to setup-wizard.
type PendingDesktopUpdate struct {
	RequestID string `json:"request_id"`
	Version   string `json:"version,omitempty"`
	StartedAt string `json:"started_at"`
}

func clonePendingDesktopUpdate(in *PendingDesktopUpdate) *PendingDesktopUpdate {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

// DesktopPrefs stores user-configurable desktop startup preferences.
type DesktopPrefs struct {
	LaunchAtLogin        bool                  `json:"launch_at_login"`
	AutoStartVM          bool                  `json:"auto_start_vm"`
	KeepAwakeOnPower     *bool                 `json:"keep_awake_on_power,omitempty"`
	ResourceProfile      ResourceProfile       `json:"resource_profile,omitempty"`
	VMCPUs               int                   `json:"vm_cpus,omitempty"`
	VMMemoryGiB          int                   `json:"vm_memory_gib,omitempty"`
	ConfigRepoURL        string                `json:"config_repo_url,omitempty"`
	InstalledVMVersion   string                `json:"installed_vm_version,omitempty"`
	PendingDesktopUpdate *PendingDesktopUpdate `json:"pending_desktop_update,omitempty"`
}

func boolPtr(v bool) *bool {
	return &v
}

func keepAwakeEnabled(prefs DesktopPrefs) bool {
	return prefs.KeepAwakeOnPower != nil && *prefs.KeepAwakeOnPower
}

// PrefsStore persists and loads DesktopPrefs.
type PrefsStore interface {
	Load() (DesktopPrefs, error)
	Save(DesktopPrefs) error
}

// FilePrefsStore persists DesktopPrefs as JSON using atomic temp-file rename.
type FilePrefsStore struct {
	path string
}

// NewFilePrefsStore creates a FilePrefsStore targeting the given JSON file path.
func NewFilePrefsStore(path string) *FilePrefsStore {
	return &FilePrefsStore{path: strings.TrimSpace(path)}
}

// Load reads DesktopPrefs from disk, returning zero-value defaults if the file does not exist.
func (s *FilePrefsStore) Load() (DesktopPrefs, error) {
	if s.path == "" {
		return DesktopPrefs{}, oops.In(errDomain).New("preferences path is required")
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DesktopPrefs{}, nil
		}
		return DesktopPrefs{}, oops.In(errDomain).With("path", s.path).Wrapf(err, "read preferences file")
	}
	var prefs DesktopPrefs
	if err := json.Unmarshal(raw, &prefs); err != nil {
		slog.Warn("corrupt preferences JSON; falling back to defaults", "path", s.path, "error", err)
		return DesktopPrefs{}, nil
	}
	return prefs, nil
}

// Save writes DesktopPrefs to disk atomically via a temporary file and rename.
func (s *FilePrefsStore) Save(prefs DesktopPrefs) error {
	if s.path == "" {
		return oops.In(errDomain).New("preferences path is required")
	}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal preferences JSON")
	}
	data = append(data, '\n')
	return writeFileAtomic(s.path, data, 0o600)
}

// LaunchAgentManager manages OS login-item registration for the desktop app.
type LaunchAgentManager interface {
	SetEnabled(enabled bool) error
}

// DarwinLaunchAgentManager manages ~/Library/LaunchAgents/io.aerial.desktop.plist on macOS.
type DarwinLaunchAgentManager struct {
	plistPath string
	execPath  string
}

// DefaultLaunchAgentPlistPath returns ~/Library/LaunchAgents/io.aerial.desktop.plist.
func DefaultLaunchAgentPlistPath(homeDir string) string {
	return filepath.Join(homeDir, "Library", "LaunchAgents", launchAgentLabel+".plist")
}

// NewDarwinLaunchAgentManager creates a LaunchAgent manager with injectable plist and executable paths.
func NewDarwinLaunchAgentManager(plistPath, execPath string) *DarwinLaunchAgentManager {
	return &DarwinLaunchAgentManager{
		plistPath: strings.TrimSpace(plistPath),
		execPath:  strings.TrimSpace(execPath),
	}
}

// SetEnabled installs or removes the macOS LaunchAgent plist.
func (m *DarwinLaunchAgentManager) SetEnabled(enabled bool) error {
	if m.plistPath == "" {
		return oops.In(errDomain).New("launch agent plist path is required")
	}
	if !enabled {
		if err := os.Remove(m.plistPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return oops.In(errDomain).With("plist_path", m.plistPath).Wrapf(err, "remove launch agent plist")
		}
		return nil
	}

	execPath := m.execPath
	if execPath == "" {
		resolved, err := os.Executable()
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "resolve executable path for launch agent")
		}
		execPath = resolved
	}

	plist, err := renderLaunchAgentPlist(launchAgentLabel, execPath)
	if err != nil {
		return err
	}
	return writeFileAtomic(m.plistPath, plist, 0o644)
}

func renderLaunchAgentPlist(label, execPath string) ([]byte, error) {
	var escapedLabel bytes.Buffer
	if err := xml.EscapeText(&escapedLabel, []byte(label)); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "escape launch agent label")
	}
	var escapedExec bytes.Buffer
	if err := xml.EscapeText(&escapedExec, []byte(execPath)); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "escape launch agent executable path")
	}

	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`, escapedLabel.String(), escapedExec.String())
	return []byte(content), nil
}

func writeFileAtomic(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return oops.In(errDomain).With("dir", dir).Wrapf(err, "create parent directory")
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return oops.In(errDomain).With("dir", dir).Wrapf(err, "create temporary file")
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return oops.In(errDomain).With("path", targetPath).Wrapf(err, "write temporary file")
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return oops.In(errDomain).With("path", targetPath).Wrapf(err, "chmod temporary file")
	}
	if err := tmp.Close(); err != nil {
		return oops.In(errDomain).With("path", targetPath).Wrapf(err, "close temporary file")
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return oops.In(errDomain).With("path", targetPath).Wrapf(err, "rename temporary file")
	}
	cleanup = false
	return nil
}
