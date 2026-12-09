package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_StaticCachingAndETag(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		StaticFS: fstest.MapFS{
			"index.html":            {Data: []byte("<html>setup</html>")},
			"app.js":                {Data: []byte("console.log('ok')")},
			"assets/index-abc12.js": {Data: []byte("console.log('hashed')")},
		},
	})
	h := s.Handler()

	// Root serves index.html with no-cache + SHA-256 ETag and no Last-Modified.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	assert.Empty(t, rec.Header().Get("Last-Modified"))
	etag := rec.Header().Get("ETag")
	require.NotEmpty(t, etag)
	assert.Contains(t, rec.Body.String(), "<html>setup</html>")

	// Matching If-None-Match returns 304 Not Modified without body.
	condReq := httptest.NewRequest(http.MethodGet, "/index.html", http.NoBody)
	condReq.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, condReq)
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Empty(t, rec.Body.String())

	// Weak ETag match on HEAD also returns 304 Not Modified.
	weakReq := httptest.NewRequest(http.MethodHead, "/", http.NoBody)
	weakReq.Header.Set("If-None-Match", "W/"+etag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, weakReq)
	assert.Equal(t, http.StatusNotModified, rec.Code)

	// HEAD without matching ETag returns 200 with empty body.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Body.String())

	// Stale If-Modified-Since on index.html still returns 200 (never epoch-2000 304).
	imsReq := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	imsReq.Header.Set("If-Modified-Since", "Sat, 01 Jan 2000 00:00:00 GMT")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, imsReq)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<html>setup</html>")

	// SPA fallback gets no-cache + ETag.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/setup/step-2", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	assert.Equal(t, etag, rec.Header().Get("ETag"))
	assert.Contains(t, rec.Body.String(), "<html>setup</html>")

	// Directory path falls back to index.html.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, etag, rec.Header().Get("ETag"))

	// Hashed /assets/* files get immutable cache control.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/index-abc12.js", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	// Non-asset static files get no-cache.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app.js", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
}
