package server

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type errorFS struct{}

func (errorFS) Open(name string) (fs.File, error) {
	return nil, errors.New("simulated filesystem failure")
}

// builtConsoleFS mirrors the image's /app/static: the favicons from static/ plus the Vite dist
// (SPA shell and content-hashed assets/) copied over them by the Dockerfile.
var builtConsoleFS = fstest.MapFS{
	"index.html":                {Data: []byte(`<div id="root"></div><script type="module" src="/console/assets/index-Ab12Cd34.js"></script>`)},
	"assets/index-Ab12Cd34.js":  {Data: []byte(`console.log("console")`)},
	"assets/index-Ef56Gh78.css": {Data: []byte(`:root{color-scheme:dark}`)},
	"favicon-32x32.png":         {Data: []byte{0, 0, 1, 0}},
	"apple-touch-icon.png":      {Data: []byte("\x89PNG")},
}

func TestAssetRegistry_ServeHTTP(t *testing.T) {
	t.Parallel()
	builtReg, err := NewAssetRegistry(builtConsoleFS)
	require.NoError(t, err, "failed to create AssetRegistry")
	emptyReg, err := NewAssetRegistry(fstest.MapFS{})
	require.NoError(t, err, "failed to create empty AssetRegistry")

	tests := []struct {
		name            string
		reg             *AssetRegistry
		method          string
		path            string
		ifNoneMatch     string
		wantCode        int
		wantContentType string
		wantCache       string
		wantETag        string
		wantBody        string
	}{
		{name: "root_shell", reg: builtReg, method: "GET", path: "/", wantCode: http.StatusOK, wantContentType: "text/html; charset=utf-8", wantCache: "no-cache, must-revalidate", wantETag: `"06c6880aaf6bbd18"`, wantBody: `<div id="root"></div><script type="module" src="/console/assets/index-Ab12Cd34.js"></script>`},
		{name: "console_prefix_shell", reg: builtReg, method: "GET", path: "/console/", wantCode: http.StatusOK, wantContentType: "text/html; charset=utf-8", wantCache: "no-cache, must-revalidate", wantETag: `"06c6880aaf6bbd18"`, wantBody: `<div id="root"></div><script type="module" src="/console/assets/index-Ab12Cd34.js"></script>`},
		{name: "explicit_index_html", reg: builtReg, method: "GET", path: "/console/index.html", wantCode: http.StatusOK, wantContentType: "text/html; charset=utf-8", wantCache: "no-cache, must-revalidate", wantETag: `"06c6880aaf6bbd18"`, wantBody: `<div id="root"></div><script type="module" src="/console/assets/index-Ab12Cd34.js"></script>`},
		{name: "hashed_js_immutable", reg: builtReg, method: "GET", path: "/console/assets/index-Ab12Cd34.js", wantCode: http.StatusOK, wantContentType: "text/javascript; charset=utf-8", wantCache: "public, max-age=31536000, immutable", wantETag: `"7ef459c7e6b1475d"`, wantBody: `console.log("console")`},
		{name: "hashed_css_immutable_root", reg: builtReg, method: "GET", path: "/assets/index-Ef56Gh78.css", wantCode: http.StatusOK, wantContentType: "text/css; charset=utf-8", wantCache: "public, max-age=31536000, immutable", wantETag: `"df0a81bf0e43dd5d"`, wantBody: `:root{color-scheme:dark}`},
		{name: "favicon_revalidates", reg: builtReg, method: "GET", path: "/console/favicon-32x32.png", wantCode: http.StatusOK, wantContentType: "image/png", wantCache: "no-cache, must-revalidate", wantETag: `"6b1e73a0094b7b81"`, wantBody: "\x00\x00\x01\x00"},
		{name: "hashed_asset_304", reg: builtReg, method: "GET", path: "/assets/index-Ab12Cd34.js", ifNoneMatch: `"7ef459c7e6b1475d"`, wantCode: http.StatusNotModified, wantContentType: "text/javascript; charset=utf-8", wantCache: "public, max-age=31536000, immutable", wantETag: `"7ef459c7e6b1475d"`},
		{name: "shell_304_weak_etag", reg: builtReg, method: "GET", path: "/console/", ifNoneMatch: `W/"06c6880aaf6bbd18"`, wantCode: http.StatusNotModified, wantContentType: "text/html; charset=utf-8", wantCache: "no-cache, must-revalidate", wantETag: `"06c6880aaf6bbd18"`},
		{name: "head_headers_without_body", reg: builtReg, method: "HEAD", path: "/apple-touch-icon.png", wantCode: http.StatusOK, wantContentType: "image/png", wantCache: "no-cache, must-revalidate", wantETag: `"0f4636c78f65d363"`},
		{name: "spa_deep_link_console", reg: builtReg, method: "GET", path: "/console/memory", wantCode: http.StatusOK, wantContentType: "text/html; charset=utf-8", wantCache: "no-cache, must-revalidate", wantETag: `"06c6880aaf6bbd18"`, wantBody: `<div id="root"></div><script type="module" src="/console/assets/index-Ab12Cd34.js"></script>`},
		{name: "spa_deep_link_nested_root", reg: builtReg, method: "GET", path: "/builds/abc?tab=chunks", wantCode: http.StatusOK, wantContentType: "text/html; charset=utf-8", wantCache: "no-cache, must-revalidate", wantETag: `"06c6880aaf6bbd18"`, wantBody: `<div id="root"></div><script type="module" src="/console/assets/index-Ab12Cd34.js"></script>`},
		{name: "stale_hashed_asset_404", reg: builtReg, method: "GET", path: "/console/assets/index-Stale999", wantCode: http.StatusNotFound, wantContentType: "text/plain; charset=utf-8", wantBody: "404 page not found\n"},
		{name: "missing_file_with_extension_404", reg: builtReg, method: "GET", path: "/missing.js", wantCode: http.StatusNotFound, wantContentType: "text/plain; charset=utf-8", wantBody: "404 page not found\n"},
		{name: "post_rejected", reg: builtReg, method: "POST", path: "/console/", wantCode: http.StatusMethodNotAllowed, wantContentType: "text/plain; charset=utf-8", wantBody: "Method Not Allowed\n"},
		{name: "unbuilt_ui_shell_404", reg: emptyReg, method: "GET", path: "/console/", wantCode: http.StatusNotFound, wantContentType: "text/plain; charset=utf-8", wantBody: "404 page not found\n"},
		{name: "unbuilt_ui_deep_link_404", reg: emptyReg, method: "GET", path: "/telemetry", wantCode: http.StatusNotFound, wantContentType: "text/plain; charset=utf-8", wantBody: "404 page not found\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			if tc.ifNoneMatch != "" {
				req.Header.Set("If-None-Match", tc.ifNoneMatch)
			}
			rec := httptest.NewRecorder()
			tc.reg.ServeHTTP(rec, req)

			require.Equal(t, tc.wantCode, rec.Code, "status")
			assert.Equal(t, tc.wantContentType, rec.Header().Get("Content-Type"), "Content-Type")
			assert.Equal(t, tc.wantCache, rec.Header().Get("Cache-Control"), "Cache-Control")
			assert.Equal(t, tc.wantETag, rec.Header().Get("ETag"), "ETag")
			assert.Equal(t, tc.wantBody, rec.Body.String(), "body")
		})
	}
}

