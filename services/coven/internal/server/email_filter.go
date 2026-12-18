package server

import (
	"cmp"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	defaultMaxThreadChars  = 12000
	gmailMissingHeaderText = "[not present in Gmail response]"
	emailFenceBegin        = "[BEGIN UNTRUSTED EMAIL CONTENT]"
	emailFenceEnd          = "[END UNTRUSTED EMAIL CONTENT]"
	escapedFenceBegin      = "[ESCAPED BEGIN UNTRUSTED EMAIL CONTENT]"
	escapedFenceEnd        = "[ESCAPED END UNTRUSTED EMAIL CONTENT]"
)

var defaultBlockedSenderPrefixes = []string{
	"noreply@",
	"no-reply@",
	"donotreply@",
	"do-not-reply@",
	"notifications@",
	"mailer-daemon@",
	"postmaster@",
	"bounce@",
	"bounces@",
	"automated@",
	"auto-confirm@",
	"alerts@",
}

var defaultBlockedDomains = []string{
	"greenhouse.io",
	"lever.co",
	"ashbyhq.com",
	"icims.com",
	"myworkdayjobs.com",
	"smartrecruiters.com",
	"linkedin.com",
	"indeed.com",
	"glassdoor.com",
	"substack.com",
	"mailchimp.com",
	"sendgrid.net",
	"amazonses.com",
	"hubspot.com",
}

// EmailFilterConfig configures deterministic spam, recruiter, and size filtering for email ingestion.
type EmailFilterConfig struct {
	BlockedSenderPrefixes          []string
	BlockedDomains                 []string
	ExcludedSentDomains            []string
	MaxRecipientsForEntityCreation int
	MaxThreadChars                 int
}

// EmailCandidate represents a deduplicated Gmail thread eligible for ingestion.
type EmailCandidate struct {
	ThreadID        string
	LatestMessageID string
	LatestDate      time.Time
	IsSent          bool
}

// ShouldDropInboundSender reports whether an inbound From header matches a blocked automated
// sender prefix or recruiter/ATS/bulk domain.
func ShouldDropInboundSender(fromHeader string, cfg EmailFilterConfig) bool {
	email := extractEmailAddress(fromHeader)
	if email == "" {
		return false
	}

	prefixes := cfg.BlockedSenderPrefixes
	if len(prefixes) == 0 {
		prefixes = defaultBlockedSenderPrefixes
	}
	for _, prefix := range prefixes {
		p := strings.ToLower(strings.TrimSpace(prefix))
		if p != "" && strings.HasPrefix(email, p) {
			return true
		}
	}

	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return false
	}
	domain := email[at+1:]

	domains := cfg.BlockedDomains
	if len(domains) == 0 {
		domains = defaultBlockedDomains
	}
	for _, blocked := range domains {
		d := strings.ToLower(strings.TrimSpace(blocked))
		if d != "" && (domain == d || strings.HasSuffix(domain, "."+d)) {
			return true
		}
	}

	return false
}

func extractEmailAddress(header string) string {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return ""
	}
	if addr, err := mail.ParseAddress(trimmed); err == nil && addr.Address != "" {
		return strings.ToLower(strings.TrimSpace(addr.Address))
	}
	if start := strings.LastIndex(trimmed, "<"); start >= 0 {
		if end := strings.Index(trimmed[start+1:], ">"); end > 0 {
			candidate := strings.TrimSpace(trimmed[start+1 : start+1+end])
			if strings.Contains(candidate, "@") {
				return strings.ToLower(candidate)
			}
		}
	}
	for field := range strings.FieldsSeq(trimmed) {
		cleaned := strings.Trim(field, "<>,;\"'()")
		if strings.Contains(cleaned, "@") {
			return strings.ToLower(cleaned)
		}
	}
	return ""
}

// CountRecipients returns the combined recipient count across To and Cc headers,
// ignoring google-mcp's missing-header placeholder and falling back gracefully on malformed lists.
func CountRecipients(toHeader, ccHeader string) int {
	return countHeaderRecipients(toHeader) + countHeaderRecipients(ccHeader)
}

func countHeaderRecipients(header string) int {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" || strings.EqualFold(trimmed, gmailMissingHeaderText) {
		return 0
	}
	if addrs, err := mail.ParseAddressList(trimmed); err == nil {
		return len(addrs)
	}
	count := 0
	for part := range strings.SplitSeq(trimmed, ",") {
		p := strings.TrimSpace(part)
		if p == "" || strings.EqualFold(p, gmailMissingHeaderText) {
			continue
		}
		if strings.Contains(p, "@") {
			count++
		}
	}
	return count
}

