package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel/codes"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

const (
	covenMatchTimeout          = 10 * time.Second
	maxCovenMatchResponseBytes = 1 << 20 // 1 MiB

	hindsightStatusSuccess     = "success"
	hindsightStatusClientError = "client_error"
	hindsightStatusServerError = "server_error"
	hindsightStatusTimeout     = "timeout"
)

type covenEntityMatchRequest struct {
	Text            string   `json:"text"`
	MemoryQueryText *string  `json:"memory_query_text,omitempty"`
	IncludeMemory   bool     `json:"include_memory,omitempty"`
	ExcludeEntities []string `json:"exclude_entities,omitempty"`
}

type covenEntityMatchResponse struct {
	Entities       []json.RawMessage `json:"entities"`
	Context        string            `json:"context"`
	MemoryContext  string            `json:"memory_context"`
	MemoryCount    int               `json:"memory_count"`
	MatchedAliases map[string]string `json:"matched_aliases,omitempty"`
}

type covenMatchResult struct {
	Entities       int
	Context        string
	MemoryCount    int
	MemoryContext  string
	MatchedAliases map[string]string
}

type hindsightRecallRequest struct {
	Query     string   `json:"query"`
	Types     []string `json:"types,omitempty"`
	MaxTokens int      `json:"max_tokens,omitempty"`
	Budget    string   `json:"budget,omitempty"`
}

type hindsightRecallScores struct {
	Final    float64  `json:"final"`
	Reranker float64  `json:"reranker"`
	Semantic *float64 `json:"semantic,omitempty"`
	Keyword  *float64 `json:"keyword,omitempty"`
}

type hindsightRecallResult struct {
	ID     string                 `json:"id"`
	Text   string                 `json:"text"`
	Type   string                 `json:"type"`
	Scores *hindsightRecallScores `json:"scores,omitempty"`
}

type hindsightRecallResponse struct {
	Results []hindsightRecallResult `json:"results"`
}

type aliasReplacement struct {
	alias     string
	canonical string
}

var (
	leadingDiscordMentionRe = regexp.MustCompile(`^<@!?(\d+)>[,:]?\s*`)
	firstPersonPronounRe    = regexp.MustCompile(`(?i)\b(i|im|ive|me|my|mine|myself|we|us|our|ours|ourselves)\b`)
)

const hindsightRecallFillerWordList = "a actually again agreed ahead all also an and are awesome " +
	"be bet both but can cool could deadass did do done don't dont either exact exactly " +
	"fine for fr get go good got great haha hahaha heard here " +
	"i i'd i'll i'm i've im in is it it's its just k kk " +
	"let's lets lgtm lmao lol looks make me nah neither nice no nope not now " +
	"of ok okay omg on or please pls really right run " +
	"same send set sgtm ship should so sounds sure " +
	"thank thanks that the them there these think this those thx to too true try ty " +
	"very valid was we we'd we'll we're we've were will with won't wont works would wtf " +
	"ya yeah yep yes yup"

var hindsightRecallFillerWords = buildWordSet(hindsightRecallFillerWordList)

func buildWordSet(words string) map[string]struct{} {
	fields := strings.Fields(words)
	set := make(map[string]struct{}, len(fields))
	for _, w := range fields {
		set[w] = struct{}{}
	}
	return set
}

func hasFirstPersonPronoun(text string) bool {
	return firstPersonPronounRe.MatchString(text)
}

func isSyntheticHindsightWake(content string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(content)), "[VANADIS ")
}

