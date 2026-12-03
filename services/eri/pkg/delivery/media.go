package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"
)

// fallbackImageBaseName names an image attachment whose URL has no usable file name.
const fallbackImageBaseName = "image.jpg"

// Audio extensions that need MIME sniffing corrections.
const (
	extWAV = ".wav"
	extOGG = ".ogg"
	extM4A = ".m4a"
)

const (
	MaxAttachmentsPerMessage = 10
	MaxAttachmentSizeBytes   = 8 * 1024 * 1024 // 8 MB

	// MaxInternalLLMAttachments caps attachments on eri's /internal/llm
	// endpoint. It is independent of Discord's per-message file cap
	// (MaxAttachmentsPerMessage) since these files go to the model, not Discord.
	MaxInternalLLMAttachments = 32
)

var (
	internalMediaHTTPClient = &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !isInternalAerialHTTPURL(req.URL.String()) {
				return oops.In(errDomain).Errorf("%w: redirect target %q is not an allowed internal .aerial endpoint", ErrInvalidInternalAttachment, req.URL.String())
			}
			if len(via) >= 10 {
				return oops.In(errDomain).New("stopped after 10 redirects")
			}
			return nil
		},
	}
	AllowedInternalHosts = map[string]bool{}
)

// internalFetchStatusError classifies an internal media fetch status: 200 is
// success; 408, 429 and 5xx are transient and stay retryable; any other 4xx is
// deterministic for the URL and wraps ErrInvalidInternalAttachment (terminal);
// anything else (1xx/2xx/3xx that is not 200) stays retryable.
func internalFetchStatusError(status int) error {
	switch {
	case status == http.StatusOK:
		return nil
	case status == http.StatusRequestTimeout, status == http.StatusTooManyRequests:
		return oops.In(errDomain).Errorf("unexpected http status %d", status)
	case status >= 400 && status < 500:
		return oops.In(errDomain).Errorf("%w: unexpected http status %d", ErrInvalidInternalAttachment, status)
	default:
		return oops.In(errDomain).Errorf("unexpected http status %d", status)
	}
}

// ErrInvalidInternalAttachment signals that an internal attachment request specifies an invalid URL,
// disallowed redirect target, or malformed filename, or that the upstream answered with a 4xx status.
var ErrInvalidInternalAttachment = errors.New("invalid internal attachment")

func isInternalAerialHTTPURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	return strings.HasSuffix(host, ".aerial") || AllowedInternalHosts[host]
}

// AllowedAttachmentRoots defines the whitelisted root directories for local file attachments.
var AllowedAttachmentRoots = []string{
	"/root/.gemini/antigravity-cli/brain",
	"/root/.gemini/antigravity-cli/scratch",
	"/data/brain",
	"/data/runtimes",
	"/tmp",
	"/dev/shm",
}

func init() {
	if tmp := os.TempDir(); tmp != "" {
		AllowedAttachmentRoots = append(AllowedAttachmentRoots, tmp)
	}
}

// Attachment represents a validated, memory-safe in-memory file payload for Discord delivery.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// ToDiscordFile converts the memory-safe attachment into a fresh, rewindable *discordgo.File.
func (a *Attachment) ToDiscordFile() *discordgo.File {
	return &discordgo.File{
		Name:        a.Filename,
		ContentType: a.ContentType,
		Reader:      bytes.NewReader(a.Data),
	}
}

var mdImageRegex = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)

func formatUnavailableFallback(altText, baseName string) string {
	if altText != "" {
		return fmt.Sprintf("*(Image attachment unavailable: %s - %s)*", altText, baseName)
	}
	return fmt.Sprintf("*(Image attachment unavailable: %s)*", baseName)
}

func sanitizeImageURLFallbackBaseName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fallbackImageBaseName
	}
	b := filepath.Base(u.Path)
	if b == "" || b == "." || b == "/" {
		return fallbackImageBaseName
	}
	return b
}

func processInternalImageMatch(rawPath, altText string, attachments *[]*Attachment) string {
	if len(*attachments) >= MaxAttachmentsPerMessage {
		return ""
	}
	att, err := ResolveAndFetchInternalImage(rawPath)
	if err != nil {
		return formatUnavailableFallback(altText, sanitizeImageURLFallbackBaseName(rawPath))
	}
	*attachments = append(*attachments, att)
	if altText != "" {
		return fmt.Sprintf("**%s**", altText)
	}
	return ""
}

