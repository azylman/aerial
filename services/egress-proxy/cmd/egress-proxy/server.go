package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/samber/oops"
	"golang.org/x/sync/errgroup"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/egressscan"
	"github.com/azylman/aerial/services/eri/pkg/githubproxy"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

const (
	errDomain = "egress-proxy"

	// DefaultProxyPort is the default listening port for secret-bearing egress proxy routes.
	DefaultProxyPort = "4029"
	// DefaultAdminPort is the default listening port for health, metrics, coverage, and reload routes.
	DefaultAdminPort = "4031"
	// RedactPath is the HTTP path for outbound text secret redaction.
	RedactPath = "/internal/guard/redact"

	maxRedactRequestBytes = 32 << 20
	readHeaderTimeout     = 10 * time.Second
	shutdownTimeout       = 5 * time.Second
)

// ServerConfig holds listening ports for the egress-proxy service.
type ServerConfig struct {
	ProxyPort string
	AdminPort string
}

// LoadServerConfig resolves egress-proxy listening ports from getenv with defaults.
func LoadServerConfig(getenv func(string) string) ServerConfig {
	proxyPort := strings.TrimSpace(getenv("PROXY_PORT"))
	if proxyPort == "" {
		proxyPort = DefaultProxyPort
	}
	adminPort := strings.TrimSpace(getenv("ADMIN_PORT"))
	if adminPort == "" {
		adminPort = DefaultAdminPort
	}
	return ServerConfig{
		ProxyPort: proxyPort,
		AdminPort: adminPort,
	}
}

type redactRequest struct {
	Text string `json:"text"`
}

type redactResponse struct {
	Text string `json:"text"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{"error": msg})
}

// RedactHandler scrubs registered sensitive tokens from a JSON payload's text field.
// It fails closed with 503 Service Unavailable when no sensitive tokens are registered.
func RedactHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRedactRequestBytes))
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		var req redactRequest
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json payload")
			return
		}
		if sanitizer.SensitiveTokenCount() == 0 {
			writeError(w, http.StatusServiceUnavailable, "no registered secret values loaded")
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, redactResponse{
			Text: sanitizer.SanitizeString(req.Text),
		})
	})
}

// NewProxyMux builds the HTTP mux for the secret-bearing egress proxy listener.
func NewProxyMux(appCfg *config.Config, getenv func(string) string) *http.ServeMux {
	if getenv == nil {
		getenv = os.Getenv
	}
	mux := http.NewServeMux()
	mux.Handle(githubproxy.APIPrefix, githubproxy.APIHandler(appCfg))
	mux.Handle(githubproxy.GitPrefix, githubproxy.GitHandler(appCfg))
	mux.Handle(githubproxy.GHCRTokenPrefix, githubproxy.GHCRTokenHandler(appCfg))
	mux.Handle(githubproxy.GHCRTokenPrefix+"/", githubproxy.GHCRTokenHandler(appCfg))
	mux.Handle(githubproxy.MCPPrefix, githubproxy.MCPHandler(appCfg))
	mux.Handle(githubproxy.MCPPrefix+"/", githubproxy.MCPHandler(appCfg))
	mux.Handle("POST "+egressscan.Path, egressscan.Handler(appCfg, getenv))
	mux.Handle("POST "+RedactPath, RedactHandler())
	return mux
}

// NewAdminMux builds the HTTP mux for health, metrics, coverage flush, and loopback-only reload.
func NewAdminMux(trigger *bootstrap.ReloadTrigger) *http.ServeMux {
	mux := http.NewServeMux()
	healthHandler := func(w http.ResponseWriter, _ *http.Request) {
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/healthz", healthHandler)
	mux.Handle("/metrics", metrics.Handler())
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("egress-proxy"))
	if trigger != nil {
		mux.Handle("POST /-/reload", httpkit.LoopbackOnly(bootstrap.GitSyncReloadHandler(trigger)))
	}
	return mux
}

// Run starts the proxy and admin HTTP servers and blocks until ctx is cancelled or a server fails.
// Callers may supply pre-bound listeners for testing; nil listeners bind to ServerConfig ports.
func Run(ctx context.Context, cfg ServerConfig, appCfg *config.Config, proxyLn, adminLn net.Listener) error {
	config.RegisterConfigTokens(appCfg)

	runCtx, cancelRun := context.WithCancel(ctx)
	reloadFn := bootstrap.CreateReloadConfigFunc(appCfg)
	reloadTrigger := bootstrap.NewReloadTrigger(runCtx, reloadFn)
	defer func() { <-reloadTrigger.Done() }()
	defer cancelRun()

	var lc net.ListenConfig
	if proxyLn == nil {
		var err error
		proxyLn, err = lc.Listen(runCtx, "tcp", ":"+cfg.ProxyPort)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "listen proxy :%s", cfg.ProxyPort)
		}
	}
	if adminLn == nil {
		var err error
		adminLn, err = lc.Listen(runCtx, "tcp", ":"+cfg.AdminPort)
		if err != nil {
			if closeErr := proxyLn.Close(); closeErr != nil {
				log.Printf("[egress-proxy] close proxy listener: %v", closeErr)
			}
			return oops.In(errDomain).Wrapf(err, "listen admin :%s", cfg.AdminPort)
		}
	}

	proxySrv := &http.Server{
		Handler:           NewProxyMux(appCfg, os.Getenv),
		ReadHeaderTimeout: readHeaderTimeout,
	}
	adminSrv := &http.Server{
		Handler:           NewAdminMux(reloadTrigger),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	g, gCtx := errgroup.WithContext(runCtx)
	g.Go(func() error {
		log.Printf("[egress-proxy] proxy listening on %s", proxyLn.Addr())
		if err := proxySrv.Serve(proxyLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(err, "proxy server")
		}
		return nil
	})
	g.Go(func() error {
		log.Printf("[egress-proxy] admin listening on %s", adminLn.Addr())
		if err := adminSrv.Serve(adminLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(err, "admin server")
		}
		return nil
	})
	g.Go(func() error {
		<-gCtx.Done()
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(gCtx), shutdownTimeout)
		defer cancel()
		return errors.Join(proxySrv.Shutdown(shutCtx), adminSrv.Shutdown(shutCtx))
	})

	return g.Wait()
}