func TestAssetRegistry_Reload(t *testing.T) {
	initialDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(initialDir, "index.html"), []byte("<h1>Initial</h1>"), 0o644), "failed to create initial index.html")

	reg, err := NewAssetRegistry(os.DirFS(initialDir))
	require.NoError(t, err, "NewAssetRegistry failed")

	updatedDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(updatedDir, "index.html"), []byte("<h1>Reloaded</h1>"), 0o644), "failed to create updated index.html")

	tests := []struct {
		name          string
		fsys          fs.FS
		wantErr       bool
		wantBodyMatch string
	}{
		{
			name:          "successful_reload_updates_content",
			fsys:          os.DirFS(updatedDir),
			wantErr:       false,
			wantBodyMatch: "<h1>Reloaded</h1>",
		},
		{
			name:          "unreadable_fs_retains_existing_content",
			fsys:          errorFS{},
			wantErr:       true,
			wantBodyMatch: "<h1>Reloaded</h1>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := reg.Reload(tc.fsys)
			if tc.wantErr {
				require.Error(t, err, "Reload()")
			} else {
				require.NoError(t, err, "Reload()")
			}

			req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			rec := httptest.NewRecorder()
			reg.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, "ServeHTTP status")
			assert.Contains(t, rec.Body.String(), tc.wantBodyMatch, "expected body to contain %q, got: %s", tc.wantBodyMatch, rec.Body.String())
		})
	}
}

