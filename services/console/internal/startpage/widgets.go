package startpage

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type cachedEntry[T any] struct {
	value     T
	fetchedAt time.Time
}

// WidgetEngine executes and caches startpage weather, health, and widget queries.
type WidgetEngine struct {
	cfg            Config
	assigned       [][]assignedCard
	lookupEnv      func(string) string
	now            func() time.Time
	weatherBaseURL string
	stdTransport   *http.Transport
	skipTransport  *http.Transport
	stdClient      *http.Client
	insecureClient *http.Client

	mu           sync.RWMutex
	widgetCache  map[string]cachedEntry[WidgetResult]
	healthCache  map[string]cachedEntry[HealthResult]
	weatherCache map[string]cachedEntry[*WeatherData]
	sf           singleflight.Group
}

// NewWidgetEngine constructs a WidgetEngine for the merged startpage configuration.
func NewWidgetEngine(cfg Config, lookupEnv func(string) string) *WidgetEngine {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}
	stdTr := newGuardedTransport(false)
	skipTr := newGuardedTransport(true)
	return &WidgetEngine{
		cfg:            cfg,
		assigned:       assignCardIDs(cfg.Groups),
		lookupEnv:      lookupEnv,
		now:            func() time.Time { return time.Now().UTC() },
		weatherBaseURL: defaultWeatherBaseURL,
		stdTransport:   stdTr,
		skipTransport:  skipTr,
		stdClient:      newGuardedClient(stdTr, nil),
		insecureClient: newGuardedClient(skipTr, nil),
		widgetCache:    make(map[string]cachedEntry[WidgetResult]),
		healthCache:    make(map[string]cachedEntry[HealthResult]),
		weatherCache:   make(map[string]cachedEntry[*WeatherData]),
	}
}

// Close releases idle HTTP connections held by the engine's transports.
func (e *WidgetEngine) Close() {
	if e.stdTransport != nil {
		e.stdTransport.CloseIdleConnections()
	}
	if e.skipTransport != nil {
		e.skipTransport.CloseIdleConnections()
	}
}

func clampWidgetTTL(d time.Duration) time.Duration {
	if d < minWidgetTTL {
		return minWidgetTTL
	}
	if d > maxWidgetTTL {
		return maxWidgetTTL
	}
	return d
}

func widgetTTL(w *WidgetConfig) time.Duration {
	if w == nil {
		return defaultWidgetTTL
	}
	if w.RefreshSeconds > 0 {
		return clampWidgetTTL(time.Duration(w.RefreshSeconds) * time.Second)
	}
	c := strings.TrimSpace(w.Cache)
	if c == "" {
		return defaultWidgetTTL
	}
	d, err := time.ParseDuration(c)
	if err != nil || d <= 0 {
		return defaultWidgetTTL
	}
	return clampWidgetTTL(d)
}

// FetchAll returns cached or freshly fetched weather, health probes, and widget results.
func (e *WidgetEngine) FetchAll(ctx context.Context) WidgetsResponse {
	resp := WidgetsResponse{
		FetchedAt: e.now(),
		Health:    make(map[string]HealthResult),
		Widgets:   make(map[string]WidgetResult),
	}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)

	if e.cfg.Weather != nil {
		weatherCfg := *e.cfg.Weather
		wg.Go(func() {
			data := e.getWeather(ctx, weatherCfg)
			mu.Lock()
			resp.Weather = data
			mu.Unlock()
		})
	}

	for _, groupCards := range e.assigned {
		for _, ac := range groupCards {
			if healthURL := strings.TrimSpace(ac.card.HealthURL); healthURL != "" {
				cardID := ac.id
				wg.Go(func() {
					hr := e.getHealth(ctx, cardID, healthURL)
					mu.Lock()
					resp.Health[cardID] = hr
					mu.Unlock()
				})
			}
			if ac.card.Widget != nil {
				cardID := ac.id
				wcfg := *ac.card.Widget
				wg.Go(func() {
					wr := e.getWidget(ctx, cardID, wcfg)
					mu.Lock()
					resp.Widgets[cardID] = wr
					mu.Unlock()
				})
			}
		}
	}

	wg.Wait()
	return resp
}

func (e *WidgetEngine) getWeather(ctx context.Context, cfg WeatherConfig) *WeatherData {
	data := fetchCached(
		e,
		"weather",
		"weather",
		e.weatherCache,
		defaultWeatherTTL,
		&WeatherData{Status: statusError, Error: "weather unavailable"},
		func() (res *WeatherData, cacheable bool) {
			fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedFetchTimeout)
			defer cancel()
			d, err := fetchWeather(fetchCtx, e.stdClient, e.weatherBaseURL, cfg)
			if err != nil {
				slog.WarnContext(fetchCtx, "[Startpage] weather fetch failed", "error", err)
			}
			return d, err == nil && d != nil
		},
	)
	if data == nil {
		return &WeatherData{Status: statusError, Error: "weather unavailable"}
	}
	cp := *data
	return &cp
}