func isLowSignalRecallContent(content string, aliases []aliasReplacement, authorCanonical string) bool {
	for i := 0; i < len(content); {
		if canonical, end, ok := matchAliasAt(content, i, aliases); ok {
			// Skip the speaker's own alias so self-named filler (e.g. "ty" or "will do") stays low-signal.
			if authorCanonical == "" || !strings.EqualFold(canonical, authorCanonical) {
				return false
			}
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(content[i:])
		if !isAliasWordRune(r) {
			i += size
			continue
		}
		j := i + size
		for j < len(content) {
			nr, nsize := utf8.DecodeRuneInString(content[j:])
			if isAliasWordRune(nr) || nr == '\'' || nr == '’' {
				j += nsize
				continue
			}
			break
		}
		word := strings.TrimRight(content[i:j], "'’")
		norm := strings.ToLower(strings.ReplaceAll(word, "’", "'"))
		if _, isFiller := hindsightRecallFillerWords[norm]; !isFiller {
			return false
		}
		i = j
	}
	return true
}

func isAliasWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func foldPrefixEnd(s, lowerPrefix string) (int, bool) {
	si, pi := 0, 0
	for pi < len(lowerPrefix) {
		if si >= len(s) {
			return 0, false
		}
		sr, sSize := utf8.DecodeRuneInString(s[si:])
		pr, pSize := utf8.DecodeRuneInString(lowerPrefix[pi:])
		if unicode.ToLower(sr) != pr {
			return 0, false
		}
		si += sSize
		pi += pSize
	}
	return si, true
}

func normalizeBotNamesForStrip(botNames []string) []string {
	seen := make(map[string]struct{}, len(botNames))
	out := make([]string, 0, len(botNames))
	for _, raw := range botNames {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func trimLeadingBotDiscordMention(s, botUserID string) (string, bool) {
	if botUserID == "" {
		return s, false
	}
	m := leadingDiscordMentionRe.FindStringSubmatchIndex(s)
	if len(m) != 4 || s[m[2]:m[3]] != botUserID {
		return s, false
	}
	return strings.TrimLeftFunc(s[m[1]:], unicode.IsSpace), true
}

func trimLeadingBotNameMention(s string, sortedBotNames []string) (string, bool) {
	if s == "" || s[0] != '@' {
		return s, false
	}
	for _, botName := range sortedBotNames {
		endRel, ok := foldPrefixEnd(s[1:], botName)
		if !ok {
			continue
		}
		after := s[1+endRel:]
		if after == "" {
			return "", true
		}
		if after[0] == ':' || after[0] == ',' {
			return strings.TrimLeftFunc(after[1:], unicode.IsSpace), true
		}
		next, _ := utf8.DecodeRuneInString(after)
		if unicode.IsSpace(next) {
			return strings.TrimLeftFunc(after, unicode.IsSpace), true
		}
	}
	return s, false
}

func stripLeadingBotMentions(content, botUserID string, sortedBotNames []string) string {
	botUserID = strings.TrimSpace(botUserID)
	s := strings.TrimLeftFunc(content, unicode.IsSpace)
	for s != "" {
		if rest, ok := trimLeadingBotDiscordMention(s, botUserID); ok {
			s = rest
			continue
		}
		if rest, ok := trimLeadingBotNameMention(s, sortedBotNames); ok {
			s = rest
			continue
		}
		break
	}
	return strings.TrimSpace(s)
}

func buildAliasReplacements(matchedAliases map[string]string) []aliasReplacement {
	if len(matchedAliases) == 0 {
		return nil
	}
	keys := make([]string, 0, len(matchedAliases))
	for k := range matchedAliases {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	seen := make(map[string]struct{}, len(keys)*2)
	out := make([]aliasReplacement, 0, len(keys)*2)
	canonicals := make([]string, 0, len(keys))
	for _, k := range keys {
		alias := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(k), "@")))
		canonical := strings.TrimSpace(matchedAliases[k])
		if alias == "" || canonical == "" {
			continue
		}
		canonicals = append(canonicals, canonical)
		if _, exists := seen[alias]; exists {
			continue
		}
		seen[alias] = struct{}{}
		out = append(out, aliasReplacement{alias: alias, canonical: canonical})
	}
	// Protect already-canonical names from partial rewrites (e.g. "Sam Lee" with alias "sam" -> "Sam Lee").
	for _, canonical := range canonicals {
		key := strings.ToLower(canonical)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, aliasReplacement{alias: key, canonical: canonical})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].alias) != len(out[j].alias) {
			return len(out[i].alias) > len(out[j].alias)
		}
		return out[i].alias < out[j].alias
	})
	return out
}

func isAliasLeftBoundary(text string, i int) bool {
	if i == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(text[:i])
	return prev != '@' && !isAliasWordRune(prev)
}

func matchAliasAt(text string, i int, aliases []aliasReplacement) (canonical string, end int, ok bool) {
	if !isAliasLeftBoundary(text, i) {
		return "", 0, false
	}
	matchStart := i
	if text[i] == '@' {
		matchStart = i + 1
	}
	for _, a := range aliases {
		endRel, matched := foldPrefixEnd(text[matchStart:], a.alias)
		if !matched {
			continue
		}
		candidateEnd := matchStart + endRel
		if candidateEnd < len(text) {
			next, _ := utf8.DecodeRuneInString(text[candidateEnd:])
			if isAliasWordRune(next) {
				continue
			}
		}
		return a.canonical, candidateEnd, true
	}
	return "", 0, false
}

