package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/transcript"
)

const errDomain = "eri.transcript-search"

// Subcommands: get fetches one session's transcript; search is the default.
const (
	subcommandGet    = "get"
	subcommandSearch = "search"
)

type CLIConfig struct {
	Command string
	Query   string
	Mode    string
	Tool    string
	Stack   string
	Session string
	Limit   int
	Step    int
	Context int
	JSON    bool
	BaseURL string
}

func splitSubcommandAndArgs(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", nil, oops.In(errDomain).Errorf("no arguments provided")
	}
	first := args[0]
	switch first {
	case "stats", subcommandSearch, subcommandGet:
		return first, args[1:], nil
	default:
		return subcommandSearch, args, nil
	}
}

func isFlagWithValue(name string) bool {
	switch name {
	case "query", "q", "mode", "m", "tool", "t", "stack", "session", "s", "limit", "n", "url", "step", "i", "context", "C":
		return true
	default:
		return false
	}
}

func partitionCLIFlagsAndPositional(remaining []string) ([]string, []string) {
	var flags []string
	var positional []string
	for i := 0; i < len(remaining); i++ {
		arg := remaining[i]
		if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		if strings.Contains(arg, "=") {
			continue
		}
		flagName := strings.TrimLeft(arg, "-")
		if isFlagWithValue(flagName) && i+1 < len(remaining) && !strings.HasPrefix(remaining[i+1], "-") {
			i++
			flags = append(flags, remaining[i])
		}
	}
	return flags, positional
}

func validateParsedCLIConfig(cfg *CLIConfig, positional []string) error {
	if cfg.Limit < 0 {
		return oops.In(errDomain).Errorf("limit must be non-negative")
	}
	if cfg.Context < 0 {
		return oops.In(errDomain).Errorf("context window size must be non-negative")
	}
	if cfg.Command == subcommandGet {
		if strings.TrimSpace(cfg.Session) == "" && len(positional) > 0 {
			cfg.Session = positional[0]
		}
		if strings.TrimSpace(cfg.Session) == "" {
			return oops.In(errDomain).Errorf("session ID is required for get command (usage: transcript-search get --session <id> --step <N>)")
		}
		if cfg.Step < 0 {
			return oops.In(errDomain).Errorf("step index is required and must be non-negative for get command (usage: transcript-search get --session <id> --step <N>)")
		}
	}
	if cfg.Command == subcommandSearch && cfg.Query == "" && len(positional) > 0 {
		cfg.Query = strings.Join(positional, " ")
	}
	return nil
}

func parseCLIArgs(args []string) (CLIConfig, error) {
	cfg := CLIConfig{
		Mode:    "auto",
		Limit:   10,
		Step:    -1,
		Context: 2,
		BaseURL: "http://localhost:8080",
	}

	if envURL := os.Getenv("TRANSCRIPTS_URL"); envURL != "" {
		cfg.BaseURL = strings.TrimRight(envURL, "/")
	} else if envURL := os.Getenv("ERI_URL"); envURL != "" {
		cfg.BaseURL = strings.TrimRight(envURL, "/")
	}

	cmd, remaining, err := splitSubcommandAndArgs(args)
	if err != nil {
		return cfg, err
	}
	cfg.Command = cmd

	flags, positional := partitionCLIFlagsAndPositional(remaining)

	fs := flag.NewFlagSet("transcript-search", flag.ContinueOnError)
	fs.StringVar(&cfg.Query, "query", cfg.Query, "Search query string")
	fs.StringVar(&cfg.Query, "q", cfg.Query, "Search query string (shorthand)")
	fs.StringVar(&cfg.Mode, "mode", cfg.Mode, "Search mode: auto, steps, sessions")
	fs.StringVar(&cfg.Mode, "m", cfg.Mode, "Search mode (shorthand)")
	fs.StringVar(&cfg.Tool, "tool", "", "Filter steps by tool kind (shell, read, edit, mcp:<server>, ...) or raw tool name (Bash, run_command)")
	fs.StringVar(&cfg.Tool, "t", "", "Filter steps by tool kind or raw tool name (shorthand)")
	fs.StringVar(&cfg.Stack, "stack", "", "Restrict results to one stack (default: all stacks)")
	fs.StringVar(&cfg.Session, "session", "", "Filter steps by session ID")
	fs.StringVar(&cfg.Session, "s", "", "Filter steps by session ID (shorthand)")
	fs.IntVar(&cfg.Limit, "limit", cfg.Limit, "Maximum results to return")
	fs.IntVar(&cfg.Limit, "n", cfg.Limit, "Maximum results to return (shorthand)")
	fs.IntVar(&cfg.Step, "step", cfg.Step, "Target step index to inspect")
	fs.IntVar(&cfg.Step, "i", cfg.Step, "Target step index (shorthand)")
	fs.IntVar(&cfg.Context, "context", cfg.Context, "Surrounding context step window size")
	fs.IntVar(&cfg.Context, "C", cfg.Context, "Surrounding context step window size (shorthand)")
	fs.BoolVar(&cfg.JSON, "json", false, "Output results as raw JSON")
	fs.StringVar(&cfg.BaseURL, "url", cfg.BaseURL, "Aerial brain base HTTP URL")

	if err := fs.Parse(flags); err != nil {
		return cfg, err
	}

	if err := validateParsedCLIConfig(&cfg, positional); err != nil {
		return cfg, err
	}

	return cfg, nil
}