func TestAssetRegistry_Gzip(t *testing.T) {
	t.Parallel()

	jsBody := []byte(strings.Repeat("console.log('aerial console bundle');", 20))
	tinyJSBody := []byte("x=1")
	pngBody := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x00, 0x01, 0x02, 0x03}, 64)

	reg, err := NewAssetRegistry(fstest.MapFS{
		"assets/app-1234.js":    {Data: jsBody},
		"assets/tiny-1234.js":   {Data: tinyJSBody},
		"assets/image-1234.png": {Data: pngBody},
	})
	require.NoError(t, err, "NewAssetRegistry failed")

	jsAsset := reg.assets["assets/app-1234.js"]
	require.NotEmpty(t, jsAsset.GzipData, "expected JS asset to be pre-compressed")
	require.Less(t, len(jsAsset.GzipData), len(jsBody), "expected compressed JS to be smaller than raw")

	tests := []struct {
		name           string
		method         string
		path           string
		acceptEncoding string
		ifNoneMatch    string
		wantCode       int
		wantEncoding   string
		wantVary       string
		wantLen        int
		wantRawBody    []byte
		wantDecompress bool
		wantEmptyBody  bool
	}{
		{name: "js_gzip_served", method: http.MethodGet, path: "/console/assets/app-1234.js", acceptEncoding: "gzip, deflate, br", wantCode: http.StatusOK, wantEncoding: "gzip", wantVary: "Accept-Encoding", wantLen: len(jsAsset.GzipData), wantRawBody: jsBody, wantDecompress: true},
		{name: "js_fallback_no_header", method: http.MethodGet, path: "/console/assets/app-1234.js", wantCode: http.StatusOK, wantVary: "Accept-Encoding", wantLen: len(jsBody), wantRawBody: jsBody},
		{name: "js_fallback_deflate", method: http.MethodGet, path: "/console/assets/app-1234.js", acceptEncoding: "deflate", wantCode: http.StatusOK, wantVary: "Accept-Encoding", wantLen: len(jsBody), wantRawBody: jsBody},
		{name: "head_with_gzip", method: http.MethodHead, path: "/console/assets/app-1234.js", acceptEncoding: "gzip", wantCode: http.StatusOK, wantEncoding: "gzip", wantVary: "Accept-Encoding", wantLen: len(jsAsset.GzipData), wantEmptyBody: true},
		{name: "head_without_gzip", method: http.MethodHead, path: "/console/assets/app-1234.js", wantCode: http.StatusOK, wantVary: "Accept-Encoding", wantLen: len(jsBody), wantEmptyBody: true},
		{name: "not_modified_with_gzip", method: http.MethodGet, path: "/console/assets/app-1234.js", acceptEncoding: "gzip", ifNoneMatch: jsAsset.ETag, wantCode: http.StatusNotModified, wantEncoding: "gzip", wantVary: "Accept-Encoding", wantLen: len(jsAsset.GzipData), wantEmptyBody: true},
		{name: "tiny_js_not_compressed", method: http.MethodGet, path: "/console/assets/tiny-1234.js", acceptEncoding: "gzip", wantCode: http.StatusOK, wantLen: len(tinyJSBody), wantRawBody: tinyJSBody},
		{name: "png_not_compressed", method: http.MethodGet, path: "/console/assets/image-1234.png", acceptEncoding: "gzip", wantCode: http.StatusOK, wantLen: len(pngBody), wantRawBody: pngBody},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			if tc.acceptEncoding != "" {
				req.Header.Set("Accept-Encoding", tc.acceptEncoding)
			}
			if tc.ifNoneMatch != "" {
				req.Header.Set("If-None-Match", tc.ifNoneMatch)
			}
			rec := httptest.NewRecorder()
			reg.ServeHTTP(rec, req)

			require.Equal(t, tc.wantCode, rec.Code, "status")
			assert.Equal(t, tc.wantEncoding, rec.Header().Get("Content-Encoding"), "Content-Encoding")
			assert.Equal(t, tc.wantVary, rec.Header().Get("Vary"), "Vary")
			assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"), "Cache-Control")
			assert.Equal(t, strconv.Itoa(tc.wantLen), rec.Header().Get("Content-Length"), "Content-Length")

			if tc.wantEmptyBody {
				assert.Empty(t, rec.Body.Bytes(), "expected empty body")
				return
			}
			if tc.wantDecompress {
				assertGzipBodyEqual(t, tc.wantRawBody, rec.Body.Bytes())
				return
			}
			assert.Equal(t, tc.wantRawBody, rec.Body.Bytes(), "body")
		})
	}
}

