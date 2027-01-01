package startpage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"
)

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.limit {
		return 0, oops.In(errDomain).With("limit_bytes", l.limit).Errorf("startpage: rendered template exceeds %d byte limit", l.limit)
	}
	return l.buf.Write(p)
}

type glanceJSON struct {
	root any
}

func newGlanceJSON(data []byte) *glanceJSON {
	var root any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &root); err != nil {
			return &glanceJSON{}
		}
	}
	return &glanceJSON{root: root}
}

func (g *glanceJSON) Get(path string) *glanceJSON {
	if g.root == nil {
		return &glanceJSON{}
	}
	val, ok := dotPathLookup(g.root, path)
	if !ok {
		return &glanceJSON{}
	}
	return &glanceJSON{root: val}
}

func (g *glanceJSON) Exists(path string) bool {
	if g.root == nil {
		return false
	}
	val, ok := dotPathLookup(g.root, path)
	return ok && val != nil
}

func (g *glanceJSON) String(path string) string {
	if g.root == nil {
		return ""
	}
	val, ok := dotPathLookup(g.root, path)
	if !ok || val == nil {
		return ""
	}
	return formatScalarString(val)
}

func (g *glanceJSON) Int(path string) int64 {
	if g.root == nil {
		return 0
	}
	val, ok := dotPathLookup(g.root, path)
	if !ok || val == nil {
		return 0
	}
	if f, ok := asFloat64(val); ok {
		return int64(f)
	}
	return 0
}

func (g *glanceJSON) Float(path string) float64 {
	if g.root == nil {
		return 0
	}
	val, ok := dotPathLookup(g.root, path)
	if !ok || val == nil {
		return 0
	}
	if f, ok := asFloat64(val); ok {
		return f
	}
	return 0
}

func (g *glanceJSON) Bool(path string) bool {
	if g.root == nil {
		return false
	}
	val, ok := dotPathLookup(g.root, path)
	if !ok || val == nil {
		return false
	}
	if b, ok := val.(bool); ok {
		return b
	}
	return false
}

func (g *glanceJSON) Array(path string) []*glanceJSON {
	if g.root == nil {
		return nil
	}
	val, ok := dotPathLookup(g.root, path)
	if !ok || val == nil {
		return nil
	}
	items, ok := val.([]any)
	if !ok {
		return nil
	}
	out := make([]*glanceJSON, len(items))
	for i, item := range items {
		out[i] = &glanceJSON{root: item}
	}
	return out
}

type glanceHTTPResponse struct {
	StatusCode int
	Status     string
}

type glanceTemplateContext struct {
	JSON        *glanceJSON
	Response    glanceHTTPResponse
	Options     map[string]any
	subrequests map[string]*glanceTemplateContext
}

func (c *glanceTemplateContext) Subrequest(name string) *glanceTemplateContext {
	if c.subrequests == nil {
		return &glanceTemplateContext{JSON: &glanceJSON{}, Options: map[string]any{}}
	}
	if sub, ok := c.subrequests[strings.TrimSpace(name)]; ok {
		return sub
	}
	return &glanceTemplateContext{JSON: &glanceJSON{}, Options: map[string]any{}}
}

func formatApproxNumber(val any) string {
	f, ok := asFloat64(val)
	if !ok {
		return fmt.Sprint(val)
	}
	abs := math.Abs(f)
	switch {
	case abs >= 1_000_000:
		return fmt.Sprintf("%.1fM", f/1_000_000)
	case abs >= 1_000:
		return fmt.Sprintf("%.1fk", f/1_000)
	default:
		return formatNumberValue(f)
	}
}

func asInt64(val any) (int64, bool) {
	switch v := val.(type) {
	case int:
		return int64(v), true
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case uint:
		if uint64(v) > math.MaxInt64 {
			return 0, false
		}
		return int64(v), true
	case uint8:
		return int64(v), true
	case uint16:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		if v > math.MaxInt64 {
			return 0, false
		}
		return int64(v), true
	case uintptr:
		if uint64(v) > math.MaxInt64 {
			return 0, false
		}
		return int64(v), true
	default:
		return 0, false
	}
}