func processLocalImageMatch(rawPath, baseDir, altText string, attachments *[]*Attachment) string {
	if len(*attachments) >= MaxAttachmentsPerMessage {
		return ""
	}
	att, err := ResolveAndValidateLocalImage(rawPath, baseDir)
	if err != nil {
		baseName := filepath.Base(rawPath)
		if baseName == "" || baseName == "." {
			baseName = "image"
		}
		return formatUnavailableFallback(altText, baseName)
	}
	*attachments = append(*attachments, att)
	if altText != "" {
		return fmt.Sprintf("**%s**", altText)
	}
	return ""
}

func processMediaMarkdownMatch(match, baseDir string, attachments *[]*Attachment) string {
	sub := mdImageRegex.FindStringSubmatch(match)
	if len(sub) < 3 {
		return match
	}
	altText := strings.TrimSpace(sub[1])
	rawPath := strings.TrimSpace(sub[2])

	// Remote URLs: check if internal .aerial URL to attach, otherwise leave untouched for Discord client unfurling
	if strings.HasPrefix(rawPath, "http://") || strings.HasPrefix(rawPath, "https://") {
		if !isInternalAerialHTTPURL(rawPath) || len(*attachments) >= MaxAttachmentsPerMessage {
			return match
		}
		return processInternalImageMatch(rawPath, altText, attachments)
	}

	if len(*attachments) >= MaxAttachmentsPerMessage {
		return match
	}
	return processLocalImageMatch(rawPath, baseDir, altText, attachments)
}

// ExtractAndSanitizeMedia parses markdown image references, resolves and validates local files,
// extracts valid attachments up to MaxAttachmentsPerMessage, and returns sanitized text and attachments.
func ExtractAndSanitizeMedia(text string, baseDir string) (string, []*Attachment) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}

	var attachments []*Attachment
	lines := strings.Split(text, "\n")
	var processedLines []string
	var activeFence string
	var activeFenceLen int

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		fenceMarker, fenceLen, isSingleLineSpan := parseCodeFence(trimmed)
		if fenceMarker != "" && !isSingleLineSpan {
			if activeFence == "" {
				activeFence = fenceMarker
				activeFenceLen = fenceLen
			} else if activeFence == fenceMarker && fenceLen >= activeFenceLen {
				activeFence = ""
				activeFenceLen = 0
			}
			processedLines = append(processedLines, line)
			continue
		}

		if activeFence != "" || isSingleLineSpan {
			processedLines = append(processedLines, line)
			continue
		}

		newLine := mdImageRegex.ReplaceAllStringFunc(line, func(match string) string {
			return processMediaMarkdownMatch(match, baseDir, &attachments)
		})

		processedLines = append(processedLines, newLine)
	}

	cleanedText := strings.Join(processedLines, "\n")
	cleanedText = SanitizeIntermediateStatus(cleanedText)
	cleanedText = FormatDiscordLatex(cleanedText)
	cleanedText = cleanDuplicateBlankLines(cleanedText)

	return cleanedText, attachments
}

var validMediaExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	extWAV:  true,
	".mp3":  true,
	extOGG:  true,
	extM4A:  true,
	".flac": true,
}

func tryAutoAttachEntry(dir string, entry os.DirEntry, baseDir string, cutoff time.Time, existingCanonical map[string]bool) *Attachment {
	if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
		return nil
	}

	ext := strings.ToLower(filepath.Ext(entry.Name()))
	if !validMediaExts[ext] {
		return nil
	}

	fullPath := filepath.Join(dir, entry.Name())
	info, err := entry.Info()
	if err != nil || info.Size() <= 0 || info.Size() > MaxAttachmentSizeBytes {
		return nil
	}

	if info.ModTime().Before(cutoff) {
		return nil
	}

	canonicalPath, err := filepath.EvalSymlinks(fullPath)
	if err != nil {
		canonicalPath = fullPath
	}
	baseName := filepath.Base(canonicalPath)
	if existingCanonical[baseName] || existingCanonical[entry.Name()] {
		return nil
	}

	att, err := ResolveAndValidateLocalImage(fullPath, baseDir)
	if err != nil {
		return nil
	}

	existingCanonical[att.Filename] = true
	existingCanonical[baseName] = true
	existingCanonical[entry.Name()] = true
	return att
}

