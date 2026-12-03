package ambient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"time"

	"github.com/samber/oops"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

// MCPInvoker defines the contract for executing an MCP tool.
type MCPInvoker interface {
	Execute(ctx context.Context, name string, args map[string]any) (string, error)
}

// Provider fetches tool data and renders ambient context using Go templates.
type Provider struct {
	cfg           config.AmbientContextConfig
	invoker       MCPInvoker
	cache         string
	expiresAt     time.Time
	hardExpiresAt time.Time
	refreshing    atomic.Int32
	mu            sync.RWMutex
	sf            singleflight.Group
	templateStr   string
	parsedTmpl    *template.Template
	nowFunc       func() time.Time
	cacheTTL      time.Duration
}

func stringifyTemplateArg(s any) string {
	if s == nil {
		return ""
	}
	str := fmt.Sprint(s)
	if str == "<no value>" {
		return ""
	}
	return str
}

func defaultTemplateFunc(def any, val any) any {
	if val == nil {
		return def
	}
	switch v := val.(type) {
	case string:
		if v == "" || v == "<no value>" {
			return def
		}
	case bool:
		if !v {
			return def
		}
	default:
		rv := reflect.ValueOf(val)
		if !rv.IsValid() {
			return def
		}
		switch rv.Kind() {
		case reflect.Array, reflect.Slice, reflect.Map, reflect.String:
			if rv.Len() == 0 {
				return def
			}
		default:
			if rv.IsZero() {
				return def
			}
		}
	}
	return val
}

func ambientTemplateFuncMap() template.FuncMap {
	return template.FuncMap{
		"default": defaultTemplateFunc,
		"trim": func(s any) string {
			return strings.TrimSpace(stringifyTemplateArg(s))
		},
		"lower": func(s any) string {
			return strings.ToLower(stringifyTemplateArg(s))
		},
		"upper": func(s any) string {
			return strings.ToUpper(stringifyTemplateArg(s))
		},
		"json": func(v any) string {
			// nil and (unreachable: template data is decoded JSON) marshal failures render empty.
			if v != nil {
				if b, err := json.Marshal(v); err == nil {
					return string(b)
				}
			}
			return ""
		},
	}
}

// NewProvider creates and initializes a new ambient context Provider.
func NewProvider(cfg config.AmbientContextConfig, invoker MCPInvoker) (*Provider, error) {
	tmplStr := cfg.Template
	if tmplStr == "" && cfg.TemplatePath != "" {
		data, err := os.ReadFile(cfg.TemplatePath)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to read template file")
		}
		tmplStr = string(data)
	}

	parsedTmpl, err := template.New("ambient").
		Option("missingkey=zero").
		Funcs(ambientTemplateFuncMap()).
		Parse(tmplStr)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to parse ambient template")
	}

	ttl := 30 * time.Second
	if cfg.CacheTTL != "" {
		if d, err := time.ParseDuration(cfg.CacheTTL); err == nil && d > 0 {
			ttl = d
		}
	}

	return &Provider{
		cfg:         cfg,
		invoker:     invoker,
		templateStr: tmplStr,
		parsedTmpl:  parsedTmpl,
		nowFunc:     time.Now,
		cacheTTL:    ttl,
	}, nil
}

func (p *Provider) now() time.Time {
	return p.nowFunc()
}

// Prime warms the ambient context cache eagerly.
func (p *Provider) Prime(ctx context.Context) error {
	_, err := p.fetchAndRender(ctx)
	return err
}

func (p *Provider) invokeAmbientTool(ctx context.Context, t config.AmbientToolConfig) any {
	if p.invoker == nil {
		return map[string]any{"error": "nil mcp invoker"}
	}
	resText, err := p.invoker.Execute(ctx, t.Tool, t.Arguments)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var parsed any
	if err := json.Unmarshal([]byte(resText), &parsed); err == nil {
		return parsed
	}
	return map[string]any{"raw": resText, "text": resText}
}

