package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/tracing"
)

// upstreamClients are the console's ServiceAccount-authenticated clients for brain/haro and
// vanadis, built once per mux from ConsoleConfig.TokenPath.
type upstreamClients struct {
	brain   *http.Client
	vanadis *http.Client
}

// brainBaseTransport and vanadisBaseTransport are the shared tuned transports under every
// upstreamClients, so connections pool across muxes and one CloseIdleConnections drains them.
var (
	brainBaseTransport   = newTunedTransport()
	vanadisBaseTransport = newTunedTransport()
)

func newTunedTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          50,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// newUpstreamClients reads the ServiceAccount token from tokenPath ("" means
// k8sauth.DefaultTokenPath). Brain requests require the token; vanadis requests carry it when
// present (vanadis authorizes reads via TokenReview + SubjectAccessReview).
func newUpstreamClients(tokenPath string) upstreamClients {
	ts := k8sauth.NewTokenSource(tokenPath, time.Now)
	return upstreamClients{
		brain: tracing.Client(&http.Client{
			Timeout:   5 * time.Second,
			Transport: k8sauth.NewServiceAccountTransportWithSource(brainBaseTransport, ts),
		}),
		vanadis: newVanadisHTTPClient(vanadisBaseTransport, ts),
	}
}

// newVanadisHTTPClient builds the vanadis client around ts: the projected token is re-read
// through ts (60s cache), so kubelet rotations are picked up without a restart.
func newVanadisHTTPClient(base http.RoundTripper, ts *k8sauth.TokenSource) *http.Client {
	return tracing.Client(&http.Client{
		Timeout: 5 * time.Second,
		Transport: &optionalServiceAccountTransport{
			base:   base,
			tokens: ts,
			authed: k8sauth.NewServiceAccountTransportWithSource(base, ts),
		},
	})
}

// optionalServiceAccountTransport injects the ServiceAccount bearer token when the token file
// exists and sends the request unauthenticated when it does not (local dev outside a pod), so
// the upstream answers 401 visibly instead of the client failing before the request leaves.
// Any other token error (unreadable or empty file) fails the request.
type optionalServiceAccountTransport struct {
	base   http.RoundTripper
	tokens *k8sauth.TokenSource
	authed http.RoundTripper
}

func (t *optionalServiceAccountTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, err := t.tokens.Token(); errors.Is(err, fs.ErrNotExist) {
		return t.base.RoundTrip(req)
	}
	return t.authed.RoundTrip(req)
}

