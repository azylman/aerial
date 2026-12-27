package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/samber/oops"
)

const errDomain = "eri.metrics"

var (
	UsageQuotaRemainingFraction = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "aerial_brain_usage_quota_remaining_fraction",
		Help: "Remaining quota fraction (0.0 - 1.0) reported by the engine usage poller per model group and window.",
	}, []string{"bucket_id", "group", "window", "disabled"})
	UsageQuotaResetTimestampSeconds = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "aerial_brain_usage_quota_reset_timestamp_seconds",
		Help: "Unix timestamp in seconds when the engine usage quota window resets.",
	}, []string{"bucket_id", "group", "window"})
	latestQuotaMu        sync.RWMutex
	latestQuotaGroups    []QuotaGroup
	latestQuotaUpdatedAt time.Time
)

func init() {
	Registry.MustRegister(UsageQuotaRemainingFraction, UsageQuotaResetTimestampSeconds)
}

// windowWeekly labels the seven-day quota window shared by all engine usage payloads.
const windowWeekly = "weekly"

type QuotaBucket struct {
	ID                string  `json:"id"`
	Window            string  `json:"window"`
	ResetTime         string  `json:"reset_time"`
	RemainingFraction float64 `json:"remaining_fraction"`
	Disabled          bool    `json:"disabled"`
}

type QuotaGroup struct {
	Name    string        `json:"name"`
	Buckets []QuotaBucket `json:"buckets"`
}

type usageCLIResponse struct {
	Command struct {
		Data struct {
			Groups []QuotaGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}
type UsageRunnerFunc func(ctx context.Context) ([]byte, error)

// QuotaSnapshot carries quota groups together with their last refresh time.
type QuotaSnapshot struct {
	Groups    []QuotaGroup `json:"groups"`
	UpdatedAt time.Time    `json:"updated_at"`
}

// LatestQuotaSnapshot returns a deep copy of groups and refresh time read under one lock.
func LatestQuotaSnapshot() QuotaSnapshot {
	latestQuotaMu.RLock()
	defer latestQuotaMu.RUnlock()
	out := make([]QuotaGroup, len(latestQuotaGroups))
	for i, g := range latestQuotaGroups {
		out[i] = QuotaGroup{Name: g.Name, Buckets: append([]QuotaBucket(nil), g.Buckets...)}
	}
	return QuotaSnapshot{Groups: out, UpdatedAt: latestQuotaUpdatedAt}
}

func RecordUsageJSON(raw []byte) error {
	var resp usageCLIResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	if len(resp.Command.Data.Groups) == 0 {
		return oops.In(errDomain).New("usage payload contains no quota groups")
	}
	recordQuotaGroups(resp.Command.Data.Groups)
	return nil
}

func recordQuotaGroups(groups []QuotaGroup) {
	latestQuotaMu.Lock()
	latestQuotaGroups = groups
	latestQuotaUpdatedAt = time.Now().UTC()
	setQuotaGaugesLocked(groups)
	latestQuotaMu.Unlock()
}

func setQuotaGaugesLocked(groups []QuotaGroup) {
	UsageQuotaRemainingFraction.Reset()
	UsageQuotaResetTimestampSeconds.Reset()
	for _, g := range groups {
		for _, b := range g.Buckets {
			if strings.TrimSpace(b.ID) == "" {
				continue
			}
			UsageQuotaRemainingFraction.WithLabelValues(b.ID, g.Name, b.Window, strconv.FormatBool(b.Disabled)).Set(b.RemainingFraction)
			if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(b.ResetTime)); err == nil {
				UsageQuotaResetTimestampSeconds.WithLabelValues(b.ID, g.Name, b.Window).Set(float64(ts.Unix()))
			}
		}
	}
}

// retainUnexpiredQuotaGroups keeps only buckets whose reset_time is still in the future.
func retainUnexpiredQuotaGroups(groups []QuotaGroup, now time.Time) []QuotaGroup {
	var out []QuotaGroup
	for _, g := range groups {
		var buckets []QuotaBucket
		for _, b := range g.Buckets {
			ts, err := time.Parse(time.RFC3339, strings.TrimSpace(b.ResetTime))
			if err != nil || !now.Before(ts) {
				continue
			}
			buckets = append(buckets, b)
		}
		if len(buckets) > 0 {
			out = append(out, QuotaGroup{Name: g.Name, Buckets: buckets})
		}
	}
	return out
}

// ClaudeUsageBaseURL is the Anthropic API origin serving the OAuth usage endpoint.
const ClaudeUsageBaseURL = "https://api.anthropic.com"

const (
	claudeUsageMaxBody   = 1 << 20
	claudeUsageUserAgent = "claude-code/2.0.0"
)

type claudeCredentialsFile struct {
	ClaudeAiOauth struct {
		AccessToken string `json:"accessToken"`
	} `json:"claudeAiOauth"`
}

func parseClaudeCredentialsToken(raw string) (string, error) {
	var creds claudeCredentialsFile
	if err := json.Unmarshal([]byte(raw), &creds); err != nil {
		return "", oops.In(errDomain).New("unmarshal claude credentials json failed")
	}
	tok := strings.TrimSpace(creds.ClaudeAiOauth.AccessToken)
	if tok == "" {
		return "", oops.In(errDomain).New("claude credentials json has no accessToken")
	}
	return tok, nil
}

func readClaudeUsageFile(filePath string) (token string, fatal bool, err error) {
	data, readErr := os.ReadFile(filePath)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return "", false, nil
		}
		return "", true, oops.In(errDomain).Wrapf(readErr, "read claude credentials file")
	}
	tok, parseErr := parseClaudeCredentialsToken(string(data))
	if parseErr != nil {
		return "", false, oops.In(errDomain).With("path", filePath).Wrapf(parseErr, "claude credentials file invalid")
	}
	return tok, false, nil
}