func TestAssetRegistry_GzipExtensions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		assetPath string
		reqPath   string
		body      []byte
		wantCache string
	}{
		{name: "css", assetPath: "assets/app-1234.css", reqPath: "/assets/app-1234.css", body: []byte(strings.Repeat(":root{color-scheme:dark;margin:0;padding:0;}", 20)), wantCache: "public, max-age=31536000, immutable"},
		{name: "html", assetPath: "index.html", reqPath: "/console/", body: []byte(strings.Repeat(`<div class="panel"><span>Aerial Console</span></div>`, 15)), wantCache: "no-cache, must-revalidate"},
		{name: "svg", assetPath: "logo.svg", reqPath: "/logo.svg", body: []byte(strings.Repeat(`<path d="M0 0 L10 10 L20 0 Z"/>`, 20)), wantCache: "no-cache, must-revalidate"},
		{name: "json", assetPath: "data.json", reqPath: "/data.json", body: []byte(strings.Repeat(`{"key":"value","enabled":true},`, 20)), wantCache: "no-cache, must-revalidate"},
		{name: "webmanifest", assetPath: "manifest.webmanifest", reqPath: "/manifest.webmanifest", body: []byte(strings.Repeat(`{"name":"Aerial Console"},`, 20)), wantCache: "no-cache, must-revalidate"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg, err := NewAssetRegistry(fstest.MapFS{tc.assetPath: {Data: tc.body}})
			require.NoError(t, err, "NewAssetRegistry failed")

			req := httptest.NewRequest(http.MethodGet, tc.reqPath, http.NoBody)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			reg.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, "status")
			assert.Equal(t, "gzip", rec.Header().Get("Content-Encoding"), "Content-Encoding")
			assert.Equal(t, "Accept-Encoding", rec.Header().Get("Vary"), "Vary")
			assert.Equal(t, tc.wantCache, rec.Header().Get("Cache-Control"), "Cache-Control")
			assert.Less(t, rec.Body.Len(), len(tc.body), "expected gzip response smaller than raw")
			assertGzipBodyEqual(t, tc.body, rec.Body.Bytes())
		})
	}
}

func assertGzipBodyEqual(t *testing.T, want, compressed []byte) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	require.NoError(t, err, "gzip.NewReader")
	got, err := io.ReadAll(zr)
	require.NoError(t, err, "reading gzip body")
	require.NoError(t, zr.Close(), "closing gzip reader")
	assert.Equal(t, want, got, "decompressed body")
}