// AppendExcludedSentDomainsQuery appends -to:<domain> clauses to baseQuery for each
// non-empty trimmed domain without internal whitespace.
// Note: Gmail's -to:<domain> search operator excludes any matching thread that has a recipient
// in that domain (including mixed-recipient threads), which is intentional at search time to
// avoid spending pagination budget on automated upload threads.
func AppendExcludedSentDomainsQuery(baseQuery string, excludedDomains []string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(baseQuery))
	for _, raw := range excludedDomains {
		d := strings.ToLower(strings.TrimSpace(raw))
		if d == "" || strings.ContainsAny(d, " \t\r\n") {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("-to:")
		b.WriteString(d)
	}
	return b.String()
}

// ShouldDropSentThread is a conservative post-fetch defense-in-depth filter for threads that
// reach extraction despite search-time -to:<domain> clauses (for example, direct thread fetches
// or Gmail query edge cases). It returns true only when at least one non-user recipient exists
// across To/Cc headers and every non-user recipient matches an excluded domain (exact or subdomain).
func ShouldDropSentThread(thread *EmailThread, userEmail string, excludedDomains []string) bool {
	if thread == nil || len(thread.Messages) == 0 || len(excludedDomains) == 0 {
		return false
	}
	normalized := make([]string, 0, len(excludedDomains))
	for _, raw := range excludedDomains {
		d := strings.ToLower(strings.TrimSpace(raw))
		if d != "" && !strings.ContainsAny(d, " \t\r\n") {
			normalized = append(normalized, d)
		}
	}
	if len(normalized) == 0 {
		return false
	}

	userAddr := strings.ToLower(strings.TrimSpace(userEmail))
	nonUserCount := 0
	excludedCount := 0
	for _, msg := range thread.Messages {
		for _, header := range []string{msg.To, msg.Cc} {
			for _, addr := range extractHeaderEmails(header) {
				if addr == "" || addr == userAddr {
					continue
				}
				nonUserCount++
				if emailMatchesAnyDomain(addr, normalized) {
					excludedCount++
				}
			}
		}
	}
	return nonUserCount > 0 && excludedCount == nonUserCount
}

func extractHeaderEmails(header string) []string {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" || strings.EqualFold(trimmed, gmailMissingHeaderText) {
		return nil
	}
	if addrs, err := mail.ParseAddressList(trimmed); err == nil {
		out := make([]string, 0, len(addrs))
		for _, a := range addrs {
			if addr := strings.ToLower(strings.TrimSpace(a.Address)); addr != "" {
				out = append(out, addr)
			}
		}
		return out
	}
	var out []string
	for part := range strings.SplitSeq(trimmed, ",") {
		p := strings.TrimSpace(part)
		if p == "" || strings.EqualFold(p, gmailMissingHeaderText) {
			continue
		}
		if addr := extractEmailAddress(p); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}

func emailMatchesAnyDomain(email string, domains []string) bool {
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return false
	}
	domain := email[at+1:]
	for _, d := range domains {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	return false
}

// SanitizeAndFenceThread strips quoted reply lines, collapses blank lines, escapes any literal
// fence delimiters, bounds the output to maxChars (keeping the most recent messages), and wraps
// the result in untrusted email content delimiters.
func SanitizeAndFenceThread(thread *EmailThread, maxChars int) string {
	if maxChars <= 0 {
		maxChars = defaultMaxThreadChars
	}
	if thread == nil || len(thread.Messages) == 0 {
		return emailFenceBegin + "\n" + emailFenceEnd
	}

	formatted := make([]string, 0, len(thread.Messages))
	for _, msg := range thread.Messages {
		formatted = append(formatted, formatSanitizedMessage(msg))
	}

	const separator = "\n\n---\n\n"
	fenceOverhead := len(emailFenceBegin) + len(emailFenceEnd) + 2 // two newlines
	budget := maxChars - fenceOverhead
	if budget <= 0 {
		return emailFenceBegin + "\n" + emailFenceEnd
	}

	var kept []string
	used := 0
	for _, chunk := range slices.Backward(formatted) {
		needed := len(chunk)
		if len(kept) > 0 {
			needed += len(separator)
		}
		if used+needed <= budget {
			kept = append(kept, chunk)
			used += needed
			continue
		}
		if len(kept) == 0 {
			// Always keep at least a truncated slice of the most recent message.
			kept = append(kept, truncateString(chunk, budget))
		}
		break
	}
	slices.Reverse(kept)

	return emailFenceBegin + "\n" + strings.Join(kept, separator) + "\n" + emailFenceEnd
}

func formatSanitizedMessage(msg EmailThreadMessage) string {
	var b strings.Builder
	if msg.From != "" {
		b.WriteString("From: ")
		b.WriteString(escapeEmailFences(msg.From))
		b.WriteByte('\n')
	}
	if msg.Date != "" {
		b.WriteString("Date: ")
		b.WriteString(escapeEmailFences(msg.Date))
		b.WriteByte('\n')
	}
	if msg.Subject != "" {
		b.WriteString("Subject: ")
		b.WriteString(escapeEmailFences(msg.Subject))
		b.WriteByte('\n')
	}
	body := sanitizeEmailBody(msg.Body)
	if body != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(body)
	}
	return strings.TrimSpace(b.String())
}