func resolveClaudeUsageToken(credsFilePath, envToken string) (string, error) {
	filePath := strings.TrimSpace(credsFilePath)
	fallback := strings.TrimSpace(envToken)
	// When envToken is a raw bearer token (not credentials JSON), prefer it so a
	// stale canonical .credentials.json left over from full-OAuth mode cannot
	// override the active env token.
	if fallback != "" && !strings.HasPrefix(fallback, "{") {
		return fallback, nil
	}
	if filePath != "" {
		tok, fatal, err := readClaudeUsageFile(filePath)
		if tok != "" {
			return tok, nil
		}
		if err != nil && (fatal || fallback == "") {
			return "", err
		}
	}
	if fallback != "" {
		return parseClaudeCredentialsToken(fallback)
	}
	return "", oops.In(errDomain).New("claude oauth token is unavailable")
}

type claudeUsageWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

type claudeUsageResponse struct {
	FiveHour       *claudeUsageWindow `json:"five_hour"`
	SevenDay       *claudeUsageWindow `json:"seven_day"`
	SevenDayOpus   *claudeUsageWindow `json:"seven_day_opus"`
	SevenDaySonnet *claudeUsageWindow `json:"seven_day_sonnet"`
}

// ClaudeUsageToGroups maps an Anthropic OAuth usage payload onto the shared QuotaGroup contract.
// Buckets are ordered weekly windows first, then 5h, matching the agy /usage payload order.
func ClaudeUsageToGroups(raw []byte) ([]QuotaGroup, error) {
	var resp claudeUsageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	windows := []struct {
		id, window string
		w          *claudeUsageWindow
	}{
		{"claude-seven-day", windowWeekly, resp.SevenDay},
		{"claude-seven-day-opus", "weekly-opus", resp.SevenDayOpus},
		{"claude-seven-day-sonnet", "weekly-sonnet", resp.SevenDaySonnet},
		{"claude-five-hour", "5h", resp.FiveHour},
	}
	var buckets []QuotaBucket
	for _, win := range windows {
		if win.w == nil || win.w.Utilization == nil {
			continue
		}
		reset := ""
		if ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(win.w.ResetsAt)); err == nil {
			reset = ts.UTC().Format(time.RFC3339)
		}
		buckets = append(buckets, QuotaBucket{
			ID:                win.id,
			Window:            win.window,
			ResetTime:         reset,
			RemainingFraction: min(max((100-*win.w.Utilization)/100, 0), 1),
		})
	}
	if len(buckets) == 0 {
		return nil, oops.In(errDomain).New("claude usage payload contains no quota windows")
	}
	return []QuotaGroup{{Name: "Claude", Buckets: buckets}}, nil
}

