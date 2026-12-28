package startpage

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/samber/oops"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var allowedGlanceTags = map[string]bool{
	"div":    true,
	"span":   true,
	"p":      true,
	"ul":     true,
	"ol":     true,
	"li":     true,
	"a":      true,
	"strong": true,
	"em":     true,
	"small":  true,
	"code":   true,
	"pre":    true,
	"table":  true,
	"thead":  true,
	"tbody":  true,
	"tr":     true,
	"th":     true,
	"td":     true,
	"br":     true,
	"hr":     true,
	"img":    true,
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
// outside the strict Glance allowlist. Output is capped at 64 KiB.
func SanitizeGlanceHTML(raw string) (string, error) {
	if len(raw) > maxGlanceHTMLBytes {
		return "", oops.In(errDomain).With("size", len(raw)).Errorf("startpage: rendered HTML exceeds %d byte limit", maxGlanceHTMLBytes)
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
		sanitized := sanitizeNode(n)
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

func sanitizeNode(n *html.Node) []*html.Node {
	switch n.Type {
	case html.TextNode:
		return []*html.Node{{Type: html.TextNode, Data: n.Data}}
	case html.ElementNode:
		tag := strings.ToLower(n.Data)
		if droppedSubtreeTags[tag] {
			return nil
		}
		children := sanitizeChildren(n)
		if !allowedGlanceTags[tag] {
			return children
		}
		clean := &html.Node{
			Type:     html.ElementNode,
			DataAtom: atom.Lookup([]byte(tag)),
			Data:     tag,
			Attr:     sanitizeAttrs(tag, n.Attr),
		}
		for _, ch := range children {
			clean.AppendChild(ch)
		}
		return []*html.Node{clean}
	default:
		return nil
	}
}

func sanitizeChildren(parent *html.Node) []*html.Node {
	var out []*html.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, sanitizeNode(c)...)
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
	case "class", "title", "aria-label", "role":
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
