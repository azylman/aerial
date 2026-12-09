package app

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

const (
	defaultModelDiscoveryTTL     = 10 * time.Minute
	defaultModelDiscoveryTimeout = 10 * time.Second
	modelsSubcommand             = "models"
)

// ModelOption describes a single selectable model reported by an installed engine CLI.
type ModelOption struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// ModelsSnapshot is the JSON payload returned by GET /internal/models.
type ModelsSnapshot struct {
	Engine string        `json:"engine"`
	Models []ModelOption `json:"models"`
}

var (
	ansiEscapeRE   = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	modelIDTokenRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
)

// stripANSIAndSpinner cleans ANSI escape codes and carriage-return spinner
// prefixes from a single line of CLI output.
func stripANSIAndSpinner(line string) string {
	clean := ansiEscapeRE.ReplaceAllString(line, "")
	if idx := strings.LastIndex(clean, "\r"); idx >= 0 {
		clean = clean[idx+1:]
	}
	return strings.TrimSpace(clean)
}

func isIgnoredModelHeader(id, line string) bool {
	if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "===") {
		return true
	}
	if strings.HasSuffix(line, ":") || strings.HasSuffix(line, "...") {
		return true
	}
	switch strings.ToLower(id) {
	case "id", "model", modelsSubcommand, "name", "available", "fetching", "loading", "error", "warning":
		return true
	}
	return !modelIDTokenRE.MatchString(id)
}

// ParseAgyModelsOutput strips ANSI/carriage-return spinner prefixes and parses
// lines of the form "<model-id>   <Display Name>" into deduplicated ModelOption
// slices, ignoring blank and header lines.
func ParseAgyModelsOutput(raw string) []ModelOption {
	if strings.TrimSpace(raw) == "" {
		return []ModelOption{}
	}
	seen := make(map[string]struct{})
	out := make([]ModelOption, 0)
	for rawLine := range strings.SplitSeq(raw, "\n") {
		line := stripANSIAndSpinner(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		id := fields[0]
		if isIgnoredModelHeader(id, line) {
			continue
		}
		displayName := strings.TrimSpace(strings.TrimPrefix(line, id))
		if displayName == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, ModelOption{
			ID:          id,
			DisplayName: displayName,
		})
	}
	return out
}

type rawJSONModel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Label       string `json:"label"`
}

func rawJSONModelsToOptions(items []rawJSONModel) []ModelOption {
	seen := make(map[string]struct{}, len(items))
	out := make([]ModelOption, 0, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(item.Name)
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = strings.TrimSpace(item.Label)
		}
		if display == "" && item.Name != "" && item.Name != id {
			display = strings.TrimSpace(item.Name)
		}
		if display == "" {
			display = id
		}
		out = append(out, ModelOption{
			ID:          id,
			DisplayName: display,
		})
	}
	return out
}

func parseJSONModelsArray(cleaned string) ([]ModelOption, bool) {
	var objItems []rawJSONModel
	if err := json.Unmarshal([]byte(cleaned), &objItems); err == nil {
		return rawJSONModelsToOptions(objItems), true
	}
	var strItems []string
	if err := json.Unmarshal([]byte(cleaned), &strItems); err != nil {
		return nil, false
	}
	seen := make(map[string]struct{}, len(strItems))
	out := make([]ModelOption, 0, len(strItems))
	for _, s := range strItems {
		id := strings.TrimSpace(s)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, ModelOption{ID: id, DisplayName: id})
	}
	return out, true
}

func parseJSONModelsObject(cleaned string) ([]ModelOption, bool) {
	var envelope struct {
		Models []rawJSONModel `json:"models"`
		Data   []rawJSONModel `json:"data"`
	}
	if err := json.Unmarshal([]byte(cleaned), &envelope); err != nil {
		return nil, false
	}
	if len(envelope.Models) > 0 {
		return rawJSONModelsToOptions(envelope.Models), true
	}
	if len(envelope.Data) > 0 {
		return rawJSONModelsToOptions(envelope.Data), true
	}
	return []ModelOption{}, true
}

func parseSingleColumnModelsOutput(raw string) []ModelOption {
	seen := make(map[string]struct{})
	out := make([]ModelOption, 0)
	for rawLine := range strings.SplitSeq(raw, "\n") {
		line := stripANSIAndSpinner(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 1 {
			continue
		}
		id := fields[0]
		if isIgnoredModelHeader(id, line) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, ModelOption{ID: id, DisplayName: id})
	}
	return out
}

