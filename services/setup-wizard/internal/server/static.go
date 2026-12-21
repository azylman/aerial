package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

func (s *Server) staticHandler() http.Handler {
	if s.deps.StaticFS == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.NotFound(w, nil)
		})
	}
	indexData, indexErr := fs.ReadFile(s.deps.StaticFS, "index.html")
	var indexETag string
	if indexErr == nil {
		sum := sha256.Sum256(indexData)
		indexETag = `"` + hex.EncodeToString(sum[:]) + `"`
	}
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		if indexErr != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", indexETag)
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && etagMatches(r.Header.Get("If-None-Match"), indexETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		if _, writeErr := w.Write(indexData); writeErr != nil {
			return
		}
	}

	fileServer := http.FileServer(http.FS(s.deps.StaticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "index.html" {
			serveIndex(w, r)
			return
		}
		if f, err := s.deps.StaticFS.Open(clean); err == nil {
			info, statErr := f.Stat()
			if closeErr := f.Close(); closeErr != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if statErr == nil && info.IsDir() {
				serveIndex(w, r)
				return
			}
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// SPA fallback to index.html.
		serveIndex(w, r)
	})
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	for part := range strings.SplitSeq(ifNoneMatch, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" || candidate == etag || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}
