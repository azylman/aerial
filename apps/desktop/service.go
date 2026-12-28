package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
)

const (
	errDomain = "desktop.service"

	EventVMStatus   = "vm:status"
	EventVMProgress = "vm:progress"
	EventVMProfile  = "vm:profile"
	EventVMSnapshot = "vm:snapshot"
	EventVMLog      = "vm:log"

	defaultLogLines         = 200
	maxActivityLogLines     = 500
	defaultConsolePath      = "/console/"
	defaultDiscordURL       = "https://discord.com/channels/@me"
	wizardStatusTimeout     = 1500 * time.Millisecond
	buildConcurrencyTimeout = 15 * time.Second
	minBuildConcurrency     = 1
	maxBuildConcurrency     = 6
	minPopoverHeight        = 160
	maxPopoverHeight        = 560
)

// ResourceProfile identifies the VM CPU/RAM allocation preset.
type ResourceProfile string

const (
	ResourceProfileStandard ResourceProfile = "standard"
	ResourceProfileCompact  ResourceProfile = "compact"
	ResourceProfileCustom   ResourceProfile = "custom"
)

// BuildConcurrencySettings reports per-build max parallel chunk concurrency from the cluster.
type BuildConcurrencySettings struct {
	MaxActiveChunks  int  `json:"max_active_chunks"`
	Configured       bool `json:"configured"`
	Min              int  `json:"min"`
	Max              int  `json:"max"`
	BootstrapDefault int  `json:"bootstrap_default"`
	Available        bool `json:"available"`
}

// VersionInfo reports the desktop app and VM image release versions.
type VersionInfo struct {
	DesktopVersion string `json:"desktop_version"`
	VMVersion      string `json:"vm_version"`
}

// EventEmitter publishes asynchronous desktop events to the frontend.
type EventEmitter interface {
	Emit(event string, data any)
}

// ImageFetcher downloads and verifies VM disk images.
type ImageFetcher interface {
	Fetch(ctx context.Context, version, arch, destDir string, progress installer.ProgressFunc) (string, error)
}

// BrowserOpener opens an HTTP(S) URL in the user's default browser.
type BrowserOpener func(url string) error

// ProgressEvent reports image download or VM lifecycle progress to the frontend.
type ProgressEvent struct {
	Stage          string  `json:"stage"`
	Percent        float64 `json:"percent"`
	Indeterminate  bool    `json:"indeterminate,omitempty"`
	NonCancellable bool    `json:"non_cancellable,omitempty"`
	Downloaded     int64   `json:"downloaded,omitempty"`
	Total          int64   `json:"total,omitempty"`
	BytesPerSec    int64   `json:"bytes_per_sec,omitempty"`
	PartIndex      int     `json:"part_index,omitempty"`
	PartCount      int     `json:"part_count,omitempty"`
	Message        string  `json:"message,omitempty"`
	Detail         string  `json:"detail,omitempty"`
	StartedAt      int64   `json:"started_at,omitempty"`
}

type stageReporter interface {
	SetStageFunc(fn installer.StageFunc)
}

type progressReporter interface {
	SetProgressReporter(fn func(stage, message, detail string))
}

type logReporter interface {
	SetLogReporter(fn func(line string))
}

// WizardSummary holds live connected-app and Discord link metadata from setup-wizard.
type WizardSummary struct {
	DiscordChannelURL  string   `json:"discord_channel_url,omitempty"`
	DiscordWebURL      string   `json:"discord_web_url,omitempty"`
	DiscordChannelName string   `json:"discord_channel_name,omitempty"`
	ConnectedApps      []string `json:"connected_apps,omitempty"`
}

// ServiceSnapshot is a consistent point-in-time view of the desktop service state.
type ServiceSnapshot struct {
	Status                  vm.VMStatus       `json:"status"`
	Profile                 ResourceProfile   `json:"profile"`
	VMResources             vm.VMResources    `json:"vm_resources"`
	ResourceLimits          vm.ResourceLimits `json:"resource_limits"`
	SupportsResourceProfile bool              `json:"supports_resource_profile"`
	SupportsKeepAwake       bool              `json:"supports_keep_awake"`
	SupportsSelfUpdate      bool              `json:"supports_self_update"`
	LastSelfUpdateError     string            `json:"last_self_update_error,omitempty"`
	SetupComplete           bool              `json:"setup_complete"`
	ConfigRepoURL           string            `json:"config_repo_url,omitempty"`
	Wizard                  *WizardSummary    `json:"wizard,omitempty"`
	Progress                *ProgressEvent    `json:"progress,omitempty"`
	ActiveOp                string            `json:"active_op,omitempty"`
}

// DesktopServiceConfig configures a DesktopService instance.
type DesktopServiceConfig struct {
	Driver                       vm.VMDriver
	Fetcher                      ImageFetcher
	HTTPClient                   *http.Client
	Emitter                      EventEmitter
	OpenBrowser                  BrowserOpener
	Quitter                      func()
	Hider                        func()
	SettingsShower               func()
	OnboardingShower             func()
	PrefsStore                   PrefsStore
	LaunchAgent                  LaunchAgentManager
	SleepInhibitor               SleepInhibitor
	SelfUpdater                  SelfUpdater
	AppBundlePath                string
	SelfUpdateErrorPath          string
	DefaultKeepAwakeOnPower      func() bool
	HostResourceDetector         func() vm.HostResources
	DesktopVersion               string
	ReleaseVersion               string
	ImageDir                     string
	LogDir                       string
	ConsoleURL                   string
	InitialProfile               ResourceProfile
	DisableResourceProfile       bool
	UpdateQueuePollInterval      time.Duration
	UpdateQueueHeartbeatInterval time.Duration
}

