// Package restatekit provides Restate Admin API deployment registration,
// embedded h2c server lifecycle management, and OpenTelemetry span bridging.
package restatekit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

const (
	errDomain                     = "pkg.restatekit"
	maxAdminErrorBodyBytes        = 1024
	defaultRegisterInitialBackoff = time.Second
	defaultRegisterMaxBackoff     = 30 * time.Second
	defaultRegisterAttemptTimeout = 10 * time.Second
)

// RegisterRetryOptions configures RegisterDeploymentWithRetry. Zero values use defaults
// (1s initial backoff, 30s max backoff, 10s per-attempt timeout).
type RegisterRetryOptions struct {
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	AttemptTimeout time.Duration
	OnError        func(err error, nextBackoff time.Duration)
}

// RegisterDeploymentWithRetry calls RegisterDeployment with doubling backoff until it succeeds
// or ctx is cancelled. It returns nil immediately when adminURL or advertiseURL is blank.
func RegisterDeploymentWithRetry(ctx context.Context, client *http.Client, adminURL, advertiseURL string, opts RegisterRetryOptions) error {
	backoff := opts.InitialBackoff
	if backoff <= 0 {
		backoff = defaultRegisterInitialBackoff
	}
	maxBackoff := opts.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = defaultRegisterMaxBackoff
	}
	attemptTimeout := opts.AttemptTimeout
	if attemptTimeout <= 0 {
		attemptTimeout = defaultRegisterAttemptTimeout
	}
	for {
		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		err := RegisterDeployment(attemptCtx, client, adminURL, advertiseURL)
		cancel()
		if err == nil {
			return nil
		}
		if opts.OnError != nil {
			opts.OnError(err, backoff)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(2*backoff, maxBackoff)
	}
}

// RegisterDeployment registers advertiseURL with the Restate admin deployments endpoint.
func RegisterDeployment(ctx context.Context, client *http.Client, adminURL, advertiseURL string) error {
	cleanAdmin := strings.TrimRight(strings.TrimSpace(adminURL), "/")
	cleanAdv := strings.TrimSpace(advertiseURL)
	if cleanAdmin == "" || cleanAdv == "" {
		return nil
	}
	endpoint := cleanAdmin + "/deployments"
	raw, err := json.Marshal(struct {
		URI   string `json:"uri"`
		Force bool   `json:"force"`
	}{
		URI:   cleanAdv,
		Force: true,
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "register restate deployment")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "register restate deployment")
	}
	req.Header.Set("Content-Type", "application/json")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "register restate deployment")
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxAdminErrorBodyBytes))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "register restate deployment")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := parseAdminErrorDetail(respBody)
		if detail != "" {
			detail = ": " + detail
		}
		return oops.In(errDomain).Errorf("restate admin /deployments returned %d%s", resp.StatusCode, detail)
	}
	return nil
}

func parseAdminErrorDetail(body []byte) string {
	var envelope struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		if msg := strings.TrimSpace(envelope.Message); msg != "" {
			return msg
		}
		if errMsg := strings.TrimSpace(envelope.Error); errMsg != "" {
			return errMsg
		}
	}
	return string(body)
}

// StartServer initializes and starts an unencrypted HTTP/2 (h2c) listener for Restate services.
// It sets up graceful shutdown on ctx cancellation and serves requests in the background.
func StartServer(ctx context.Context, addr string, handler http.Handler) (net.Listener, *http.Server, <-chan error, error) {
	cleanAddr := strings.TrimSpace(addr)
	if cleanAddr == "" {
		cleanAddr = ":9080"
	}
	if !strings.Contains(cleanAddr, ":") {
		cleanAddr = ":" + cleanAddr
	}

	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	srv := &http.Server{
		Addr:              cleanAddr,
		Handler:           handler,
		Protocols:         &protocols,
		ReadHeaderTimeout: 10 * time.Second,
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cleanAddr)
	if err != nil {
		return nil, nil, nil, oops.In(errDomain).Wrapf(err, "listen on %s", cleanAddr)
	}

	errChan := make(chan error, 1)
	serveDone := make(chan struct{})

	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if shutErr := srv.Shutdown(shutdownCtx); shutErr != nil && !errors.Is(shutErr, http.ErrServerClosed) {
					log.Printf("[restatekit] server shutdown notice: %v", shutErr)
				}
			case <-serveDone:
			}
		}()
	}

	go func() {
		defer close(serveDone)
		if sErr := srv.Serve(ln); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
			errChan <- sErr
		}
		close(errChan)
	}()

	return ln, srv, errChan, nil
}