// AutoAttachNewMedia scans top-level baseDir and baseDir/scratch for newly created/modified
// image files since turnStartTime (with a 2-second safety buffer for OS timestamp truncation)
// and appends resolved attachments up to MaxAttachmentsPerMessage.
func AutoAttachNewMedia(baseDir string, sinceTime time.Time, existing []*Attachment) []*Attachment {
	if baseDir == "" || sinceTime.IsZero() || len(existing) >= MaxAttachmentsPerMessage {
		return existing
	}

	existingCanonical := make(map[string]bool)
	for _, att := range existing {
		if att != nil && att.Filename != "" {
			existingCanonical[att.Filename] = true
		}
	}

	cutoff := sinceTime.Add(-2 * time.Second)
	dirsToScan := []string{
		baseDir,
		filepath.Join(baseDir, "scratch"),
	}

	result := append([]*Attachment(nil), existing...)

	for _, dir := range dirsToScan {
		if len(result) >= MaxAttachmentsPerMessage {
			break
		}

		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			if len(result) >= MaxAttachmentsPerMessage {
				break
			}
			att := tryAutoAttachEntry(dir, entry, baseDir, cutoff, existingCanonical)
			if att != nil {
				result = append(result, att)
			}
		}
	}

	return result
}

var intermediateStatusPhrases = []string{
	"Everything is running smoothly! I'll keep working on this and check in shortly.",
	"Everything is running smoothly! I'll keep working on this and check in shortly!",
	"Everything is running smoothly! I'll keep working on this and check in shortly",
}

var intermediateStatusRegexes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^waiting (for|on) (unit test|docker image|ci checks|ci to complete|github actions|builds|validation|run).*\.?$`),
	regexp.MustCompile(`(?i)^wait for (background task|subagent|remaining subagent|the final subagent).*\.?$`),
}

func isSubstantiveContent(s string) bool {
	clean := strings.Trim(strings.TrimSpace(s), " \t\r\n.!?*-_~`")
	return clean != ""
}

func stripLeadingStatusPhrases(s string) string {
	working := s
	for {
		stripped := false
		for _, phrase := range intermediateStatusPhrases {
			trimmedWorking := strings.TrimSpace(working)
			if after, ok := strings.CutPrefix(trimmedWorking, phrase); ok {
				remainder := strings.TrimSpace(dedentLeadingListChunk(strings.Trim(after, "\r\n")))
				// Only strip if there is substantive remainder (not just punctuation or empty)
				if isSubstantiveContent(remainder) {
					working = remainder
					stripped = true
					break
				}
			}
		}
		if !stripped {
			break
		}
	}
	return working
}

func matchesHarnessStatusChatter(trimmedLine string) bool {
	if trimmedLine == "" {
		return false
	}
	for _, re := range intermediateStatusRegexes {
		if re.MatchString(trimmedLine) {
			return true
		}
	}
	return false
}

func updateFenceState(trimmedLine, activeFence string, activeFenceLen int) (string, int) {
	fenceMarker, fenceLen, isSingleLineSpan := parseCodeFence(trimmedLine)
	if fenceMarker != "" && !isSingleLineSpan {
		if activeFence == "" {
			return fenceMarker, fenceLen
		} else if activeFence == fenceMarker && fenceLen >= activeFenceLen {
			return "", 0
		}
	}
	return activeFence, activeFenceLen
}

// SanitizeIntermediateStatus strips repetitive intermediate task status preambles
// and harness wait lines when followed by substantive response content, and deduplicates consecutive identical lines.
func SanitizeIntermediateStatus(s string) string {
	trimmed := strings.TrimSpace(dedentLeadingListChunk(strings.Trim(s, "\r\n")))
	if trimmed == "" {
		return ""
	}

	// 1. If the message starts with one or more intermediate status phrases followed by other content,
	// strip them off so the final substantive response is not cluttered with status updates.
	working := stripLeadingStatusPhrases(trimmed)

	// 2. Filter intermediate harness status chatter and deduplicate consecutive identical lines outside code blocks.
	// Track code fences accurately to prevent inverting on single-line spans, blockquotes, or tildes.
	lines := strings.Split(working, "\n")
	var deduped []string
	var prevLine string
	var activeFence string
	var activeFenceLen int

	for _, l := range lines {
		trimmedLine := strings.TrimSpace(l)
		activeFence, activeFenceLen = updateFenceState(trimmedLine, activeFence, activeFenceLen)

		inCodeBlock := activeFence != ""
		if !inCodeBlock && matchesHarnessStatusChatter(trimmedLine) {
			continue
		}

		if !inCodeBlock && trimmedLine != "" && trimmedLine == prevLine {
			continue
		}
		deduped = append(deduped, l)
		if !inCodeBlock && trimmedLine != "" {
			prevLine = trimmedLine
		} else if inCodeBlock {
			prevLine = ""
		}
	}

	result := strings.TrimSpace(dedentLeadingListChunk(strings.Join(deduped, "\n")))
	if result == "" && trimmed != "" {
		return trimmed
	}
	return result
}