// DesktopService coordinates the local VM lifecycle, image downloads, and tray UI events.
type DesktopService struct {
	driver                       vm.VMDriver
	fetcher                      ImageFetcher
	httpClient                   *http.Client
	prefsStore                   PrefsStore
	launchAgent                  LaunchAgentManager
	sleepInhibitor               SleepInhibitor
	selfUpdater                  SelfUpdater
	appBundlePath                string
	selfUpdateErrorPath          string
	desktopVersion               string
	releaseVersion               string
	imageDir                     string
	logDir                       string
	consoleURL                   string
	supportsResourceProfile      bool
	resourceLimits               vm.ResourceLimits
	updateQueuePollInterval      time.Duration
	updateQueueHeartbeatInterval time.Duration

	mu                  sync.RWMutex
	emitter             EventEmitter
	openBrowser         BrowserOpener
	quitter             func()
	forceQuitter        func()
	hider               func()
	popoverResizer      func(height int)
	settingsShower      func()
	onboardingShower    func()
	profile             ResourceProfile
	prefs               DesktopPrefs
	vmCfg               vm.VMConfig
	lastStatus          vm.VMStatus
	setupComplete       bool
	lastSnapshotRepoURL string
	wizardSummary       *WizardSummary
	progress            *ProgressEvent
	activeOp            string
	opCancel            context.CancelFunc
	starting            bool
	opStartedAt         int64
	partIndex           int
	partCount           int
	selfUpdateLaunched  bool
	pendingReport       *SystemUpdateReportRequest

	pollMu             sync.Mutex
	pollCancel         context.CancelFunc
	pollDone           chan struct{}
	updatePollDone     chan struct{}
	updateQueueRunning atomic.Bool

	logMu        sync.RWMutex
	activityLogs []string
}

// NewDesktopService constructs a DesktopService with explicit dependencies.
func NewDesktopService(cfg DesktopServiceConfig) (*DesktopService, error) {
	if cfg.Driver == nil {
		return nil, oops.In(errDomain).New("VM driver is required")
	}
	var initialPrefs DesktopPrefs
	if cfg.PrefsStore != nil {
		loaded, err := cfg.PrefsStore.Load()
		if err != nil {
			slog.Warn("failed to load desktop preferences; falling back to defaults", "error", err)
		} else {
			initialPrefs = loaded
		}
	}
	detector := cfg.HostResourceDetector
	if detector == nil {
		detector = vm.DetectHostResources
	}
	resourceLimits := vm.ComputeResourceLimits(detector())

	profile := cfg.InitialProfile
	var vmCfg vm.VMConfig
	if initialPrefs.ResourceProfile == ResourceProfileCustom && initialPrefs.VMCPUs > 0 && initialPrefs.VMMemoryGiB > 0 {
		profile = ResourceProfileCustom
		vmCfg = vm.DefaultVMConfig()
		vmCfg.CPUs = initialPrefs.VMCPUs
		vmCfg.MemoryGiB = initialPrefs.VMMemoryGiB
	} else {
		if initialPrefs.ResourceProfile == ResourceProfileStandard || initialPrefs.ResourceProfile == ResourceProfileCompact {
			profile = initialPrefs.ResourceProfile
		}
		if profile == "" {
			profile = ResourceProfileStandard
		}
		var err error
		vmCfg, err = configForProfile(profile)
		if err != nil {
			return nil, err
		}
	}
	clamped, changed := vm.ClampVMResources(
		vm.VMResources{CPUs: vmCfg.CPUs, MemoryGiB: vmCfg.MemoryGiB},
		resourceLimits,
	)
	vmCfg.CPUs = clamped.CPUs
	vmCfg.MemoryGiB = clamped.MemoryGiB
	if changed && profile != ResourceProfileCustom {
		profile = ResourceProfileCustom
	}
	initialPrefs.ResourceProfile = profile
	if profile == ResourceProfileCustom {
		initialPrefs.VMCPUs = vmCfg.CPUs
		initialPrefs.VMMemoryGiB = vmCfg.MemoryGiB
	}
	initialPrefs.ConfigRepoURL = normalizeConfigRepoURL(initialPrefs.ConfigRepoURL)
	if initialPrefs.KeepAwakeOnPower == nil {
		defaultKeepAwake := false
		if cfg.SleepInhibitor != nil && cfg.DefaultKeepAwakeOnPower != nil {
			defaultKeepAwake = cfg.DefaultKeepAwakeOnPower()
		}
		initialPrefs.KeepAwakeOnPower = boolPtr(defaultKeepAwake)
	}
	consoleURL := strings.TrimSpace(cfg.ConsoleURL)
	if consoleURL == "" {
		consoleURL = fmt.Sprintf("http://127.0.0.1:%d%s", vmCfg.GatewayPort, defaultConsolePath)
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{},
			Timeout:   wizardStatusTimeout,
		}
	}
	svc := &DesktopService{
		driver:                       cfg.Driver,
		fetcher:                      cfg.Fetcher,
		httpClient:                   httpClient,
		prefsStore:                   cfg.PrefsStore,
		launchAgent:                  cfg.LaunchAgent,
		sleepInhibitor:               cfg.SleepInhibitor,
		selfUpdater:                  cfg.SelfUpdater,
		appBundlePath:                strings.TrimSpace(cfg.AppBundlePath),
		selfUpdateErrorPath:          strings.TrimSpace(cfg.SelfUpdateErrorPath),
		emitter:                      cfg.Emitter,
		openBrowser:                  cfg.OpenBrowser,
		quitter:                      cfg.Quitter,
		hider:                        cfg.Hider,
		settingsShower:               cfg.SettingsShower,
		onboardingShower:             cfg.OnboardingShower,
		desktopVersion:               strings.TrimSpace(cfg.DesktopVersion),
		releaseVersion:               strings.TrimSpace(cfg.ReleaseVersion),
		imageDir:                     strings.TrimSpace(cfg.ImageDir),
		logDir:                       strings.TrimSpace(cfg.LogDir),
		consoleURL:                   consoleURL,
		supportsResourceProfile:      !cfg.DisableResourceProfile,
		resourceLimits:               resourceLimits,
		updateQueuePollInterval:      cfg.UpdateQueuePollInterval,
		updateQueueHeartbeatInterval: cfg.UpdateQueueHeartbeatInterval,
		profile:                      profile,
		prefs:                        initialPrefs,
		lastSnapshotRepoURL:          initialPrefs.ConfigRepoURL,
		vmCfg:                        vmCfg,
		lastStatus:                   vm.VMStatus{State: vm.VMStateNotInstalled},
	}
	if sr, ok := cfg.Fetcher.(stageReporter); ok {
		sr.SetStageFunc(svc.handleFetchStage)
	}
	if pr, ok := cfg.Driver.(progressReporter); ok {
		pr.SetProgressReporter(svc.handleDriverProgress)
	}
	if lr, ok := cfg.Driver.(logReporter); ok {
		lr.SetLogReporter(svc.handleDriverLog)
	}
	return svc, nil
}

