package store

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/samber/oops"
	"golang.org/x/net/html"

	"github.com/azylman/aerial/services/preview/internal/model"
)

const tempIndexPrefix = ".tmp-index-"

var (
	scriptClosePattern = regexp.MustCompile(`(?i)</script`)
	styleClosePattern  = regexp.MustCompile(`(?i)</style`)
	cssURLPattern      = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]+)"|'([^']+)'|([^)\s"']+))\s*\)`)

	inlineMIMETypes = map[string]string{
		".woff2": "font/woff2",
		".woff":  "font/woff",
		".ttf":   "font/ttf",
		".svg":   "image/svg+xml",
		".png":   "image/png",
		".jpg":   "image/jpeg",
		".jpeg":  "image/jpeg",
		".webp":  "image/webp",
		".gif":   "image/gif",
	}

	// WHATWG MIME Sniffing Standard JavaScript MIME type essences.
	javascriptMIMETypes = []string{
		"application/ecmascript",
		"application/javascript",
		"application/x-ecmascript",
		"application/x-javascript",
		"text/ecmascript",
		"text/javascript",
		"text/javascript1.0",
		"text/javascript1.1",
		"text/javascript1.2",
		"text/javascript1.3",
		"text/javascript1.4",
		"text/javascript1.5",
		"text/jscript",
		"text/livescript",
		"text/x-ecmascript",
		"text/x-javascript",
	}
)

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int64
}

func (l *limitedBuffer) write(p []byte) error {
	if int64(len(p)) > l.limit-int64(l.buf.Len()) {
		return oops.In(errDomain).Wrapf(model.ErrBundleTooLarge, "inlined index.html exceeds %d bytes", l.limit)
	}
	l.buf.Write(p)
	return nil
}

func (l *limitedBuffer) writeString(s string) error {
	if int64(len(s)) > l.limit-int64(l.buf.Len()) {
		return oops.In(errDomain).Wrapf(model.ErrBundleTooLarge, "inlined index.html exceeds %d bytes", l.limit)
	}
	l.buf.WriteString(s)
	return nil
}

// inlineIndexAssets rewrites local script, stylesheet, and CSS font/image asset
// references inside stageDir/index.html into inline tags and base64 data URIs.
// Modulepreload and manifest link tags are stripped because they fail inside
// opaque-origin sandboxed iframes. If index.html is absent or unchanged, it
// returns (0, nil).
func inlineIndexAssets(stageDir string, maxExtractedBytes int64) (deltaBytes int64, err error) {
	if maxExtractedBytes <= 0 {
		return 0, oops.In(errDomain).New("max extracted bytes must be positive")
	}
	root, err := os.OpenRoot(stageDir)
	if err != nil {
		return 0, oops.In(errDomain).With("dir", stageDir).Wrapf(err, "open stage root for inlining")
	}
	defer func() {
		err = errors.Join(err, root.Close())
	}()

	orig, found, err := readIndexFile(root, maxExtractedBytes)
	if err != nil || !found {
		return 0, err
	}

	out, changed, err := transformIndexHTML(root, orig, maxExtractedBytes)
	if err != nil || !changed {
		return 0, err
	}

	if writeErr := writeIndexAtomic(stageDir, out); writeErr != nil {
		return 0, writeErr
	}
	return int64(len(out)) - int64(len(orig)), nil
}

func readRegularBounded(f *os.File, maxBytes int64) (data []byte, regular bool, tooLarge bool, err error) {
	info, err := f.Stat()
	if err != nil {
		return nil, false, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, false, nil
	}
	if info.Size() > maxBytes {
		return nil, true, true, nil
	}
	data, err = io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, true, false, err
	}
	return data, true, int64(len(data)) > maxBytes, nil
}

func readIndexFile(root *os.Root, maxBytes int64) (data []byte, found bool, err error) {
	f, err := root.Open("index.html")
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, oops.In(errDomain).Wrapf(err, "open index.html for inlining")
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	data, regular, tooLarge, readErr := readRegularBounded(f, maxBytes)
	if readErr != nil {
		return nil, false, oops.In(errDomain).Wrapf(readErr, "read index.html for inlining")
	}
	if !regular {
		return nil, false, nil
	}
	if tooLarge {
		return nil, false, oops.In(errDomain).Wrapf(model.ErrBundleTooLarge, "index.html exceeds %d bytes", maxBytes)
	}
	return data, true, nil
}