// originLabel renders the [stack/engine] provenance of a shared-index row; unknown parts print as "?".
func originLabel(stack, engine string) string {
	if stack == "" {
		stack = "?"
	}
	if engine == "" {
		engine = "?"
	}
	return "[" + stack + "/" + engine + "]"
}

// toolBadge names a step by tool_name plus its normalized tool_kind, falling back to the step type.
func toolBadge(step db.TranscriptStep) string {
	switch {
	case step.ToolName != "" && step.ToolKind != "":
		return step.ToolName + " · " + step.ToolKind
	case step.ToolName != "":
		return step.ToolName
	case step.StepType != "":
		return step.StepType
	default:
		return "STEP"
	}
}

func formatSearchSessions(sb *strings.Builder, sessions []db.SessionSummary) {
	fmt.Fprintf(sb, "### 📄 Session Summaries (%d matches)\n", len(sessions))
	for _, s := range sessions {
		convID := s.SessionID
		shortID := convID
		if len(shortID) > 8 {
			shortID = shortID[:8] + "..."
		}
		link := fmt.Sprintf("[%s](conversation://%s)", shortID, convID)
		sb.WriteString("- " + originLabel(s.Stack, s.Engine) + " Session " + link)
		if s.ThreadID != "" {
			fmt.Fprintf(sb, " (Thread: `%s`)", s.ThreadID)
		}
		sb.WriteString(":\n")
		if s.Summary != "" {
			fmt.Fprintf(sb, "  *Summary:* %s\n", transcript.CleanSessionSummary(s.Summary, transcript.DefaultSummaryMaxRunes))
		}
		sb.WriteString("\n")
	}
}

func formatSearchSteps(sb *strings.Builder, steps []db.TranscriptStep) {
	fmt.Fprintf(sb, "### 💬 Transcript Execution Steps (%d matches)\n", len(steps))
	for _, step := range steps {
		convID := step.SessionID
		shortID := convID
		if len(shortID) > 8 {
			shortID = shortID[:8] + "..."
		}
		link := fmt.Sprintf("[%s](conversation://%s)", shortID, convID)
		ts := step.CreatedAt.Format("2006-01-02 15:04:05")
		fmt.Fprintf(sb, "- %s **[%s]** Step #%d in %s (%s):\n", originLabel(step.Stack, step.Engine), toolBadge(step), step.StepIndex, link, ts)
		if step.Content != "" {
			snippet := transcript.CleanSessionSummary(step.Content, 300)
			if strings.Contains(snippet, "\n") {
				fmt.Fprintf(sb, "  ```\n  %s\n  ```\n", strings.ReplaceAll(snippet, "\n", "\n  "))
			} else {
				fmt.Fprintf(sb, "  *Content:* %s\n", snippet)
			}
		}
		sb.WriteString("\n")
	}
}