// SetEmitter attaches or replaces the EventEmitter (used during Wails bootstrap).
func (s *DesktopService) SetEmitter(emitter EventEmitter) {
	s.mu.Lock()
	s.emitter = emitter
	s.mu.Unlock()
}

// SetBrowserOpener attaches or replaces the BrowserOpener (used during Wails bootstrap).
func (s *DesktopService) SetBrowserOpener(opener BrowserOpener) {
	s.mu.Lock()
	s.openBrowser = opener
	s.mu.Unlock()
}

// SetQuitter attaches or replaces the application quit callback (used during Wails bootstrap).
func (s *DesktopService) SetQuitter(quitter func()) {
	s.mu.Lock()
	s.quitter = quitter
	s.mu.Unlock()
}

// SetHider attaches or replaces the window hide callback (used during Wails bootstrap).
func (s *DesktopService) SetHider(hider func()) {
	s.mu.Lock()
	s.hider = hider
	s.mu.Unlock()
}

// SetPopoverResizer attaches or replaces the popover height resize callback (used during Wails bootstrap).
func (s *DesktopService) SetPopoverResizer(resizer func(height int)) {
	s.mu.Lock()
	s.popoverResizer = resizer
	s.mu.Unlock()
}

// SetSettingsShower attaches or replaces the callback that opens the native Settings window.
func (s *DesktopService) SetSettingsShower(shower func()) {
	s.mu.Lock()
	s.settingsShower = shower
	s.mu.Unlock()
}

// SetOnboardingShower attaches or replaces the callback that opens the native Onboarding window.
func (s *DesktopService) SetOnboardingShower(shower func()) {
	s.mu.Lock()
	s.onboardingShower = shower
	s.mu.Unlock()
}

// ShowSettings opens and focuses the dedicated native Settings window.
func (s *DesktopService) ShowSettings() error {
	s.mu.RLock()
	shower := s.settingsShower
	s.mu.RUnlock()
	if shower == nil {
		return oops.In(errDomain).New("settings window is not configured")
	}
	shower()
	return nil
}

// ShowOnboarding opens and focuses the dedicated native Onboarding window.
func (s *DesktopService) ShowOnboarding() error {
	s.mu.RLock()
	shower := s.onboardingShower
	s.mu.RUnlock()
	if shower == nil {
		return oops.In(errDomain).New("onboarding window is not configured")
	}
	shower()
	return nil
}

// VersionInfo returns the desktop app and VM image versions.
func (s *DesktopService) VersionInfo() VersionInfo {
	return VersionInfo{
		DesktopVersion: s.desktopVersion,
		VMVersion:      s.installedVMVersion(),
	}
}

// Quit terminates the desktop application via the configured quitter callback.
func (s *DesktopService) Quit() error {
	s.mu.RLock()
	quitter := s.quitter
	s.mu.RUnlock()
	if quitter == nil {
		return oops.In(errDomain).New("quitter is not configured")
	}
	quitter()
	return nil
}

// StopAndQuit stops the VM if it is currently running, then terminates the desktop application.
func (s *DesktopService) StopAndQuit(ctx context.Context) error {
	st, err := s.driver.Status(ctx)
	if err == nil && st.State == vm.VMStateRunning {
		if stopErr := s.Stop(ctx); stopErr != nil {
			return stopErr
		}
	}
	return s.Quit()
}

// OpenURL validates that rawURL uses the https:// scheme and opens it in the user's default browser.
func (s *DesktopService) OpenURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		return oops.In(errDomain).With("url", trimmed).New("only https:// URLs are allowed")
	}
	return s.openURL(parsed.String())
}

// OpenLogFolder opens the configured desktop log directory in the OS file manager.
func (s *DesktopService) OpenLogFolder() error {
	if s.logDir == "" {
		return oops.In(errDomain).New("log directory is not configured")
	}
	slashed := filepath.ToSlash(s.logDir)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	target := (&url.URL{Scheme: "file", Path: slashed}).String()
	return s.openURL(target)
}

