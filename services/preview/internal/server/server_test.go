package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/preview/internal/config"
	"github.com/azylman/aerial/services/preview/internal/model"
)

type fakeStore struct {
	mu         sync.Mutex
	metas      map[string]model.PreviewMeta
	picks      map[string][]model.PickEvent
	siteDir    string
	publishErr error
	listErr    error
	metaErr    error
	lastTitle  string
	lastTTL    time.Duration
}

func newFakeStore(t *testing.T) *fakeStore {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>hello mockup</h1>"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('ok')"), 0o644))
	return &fakeStore{
		metas:   make(map[string]model.PreviewMeta),
		picks:   make(map[string][]model.PickEvent),
		siteDir: dir,
	}
}

func (f *fakeStore) seed(slug, title string, created, expires time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metas[slug] = model.PreviewMeta{
		Slug:          slug,
		Title:         title,
		ActiveVersion: "v1",
		CreatedAt:     created,
		ExpiresAt:     expires,
		FilesCount:    2,
		BytesTotal:    42,
	}
}

func (f *fakeStore) PublishTar(_ context.Context, slug, title string, ttl time.Duration, r io.Reader) (model.PreviewMeta, error) {
	if _, err := io.ReadAll(r); err != nil {
		return model.PreviewMeta{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastTitle = title
	f.lastTTL = ttl
	if f.publishErr != nil {
		return model.PreviewMeta{}, f.publishErr
	}
	if title == "" {
		title = slug
	}
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	m := model.PreviewMeta{Slug: slug, Title: title, ActiveVersion: "v2", CreatedAt: now, ExpiresAt: now.Add(ttl)}
	f.metas[slug] = m
	return m, nil
}

func (f *fakeStore) GetMeta(slug string) (model.PreviewMeta, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return model.PreviewMeta{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.metaErr != nil {
		return model.PreviewMeta{}, f.metaErr
	}
	m, ok := f.metas[slug]
	if !ok {
		return model.PreviewMeta{}, model.ErrNotFound
	}
	return m, nil
}

func (f *fakeStore) List() ([]model.PreviewMeta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	if len(f.metas) == 0 {
		return nil, nil
	}
	out := make([]model.PreviewMeta, 0, len(f.metas))
	for _, m := range f.metas {
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeStore) OpenSiteRoot(slug string) (*os.Root, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.metas[slug]; !ok {
		return nil, model.ErrNotFound
	}
	return os.OpenRoot(f.siteDir)
}

func (f *fakeStore) RecordPick(slug string, ev model.PickEvent) (model.PickEvent, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return model.PickEvent{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.metas[slug]; !ok {
		return model.PickEvent{}, model.ErrNotFound
	}
	ev.PickedAt = time.Date(2026, 12, 27, 12, 5, 0, 0, time.UTC)
	f.picks[slug] = append(f.picks[slug], ev)
	return ev, nil
}

func (f *fakeStore) ListPicks(slug string) ([]model.PickEvent, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.metas[slug]; !ok {
		return nil, model.ErrNotFound
	}
	return f.picks[slug], nil
}

func (f *fakeStore) Delete(slug string) error {
	if err := model.ValidateSlug(slug); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.metas[slug]; !ok {
		return model.ErrNotFound
	}
	delete(f.metas, slug)
	return nil
}

func testConfig() config.Config {
	return config.Config{
		Port:              4033,
		DataDir:           "/tmp/preview",
		DefaultTTL:        72 * time.Hour,
		MaxBundleBytes:    1024,
		MaxExtractedBytes: 2048,
		MaxFiles:          50,
		MaxPreviews:       10,
		SweepInterval:     time.Minute,
	}
}

func TestNewServer_Validation(t *testing.T) {
	t.Parallel()

	_, err := NewServer(nil, testConfig(), nil, nil)
	assert.ErrorContains(t, err, "store must not be nil")

	cfg := testConfig()
	cfg.MaxBundleBytes = 0
	_, err = NewServer(newFakeStore(t), cfg, nil, nil)
	assert.ErrorContains(t, err, "max_bundle_bytes")

	srv, err := NewServer(newFakeStore(t), testConfig(), nil, nil)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/default-broker", strings.NewReader("tar")))
	assert.Equal(t, http.StatusCreated, rec.Code)
}

func TestBroker_PubSubAndUnsubscribe(t *testing.T) {
	t.Parallel()

	b := NewBroker()
	ch1, unsub1 := b.Subscribe("demo")
	ch2, unsub2 := b.Subscribe("demo")
	other, unsubOther := b.Subscribe("other")
	defer unsub2()
	defer unsubOther()

	b.Publish("demo", "reload")
	assert.Equal(t, "reload", <-ch1)
	assert.Equal(t, "reload", <-ch2)
	select {
	case msg := <-other:
		assert.Failf(t, "unexpected event", "got %q", msg)
	default:
	}

	// Overflow should drop rather than block.
	for range subscriberBufSize + 2 {
		b.Publish("demo", "reload")
	}

	unsub1()
	unsub1() // idempotent
	drained := 0
	for range ch1 {
		drained++
	}
	assert.Positive(t, drained)

	b.Close()
	b.Close() // idempotent
	<-b.Done()
}

func TestServer_RedirectsAndHealth(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	srv, err := NewServer(st, testConfig(), nil, nil)
	require.NoError(t, err)

	tests := []struct {
		name     string
		path     string
		wantCode int
		wantLoc  string
	}{
		{name: "healthz", path: "/healthz", wantCode: http.StatusOK},
		{name: "preview root redirect", path: "/preview", wantCode: http.StatusMovedPermanently, wantLoc: "/preview/"},
		{name: "slug redirect", path: "/preview/demo", wantCode: http.StatusMovedPermanently, wantLoc: "/preview/demo/"},
		{name: "invalid slug redirect", path: "/preview/BAD_SLUG", wantCode: http.StatusBadRequest},
		{name: "app redirect", path: "/preview/demo/app", wantCode: http.StatusMovedPermanently, wantLoc: "/preview/demo/app/"},
		{name: "invalid app redirect", path: "/preview/BAD_SLUG/app", wantCode: http.StatusBadRequest},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, tc.path, http.NoBody)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantCode, rec.Code)
			if tc.wantLoc != "" {
				assert.Equal(t, tc.wantLoc, rec.Header().Get("Location"))
			}
		})
	}
}

func TestServer_Index(t *testing.T) {
	t.Parallel()

	uiDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "index.html"), []byte(`<!doctype html><html lang="en"><head><title>Aerial Preview</title></head><body><div id="root"></div></body></html>`), 0o644))

	st := newFakeStore(t)
	cfg := testConfig()
	cfg.UIDir = uiDir
	srv, err := NewServer(st, cfg, nil, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/preview/", http.NoBody)
	req.AddCookie(&http.Cookie{Name: "aerial-theme", Value: "light"})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	assert.Equal(t, uiCSP, rec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Contains(t, rec.Body.String(), `<html lang="en" data-theme="light">`)
	assert.Contains(t, rec.Body.String(), `<div id="root"></div>`)

	// Missing UI dist returns 503 instead of legacy HTML templates.
	missingCfg := testConfig()
	srvMissing, err := NewServer(st, missingCfg, nil, nil)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	srvMissing.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/", http.NoBody))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestServer_ShellAndSandbox(t *testing.T) {
	t.Parallel()

	uiDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "index.html"), []byte(`<!doctype html><html lang="en"><head><title>Aerial Preview</title></head><body><div id="root"></div></body></html>`), 0o644))

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	st.seed("demo", "My <Demo>", now, now.Add(2*time.Hour))

	cfg := testConfig()
	cfg.UIDir = uiDir
	srv, err := NewServer(st, cfg, nil, nil)
	require.NoError(t, err)
	srv.now = func() time.Time { return now }

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/demo/", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, uiCSP, rec.Header().Get("Content-Security-Policy"))
	assert.Contains(t, rec.Body.String(), `<div id="root"></div>`)

	// Not found shell.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/missing/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Invalid cookie falls back to empty theme attribute.
	req := httptest.NewRequest(http.MethodGet, "/preview/demo/", http.NoBody)
	req.AddCookie(&http.Cookie{Name: "aerial-theme", Value: "neon"})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `<html lang="en" data-theme=`)

	// Missing UI dist returns 503 after validating slug metadata.
	missingCfg := testConfig()
	srvMissing, err := NewServer(st, missingCfg, nil, nil)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	srvMissing.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/demo/", http.NoBody))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestServer_AppStaticAndSPAFallback(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	st.seed("demo", "Demo", now, now.Add(time.Hour))

	srv, err := NewServer(st, testConfig(), nil, nil)
	require.NoError(t, err)

	tests := []struct {
		name     string
		path     string
		wantCode int
		wantBody string
	}{
		{name: "root index", path: "/preview/demo/app/", wantCode: http.StatusOK, wantBody: "<h1>hello mockup</h1>"},
		{name: "existing js asset", path: "/preview/demo/app/assets/app.js", wantCode: http.StatusOK, wantBody: "console.log('ok')"},
		{name: "dir without index falls back to root index", path: "/preview/demo/app/assets/", wantCode: http.StatusOK, wantBody: "<h1>hello mockup</h1>"},
		{name: "extensionless dir name falls back to root index", path: "/preview/demo/app/assets", wantCode: http.StatusOK, wantBody: "<h1>hello mockup</h1>"},
		{name: "spa fallback extensionless", path: "/preview/demo/app/settings/profile", wantCode: http.StatusOK, wantBody: "<h1>hello mockup</h1>"},
		{name: "missing js asset 404", path: "/preview/demo/app/assets/missing.js", wantCode: http.StatusNotFound},
		{name: "missing preview 404", path: "/preview/missing/app/", wantCode: http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, http.NoBody))
			assert.Equal(t, tc.wantCode, rec.Code)
			assert.Equal(t, sandboxCSP, rec.Header().Get("Content-Security-Policy"))
			assert.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			if tc.wantBody != "" {
				assert.Contains(t, rec.Body.String(), tc.wantBody)
			}
		})
	}

	// SPA fallback and root directory without index.html return 404 (no directory listing).
	noIdxStore := newFakeStore(t)
	noIdxStore.siteDir = t.TempDir()
	noIdxStore.seed("empty", "Empty", now, now.Add(time.Hour))
	srvNoIdx, err := NewServer(noIdxStore, testConfig(), nil, nil)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	srvNoIdx.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/empty/app/route", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec = httptest.NewRecorder()
	srvNoIdx.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/empty/app/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestServer_Pick(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	st.seed("demo", "Demo", now, now.Add(time.Hour))

	srv, err := NewServer(st, testConfig(), nil, nil)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/preview/demo/pick", strings.NewReader(`{"option_id":"opt-a","label":"Option A","note":"looks clean"}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	srv.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"option_id":"opt-a"`)

	// Form-style text/plain POST with JSON-shaped body is rejected and records nothing.
	forgedRec := httptest.NewRecorder()
	forgedReq := httptest.NewRequest(http.MethodPost, "/preview/demo/pick", strings.NewReader(`{"option_id":"forged"}`))
	forgedReq.Header.Set("Content-Type", "text/plain")
	srv.ServeHTTP(forgedRec, forgedReq)
	assert.Equal(t, http.StatusUnsupportedMediaType, forgedRec.Code)
	picks, err := st.ListPicks("demo")
	require.NoError(t, err)
	assert.Len(t, picks, 1)

	tests := []struct {
		name     string
		slug     string
		body     string
		wantCode int
	}{
		{name: "invalid slug", slug: "BAD", body: `{"option_id":"a"}`, wantCode: http.StatusBadRequest},
		{name: "unknown field", slug: "demo", body: `{"option_id":"a","extra":1}`, wantCode: http.StatusBadRequest},
		{name: "trailing json", slug: "demo", body: `{"option_id":"a"}{}`, wantCode: http.StatusBadRequest},
		{name: "empty option_id", slug: "demo", body: `{"option_id":"   "}`, wantCode: http.StatusBadRequest},
		{name: "body too large", slug: "demo", body: `{"option_id":"a","note":"` + strings.Repeat("x", maxPickBodyBytes) + `"}`, wantCode: http.StatusRequestEntityTooLarge},
		{name: "missing preview", slug: "missing", body: `{"option_id":"a"}`, wantCode: http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			subRec := httptest.NewRecorder()
			subReq := httptest.NewRequest(http.MethodPost, "/preview/"+tc.slug+"/pick", strings.NewReader(tc.body))
			subReq.Header.Set("Content-Type", "application/json")
			srv.ServeHTTP(subRec, subReq)
			assert.Equal(t, tc.wantCode, subRec.Code)
		})
	}
}