func fetchCached[T any](
	e *WidgetEngine,
	sfKey string,
	cacheKey string,
	cache map[string]cachedEntry[T],
	ttl time.Duration,
	fallback T,
	fetch func() (T, bool),
) T {
	now := e.now()
	e.mu.RLock()
	cached, ok := cache[cacheKey]
	e.mu.RUnlock()
	if ok && now.Sub(cached.fetchedAt) < ttl {
		return cached.value
	}

	val, sfErr, _ := e.sf.Do(sfKey, func() (any, error) {
		e.mu.RLock()
		fresh, found := cache[cacheKey]
		e.mu.RUnlock()
		if found && e.now().Sub(fresh.fetchedAt) < ttl {
			return fresh.value, nil
		}
		res, cacheable := fetch()
		if cacheable {
			e.mu.Lock()
			cache[cacheKey] = cachedEntry[T]{
				value:     res,
				fetchedAt: e.now(),
			}
			e.mu.Unlock()
		}
		return res, nil
	})
	if sfErr == nil {
		if res, ok := val.(T); ok {
			return res
		}
	}
	return fallback
}

func (e *WidgetEngine) getHealth(ctx context.Context, cardID, healthURL string) HealthResult {
	return fetchCached(
		e,
		"health:"+cardID,
		cardID,
		e.healthCache,
		defaultHealthTTL,
		HealthResult{Status: statusDown, Error: "probe failed"},
		func() (HealthResult, bool) {
			fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedFetchTimeout)
			defer cancel()
			res, err := probeHealth(fetchCtx, e.stdClient, healthURL)
			if err != nil {
				slog.WarnContext(fetchCtx, "[Startpage] health probe failed", "card_id", cardID, "error", err)
			}
			return res, true
		},
	)
}

func (e *WidgetEngine) getWidget(ctx context.Context, cardID string, wcfg WidgetConfig) WidgetResult {
	return fetchCached(
		e,
		"widget:"+cardID,
		cardID,
		e.widgetCache,
		widgetTTL(&wcfg),
		WidgetResult{Type: wcfg.Type, Status: statusError, Error: "widget failed"},
		func() (WidgetResult, bool) {
			fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedFetchTimeout)
			defer cancel()
			return e.dispatchWidget(fetchCtx, cardID, wcfg), true
		},
	)
}

func (e *WidgetEngine) clientFor(wcfg WidgetConfig) (*http.Client, http.RoundTripper) {
	if wcfg.TLSInsecureSkipVerify {
		return e.insecureClient, e.skipTransport
	}
	return e.stdClient, e.stdTransport
}

func (e *WidgetEngine) dispatchWidget(ctx context.Context, cardID string, wcfg WidgetConfig) WidgetResult {
	secret := ResolveSecret(e.lookupEnv, wcfg.SecretRef)
	client, transport := e.clientFor(wcfg)
	var (
		res WidgetResult
		err error
	)
	switch strings.ToLower(strings.TrimSpace(wcfg.Type)) {
	case WidgetTypeJSONAPI:
		res, err = fetchJSONAPI(ctx, client, wcfg, secret)
	case WidgetTypeHomeAssistant:
		res, err = fetchHomeAssistant(ctx, client, wcfg, secret)
	case WidgetTypeUniFi:
		res, err = fetchUniFi(ctx, transport, wcfg, secret)
	case WidgetTypeQNAP:
		res, err = fetchQNAP(ctx, client, wcfg, secret)
	case WidgetTypeGlanceCustomAPI:
		res, err = executeGlanceCustomAPI(ctx, client, wcfg, secret, e.lookupEnv, e.now)
	case WidgetTypeWeather:
		if e.cfg.Weather == nil {
			return WidgetResult{Type: WidgetTypeWeather, Status: statusError, Error: "weather not configured"}
		}
		data := e.getWeather(ctx, *e.cfg.Weather)
		if data.Status != "ok" {
			return WidgetResult{Type: WidgetTypeWeather, Status: statusError, Error: data.Error}
		}
		return WidgetResult{
			Type:   WidgetTypeWeather,
			Status: "ok",
			Rows: []WidgetRow{
				{Label: "Condition", Value: data.Condition},
				{Label: "Temp", Value: formatNumberValue(data.Temperature)},
			},
		}
	default:
		return WidgetResult{Type: wcfg.Type, Status: statusError, Error: "unsupported widget type"}
	}
	if err != nil {
		slog.WarnContext(ctx, "[Startpage] widget fetch failed", "card_id", cardID, "widget_type", wcfg.Type, "error", err)
		if res.Status == "" {
			res.Status = statusError
			res.Error = "widget error"
		}
	}
	return res
}