// BuildDiagnostics formats a concise plain-text diagnostics bundle for support and debugging.
func (s *DesktopService) BuildDiagnostics(ctx context.Context) (string, error) {
	snap := s.Snapshot()
	st := snap.Status
	if liveStatus, err := s.driver.Status(ctx); err == nil {
		st = liveStatus
	}

	activeOp := snap.ActiveOp
	if activeOp == "" {
		activeOp = "none"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Aerial Desktop Diagnostics\n")
	fmt.Fprintf(&b, "Desktop Version: %s\n", s.desktopVersion)
	fmt.Fprintf(&b, "VM Version: %s\n", s.releaseVersion)
	fmt.Fprintf(&b, "OS/Arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "VM State: %s\n", st.State)
	fmt.Fprintf(&b, "VM Resources: %d CPUs, %d GiB RAM, %d GiB disk\n", st.CPUs, st.MemoryGiB, st.DiskGiB)
	fmt.Fprintf(&b, "Resource Profile: %s\n", snap.Profile)
	fmt.Fprintf(&b, "Active Operation: %s\n", activeOp)
	fmt.Fprintf(&b, "\n--- Recent VM Logs (last 100 lines) ---\n")

	logs, err := s.GetLogs(ctx, 100)
	if err != nil {
		fmt.Fprintf(&b, "(logs unavailable: %v)\n", err)
	} else if len(logs) == 0 {
		fmt.Fprintf(&b, "(no logs)\n")
	} else {
		for _, line := range logs {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

// Hide hides the desktop popover window back to the system tray via the configured hider callback.
func (s *DesktopService) Hide() error {
	s.mu.RLock()
	hider := s.hider
	s.mu.RUnlock()
	if hider == nil {
		return oops.In(errDomain).New("hider is not configured")
	}
	hider()
	return nil
}

// ResizePopover adjusts the tray popover window height within [160, 560] pixels.
// It is a no-op returning nil when no popover resizer is configured.
func (s *DesktopService) ResizePopover(height int) error {
	s.mu.RLock()
	resizer := s.popoverResizer
	s.mu.RUnlock()
	if resizer == nil {
		return nil
	}
	clamped := max(minPopoverHeight, min(maxPopoverHeight, height))
	resizer(clamped)
	return nil
}

// GetPreferences returns the current desktop startup preferences.
func (s *DesktopService) GetPreferences() DesktopPrefs {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.prefs
	cp.PendingDesktopUpdate = clonePendingDesktopUpdate(s.prefs.PendingDesktopUpdate)
	return cp
}

// SetPreferences updates and persists desktop startup preferences and macOS LaunchAgent state.
func (s *DesktopService) SetPreferences(prefs DesktopPrefs) (DesktopPrefs, error) {
	s.mu.RLock()
	prefs.ResourceProfile = s.prefs.ResourceProfile
	prefs.VMCPUs = s.prefs.VMCPUs
	prefs.VMMemoryGiB = s.prefs.VMMemoryGiB
	prefs.InstalledVMVersion = s.prefs.InstalledVMVersion
	prefs.PendingDesktopUpdate = clonePendingDesktopUpdate(s.prefs.PendingDesktopUpdate)
	if prefs.KeepAwakeOnPower == nil {
		prefs.KeepAwakeOnPower = boolPtr(keepAwakeEnabled(s.prefs))
	} else {
		prefs.KeepAwakeOnPower = boolPtr(*prefs.KeepAwakeOnPower)
	}
	if prefs.ConfigRepoURL == "" {
		prefs.ConfigRepoURL = s.prefs.ConfigRepoURL
	} else {
		prefs.ConfigRepoURL = normalizeConfigRepoURL(prefs.ConfigRepoURL)
	}
	s.mu.RUnlock()
	if s.launchAgent != nil {
		if err := s.launchAgent.SetEnabled(prefs.LaunchAtLogin); err != nil {
			return s.GetPreferences(), oops.In(errDomain).Wrapf(err, "update launch at login")
		}
	}
	if s.prefsStore != nil {
		if err := s.prefsStore.Save(prefs); err != nil {
			return s.GetPreferences(), oops.In(errDomain).Wrapf(err, "save desktop preferences")
		}
	}
	s.mu.Lock()
	prefs.ResourceProfile = s.prefs.ResourceProfile
	prefs.VMCPUs = s.prefs.VMCPUs
	prefs.VMMemoryGiB = s.prefs.VMMemoryGiB
	prefs.InstalledVMVersion = s.prefs.InstalledVMVersion
	prefs.PendingDesktopUpdate = clonePendingDesktopUpdate(s.prefs.PendingDesktopUpdate)
	s.prefs = prefs
	lastState := s.lastStatus.State
	ret := prefs
	ret.PendingDesktopUpdate = clonePendingDesktopUpdate(prefs.PendingDesktopUpdate)
	s.mu.Unlock()
	s.reconcileSleepInhibitor(lastState, keepAwakeEnabled(ret))
	return ret, nil
}

// Snapshot returns the last known status, active memory profile, and any in-flight progress.
func (s *DesktopService) Snapshot() ServiceSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked()
}

func (s *DesktopService) snapshotLocked() ServiceSnapshot {
	var prog *ProgressEvent
	if s.progress != nil {
		cp := *s.progress
		prog = &cp
	}
	return ServiceSnapshot{
		Status:                  s.lastStatus,
		Profile:                 s.profile,
		VMResources:             vm.VMResources{CPUs: s.vmCfg.CPUs, MemoryGiB: s.vmCfg.MemoryGiB},
		ResourceLimits:          s.resourceLimits,
		SupportsResourceProfile: s.supportsResourceProfile,
		SupportsKeepAwake:       s.sleepInhibitor != nil,
		SupportsSelfUpdate:      s.supportsSelfUpdate(),
		LastSelfUpdateError:     readSelfUpdateError(s.selfUpdateErrorPath),
		SetupComplete:           s.setupComplete,
		ConfigRepoURL:           s.prefs.ConfigRepoURL,
		Wizard:                  cloneWizardSummary(s.wizardSummary),
		Progress:                prog,
		ActiveOp:                s.activeOp,
	}
}

// Status queries the VMDriver, updates cached state, and emits a status event.
func (s *DesktopService) Status(ctx context.Context) (vm.VMStatus, error) {
	st, err := s.driver.Status(ctx)
	if err != nil {
		return vm.VMStatus{}, oops.In(errDomain).Wrapf(err, "query VM status")
	}

	s.mu.RLock()
	starting := s.starting
	s.mu.RUnlock()
	if starting && st.State == vm.VMStateRunning {
		st.State = vm.VMStateStarting
	}

	setupComplete := false
	var wizardSummary *WizardSummary
	var discoveredRepoURL string
	if st.State == vm.VMStateRunning {
		setupComplete, wizardSummary, discoveredRepoURL = s.probeWizardSummary(ctx)
	}

	var prefsToSave DesktopPrefs
	var shouldSavePrefs bool

	s.mu.Lock()
	if discoveredRepoURL != "" && discoveredRepoURL != s.prefs.ConfigRepoURL {
		s.prefs.ConfigRepoURL = discoveredRepoURL
		prefsToSave = s.prefs
		shouldSavePrefs = true
	}
	snapshotChanged := s.setupComplete != setupComplete ||
		!wizardSummaryEqual(s.wizardSummary, wizardSummary) ||
		s.lastSnapshotRepoURL != s.prefs.ConfigRepoURL
	s.lastStatus = st
	s.setupComplete = setupComplete
	s.wizardSummary = wizardSummary
	keepAwake := keepAwakeEnabled(s.prefs)
	emitter := s.emitter
	var snap ServiceSnapshot
	if snapshotChanged {
		s.lastSnapshotRepoURL = s.prefs.ConfigRepoURL
		snap = s.snapshotLocked()
	}
	s.mu.Unlock()

	s.reconcileSleepInhibitor(st.State, keepAwake)

	if shouldSavePrefs && s.prefsStore != nil {
		if err := s.prefsStore.Save(prefsToSave); err != nil {
			slog.Warn("failed to save discovered config repo URL", "error", err)
		}
	}

	if emitter != nil {
		emitter.Emit(EventVMStatus, st)
		if snapshotChanged {
			emitter.Emit(EventVMSnapshot, snap)
		}
	}
	return st, nil
}

// Start ensures the VM image is available for new VMs, boots the VM, and emits progress events.
func (s *DesktopService) Start(ctx context.Context) error {
	cfg := s.currentVMConfig()
	opCtx, startedAt, err := s.tryBeginCancellableOperation(ctx, "start", true)
	if err != nil {
		return err
	}
	ended := false
	defer func() {
		if !ended {
			s.endOperation()
		}
	}()

	s.appendActivityLog("lifecycle", "Starting Aerial...")

	status, err := s.driver.Status(opCtx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			ended = true
			return s.handleCanceledOp()
		}
		s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to query VM status: %v", err))
		return oops.In(errDomain).Wrapf(err, "query VM status before start")
	}

	if status.State == vm.VMStateNotInstalled {
		if imageFileMissing(cfg.ImagePath) && s.fetcher != nil && s.releaseVersion != "" && s.imageDir != "" {
			cfg.ImagePath = ""
			s.mu.Lock()
			s.vmCfg.ImagePath = ""
			s.mu.Unlock()
			s.emitProgress(ProgressEvent{
				Stage:         "resolving",
				Indeterminate: true,
				Message:       "Preparing Aerial...",
				StartedAt:     startedAt,
			})
			fetchVersion, err := s.resolveFetchVMVersion(opCtx)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					ended = true
					return s.handleCanceledOp()
				}
				s.clearProgress()
				s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to resolve VM image version: %v", err))
				return oops.In(errDomain).Wrapf(err, "fetch VM image")
			}
			path, err := s.fetcher.Fetch(opCtx, fetchVersion, cfg.Arch, s.imageDir, s.downloadProgressCallback(startedAt))
			if err != nil {
				if errors.Is(err, context.Canceled) {
					ended = true
					return s.handleCanceledOp()
				}
				s.clearProgress()
				s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to fetch VM image: %v", err))
				return oops.In(errDomain).Wrapf(err, "fetch VM image")
			}
			cfg.ImagePath = path
			s.mu.Lock()
			s.vmCfg.ImagePath = path
			s.mu.Unlock()
			s.persistInstalledVMVersion(fetchVersion)
		}

		s.emitProgress(ProgressEvent{
			Stage:         "starting",
			Indeterminate: true,
			Message:       "Starting Aerial...",
			StartedAt:     startedAt,
		})
		if _, err := s.driver.EnsureImage(opCtx, cfg); err != nil {
			if errors.Is(err, context.Canceled) {
				ended = true
				return s.handleCanceledOp()
			}
			s.clearProgress()
			s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to ensure VM image: %v", err))
			return oops.In(errDomain).Wrapf(err, "ensure VM image")
		}
	} else {
		s.emitProgress(ProgressEvent{
			Stage:         "starting",
			Indeterminate: true,
			Message:       "Starting Aerial...",
			StartedAt:     startedAt,
		})
	}

	if err := s.driver.Start(opCtx, cfg); err != nil {
		if errors.Is(err, context.Canceled) {
			ended = true
			return s.handleCanceledOp()
		}
		s.clearProgress()
		s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to start VM: %v", err))
		return oops.In(errDomain).Wrapf(err, "start VM")
	}
	s.appendActivityLog("lifecycle", "Aerial started successfully")
	ended = true
	s.endOperation()
	s.clearProgress()
	_, _ = s.Status(ctx)
	return nil
}

// Stop halts the local VM and refreshes status.
func (s *DesktopService) Stop(ctx context.Context) error {
	return s.runLifecycleOp(ctx, "stop", "stopping", "Stopping Aerial...", false, func() error {
		return s.driver.Stop(ctx)
	}, "stop VM")
}

// Restart restarts the local VM with the active memory profile.
func (s *DesktopService) Restart(ctx context.Context) error {
	cfg := s.currentVMConfig()
	return s.runLifecycleOp(ctx, "restart", "restarting", "Restarting Aerial...", true, func() error {
		return s.driver.Restart(ctx, cfg)
	}, "restart VM")
}

// Reset deletes and resets the local VM instance.
func (s *DesktopService) Reset(ctx context.Context) error {
	return s.runLifecycleOp(ctx, "reset", "resetting", "Resetting Aerial...", false, func() error {
		if err := s.driver.Reset(ctx); err != nil {
			return err
		}
		s.mu.Lock()
		s.vmCfg.ImagePath = ""
		s.prefs.ConfigRepoURL = ""
		s.prefs.InstalledVMVersion = ""
		prefsToSave := s.prefs
		s.mu.Unlock()
		if s.prefsStore != nil {
			if err := s.prefsStore.Save(prefsToSave); err != nil {
				slog.Warn("failed to save desktop preferences after reset", "error", err)
			}
		}
		return nil
	}, "reset VM")
}

func imageFileMissing(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return true
	}
	info, err := os.Stat(trimmed)
	if err != nil {
		return true
	}
	return info.IsDir()
}

