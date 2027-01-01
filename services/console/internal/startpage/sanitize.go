package startpage

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"

	"github.com/samber/oops"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const attrClass = "class"

var allowedGlanceTags = map[string]bool{
	"div":     true,
	"span":    true,
	"p":       true,
	"ul":      true,
	"ol":      true,
	"li":      true,
	"a":       true,
	"strong":  true,
	"em":      true,
	"small":   true,
	"code":    true,
	"pre":     true,
	"table":   true,
	"thead":   true,
	"tbody":   true,
	"tr":      true,
	"th":      true,
	"td":      true,
	"br":      true,
	"hr":      true,
	"img":     true,
	"details": true,
	"summary": true,
}

var droppedSubtreeTags = map[string]bool{
	"script":   true,
	"style":    true,
	"iframe":   true,
	"object":   true,
	"embed":    true,
	"svg":      true,
	"math":     true,
	"form":     true,
	"input":    true,
	"meta":     true,
	"link":     true,
	"base":     true,
	"noscript": true,
	"template": true,
	"textarea": true,
	"select":   true,
	"button":   true,
	"title":    true,
}

// SanitizeGlanceHTML parses raw HTML as a body fragment and strips all tags and attributes
// outside the strict Glance allowlist. Raw input is capped at 256 KiB and sanitized output is capped at 64 KiB.
func SanitizeGlanceHTML(raw string) (string, error) {
	if len(raw) > maxGlanceRawHTMLBytes {
		return "", oops.In(errDomain).With("size", len(raw)).Errorf("startpage: rendered HTML exceeds %d byte limit", maxGlanceRawHTMLBytes)
	}
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}

	ctxNode := &html.Node{
		Type:     html.ElementNode,
		DataAtom: atom.Body,
		Data:     "body",
	}
	nodes, err := html.ParseFragment(strings.NewReader(raw), ctxNode)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "startpage: failed to parse rendered HTML")
	}

	var buf bytes.Buffer
	for _, n := range nodes {
		sanitized := sanitizeNode(n, false)
		for _, out := range sanitized {
			if err := html.Render(&buf, out); err != nil {
				return "", oops.In(errDomain).Wrapf(err, "startpage: failed to render sanitized HTML")
			}
			if buf.Len() > maxGlanceHTMLBytes {
				return "", oops.In(errDomain).Errorf("startpage: sanitized HTML exceeds %d byte limit", maxGlanceHTMLBytes)
			}
		}
	}
	return buf.String(), nil
}

func hasAttr(attrs []html.Attribute, name string) bool {
	for _, a := range attrs {
		if strings.EqualFold(strings.TrimSpace(a.Key), name) {
			return true
		}
	}
	return false
}

