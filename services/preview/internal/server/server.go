// Package server implements the HTTP server, sandboxed iframe host shell,
// preview index UI, SSE reload broker, and cluster-internal publishing API.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/preview/internal/config"
	"github.com/azylman/aerial/services/preview/internal/model"
)

const (
	errDomain = "preview.server"

	defaultKeepaliveInterval = 25 * time.Second
	maxPickBodyBytes         = 64 << 10
	subscriberBufSize        = 4
	nonceBytes               = 16

	sandboxCSP   = "sandbox allow-scripts allow-forms; default-src 'self' 'unsafe-inline' 'unsafe-eval' data: blob:; connect-src 'none'; frame-ancestors 'self'"
	storybookCSP = "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; frame-src 'self'; frame-ancestors 'self'"
	uiCSP        = "default-src 'none'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-src 'self'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'"
)

// PreviewStore persists and serves preview bundles and pick events.
type PreviewStore interface {
	PublishTar(ctx context.Context, slug, title string, ttl time.Duration, r io.Reader) (model.PreviewMeta, error)
	GetMeta(slug string) (model.PreviewMeta, error)
	List() ([]model.PreviewMeta, error)
	OpenSiteRoot(slug string) (*os.Root, error)
	RecordPick(slug string, ev model.PickEvent) (model.PickEvent, error)
	ListPicks(slug string) ([]model.PickEvent, error)
	Delete(slug string) error
}

// Broker distributes live reload notifications to SSE subscribers keyed by slug.
type Broker struct {
	mu     sync.RWMutex
	subs   map[string]map[chan string]struct{}
	closed bool
	done   chan struct{}
}

// NewBroker constructs an empty SSE pub/sub broker.
func NewBroker() *Broker {
	return &Broker{
		subs: make(map[string]map[chan string]struct{}),
		done: make(chan struct{}),
	}
}

// Done returns a channel that is closed when Close is called during shutdown.
func (b *Broker) Done() <-chan struct{} {
	return b.done
}

// Close signals active SSE handlers to exit so graceful HTTP shutdown completes promptly.
// Close is safe to call multiple times.
func (b *Broker) Close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		close(b.done)
	}
	b.mu.Unlock()
}