func (s *DesktopService) runLifecycleOp(ctx context.Context, opName, stage, message string, starting bool, action func() error, errMsg string) error {
	startedAt, err := s.tryBeginOperation(opName, starting)
	if err != nil {
		return err
	}
	ended := false
	defer func() {
		if !ended {
			s.endOperation()
		}
	}()
	s.appendActivityLog("lifecycle", message)
	s.emitProgress(ProgressEvent{
		Stage:         stage,
		Indeterminate: true,
		Message:       message,
		StartedAt:     startedAt,
	})
	if err := action(); err != nil {
		s.clearProgress()
		s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to %s: %v", errMsg, err))
		return oops.In(errDomain).Wrapf(err, "%s", errMsg)
	}
	s.appendActivityLog("lifecycle", fmt.Sprintf("Completed %s", opName))
	ended = true
	s.endOperation()
	s.clearProgress()
	_, _ = s.Status(ctx)
	return nil
}

// OpenSetupWizard reads the setup wizard URL from the VM and opens it in the browser.
func (s *DesktopService) OpenSetupWizard(ctx context.Context) (string, error) {
	wizardURL, err := s.driver.ReadWizardURL(ctx)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read setup wizard URL")
	}
	if err := s.openURL(wizardURL); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "open setup wizard in browser")
	}
	return wizardURL, nil
}