func (p *Provider) collectAmbientToolData(ctx context.Context) (map[string]any, error) {
	timeout := 250 * time.Millisecond
	if p.cfg.TimeoutMs > 0 {
		timeout = time.Duration(p.cfg.TimeoutMs) * time.Millisecond
	}
	toolCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	g, groupCtx := errgroup.WithContext(toolCtx)
	data := make(map[string]any)
	var dataMu sync.Mutex

	for _, tool := range p.cfg.Tools {
		t := tool
		g.Go(func() error {
			val := p.invokeAmbientTool(groupCtx, t)
			dataMu.Lock()
			data[t.Name] = val
			dataMu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	data["now"] = p.now().Format("15:04:05")
	return data, nil
}

func (p *Provider) fetchAndRender(ctx context.Context) (string, error) {
	var needRefresh bool
	res, err, _ := p.sf.Do("ambient_fetch", func() (any, error) {
		curNow := p.now()
		p.mu.RLock()
		if !p.expiresAt.IsZero() && curNow.Before(p.expiresAt) {
			cached := p.cache
			p.mu.RUnlock()
			return cached, nil
		}
		p.mu.RUnlock()

		data, err := p.collectAmbientToolData(ctx)
		if err != nil {
			return nil, err
		}

		if ctx.Err() != nil {
			p.mu.RLock()
			prevCache := p.cache
			p.mu.RUnlock()
			if prevCache != "" {
				needRefresh = true
				return prevCache, nil
			}
		}

		var buf bytes.Buffer
		if err := p.parsedTmpl.Execute(&buf, data); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "ambient template execution error")
		}

		rendered := strings.ReplaceAll(buf.String(), "<no value>", "")
		trimmed := strings.TrimSpace(rendered)
		var formatted string
		if trimmed != "" {
			formatted = fmt.Sprintf("<ambient_context>\n%s\n</ambient_context>", trimmed)
		}

		if ctx.Err() == nil {
			p.mu.Lock()
			p.cache = formatted
			now := p.now()
			p.expiresAt = now.Add(p.cacheTTL)
			p.hardExpiresAt = now.Add(2 * p.cacheTTL)
			p.mu.Unlock()
		}

		return formatted, nil
	})

	if needRefresh {
		p.triggerBackgroundRefresh(ctx)
	}

	if err != nil {
		return "", err
	}
	resStr, ok := res.(string)
	if !ok {
		return "", oops.In(errDomain).Errorf("unexpected ambient result type: %T", res)
	}
	return resStr, nil
}

// triggerBackgroundRefresh refreshes the cache stale-while-revalidate. The refresh outlives the
// request that noticed staleness, so it keeps ctx's values but not its cancellation.
func (p *Provider) triggerBackgroundRefresh(ctx context.Context) {
	if !p.refreshing.CompareAndSwap(0, 1) {
		return
	}
	go func() {
		defer p.refreshing.Store(0)
		timeout := 250 * time.Millisecond
		if p.cfg.TimeoutMs > 0 {
			timeout = time.Duration(p.cfg.TimeoutMs) * time.Millisecond
		}
		bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout+2500*time.Millisecond)
		defer cancel()
		if _, err := p.fetchAndRender(bgCtx); err != nil {
			log.Printf("[Ambient] SWR background refresh warning: %v", err)
		}
	}()
}

// Retrieve returns the rendered ambient context string, caching results in RAM for CacheTTL.
func (p *Provider) Retrieve(ctx context.Context) (string, error) {
	now := p.now()
	p.mu.RLock()
	cached := p.cache
	fresh := !p.expiresAt.IsZero() && now.Before(p.expiresAt)
	withinHardTTL := !p.hardExpiresAt.IsZero() && now.Before(p.hardExpiresAt)
	p.mu.RUnlock()

	if fresh {
		return cached, nil
	}

	if withinHardTTL && cached != "" {
		p.triggerBackgroundRefresh(ctx)
		return cached, nil
	}

	return p.fetchAndRender(ctx)
}
