package mcp

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTraceProxy_ShouldInjectBearer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		allowedHosts []string
		rawURL       string
		nilURL       bool
		want         bool
	}{
		{name: "nil url returns false", nilURL: true, want: false},
		{name: "empty hostname returns false", rawURL: "http:///path", want: false},
		{name: "default config allows cluster internal host", rawURL: "http://coven.aerial/mcp", want: true},
		{name: "default config rejects external host", rawURL: "https://mcp.cloudflare.com/mcp", want: false},
		{
			name:         "custom allowed host matches exact",
			allowedHosts: []string{"custom-upstream.internal"},
			rawURL:       "http://custom-upstream.internal/mcp",
			want:         true,
		},
		{
			name:         "custom allowed host matches wildcard pattern",
			allowedHosts: []string{"*.secure.corp"},
			rawURL:       "http://api.secure.corp/mcp",
			want:         true,
		},
		{
			name:         "custom allowed host rejects non-matching internal host",
			allowedHosts: []string{"custom-upstream.internal"},
			rawURL:       "http://coven.aerial/mcp",
			want:         false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := &TraceProxy{allowedAuthHosts: tc.allowedHosts}
			var u *url.URL
			if !tc.nilURL {
				var err error
				u, err = url.Parse(tc.rawURL)
				require.NoError(t, err, "failed parsing url %q", tc.rawURL)
			}
			got := p.shouldInjectBearer(u)
			assert.Equal(t, tc.want, got)
		})
	}
}