func rewriteAliases(text string, aliases []aliasReplacement) string {
	if text == "" || len(aliases) == 0 {
		return text
	}
	var sb strings.Builder
	wrote := false
	for i := 0; i < len(text); {
		if canonical, end, ok := matchAliasAt(text, i, aliases); ok {
			if !wrote {
				sb.Grow(len(text))
				sb.WriteString(text[:i])
				wrote = true
			}
			sb.WriteString(canonical)
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if wrote {
			sb.WriteRune(r)
		}
		i += size
	}
	if !wrote {
		return text
	}
	return sb.String()
}

func normalizeHindsightRecallQuery(burst []db.Message, matchedAliases map[string]string, botUserID string, botNames []string, anchorTitle string) string {
	sortedBotNames := normalizeBotNamesForStrip(botNames)
	aliases := buildAliasReplacements(matchedAliases)

	seen := make(map[string]struct{}, len(burst))
	lines := make([]string, 0, len(burst))
	for _, m := range burst {
		content := stripLeadingBotMentions(m.Content, botUserID, sortedBotNames)
		if content == "" || isSyntheticHindsightWake(content) {
			continue
		}
		author := strings.TrimSpace(m.AuthorName)
		if author != "" {
			author = strings.TrimSpace(rewriteAliases(author, aliases))
		}
		if isLowSignalRecallContent(content, aliases, author) {
			continue
		}
		content = strings.TrimSpace(rewriteAliases(content, aliases))
		if content == "" {
			continue
		}
		line := content
		if anchorTitle != "" {
			line = anchorTitle + ": " + content
		} else if hasFirstPersonPronoun(content) && author != "" {
			line = author + ": " + content
		}
		if _, exists := seen[line]; exists {
			continue
		}
		seen[line] = struct{}{}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (te *turnExecution) isWarmHindsightAnchorThread(ctx context.Context) bool {
	if te.isEphemeral {
		return false
	}
	if !te.isCold || strings.TrimSpace(te.previousSessionID) != "" {
		return true
	}
	s := te.store()
	if s == nil {
		return false
	}
	// After turn 1 persists a session ID and turn count 1, isLeaseCold still treats
	// recTurnCount <= 1 as cold when no rotation has occurred and zeroes lease.TurnCount().
	sessID, err := s.GetSessionID(ctx, te.threadID)
	if err != nil || strings.TrimSpace(sessID) == "" {
		return false
	}
	turns, err := s.GetSessionTurnCount(ctx, te.threadID)
	return err == nil && turns >= 1
}

func (te *turnExecution) hindsightRecallAnchorTitle(ctx context.Context, cfg config.HindsightConfig) string {
	if !te.isThread || !cfg.IsEngineeringChannel(te.effectiveID, te.threadID) {
		return ""
	}
	if !te.isWarmHindsightAnchorThread(ctx) {
		return ""
	}
	if title := strings.TrimSpace(te.threadName); title != "" {
		return title
	}
	for _, m := range te.burst {
		if title := strings.TrimSpace(m.ThreadName); title != "" {
			return title
		}
	}
	return ""
}

func filterHindsightRecallResults(results []hindsightRecallResult, minScore float64) (kept []hindsightRecallResult, topScore float64) {
	hasScore := false
	for _, item := range results {
		if item.Scores != nil && (!hasScore || item.Scores.Final > topScore) {
			topScore = item.Scores.Final
			hasScore = true
		}
		if minScore > 0 {
			if item.Scores == nil || item.Scores.Final < minScore {
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept, topScore
}

func extractBurstTexts(burst []db.Message) (matchText, contentText string) {
	seenMatch := make(map[string]struct{}, len(burst)*2)
	matchParts := make([]string, 0, len(burst)*2)
	seenContent := make(map[string]struct{}, len(burst))
	contentParts := make([]string, 0, len(burst))
	appendUnique := func(seen map[string]struct{}, parts *[]string, raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		if _, exists := seen[trimmed]; exists {
			return
		}
		seen[trimmed] = struct{}{}
		*parts = append(*parts, trimmed)
	}
	for _, m := range burst {
		// Intentionally omit m.AuthorGlobalName (display names can spoof matches)
		// and m.ReplyingToAuthor (reply metadata auto-triggers hub entities).
		appendUnique(seenMatch, &matchParts, m.AuthorName)
		appendUnique(seenMatch, &matchParts, m.Content)
		appendUnique(seenContent, &contentParts, m.Content)
	}
	return strings.Join(matchParts, "\n"), strings.Join(contentParts, "\n")
}

func (p *WorkerPool) covenHTTPClient() *http.Client {
	if p != nil && p.cfg.EriHTTPClient != nil {
		return p.cfg.EriHTTPClient
	}
	return &http.Client{
		Timeout:   covenMatchTimeout,
		Transport: k8sauth.NewServiceAccountTransport(nil, p.SATokenPath()),
	}
}

func (p *WorkerPool) hindsightHTTPClient(timeout time.Duration) *http.Client {
	if p.cfg.EriHTTPClient != nil {
		return p.cfg.EriHTTPClient
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: http.DefaultTransport,
	}
}

func formatHindsightRecallContext(results []hindsightRecallResult) string {
	lines := make([]string, 0, len(results))
	for _, item := range results {
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		if id := strings.TrimSpace(item.ID); id != "" {
			lines = append(lines, fmt.Sprintf("- [id:%s] %s", id, text))
		} else {
			lines = append(lines, "- "+text)
		}
	}
	return strings.Join(lines, "\n")
}

func classifyHindsightErrorStatus(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return hindsightStatusTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return hindsightStatusTimeout
	}
	return hindsightStatusServerError
}

func fetchHindsightRecall(ctx context.Context, client *http.Client, hindsightURL, bankID, query string, recallTypes []string, maxTokens int, budget string) (hindsightRecallResponse, string, error) {
	payload, err := json.Marshal(hindsightRecallRequest{
		Query:     query,
		Types:     recallTypes,
		MaxTokens: maxTokens,
		Budget:    budget,
	})
	if err != nil {
		return hindsightRecallResponse{}, hindsightStatusClientError, oops.In(errDomain).Wrapf(err, "marshal hindsight recall request")
	}
	endpoint := strings.TrimRight(strings.TrimSpace(hindsightURL), "/") + "/v1/default/banks/" + url.PathEscape(bankID) + "/memories/recall"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return hindsightRecallResponse{}, hindsightStatusClientError, oops.In(errDomain).Wrapf(err, "build hindsight recall request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return hindsightRecallResponse{}, classifyHindsightErrorStatus(ctx, err), oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "hindsight recall request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCovenMatchResponseBytes))
	if err != nil {
		return hindsightRecallResponse{}, classifyHindsightErrorStatus(ctx, err), oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "read hindsight recall response")
	}
	if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError {
		return hindsightRecallResponse{}, hindsightStatusClientError, oops.In(errDomain).With("bank_id", bankID).With("status_code", resp.StatusCode).Errorf("hindsight recall returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return hindsightRecallResponse{}, hindsightStatusServerError, oops.In(errDomain).With("bank_id", bankID).With("status_code", resp.StatusCode).Errorf("hindsight recall returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var out hindsightRecallResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return hindsightRecallResponse{}, hindsightStatusServerError, oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "decode hindsight recall response")
	}
	return out, hindsightStatusSuccess, nil
}

func (te *turnExecution) slogLogger() *slog.Logger {
	if te.pool.cfg.Logger != nil {
		return te.pool.cfg.Logger
	}
	return slog.Default()
}

func fetchCovenRelationshipContext(ctx context.Context, client *http.Client, covenURL, text string, memoryQueryText *string, includeMemory bool, excludeEntities []string) (covenMatchResult, error) {
	payload, err := json.Marshal(covenEntityMatchRequest{
		Text:            text,
		MemoryQueryText: memoryQueryText,
		IncludeMemory:   includeMemory,
		ExcludeEntities: excludeEntities,
	})
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).Wrapf(err, "marshal coven entity match request")
	}
	endpoint := strings.TrimRight(strings.TrimSpace(covenURL), "/") + "/entities/match"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).Wrapf(err, "build coven entity match request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "coven entity match request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCovenMatchResponseBytes))
	if err != nil {
		return covenMatchResult{}, oops.In(errDomain).With("coven_url", endpoint).Wrapf(err, "read coven entity match response")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return covenMatchResult{}, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("coven entity match returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out covenEntityMatchResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return covenMatchResult{}, oops.In(errDomain).Wrapf(err, "decode coven entity match response")
	}
	return covenMatchResult{
		Entities:       len(out.Entities),
		Context:        strings.TrimSpace(out.Context),
		MemoryCount:    out.MemoryCount,
		MemoryContext:  strings.TrimSpace(out.MemoryContext),
		MatchedAliases: out.MatchedAliases,
	}, nil
}