func parseTime(layout, raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(strings.TrimSpace(layout)) {
	case "rfc3339":
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, oops.In(errDomain).With("layout", layout).Wrapf(err, "startpage: failed to parse rfc3339 time")
		}
		return t, nil
	case "rfc3339nano":
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return time.Time{}, oops.In(errDomain).With("layout", layout).Wrapf(err, "startpage: failed to parse rfc3339nano time")
		}
		return t, nil
	case "unix":
		sec, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return time.Time{}, oops.In(errDomain).With("layout", layout).Wrapf(err, "startpage: failed to parse unix timestamp")
		}
		return time.Unix(sec, 0).UTC(), nil
	default:
		t, err := time.Parse(layout, s)
		if err != nil {
			return time.Time{}, oops.In(errDomain).With("layout", layout).Wrapf(err, "startpage: failed to parse time")
		}
		return t, nil
	}
}

func toRelativeTime(val any, now time.Time) string {
	var t time.Time
	switch v := val.(type) {
	case time.Time:
		if v.IsZero() {
			return ""
		}
		t = v
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return ""
		}
		var err error
		t, err = time.Parse(time.RFC3339, s)
		if err != nil {
			t, err = time.Parse(time.RFC3339Nano, s)
			if err != nil {
				return s
			}
		}
	default:
		return ""
	}
	diff := now.Sub(t)
	if diff < 0 {
		diff = -diff
	}
	switch {
	case diff < time.Minute:
		return strconv.Itoa(int(diff.Seconds())) + "s"
	case diff < time.Hour:
		return strconv.Itoa(int(diff.Minutes())) + "m"
	case diff < 24*time.Hour:
		return strconv.Itoa(int(diff.Hours())) + "h"
	default:
		return strconv.Itoa(int(diff.Hours()/24)) + "d"
	}
}

func glanceFuncMap(now func() time.Time) template.FuncMap {
	return template.FuncMap{
		"formatNumber": func(v any) string {
			if f, ok := asFloat64(v); ok {
				return formatNumberValue(f)
			}
			return fmt.Sprint(v)
		},
		"formatApproxNumber": formatApproxNumber,
		"formatBytes": func(v any) string {
			if f, ok := asFloat64(v); ok {
				return formatBytesValue(f)
			}
			return fmt.Sprint(v)
		},
		"parseTime": parseTime,
		"toRelativeTime": func(val any) string {
			return toRelativeTime(val, now())
		},
		"toFloat": func(v any) float64 {
			f, _ := asFloat64(v)
			return f
		},
		"toInt": func(v any) int64 {
			f, _ := asFloat64(v)
			return int64(f)
		},
		"add": func(a, b any) any {
			if ia, okA := asInt64(a); okA {
				if ib, okB := asInt64(b); okB {
					return ia + ib
				}
			}
			fa, _ := asFloat64(a)
			fb, _ := asFloat64(b)
			return fa + fb
		},
		"sub": func(a, b any) any {
			if ia, okA := asInt64(a); okA {
				if ib, okB := asInt64(b); okB {
					return ia - ib
				}
			}
			fa, _ := asFloat64(a)
			fb, _ := asFloat64(b)
			return fa - fb
		},
		"mul": func(a, b any) any {
			if ia, okA := asInt64(a); okA {
				if ib, okB := asInt64(b); okB {
					return ia * ib
				}
			}
			fa, _ := asFloat64(a)
			fb, _ := asFloat64(b)
			return fa * fb
		},
		"div": func(a, b any) float64 {
			fa, _ := asFloat64(a)
			fb, _ := asFloat64(b)
			if fb == 0 {
				return 0
			}
			return fa / fb
		},
		"trimPrefix": strings.TrimPrefix,
		"trimSuffix": strings.TrimSuffix,
		"trimSpace":  strings.TrimSpace,
		"replaceAll": strings.ReplaceAll,
		"lower":      strings.ToLower,
		"upper":      strings.ToUpper,
		"hasPrefix":  strings.HasPrefix,
		"hasSuffix":  strings.HasSuffix,
		"contains":   strings.Contains,
		"concat": func(parts ...string) string {
			return strings.Join(parts, "")
		},
	}
}