func collapseAfterLimit(tag string, attrs []html.Attribute) (int, bool) {
	if tag != "ul" && tag != "ol" {
		return 0, false
	}
	for _, a := range attrs {
		if !strings.EqualFold(strings.TrimSpace(a.Key), "data-collapse-after") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(a.Val))
		if err != nil || n <= 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func buildCollapsedList(tag string, attrs []html.Attribute, children []*html.Node, limit int) []*html.Node {
	liCount := 0
	for _, ch := range children {
		if ch.Type == html.ElementNode && ch.Data == "li" {
			liCount++
		}
	}
	if liCount <= limit {
		clean := &html.Node{
			Type:     html.ElementNode,
			DataAtom: atom.Lookup([]byte(tag)),
			Data:     tag,
			Attr:     attrs,
		}
		for _, ch := range children {
			clean.AppendChild(ch)
		}
		return []*html.Node{clean}
	}

	overflowAttrs := make([]html.Attribute, len(attrs))
	copy(overflowAttrs, attrs)

	primary := &html.Node{
		Type:     html.ElementNode,
		DataAtom: atom.Lookup([]byte(tag)),
		Data:     tag,
		Attr:     attrs,
	}
	overflow := &html.Node{
		Type:     html.ElementNode,
		DataAtom: atom.Lookup([]byte(tag)),
		Data:     tag,
		Attr:     overflowAttrs,
	}
	seenLI := 0
	for _, ch := range children {
		if seenLI < limit {
			primary.AppendChild(ch)
			if ch.Type == html.ElementNode && ch.Data == "li" {
				seenLI++
			}
			continue
		}
		overflow.AppendChild(ch)
	}

	remaining := liCount - limit
	summary := &html.Node{
		Type:     html.ElementNode,
		DataAtom: atom.Summary,
		Data:     "summary",
		Attr:     []html.Attribute{{Key: attrClass, Val: "color-subdue size-h6"}},
	}
	summary.AppendChild(&html.Node{
		Type: html.TextNode,
		Data: "Show " + strconv.Itoa(remaining) + " more",
	})

	details := &html.Node{
		Type:     html.ElementNode,
		DataAtom: atom.Details,
		Data:     "details",
		Attr:     []html.Attribute{{Key: attrClass, Val: "glance-collapse"}},
	}
	details.AppendChild(summary)
	details.AppendChild(overflow)

	return []*html.Node{primary, details}
}

func sanitizeNode(n *html.Node, inPre bool) []*html.Node {
	switch n.Type {
	case html.TextNode:
		if !inPre && strings.TrimSpace(n.Data) == "" && strings.ContainsAny(n.Data, "\r\n") {
			return nil
		}
		return []*html.Node{{Type: html.TextNode, Data: n.Data}}
	case html.ElementNode:
		tag := strings.ToLower(n.Data)
		if droppedSubtreeTags[tag] || hasAttr(n.Attr, "data-popover-html") {
			return nil
		}
		childInPre := inPre || tag == "pre" || tag == "code"
		children := sanitizeChildren(n, childInPre)
		if !allowedGlanceTags[tag] {
			return children
		}
		attrs := sanitizeAttrs(tag, n.Attr)
		if limit, ok := collapseAfterLimit(tag, n.Attr); ok {
			return buildCollapsedList(tag, attrs, children, limit)
		}
		clean := &html.Node{
			Type:     html.ElementNode,
			DataAtom: atom.Lookup([]byte(tag)),
			Data:     tag,
			Attr:     attrs,
		}
		for _, ch := range children {
			clean.AppendChild(ch)
		}
		return []*html.Node{clean}
	default:
		return nil
	}
}

func sanitizeChildren(parent *html.Node, inPre bool) []*html.Node {
	var out []*html.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, sanitizeNode(c, inPre)...)
	}
	return out
}

func sanitizeAttrs(tag string, attrs []html.Attribute) []html.Attribute {
	var out []html.Attribute
	targetBlank := false
	for _, a := range attrs {
		key := strings.ToLower(strings.TrimSpace(a.Key))
		if key == "" || key == "style" || strings.HasPrefix(key, "on") {
			continue
		}
		val, keep := filterAttr(tag, key, a.Val)
		if !keep {
			continue
		}
		if tag == "a" && key == "target" && val == "_blank" {
			targetBlank = true
		}
		out = append(out, html.Attribute{Key: key, Val: val})
	}
	if targetBlank {
		out = setOrReplaceAttr(out, "rel", "noopener noreferrer")
	}
	return out
}

func setOrReplaceAttr(attrs []html.Attribute, key, val string) []html.Attribute {
	for i := range attrs {
		if attrs[i].Key == key {
			attrs[i].Val = val
			return attrs
		}
	}
	return append(attrs, html.Attribute{Key: key, Val: val})
}

func filterAttr(tag, key, val string) (string, bool) {
	switch key {
	case attrClass, "title", "aria-label", "role":
		return val, true
	}
	switch tag {
	case "a":
		return filterAnchorAttr(key, val)
	case "img":
		return filterImgAttr(key, val)
	case "td", "th":
		if (key == "colspan" || key == "rowspan") && isASCIIUnsignedInt(val) {
			return strings.TrimSpace(val), true
		}
	}
	return "", false
}

func filterAnchorAttr(key, val string) (string, bool) {
	switch key {
	case "href":
		return val, isSafeHref(val)
	case "target":
		t := strings.TrimSpace(val)
		if t == "_blank" || t == "_self" {
			return t, true
		}
	}
	return "", false
}

func filterImgAttr(key, val string) (string, bool) {
	switch key {
	case "src":
		return val, isSafeImgSrc(val)
	case "alt":
		return val, true
	case "width", "height":
		if isASCIIUnsignedInt(val) {
			return strings.TrimSpace(val), true
		}
	case "loading":
		l := strings.ToLower(strings.TrimSpace(val))
		if l == "lazy" || l == "eager" {
			return l, true
		}
	}
	return "", false
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isSafeRelativePath(s string) bool {
	return strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "/\\")
}

func isSafeHref(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || hasControlChars(s) {
		return false
	}
	if isSafeRelativePath(s) {
		return true
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == schemeHTTPS || scheme == "http"
}

func isSafeImgSrc(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || hasControlChars(s) {
		return false
	}
	if isSafeRelativePath(s) {
		return true
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, schemeHTTPS)
}

func isASCIIUnsignedInt(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