func (te *turnExecution) runLiveHindsightRecall(ctx context.Context, cfg config.HindsightConfig, bankID, query string) (string, int) {
	if query == "" {
		return "", 0
	}
	timeout := cfg.GetTimeout()
	hsCtx, hsCancel := context.WithTimeout(promptStepCtx(te.poolCtx(), ctx), timeout)
	defer hsCancel()

	start := time.Now()
	hsRes, status, recallErr := fetchHindsightRecall(hsCtx, te.pool.hindsightHTTPClient(timeout), strings.TrimSpace(cfg.URL), bankID, query, cfg.GetRecallTypes(), cfg.GetMaxTokens(), cfg.GetBudget())
	latency := time.Since(start)
	metrics.RecordHindsightLiveRecall(status, latency)
	if recallErr != nil {
		te.slogLogger().WarnContext(ctx, "hindsight live recall failed; failing open with empty memory",
			"bank_id", bankID,
			"channel_id", te.effectiveID,
			"thread_id", te.threadID,
			"status", status,
			"latency_ms", latency.Milliseconds(),
			"error", recallErr,
		)
		return "", 0
	}
	kept, topScore := filterHindsightRecallResults(hsRes.Results, cfg.MinScore)
	formatted := formatHindsightRecallContext(kept)
	count := 0
	if formatted != "" {
		count = len(kept)
	}
	te.slogLogger().InfoContext(ctx, "hindsight live recall completed",
		"bank_id", bankID,
		"channel_id", te.effectiveID,
		"thread_id", te.threadID,
		"hindsight_raw_count", len(hsRes.Results),
		"hindsight_count", len(kept),
		"hindsight_top_score", topScore,
		"hindsight_chars", len(formatted),
		"latency_ms", latency.Milliseconds(),
		"status", status,
	)
	return formatted, count
}