func TestServer_EventsStreamReloadAndKeepalive(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	st.seed("demo", "Demo", now, now.Add(time.Hour))

	broker := NewBroker()
	srv, err := NewServer(st, testConfig(), broker, nil)
	require.NoError(t, err)
	srv.keepaliveInterval = 15 * time.Millisecond

	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Missing slug returns 404 before streaming.
	client := ts.Client()
	resp404, err := client.Get(ts.URL + "/preview/missing/events")
	require.NoError(t, err)
	_ = resp404.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp404.StatusCode)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/preview/demo/events", http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))

	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, ": keepalive\n", line)

	broker.Publish("demo", "reload")
	var gotReload bool
	for range 10 {
		l, rErr := reader.ReadString('\n')
		require.NoError(t, rErr)
		if l == "event: reload\n" {
			gotReload = true
			break
		}
	}
	assert.True(t, gotReload)
	broker.Close()

	// Requests arriving after broker.Close fail fast with 503.
	resp503, err := client.Get(ts.URL + "/preview/demo/events")
	require.NoError(t, err)
	_ = resp503.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp503.StatusCode)
	cancel()
}

func TestServer_InternalAPI(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	broker := NewBroker()
	ch, unsub := broker.Subscribe("demo")
	defer unsub()

	srv, err := NewServer(st, testConfig(), broker, nil)
	require.NoError(t, err)

	// Empty list returns [].
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/previews", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[]`, rec.Body.String())

	// Publish succeeds, broadcasts reload, returns 201.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/previews/demo?title=Demo+Title&ttl=2h", bytes.NewReader([]byte("tarbytes")))
	srv.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), `"slug":"demo"`)
	assert.Contains(t, rec.Body.String(), `"url":"/preview/demo/"`)
	assert.Equal(t, "Demo Title", st.lastTitle)
	assert.Equal(t, 2*time.Hour, st.lastTTL)
	assert.Equal(t, "reload", <-ch)

	// List returns published item.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/previews", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"slug":"demo"`)

	// ListPicks empty returns [].
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/previews/demo/picks", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[]`, rec.Body.String())

	// Record and list pick.
	rec = httptest.NewRecorder()
	pickReq := httptest.NewRequest(http.MethodPost, "/preview/demo/pick", strings.NewReader(`{"option_id":"one"}`))
	pickReq.Header.Set("Content-Type", "application/json")
	srv.ServeHTTP(rec, pickReq)
	require.Equal(t, http.StatusOK, rec.Code)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/previews/demo/picks", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"option_id":"one"`)

	// Delete succeeds, second delete 404.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/previews/demo", http.NoBody))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/previews/demo", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// List error.
	st.listErr = errors.New("boom")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/previews", http.NoBody))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	st.listErr = nil

	// Publish validation errors.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/BAD", http.NoBody))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/demo?ttl=notaduration", http.NoBody))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/demo?ttl=-5m", http.NoBody))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Body exceeding MaxBundleBytes returns 413.
	rec = httptest.NewRecorder()
	oversized := bytes.Repeat([]byte("z"), int(testConfig().MaxBundleBytes)+1)
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/demo", bytes.NewReader(oversized)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)

	// ListPicks error.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/previews/missing/picks", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestServer_StoreErrorMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		wantCode int
	}{
		{name: "invalid slug", err: model.ErrInvalidSlug, wantCode: http.StatusBadRequest},
		{name: "invalid archive", err: model.ErrInvalidArchive, wantCode: http.StatusBadRequest},
		{name: "not found", err: model.ErrNotFound, wantCode: http.StatusNotFound},
		{name: "expired", err: model.ErrExpired, wantCode: http.StatusGone},
		{name: "bundle too large", err: model.ErrBundleTooLarge, wantCode: http.StatusRequestEntityTooLarge},
		{name: "pick too large", err: model.ErrPickTooLarge, wantCode: http.StatusRequestEntityTooLarge},
		{name: "unexpected", err: errors.New("boom"), wantCode: http.StatusInternalServerError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := newFakeStore(t)
			st.publishErr = tc.err
			srv, err := NewServer(st, testConfig(), nil, nil)
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/demo", strings.NewReader("x")))
			assert.Equal(t, tc.wantCode, rec.Code)
		})
	}
}

