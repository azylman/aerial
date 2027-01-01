package startpage

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/samber/oops"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const attrClass = "class"

// TransformGlanceHTML parses raw HTML as a body fragment and applies Glance-parity DOM transforms
// without stripping admin-authored tags, inline styles, or SVGs. It drops [data-popover-html]
// subtrees, folds [data-collapse-after] lists into <details>, trims indentation-only whitespace
// outside <pre>/<code>, and ensures <a target="_blank"> sets rel="noopener noreferrer".
// Raw input is capped at 256 KiB and transformed output is capped at 64 KiB.
func TransformGlanceHTML(raw string) (string, error) {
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
		for _, out := range transformNode(n, false) {
			if err := html.Render(&buf, out); err != nil {
				return "", oops.In(errDomain).Wrapf(err, "startpage: failed to render transformed HTML")
			}
			if buf.Len() > maxGlanceHTMLBytes {
				return "", oops.In(errDomain).Errorf("startpage: transformed HTML exceeds %d byte limit", maxGlanceHTMLBytes)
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

func withoutAttr(attrs []html.Attribute, name string) []html.Attribute {
	out := make([]html.Attribute, 0, len(attrs))
	for _, a := range attrs {
		if !strings.EqualFold(strings.TrimSpace(a.Key), name) {
			out = append(out, a)
		}
	}
	return out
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

func buildCollapsedList(n *html.Node, children []*html.Node, limit int) []*html.Node {
	liCount := 0
	for _, ch := range children {
		if ch.Type == html.ElementNode && ch.Namespace == "" && ch.Data == "li" {
			liCount++
		}
	}
	baseAttrs := withoutAttr(n.Attr, "data-collapse-after")
	if liCount <= limit {
		clean := &html.Node{
			Type:      n.Type,
			DataAtom:  n.DataAtom,
			Data:      n.Data,
			Namespace: n.Namespace,
			Attr:      baseAttrs,
		}
		for _, ch := range children {
			clean.AppendChild(ch)
		}
		return []*html.Node{clean}
	}

	overflowAttrs := make([]html.Attribute, len(baseAttrs))
	copy(overflowAttrs, baseAttrs)

	primary := &html.Node{
		Type:      n.Type,
		DataAtom:  n.DataAtom,
		Data:      n.Data,
		Namespace: n.Namespace,
		Attr:      baseAttrs,
	}
	overflow := &html.Node{
		Type:      n.Type,
		DataAtom:  n.DataAtom,
		Data:      n.Data,
		Namespace: n.Namespace,
		Attr:      overflowAttrs,
	}
	seenLI := 0
	for _, ch := range children {
		if seenLI < limit {
			primary.AppendChild(ch)
			if ch.Type == html.ElementNode && ch.Namespace == "" && ch.Data == "li" {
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

func transformNode(n *html.Node, inPre bool) []*html.Node {
	switch n.Type {
	case html.TextNode:
		if !inPre && strings.TrimSpace(n.Data) == "" && strings.ContainsAny(n.Data, "\r\n") {
			return nil
		}
		return []*html.Node{{Type: html.TextNode, Data: n.Data}}
	case html.ElementNode:
		if hasAttr(n.Attr, "data-popover-html") {
			return nil
		}
		tag := strings.ToLower(n.Data)
		isHTML := n.Namespace == ""
		childInPre := inPre || (isHTML && (tag == "pre" || tag == "code"))
		children := transformChildren(n, childInPre)
		if isHTML {
			if limit, ok := collapseAfterLimit(tag, n.Attr); ok {
				return buildCollapsedList(n, children, limit)
			}
		}
		attrs := n.Attr
		if isHTML && tag == "a" {
			attrs = ensureTargetBlankRel(attrs)
		}
		clean := &html.Node{
			Type:      n.Type,
			DataAtom:  n.DataAtom,
			Data:      n.Data,
			Namespace: n.Namespace,
			Attr:      attrs,
		}
		for _, ch := range children {
			clean.AppendChild(ch)
		}
		return []*html.Node{clean}
	default:
		return nil
	}
}

func transformChildren(parent *html.Node, inPre bool) []*html.Node {
	var out []*html.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, transformNode(c, inPre)...)
	}
	return out
}

func ensureTargetBlankRel(attrs []html.Attribute) []html.Attribute {
	targetBlank := false
	for _, a := range attrs {
		if strings.EqualFold(strings.TrimSpace(a.Key), "target") && strings.EqualFold(strings.TrimSpace(a.Val), "_blank") {
			targetBlank = true
			break
		}
	}
	if !targetBlank {
		return attrs
	}
	out := make([]html.Attribute, 0, len(attrs)+1)
	out = append(out, attrs...)
	for i := range out {
		if strings.EqualFold(strings.TrimSpace(out[i].Key), "rel") {
			out[i].Val = "noopener noreferrer"
			return out
		}
	}
	return append(out, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
}