// Subscribe registers a buffered event channel for slug and returns an
// idempotent unsubscribe function that removes and closes the channel.
func (b *Broker) Subscribe(slug string) (<-chan string, func()) {
	ch := make(chan string, subscriberBufSize)
	b.mu.Lock()
	if b.subs[slug] == nil {
		b.subs[slug] = make(map[chan string]struct{})
	}
	b.subs[slug][ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if set := b.subs[slug]; set != nil {
				delete(set, ch)
				if len(set) == 0 {
					delete(b.subs, slug)
				}
			}
			close(ch)
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish broadcasts event to all current subscribers for slug without blocking.
func (b *Broker) Publish(slug, event string) {
	b.mu.RLock()
	for ch := range b.subs[slug] {
		select {
		case ch <- event:
		default:
		}
	}
	b.mu.RUnlock()
}

// Server serves browser preview routes and cluster-internal publishing APIs.
type Server struct {
	store             PreviewStore
	broker            *Broker
	cfg               config.Config
	logger            *slog.Logger
	keepaliveInterval time.Duration
	now               func() time.Time
	handler           http.Handler
}

// NewServer constructs a Server wired to store, cfg, broker, and logger.
// A nil broker creates a fresh Broker; a nil logger defaults to slog.Default().
func NewServer(store PreviewStore, cfg config.Config, broker *Broker, logger *slog.Logger) (*Server, error) {
	if store == nil {
		return nil, oops.In(errDomain).New("preview store must not be nil")
	}
	if cfg.MaxBundleBytes <= 0 {
		return nil, oops.In(errDomain).With("max_bundle_bytes", cfg.MaxBundleBytes).New("max_bundle_bytes must be positive")
	}
	if broker == nil {
		broker = NewBroker()
	}
	if logger == nil {
		logger = slog.Default()
	}

	s := &Server{
		store:             store,
		broker:            broker,
		cfg:               cfg,
		logger:            logger,
		keepaliveInterval: defaultKeepaliveInterval,
		now:               func() time.Time { return time.Now().UTC() },
	}

	mux := httpkit.SetupHealthMux("preview", nil)
	mux.HandleFunc("GET /preview", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/preview/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /preview/{$}", s.handleIndex)
	mux.HandleFunc("GET /preview/{slug}", handleSlugRedirect)
	mux.HandleFunc("GET /preview/{slug}/{$}", s.handleShell)
	mux.HandleFunc("GET /preview/{slug}/app", handleAppRedirect)
	mux.HandleFunc("GET /preview/{slug}/app/{path...}", s.handleApp)
	mux.HandleFunc("POST /preview/{slug}/pick", s.handlePick)
	mux.HandleFunc("GET /preview/{slug}/events", s.handleEvents)

	mux.HandleFunc("PUT /api/v1/previews/{slug}", s.handlePublish)
	mux.HandleFunc("GET /api/v1/previews", s.handleList)
	mux.HandleFunc("GET /api/v1/previews/{slug}/picks", s.handleListPicks)
	mux.HandleFunc("DELETE /api/v1/previews/{slug}", s.handleDelete)

	topMux := http.NewServeMux()
	topMux.HandleFunc("GET /preview/_api/previews", s.handleUIPreviews)
	topMux.HandleFunc("GET /preview/_api/previews/{slug}", s.handleUIPreview)
	topMux.HandleFunc("GET /preview/_assets/{path...}", s.handleUIAsset)
	topMux.HandleFunc("GET /preview/storybook", handleStorybookRedirect)
	topMux.HandleFunc("GET /preview/storybook/{path...}", s.handleStorybook)
	topMux.Handle("/", mux)

	// Wrap topMux as a HandlerFunc so tracing.Middleware reads req.Pattern after
	// routing rather than pre-resolving topMux's catch-all "/" before mux runs.
	s.handler = tracing.Middleware("preview", http.HandlerFunc(topMux.ServeHTTP))
	return s, nil
}

// ServeHTTP dispatches HTTP requests to the preview server mux.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func handleSlugRedirect(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := model.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid preview slug")
		return
	}
	w.Header().Set("Location", "/preview/"+slug+"/")
	w.WriteHeader(http.StatusMovedPermanently)
}

func handleAppRedirect(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := model.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid preview slug")
		return
	}
	w.Header().Set("Location", "/preview/"+slug+"/app/")
	w.WriteHeader(http.StatusMovedPermanently)
}

func handleStorybookRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/preview/storybook/", http.StatusMovedPermanently)
}

func (s *Server) hasStorybook() bool {
	if s.cfg.StorybookDir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(s.cfg.StorybookDir, "index.html"))
	return err == nil && !info.IsDir()
}

func (s *Server) uiIndexPath() (string, bool) {
	if s.cfg.UIDir == "" {
		return "", false
	}
	indexPath := filepath.Join(s.cfg.UIDir, "index.html")
	info, err := os.Stat(indexPath)
	if err != nil || info.IsDir() {
		return "", false
	}
	return indexPath, true
}

func (s *Server) serveUIIndex(w http.ResponseWriter, r *http.Request, indexPath string) {
	data, err := os.ReadFile(indexPath)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "read preview ui index failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to render page")
		return
	}
	if theme := readThemeCookie(r); theme != "" {
		data = bytes.Replace(data, []byte(`<html lang="en">`), []byte(`<html lang="en" data-theme="`+theme+`">`), 1)
	}
	setHostSecurityHeaders(w, uiCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	httpkit.WriteResponse(w, r, "preview", data)
}