func TestServer_StorybookRoutes(t *testing.T) {
	t.Parallel()

	sbDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "index.html"), []byte("<!doctype html><title>Storybook</title>"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(sbDir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "assets", "bundle.js"), []byte("export const ok = true;"), 0o644))

	cfg := testConfig()
	cfg.StorybookDir = sbDir
	srv, err := NewServer(newFakeStore(t), cfg, nil, nil)
	require.NoError(t, err)

	// Redirect without trailing slash.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook", http.NoBody))
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/preview/storybook/", rec.Header().Get("Location"))

	// UI previews API advertises Storybook availability.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"has_storybook":true,"items":[]}`, rec.Body.String())

	// Storybook index.html served with Storybook CSP, no-cache, content ETag, and no Last-Modified.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<title>Storybook</title>")
	assert.Equal(t, storybookCSP, rec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	assert.Empty(t, rec.Header().Get("Last-Modified"))
	initialETag := rec.Header().Get("ETag")
	require.NotEmpty(t, initialETag)

	// Matching If-None-Match returns 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, "/preview/storybook/", http.NoBody)
	req304.Header.Set("If-None-Match", initialETag)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req304)
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Equal(t, initialETag, rec.Header().Get("ETag"))
	assert.Empty(t, rec.Body.Bytes())

	// Rewriting the file with the same fixed Bazel epoch mtime produces a new ETag
	// and never returns a stale 304 for either If-None-Match or If-Modified-Since.
	bazelEpoch := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	indexPath := filepath.Join(sbDir, "index.html")
	require.NoError(t, os.WriteFile(indexPath, []byte("<!doctype html><title>Storybook v2</title>"), 0o644))
	require.NoError(t, os.Chtimes(indexPath, bazelEpoch, bazelEpoch))

	reqStale := httptest.NewRequest(http.MethodGet, "/preview/storybook/", http.NoBody)
	reqStale.Header.Set("If-None-Match", initialETag)
	reqStale.Header.Set("If-Modified-Since", bazelEpoch.Format(http.TimeFormat))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, reqStale)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<title>Storybook v2</title>")
	updatedETag := rec.Header().Get("ETag")
	assert.NotEmpty(t, updatedETag)
	assert.NotEqual(t, initialETag, updatedETag)

	// Stale If-Modified-Since alone (e.g. first reload after upgrade) also returns 200.
	reqIMS := httptest.NewRequest(http.MethodGet, "/preview/storybook/", http.NoBody)
	reqIMS.Header.Set("If-Modified-Since", bazelEpoch.Format(http.TimeFormat))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, reqIMS)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<title>Storybook v2</title>")

	// Subdirectory without trailing slash redirects; with trailing slash serves its index.html.
	require.NoError(t, os.MkdirAll(filepath.Join(sbDir, "console", "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "console", "index.html"), []byte("<!doctype html><title>Console</title>"), 0o644))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/console", http.NoBody))
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/preview/storybook/console/", rec.Header().Get("Location"))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/console?path=/story/x", http.NoBody))
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/preview/storybook/console/?path=/story/x", rec.Header().Get("Location"))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/console/", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<title>Console</title>")

	// Hashed assets get immutable cache header and content ETag on both 200 and 304.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/assets/bundle.js", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "export const ok = true;")
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))
	assetETag := rec.Header().Get("ETag")
	require.NotEmpty(t, assetETag)

	reqAsset304 := httptest.NewRequest(http.MethodGet, "/preview/storybook/assets/bundle.js", http.NoBody)
	reqAsset304.Header.Set("If-None-Match", assetETag)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, reqAsset304)
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))
	assert.Equal(t, assetETag, rec.Header().Get("ETag"))
	assert.Empty(t, rec.Body.Bytes())

	// Composed app Storybooks: index.json no-cache, nested assets immutable.
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "console", "index.json"), []byte("{}"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "console", "assets", "app.js"), []byte("x"), 0o644))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/console/index.json", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/console/assets/app.js", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	// A real build also has a root index.json; top-level probes must still 404.
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "index.json"), []byte("{}"), 0o644))

	// Composed refs answer legacy manager probes; top-level and unknown refs still 404.
	for _, probe := range []string{"stories.json", "metadata.json"} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/console/"+probe, http.NoBody))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
		assert.JSONEq(t, "{}", rec.Body.String())
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/"+probe, http.NoBody))
		assert.Equal(t, http.StatusNotFound, rec.Code)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/ghost/"+probe, http.NoBody))
		assert.Equal(t, http.StatusNotFound, rec.Code)
	}

	// Directory without index.html returns 404.
	require.NoError(t, os.MkdirAll(filepath.Join(sbDir, "empty"), 0o755))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/empty/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Missing asset returns 404.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/nope.js", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/assets/nope.js", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, rec.Header().Get("Cache-Control"))

	// Directory redirect under /assets/ does not set immutable Cache-Control.
	require.NoError(t, os.MkdirAll(filepath.Join(sbDir, "assets", "sub"), 0o755))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/assets/sub?v=1", http.NoBody))
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Empty(t, rec.Header().Get("Cache-Control"))

	// Publishing to the reserved storybook slug is rejected.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/previews/storybook", strings.NewReader("x")))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

