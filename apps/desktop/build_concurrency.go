package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
)

func (s *DesktopService) buildConcurrencyHTTPClient() *http.Client {
	transport := http.RoundTripper(&http.Transport{})
	if s.httpClient != nil && s.httpClient.Transport != nil {
		transport = s.httpClient.Transport
	}
	return &http.Client{
		Transport: transport,
		Timeout:   buildConcurrencyTimeout,
	}
}

func (s *DesktopService) resolveWizardOrigin(ctx context.Context) (*url.URL, error) {
	rawURL, err := s.driver.ReadWizardURL(ctx)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, oops.In(errDomain).New("invalid setup wizard URL")
	}
	return &url.URL{
		Scheme: parsed.Scheme,
		Host:   parsed.Host,
	}, nil
}

// GetBuildConcurrency fetches per-build max parallel chunk concurrency on-demand from setup-wizard.
// The GET/PUT /api/settings/build-concurrency handler lives in services/setup-wizard (shipped in
// sibling PR #3938); 404/502/503 responses intentionally degrade to Available: false for older VMs.
func (s *DesktopService) GetBuildConcurrency(ctx context.Context) (BuildConcurrencySettings, error) {
	reqCtx, cancel := context.WithTimeout(ctx, buildConcurrencyTimeout)
	defer cancel()

	st, err := s.driver.Status(reqCtx)
	if err != nil || st.State != vm.VMStateRunning {
		return BuildConcurrencySettings{Available: false}, nil
	}

	origin, err := s.resolveWizardOrigin(reqCtx)
	if err != nil {
		return BuildConcurrencySettings{Available: false}, nil
	}
	endpoint := (&url.URL{
		Scheme: origin.Scheme,
		Host:   origin.Host,
		Path:   "/api/settings/build-concurrency",
	}).String()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return BuildConcurrencySettings{Available: false}, nil
	}
	resp, err := s.buildConcurrencyHTTPClient().Do(req)
	if err != nil {
		return BuildConcurrencySettings{Available: false}, nil
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable {
		return BuildConcurrencySettings{Available: false}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return BuildConcurrencySettings{Available: false}, nil
	}
	var payload BuildConcurrencySettings
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return BuildConcurrencySettings{Available: false}, nil
	}
	payload.Available = true
	return payload, nil
}

// SetBuildConcurrency persists per-build max parallel chunk concurrency via setup-wizard.
func (s *DesktopService) SetBuildConcurrency(ctx context.Context, maxActiveChunks int) (BuildConcurrencySettings, error) {
	if maxActiveChunks < minBuildConcurrency || maxActiveChunks > maxBuildConcurrency {
		return BuildConcurrencySettings{}, oops.In(errDomain).
			With("max_active_chunks", maxActiveChunks).
			Errorf("max_active_chunks %d must be between %d and %d", maxActiveChunks, minBuildConcurrency, maxBuildConcurrency)
	}
	reqCtx, cancel := context.WithTimeout(ctx, buildConcurrencyTimeout)
	defer cancel()

	origin, err := s.resolveWizardOrigin(reqCtx)
	if err != nil {
		return BuildConcurrencySettings{}, oops.In(errDomain).Wrapf(err, "resolve setup wizard URL for build concurrency")
	}
	endpoint := (&url.URL{
		Scheme: origin.Scheme,
		Host:   origin.Host,
		Path:   "/api/settings/build-concurrency",
	}).String()

	body, err := json.Marshal(map[string]int{"max_active_chunks": maxActiveChunks})
	if err != nil {
		return BuildConcurrencySettings{}, oops.In(errDomain).Wrapf(err, "marshal build concurrency payload")
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return BuildConcurrencySettings{}, oops.In(errDomain).Wrapf(err, "create build concurrency request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", origin.String())

	resp, err := s.buildConcurrencyHTTPClient().Do(req)
	if err != nil {
		return BuildConcurrencySettings{}, oops.In(errDomain).Wrapf(err, "update build concurrency")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return BuildConcurrencySettings{}, oops.In(errDomain).
			With("status_code", resp.StatusCode).
			Errorf("update build concurrency failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	var payload BuildConcurrencySettings
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return BuildConcurrencySettings{}, oops.In(errDomain).Wrapf(err, "decode build concurrency response")
	}
	if payload.MaxActiveChunks == 0 {
		payload.MaxActiveChunks = maxActiveChunks
	}
	if payload.Min == 0 {
		payload.Min = minBuildConcurrency
	}
	if payload.Max == 0 {
		payload.Max = maxBuildConcurrency
	}
	payload.Available = true
	return payload, nil
}