// CloseIdleConnections forwards to the shared base transport.
func (t *optionalServiceAccountTransport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// fetchUpstreamJSON executes an HTTP GET request with a 4-second timeout against targetURL,
// decodes any non-200 JSON error into upstreamErrMsg, or unmarshals the 200 OK JSON response into dest.
func fetchUpstreamJSON(ctx context.Context, client *http.Client, targetURL string, dest any) (int, string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	defer drainAndClose(resp.Body, "upstream response body")

	if resp.StatusCode != http.StatusOK {
		var errPayload struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&errPayload); err == nil && errPayload.Error != "" {
			return resp.StatusCode, strings.TrimSpace(errPayload.Error), oops.In(errDomain).Errorf("upstream returned HTTP %d", resp.StatusCode)
		}
		return resp.StatusCode, "", oops.In(errDomain).Errorf("upstream returned HTTP %d", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(dest); err != nil {
		return http.StatusOK, "", err
	}
	return http.StatusOK, "", nil
}

func writeUpstreamGETError[T any](
	w http.ResponseWriter,
	r *http.Request,
	upstreamLabel, unreachableMsg, targetURL string,
	statusCode int,
	fetchErr error,
	makeErrPayload func(status, errMsg string) T,
) {
	if statusCode == 0 {
		log.Printf("[Console] Upstream %s request failed (%s): %v", upstreamLabel, targetURL, fetchErr)
		writeJSON(w, r, http.StatusServiceUnavailable, makeErrPayload(statusDegraded, unreachableMsg))
		return
	}
	if statusCode != http.StatusOK {
		log.Printf("[Console] Upstream %s returned status %d", upstreamLabel, statusCode)
		writeJSON(w, r, statusCode, makeErrPayload(statusError, "Upstream "+upstreamLabel+" error occurred"))
		return
	}
	writeJSON(w, r, http.StatusBadGateway, makeErrPayload(statusError, "Failed to decode upstream "+upstreamLabel+" response"))
}

func serveUpstreamGET[T any](
	w http.ResponseWriter,
	r *http.Request,
	client *http.Client,
	upstreamLabel, unreachableMsg, targetURL string,
	urlErr error,
	makeErrPayload func(status, errMsg string) T,
	normalize func(*T),
) {
	if r.Method != http.MethodGet {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if urlErr != nil {
		http.Error(w, `{"error":"Invalid upstream URL configuration"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

	var data T
	statusCode, _, fetchErr := fetchUpstreamJSON(r.Context(), client, targetURL, &data)
	if fetchErr != nil {
		writeUpstreamGETError(w, r, upstreamLabel, unreachableMsg, targetURL, statusCode, fetchErr, makeErrPayload)
		return
	}

	if normalize != nil {
		normalize(&data)
	}

	writeJSON(w, r, http.StatusOK, data)
}

const (
	defaultFactsCacheTTL            = 15 * time.Second
	defaultFactsCacheStaleTTL       = 10 * time.Minute
	defaultFactsCacheRefreshTimeout = 5 * time.Second
	defaultFactsCacheMaxEntries     = 64
)

type factsCacheKey struct {
	targetURL       string
	normalizedAgent string
}

type factsCacheEntry struct {
	rawJSON   []byte
	gzipJSON  []byte
	fetchedAt time.Time
}

type factsResponseCache struct {
	mu         sync.RWMutex
	entries    map[factsCacheKey]factsCacheEntry
	refreshing map[factsCacheKey]struct{}
	gen        uint64
	ttl        time.Duration
	staleTTL   time.Duration
	maxEntries int
	now        func() time.Time
	wg         sync.WaitGroup
}

func newFactsResponseCache(nowFn func() time.Time) *factsResponseCache {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &factsResponseCache{
		entries:    make(map[factsCacheKey]factsCacheEntry),
		refreshing: make(map[factsCacheKey]struct{}),
		ttl:        defaultFactsCacheTTL,
		staleTTL:   defaultFactsCacheStaleTTL,
		maxEntries: defaultFactsCacheMaxEntries,
		now:        nowFn,
	}
}

func (c *factsResponseCache) wait() {
	c.wg.Wait()
}

func (c *factsResponseCache) reset() {
	c.mu.Lock()
	c.gen++
	clear(c.entries)
	clear(c.refreshing)
	c.mu.Unlock()
	c.wait()
}

// get returns the cached entry, whether a serveable entry was found (fresh or stale),
// and whether that entry is past ttl and should trigger a background revalidation.
func (c *factsResponseCache) get(key factsCacheKey) (factsCacheEntry, bool, bool) {
	now := c.now()
	c.mu.RLock()
	entry, ok := c.entries[key]
	ttl, staleTTL := c.ttl, c.staleTTL
	c.mu.RUnlock()
	if !ok {
		return factsCacheEntry{}, false, false
	}
	age := now.Sub(entry.fetchedAt)
	if age < ttl {
		return entry, true, false
	}
	if age < staleTTL {
		return entry, true, true
	}
	return factsCacheEntry{}, false, false
}

func (c *factsResponseCache) set(key factsCacheKey, entry factsCacheEntry) {
	now := c.now()
	if entry.fetchedAt.IsZero() {
		entry.fetchedAt = now
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(key, entry, now)
}

func (c *factsResponseCache) setWithGen(key factsCacheKey, entry factsCacheEntry, gen uint64) {
	now := c.now()
	if entry.fetchedAt.IsZero() {
		entry.fetchedAt = now
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	c.setLocked(key, entry, now)
}

func (c *factsResponseCache) setLocked(key factsCacheKey, entry factsCacheEntry, now time.Time) {
	expireAfter := max(c.ttl, c.staleTTL)
	for k, existing := range c.entries {
		if now.Sub(existing.fetchedAt) >= expireAfter {
			delete(c.entries, k)
		}
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
		var oldestKey factsCacheKey
		var oldestTime time.Time
		first := true
		for k, existing := range c.entries {
			if first || existing.fetchedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = existing.fetchedAt
				first = false
			}
		}
		if !first {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = entry
}

func (c *factsResponseCache) refreshAsync(parentCtx context.Context, key factsCacheKey, fetch func(context.Context) (factsCacheEntry, bool)) {
	c.mu.Lock()
	if _, inFlight := c.refreshing[key]; inFlight {
		c.mu.Unlock()
		return
	}
	c.refreshing[key] = struct{}{}
	gen := c.gen
	c.wg.Add(1)
	c.mu.Unlock()

	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), defaultFactsCacheRefreshTimeout)
	go func() {
		defer c.wg.Done()
		defer cancel()
		defer func() {
			c.mu.Lock()
			if c.gen == gen {
				delete(c.refreshing, key)
			}
			c.mu.Unlock()
		}()

		entry, ok := fetch(refreshCtx)
		if !ok {
			return
		}
		c.setWithGen(key, entry, gen)
	}()
}

func refreshCachedResponse[T any](
	ctx context.Context,
	cache *factsResponseCache,
	key factsCacheKey,
	upstreamLabel string,
	fetch func(context.Context) (T, int, error),
) {
	cache.refreshAsync(ctx, key, func(bgCtx context.Context) (factsCacheEntry, bool) {
		data, statusCode, fetchErr := fetch(bgCtx)
		if fetchErr != nil {
			slog.WarnContext(bgCtx, "[Console] Background cache refresh failed", "upstream", upstreamLabel, "status", statusCode, "error", fetchErr)
			return factsCacheEntry{}, false
		}
		freshEntry, encErr := encodeResponseCacheEntry(data, cache.now())
		if encErr != nil {
			slog.ErrorContext(bgCtx, "[Console:HTTP] failed to marshal cached JSON response", "upstream", upstreamLabel, "error", encErr)
			return factsCacheEntry{}, false
		}
		return freshEntry, true
	})
}

var (
	factsCache       = newFactsResponseCache(nil)
	entityGraphCache = newFactsResponseCache(nil)
)

func normalizeFactsAgentFilter(rawAgent string) string {
	if rawAgent == "" || strings.EqualFold(rawAgent, "all") {
		return ""
	}
	normalized := NormalizeAgent(rawAgent)
	if normalized == "" || normalized == "all" {
		return ""
	}
	return normalized
}

func encodeResponseCacheEntry(data any, fetchedAt time.Time) (factsCacheEntry, error) {
	rawJSON, err := json.Marshal(data)
	if err != nil {
		return factsCacheEntry{}, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	var gzipJSON []byte
	if _, err := gz.Write(rawJSON); err == nil && gz.Close() == nil {
		gzipJSON = buf.Bytes()
	}
	return factsCacheEntry{
		rawJSON:   rawJSON,
		gzipJSON:  gzipJSON,
		fetchedAt: fetchedAt,
	}, nil
}

func writeCachedFactsResponse(w http.ResponseWriter, r *http.Request, entry factsCacheEntry) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Vary", "Accept-Encoding")
	body := entry.rawJSON
	if len(entry.gzipJSON) > 0 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		body = entry.gzipJSON
	}
	w.WriteHeader(http.StatusOK)
	httpkit.WriteResponse(w, r, "console", body)
}

func factsHandler(client *http.Client, brainBaseURL string) http.HandlerFunc {
	return factsHandlerWithCache(client, brainBaseURL, factsCache)
}

func factsHandlerWithCache(client *http.Client, brainBaseURL string, cache *factsResponseCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		query := r.URL.Query()
		targetURL, limit, offset, err := BuildFactsUpstreamURL(brainBaseURL, query)
		if err != nil {
			http.Error(w, `{"error":"Invalid upstream URL configuration"}`, http.StatusInternalServerError)
			return
		}

		normalizedAgent := normalizeFactsAgentFilter(query.Get("agent"))
		key := factsCacheKey{
			targetURL:       targetURL,
			normalizedAgent: normalizedAgent,
		}
		fetchFacts := func(ctx context.Context) (FactsAPIResponse, int, error) {
			var data FactsAPIResponse
			statusCode, _, fetchErr := fetchUpstreamJSON(ctx, client, targetURL, &data)
			if fetchErr != nil {
				return FactsAPIResponse{}, statusCode, fetchErr
			}
			if data.Facts == nil {
				data.Facts = []FactItem{}
			}
			if normalizedAgent != "" {
				data.Facts = FilterFactsByAgent(data.Facts, normalizedAgent)
			}
			return data, http.StatusOK, nil
		}
		if entry, ok, stale := cache.get(key); ok {
			if stale {
				refreshCachedResponse(r.Context(), cache, key, "brain", fetchFacts)
			}
			writeCachedFactsResponse(w, r, entry)
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

		data, statusCode, fetchErr := fetchFacts(r.Context())
		if fetchErr != nil {
			writeUpstreamGETError(
				w, r, "brain", "Brain service unreachable. Retrying...", targetURL, statusCode, fetchErr,
				func(status, errMsg string) FactsAPIResponse {
					return FactsAPIResponse{
						Facts:  []FactItem{},
						Total:  0,
						Limit:  limit,
						Offset: offset,
						Status: status,
						Error:  errMsg,
					}
				},
			)
			return
		}

		entry, err := encodeResponseCacheEntry(data, cache.now())
		if err != nil {
			slog.ErrorContext(r.Context(), "[Console:HTTP] failed to marshal facts JSON response", "error", err)
			http.Error(w, `{"error":"Internal error"}`, http.StatusInternalServerError)
			return
		}
		cache.set(key, entry)
		writeCachedFactsResponse(w, r, entry)
	}
}

func normalizeEntityGraphResponse(d *EntityGraphAPIResponse) {
	if d.Entities == nil {
		d.Entities = []EntityGraphNodeDTO{}
	}
	for i := range d.Entities {
		if d.Entities[i].Aliases == nil {
			d.Entities[i].Aliases = []string{}
		}
		if d.Entities[i].Facts == nil {
			d.Entities[i].Facts = []EntityGraphFactDTO{}
		}
	}
	if d.Edges == nil {
		d.Edges = []EntityGraphEdgeDTO{}
	}
	if d.Status == "" {
		d.Status = "ok"
	}
}

func entityGraphHandler(client *http.Client, memoryURL string) http.HandlerFunc {
	return entityGraphHandlerWithCache(client, memoryURL, entityGraphCache)
}

func entityGraphHandlerWithCache(client *http.Client, memoryURL string, cache *factsResponseCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		targetURL, err := BuildEntityGraphUpstreamURL(memoryURL)
		if err != nil {
			http.Error(w, `{"error":"Invalid upstream URL configuration"}`, http.StatusInternalServerError)
			return
		}

		key := factsCacheKey{targetURL: targetURL}
		fetchGraph := func(ctx context.Context) (EntityGraphAPIResponse, int, error) {
			var data EntityGraphAPIResponse
			statusCode, _, fetchErr := fetchUpstreamJSON(ctx, client, targetURL, &data)
			if fetchErr != nil {
				return EntityGraphAPIResponse{}, statusCode, fetchErr
			}
			normalizeEntityGraphResponse(&data)
			return data, http.StatusOK, nil
		}
		if entry, ok, stale := cache.get(key); ok {
			if stale {
				refreshCachedResponse(r.Context(), cache, key, "coven", fetchGraph)
			}
			writeCachedFactsResponse(w, r, entry)
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

		data, statusCode, fetchErr := fetchGraph(r.Context())
		if fetchErr != nil {
			writeUpstreamGETError(
				w, r, "coven", "Coven service unreachable. Retrying...", targetURL, statusCode, fetchErr,
				func(status, errMsg string) EntityGraphAPIResponse {
					resp := EntityGraphAPIResponse{
						Entities: []EntityGraphNodeDTO{},
						Edges:    []EntityGraphEdgeDTO{},
						Status:   status,
					}
					if status != statusDegraded {
						resp.Error = errMsg
					}
					return resp
				},
			)
			return
		}

		entry, err := encodeResponseCacheEntry(data, cache.now())
		if err != nil {
			slog.ErrorContext(r.Context(), "[Console:HTTP] failed to marshal entity graph JSON response", "error", err)
			http.Error(w, `{"error":"Internal error"}`, http.StatusInternalServerError)
			return
		}
		cache.set(key, entry)
		writeCachedFactsResponse(w, r, entry)
	}
}

func schedulesHandler(client *http.Client, haroBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		targetURL, err := BuildSchedulesUpstreamURL(haroBaseURL, r.URL.Query())
		serveUpstreamGET(
			w, r, client, "brain", "Brain service unreachable. Retrying...", targetURL, err,
			func(status, errMsg string) SchedulesAPIResponse {
				return SchedulesAPIResponse{
					Status: status,
					Error:  errMsg,
					Summary: ScheduleSummaryMetrics{
						TotalActive:    0,
						CronCount:      0,
						OneShotCount:   0,
						TotalRuns24h:   0,
						SuccessRate24h: 100.0,
					},
					Crons:    []CronSchedule{},
					OneShots: []OneShotSchedule{},
				}
			},
			func(d *SchedulesAPIResponse) {
				if d.Crons == nil {
					d.Crons = []CronSchedule{}
				}
				if d.OneShots == nil {
					d.OneShots = []OneShotSchedule{}
				}
				if agent := r.URL.Query().Get("agent"); agent != "" && !strings.EqualFold(agent, "all") {
					d.Crons = FilterCronsByAgent(d.Crons, agent)
					d.OneShots = FilterOneShotsByAgent(d.OneShots, agent)
					d.Summary.CronCount = len(d.Crons)
					d.Summary.OneShotCount = len(d.OneShots)
					d.Summary.TotalActive = d.Summary.CronCount + d.Summary.OneShotCount
				}
			},
		)
	}
}

func scheduleRunsHandler(client *http.Client, haroBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		targetURL, limit, offset, err := BuildScheduleRunsUpstreamURL(haroBaseURL, r.URL.Query())
		serveUpstreamGET(
			w, r, client, "brain", "Brain service unreachable. Retrying...", targetURL, err,
			func(status, errMsg string) ScheduleRunsAPIResponse {
				return ScheduleRunsAPIResponse{
					Status: status,
					Error:  errMsg,
					Total:  0,
					Limit:  limit,
					Offset: offset,
					Runs:   []ScheduleRun{},
				}
			},
			func(d *ScheduleRunsAPIResponse) {
				if d.Runs == nil {
					d.Runs = []ScheduleRun{}
				}
				if agent := r.URL.Query().Get("agent"); agent != "" && !strings.EqualFold(agent, "all") {
					d.Runs = FilterScheduleRunsByAgent(d.Runs, agent)
				}
			},
		)
	}
}

func ensureChunksDependsOn(chunks []VanadisChunkDTO) {
	for i := range chunks {
		if chunks[i].DependsOn == nil {
			chunks[i].DependsOn = []string{}
		}
	}
}

func normalizeBuildDetailChunks(data *BuildDetailAPIResponse) {
	if data.Chunks == nil {
		data.Chunks = []VanadisChunkDTO{}
	}
	ensureChunksDependsOn(data.Chunks)
	if data.Build != nil {
		ensureChunksDependsOn(data.Build.Chunks)
	}
	if data.Entry != nil {
		ensureChunksDependsOn(data.Entry.Chunks)
	}
}

func buildsHandler(client *http.Client, vanadisBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		targetURL, _, err := BuildVanadisBuildsUpstreamURL(vanadisBaseURL, r.URL.Query())
		serveUpstreamGET(
			w, r, client, "vanadis", "Vanadis service unreachable. Retrying...", targetURL, err,
			func(status, errMsg string) BuildsAPIResponse {
				return BuildsAPIResponse{
					Status: status,
					Error:  errMsg,
					Total:  0,
					Builds: []VanadisBuildDTO{},
				}
			},
			func(d *BuildsAPIResponse) {
				if d.Builds == nil {
					d.Builds = []VanadisBuildDTO{}
				}
				for i := range d.Builds {
					d.Builds[i].SharedContext = ""
					for j := range d.Builds[i].Chunks {
						d.Builds[i].Chunks[j].Instructions = ""
						d.Builds[i].Chunks[j].TargetFiles = nil
						d.Builds[i].Chunks[j].TargetSymbols = nil
						d.Builds[i].Chunks[j].AcceptanceCriteria = nil
					}
					ensureChunksDependsOn(d.Builds[i].Chunks)
				}
				if agent := r.URL.Query().Get("agent"); agent != "" && !strings.EqualFold(agent, "all") {
					d.Builds = FilterBuildsByAgent(d.Builds, agent)
				}
			},
		)
	}
}

func handleBuildDetailFetchError(w http.ResponseWriter, r *http.Request, targetURL string, statusCode int, upstreamErrMsg string, fetchErr error) {
	if statusCode == 0 {
		log.Printf("[Console] Upstream vanadis detail request failed (%s): %v", targetURL, fetchErr)
		writeJSON(w, r, http.StatusServiceUnavailable, BuildDetailAPIResponse{
			Status: statusDegraded,
			Error:  "Vanadis service unreachable. Retrying...",
			Chunks: []VanadisChunkDTO{},
		})
		return
	}
	if statusCode != http.StatusOK {
		log.Printf("[Console] Upstream vanadis detail returned status %d", statusCode)
		errMsg := "Upstream vanadis error occurred"
		if statusCode == http.StatusNotFound {
			errMsg = "Build not found"
		}
		if upstreamErrMsg != "" {
			errMsg = upstreamErrMsg
		}
		writeJSON(w, r, statusCode, BuildDetailAPIResponse{
			Status: statusError,
			Error:  errMsg,
			Chunks: []VanadisChunkDTO{},
		})
		return
	}
	writeJSON(w, r, http.StatusBadGateway, BuildDetailAPIResponse{
		Status: statusError,
		Error:  "Failed to decode upstream vanadis response",
		Chunks: []VanadisChunkDTO{},
	})
}

func buildDetailHandler(client *http.Client, vanadisBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		targetURL, _, err := BuildVanadisBuildDetailUpstreamURL(vanadisBaseURL, r.URL.Path)
		if err != nil {
			cleanBase := strings.TrimRight(strings.TrimSpace(vanadisBaseURL), "/")
			if cleanBase == "" || strings.ContainsAny(cleanBase, "\x7f\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\r\n") {
				http.Error(w, `{"error":"Invalid upstream URL configuration"}`, http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			writeJSON(w, r, http.StatusBadRequest, BuildDetailAPIResponse{
				Status: statusError,
				Error:  err.Error(),
				Chunks: []VanadisChunkDTO{},
			})
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

		var data BuildDetailAPIResponse
		statusCode, upstreamErrMsg, fetchErr := fetchUpstreamJSON(r.Context(), client, targetURL, &data)
		if fetchErr != nil {
			handleBuildDetailFetchError(w, r, targetURL, statusCode, upstreamErrMsg, fetchErr)
			return
		}

		if data.Status == "" {
			data.Status = "ok"
		}
		normalizeBuildDetailChunks(&data)

		writeJSON(w, r, http.StatusOK, data)
	}
}

const (
	docketUnreachableMsg   = "Docket service unreachable. Retrying..."
	docketNotConfiguredMsg = "docket not configured"
)

// Singleton tuned HTTP client for upstream docket-mcp communication.
var docketHTTPClient = tracing.Client(&http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          20,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second,
	},
})

// rejectDocketRequest answers 405 for non-GET methods and 503 degraded when docket_url is
// unset, reporting whether the request was already answered.
func rejectDocketRequest[T any](w http.ResponseWriter, r *http.Request, docketBaseURL string, makeErrPayload func(status, errMsg string) T) bool {
	if r.Method != http.MethodGet {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
		return true
	}
	if strings.TrimSpace(docketBaseURL) == "" {
		writeJSON(w, r, http.StatusServiceUnavailable, makeErrPayload("degraded", docketNotConfiguredMsg))
		return true
	}
	return false
}

func docketTasksErrPayload(status, errMsg string) DocketTasksAPIResponse {
	return DocketTasksAPIResponse{Status: status, Tasks: []DocketTaskSummaryDTO{}, Error: errMsg}
}

func docketSearchErrPayload(status, errMsg string) DocketSearchAPIResponse {
	return DocketSearchAPIResponse{Status: status, Results: []DocketScoredTaskDTO{}, Error: errMsg}
}

func docketTasksHandler(docketBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectDocketRequest(w, r, docketBaseURL, docketTasksErrPayload) {
			return
		}
		targetURL, err := BuildDocketTasksUpstreamURL(docketBaseURL, r.URL.Query())
		serveUpstreamGET(
			w, r, docketHTTPClient, "docket", docketUnreachableMsg, targetURL, err,
			docketTasksErrPayload,
			func(d *DocketTasksAPIResponse) {
				d.Status = "ok"
				if d.Tasks == nil {
					d.Tasks = []DocketTaskSummaryDTO{}
				}
			},
		)
	}
}

func docketSearchHandler(docketBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectDocketRequest(w, r, docketBaseURL, docketSearchErrPayload) {
			return
		}
		targetURL, err := BuildDocketSearchUpstreamURL(docketBaseURL, r.URL.Query())
		if errors.Is(err, errInvalidDocketRequest) {
			writeJSON(w, r, http.StatusBadRequest, docketSearchErrPayload("error", err.Error()))
			return
		}
		serveUpstreamGET(
			w, r, docketHTTPClient, "docket", docketUnreachableMsg, targetURL, err,
			docketSearchErrPayload,
			func(d *DocketSearchAPIResponse) {
				d.Status = "ok"
				if d.Results == nil {
					d.Results = []DocketScoredTaskDTO{}
				}
			},
		)
	}
}

func docketTaskDetailErrPayload(status, errMsg string) DocketTaskDetailAPIResponse {
	return DocketTaskDetailAPIResponse{Status: status, Error: errMsg}
}

func handleDocketTaskDetailFetchError(w http.ResponseWriter, r *http.Request, targetURL string, statusCode int, upstreamErrMsg string, fetchErr error) {
	if statusCode == 0 {
		log.Printf("[Console] Upstream docket detail request failed (%s): %v", targetURL, fetchErr)
		writeJSON(w, r, http.StatusServiceUnavailable, docketTaskDetailErrPayload("degraded", docketUnreachableMsg))
		return
	}
	if statusCode != http.StatusOK {
		log.Printf("[Console] Upstream docket detail returned status %d", statusCode)
		errMsg := "Upstream docket error occurred"
		if statusCode == http.StatusNotFound {
			errMsg = "Task not found"
		}
		if upstreamErrMsg != "" {
			errMsg = upstreamErrMsg
		}
		writeJSON(w, r, statusCode, docketTaskDetailErrPayload("error", errMsg))
		return
	}
	writeJSON(w, r, http.StatusBadGateway, docketTaskDetailErrPayload("error", "Failed to decode upstream docket response"))
}

func docketTaskDetailHandler(docketBaseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectDocketRequest(w, r, docketBaseURL, docketTaskDetailErrPayload) {
			return
		}

		targetURL, _, err := BuildDocketTaskDetailUpstreamURL(docketBaseURL, r.URL.Path)
		if errors.Is(err, errInvalidDocketRequest) {
			writeJSON(w, r, http.StatusBadRequest, docketTaskDetailErrPayload("error", err.Error()))
			return
		}
		if err != nil {
			http.Error(w, `{"error":"Invalid upstream URL configuration"}`, http.StatusInternalServerError)
			return
		}

		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

		var task DocketTaskDTO
		statusCode, upstreamErrMsg, fetchErr := fetchUpstreamJSON(r.Context(), docketHTTPClient, targetURL, &task)
		if fetchErr != nil {
			handleDocketTaskDetailFetchError(w, r, targetURL, statusCode, upstreamErrMsg, fetchErr)
			return
		}

		writeJSON(w, r, http.StatusOK, DocketTaskDetailAPIResponse{Status: "ok", Task: &task})
	}
}