type errReadSeeker struct {
	readErr error
	seekErr error
}

func (e errReadSeeker) Read([]byte) (int, error) {
	if e.readErr != nil {
		return 0, e.readErr
	}
	return 0, io.EOF
}

func (e errReadSeeker) Seek(int64, int) (int64, error) {
	if e.seekErr != nil {
		return 0, e.seekErr
	}
	return 0, nil
}

func TestContentETag_Errors(t *testing.T) {
	t.Parallel()

	_, err := contentETag(errReadSeeker{readErr: errors.New("boom")})
	require.ErrorContains(t, err, "hash storybook asset")

	_, err = contentETag(errReadSeeker{seekErr: errors.New("rewind fail")})
	require.ErrorContains(t, err, "rewind storybook asset")
}

func TestServer_StorybookDisabledOrMissing(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		dir  string
	}{
		{name: "empty dir", dir: ""},
		{name: "missing dir", dir: filepath.Join(t.TempDir(), "does-not-exist")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := testConfig()
			cfg.StorybookDir = tc.dir
			srv, err := NewServer(newFakeStore(t), cfg, nil, nil)
			require.NoError(t, err)

			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/storybook/", http.NoBody))
			assert.Equal(t, http.StatusNotFound, rec.Code)

			rec = httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews", http.NoBody))
			require.Equal(t, http.StatusOK, rec.Code)
			assert.JSONEq(t, `{"has_storybook":false,"items":[]}`, rec.Body.String())
		})
	}
}