// RecordClaudeUsageJSON parses an Anthropic OAuth usage payload and publishes it as quota telemetry.
func RecordClaudeUsageJSON(raw []byte) error {
	groups, err := ClaudeUsageToGroups(raw)
	if err != nil {
		return err
	}
	recordQuotaGroups(groups)
	return nil
}

// DefaultClaudeUsageRunner returns nil (polling disabled) under tests or when
// neither a credentials file path nor an env fallback token is configured.
func DefaultClaudeUsageRunner(credsFilePath, envToken string, isTest bool) UsageRunnerFunc {
	if isTest || (strings.TrimSpace(credsFilePath) == "" && strings.TrimSpace(envToken) == "") {
		return nil
	}
	return NewClaudeUsageRunner(http.DefaultClient, ClaudeUsageBaseURL, credsFilePath, envToken)
}

// NewClaudeUsageRunner fetches the Anthropic OAuth usage endpoint. When envToken
// is a raw bearer token (not credentials JSON), it takes precedence so a stale
// credentials file from a prior full-OAuth sign-in cannot override it. When
// envToken is empty or credentials JSON, credsFilePath is re-read on every poll
// so refreshed tokens are picked up automatically, falling back to envToken JSON.
// Errors never include token values.
func NewClaudeUsageRunner(client *http.Client, baseURL, credsFilePath, envToken string) UsageRunnerFunc {
	endpoint := strings.TrimRight(baseURL, "/") + "/api/oauth/usage"
	return func(ctx context.Context) ([]byte, error) {
		token, err := resolveClaudeUsageToken(credsFilePath, envToken)
		if err != nil {
			return nil, err
		}
		runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(runCtx, http.MethodGet, endpoint, http.NoBody)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Anthropic-Beta", "oauth-2025-04-20")
		req.Header.Set("User-Agent", claudeUsageUserAgent)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, oops.In(errDomain).Errorf("claude usage endpoint returned HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, claudeUsageMaxBody))
	}
}

// CodexUsageBaseURL is the OpenAI ChatGPT backend origin serving the subscription usage endpoint.
const CodexUsageBaseURL = "https://chatgpt.com/backend-api"

const codexUsageMaxBody = 1 << 20

type codexUsageWindow struct {
	LimitWindowSeconds int      `json:"limit_window_seconds"`
	UsedPercent        *float64 `json:"used_percent"`
	ResetAt            *int64   `json:"reset_at"`
}

type codexUsageResponse struct {
	RateLimit *struct {
		PrimaryWindow   *codexUsageWindow `json:"primary_window"`
		SecondaryWindow *codexUsageWindow `json:"secondary_window"`
	} `json:"rate_limit"`
}

type codexAuthFile struct {
	Tokens struct {
		AccessToken string `json:"access_token"`
		AccountID   string `json:"account_id"`
	} `json:"tokens"`
}

// CodexUsageToGroups maps a ChatGPT OAuth /wham/usage payload onto the shared QuotaGroup contract.
func CodexUsageToGroups(raw []byte) ([]QuotaGroup, error) {
	var resp codexUsageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.RateLimit == nil {
		return nil, oops.In(errDomain).New("codex usage payload contains no rate_limit object")
	}
	var buckets []QuotaBucket
	specs := []struct {
		duration int
		id       string
		window   string
	}{
		{duration: 2592000, id: "codex-thirty-day", window: "monthly"},
		{duration: 604800, id: "codex-seven-day", window: windowWeekly},
		{duration: 18000, id: "codex-five-hour", window: "5h"},
	}
	for _, spec := range specs {
		found := false
		for _, win := range []*codexUsageWindow{resp.RateLimit.PrimaryWindow, resp.RateLimit.SecondaryWindow} {
			if win == nil || win.UsedPercent == nil || win.LimitWindowSeconds != spec.duration {
				continue
			}
			if found {
				return nil, oops.In(errDomain).New("codex usage payload contains duplicate quota durations")
			}
			found = true
			reset := ""
			if win.ResetAt != nil && *win.ResetAt > 0 {
				reset = time.Unix(*win.ResetAt, 0).UTC().Format(time.RFC3339)
			}
			buckets = append(buckets, QuotaBucket{
				ID: spec.id, Window: spec.window, ResetTime: reset,
				RemainingFraction: min(max((100-*win.UsedPercent)/100, 0), 1),
			})
		}
	}
	if len(buckets) == 0 {
		return nil, oops.In(errDomain).New("codex usage payload contains no quota windows")
	}
	return []QuotaGroup{{Name: "Codex", Buckets: buckets}}, nil
}

// RecordCodexUsageJSON parses a ChatGPT usage payload and publishes it as quota telemetry.
func RecordCodexUsageJSON(raw []byte) error {
	groups, err := CodexUsageToGroups(raw)
	if err != nil {
		return err
	}
	recordQuotaGroups(groups)
	return nil
}

// DefaultCodexUsageRunner returns nil (polling disabled) under tests or without an auth file path.
func DefaultCodexUsageRunner(authFilePath string, isTest bool) UsageRunnerFunc {
	if isTest || strings.TrimSpace(authFilePath) == "" {
		return nil
	}
	return NewCodexUsageRunner(http.DefaultClient, CodexUsageBaseURL, authFilePath)
}

// NewCodexUsageRunner fetches the ChatGPT backend subscription usage endpoint.
func NewCodexUsageRunner(client *http.Client, baseURL, authFilePath string) UsageRunnerFunc {
	endpoint := strings.TrimRight(baseURL, "/") + "/wham/usage"
	return func(ctx context.Context) ([]byte, error) {
		data, err := os.ReadFile(authFilePath)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "read codex auth file")
		}
		var auth codexAuthFile
		if uErr := json.Unmarshal(data, &auth); uErr != nil {
			return nil, oops.In(errDomain).Wrapf(uErr, "unmarshal codex auth")
		}
		accessToken := strings.TrimSpace(auth.Tokens.AccessToken)
		if accessToken == "" {
			return nil, oops.In(errDomain).Errorf("codex auth file %s has no access token", authFilePath)
		}
		accountID := strings.TrimSpace(auth.Tokens.AccountID)

		runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(runCtx, http.MethodGet, endpoint, http.NoBody)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		if accountID != "" {
			req.Header.Set("Chatgpt-Account-Id", accountID)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, oops.In(errDomain).Errorf("codex usage endpoint returned HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, codexUsageMaxBody))
	}
}

type museUsageWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	ResetsAtMs  int64    `json:"resetsAtMs"`
}