func formatSearchResults(res transcript.SearchResult) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "🔍 Search Results for: `%s` (mode: %s)\n\n", res.Query, res.Mode)

	hasMatches := false
	if len(res.Sessions) > 0 {
		hasMatches = true
		formatSearchSessions(&sb, res.Sessions)
	}

	if len(res.Steps) > 0 {
		hasMatches = true
		formatSearchSteps(&sb, res.Steps)
	}

	if !hasMatches {
		sb.WriteString("*(No matching records found)*\n")
	}

	return sb.String()
}

func formatStepWindow(res transcript.StepWindowResult) string {
	var sb strings.Builder
	convID := res.SessionID
	shortID := convID
	if len(shortID) > 8 {
		shortID = shortID[:8] + "..."
	}
	link := fmt.Sprintf("[%s](conversation://%s)", shortID, convID)
	fmt.Fprintf(&sb, "🔍 Transcript Step Window for Session %s (step: %d, context: ±%d)\n\n", link, res.CenterStep, res.Context)

	if len(res.Steps) == 0 {
		sb.WriteString("*(No matching steps found in range)*\n")
		return sb.String()
	}

	for _, step := range res.Steps {
		marker := " "
		maxRunes := 600
		if step.StepIndex == res.CenterStep {
			marker = "▶"
			maxRunes = 2500
		}
		ts := step.CreatedAt.Format("2006-01-02 15:04:05")
		fmt.Fprintf(&sb, "%s %s **[%s]** Step #%d (%s):\n", marker, originLabel(step.Stack, step.Engine), toolBadge(step), step.StepIndex, ts)
		if step.Content != "" {
			content := transcript.CleanSessionSummary(step.Content, maxRunes)
			if strings.Contains(content, "\n") {
				fmt.Fprintf(&sb, "  ```\n  %s\n  ```\n", strings.ReplaceAll(content, "\n", "\n  "))
			} else {
				fmt.Fprintf(&sb, "  *Content:* %s\n", content)
			}
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

var (
	newRequestWithContext = http.NewRequestWithContext
	newHTTPClient         = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout}
	}
	defaultSATokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
)

func isReadableFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			return
		}
	}()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	return true
}

func resolveSATokenPath() string {
	if p := os.Getenv("AERIAL_SA_TOKEN_PATH"); p != "" {
		return p
	}
	if isReadableFile(defaultSATokenPath) {
		return defaultSATokenPath
	}
	if home := os.Getenv("HOME"); home != "" {
		candidate := filepath.Join(runner.TurnEnvDir(home), "sa-token")
		if isReadableFile(candidate) {
			return candidate
		}
	}
	return defaultSATokenPath
}

type client struct {
	BaseURL    string
	TokenPath  string
	HTTPClient *http.Client
}

func newClient(baseURL string) *client {
	return &client{
		BaseURL:    baseURL,
		TokenPath:  resolveSATokenPath(),
		HTTPClient: newHTTPClient(5 * time.Second),
	}
}

func (c *client) getJSON(ctx context.Context, targetURL string, out any) error {
	req, err := newRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}

	if c.TokenPath != "" {
		if data, readErr := os.ReadFile(c.TokenPath); readErr == nil {
			if token := strings.TrimSpace(string(data)); token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
		}
	}

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = newHTTPClient(5 * time.Second)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return oops.In(errDomain).Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}

	if err := json.Unmarshal(body, out); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed unmarshaling response")
	}

	return nil
}

func fetchTranscriptAPI[T any](ctx context.Context, baseURL, endpointPath string, params url.Values) (T, error) {
	var out T
	targetURL := strings.TrimRight(baseURL, "/") + endpointPath
	if len(params) > 0 {
		targetURL += "?" + params.Encode()
	}

	c := newClient(baseURL)
	if err := c.getJSON(ctx, targetURL, &out); err != nil {
		return out, err
	}

	return out, nil
}