// OpenConsole opens the local Aerial Console URL in the browser.
func (s *DesktopService) OpenConsole(_ context.Context) (string, error) {
	if err := s.openURL(s.consoleURL); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "open console in browser")
	}
	return s.consoleURL, nil
}

// OpenDiscord opens the configured Discord channel via discord:// with an https:// fallback.
func (s *DesktopService) OpenDiscord(_ context.Context) (string, error) {
	s.mu.RLock()
	summary := cloneWizardSummary(s.wizardSummary)
	s.mu.RUnlock()

	webURL := defaultDiscordURL
	if summary != nil && isValidDiscordChannelURL(summary.DiscordWebURL, "https") {
		webURL = strings.TrimSpace(summary.DiscordWebURL)
	}
	if summary != nil && isValidDiscordChannelURL(summary.DiscordChannelURL, "discord") {
		appURL := strings.TrimSpace(summary.DiscordChannelURL)
		if err := s.openURL(appURL); err == nil {
			return appURL, nil
		}
	}
	if err := s.openURL(webURL); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "open discord in browser")
	}
	return webURL, nil
}

// OpenConnections opens the setup wizard to manage connected apps and integrations.
func (s *DesktopService) OpenConnections(ctx context.Context) (string, error) {
	return s.OpenSetupWizard(ctx)
}

// GetLogs returns the last N lines of desktop activity and VM logs.
func (s *DesktopService) GetLogs(ctx context.Context, lines int) ([]string, error) {
	if lines <= 0 {
		lines = defaultLogLines
	}

	activityLines := s.snapshotActivityLogs()
	if len(activityLines) == 0 && s.logDir != "" {
		activityLines = readTailLogFile(filepath.Join(s.logDir, "desktop.log"), lines)
	}

	vmLines, err := s.driver.TailLogs(ctx, lines)
	if err != nil {
		if len(activityLines) > 0 {
			return tailLines(activityLines, lines), nil
		}
		s.mu.RLock()
		booting := s.starting || s.lastStatus.State == vm.VMStateStarting
		s.mu.RUnlock()
		if booting {
			return []string{"Aerial is still starting up — logs will appear in a moment. Click Refresh to check again."}, nil
		}
		if strings.Contains(err.Error(), "tail VM logs") {
			return nil, err
		}
		return nil, oops.In(errDomain).Wrapf(err, "tail VM logs")
	}

	if len(activityLines) > 0 && len(vmLines) > 0 {
		combined := make([]string, 0, len(activityLines)+1+len(vmLines))
		combined = append(combined, activityLines...)
		combined = append(combined, "--- VM Journal ---")
		combined = append(combined, vmLines...)
		return tailLines(combined, lines), nil
	}
	if len(vmLines) > 0 {
		return tailLines(vmLines, lines), nil
	}
	if len(activityLines) > 0 {
		return tailLines(activityLines, lines), nil
	}
	return []string{}, nil
}

// RepullVMImage re-downloads the VM image with progress events and refreshes the runtime when supported.
func (s *DesktopService) RepullVMImage(ctx context.Context) error {
	if s.fetcher == nil || s.releaseVersion == "" || s.imageDir == "" {
		return oops.In(errDomain).New("image fetcher is not configured")
	}
	opCtx, startedAt, err := s.tryBeginCancellableOperation(ctx, "repull", false)
	if err != nil {
		return err
	}
	ended := false
	defer func() {
		if !ended {
			s.endOperation()
		}
	}()

	s.mu.RLock()
	arch := s.vmCfg.Arch
	s.mu.RUnlock()

	s.appendActivityLog("lifecycle", "Re-downloading Aerial VM image...")
	s.emitProgress(ProgressEvent{
		Stage:         "resolving",
		Indeterminate: true,
		Message:       "Preparing Aerial...",
		StartedAt:     startedAt,
	})
	fetchVersion, err := s.resolveFetchVMVersion(opCtx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			ended = true
			return s.handleCanceledOp()
		}
		s.clearProgress()
		s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to resolve VM image version: %v", err))
		return oops.In(errDomain).Wrapf(err, "fetch VM image")
	}
	path, err := s.fetcher.Fetch(opCtx, fetchVersion, arch, s.imageDir, s.downloadProgressCallback(startedAt))
	if err != nil {
		if errors.Is(err, context.Canceled) {
			ended = true
			return s.handleCanceledOp()
		}
		s.clearProgress()
		s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to re-download VM image: %v", err))
		return oops.In(errDomain).Wrapf(err, "fetch VM image")
	}
	s.mu.Lock()
	if s.opCancel == nil || opCtx.Err() != nil {
		s.mu.Unlock()
		ended = true
		return s.handleCanceledOp()
	}
	s.vmCfg.ImagePath = path
	cfg := s.vmCfg
	refresher, isRefresher := s.driver.(vm.RuntimeRefresher)
	var cancel context.CancelFunc
	if isRefresher {
		cancel, s.opCancel, s.starting = s.opCancel, nil, true
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if isRefresher {
		s.appendActivityLog("lifecycle", "Updating Aerial runtime with new VM image...")
		s.emitProgress(ProgressEvent{
			Stage:         "refreshing",
			Indeterminate: true,
			Message:       "Updating Aerial runtime...",
			StartedAt:     startedAt,
		})
		if err := refresher.RefreshRuntime(context.WithoutCancel(ctx), cfg); err != nil {
			s.clearProgress()
			s.appendActivityLog("lifecycle", fmt.Sprintf("Failed to update Aerial runtime: %v", err))
			return oops.In(errDomain).Wrapf(err, "refresh Aerial runtime")
		}
		s.persistInstalledVMVersion(fetchVersion)
		s.appendActivityLog("lifecycle", "Aerial runtime update completed")
		ended = true
		s.endOperation()
		s.clearProgress()
		_, _ = s.Status(context.WithoutCancel(ctx))
		return nil
	}

	s.persistInstalledVMVersion(fetchVersion)
	s.appendActivityLog("lifecycle", "VM image downloaded; it will be used the next time a fresh VM is created")
	ended = true
	s.endOperation()
	s.clearProgress()
	return nil
}