type museUsageResponse struct {
	Allowance *struct {
		Weekly *museUsageWindow `json:"weekly"`
		Window *museUsageWindow `json:"window"`
	} `json:"allowance"`
	Hint   *string `json:"hint"`
	Reason *string `json:"reason"`
}

// usageDiagnosticMaxLen bounds CLI-supplied diagnostic strings surfaced in
// errors so UsagePoller warnings stay compact and never echo bulk payloads.
const usageDiagnosticMaxLen = 200

func truncateUsageDiagnostic(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > usageDiagnosticMaxLen {
		s = s[:usageDiagnosticMaxLen] + "..."
	}
	return s
}

func optUsageDiagnostic(s *string) string {
	if s == nil {
		return ""
	}
	return truncateUsageDiagnostic(*s)
}

// museAllowanceMissingError keeps the frozen allowance-missing error prefix
// while appending the CLI's own reason/hint diagnostics when present, so the
// UsagePoller warning names a stale-auth failure instead of going silent.
func museAllowanceMissingError(resp museUsageResponse) error {
	msg := "muse usage payload contains no allowance object"
	var details []string
	if s := optUsageDiagnostic(resp.Reason); s != "" {
		details = append(details, "reason="+s)
	}
	if s := optUsageDiagnostic(resp.Hint); s != "" {
		details = append(details, "hint="+s)
	}
	if len(details) > 0 {
		msg += " (" + strings.Join(details, ", ") + ")"
	}
	return oops.In(errDomain).New(msg)
}