// parseCodeFence detects markdown code fence delimiters (``` or ~~~), measuring marker length
// and detecting single-line code spans. Leading blockquote markers ('> ') are stripped.
func parseCodeFence(line string) (marker string, length int, isSingleLineSpan bool) {
	trimmed := strings.TrimSpace(line)
	for strings.HasPrefix(trimmed, ">") {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
	}

	switch {
	case strings.HasPrefix(trimmed, "```"):
		marker = "```"
	case strings.HasPrefix(trimmed, "~~~"):
		marker = "~~~"
	default:
		return "", 0, false
	}

	char := rune(marker[0])
	count := 0
	for _, r := range trimmed {
		if r != char {
			break
		}
		count++
	}

	// Check if this line is a single-line code block: e.g. ```bash echo 1``` or ~~~python code~~~
	rest := trimmed[count:]
	if strings.Contains(rest, strings.Repeat(string(char), count)) {
		return marker, count, true
	}

	return marker, count, false
}

func cleanDuplicateBlankLines(s string) string {
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

func resolveSandboxedImagePath(rawPath, baseDir string) (string, error) {
	cleanRaw := strings.TrimPrefix(rawPath, "file://")

	var targetPath string
	switch {
	case filepath.IsAbs(cleanRaw):
		targetPath = filepath.Clean(cleanRaw)
	case baseDir != "":
		targetPath = filepath.Clean(filepath.Join(baseDir, cleanRaw))
	default:
		targetPath = filepath.Clean(cleanRaw)
	}

	// 1. Evaluate symlinks and get canonical path
	canonicalPath, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "file resolution error")
	}

	// 2. Validate against allowed root directories
	var isAllowed bool
	for _, root := range AllowedAttachmentRoots {
		canonicalRoot, err := filepath.EvalSymlinks(filepath.Clean(root))
		if err != nil {
			canonicalRoot = filepath.Clean(root)
		}
		if canonicalPath == canonicalRoot || strings.HasPrefix(canonicalPath, canonicalRoot+string(filepath.Separator)) {
			isAllowed = true
			break
		}
	}

	if !isAllowed {
		return "", oops.In(errDomain).Errorf("access denied: path %q is outside allowed sandbox roots", rawPath)
	}
	return canonicalPath, nil
}

var extMIMEMap = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	extWAV:  "audio/wav",
	".mp3":  "audio/mpeg",
	extOGG:  "audio/ogg",
	extM4A:  "audio/mp4",
	".flac": "audio/flac",
	".json": "application/json",
	".pdf":  "application/pdf",
	".txt":  "text/plain",
}

func resolveFallbackMIMEType(mimeType, ext string) string {
	switch {
	case mimeType == "application/octet-stream":
		if mapped, ok := extMIMEMap[ext]; ok {
			return mapped
		}
	case mimeType == "application/ogg" && ext == extOGG:
		return "audio/ogg"
	case mimeType == "video/mp4" && ext == extM4A:
		return "audio/mp4"
	}
	return mimeType
}

func detectAttachmentMIMETypeBytes(data []byte, ext string) string {
	mimeType := http.DetectContentType(data)
	ext = strings.ToLower(ext)
	if strings.HasPrefix(mimeType, "text/plain") && ext == ".json" {
		if mapped, ok := extMIMEMap[ext]; ok {
			return mapped
		}
	}
	return resolveFallbackMIMEType(mimeType, ext)
}

func detectMediaMIMETypeBytes(data []byte, ext string) (string, error) {
	mimeType := http.DetectContentType(data)
	ext = strings.ToLower(ext)

	if !strings.HasPrefix(mimeType, "image/") && !strings.HasPrefix(mimeType, "audio/") {
		mimeType = resolveFallbackMIMEType(mimeType, ext)
	} else if strings.HasPrefix(mimeType, "audio/") && ext == extWAV && (mimeType == "audio/wave" || mimeType == "audio/x-wav") {
		mimeType = "audio/wav"
	}

	if !strings.HasPrefix(mimeType, "image/") && !strings.HasPrefix(mimeType, "audio/") {
		return "", oops.In(errDomain).Errorf("unsupported MIME type %q: only image/* and audio/* allowed", mimeType)
	}
	return mimeType, nil
}

func detectMediaMIMEType(f *os.File, canonicalPath string) (string, error) {
	header := make([]byte, 512)
	n, err := f.Read(header)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", oops.In(errDomain).Wrapf(err, "failed to read file header")
	}
	return detectMediaMIMETypeBytes(header[:n], filepath.Ext(canonicalPath))
}