// CancelOperation cancels an in-flight cancellable VM operation (Start or RepullVMImage).
// It returns true if an active operation was cancelled, or false when idle.
func (s *DesktopService) CancelOperation() bool {
	s.mu.Lock()
	cancel := s.opCancel
	s.opCancel = nil
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	s.appendActivityLog("lifecycle", "Cancelling active operation...")
	cancel()
	return true
}

// SetResourceProfile updates the active VM resource profile (Standard 4 CPUs / 16 GiB vs Compact 2 CPUs / 8 GiB).
func (s *DesktopService) SetResourceProfile(profile ResourceProfile) (vm.VMConfig, error) {
	if !s.supportsResourceProfile {
		return vm.VMConfig{}, oops.In(errDomain).New("resource configuration is not supported on this platform")
	}
	nextCfg, err := configForProfile(profile)
	if err != nil {
		return vm.VMConfig{}, err
	}
	if err := vm.ValidateVMResources(vm.VMResources{CPUs: nextCfg.CPUs, MemoryGiB: nextCfg.MemoryGiB}, s.resourceLimits); err != nil {
		return vm.VMConfig{}, err
	}
	s.mu.RLock()
	nextPrefs := s.prefs
	s.mu.RUnlock()
	nextPrefs.ResourceProfile = profile
	nextPrefs.VMCPUs = 0
	nextPrefs.VMMemoryGiB = 0
	if s.prefsStore != nil {
		if err := s.prefsStore.Save(nextPrefs); err != nil {
			return vm.VMConfig{}, oops.In(errDomain).Wrapf(err, "save resource profile preference")
		}
	}
	s.mu.Lock()
	nextCfg.ImagePath = s.vmCfg.ImagePath
	s.profile = profile
	s.prefs.ResourceProfile = profile
	s.prefs.VMCPUs = 0
	s.prefs.VMMemoryGiB = 0
	s.vmCfg = nextCfg
	snap := s.snapshotLocked()
	emitter := s.emitter
	s.mu.Unlock()

	if emitter != nil {
		emitter.Emit(EventVMProfile, map[string]any{
			"profile":    profile,
			"cpus":       nextCfg.CPUs,
			"memory_gib": nextCfg.MemoryGiB,
		})
		emitter.Emit(EventVMSnapshot, snap)
	}
	return nextCfg, nil
}

// SetVMResources updates the VM CPU and memory allocation within host-capped limits.
func (s *DesktopService) SetVMResources(cpus, memoryGiB int) (vm.VMConfig, error) {
	if !s.supportsResourceProfile {
		return vm.VMConfig{}, oops.In(errDomain).New("resource configuration is not supported on this platform")
	}
	if err := vm.ValidateVMResources(vm.VMResources{CPUs: cpus, MemoryGiB: memoryGiB}, s.resourceLimits); err != nil {
		return vm.VMConfig{}, err
	}
	profile := profileForResources(cpus, memoryGiB)
	nextCfg := vm.DefaultVMConfig()
	nextCfg.CPUs = cpus
	nextCfg.MemoryGiB = memoryGiB

	s.mu.RLock()
	nextPrefs := s.prefs
	s.mu.RUnlock()
	nextPrefs.ResourceProfile = profile
	nextPrefs.VMCPUs = cpus
	nextPrefs.VMMemoryGiB = memoryGiB
	if s.prefsStore != nil {
		if err := s.prefsStore.Save(nextPrefs); err != nil {
			return vm.VMConfig{}, oops.In(errDomain).Wrapf(err, "save VM resource preferences")
		}
	}

	s.mu.Lock()
	nextCfg.ImagePath = s.vmCfg.ImagePath
	s.profile = profile
	s.prefs.ResourceProfile = profile
	s.prefs.VMCPUs = cpus
	s.prefs.VMMemoryGiB = memoryGiB
	s.vmCfg = nextCfg
	snap := s.snapshotLocked()
	emitter := s.emitter
	s.mu.Unlock()

	if emitter != nil {
		emitter.Emit(EventVMProfile, map[string]any{
			"profile":    profile,
			"cpus":       nextCfg.CPUs,
			"memory_gib": nextCfg.MemoryGiB,
		})
		emitter.Emit(EventVMSnapshot, snap)
	}
	return nextCfg, nil
}

func profileForResources(cpus, memoryGiB int) ResourceProfile {
	if cpus == vm.DefaultCPUs && memoryGiB == vm.DefaultMemoryGiB {
		return ResourceProfileStandard
	}
	if cpus == vm.CompactCPUs && memoryGiB == vm.CompactMemoryGiB {
		return ResourceProfileCompact
	}
	return ResourceProfileCustom
}

// ResourceProfile returns the currently selected resource profile.
func (s *DesktopService) ResourceProfile() ResourceProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.profile
}

// StartPolling begins background VM status polling and the single-flight update-queue poller.
func (s *DesktopService) StartPolling(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	s.pollMu.Lock()
	if s.pollCancel != nil {
		s.pollMu.Unlock()
		return
	}
	pollCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	updateDone := make(chan struct{})
	s.pollCancel = cancel
	s.pollDone = done
	s.updatePollDone = updateDone
	updateInterval := s.updateQueuePollInterval
	if updateInterval <= 0 {
		updateInterval = defaultUpdateQueuePollInterval
	}
	s.pollMu.Unlock()

	go func() {
		defer close(done)
		_, _ = s.Status(pollCtx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				_, _ = s.Status(pollCtx)
			}
		}
	}()

	go func() {
		defer close(updateDone)
		s.runUpdateQueuePoller(pollCtx, updateInterval)
	}()
}

// StopPolling stops background VM status and update-queue polling and waits for both goroutines to exit.
func (s *DesktopService) StopPolling() {
	s.pollMu.Lock()
	cancel := s.pollCancel
	done := s.pollDone
	updateDone := s.updatePollDone
	s.pollCancel = nil
	s.pollDone = nil
	s.updatePollDone = nil
	s.pollMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	if updateDone != nil {
		<-updateDone
	}
	if s.sleepInhibitor != nil {
		if err := s.sleepInhibitor.SetActive(false); err != nil {
			slog.Warn("failed to release sleep inhibitor on stop polling", "error", err)
		}
	}
}