// MuseUsageToGroups maps a `muse usage --json` payload onto the shared QuotaGroup contract.
// Buckets are ordered weekly first, then the rolling window, matching the other engines.
func MuseUsageToGroups(raw []byte) ([]QuotaGroup, error) {
	var resp museUsageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.Allowance == nil {
		if resp.Reason != nil && strings.EqualFold(strings.TrimSpace(*resp.Reason), "server_sent_no_usage") {
			// Meta omits the entire allowance object whenever the rolling 5h window has no
			// completed turns, even while the weekly bucket is nearly or fully exhausted.
			// Return nil, nil so callers retain unexpired prior buckets (or emit no data on
			// cold start) rather than fabricating 100% remaining and wiping reset times.
			return nil, nil
		}
		return nil, museAllowanceMissingError(resp)
	}
	windows := []struct {
		id, window string
		w          *museUsageWindow
	}{
		{"muse-seven-day", windowWeekly, resp.Allowance.Weekly},
		{"muse-five-hour", "5h", resp.Allowance.Window},
	}
	var buckets []QuotaBucket
	for _, win := range windows {
		if win.w == nil || win.w.UsedPercent == nil {
			continue
		}
		reset := ""
		if win.w.ResetsAtMs > 0 {
			reset = time.UnixMilli(win.w.ResetsAtMs).UTC().Format(time.RFC3339)
		}
		buckets = append(buckets, QuotaBucket{
			ID:                win.id,
			Window:            win.window,
			ResetTime:         reset,
			RemainingFraction: min(max((100-*win.w.UsedPercent)/100, 0), 1),
		})
	}
	if len(buckets) == 0 {
		return nil, oops.In(errDomain).New("muse usage payload contains no quota windows")
	}
	return []QuotaGroup{{Name: "Muse", Buckets: buckets}}, nil
}

// RecordMuseUsageJSON parses a `muse usage --json` payload and publishes it as quota telemetry.
func RecordMuseUsageJSON(raw []byte) error {
	return recordMuseUsageJSONAt(raw, time.Now().UTC())
}

func recordMuseUsageJSONAt(raw []byte, now time.Time) error {
	groups, err := MuseUsageToGroups(raw)
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		latestQuotaMu.Lock()
		retained := retainUnexpiredQuotaGroups(latestQuotaGroups, now)
		latestQuotaGroups = retained
		if len(retained) == 0 {
			latestQuotaUpdatedAt = time.Time{}
		}
		setQuotaGaugesLocked(retained)
		latestQuotaMu.Unlock()
		return nil
	}
	recordQuotaGroups(groups)
	return nil
}

func DefaultMuseUsageRunner(museBin, homeDir string, baseEnv []string, isTest bool) UsageRunnerFunc {
	if isTest {
		return nil
	}
	return NewMuseUsageRunner(museBin, homeDir, baseEnv)
}