func fetchGlanceEndpoint(ctx context.Context, client *http.Client, rawURL, method string, headers, params map[string]string, secret string) (*glanceTemplateContext, error) {
	targetURL, err := appendQueryParams(rawURL, params)
	if err != nil {
		return nil, err
	}
	code, data, err := doLimitedRequest(ctx, client, strings.ToUpper(strings.TrimSpace(method)), targetURL, http.NoBody, headers, secret)
	if err != nil {
		return nil, err
	}
	return &glanceTemplateContext{
		JSON: newGlanceJSON(data),
		Response: glanceHTTPResponse{
			StatusCode: code,
			Status:     http.StatusText(code),
		},
		Options: map[string]any{},
	}, nil
}

func executeGlanceCustomAPI(ctx context.Context, client *http.Client, w WidgetConfig, secret string, lookupEnv func(string) string, now func() time.Time) (WidgetResult, error) {
	if len(w.Subrequests) > maxSubrequests {
		return WidgetResult{
			Type:   WidgetTypeGlanceCustomAPI,
			Status: statusError,
			Error:  fmt.Sprintf("too many subrequests (max %d)", maxSubrequests),
		}, oops.In(errDomain).With("count", len(w.Subrequests)).Errorf("startpage: glance subrequests exceed max %d", maxSubrequests)
	}
	if strings.TrimSpace(w.Template) == "" {
		return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: "missing template"}, oops.In(errDomain).Errorf("startpage: glance widget template is empty")
	}

	rootCtx := &glanceTemplateContext{
		JSON:        &glanceJSON{},
		Options:     map[string]any{},
		subrequests: make(map[string]*glanceTemplateContext, len(w.Subrequests)),
	}
	if strings.TrimSpace(w.URL) != "" {
		primary, err := fetchGlanceEndpoint(ctx, client, w.URL, w.Method, w.Headers, w.Parameters, secret)
		if err != nil {
			return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: errMsgRequestFailed}, err
		}
		rootCtx.JSON = primary.JSON
		rootCtx.Response = primary.Response
	}

	for _, sub := range w.Subrequests {
		name := strings.TrimSpace(sub.Name)
		if name == "" {
			return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: "unnamed subrequest"}, oops.In(errDomain).Errorf("startpage: glance subrequest name cannot be empty")
		}
		subSecret := ""
		switch {
		case strings.TrimSpace(sub.SecretRef) != "":
			subSecret = ResolveSecret(lookupEnv, sub.SecretRef)
		case strings.TrimSpace(w.URL) != "" && sameOrigin(w.URL, sub.URL):
			subSecret = secret
		}
		subCtx, err := fetchGlanceEndpoint(ctx, client, sub.URL, sub.Method, sub.Headers, sub.Parameters, subSecret)
		if err != nil {
			return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: "subrequest failed"}, err
		}
		rootCtx.subrequests[name] = subCtx
	}

	tmpl, err := template.New("glance").Option("missingkey=zero").Funcs(glanceFuncMap(now)).Parse(w.Template)
	if err != nil {
		return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: "invalid template"}, oops.In(errDomain).Wrapf(err, "startpage: failed to parse glance template")
	}

	out := &limitedBuffer{limit: maxGlanceRawHTMLBytes}
	if execErr := tmpl.Execute(out, rootCtx); execErr != nil {
		return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: "template render failed"}, oops.In(errDomain).Wrapf(execErr, "startpage: failed to execute glance template")
	}

	transformed, err := TransformGlanceHTML(out.buf.String())
	if err != nil {
		return WidgetResult{Type: WidgetTypeGlanceCustomAPI, Status: statusError, Error: "transform failed"}, err
	}
	return WidgetResult{
		Type:   WidgetTypeGlanceCustomAPI,
		Status: "ok",
		HTML:   transformed,
	}, nil
}