func resolveInternalAttachmentFilename(u *url.URL, filename string) (string, error) {
	trimmed := strings.TrimSpace(filename)
	if trimmed != "" {
		clean := filepath.Base(trimmed)
		if clean != trimmed || clean == "." || clean == ".." || clean == "/" || strings.ContainsAny(clean, "/\\\x00\r\n") {
			return "", oops.In(errDomain).Errorf("%w: invalid filename %q", ErrInvalidInternalAttachment, filename)
		}
		return clean, nil
	}
	baseName := filepath.Base(u.Path)
	ext := filepath.Ext(baseName)
	if ext == "" || baseName == "" || baseName == "." || baseName == "/" {
		baseName = fallbackImageBaseName
	}
	return baseName, nil
}

// ResolveAndFetchInternalAttachment fetches and validates any file payload from an internal .aerial endpoint.
func ResolveAndFetchInternalAttachment(ctx context.Context, rawURL, filename string) (*Attachment, error) {
	if !isInternalAerialHTTPURL(rawURL) {
		return nil, oops.In(errDomain).Errorf("%w: url %q is not an allowed internal .aerial endpoint", ErrInvalidInternalAttachment, rawURL)
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("%w: invalid url: %w", ErrInvalidInternalAttachment, err)
	}

	targetFilename, err := resolveInternalAttachmentFilename(u, filename)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to create http request")
	}

	resp, err := internalMediaHTTPClient.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to fetch internal media")
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if statusErr := internalFetchStatusError(resp.StatusCode); statusErr != nil {
		return nil, statusErr
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxAttachmentSizeBytes+1))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to read response body")
	}

	if len(data) == 0 {
		return nil, oops.In(errDomain).Errorf("response body is empty (0 bytes)")
	}
	if int64(len(data)) > MaxAttachmentSizeBytes {
		return nil, oops.In(errDomain).Errorf("response size %d exceeds limit of %d bytes", len(data), MaxAttachmentSizeBytes)
	}

	mimeType := detectAttachmentMIMETypeBytes(data, filepath.Ext(targetFilename))

	return &Attachment{
		Filename:    targetFilename,
		ContentType: mimeType,
		Data:        data,
	}, nil
}

// ResolveAndFetchInternalImage fetches and validates an image from an internal .aerial endpoint.
func ResolveAndFetchInternalImage(rawURL string) (*Attachment, error) {
	// Markdown image rendering has no caller context; the fetch keeps its own 5s timeout.
	att, err := ResolveAndFetchInternalAttachment(context.Background(), rawURL, "")
	if err != nil {
		return nil, err
	}

	mimeType, err := detectMediaMIMETypeBytes(att.Data, filepath.Ext(att.Filename))
	if err != nil {
		return nil, err
	}
	att.ContentType = mimeType
	return att, nil
}

// ResolveAndValidateLocalImage validates path sandboxing, symlinks, file type, size, and MIME header.
func ResolveAndValidateLocalImage(rawPath string, baseDir string) (*Attachment, error) {
	canonicalPath, err := resolveSandboxedImagePath(rawPath, baseDir)
	if err != nil {
		return nil, err
	}

	// 3. Open file
	f, err := os.Open(canonicalPath)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to open file")
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			log.Printf("[Delivery] Warning: failed to close media file %s: %v", canonicalPath, closeErr)
		}
	}()

	// 4. Verify regular file (reject sockets, pipes, devices)
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, oops.In(errDomain).Errorf("file is not a regular file")
	}

	// 5. Size check
	if stat.Size() <= 0 {
		return nil, oops.In(errDomain).Errorf("file is empty (0 bytes)")
	}
	if stat.Size() > MaxAttachmentSizeBytes {
		return nil, oops.In(errDomain).Errorf("file size %d exceeds limit of %d bytes", stat.Size(), MaxAttachmentSizeBytes)
	}

	// 6. Sniff MIME type using first 512 bytes
	mimeType, err := detectMediaMIMEType(f, canonicalPath)
	if err != nil {
		return nil, err
	}

	// 7. Read full file data into memory buffer
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to rewind file")
	}

	data, err := io.ReadAll(io.LimitReader(f, MaxAttachmentSizeBytes+1))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to read file content")
	}
	if int64(len(data)) > MaxAttachmentSizeBytes {
		return nil, oops.In(errDomain).Errorf("file exceeded size limit during read")
	}

	return &Attachment{
		Filename:    filepath.Base(canonicalPath),
		ContentType: mimeType,
		Data:        data,
	}, nil
}