// Close stops background polling and releases any active sleep inhibitor.
func (s *DesktopService) Close() error {
	s.StopPolling()
	if s.sleepInhibitor != nil {
		if err := s.sleepInhibitor.Close(); err != nil {
			return oops.In(errDomain).Wrapf(err, "close sleep inhibitor")
		}
	}
	return nil
}

func (s *DesktopService) reconcileSleepInhibitor(state vm.VMState, keepAwake bool) {
	if s.sleepInhibitor == nil {
		return
	}
	shouldBeActive := keepAwake && (state == vm.VMStateRunning || state == vm.VMStateStarting)
	if err := s.sleepInhibitor.SetActive(shouldBeActive); err != nil {
		slog.Warn("failed to update sleep inhibitor", "active", shouldBeActive, "error", err)
	}
}

func (s *DesktopService) currentVMConfig() vm.VMConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.vmCfg
}

func (s *DesktopService) tryBeginOperation(opName string, starting bool) (int64, error) {
	startedAt := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeOp != "" {
		return 0, oops.In(errDomain).With("active_op", s.activeOp).With("requested_op", opName).Errorf("VM %s is already in progress", s.activeOp)
	}
	s.activeOp = opName
	s.starting = starting
	s.opStartedAt = startedAt
	s.partIndex = 0
	s.partCount = 0
	return startedAt, nil
}

func (s *DesktopService) tryBeginCancellableOperation(ctx context.Context, opName string, starting bool) (context.Context, int64, error) {
	startedAt := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeOp != "" {
		return nil, 0, oops.In(errDomain).With("active_op", s.activeOp).With("requested_op", opName).Errorf("VM %s is already in progress", s.activeOp)
	}
	opCtx, cancel := context.WithCancel(ctx)
	s.activeOp = opName
	s.starting = starting
	s.opStartedAt = startedAt
	s.partIndex = 0
	s.partCount = 0
	s.opCancel = cancel
	return opCtx, startedAt, nil
}

func (s *DesktopService) handleCanceledOp() error {
	s.appendActivityLog("lifecycle", "Operation cancelled")
	s.endOperation()
	s.clearProgress()
	refreshCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.Status(refreshCtx)
	return context.Canceled
}

func (s *DesktopService) endOperation() {
	s.mu.Lock()
	cancel := s.opCancel
	s.opCancel = nil
	s.activeOp = ""
	s.starting = false
	s.opStartedAt = 0
	s.partIndex = 0
	s.partCount = 0
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *DesktopService) handleFetchStage(stage, message string, partIndex, partCount int) {
	isDownloading := stage == "downloading" || stage == "app_downloading"
	s.mu.Lock()
	if partCount > 0 {
		s.partIndex = partIndex
		s.partCount = partCount
	} else if !isDownloading {
		s.partIndex = 0
		s.partCount = 0
	}
	startedAt := s.opStartedAt
	s.mu.Unlock()

	s.appendActivityLog("install", message)

	s.emitProgress(ProgressEvent{
		Stage:         stage,
		Indeterminate: !isDownloading,
		PartIndex:     partIndex,
		PartCount:     partCount,
		Message:       message,
		StartedAt:     startedAt,
	})
}

func (s *DesktopService) handleDriverLog(line string) {
	s.appendActivityLog("vm", line)
}

func (s *DesktopService) appendActivityLog(source, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	redacted := vm.RedactWizardURL(trimmed)
	formatted := fmt.Sprintf("[%s] [%s] %s", time.Now().Format("15:04:05"), source, redacted)

	s.logMu.Lock()
	s.activityLogs = append(s.activityLogs, formatted)
	if len(s.activityLogs) > maxActivityLogLines {
		s.activityLogs = append([]string(nil), s.activityLogs[len(s.activityLogs)-maxActivityLogLines:]...)
	}
	s.logMu.Unlock()

	slog.Info("desktop activity", "source", source, "line", redacted)

	s.mu.RLock()
	emitter := s.emitter
	s.mu.RUnlock()
	if emitter != nil {
		emitter.Emit(EventVMLog, formatted)
	}
}

func (s *DesktopService) snapshotActivityLogs() []string {
	s.logMu.RLock()
	defer s.logMu.RUnlock()
	if len(s.activityLogs) == 0 {
		return nil
	}
	return append([]string(nil), s.activityLogs...)
}

func tailLines(lines []string, limit int) []string {
	if limit <= 0 || len(lines) <= limit {
		return append([]string(nil), lines...)
	}
	return append([]string(nil), lines[len(lines)-limit:]...)
}

func readTailLogFile(path string, limit int) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	raw := strings.TrimRight(string(data), "\r\n")
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, line := range parts {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		out = append(out, vm.RedactWizardURL(trimmed))
	}
	return tailLines(out, limit)
}

func (s *DesktopService) handleDriverProgress(stage, message, detail string) {
	s.mu.RLock()
	startedAt := s.opStartedAt
	s.mu.RUnlock()

	s.emitProgress(ProgressEvent{
		Stage:         stage,
		Indeterminate: true,
		Message:       message,
		Detail:        detail,
		StartedAt:     startedAt,
	})
}

func (s *DesktopService) emitProgress(ev ProgressEvent) {
	s.mu.Lock()
	if s.opCancel == nil {
		ev.NonCancellable = true
	}
	cp := ev
	s.progress = &cp
	emitter := s.emitter
	s.mu.Unlock()

	if emitter != nil {
		emitter.Emit(EventVMProgress, ev)
	}
}

func (s *DesktopService) clearProgress() {
	s.mu.Lock()
	s.progress = nil
	emitter := s.emitter
	s.mu.Unlock()

	if emitter != nil {
		emitter.Emit(EventVMProgress, nil)
	}
}

func (s *DesktopService) openURL(target string) error {
	s.mu.RLock()
	opener := s.openBrowser
	s.mu.RUnlock()
	if opener == nil {
		return oops.In(errDomain).New("browser opener is not configured")
	}
	return opener(target)
}

func configForProfile(profile ResourceProfile) (vm.VMConfig, error) {
	switch profile {
	case ResourceProfileStandard:
		return vm.DefaultVMConfig(), nil
	case ResourceProfileCompact:
		return vm.CompactVMConfig(), nil
	default:
		return vm.VMConfig{}, oops.In(errDomain).With("profile", string(profile)).Errorf("unsupported resource profile %q", profile)
	}
}