// ParseJSONOrTabularModelsOutput parses either JSON arrays/objects (such as
// [{"id":...,"display_name":...}], {"models":[...]}, {"data":[...]}, or
// ["model-id", ...]) or whitespace-delimited tabular output for non-agy CLIs.
func ParseJSONOrTabularModelsOutput(raw string) []ModelOption {
	cleaned := strings.TrimSpace(ansiEscapeRE.ReplaceAllString(raw, ""))
	if cleaned == "" {
		return []ModelOption{}
	}
	if strings.HasPrefix(cleaned, "[") {
		if opts, ok := parseJSONModelsArray(cleaned); ok {
			return opts
		}
	}
	if strings.HasPrefix(cleaned, "{") {
		if opts, ok := parseJSONModelsObject(cleaned); ok {
			return opts
		}
	}
	if parsed := ParseAgyModelsOutput(raw); len(parsed) > 0 {
		return parsed
	}
	return parseSingleColumnModelsOutput(raw)
}

// ModelExecFunc executes a CLI command with the given sanitized environment and
// returns its stdout bytes.
type ModelExecFunc func(ctx context.Context, bin string, args []string, env []string) ([]byte, error)

// ModelDiscoverer caches live model discovery results from the active engine CLI.
type ModelDiscoverer struct {
	appCfg        *config.Config
	ephemeralHome string
	discordHome   string
	baseEnv       []string
	ttl           time.Duration
	timeout       time.Duration
	execFn        ModelExecFunc
	nowFn         func() time.Time

	mu        sync.Mutex
	cached    ModelsSnapshot
	cachedAt  time.Time
	hasCached bool
}

// NewModelDiscoverer constructs a cached ModelDiscoverer with a 10-minute TTL
// and 10-second CLI execution timeout.
func NewModelDiscoverer(appCfg *config.Config, ephemeralHome, discordHome string, baseEnv []string) *ModelDiscoverer {
	return &ModelDiscoverer{
		appCfg:        appCfg,
		ephemeralHome: ephemeralHome,
		discordHome:   discordHome,
		baseEnv:       append([]string(nil), baseEnv...),
		ttl:           defaultModelDiscoveryTTL,
		timeout:       defaultModelDiscoveryTimeout,
		execFn:        defaultModelExec,
		nowFn:         time.Now,
	}
}

func sanitizeCLIEnv(baseEnv []string, homeDir string) []string {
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

func defaultModelExec(ctx context.Context, bin string, args []string, env []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "model discovery %q failed", bin)
	}
	return out, nil
}

// Discover returns the cached ModelsSnapshot for the active engine, refreshing
// via the installed CLI when the cache is empty, expired, or the active engine
// has changed. Discovery failures return an empty Models slice without erroring.
func (d *ModelDiscoverer) Discover(ctx context.Context) ModelsSnapshot {
	if d == nil {
		return ModelsSnapshot{Models: []ModelOption{}}
	}

	var cur *config.ConfigData
	if d.appCfg != nil {
		cur = d.appCfg.Current()
	}
	engine := ""
	if cur != nil {
		engine = cur.GetEngine()
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.nowFn()
	if d.hasCached && d.cached.Engine == engine && now.Sub(d.cachedAt) < d.ttl {
		return ModelsSnapshot{
			Engine: d.cached.Engine,
			Models: append([]ModelOption{}, d.cached.Models...),
		}
	}

	models := d.probe(ctx, engine, cur)
	if models == nil {
		models = []ModelOption{}
	}
	snap := ModelsSnapshot{
		Engine: engine,
		Models: models,
	}
	d.cached = ModelsSnapshot{
		Engine: snap.Engine,
		Models: append([]ModelOption{}, snap.Models...),
	}
	d.cachedAt = now
	d.hasCached = true
	return snap
}

func (d *ModelDiscoverer) probe(ctx context.Context, engine string, cur *config.ConfigData) []ModelOption {
	if cur == nil || d.execFn == nil {
		return []ModelOption{}
	}

	runCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	switch engine {
	case config.EngineAgy:
		bin := strings.TrimSpace(cur.AgyBin)
		if bin == "" {
			bin = "agy"
		}
		out, err := d.execFn(runCtx, bin, []string{modelsSubcommand}, sanitizeCLIEnv(d.baseEnv, d.ephemeralHome))
		if err != nil {
			return []ModelOption{}
		}
		return ParseAgyModelsOutput(string(out))

	case config.EngineMuse:
		bin := strings.TrimSpace(cur.MuseBin)
		if bin == "" {
			bin = "muse"
		}
		env := sanitizeCLIEnv(d.baseEnv, d.discordHome)
		if out, err := d.execFn(runCtx, bin, []string{modelsSubcommand, "--json"}, env); err == nil {
			if models := ParseJSONOrTabularModelsOutput(string(out)); len(models) > 0 {
				return models
			}
		}
		if out, err := d.execFn(runCtx, bin, []string{modelsSubcommand}, env); err == nil {
			return ParseJSONOrTabularModelsOutput(string(out))
		}
		return []ModelOption{}

	case config.EngineClaude, config.EngineCodex:
		return []ModelOption{}

	default:
		return []ModelOption{}
	}
}