func (s *Server) handleUIAsset(w http.ResponseWriter, r *http.Request) {
	if s.cfg.UIDir == "" {
		http.NotFound(w, r)
		return
	}
	cleanRel := strings.TrimPrefix(path.Clean("/"+r.PathValue("path")), "/")
	if cleanRel == "" || cleanRel == "." {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(filepath.Join(s.cfg.UIDir, "_assets"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer httpkit.CloseWarn(root, "preview ui assets root")

	f, err := root.Open(cleanRel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer httpkit.CloseWarn(f, "preview ui asset")

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	etag, err := contentETag(f)
	if err != nil {
		http.Error(w, "failed to hash preview asset", http.StatusInternalServerError)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, path.Base(cleanRel), time.Time{}, f)
}

type uiPreviewListItem struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type uiPreviewListResponse struct {
	HasStorybook bool                `json:"has_storybook"`
	Items        []uiPreviewListItem `json:"items"`
}

func (s *Server) handleUIPreviews(w http.ResponseWriter, r *http.Request) {
	previews, err := s.store.List()
	if err != nil {
		s.logger.ErrorContext(r.Context(), "list previews failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to list previews")
		return
	}
	items := make([]uiPreviewListItem, 0, len(previews))
	for _, p := range previews {
		items = append(items, uiPreviewListItem{
			Slug:      p.Slug,
			Title:     p.Title,
			URL:       "/preview/" + p.Slug + "/",
			CreatedAt: p.CreatedAt,
			ExpiresAt: p.ExpiresAt,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	httpkit.WriteJSON(w, http.StatusOK, uiPreviewListResponse{
		HasStorybook: s.hasStorybook(),
		Items:        items,
	})
}

type uiPreviewDetail struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	AppURL    string    `json:"app_url"`
	PickURL   string    `json:"pick_url"`
	EventsURL string    `json:"events_url"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Server) handleUIPreview(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	meta, err := s.store.GetMeta(slug)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	httpkit.WriteJSON(w, http.StatusOK, uiPreviewDetail{
		Slug:      meta.Slug,
		Title:     meta.Title,
		AppURL:    "/preview/" + meta.Slug + "/app/",
		PickURL:   "/preview/" + meta.Slug + "/pick",
		EventsURL: "/preview/" + meta.Slug + "/events",
		CreatedAt: meta.CreatedAt,
		ExpiresAt: meta.ExpiresAt,
	})
}

func (s *Server) handleStorybook(w http.ResponseWriter, r *http.Request) {
	if s.cfg.StorybookDir == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(s.cfg.StorybookDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer httpkit.CloseWarn(root, "preview storybook root")

	w.Header().Set("Content-Security-Policy", storybookCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if serveComposedRefProbe(w, r, root) {
		return
	}
	serveStorybookFile(w, r, root)
}

func setStorybookCacheControl(w http.ResponseWriter, urlPath string) {
	if strings.HasPrefix(urlPath, "/preview/storybook/") && strings.Contains(urlPath, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
}

// serveStorybookFile serves a static Storybook asset with a content-derived
// SHA-256 ETag and a zero ModTime. Bazel's reproducible tar layers stamp every
// file with a fixed 2000-01-01 mtime, which would otherwise cause http.FileServerFS
// to answer If-Modified-Since revalidations with stale 304 Not Modified responses
// across deploys.
func serveStorybookFile(w http.ResponseWriter, r *http.Request, root *os.Root) {
	target, redirectLoc, ok := resolveStorybookTarget(r.URL.Path, root)
	if redirectLoc != "" {
		if r.URL.RawQuery != "" {
			redirectLoc += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", redirectLoc)
		w.WriteHeader(http.StatusMovedPermanently)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}

	f, err := root.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer httpkit.CloseWarn(f, "preview storybook asset")

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	etag, err := contentETag(f)
	if err != nil {
		http.Error(w, "failed to hash storybook asset", http.StatusInternalServerError)
		return
	}
	setStorybookCacheControl(w, r.URL.Path)
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, path.Base(target), time.Time{}, f)
}

func resolveStorybookTarget(urlPath string, root *os.Root) (target, redirectLoc string, ok bool) {
	rawRel := strings.TrimPrefix(urlPath, "/preview/storybook/")
	cleanRel := strings.TrimPrefix(path.Clean("/"+rawRel), "/")
	if cleanRel == "" {
		return "index.html", "", true
	}
	info, err := root.Stat(cleanRel)
	if err != nil {
		return "", "", false
	}
	if !info.IsDir() {
		return cleanRel, "", true
	}
	if !strings.HasSuffix(urlPath, "/") {
		return "", "/preview/storybook/" + cleanRel + "/", false
	}
	return path.Join(cleanRel, "index.html"), "", true
}

func contentETag(rs io.ReadSeeker) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, rs); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "hash storybook asset")
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "rewind storybook asset")
	}
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`, nil
}

// serveComposedRefProbe answers the legacy stories.json and metadata.json probes
// the Storybook manager sends for each composed ref (Console, Setup Wizard, Site).
// Those builds only emit index.json, so a missing probe file under a ref
// subdirectory gets an empty JSON object instead of a noisy 404.
func serveComposedRefProbe(w http.ResponseWriter, r *http.Request, root *os.Root) bool {
	rel := strings.TrimPrefix(r.URL.Path, "/preview/storybook/")
	dir, name := path.Split(rel)
	if dir == "" || (name != "stories.json" && name != "metadata.json") {
		return false
	}
	if _, err := root.Stat(path.Clean(rel)); err == nil {
		return false
	}
	if _, err := root.Stat(path.Join(path.Clean(dir), "index.json")); err != nil {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	if _, err := w.Write([]byte("{}")); err != nil {
		return true
	}
	return true
}

type indexItem struct {
	Slug      string
	Title     string
	URL       string
	Age       string
	Remaining string
}

type indexView struct {
	Theme        string
	Nonce        string
	HasStorybook bool
	Items        []indexItem
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if indexPath, ok := s.uiIndexPath(); ok {
		s.serveUIIndex(w, r, indexPath)
		return
	}
	previews, err := s.store.List()
	if err != nil {
		s.logger.ErrorContext(r.Context(), "list previews failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to list previews")
		return
	}
	now := s.now()
	items := make([]indexItem, 0, len(previews))
	for _, p := range previews {
		items = append(items, indexItem{
			Slug:      p.Slug,
			Title:     p.Title,
			URL:       "/preview/" + p.Slug + "/",
			Age:       formatAge(now.Sub(p.CreatedAt)),
			Remaining: formatRemaining(p.ExpiresAt.Sub(now)),
		})
	}
	nonce := makeNonce()
	setHostSecurityHeaders(w, "default-src 'none'; style-src 'nonce-"+nonce+"'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	renderHTML(w, indexTemplate, indexView{
		Theme:        readThemeCookie(r),
		Nonce:        nonce,
		HasStorybook: s.hasStorybook(),
		Items:        items,
	}, s.logger, r)
}

type shellView struct {
	Theme     string
	Nonce     string
	Slug      string
	Title     string
	AppURL    string
	PickURL   string
	EventsURL string
	Remaining string
}

func (s *Server) handleShell(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	meta, err := s.store.GetMeta(slug)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	if indexPath, ok := s.uiIndexPath(); ok {
		s.serveUIIndex(w, r, indexPath)
		return
	}
	nonce := makeNonce()
	csp := fmt.Sprintf("default-src 'none'; script-src 'nonce-%s'; style-src 'nonce-%s'; connect-src 'self'; frame-src 'self'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'", nonce, nonce)
	setHostSecurityHeaders(w, csp)
	renderHTML(w, shellTemplate, shellView{
		Theme:     readThemeCookie(r),
		Nonce:     nonce,
		Slug:      meta.Slug,
		Title:     meta.Title,
		AppURL:    "/preview/" + meta.Slug + "/app/",
		PickURL:   "/preview/" + meta.Slug + "/pick",
		EventsURL: "/preview/" + meta.Slug + "/events",
		Remaining: formatRemaining(meta.ExpiresAt.Sub(s.now())),
	}, s.logger, r)
}

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	setSandboxHeaders(w)
	slug := r.PathValue("slug")
	root, err := s.store.OpenSiteRoot(slug)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	defer httpkit.CloseWarn(root, "preview site root")

	fsys := root.FS()
	rel := strings.TrimPrefix(path.Clean("/"+r.PathValue("path")), "/")
	if rel == "" {
		rel = "."
	}
	info, statErr := fs.Stat(fsys, rel)
	if errors.Is(statErr, fs.ErrNotExist) {
		if path.Ext(rel) != "" {
			http.NotFound(w, r)
			return
		}
		serveIndexFallback(w, r, root)
		return
	}
	if statErr == nil && info.IsDir() {
		indexPath := "index.html"
		if rel != "." {
			indexPath = path.Join(rel, "index.html")
		}
		if _, idxErr := fs.Stat(fsys, indexPath); idxErr != nil {
			if rel == "." {
				http.NotFound(w, r)
				return
			}
			serveIndexFallback(w, r, root)
			return
		}
	}
	http.StripPrefix("/preview/"+slug+"/app/", http.FileServerFS(fsys)).ServeHTTP(w, r)
}

func serveIndexFallback(w http.ResponseWriter, r *http.Request, root *os.Root) {
	f, err := root.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer httpkit.CloseWarn(f, "preview index fallback")
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "index.html", info.ModTime(), f)
}

type pickRequest struct {
	OptionID string `json:"option_id"`
	Label    string `json:"label"`
	Note     string `json:"note"`
}

func (s *Server) handlePick(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := model.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid preview slug")
		return
	}
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeJSONError(w, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPickBodyBytes)
	var req pickRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "pick payload too large")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid pick json")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "unexpected trailing json")
		return
	}
	req.OptionID = strings.TrimSpace(req.OptionID)
	req.Label = strings.TrimSpace(req.Label)
	req.Note = strings.TrimSpace(req.Note)
	if req.OptionID == "" {
		writeJSONError(w, http.StatusBadRequest, "option_id is required")
		return
	}

	recorded, err := s.store.RecordPick(slug, model.PickEvent{
		OptionID: req.OptionID,
		Label:    req.Label,
		Note:     req.Note,
	})
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, recorded)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if _, err := s.store.GetMeta(slug); err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	ch, unsub := s.broker.Subscribe(slug)
	defer unsub()

	select {
	case <-s.broker.Done():
		writeJSONError(w, http.StatusServiceUnavailable, "server shutting down")
		return
	default:
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if err := rc.Flush(); err != nil {
		return
	}

	keepalive := time.NewTicker(s.keepaliveInterval)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.broker.Done():
			return
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case ev := <-ch:
			if _, err := fmt.Fprintf(w, "event: %s\ndata: {}\n\n", ev); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

type publishResponse struct {
	Slug      string    `json:"slug"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := model.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid preview slug")
		return
	}
	var ttl time.Duration
	if rawTTL := strings.TrimSpace(r.URL.Query().Get("ttl")); rawTTL != "" {
		parsed, err := time.ParseDuration(rawTTL)
		if err != nil || parsed <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid ttl duration")
			return
		}
		ttl = parsed
	}
	title := r.URL.Query().Get("title")
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBundleBytes)

	meta, err := s.store.PublishTar(r.Context(), slug, title, ttl, r.Body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "preview bundle too large")
			return
		}
		s.writeStoreError(w, r, err)
		return
	}

	s.broker.Publish(meta.Slug, "reload")
	httpkit.WriteJSON(w, http.StatusCreated, publishResponse{
		Slug:      meta.Slug,
		URL:       "/preview/" + meta.Slug + "/",
		ExpiresAt: meta.ExpiresAt,
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	previews, err := s.store.List()
	if err != nil {
		s.logger.ErrorContext(r.Context(), "list previews failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to list previews")
		return
	}
	if previews == nil {
		previews = []model.PreviewMeta{}
	}
	httpkit.WriteJSON(w, http.StatusOK, previews)
}

func (s *Server) handleListPicks(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	picks, err := s.store.ListPicks(slug)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	if picks == nil {
		picks = []model.PickEvent{}
	}
	httpkit.WriteJSON(w, http.StatusOK, picks)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := s.store.Delete(slug); err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, model.ErrInvalidSlug):
		writeJSONError(w, http.StatusBadRequest, "invalid preview slug")
	case errors.Is(err, model.ErrInvalidArchive):
		writeJSONError(w, http.StatusBadRequest, "invalid preview archive")
	case errors.Is(err, model.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "preview not found")
	case errors.Is(err, model.ErrExpired):
		writeJSONError(w, http.StatusGone, "preview expired")
	case errors.Is(err, model.ErrBundleTooLarge), errors.Is(err, model.ErrPickTooLarge):
		writeJSONError(w, http.StatusRequestEntityTooLarge, "payload too large")
	default:
		s.logger.ErrorContext(r.Context(), "preview store operation failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{"error": msg})
}

func isJSONContentType(header string) bool {
	mediaType, _, err := mime.ParseMediaType(header)
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

func setHostSecurityHeaders(w http.ResponseWriter, csp string) {
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
}

func setSandboxHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", sandboxCSP)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
}

func readThemeCookie(r *http.Request) string {
	for _, name := range []string{"theme", "aerial-theme"} {
		if c, err := r.Cookie(name); err == nil {
			switch strings.ToLower(strings.TrimSpace(c.Value)) {
			case "dark", "light":
				return strings.ToLower(strings.TrimSpace(c.Value))
			}
		}
	}
	return ""
}

func makeNonce() string {
	buf := make([]byte, nonceBytes)
	_, _ = rand.Read(buf)
	return base64.RawStdEncoding.EncodeToString(buf)
}

func renderHTML(w http.ResponseWriter, tmpl *template.Template, data any, logger *slog.Logger, r *http.Request) {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		logger.ErrorContext(r.Context(), "render html failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to render page")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	httpkit.WriteResponse(w, r, "preview", buf.Bytes())
}

func formatAge(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}

func formatRemaining(d time.Duration) string {
	if d <= 0 {
		return "expired"
	}
	if d < time.Minute {
		return "<1m left"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm left", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh %dm left", int(d/time.Hour), int((d%time.Hour)/time.Minute))
	}
	return fmt.Sprintf("%dd %dh left", int(d/(24*time.Hour)), int((d%(24*time.Hour))/time.Hour))
}

const themeCSS = `
:root {
  --bg: #181825;
  --surface: #1e1e2e;
  --border: #313244;
  --ink: #cdd6f4;
  --muted: #a6adc8;
  --accent: #cba6f7;
  --ok: #a6e3a1;
  --info: #89b4fa;
  --danger: #f38ba8;
}
@media (prefers-color-scheme: light) {
  :root:not([data-theme="dark"]) {
    --bg: #f8fafc;
    --surface: #ffffff;
    --border: #e2e8f0;
    --ink: #0f172a;
    --muted: #475569;
    --accent: #2563eb;
    --ok: #047857;
    --info: #2563eb;
    --danger: #b91c1c;
  }
}
:root[data-theme="light"] {
  --bg: #f8fafc;
  --surface: #ffffff;
  --border: #e2e8f0;
  --ink: #0f172a;
  --muted: #475569;
  --accent: #2563eb;
  --ok: #047857;
  --info: #2563eb;
  --danger: #b91c1c;
}
* { box-sizing: border-box; }
html, body { margin: 0; padding: 0; background: var(--bg); color: var(--ink); font-family: ui-sans-serif, system-ui, -apple-system, sans-serif; }
`

var indexTemplate = template.Must(template.New("index").Parse(`<!doctype html>
<html lang="en"{{if .Theme}} data-theme="{{.Theme}}"{{end}}>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#181825" media="(prefers-color-scheme: dark)">
<meta name="theme-color" content="#f8fafc" media="(prefers-color-scheme: light)">
<title>Previews</title>
<style nonce="{{.Nonce}}">` + themeCSS + `
main { max-width: 960px; margin: 0 auto; padding: 24px 16px 48px; }
h1 { margin: 0 0 6px; font-size: 1.5rem; letter-spacing: -0.02em; }
.sub { margin: 0 0 20px; color: var(--muted); font-size: 0.92rem; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 12px; }
.card { display: block; text-decoration: none; color: inherit; background: var(--surface); border: 1px solid var(--border); border-radius: 12px; padding: 14px 16px; transition: border-color 120ms ease; }
.card:hover { border-color: var(--accent); }
.card.featured { margin-bottom: 16px; border-color: color-mix(in srgb, var(--accent) 45%, var(--border)); }
.badge { display: inline-block; font-size: 0.72rem; font-weight: 600; color: var(--accent); margin-left: 8px; }
.title { font-weight: 600; font-size: 1rem; margin: 0 0 6px; word-break: break-word; }
.slug { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 0.8rem; color: var(--info); margin-bottom: 10px; }
.meta { display: flex; justify-content: space-between; font-size: 0.8rem; color: var(--muted); font-variant-numeric: tabular-nums; }
.empty { background: var(--surface); border: 1px dashed var(--border); border-radius: 12px; padding: 28px; color: var(--muted); text-align: center; }
</style>
</head>
<body>
<main>
  <h1>Previews</h1>
  <p class="sub">Sandboxed live mockups and UI catalog</p>
  {{if .HasStorybook}}
  <a class="card featured" href="/preview/storybook/">
    <div class="title">Component Library<span class="badge">Storybook</span></div>
    <div class="slug">/preview/storybook/</div>
    <div class="meta"><span>@aerial/ui primitives &amp; stories</span><span>Built-in</span></div>
  </a>
  {{end}}
  {{if .Items}}
  <div class="grid">
    {{range .Items}}
    <a class="card" href="{{.URL}}">
      <div class="title">{{.Title}}</div>
      <div class="slug">{{.Slug}}</div>
      <div class="meta"><span>{{.Age}}</span><span>{{.Remaining}}</span></div>
    </a>
    {{end}}
  </div>
  {{else}}
  <div class="empty">No active previews.</div>
  {{end}}
</main>
</body>
</html>
`))

var shellTemplate = template.Must(template.New("shell").Parse(`<!doctype html>
<html lang="en"{{if .Theme}} data-theme="{{.Theme}}"{{end}}>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#181825" media="(prefers-color-scheme: dark)">
<meta name="theme-color" content="#f8fafc" media="(prefers-color-scheme: light)">
<title>{{.Title}} · Preview</title>
<style nonce="{{.Nonce}}">` + themeCSS + `
html, body { height: 100%; overflow: hidden; }
body { display: flex; flex-direction: column; }
header { display: flex; align-items: center; gap: 10px; padding: 8px 12px; background: var(--surface); border-bottom: 1px solid var(--border); min-height: 44px; flex-shrink: 0; }
.back { color: var(--info); text-decoration: none; font-size: 0.85rem; white-space: nowrap; }
.title { font-weight: 600; font-size: 0.92rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.slug { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 0.78rem; color: var(--muted); white-space: nowrap; }
.spacer { flex: 1; }
.status { font-size: 0.78rem; color: var(--ok); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 40vw; }
.status.err { color: var(--danger); }
.ttl { font-size: 0.78rem; color: var(--muted); font-variant-numeric: tabular-nums; white-space: nowrap; }
iframe { flex: 1; width: 100%; border: 0; background: #fff; }
</style>
</head>
<body>
<header id="preview-shell" data-app-url="{{.AppURL}}" data-pick-url="{{.PickURL}}" data-events-url="{{.EventsURL}}">
  <a class="back" href="/preview/">← Previews</a>
  <span class="title">{{.Title}}</span>
  <span class="slug">{{.Slug}}</span>
  <span class="spacer"></span>
  <span id="pick-status" class="status" role="status" aria-live="polite"></span>
  <span class="ttl">{{.Remaining}}</span>
</header>
<iframe id="preview-frame" title="{{.Title}}" sandbox="allow-scripts allow-forms" src="{{.AppURL}}"></iframe>
<script nonce="{{.Nonce}}">
(function () {
  var shell = document.getElementById("preview-shell");
  var frame = document.getElementById("preview-frame");
  var statusEl = document.getElementById("pick-status");
  if (!shell || !frame) return;
  var appURL = shell.getAttribute("data-app-url");
  var pickURL = shell.getAttribute("data-pick-url");
  var eventsURL = shell.getAttribute("data-events-url");

  function setStatus(text, isErr) {
    if (!statusEl) return;
    statusEl.textContent = text;
    statusEl.className = isErr ? "status err" : "status";
  }

  var source = new EventSource(eventsURL);
  source.addEventListener("reload", function () {
    frame.src = appURL + "?v=" + Date.now();
  });

  window.addEventListener("message", function (ev) {
    if (ev.source !== frame.contentWindow || ev.origin !== "null") return;
    var data = ev.data;
    if (!data || typeof data !== "object" || data.type !== "preview:pick") return;
    if (typeof data.option_id !== "string" || !data.option_id.trim()) return;
    var payload = {
      option_id: data.option_id.trim(),
      label: typeof data.label === "string" ? data.label : "",
      note: typeof data.note === "string" ? data.note : ""
    };
    fetch(pickURL, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload)
    }).then(function (resp) {
      if (!resp.ok) {
        setStatus("Pick failed (" + resp.status + ")", true);
        return;
      }
      setStatus("Saved: " + (payload.label || payload.option_id), false);
    }).catch(function () {
      setStatus("Pick failed", true);
    });
  });
})();
</script>
</body>
</html>
`))