func NewMuseUsageRunner(museBin, homeDir string, baseEnv []string) UsageRunnerFunc {
	return newExecUsageRunner(museBin, "muse", homeDir, baseEnv, "usage", "--json")
}

func DefaultUsageRunner(agyBin, homeDir string, baseEnv []string, isTest bool) UsageRunnerFunc {
	if isTest {
		return nil
	}
	return NewAgyUsageRunner(agyBin, homeDir, baseEnv)
}

func NewAgyUsageRunner(agyBin, homeDir string, baseEnv []string) UsageRunnerFunc {
	return newExecUsageRunner(agyBin, "agy", homeDir, baseEnv, "--log-file", os.DevNull, "--print", "/usage", "--output-format", "json")
}

// SanitizeCLIEnv strips per-home environment overrides from baseEnv and pins
// HOME, XDG_CONFIG_HOME, XDG_DATA_HOME, and MUSE_AUTH_PATH to homeDir when set.
func SanitizeCLIEnv(baseEnv []string, homeDir string) []string {
	env := make([]string, 0, len(baseEnv)+4)
	for _, e := range baseEnv {
		if !strings.HasPrefix(e, "HOME=") &&
			!strings.HasPrefix(e, "XDG_CONFIG_HOME=") &&
			!strings.HasPrefix(e, "XDG_DATA_HOME=") &&
			!strings.HasPrefix(e, "MUSE_AUTH_PATH=") {
			env = append(env, e)
		}
	}
	if h := strings.TrimSpace(homeDir); h != "" {
		env = append(env,
			"HOME="+h,
			"XDG_CONFIG_HOME="+filepath.Join(h, ".config"),
			"XDG_DATA_HOME="+filepath.Join(h, ".local", "share"),
			"MUSE_AUTH_PATH="+filepath.Join(h, ".config", "muse", "auth.json"),
		)
	}
	return env
}

// newExecUsageRunner runs a CLI usage subcommand with HOME pinned to homeDir.
func newExecUsageRunner(bin, defaultBin, homeDir string, baseEnv []string, args ...string) UsageRunnerFunc {
	resolved := strings.TrimSpace(bin)
	if resolved == "" {
		resolved = defaultBin
	}
	env := SanitizeCLIEnv(baseEnv, homeDir)
	return func(ctx context.Context) ([]byte, error) {
		runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		for attempt := 0; ; attempt++ {
			cmd := exec.CommandContext(runCtx, resolved, args...)
			cmd.Env = env
			configureUsageCmd(cmd)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil && (errors.Is(err, syscall.ETXTBSY) || strings.Contains(err.Error(), "text file busy")) && attempt < 5 {
				select {
				case <-runCtx.Done():
					return nil, runCtx.Err()
				case <-time.After(20 * time.Millisecond):
				}
				continue
			}
			if err != nil {
				// Surface the CLI's own stderr (e.g. credential_rejected) so the
				// UsagePoller warning names the failure instead of logging a bare
				// exit status. Only the trimmed, length-bounded stderr text is
				// included: never env, tokens, or auth file contents.
				if trimmed := truncateUsageDiagnostic(stderr.String()); trimmed != "" {
					return nil, oops.In(errDomain).Errorf("usage command %q failed: %w (stderr: %s)", resolved, err, trimmed)
				}
				return nil, oops.In(errDomain).Wrapf(err, "usage command %q failed", resolved)
			}
			return out, nil
		}
	}
}

func StartUsagePoller(ctx context.Context, interval time.Duration, run UsageRunnerFunc, record func([]byte) error) {
	if run == nil || record == nil || interval <= 0 {
		return
	}
	go func() {
		poll := func() {
			if out, err := run(ctx); err != nil {
				log.Printf("[UsagePoller] Warning: usage poll failed: %v", err)
			} else if err := record(out); err != nil {
				log.Printf("[UsagePoller] Warning: failed to parse usage output: %v", err)
			}
		}
		poll()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
}
