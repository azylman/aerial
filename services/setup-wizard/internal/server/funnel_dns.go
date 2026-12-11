package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"
)

const (
	defaultDoHResolveURL       = "https://dns.google/resolve"
	funnelDNSServerDialTimeout = 750 * time.Millisecond
	defaultDirectDNSTimeout    = 750 * time.Millisecond
	maxDoHBodyBytes            = 64 << 10
	dohRecordTypeA             = 1
	dohRecordTypeAAAA          = 28
	dohStatusNoError           = 0
	dohStatusNXDomain          = 3
)

var defaultPublicDNSServers = []string{
	"1.1.1.1:53",
	"8.8.8.8:53",
}

type dohResponse struct {
	Status int         `json:"Status"`
	Answer []dohAnswer `json:"Answer"`
}

type dohAnswer struct {
	Type int    `json:"type"`
	Data string `json:"data"`
}

// NewPublicFunnelLookup returns a host lookup function that resolves Tailscale
// Funnel FQDNs against public DNS servers (1.1.1.1 and 8.8.8.8) to bypass
// split-horizon MagicDNS, falling back to DNS-over-HTTPS when direct port 53
// egress is unavailable.
func NewPublicFunnelLookup(httpClient *http.Client) func(ctx context.Context, host string) ([]string, error) {
	return newPublicFunnelLookup(httpClient, defaultPublicDNSServers, defaultDoHResolveURL, defaultDirectDNSTimeout, lookupHostViaDNSServer)
}

func newPublicFunnelLookup(
	httpClient *http.Client,
	dnsServers []string,
	dohURL string,
	serverTimeout time.Duration,
	lookupWithServer func(ctx context.Context, serverAddr, host string) ([]string, error),
) func(ctx context.Context, host string) ([]string, error) {
	hc := httpClient
	if hc == nil {
		hc = &http.Client{
			Transport: &http.Transport{},
			Timeout:   funnelDNSLookupTimeout,
		}
	}
	if serverTimeout <= 0 {
		serverTimeout = defaultDirectDNSTimeout
	}
	if lookupWithServer == nil {
		lookupWithServer = lookupHostViaDNSServer
	}

	return func(ctx context.Context, host string) ([]string, error) {
		trimmed := strings.TrimSpace(host)
		if trimmed == "" {
			return nil, oops.In(errDomain).New("funnel host is required")
		}

		for _, srv := range dnsServers {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			srvCtx, cancel := context.WithTimeout(ctx, serverTimeout)
			addrs, err := lookupWithServer(srvCtx, srv, trimmed)
			cancel()
			if err == nil {
				return addrs, nil
			}
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
				return nil, err
			}
		}

		return lookupFunnelHostDoH(ctx, hc, dohURL, trimmed)
	}
}

func lookupHostViaDNSServer(ctx context.Context, serverAddr, host string) ([]string, error) {
	dialer := &net.Dialer{Timeout: funnelDNSServerDialTimeout}
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(dialCtx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(dialCtx, network, serverAddr)
		},
	}
	return resolver.LookupHost(ctx, host)
}

func lookupFunnelHostDoH(ctx context.Context, httpClient *http.Client, dohURL, host string) ([]string, error) {
	ips, found, err := queryDoHRecord(ctx, httpClient, dohURL, host, "A")
	if err != nil {
		return nil, err
	}
	if found {
		return ips, nil
	}

	ips, found, err = queryDoHRecord(ctx, httpClient, dohURL, host, "AAAA")
	if err != nil {
		return nil, err
	}
	if found {
		return ips, nil
	}

	return nil, &net.DNSError{
		Name:       host,
		Err:        "no such host",
		IsNotFound: true,
	}
}

func queryDoHRecord(ctx context.Context, httpClient *http.Client, dohURL, host, recordType string) ([]string, bool, error) {
	reqURL := dohURL + "?name=" + url.QueryEscape(host) + "&type=" + url.QueryEscape(recordType)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, http.NoBody)
	if err != nil {
		return nil, false, oops.In(errDomain).With("host", host).Wrapf(err, "build doh request")
	}
	req.Header.Set("Accept", "application/dns-json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, false, oops.In(errDomain).With("host", host).Wrapf(err, "doh lookup failed")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, false, oops.In(errDomain).
			With("host", host).
			With("status_code", resp.StatusCode).
			Errorf("doh lookup returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDoHBodyBytes+1))
	if err != nil {
		return nil, false, oops.In(errDomain).With("host", host).Wrapf(err, "read doh response")
	}
	if len(body) > maxDoHBodyBytes {
		return nil, false, oops.In(errDomain).With("host", host).New("doh response exceeds size limit")
	}

	var payload dohResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, false, oops.In(errDomain).With("host", host).Wrapf(err, "decode doh response")
	}

	switch payload.Status {
	case dohStatusNXDomain:
		return nil, false, &net.DNSError{
			Name:       host,
			Err:        "no such host",
			IsNotFound: true,
		}
	case dohStatusNoError:
		var ips []string
		for _, ans := range payload.Answer {
			if ans.Type != dohRecordTypeA && ans.Type != dohRecordTypeAAAA {
				continue
			}
			trimmedIP := strings.TrimSpace(ans.Data)
			if ip, parseErr := netip.ParseAddr(trimmedIP); parseErr == nil && ip.IsValid() {
				ips = append(ips, ip.String())
			}
		}
		if len(ips) > 0 {
			return ips, true, nil
		}
		return nil, false, nil
	default:
		return nil, false, oops.In(errDomain).
			With("host", host).
			With("doh_status", payload.Status).
			Errorf("doh lookup returned DNS status %d", payload.Status)
	}
}