// TestServer_TracingRouteNames mutates the global tracer provider, so it is not parallel.
func TestServer_TracingRouteNames(t *testing.T) {
	prev := otel.GetTracerProvider()
	defer otel.SetTracerProvider(prev)
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	otel.SetTracerProvider(tp)

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	st.seed("demo", "Demo", now, now.Add(time.Hour))

	sbDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "index.html"), []byte("<!doctype html>"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(sbDir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "assets", "bundle.js"), []byte("export const ok = true;"), 0o644))

	cfg := testConfig()
	cfg.StorybookDir = sbDir
	srv, err := NewServer(st, cfg, nil, nil)
	require.NoError(t, err)

	tests := []struct {
		name      string
		method    string
		path      string
		wantCode  int
		wantName  string
		wantRoute string
	}{
		{
			name:      "publish route",
			method:    http.MethodPut,
			path:      "/api/v1/previews/demo",
			wantCode:  http.StatusCreated,
			wantName:  "PUT /api/v1/previews/{slug}",
			wantRoute: "/api/v1/previews/{slug}",
		},
		{
			name:      "preview app route",
			method:    http.MethodGet,
			path:      "/preview/demo/app/assets/app.js",
			wantCode:  http.StatusOK,
			wantName:  "GET /preview/{slug}/app/{path...}",
			wantRoute: "/preview/{slug}/app/{path...}",
		},
		{
			name:      "storybook redirect route",
			method:    http.MethodGet,
			path:      "/preview/storybook",
			wantCode:  http.StatusMovedPermanently,
			wantName:  "GET /preview/storybook",
			wantRoute: "/preview/storybook",
		},
		{
			name:      "storybook asset route",
			method:    http.MethodGet,
			path:      "/preview/storybook/assets/bundle.js",
			wantCode:  http.StatusOK,
			wantName:  "GET /preview/storybook/{path...}",
			wantRoute: "/preview/storybook/{path...}",
		},
		{
			name:      "ui previews api route",
			method:    http.MethodGet,
			path:      "/preview/_api/previews",
			wantCode:  http.StatusOK,
			wantName:  "GET /preview/_api/previews",
			wantRoute: "/preview/_api/previews",
		},
		{
			name:      "ui preview detail api route",
			method:    http.MethodGet,
			path:      "/preview/_api/previews/demo",
			wantCode:  http.StatusOK,
			wantName:  "GET /preview/_api/previews/{slug}",
			wantRoute: "/preview/_api/previews/{slug}",
		},
		{
			name:      "unmatched route",
			method:    http.MethodGet,
			path:      "/does-not-exist",
			wantCode:  http.StatusNotFound,
			wantName:  "preview",
			wantRoute: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := len(sr.Ended())
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, http.NoBody))
			assert.Equal(t, tc.wantCode, rec.Code)

			ended := sr.Ended()
			require.Len(t, ended, before+1)
			span := ended[before]
			assert.Equal(t, tc.wantName, span.Name())

			var gotRoute string
			for _, kv := range span.Attributes() {
				if kv.Key == attribute.Key("http.route") {
					gotRoute = kv.Value.AsString()
				}
			}
			assert.Equal(t, tc.wantRoute, gotRoute)
		})
	}
}