func sanitizeEmailBody(body string) string {
	normalized := normalizeLineEndings(body)
	var out []string
	prevBlank := false
	for line := range strings.SplitSeq(normalized, "\n") {
		trimmedLeft := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmedLeft, ">") {
			continue
		}
		if strings.TrimSpace(line) == "" {
			if prevBlank || len(out) == 0 {
				continue
			}
			prevBlank = true
			out = append(out, "")
			continue
		}
		prevBlank = false
		out = append(out, escapeEmailFences(line))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func escapeEmailFences(s string) string {
	s = strings.ReplaceAll(s, emailFenceBegin, escapedFenceBegin)
	return strings.ReplaceAll(s, emailFenceEnd, escapedFenceEnd)
}

func truncateString(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	// Avoid splitting a multi-byte UTF-8 rune.
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

// FilterInboundEntityUpdates enforces zero new entity creation for inbound-only threads:
// only facts linked to already-matched entities are kept, and Entities is populated strictly
// with minimal matched entries carrying their existing CanonicalName and Kind so
// SQLStore.UpsertEntityGraph preserves non-person kinds.
func FilterInboundEntityUpdates(updates []ExtractedEntityUpdate, matched []store.MatchedEntity, sourceThreadID string) store.EntityGraphUpdate {
	matchedByName := make(map[string]store.MatchedEntity, len(matched))
	for _, m := range matched {
		key := strings.ToLower(strings.TrimSpace(m.CanonicalName))
		if key != "" {
			matchedByName[key] = m
		}
	}

	var out store.EntityGraphUpdate
	addedEntities := make(map[string]bool)

	for _, u := range updates {
		key := strings.ToLower(strings.TrimSpace(u.CanonicalName))
		m, ok := matchedByName[key]
		if !ok {
			continue
		}
		for _, fact := range u.Facts {
			trimmed := strings.TrimSpace(fact)
			if trimmed == "" {
				continue
			}
			if !addedEntities[key] {
				addedEntities[key] = true
				out.Entities = append(out.Entities, store.EntityUpsertInput{
					CanonicalName: m.CanonicalName,
					Kind:          m.Kind,
				})
			}
			out.Facts = append(out.Facts, store.EntityFactUpsertInput{
				EntityName:     m.CanonicalName,
				FactText:       trimmed,
				SourceThreadID: sourceThreadID,
			})
		}
	}

	return out
}

// DeduplicateAndRankEmailThreads merges sent and inbox search results by ThreadID,
// derives IsSent strictly from sent-query membership, skips already-seen latest messages,
// and sorts deterministically by (IsSent DESC, LatestDate DESC, ThreadID ASC) before capping at limit.
func DeduplicateAndRankEmailThreads(sent, inbox []EmailMessageHeader, seen map[string]string, limit int) []EmailCandidate {
	byThread := make(map[string]*EmailCandidate)
	ingestEmailHeaders(byThread, sent, true)
	ingestEmailHeaders(byThread, inbox, false)

	candidates := make([]EmailCandidate, 0, len(byThread))
	for _, c := range byThread {
		if seen != nil && seen[c.ThreadID] == c.LatestMessageID {
			continue
		}
		candidates = append(candidates, *c)
	}

	slices.SortFunc(candidates, compareEmailCandidates)

	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}

	return candidates
}

func ingestEmailHeaders(byThread map[string]*EmailCandidate, headers []EmailMessageHeader, isSent bool) {
	for _, h := range headers {
		tid := strings.TrimSpace(h.ThreadID)
		if tid == "" {
			continue
		}
		existing, ok := byThread[tid]
		if !ok {
			byThread[tid] = &EmailCandidate{
				ThreadID:        tid,
				LatestMessageID: h.MessageID,
				LatestDate:      h.Date,
				IsSent:          isSent,
			}
			continue
		}
		if isSent {
			existing.IsSent = true
		}
		if h.Date.After(existing.LatestDate) || (h.Date.Equal(existing.LatestDate) && h.MessageID > existing.LatestMessageID) {
			existing.LatestDate = h.Date
			existing.LatestMessageID = h.MessageID
		}
	}
}

func compareEmailCandidates(a, b EmailCandidate) int {
	if a.IsSent != b.IsSent {
		if a.IsSent {
			return -1
		}
		return 1
	}
	if !a.LatestDate.Equal(b.LatestDate) {
		if a.LatestDate.After(b.LatestDate) {
			return -1
		}
		return 1
	}
	return cmp.Compare(a.ThreadID, b.ThreadID)
}