func readAssetFile(root *os.Root, relPath string, maxBytes int64) (data []byte, found bool, err error) {
	f, err := root.Open(relPath)
	if err != nil {
		return nil, false, nil
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	data, regular, tooLarge, readErr := readRegularBounded(f, maxBytes)
	if readErr != nil || !regular {
		return nil, false, nil
	}
	if tooLarge {
		return nil, true, oops.In(errDomain).With("asset", relPath).Wrapf(model.ErrBundleTooLarge, "inlined asset %q exceeds %d bytes", relPath, maxBytes)
	}
	return data, true, nil
}

func transformIndexHTML(root *os.Root, orig []byte, maxBytes int64) ([]byte, bool, error) {
	z := html.NewTokenizer(bytes.NewReader(orig))
	out := limitedBuffer{limit: maxBytes}
	changed := false

	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if errors.Is(z.Err(), io.EOF) {
				if !changed {
					return nil, false, nil
				}
				return out.buf.Bytes(), true, nil
			}
			return nil, false, oops.In(errDomain).Wrapf(z.Err(), "tokenize index.html")
		}

		raw := bytes.Clone(z.Raw())
		if tt == html.StartTagToken || tt == html.SelfClosingTagToken {
			tok := z.Token()
			handled, writeErr := handleInlineTag(root, z, tt, tok, &out, maxBytes)
			if writeErr != nil {
				return nil, false, writeErr
			}
			if handled {
				changed = true
				continue
			}
		}

		if err := out.write(raw); err != nil {
			return nil, false, err
		}
	}
}

func handleInlineTag(root *os.Root, z *html.Tokenizer, tt html.TokenType, tok html.Token, out *limitedBuffer, maxBytes int64) (bool, error) {
	switch tok.Data {
	case "script":
		if tt != html.StartTagToken {
			return false, nil
		}
		return inlineScriptTag(root, z, tok, out, maxBytes)
	case "link":
		return inlineOrStripLinkTag(root, tok, out, maxBytes)
	default:
		return false, nil
	}
}

func inlineScriptTag(root *os.Root, z *html.Tokenizer, tok html.Token, out *limitedBuffer, maxBytes int64) (bool, error) {
	src, hasSrc := attrValue(tok.Attr, "src")
	if !hasSrc {
		return false, nil
	}
	openTag, ok := scriptOpenTag(tok.Attr)
	if !ok {
		return false, nil
	}
	relPath, ok := resolveLocalAsset(src, ".")
	if !ok {
		return false, nil
	}
	js, found, err := readAssetFile(root, relPath, maxBytes)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}

	escaped := escapeClosingTag(js, scriptClosePattern)
	if err := out.writeString(openTag); err != nil {
		return false, err
	}
	if err := out.write(escaped); err != nil {
		return false, err
	}
	if err := out.writeString("</script>"); err != nil {
		return false, err
	}
	skipUntilEndTag(z, "script")
	return true, nil
}

// scriptOpenTag returns the inline opening tag for executable JavaScript
// script elements (absent/empty type, JavaScript MIME type essence, or module).
// Non-executable script blocks (e.g. application/json, text/template, importmap)
// return ok=false so their raw tokens remain untouched.
func scriptOpenTag(attrs []html.Attribute) (string, bool) {
	typ, hasType := attrValue(attrs, "type")
	if !hasType {
		return "<script>", true
	}
	normalized := strings.ToLower(strings.TrimSpace(typ))
	if normalized == "" || slices.Contains(javascriptMIMETypes, normalized) {
		return "<script>", true
	}
	if normalized == "module" {
		return `<script type="module">`, true
	}
	return "", false
}

func inlineOrStripLinkTag(root *os.Root, tok html.Token, out *limitedBuffer, maxBytes int64) (bool, error) {
	relRaw, hasRel := attrValue(tok.Attr, "rel")
	if !hasRel {
		return false, nil
	}
	rels := strings.Fields(strings.ToLower(relRaw))
	if slices.Contains(rels, "modulepreload") || slices.Contains(rels, "manifest") {
		return true, nil
	}
	if !slices.Contains(rels, "stylesheet") || slices.Contains(rels, "alternate") {
		return false, nil
	}
	// HTML <style> has no disabled markup attribute (only the DOM property), so
	// disabled stylesheet links stay untouched instead of becoming active.
	if _, disabled := attrValue(tok.Attr, "disabled"); disabled {
		return false, nil
	}
	href, hasHref := attrValue(tok.Attr, "href")
	if !hasHref {
		return false, nil
	}
	relPath, ok := resolveLocalAsset(href, ".")
	if !ok {
		return false, nil
	}
	css, found, err := readAssetFile(root, relPath, maxBytes)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}

	rewritten, err := inlineCSSURLs(root, css, path.Dir(relPath), maxBytes)
	if err != nil {
		return false, err
	}
	escaped := escapeClosingTag(rewritten, styleClosePattern)
	var styleAttrs []html.Attribute
	for _, key := range []string{"media", "title"} {
		if val, ok := attrValue(tok.Attr, key); ok && strings.TrimSpace(val) != "" {
			styleAttrs = append(styleAttrs, html.Attribute{Key: key, Val: val})
		}
	}
	openTag := (html.Token{Type: html.StartTagToken, Data: "style", Attr: styleAttrs}).String()
	closeTag := (html.Token{Type: html.EndTagToken, Data: "style"}).String()
	if err := out.writeString(openTag); err != nil {
		return false, err
	}
	if err := out.write(escaped); err != nil {
		return false, err
	}
	if err := out.writeString(closeTag); err != nil {
		return false, err
	}
	return true, nil
}