func (te *turnExecution) resolveRelationshipPromptContext(ctx context.Context) (covenMatchResult, error) {
	if te == nil || te.pool == nil || te.pool.appCfg == nil {
		return covenMatchResult{}, nil
	}
	cur := te.pool.appCfg.Current()
	if cur == nil {
		return covenMatchResult{}, nil
	}
	covenURL := strings.TrimRight(strings.TrimSpace(cur.CovenURL), "/")
	if covenURL == "" {
		return covenMatchResult{}, nil
	}
	burstText, contentText := extractBurstTexts(te.burst)
	if burstText == "" {
		return covenMatchResult{}, nil
	}

	hindsightURL := strings.TrimSpace(cur.Hindsight.URL)
	bankID := cur.Hindsight.ResolveBankID(te.effectiveID, te.threadID)
	liveHindsight := cur.Hindsight.LiveRecall && hindsightURL != "" && bankID != ""
	sess := te.pool.getDiscordSession()
	botUserID := ResolveBotUserID(sess)
	botNames := ResolveBotAliases(sess, cur.BotID, te.pool.cfg.AgentName)

	stepCtx, span := te.startPromptStep(promptStepCtx(te.poolCtx(), ctx), spanPromptRelationshipContext)
	reqCtx, cancel := context.WithTimeout(stepCtx, covenMatchTimeout)
	defer cancel()

	res, err := fetchCovenRelationshipContext(reqCtx, te.pool.covenHTTPClient(), covenURL, burstText, &contentText, !liveHindsight, cur.RelationshipExcludeEntities)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		span.End()
		return covenMatchResult{}, err
	}
	span.SetAttributes(
		attrPromptRelationshipEntities.Int(res.Entities),
		attrPromptRelationshipChars.Int(len(res.Context)),
	)
	span.End()

	if liveHindsight {
		anchorTitle := te.hindsightRecallAnchorTitle(promptStepCtx(te.poolCtx(), ctx), cur.Hindsight)
		res.MemoryContext, res.MemoryCount = te.runLiveHindsightRecall(ctx, cur.Hindsight, bankID, normalizeHindsightRecallQuery(te.burst, res.MatchedAliases, botUserID, botNames, anchorTitle))
	}

	if res.Context != "" {
		te.logCtxf(ctx, "[WorkerPool] Injected relationship context (%d entity match(es), %d chars) for #%s", res.Entities, len(res.Context), te.effectiveName)
	}
	if res.MemoryContext != "" {
		te.logCtxf(ctx, "[WorkerPool] Injected retrieved memory (%d fact(s), %d chars) for #%s", res.MemoryCount, len(res.MemoryContext), te.effectiveName)
	}
	return res, nil
}