func TestServer_UIAPIAndAssets(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	expires := now.Add(2 * time.Hour)
	sbDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(sbDir, "index.html"), []byte("<!doctype html>"), 0o644))

	uiDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "index.html"), []byte(`<!doctype html><html lang="en"><head><title>Aerial Preview</title></head><body><div id="root"></div></body></html>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "favicon.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0o644))
	assetsDir := filepath.Join(uiDir, "_assets")
	require.NoError(t, os.MkdirAll(filepath.Join(assetsDir, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, "app.js"), []byte("export const v = 1;"), 0o644))

	cfg := testConfig()
	cfg.StorybookDir = sbDir
	cfg.UIDir = uiDir
	srv, err := NewServer(st, cfg, nil, nil)
	require.NoError(t, err)

	// Empty list returns items: [] and has_storybook: true.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.JSONEq(t, `{"has_storybook":true,"items":[]}`, rec.Body.String())

	// Seeded preview appears in list and detail APIs.
	st.seed("demo", "Demo App", now, expires)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"has_storybook":true,"items":[{"slug":"demo","title":"Demo App","url":"/preview/demo/","created_at":"2026-12-27T12:00:00Z","expires_at":"2026-12-27T14:00:00Z"}]}`, rec.Body.String())

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews/demo", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.JSONEq(t, `{"slug":"demo","title":"Demo App","app_url":"/preview/demo/app/","pick_url":"/preview/demo/pick","events_url":"/preview/demo/events","created_at":"2026-12-27T12:00:00Z","expires_at":"2026-12-27T14:00:00Z"}`, rec.Body.String())

	// Detail API preserves 400/404/410 store errors.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews/BAD_SLUG", http.NoBody))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews/missing", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	st.metaErr = model.ErrExpired
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews/demo", http.NoBody))
	assert.Equal(t, http.StatusGone, rec.Code)
	st.metaErr = nil

	// List API returns 500 on store failure.
	st.listErr = errors.New("disk offline")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_api/previews", http.NoBody))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	st.listErr = nil

	// _assets serves with immutable cache, content ETag, no Last-Modified, and 304 revalidation.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_assets/app.js", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "export const v = 1;", rec.Body.String())
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Empty(t, rec.Header().Get("Last-Modified"))
	initialETag := rec.Header().Get("ETag")
	require.NotEmpty(t, initialETag)

	req304 := httptest.NewRequest(http.MethodGet, "/preview/_assets/app.js", http.NoBody)
	req304.Header.Set("If-None-Match", initialETag)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req304)
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Empty(t, rec.Body.Bytes())

	// Same Bazel epoch mtime still produces a new ETag and 200 on changed content.
	bazelEpoch := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	assetPath := filepath.Join(assetsDir, "app.js")
	require.NoError(t, os.WriteFile(assetPath, []byte("export const v = 2;"), 0o644))
	require.NoError(t, os.Chtimes(assetPath, bazelEpoch, bazelEpoch))
	reqStale := httptest.NewRequest(http.MethodGet, "/preview/_assets/app.js", http.NoBody)
	reqStale.Header.Set("If-None-Match", initialETag)
	reqStale.Header.Set("If-Modified-Since", bazelEpoch.Format(http.TimeFormat))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, reqStale)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "export const v = 2;", rec.Body.String())
	assert.NotEqual(t, initialETag, rec.Header().Get("ETag"))

	// Directory, missing, and empty paths return 404.
	for _, assetURL := range []string{
		"/preview/_assets/",
		"/preview/_assets/sub",
		"/preview/_assets/missing.js",
	} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, assetURL, http.NoBody))
		assert.Equal(t, http.StatusNotFound, rec.Code, "url=%s", assetURL)
	}

	// handleUIAsset rejects path traversal directly.
	travReq := httptest.NewRequest(http.MethodGet, "/preview/_assets/escape", http.NoBody)
	travReq.SetPathValue("path", "../index.html")
	rec = httptest.NewRecorder()
	srv.handleUIAsset(rec, travReq)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Empty UIDir and missing _assets directory return 404.
	emptyCfg := testConfig()
	srvEmpty, err := NewServer(st, emptyCfg, nil, nil)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	srvEmpty.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_assets/app.js", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	noAssetsCfg := testConfig()
	noAssetsCfg.UIDir = t.TempDir()
	srvNoAssets, err := NewServer(st, noAssetsCfg, nil, nil)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	srvNoAssets.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/_assets/app.js", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// favicon.svg serves from UIDir with image/svg+xml, cache headers, and content ETag.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/favicon.svg", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, rec.Body.String())
	assert.Equal(t, "image/svg+xml", rec.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=86400", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Empty(t, rec.Header().Get("Last-Modified"))
	assert.NotEmpty(t, rec.Header().Get("ETag"))

	// Empty UIDir and missing favicon.svg return 404.
	rec = httptest.NewRecorder()
	srvEmpty.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/favicon.svg", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec = httptest.NewRecorder()
	srvNoAssets.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/favicon.svg", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestServer_UISPAServingAndThemePrecedence(t *testing.T) {
	t.Parallel()

	st := newFakeStore(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	st.seed("demo", "Demo App", now, now.Add(time.Hour))

	uiDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "index.html"), []byte(`<!doctype html><html lang="en"><head><title>Aerial Preview</title></head><body><div id="root"></div></body></html>`), 0o644))

	cfg := testConfig()
	cfg.UIDir = uiDir
	srv, err := NewServer(st, cfg, nil, nil)
	require.NoError(t, err)

	// Cookie `theme` takes precedence over `aerial-theme`.
	req := httptest.NewRequest(http.MethodGet, "/preview/", http.NoBody)
	req.AddCookie(&http.Cookie{Name: "aerial-theme", Value: "light"})
	req.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, uiCSP, rec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Contains(t, rec.Body.String(), `<html lang="en" data-theme="dark">`)
	assert.Contains(t, rec.Body.String(), `<div id="root"></div>`)

	// Falls back to `aerial-theme` when `theme` cookie is absent.
	req = httptest.NewRequest(http.MethodGet, "/preview/demo/", http.NoBody)
	req.AddCookie(&http.Cookie{Name: "aerial-theme", Value: "light"})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, uiCSP, rec.Header().Get("Content-Security-Policy"))
	assert.Contains(t, rec.Body.String(), `<html lang="en" data-theme="light">`)

	// Leaves <html> unchanged when no valid cookie is present.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `<html lang="en">`)
	assert.NotContains(t, rec.Body.String(), `data-theme=`)

	// Shell route still validates store metadata (400/404/410) before serving SPA index.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/BAD_SLUG/", http.NoBody))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/missing/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	st.metaErr = model.ErrExpired
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/demo/", http.NoBody))
	assert.Equal(t, http.StatusGone, rec.Code)
	st.metaErr = nil

	// Unreadable index.html returns 500.
	unreadableDir := t.TempDir()
	idxPath := filepath.Join(unreadableDir, "index.html")
	require.NoError(t, os.WriteFile(idxPath, []byte(`<html lang="en">`), 0o600))
	require.NoError(t, os.Chmod(idxPath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(idxPath, 0o600) })
	unreadableCfg := testConfig()
	unreadableCfg.UIDir = unreadableDir
	srvUnreadable, err := NewServer(st, unreadableCfg, nil, nil)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	srvUnreadable.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/", http.NoBody))
	// Skip assertion only when running as root (chmod 000 still readable).
	if os.Geteuid() != 0 {
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	}
}