func inlineCSSURLs(root *os.Root, css []byte, baseDir string, maxBytes int64) ([]byte, error) {
	var out bytes.Buffer
	last := 0
	for _, loc := range cssURLPattern.FindAllSubmatchIndex(css, -1) {
		if err := writeBoundedBytes(&out, css[last:loc[0]], maxBytes); err != nil {
			return nil, err
		}
		rawMatch := css[loc[0]:loc[1]]
		rawTarget := firstNonEmptySubmatch(css, loc)
		replacement, replaced, err := buildDataURIReplacement(root, rawTarget, baseDir, maxBytes)
		if err != nil {
			return nil, err
		}
		if replaced {
			if err := writeBoundedBytes(&out, replacement, maxBytes); err != nil {
				return nil, err
			}
		} else {
			if err := writeBoundedBytes(&out, rawMatch, maxBytes); err != nil {
				return nil, err
			}
		}
		last = loc[1]
	}
	if err := writeBoundedBytes(&out, css[last:], maxBytes); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func buildDataURIReplacement(root *os.Root, rawTarget, baseDir string, maxBytes int64) ([]byte, bool, error) {
	relPath, ok := resolveLocalAsset(rawTarget, baseDir)
	if !ok {
		return nil, false, nil
	}
	mimeType, ok := inlineMIMETypes[strings.ToLower(path.Ext(relPath))]
	if !ok {
		return nil, false, nil
	}
	data, found, err := readAssetFile(root, relPath, maxBytes)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	encodedLen := int64(base64.StdEncoding.EncodedLen(len(data)))
	prefix := "url(data:" + mimeType + ";base64,"
	if encodedLen > maxBytes-int64(len(prefix))-1 {
		return nil, false, oops.In(errDomain).With("asset", relPath).Wrapf(model.ErrBundleTooLarge, "data URI for %q exceeds %d bytes", relPath, maxBytes)
	}
	encoded := make([]byte, len(prefix)+int(encodedLen)+1)
	copy(encoded, prefix)
	base64.StdEncoding.Encode(encoded[len(prefix):], data)
	encoded[len(encoded)-1] = ')'
	return encoded, true, nil
}

func firstNonEmptySubmatch(src []byte, loc []int) string {
	for i := 2; i+1 < len(loc); i += 2 {
		if loc[i] >= 0 && loc[i+1] >= loc[i] {
			return string(src[loc[i]:loc[i+1]])
		}
	}
	return ""
}

func writeBoundedBytes(dst *bytes.Buffer, p []byte, maxBytes int64) error {
	if int64(len(p)) > maxBytes-int64(dst.Len()) {
		return oops.In(errDomain).Wrapf(model.ErrBundleTooLarge, "inlined stylesheet exceeds %d bytes", maxBytes)
	}
	dst.Write(p)
	return nil
}

func resolveLocalAsset(rawURL, baseDir string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return "", false
	}
	p := parsed.Path
	if p == "" || strings.ContainsRune(p, '\x00') || strings.ContainsRune(p, '\\') {
		return "", false
	}

	var joined string
	if strings.HasPrefix(p, "/") {
		if slices.Contains(strings.Split(p, "/"), "..") {
			return "", false
		}
		joined = path.Clean(strings.TrimPrefix(p, "/"))
	} else {
		if baseDir == "" {
			baseDir = "."
		}
		joined = path.Join(baseDir, p)
	}
	if joined == "" || joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return "", false
	}
	return joined, true
}

func attrValue(attrs []html.Attribute, key string) (string, bool) {
	for _, a := range attrs {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func escapeClosingTag(content []byte, pattern *regexp.Regexp) []byte {
	return pattern.ReplaceAllFunc(content, func(m []byte) []byte {
		escaped := make([]byte, len(m)+1)
		escaped[0] = m[0]
		escaped[1] = '\\'
		copy(escaped[2:], m[1:])
		return escaped
	})
}

func skipUntilEndTag(z *html.Tokenizer, tagName string) {
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return
		}
		if tt == html.EndTagToken {
			name, _ := z.TagName()
			if strings.EqualFold(string(name), tagName) {
				return
			}
		}
	}
}

func writeIndexAtomic(stageDir string, data []byte) (err error) {
	tmp, err := os.CreateTemp(stageDir, tempIndexPrefix+"*")
	if err != nil {
		return oops.In(errDomain).With("dir", stageDir).Wrapf(err, "create temp index.html")
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				err = errors.Join(err, rmErr)
			}
		}
	}()

	_, writeErr := tmp.Write(data)
	chmodErr := tmp.Chmod(fileMode)
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if joinErr := errors.Join(writeErr, chmodErr, syncErr, closeErr); joinErr != nil {
		return oops.In(errDomain).With("dir", stageDir).Wrapf(joinErr, "write temp index.html")
	}
	if err := os.Rename(tmpName, filepath.Join(stageDir, "index.html")); err != nil {
		return oops.In(errDomain).With("dir", stageDir).Wrapf(err, "commit inlined index.html")
	}
	renamed = true
	return nil
}
