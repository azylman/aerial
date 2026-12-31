package guard

import (
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const amazonDeepLinkDenyReason = "Cold Amazon deep-link navigation (product, search, cart, or order-history URL) trips AWS WAF human-verification checkpoints. " +
	"If already on Amazon, click the in-page link with browser_click. Otherwise navigate to https://www.amazon.com and click Returns & Orders or search for the product or ASIN via the on-page search box."

var amazonRetailTLDs = map[string]bool{
	"com": true, "ca": true, "co.uk": true, "de": true, "fr": true, "es": true, "it": true,
	"co.jp": true, "com.au": true, "in": true, "com.mx": true, "com.br": true, "nl": true,
	"se": true, "pl": true, "sg": true, "ae": true,
}

var amazonRetailPrefixes = []string{"", "www.", "m.", "smile."}

func isKernelServer(args ToolArgs) bool {
	server := args.ServerName
	if server == "" {
		server = args.ServerNameLower
	}
	server = strings.ToLower(strings.Trim(strings.TrimSpace(server), `"`))
	return server == "kernel" || server == "kernel-mcp"
}

var snapshotElementRefRE = regexp.MustCompile(`^(?:f\d+)*e\d+$`)

func browserSelectorDenyReason(tool string) string {
	return "Raw CSS, XPath, or text selectors on " + tool + " bypass snapshot-first interaction and trigger anti-bot checkpoints. " +
		"Read the page with browser_snapshot first, then pass its [ref=...] identifier (e.g. e42) as target."
}

var kernelTargetTools = map[string]bool{
	"browser_click": true, "browser_type": true, "browser_hover": true, "browser_select_option": true,
	"browser_drop": true,
}

func isSnapshotElementRef(target string) bool {
	return snapshotElementRefRE.MatchString(strings.TrimSpace(target))
}

func inspectKernelBrowserTarget(tool string, raw json.RawMessage) *Decision {
	deny := &Decision{Decision: DecisionDeny, Reason: browserSelectorDenyReason(tool)}
	switch {
	case kernelTargetTools[tool]:
		target := strings.TrimSpace(stringField(parseRawJSONMap(raw), "target"))
		if target != "" && !isSnapshotElementRef(target) {
			return deny
		}
	case tool == "browser_drag":
		m := parseRawJSONMap(raw)
		for _, key := range []string{"startTarget", "endTarget"} {
			target := strings.TrimSpace(stringField(m, key))
			if target != "" && !isSnapshotElementRef(target) {
				return deny
			}
		}
	case tool == "browser_fill_form":
		fields, ok := parseRawJSONMap(raw)["fields"].([]any)
		if !ok {
			return nil
		}
		for _, f := range fields {
			fm, ok := f.(map[string]any)
			if !ok {
				continue
			}
			target := strings.TrimSpace(stringField(fm, "target"))
			if target != "" && !isSnapshotElementRef(target) {
				return deny
			}
		}
	}
	return nil
}

func inspectKernelBrowserNavigate(tool string, raw json.RawMessage) *Decision {
	if tool != "browser_navigate" {
		return nil
	}
	rawURL := strings.TrimSpace(stringField(parseRawJSONMap(raw), "url"))
	if rawURL == "" {
		return nil
	}
	if strings.HasPrefix(rawURL, "//") {
		rawURL = "https:" + rawURL
	} else if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	if isAmazonRetailHost(u.Hostname()) && isBlockedAmazonDeepLinkPath(u.Path) {
		return &Decision{Decision: DecisionDeny, Reason: amazonDeepLinkDenyReason}
	}
	return nil
}

func isAmazonRetailHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	for _, p := range amazonRetailPrefixes {
		rest, ok := strings.CutPrefix(host, p+"amazon.")
		if ok && amazonRetailTLDs[rest] {
			return true
		}
	}
	return false
}

func isBlockedAmazonDeepLinkPath(p string) bool {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" || p == "/" {
		return false
	}
	p = path.Clean("/" + p)
	if p == "/s" || p == "/cart" || p == "/your-orders" || strings.HasPrefix(p, "/s/") || strings.HasPrefix(p, "/cart/") || strings.HasPrefix(p, "/your-orders/") {
		return true
	}
	for _, pre := range []string{"/gp/product/", "/gp/aw/d/", "/product-reviews/", "/gp/cart/", "/gp/aws/cart/", "/gp/your-account/order-history", "/gp/css/order-history"} {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return strings.HasPrefix(p, "/dp/") || strings.Contains(p, "/dp/")
}