func TestServer_RealUIIndexCSPAllowsInlineThemeScript(t *testing.T) {
	t.Parallel()

	realIndexPath := filepath.Join("..", "..", "ui", "index.html")
	rawIndex, err := os.ReadFile(realIndexPath)
	require.NoError(t, err)

	uiDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "index.html"), rawIndex, 0o644))

	st := newFakeStore(t)
	cfg := testConfig()
	cfg.UIDir = uiDir
	srv, err := NewServer(st, cfg, nil, nil)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/preview/", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)

	csp := rec.Header().Get("Content-Security-Policy")
	assert.NotContains(t, csp, "script-src 'self' 'unsafe-inline'")
	assert.NotContains(t, csp, "'unsafe-eval'")

	_, rest, ok := strings.Cut(string(rawIndex), "<script>")
	require.True(t, ok, "expected inline <script> in services/preview/ui/index.html")
	scriptBody, after, ok := strings.Cut(rest, "</script>")
	require.True(t, ok, "expected closing </script> for inline script in services/preview/ui/index.html")
	assert.NotEmpty(t, scriptBody)
	assert.NotContains(t, after, "<script>", "expected exactly one inline <script> in services/preview/ui/index.html")
	assert.Contains(t, rec.Body.String(), "<script>"+scriptBody+"</script>")

	sum := sha256.Sum256([]byte(scriptBody))
	wantHash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	assert.Contains(t, csp, "script-src 'self' "+wantHash)
}