func executeSearchHTTP(ctx context.Context, cfg CLIConfig) (transcript.SearchResult, error) {
	params := url.Values{}
	params.Set("q", cfg.Query)
	params.Set("mode", cfg.Mode)
	if cfg.Tool != "" {
		params.Set("tool", cfg.Tool)
	}
	if cfg.Session != "" {
		params.Set("session", cfg.Session)
	}
	if cfg.Stack != "" {
		params.Set("stack", cfg.Stack)
	}
	params.Set("limit", strconv.Itoa(cfg.Limit))

	return fetchTranscriptAPI[transcript.SearchResult](ctx, cfg.BaseURL, "/api/transcripts/search", params)
}

// statsResponse mirrors the /api/transcripts/stats payload: shared-index totals plus a per-stack breakdown.
type statsResponse struct {
	TotalSessions int                       `json:"total_sessions"`
	TotalSteps    int                       `json:"total_steps"`
	Stacks        []db.TranscriptStackStats `json:"stacks"`
	Status        string                    `json:"status"`
}

func executeStatsHTTP(ctx context.Context, cfg CLIConfig) (statsResponse, error) {
	params := url.Values{}
	if cfg.Stack != "" {
		params.Set("stack", cfg.Stack)
	}
	return fetchTranscriptAPI[statsResponse](ctx, cfg.BaseURL, "/api/transcripts/stats", params)
}

var jsonMarshalIndent = json.MarshalIndent

func executeGetHTTP(ctx context.Context, cfg CLIConfig) (transcript.StepWindowResult, error) {
	params := url.Values{}
	params.Set("session", cfg.Session)
	params.Set("step", strconv.Itoa(cfg.Step))
	params.Set("context", strconv.Itoa(cfg.Context))
	if cfg.Stack != "" {
		params.Set("stack", cfg.Stack)
	}

	return fetchTranscriptAPI[transcript.StepWindowResult](ctx, cfg.BaseURL, "/api/transcripts/steps", params)
}

func writeCLIOutput(out io.Writer, asJSON bool, payload any, formatted string) error {
	if asJSON {
		b, err := jsonMarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(b))
		return err
	}
	_, err := fmt.Fprint(out, formatted)
	return err
}

func formatStats(stats statsResponse) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "📊 Aerial Transcript Index Stats:\n- Total Indexed Sessions: %d\n- Total Indexed Steps: %d\n", stats.TotalSessions, stats.TotalSteps)
	for _, st := range stats.Stacks {
		fmt.Fprintf(&sb, "  - [%s] %d sessions, %d steps\n", st.Stack, st.Sessions, st.Steps)
	}
	fmt.Fprintf(&sb, "- Status: %s\n", stats.Status)
	return sb.String()
}

func runStatsCLI(ctx context.Context, cfg CLIConfig, out io.Writer) error {
	stats, err := executeStatsHTTP(ctx, cfg)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed fetching stats")
	}
	return writeCLIOutput(out, cfg.JSON, stats, formatStats(stats))
}

func runGetCLI(ctx context.Context, cfg CLIConfig, out io.Writer) error {
	res, err := executeGetHTTP(ctx, cfg)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "get failed")
	}
	return writeCLIOutput(out, cfg.JSON, res, formatStepWindow(res))
}

func runSearchCLI(ctx context.Context, cfg CLIConfig, out io.Writer) error {
	if cfg.Query == "" {
		return oops.In(errDomain).Errorf("search query cannot be empty (usage: transcript-search search <query>)")
	}

	res, err := executeSearchHTTP(ctx, cfg)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "search failed")
	}
	return writeCLIOutput(out, cfg.JSON, res, formatSearchResults(res))
}

func runCLI(ctx context.Context, args []string, out io.Writer) error {
	cfg, err := parseCLIArgs(args)
	if err != nil {
		return err
	}

	switch cfg.Command {
	case "stats":
		return runStatsCLI(ctx, cfg, out)
	case subcommandGet:
		return runGetCLI(ctx, cfg, out)
	default:
		return runSearchCLI(ctx, cfg, out)
	}
}

func runMain(args []string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := runCLI(ctx, args, out); err != nil {
		if _, wErr := fmt.Fprintf(errOut, "Error: %v\n", err); wErr != nil {
			return 1
		}
		return 1
	}
	return 0
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}
