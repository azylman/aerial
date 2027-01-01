package startpage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/hermetictest"
)

func init() {
	hermetictest.Install()
}

func TestMain(m *testing.M) {
	hermetictest.Main(m)
}

func TestLoadStartpageConfig_FallbackAndErrors(t *testing.T) {
	t.Parallel()

	cfg, err := LoadStartpageConfig("")
	require.NoError(t, err)
	assert.Equal(t, CoreDefaults(), cfg)

	missing := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	cfg, err = LoadStartpageConfig(missing)
	require.NoError(t, err)
	assert.Equal(t, CoreDefaults(), cfg)

	badFile := filepath.Join(t.TempDir(), "bad.yaml")
	require.NoError(t, os.WriteFile(badFile, []byte("groups: [unclosed"), 0o644))
	_, err = LoadStartpageConfig(badFile)
	require.ErrorContains(t, err, "failed to parse YAML")

	dirPath := t.TempDir()
	_, err = LoadStartpageConfig(dirPath)
	require.ErrorContains(t, err, "failed to read config")

	overlayFile := filepath.Join(t.TempDir(), "startpage.yaml")
	yamlBody := `
title: "Homelab"
weather:
  latitude: 37.8044
  longitude: -122.2712
  units: imperial
groups:
  - name: Observability
    hidden: true
  - name: Aerial Core
    columns: 4
    items:
      - name: Uptime Status
        hidden: true
      - name: Aerial Docs
        description: "Updated docs description"
        health_url: "http://docs.example/health"
      - name: Custom App
        href: "https://app.example"
        widget:
          type: json_api
          url: "http://app.example/api"
          secret_ref: "APP_TOKEN"
          refresh_seconds: 30
          headers:
            X-Secret-Header: "never-expose"
          mappings:
            - field: "stats.cpu"
              label: "CPU"
              format: percent
  - name: Homelab
    order: 10
    columns: 2
    items:
      - name: NAS
        href: "http://nas.example"
        description: "Storage array"
bookmarks:
  - name: Dev
    items:
      - name: Repo
        abbr: RP
        href: "https://github.com/example/repo"
        description: "Source code"
`
	require.NoError(t, os.WriteFile(overlayFile, []byte(yamlBody), 0o644))
	merged, err := LoadStartpageConfig(overlayFile)
	require.NoError(t, err)
	assert.Equal(t, "Homelab", merged.Title)
	require.NotNil(t, merged.Weather)
	require.Len(t, merged.Groups, 2)
	assert.Equal(t, "Aerial Core", merged.Groups[0].Name)
	assert.Equal(t, 4, merged.Groups[0].Columns)
	require.Len(t, merged.Groups[0].Items, 3)
	assert.Equal(t, "Updated docs description", merged.Groups[0].Items[1].Description)
	assert.Equal(t, "Custom App", merged.Groups[0].Items[2].Name)
	assert.Equal(t, "Homelab", merged.Groups[1].Name)

	pub := BuildPublicConfig(merged)
	assert.True(t, pub.WeatherEnabled)
	rawJSON, err := json.Marshal(pub)
	require.NoError(t, err)
	jsonStr := string(rawJSON)
	assert.NotContains(t, jsonStr, "APP_TOKEN")
	assert.NotContains(t, jsonStr, "never-expose")
	assert.NotContains(t, jsonStr, "http://app.example/api")
	assert.NotContains(t, jsonStr, "http://docs.example/health")
	assert.Equal(t, "json_api", pub.Groups[0].Items[2].WidgetType)
	assert.Equal(t, 30, pub.Groups[0].Items[2].RefreshSeconds)
	assert.True(t, pub.Groups[0].Items[1].HasHealth)
	require.Len(t, pub.Bookmarks, 1)
	require.Len(t, pub.Bookmarks[0].Items, 1)
	assert.Equal(t, "RP", pub.Bookmarks[0].Items[0].Abbr)
}

func TestMergeConfigs_OverridesAndDuplicateIDs(t *testing.T) {
	t.Parallel()
	warn := 70.0
	crit := 90.0
	base := Config{
		Title: "Base",
		Groups: []GroupConfig{
			{
				Name:    "Core",
				Columns: 2,
				Items: []CardConfig{
					{Name: "HiddenBase", Hidden: true},
					{
						Name: "Svc",
						Href: "/old",
						Widget: &WidgetConfig{
							Type:       WidgetTypeJSONAPI,
							Headers:    map[string]string{"A": "1"},
							Parameters: map[string]string{"p": "1"},
							Mappings:   []FieldMapping{{Field: "x", WarnAbove: &warn, CritAbove: &crit}},
							Templates:  []HATemplate{{Label: "T", Template: "{{ 1 }}"}},
							Subrequests: []SubrequestConfig{
								{Name: "s1", URL: "http://example.invalid", Headers: map[string]string{"H": "V"}},
							},
						},
					},
					{Name: "Dup", Href: "/1"},
					{Name: "Dup!", Href: "/2"},
				},
			},
		},
		Bookmarks: []BookmarkGroupConfig{
			{
				Name: "HiddenBM", Hidden: true,
			},
			{
				Name: "Links",
				Items: []BookmarkItemConfig{
					{Name: "Skip", Hidden: true},
					{Name: "One", Href: "/one"},
					{Name: "Two", Href: "/two"},
				},
			},
		},
	}
	overlay := Config{
		Groups: []GroupConfig{
			{
				Name:  "Core",
				Order: 5,
				Items: []CardConfig{
					{Name: ""},
					{Name: "Svc", Href: "/new", Icon: "svc", Description: "desc", HealthURL: "http://h"},
					{Name: "UnHide", Hidden: true},
					{Name: "UnHide", Href: "/shown"},
				},
			},
			{Name: "TempGroup", Hidden: true},
			{Name: "TempGroup", Items: []CardConfig{{Name: "X", Href: "/x"}}},
			{Name: "Early", Order: -1, Items: []CardConfig{{Name: "E", Href: "/e"}}},
		},
		Bookmarks: []BookmarkGroupConfig{
			{
				Name:  "Links",
				Order: 2,
				Items: []BookmarkItemConfig{
					{Name: ""},
					{Name: "One", Abbr: "1", Href: "/one-new", Icon: "i", Description: "d"},
					{Name: "Two", Hidden: true},
					{Name: "Three", Href: "/three"},
				},
			},
			{Name: "FirstBM", Order: -1, Items: []BookmarkItemConfig{{Name: "F", Href: "/f"}}},
		},
	}
	merged := MergeConfigs(base, overlay)
	require.Len(t, merged.Groups, 3)
	assert.Equal(t, "Early", merged.Groups[0].Name)
	assert.Equal(t, "TempGroup", merged.Groups[1].Name)
	assert.Equal(t, "Core", merged.Groups[2].Name)
	assert.Equal(t, "/new", merged.Groups[2].Items[0].Href)
	assert.Equal(t, "svc", merged.Groups[2].Items[0].Icon)

	// Mutating base slice/map must not mutate merged copy.
	base.Groups[0].Items[1].Widget.Headers["A"] = "mutated"
	assert.Equal(t, "1", merged.Groups[2].Items[0].Widget.Headers["A"])

	pub := BuildPublicConfig(Config{
		Title: "   ",
		Groups: []GroupConfig{
			{Name: "!!!", Items: []CardConfig{{Name: "???"}}},
			{Name: "Core", Items: []CardConfig{{Name: "A-B"}, {Name: "A B"}}},
		},
	})
	assert.Equal(t, "Aerial", pub.Title)
	assert.Equal(t, "group--card", pub.Groups[0].Items[0].ID)
	assert.Equal(t, "core--a-b", pub.Groups[1].Items[0].ID)
	assert.Equal(t, "core--a-b-2", pub.Groups[1].Items[1].ID)

	require.Len(t, merged.Bookmarks, 2)
	assert.Equal(t, "FirstBM", merged.Bookmarks[0].Name)
	assert.Equal(t, "Links", merged.Bookmarks[1].Name)
	require.Len(t, merged.Bookmarks[1].Items, 2)
	assert.Equal(t, "/one-new", merged.Bookmarks[1].Items[0].Href)
	assert.Equal(t, "Three", merged.Bookmarks[1].Items[1].Name)
}

func TestResolveSecret(t *testing.T) {
	t.Parallel()
	lookup := func(k string) string {
		if k == "STARTPAGE_SECRET_HA_TOKEN" {
			return "  secret-val  "
		}
		return ""
	}
	tests := []struct {
		name string
		ref  string
		want string
	}{
		{name: "standard key", ref: "HA_TOKEN", want: "secret-val"},
		{name: "lowercase hyphenated", ref: "ha-token", want: "secret-val"},
		{name: "empty ref", ref: "   ", want: ""},
		{name: "invalid chars blocked", ref: "HA_TOKEN;rm", want: ""},
		{name: "missing env", ref: "UNKNOWN_KEY", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ResolveSecret(lookup, tc.ref))
		})
	}
}

func TestTransformGlanceHTML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "empty", input: "   ", want: ""},
		{
			name:  "structural markup passes through",
			input: `<div class="card"><strong>CPU</strong>: <span>42%</span><br><hr></div>`,
			want:  `<div class="card"><strong>CPU</strong>: <span>42%</span><br/><hr/></div>`,
		},
		{
			name:  "preserves inline styles for grid layout and CSS tokens",
			input: `<div style="display: grid; grid-template-columns: 1fr 1fr 1fr;"><span style="margin-left: auto; background-color: var(--color-positive);">ok</span></div>`,
			want:  `<div style="display: grid; grid-template-columns: 1fr 1fr 1fr;"><span style="margin-left: auto; background-color: var(--color-positive);">ok</span></div>`,
		},
		{
			name:  "preserves svg namespace camelCase viewBox and nested elements",
			input: `<svg class="monitor-site-icon flat-icon" viewBox="0 0 24 24" fill="var(--color-positive)"><defs><linearGradient id="g"><stop offset="0%"/></linearGradient></defs><path d="M12 0"/></svg>`,
			want:  `<svg class="monitor-site-icon flat-icon" viewBox="0 0 24 24" fill="var(--color-positive)"><defs><linearGradient id="g"><stop offset="0%"></stop></linearGradient></defs><path d="M12 0"></path></svg>`,
		},
		{
			name:  "preserves template tags like section and style",
			input: `<section><style>.x{color:red}</style><p>hello</p></section>`,
			want:  `<section><style>.x{color:red}</style><p>hello</p></section>`,
		},
		{
			name:  "anchor target blank injects or replaces rel",
			input: `<a href="https://example.com" target="_blank">ext</a><a href="https://example.com" target="_blank" rel="nofollow">rep</a><a href="/console/" target="_self">rel</a>`,
			want:  `<a href="https://example.com" target="_blank" rel="noopener noreferrer">ext</a><a href="https://example.com" rel="noopener noreferrer" target="_blank">rep</a><a href="/console/" target="_self">rel</a>`,
		},
		{
			name:  "preserves table attributes and image attributes verbatim",
			input: `<table><thead><tr><th colspan="2">H</th></tr></thead><tbody><tr><td><img src="https://cdn.example/a.png" alt="a" width="16" loading="lazy"/></td></tr></tbody></table>`,
			want:  `<table><thead><tr><th colspan="2">H</th></tr></thead><tbody><tr><td><img src="https://cdn.example/a.png" alt="a" width="16" loading="lazy"/></td></tr></tbody></table>`,
		},
		{
			name:  "trims indentation-only newlines outside pre and code",
			input: "<div>\n  <span>a</span>\n  <pre>\n  keep\n</pre>\n  <code>\n  c\n</code>\n</div>",
			want:  "<div><span>a</span><pre>  keep\n</pre><code>\n  c\n</code></div>",
		},
		{
			name:  "drops data-popover-html subtrees case-insensitively",
			input: `<div>keep<div data-popover-html><p>secret hover</p><span>nested</span></div><div DATA-POPOVER-HTML="1"><p>also dropped</p></div></div>`,
			want:  `<div>keep</div>`,
		},
		{
			name:  "allows details and summary elements",
			input: `<details class="glance-collapse"><summary class="color-subdue size-h6">More</summary><p>body</p></details>`,
			want:  `<details class="glance-collapse"><summary class="color-subdue size-h6">More</summary><p>body</p></details>`,
		},
		{
			name:  "collapses ul with data-collapse-after when li count exceeds limit",
			input: `<ul class="list" data-collapse-after="2"><li>one</li><li>two</li><li>three</li><li>four</li><li>five</li></ul>`,
			want:  `<ul class="list"><li>one</li><li>two</li></ul><details class="glance-collapse"><summary class="color-subdue size-h6">Show 3 more</summary><ul class="list"><li>three</li><li>four</li><li>five</li></ul></details>`,
		},
		{
			name:  "collapses ol with data-collapse-after when li count exceeds limit",
			input: `<ol class="list" DATA-COLLAPSE-AFTER="1"><li>first</li><li>second</li></ol>`,
			want:  `<ol class="list"><li>first</li></ol><details class="glance-collapse"><summary class="color-subdue size-h6">Show 1 more</summary><ol class="list"><li>second</li></ol></details>`,
		},
		{
			name:  "preserves non-li children when collapsing overflow list",
			input: `<ul data-collapse-after="1">intro<li>a</li><li>b</li>outro</ul>`,
			want:  `<ul>intro<li>a</li></ul><details class="glance-collapse"><summary class="color-subdue size-h6">Show 1 more</summary><ul><li>b</li>outro</ul></details>`,
		},
		{
			name:  "keeps list intact when within data-collapse-after or invalid value",
			input: `<ul data-collapse-after="3"><li>a</li><li>b</li></ul><ul data-collapse-after="0"><li>c</li><li>d</li></ul><ul data-collapse-after="abc"><li>e</li></ul>`,
			want:  `<ul><li>a</li><li>b</li></ul><ul data-collapse-after="0"><li>c</li><li>d</li></ul><ul data-collapse-after="abc"><li>e</li></ul>`,
		},
		{
			name:  "allows raw HTML over 64 KiB when dropped popovers bring transformed output under 64 KiB",
			input: `<div>ok` + strings.Repeat(`<div data-popover-html>`+strings.Repeat("p", 1000)+`</div>`, 80) + `</div>`,
			want:  `<div>ok</div>`,
		},
		{
			name:    "rejects transformed output exceeding 64 KiB",
			input:   strings.Repeat("a", maxGlanceHTMLBytes+1),
			wantErr: "transformed HTML exceeds 65536 byte limit",
		},
		{
			name:    "rejects raw input exceeding 256 KiB",
			input:   strings.Repeat("a", maxGlanceRawHTMLBytes+1),
			wantErr: "rendered HTML exceeds 262144 byte limit",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := TransformGlanceHTML(tc.input)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAdapters_RedirectStripAndBodyLimit(t *testing.T) {
	t.Parallel()

	var (
		mu         sync.Mutex
		gotAuths   []string
		gotCookies []string
	)
	var targetSrv *httptest.Server
	targetSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuths = append(gotAuths, r.Header.Get("Authorization"))
		gotCookies = append(gotCookies, r.Header.Get("Cookie"))
		mu.Unlock()
		if r.URL.Path == "/hop1" {
			// Same-origin second hop on B after A -> B must still strip headers.
			http.Redirect(w, r, targetSrv.URL+"/hop2", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(targetSrv.Close)

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same1" {
			http.Redirect(w, r, "/same2", http.StatusFound)
			return
		}
		if r.URL.Path == "/same2" {
			_, _ = w.Write([]byte(`{"auth":"` + r.Header.Get("Authorization") + `"}`))
			return
		}
		http.Redirect(w, r, targetSrv.URL+"/hop1", http.StatusFound)
	}))
	t.Cleanup(redirectSrv.Close)

	client := newGuardedClient(newGuardedTransport(false), nil)
	t.Cleanup(client.CloseIdleConnections)

	code, data, err := doLimitedRequest(context.Background(), client, http.MethodGet, redirectSrv.URL, http.NoBody, map[string]string{
		"Cookie": "sid=secret",
	}, "top-secret-token")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"ok":true}`, string(data))
	require.Len(t, gotAuths, 2)
	assert.Empty(t, gotAuths[0], "Authorization must be stripped on hop 1 A->B")
	assert.Empty(t, gotAuths[1], "Authorization must stay stripped on hop 2 B->B")
	assert.Empty(t, gotCookies[0], "Cookie must be stripped on hop 1 A->B")
	assert.Empty(t, gotCookies[1], "Cookie must stay stripped on hop 2 B->B")

	code, data, err = doLimitedRequest(context.Background(), client, http.MethodGet, redirectSrv.URL+"/same1", http.NoBody, nil, "same-origin-token")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"auth":"Bearer same-origin-token"}`, string(data))

	oversizeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", int(maxResponseBodyBytes)+10)))
	}))
	t.Cleanup(oversizeSrv.Close)

	_, _, err = doLimitedRequest(context.Background(), client, http.MethodGet, oversizeSrv.URL, http.NoBody, nil, "")
	require.ErrorContains(t, err, "exceeded")

	loopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	t.Cleanup(loopSrv.Close)
	_, _, err = doLimitedRequest(context.Background(), client, http.MethodGet, loopSrv.URL, http.NoBody, nil, "")
	require.ErrorContains(t, err, "stopped after")
}

func TestAdapters_JSONAPIAndHealthAndHAAndWeather(t *testing.T) {
	t.Parallel()
	warn := 70.0
	crit := 90.0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			assert.Equal(t, "Bearer json-secret", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"stats":{"cpu":92.4,"mem_bytes":2147483648,"items":[{"name":"ok-node"}],"updated":"2026-12-27T10:15:00Z","count":7,"large_count":1500000}}`))
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/health-large":
			_, _ = w.Write([]byte(strings.Repeat("x", int(maxResponseBodyBytes)+64)))
		case "/health-down":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/api/template":
			assert.Equal(t, "Bearer ha-secret", r.Header.Get("Authorization"))
			var body struct {
				Template string `json:"template"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			if strings.Contains(body.Template, "temp") {
				_, _ = w.Write([]byte("71.5"))
				return
			}
			_, _ = w.Write([]byte("armed"))
		case "/v1/forecast":
			assert.Equal(t, "fahrenheit", r.URL.Query().Get("temperature_unit"))
			_, _ = w.Write([]byte(`{"current":{"temperature_2m":64.2,"apparent_temperature":62.0,"weather_code":2,"wind_speed_10m":8.5},"daily":{"temperature_2m_max":[68.0],"temperature_2m_min":[51.0]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	jsonRes, err := fetchJSONAPI(context.Background(), client, WidgetConfig{
		Type: WidgetTypeJSONAPI,
		URL:  srv.URL + "/json",
		Mappings: []FieldMapping{
			{Field: "stats.cpu", Label: "CPU", Format: "percent", WarnAbove: &warn, CritAbove: &crit},
			{Field: "stats.mem_bytes", Label: "Mem", Format: "bytes"},
			{Field: "stats.items[0].name", Label: "Node", Format: "text"},
			{Field: "stats.updated", Label: "DateShort", Format: "date", DateStyle: "short"},
			{Field: "stats.updated", Label: "DateMed", Format: "date", DateStyle: "medium"},
			{Field: "stats.count", Label: "Count", Format: "number", Unit: "nodes"},
			{Field: "stats.missing", Label: "", Format: "text"},
			{Field: "stats.large_count", Label: "Large", Format: "text"},
		},
	}, "json-secret")
	require.NoError(t, err)
	assert.Equal(t, "ok", jsonRes.Status)
	require.Len(t, jsonRes.Rows, 8)
	assert.Equal(t, WidgetRow{Label: "CPU", Value: "92.4%", Tone: "crit"}, jsonRes.Rows[0])
	assert.Equal(t, WidgetRow{Label: "Mem", Value: "2.0 GiB"}, jsonRes.Rows[1])
	assert.Equal(t, WidgetRow{Label: "Node", Value: "ok-node"}, jsonRes.Rows[2])
	assert.Equal(t, "Dec 27", jsonRes.Rows[3].Value)
	assert.Equal(t, "Dec 27, 2026 10:15", jsonRes.Rows[4].Value)
	assert.Equal(t, "7 nodes", jsonRes.Rows[5].Value)
	assert.Equal(t, WidgetRow{Label: "stats.missing", Value: "—"}, jsonRes.Rows[6])
	assert.Equal(t, WidgetRow{Label: "Large", Value: "1500000"}, jsonRes.Rows[7])

	hr, err := probeHealth(context.Background(), client, srv.URL+"/health")
	require.NoError(t, err)
	assert.Equal(t, "up", hr.Status)
	hrLarge, err := probeHealth(context.Background(), client, srv.URL+"/health-large")
	require.NoError(t, err)
	assert.Equal(t, "up", hrLarge.Status)
	hrDown, err := probeHealth(context.Background(), client, srv.URL+"/health-down")
	require.NoError(t, err)
	assert.Equal(t, "down", hrDown.Status)
	hrBad, err := probeHealth(context.Background(), client, "not-a-url")
	require.Error(t, err)
	assert.Equal(t, "down", hrBad.Status)

	haRes, err := fetchHomeAssistant(context.Background(), client, WidgetConfig{
		Type: WidgetTypeHomeAssistant,
		URL:  srv.URL,
		Templates: []HATemplate{
			{Label: "Temp", Template: "{{ states('sensor.temp') }}", Unit: "F"},
			{Label: "Alarm", Template: "{{ states('alarm_control_panel.home') }}"},
		},
	}, "ha-secret")
	require.NoError(t, err)
	assert.Equal(t, []WidgetRow{{Label: "Temp", Value: "71.5 F"}, {Label: "Alarm", Value: "armed"}}, haRes.Rows)

	weather, err := fetchWeather(context.Background(), client, srv.URL, WeatherConfig{
		Latitude:  37.8044,
		Longitude: -122.2712,
		Units:     "imperial",
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", weather.Status)
	assert.Equal(t, "Partly Cloudy", weather.Condition)
	assert.InDelta(t, 64.2, weather.Temperature, 0.01)
	assert.InDelta(t, 68.0, weather.TempHigh, 0.01)
	assert.InDelta(t, 51.0, weather.TempLow, 0.01)
	assert.Equal(t, "imperial", weather.Units)
}

func TestAdapters_UniFiAndQNAP(t *testing.T) {
	t.Parallel()

	unifiSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			var creds map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&creds))
			if creds["username"] != "admin" || creds["password"] != "u-pass" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "unifi-session", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/proxy/network/api/s/default/stat/health":
			c, err := r.Cookie("TOKEN")
			if err != nil || c.Value != "unifi-session" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"subsystem":"wan","status":"ok","num_user":0},{"subsystem":"wlan","status":"ok","num_user":14},{"subsystem":"vpn","status":"warning","num_user":1}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(unifiSrv.Close)

	// Without TLSInsecureSkipVerify the self-signed cert must fail.
	stdTr := newGuardedTransport(false)
	t.Cleanup(stdTr.CloseIdleConnections)
	_, err := fetchUniFi(context.Background(), stdTr, WidgetConfig{Type: WidgetTypeUniFi, URL: unifiSrv.URL, Username: "admin"}, "u-pass")
	require.Error(t, err)

	// With TLSInsecureSkipVerify enabled it succeeds.
	skipTr := newGuardedTransport(true)
	t.Cleanup(skipTr.CloseIdleConnections)
	unifiRes, err := fetchUniFi(context.Background(), skipTr, WidgetConfig{
		Type:                  WidgetTypeUniFi,
		URL:                   unifiSrv.URL,
		Username:              "admin",
		TLSInsecureSkipVerify: true,
	}, "u-pass")
	require.NoError(t, err)
	assert.Equal(t, []WidgetRow{
		{Label: "WAN", Value: "ok", Tone: "ok"},
		{Label: "WLAN", Value: "ok (14 clients)", Tone: "ok"},
		{Label: "VPN", Value: "warning (1 clients)", Tone: "warn"},
	}, unifiRes.Rows)

	wantPwd := base64.StdEncoding.EncodeToString([]byte("q-pass"))
	qnapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/authLogin.cgi":
			require.NoError(t, r.ParseForm())
			if r.Form.Get("user") == "nasadmin" && r.Form.Get("pwd") == wantPwd {
				_, _ = w.Write([]byte(`<QDocRoot><authPassed>1</authPassed><authSid>sid-123</authSid></QDocRoot>`))
				return
			}
			_, _ = w.Write([]byte(`<QDocRoot><authPassed>0</authPassed></QDocRoot>`))
		case "/cgi-bin/management/manaRequest.cgi":
			assert.Equal(t, "sid-123", r.URL.Query().Get("sid"))
			_, _ = w.Write([]byte(`<QDocRoot><model><displayModelName>TS-464</displayModelName></model><func><ownContent><root><cpu_usage>18%</cpu_usage><total_memory>1000</total_memory><free_memory>600</free_memory><sys_tempc>39</sys_tempc></root></ownContent></func></QDocRoot>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(qnapSrv.Close)
	qnapClient := qnapSrv.Client()
	t.Cleanup(qnapClient.CloseIdleConnections)

	qnapRes, err := fetchQNAP(context.Background(), qnapClient, WidgetConfig{Type: WidgetTypeQNAP, URL: qnapSrv.URL, Username: "nasadmin"}, "q-pass")
	require.NoError(t, err)
	assert.Equal(t, []WidgetRow{
		{Label: "Model", Value: "TS-464"},
		{Label: "CPU", Value: "18%"},
		{Label: "Memory", Value: "40%"},
		{Label: "Temp", Value: "39 C"},
	}, qnapRes.Rows)

	_, err = fetchQNAP(context.Background(), qnapClient, WidgetConfig{Type: WidgetTypeQNAP, URL: qnapSrv.URL, Username: "bad"}, "wrong")
	require.ErrorContains(t, err, "rejected")

	_, err = buildQNAPRows(qnapSysInfoXML{})
	require.ErrorContains(t, err, "missing expected")
}

func TestGlanceCustomAPI_ExecutionAndLimits(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	var (
		primaryAuth  string
		sameSubAuth  string
		crossSubAuth string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/primary":
			primaryAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"title":"Cluster","xss":"<script>alert(1)</script>","count":1520,"big_id":1500000,"active":true,"ratio":0.5,"ts":"2026-12-27T11:30:00Z","items":[{"name":"alpha"}]}`))
		case "/extra":
			sameSubAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"version":"2.4"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossSubAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ext":"ok"}`))
	}))
	t.Cleanup(otherSrv.Close)

	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	res, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type: WidgetTypeGlanceCustomAPI,
		URL:  srv.URL + "/primary",
		Subrequests: []SubrequestConfig{
			{Name: "meta", URL: srv.URL + "/extra"},
			{Name: "ext", URL: otherSrv.URL + "/info"},
		},
		Template: `<div class="g">{{ .JSON.String "title" }} {{ .JSON.String "xss" }} {{ .JSON.String "big_id" }} {{ formatApproxNumber (.JSON.Int "count") }} v{{ (.Subrequest "meta").JSON.String "version" }} {{ (.Subrequest "ext").JSON.String "ext" }} {{ toRelativeTime (.JSON.String "ts") }} {{ range .JSON.Array "items" }}<span>{{ .String "name" }}</span>{{ end }}<a href="https://example.com" target="_blank">link</a></div>`,
	}, "gl-secret", nil, func() time.Time { return fixedNow })
	require.NoError(t, err)
	assert.Equal(t, "ok", res.Status)
	assert.Equal(t, `<div class="g">Cluster &lt;script&gt;alert(1)&lt;/script&gt; 1500000 1.5k v2.4 ok 30m <span>alpha</span><a href="https://example.com" target="_blank" rel="noopener noreferrer">link</a></div>`, res.HTML)
	assert.Equal(t, "Bearer gl-secret", primaryAuth)
	assert.Equal(t, "Bearer gl-secret", sameSubAuth)
	assert.Empty(t, crossSubAuth, "cross-origin subrequest must not receive primary widget secret")

	// Subrequest-only widget (no primary URL) resolves per-subrequest secret_ref independently.
	sameSubAuth = ""
	crossSubAuth = ""
	subOnlyLookup := func(k string) string {
		if k == "STARTPAGE_SECRET_SUB_TOKEN" {
			return "sub-secret"
		}
		return ""
	}
	subOnlyRes, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:      WidgetTypeGlanceCustomAPI,
		SecretRef: "PRIMARY_IGNORED",
		Subrequests: []SubrequestConfig{
			{Name: "authed", URL: srv.URL + "/extra", SecretRef: "SUB_TOKEN"},
			{Name: "anon", URL: otherSrv.URL + "/info"},
		},
		Template: `<div>{{ (.Subrequest "authed").JSON.String "version" }}-{{ (.Subrequest "anon").JSON.String "ext" }}</div>`,
	}, "primary-secret", subOnlyLookup, func() time.Time { return fixedNow })
	require.NoError(t, err)
	assert.Equal(t, "<div>2.4-ok</div>", subOnlyRes.HTML)
	assert.Equal(t, "Bearer sub-secret", sameSubAuth)
	assert.Empty(t, crossSubAuth, "subrequest without secret_ref must stay unauthenticated when no primary URL exists")

	// Subrequest cap > 5 must fail.
	tooMany := make([]SubrequestConfig, maxSubrequests+1)
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:        WidgetTypeGlanceCustomAPI,
		Subrequests: tooMany,
		Template:    `<div>x</div>`,
	}, "", nil, func() time.Time { return fixedNow })
	require.ErrorContains(t, err, "exceed max 5")

	// Empty template must fail.
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type: WidgetTypeGlanceCustomAPI,
	}, "", nil, func() time.Time { return fixedNow })
	require.ErrorContains(t, err, "template is empty")

	// Unnamed subrequest must fail.
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:        WidgetTypeGlanceCustomAPI,
		Subrequests: []SubrequestConfig{{URL: srv.URL + "/extra"}},
		Template:    `<div>x</div>`,
	}, "", nil, func() time.Time { return fixedNow })
	require.ErrorContains(t, err, "name cannot be empty")

	// Output > 64 KiB sanitized must fail.
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		Template: strings.Repeat("x", maxGlanceHTMLBytes+10),
	}, "", nil, func() time.Time { return fixedNow })
	require.ErrorContains(t, err, "exceeds 65536 byte limit")

	// Raw output > 256 KiB must fail.
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		Template: strings.Repeat("x", maxGlanceRawHTMLBytes+10),
	}, "", nil, func() time.Time { return fixedNow })
	require.ErrorContains(t, err, "exceeds 262144 byte limit")
}

func TestGlanceCustomAPI_CommunityWidgets(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	// End-to-end upstream community widget templates: Gatus, GitHub Status (Advanced), and NASA APOD (Variant 2).
	gatusItems := make([]string, 0, 54)
	for i := range 54 {
		success := i != 0
		gatusItems = append(gatusItems, fmt.Sprintf(`{"name":"svc-%d","results":[{"success":%t,"conditionResults":[{"success":%t,"condition":"[STATUS] == 200 (secret-cond-%d)"}]}]}`, i, success, success, i))
	}
	gatusPayload := "[" + strings.Join(gatusItems, ",") + "]"

	communitySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gatus":
			_, _ = w.Write([]byte(gatusPayload))
		case "/github":
			_, _ = w.Write([]byte(`{"status":{"indicator":"none","description":"All Systems Operational"},"page":{"updated_at":"2026-12-27T11:55:00Z"},"components":[{"name":"Git Operations","description":"Performance of git clones","status":"operational"},{"name":"Actions","description":"Workflows","status":"degraded_performance"},{"name":"Hidden","description":"","status":"operational"}]}`))
		case "/apod":
			_, _ = w.Write([]byte(`[{"media_type":"image","title":"Carina Nebula","permalink":"https://science.nasa.gov/apod/carina","hdurl":"https://science.nasa.gov/images/carina.jpg"}]`))
		case "/apod-video":
			_, _ = w.Write([]byte(`[{"media_type":"video","title":"Eclipse Video","permalink":"https://science.nasa.gov/apod/eclipse","hdurl":"https://science.nasa.gov/video/eclipse.mp4"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(communitySrv.Close)
	client := communitySrv.Client()
	t.Cleanup(client.CloseIdleConnections)

	gatusTmpl := `{{ $up := 0 }}{{ $down := 0 }}{{ $totalChecks := 0 }}{{ $successfulChecks := 0 }}
{{ range .JSON.Array "" }}{{ $results := .Array "results" }}{{ $totalChecks = add $totalChecks (len $results) }}
  {{ range $results }}{{ if .Bool "success" }}{{ $successfulChecks = add $successfulChecks 1 }}{{ end }}{{ end }}
  {{ if gt (len $results) 0 }}{{ $latestResult := index $results (sub (len $results) 1) }}
    {{ if $latestResult.Bool "success" }}{{ $up = add $up 1 }}{{ else }}{{ $down = add $down 1 }}{{ end }}
  {{ end }}
{{ end }}
{{ $uptime := 0 }}{{ if gt $totalChecks 0 }}{{ $uptime = div (mul $successfulChecks 1000) $totalChecks }}{{ end }}
{{ define "popover" }}<div data-popover-html><div style="margin: 5px;"><p class="margin-top-12">{{ range .Array "conditionResults" }}{{ if (.Bool "success") }}<p class="color-positive">{{ .String "condition" }}</p>{{ else }}<p class="color-negative">{{ .String "condition" }}</p>{{ end }}{{ end }}</p></div></div>{{ end }}
<div class="widget-small-content-bounds">
  <div style="display: grid; grid-template-columns: 1fr 1fr 1fr;">
    <div><p class="size-h3 color-highlight">{{ $up }}</p><p class="size-h6">SITES UP</p></div>
    <div><p class="size-h3 color-highlight">{{ $down }}</p><p class="size-h6">SITES DOWN</p></div>
    <div><p class="size-h3 color-highlight">{{ div $uptime 10.0 | printf "%.1f" }}%</p><p class="size-h6">UPTIME</p></div>
  </div>
  <ul class="margin-top-10 list list-gap-10 collapsible-container" data-collapse-after="5">
    {{ range .JSON.Array "" }}{{ $results := .Array "results" }}{{ $latestResult := index $results (sub (len $results) 1) }}{{ if not ($latestResult.Bool "success") }}
      <li class="flex items-center justify-between"><p class="size-h3 color-highlight">{{ .String "name" }}</p><div data-popover-type="html">{{ template "popover" $latestResult }}<svg width="20" height="20"><path d="M10 5"/></svg></div></li>
    {{ end }}{{ end }}
    {{ range .JSON.Array "" }}{{ $results := .Array "results" }}{{ $latestResult := index $results (sub (len $results) 1) }}{{ if $latestResult.Bool "success" }}
      <li class="flex items-center justify-between"><p class="size-h3 color-highlight">{{ .String "name" }}</p><div data-popover-type="html">{{ template "popover" $latestResult }}<svg width="20" height="20"><path d="M10 18"/></svg></div></li>
    {{ end }}{{ end }}
  </ul>
</div>`

	gatusRes, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		URL:      communitySrv.URL + "/gatus",
		Template: gatusTmpl,
	}, "", nil, func() time.Time { return fixedNow })
	require.NoError(t, err)
	assert.Equal(t, "ok", gatusRes.Status)
	assert.Contains(t, gatusRes.HTML, `<p class="size-h3 color-highlight">53</p>`)
	assert.Contains(t, gatusRes.HTML, `<p class="size-h3 color-highlight">1</p>`)
	assert.Contains(t, gatusRes.HTML, `<p class="size-h3 color-highlight">98.1%</p>`)
	assert.Contains(t, gatusRes.HTML, `style="display: grid; grid-template-columns: 1fr 1fr 1fr;"`)
	assert.Contains(t, gatusRes.HTML, `<details class="glance-collapse"><summary class="color-subdue size-h6">Show 49 more</summary>`)
	assert.Contains(t, gatusRes.HTML, `<svg width="20" height="20"><path d="M10 5"></path></svg>`)
	assert.NotContains(t, gatusRes.HTML, "secret-cond-")
	assert.NotContains(t, gatusRes.HTML, "data-popover-html")

	githubTmpl := `<div>
  <div class="flex items-center gap-15 margin-bottom-20">
    <svg class="monitor-site-icon flat-icon" viewBox="0 0 24 24"><path d="M12 0"/></svg>
    <div class="grow min-width-0">
      <a class="size-h3 color-highlight text-truncate block" href="https://www.githubstatus.com/" target="_blank" rel="noreferrer" title="GitHub Status">GitHub</a>
      <ul class="list-horizontal-text">
        {{ $indicator := .JSON.String "status.indicator" }}
        {{ if eq $indicator "none" }}<li class="color-positive">All Systems Operational</li>{{ else if eq $indicator "minor" }}<li class="color-highlight">Minor Issues</li>{{ else if eq $indicator "major" }}<li class="color-negative">Major Outage</li>{{ else if eq $indicator "critical" }}<li class="color-negative">Critical Issues</li>{{ else }}<li>{{ .JSON.String "status.description" }}</li>{{ end }}
        <li>Updated {{ .JSON.String "page.updated_at" | parseTime "rfc3339" | toRelativeTime }}</li>
      </ul>
    </div>
  </div>
  <ul class="list list-gap-8">
    {{ range .JSON.Array "components" }}{{ if ne (.String "description") "" }}
      <li class="flex items-center gap-10" style="margin: 0.5rem 0;">
        <div style="width: 0.5rem; height: 0.5rem;"></div>
        <span class="size-h6">{{ .String "name" }}</span>
        <span class="size-text-13 color-subdue" style="margin-left: auto;">{{ if eq (.String "status") "operational" }}OK{{ else if eq (.String "status") "degraded_performance" }}Degraded{{ else if eq (.String "status") "partial_outage" }}Partial Outage{{ else if eq (.String "status") "major_outage" }}Major Outage{{ end }}</span>
      </li>
    {{ end }}{{ end }}
  </ul>
</div>`

	ghRes, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		URL:      communitySrv.URL + "/github",
		Template: githubTmpl,
	}, "", nil, func() time.Time { return fixedNow })
	require.NoError(t, err)
	assert.Equal(t, "ok", ghRes.Status)
	assert.Contains(t, ghRes.HTML, `All Systems Operational`)
	assert.Contains(t, ghRes.HTML, `Updated 5m`)
	assert.Contains(t, ghRes.HTML, `Git Operations`)
	assert.Contains(t, ghRes.HTML, `Degraded`)
	assert.Contains(t, ghRes.HTML, `<svg class="monitor-site-icon flat-icon" viewBox="0 0 24 24"><path d="M12 0"></path></svg>`)
	assert.Contains(t, ghRes.HTML, `style="margin-left: auto;"`)
	assert.NotContains(t, ghRes.HTML, `Hidden`)

	apodTmpl := `{{- if eq (.JSON.String "0.media_type") "image" -}}
  <div style="display:flex; flex-direction:column; justify-content:center; align-items:center; width:100%; height:100%;">
    <p class="color-primary" style="margin-bottom:8px; font-weight:bold; text-align:center;">
      <a href="{{ .JSON.String "0.permalink" }}" target="_blank" rel="noopener noreferrer" style="color: inherit; text-decoration: none;">
        {{ .JSON.String "0.title" }}
      </a>
    </p>
    <img src="{{ .JSON.String "0.hdurl" }}" alt="{{ .JSON.String "0.title" }}" style="max-width:100%; height:auto; display:block; border-radius:4px;" />
  </div>
{{- else -}}
  <p class="color-negative" style="text-align:center;">No image available today.</p>
{{- end }}`

	apodRes, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		URL:      communitySrv.URL + "/apod",
		Template: apodTmpl,
	}, "", nil, func() time.Time { return fixedNow })
	require.NoError(t, err)
	assert.Equal(t, "ok", apodRes.Status)
	assert.Contains(t, apodRes.HTML, `<a href="https://science.nasa.gov/apod/carina" rel="noopener noreferrer" style="color: inherit; text-decoration: none;" target="_blank">`)
	assert.Contains(t, apodRes.HTML, `<img src="https://science.nasa.gov/images/carina.jpg" alt="Carina Nebula" style="max-width:100%; height:auto; display:block; border-radius:4px;"/>`)

	apodVideoRes, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		URL:      communitySrv.URL + "/apod-video",
		Template: apodTmpl,
	}, "", nil, func() time.Time { return fixedNow })
	require.NoError(t, err)
	assert.Equal(t, `<p class="color-negative" style="text-align:center;">No image available today.</p>`, apodVideoRes.HTML)
}

func TestGlanceHelpers(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	gj := newGlanceJSON([]byte(`{"nested":{"f":3.5,"b":true,"s":"hi","n":42}}`))
	assert.True(t, gj.Exists("nested.f"))
	assert.False(t, gj.Exists("nested.nope"))
	assert.InDelta(t, 3.5, gj.Float("nested.f"), 0.001)
	assert.True(t, gj.Bool("nested.b"))
	assert.Equal(t, int64(42), gj.Get("nested").Int("n"))
	assert.Empty(t, newGlanceJSON([]byte("{invalid")).String("a"))
	assert.Nil(t, (&glanceJSON{}).Array("a"))
	assert.Equal(t, "1.2M", formatApproxNumber(1_200_000))
	assert.Equal(t, "5s", toRelativeTime("2026-12-27T11:59:55Z", now))
	assert.Equal(t, "2h", toRelativeTime("2026-12-27T10:00:00Z", now))
	assert.Equal(t, "3d", toRelativeTime("2026-12-24T12:00:00Z", now))
	assert.Equal(t, "30m", toRelativeTime(now.Add(-30*time.Minute), now))
	assert.Equal(t, "10s", toRelativeTime(now.Add(10*time.Second), now))
	assert.Equal(t, "", toRelativeTime(time.Time{}, now))
	assert.Equal(t, "", toRelativeTime("   ", now))
	assert.Equal(t, "", toRelativeTime(123, now))
	assert.Equal(t, "raw", toRelativeTime("raw", now))

	intCases := []struct {
		in   any
		want int64
		ok   bool
	}{
		{int(1), 1, true},
		{int8(-2), -2, true},
		{int16(3), 3, true},
		{int32(4), 4, true},
		{int64(5), 5, true},
		{uint(6), 6, true},
		{uint8(7), 7, true},
		{uint16(8), 8, true},
		{uint32(9), 9, true},
		{uint64(10), 10, true},
		{uintptr(11), 11, true},
		{uint64(math.MaxInt64) + 1, 0, false},
		{uint(math.MaxInt64) + 1, 0, false},
		{uintptr(math.MaxInt64) + 1, 0, false},
		{3.5, 0, false},
	}
	for _, tc := range intCases {
		got, ok := asInt64(tc.in)
		assert.Equal(t, tc.ok, ok)
		assert.Equal(t, tc.want, got)
	}

	parsedRFC, err := parseTime("rfc3339", "2026-12-27T11:30:00Z")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 27, 11, 30, 0, 0, time.UTC), parsedRFC)
	parsedNano, err := parseTime("RFC3339Nano", "2026-12-27T11:30:00.123Z")
	require.NoError(t, err)
	assert.Equal(t, 123_000_000, parsedNano.Nanosecond())
	parsedUnix, err := parseTime("unix", "1700000000")
	require.NoError(t, err)
	assert.Equal(t, time.Unix(1700000000, 0).UTC(), parsedUnix)
	parsedLayout, err := parseTime("2006-01-02", "2026-12-27")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC), parsedLayout)
	_, err = parseTime("rfc3339", "not-a-time")
	require.Error(t, err)
	_, err = parseTime("rfc3339nano", "not-a-time")
	require.Error(t, err)
	_, err = parseTime("unix", "not-a-number")
	require.Error(t, err)
	_, err = parseTime("2006-01-02", "bad")
	require.Error(t, err)

	funcs := glanceFuncMap(func() time.Time { return now })
	formatNumberFn, ok := funcs["formatNumber"].(func(any) string)
	require.True(t, ok)
	formatBytesFn, ok := funcs["formatBytes"].(func(any) string)
	require.True(t, ok)
	parseTimeFn, ok := funcs["parseTime"].(func(string, string) (time.Time, error))
	require.True(t, ok)
	toRelativeTimeFn, ok := funcs["toRelativeTime"].(func(any) string)
	require.True(t, ok)
	addFn, ok := funcs["add"].(func(any, any) any)
	require.True(t, ok)
	subFn, ok := funcs["sub"].(func(any, any) any)
	require.True(t, ok)
	mulFn, ok := funcs["mul"].(func(any, any) any)
	require.True(t, ok)
	divFn, ok := funcs["div"].(func(any, any) float64)
	require.True(t, ok)
	concatFn, ok := funcs["concat"].(func(...string) string)
	require.True(t, ok)
	toIntFn, ok := funcs["toInt"].(func(any) int64)
	require.True(t, ok)
	toFloatFn, ok := funcs["toFloat"].(func(any) float64)
	require.True(t, ok)
	assert.Equal(t, "5", formatNumberFn(5))
	assert.Equal(t, "2.0 KiB", formatBytesFn(2048))
	pt, err := parseTimeFn("rfc3339", "2026-12-27T11:58:00Z")
	require.NoError(t, err)
	assert.Equal(t, "2m", toRelativeTimeFn(pt))
	assert.Equal(t, int64(5), addFn(2, 3))
	assert.Equal(t, int64(-1), subFn(2, 3))
	assert.Equal(t, int64(6), mulFn(2, 3))
	assert.InDelta(t, 5.5, addFn(2, 3.5), 0.001)
	assert.InDelta(t, -1.5, subFn(2, 3.5), 0.001)
	assert.InDelta(t, 7.0, mulFn(2, 3.5), 0.001)
	assert.InDelta(t, 2.0, divFn(6, 3), 0.001)
	assert.InDelta(t, 0.0, divFn(6, 0), 0.001)
	assert.Equal(t, "ab", concatFn("a", "b"))
	assert.Equal(t, int64(4), toIntFn("4.9"))
	assert.InDelta(t, 4.9, toFloatFn("4.9"), 0.001)
}

func TestWidgetEngine_CacheAndSingleflight(t *testing.T) {
	t.Parallel()
	var (
		jsonCalls    atomic.Int32
		healthCalls  atomic.Int32
		weatherCalls atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w":
			jsonCalls.Add(1)
			_, _ = w.Write([]byte(`{"val":55}`))
		case "/h":
			healthCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		case "/v1/forecast":
			weatherCalls.Add(1)
			_, _ = w.Write([]byte(`{"current":{"temperature_2m":20.0,"weather_code":0,"wind_speed_10m":5.0},"daily":{"temperature_2m_max":[22.0],"temperature_2m_min":[14.0]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	currentTime := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	cfg := Config{
		Title:   "Test",
		Weather: &WeatherConfig{Latitude: 37.8, Longitude: -122.2, Units: "metric"},
		Groups: []GroupConfig{
			{
				Name: "Ops",
				Items: []CardConfig{
					{
						Name:      "Svc",
						Href:      "/svc",
						HealthURL: srv.URL + "/h",
						Widget: &WidgetConfig{
							Type:           WidgetTypeJSONAPI,
							URL:            srv.URL + "/w",
							RefreshSeconds: 60,
							Mappings:       []FieldMapping{{Field: "val", Label: "V", Format: "number"}},
						},
					},
					{
						Name: "Unknown",
						Href: "/u",
						Widget: &WidgetConfig{
							Type: "unsupported",
						},
					},
					{
						Name: "WeatherCard",
						Href: "/wx",
						Widget: &WidgetConfig{
							Type: WidgetTypeWeather,
						},
					},
				},
			},
		},
	}

	engine := NewWidgetEngine(cfg, func(string) string { return "" })
	engine.weatherBaseURL = srv.URL
	engine.now = func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return currentTime
	}
	t.Cleanup(engine.Close)

	// Concurrent first fetch should coalesce via singleflight.
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			res := engine.FetchAll(context.Background())
			assert.Equal(t, "ok", res.Widgets["ops--svc"].Status)
			assert.Equal(t, "up", res.Health["ops--svc"].Status)
			assert.Equal(t, "error", res.Widgets["ops--unknown"].Status)
			assert.Equal(t, "ok", res.Widgets["ops--weathercard"].Status)
			require.NotNil(t, res.Weather)
			assert.Equal(t, "Clear", res.Weather.Condition)
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), jsonCalls.Load())
	assert.Equal(t, int32(1), healthCalls.Load())

	// Second fetch within TTL hits cache.
	res := engine.FetchAll(context.Background())
	assert.Equal(t, "55", res.Widgets["ops--svc"].Rows[0].Value)
	assert.Equal(t, int32(1), jsonCalls.Load())
	assert.Equal(t, int32(1), healthCalls.Load())

	// Advance past widget TTL; widget refreshes while health stays cached until 30s?
	// Advancing 61s refreshes both.
	timeMu.Lock()
	currentTime = currentTime.Add(61 * time.Second)
	timeMu.Unlock()
	engine.FetchAll(context.Background())
	assert.Equal(t, int32(2), jsonCalls.Load())
	assert.Equal(t, int32(2), healthCalls.Load())
	assert.Equal(t, int32(1), weatherCalls.Load(), "weather cache TTL is 5 minutes")
}

func TestWidgetEngine_CancelledCallerDoesNotPoisonCache(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	var startOnce sync.Once
	release := make(chan struct{})
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		startOnce.Do(func() { close(started) })
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":"yes"}`))
	}))
	t.Cleanup(srv.Close)

	cfg := Config{
		Groups: []GroupConfig{
			{
				Name: "Ops",
				Items: []CardConfig{
					{
						Name:      "Svc",
						Href:      "/svc",
						HealthURL: srv.URL + "/h",
						Widget: &WidgetConfig{
							Type:     WidgetTypeJSONAPI,
							URL:      srv.URL + "/w",
							Mappings: []FieldMapping{{Field: "ok", Label: "OK"}},
						},
					},
				},
			},
		},
	}
	engine := NewWidgetEngine(cfg, nil)
	t.Cleanup(engine.Close)

	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan WidgetsResponse, 1)
	go func() {
		done1 <- engine.FetchAll(ctx1)
	}()

	<-started
	cancel1()
	close(release)

	res1 := <-done1
	assert.Equal(t, "up", res1.Health["ops--svc"].Status)
	assert.Equal(t, "ok", res1.Widgets["ops--svc"].Status)

	res2 := engine.FetchAll(context.Background())
	assert.Equal(t, "up", res2.Health["ops--svc"].Status)
	assert.Equal(t, "ok", res2.Widgets["ops--svc"].Status)
	assert.Equal(t, int32(2), calls.Load(), "health + widget each fetched once despite first caller cancellation")
}

func TestWidgetTTLAndWMOConditions(t *testing.T) {
	t.Parallel()
	assert.Equal(t, defaultWidgetTTL, widgetTTL(nil))
	assert.Equal(t, minWidgetTTL, widgetTTL(&WidgetConfig{RefreshSeconds: 1}))
	assert.Equal(t, maxWidgetTTL, widgetTTL(&WidgetConfig{RefreshSeconds: 99999}))
	assert.Equal(t, 45*time.Second, widgetTTL(&WidgetConfig{Cache: "45s"}))
	assert.Equal(t, minWidgetTTL, widgetTTL(&WidgetConfig{Cache: "2s"}))
	assert.Equal(t, maxWidgetTTL, widgetTTL(&WidgetConfig{Cache: "5h"}))
	assert.Equal(t, defaultWidgetTTL, widgetTTL(&WidgetConfig{Cache: "invalid"}))

	assert.Equal(t, "Overcast", wmoCondition(3))
	assert.Equal(t, "Fog", wmoCondition(45))
	assert.Equal(t, "Drizzle", wmoCondition(51))
	assert.Equal(t, "Rain", wmoCondition(61))
	assert.Equal(t, "Snow", wmoCondition(71))
	assert.Equal(t, "Showers", wmoCondition(80))
	assert.Equal(t, "Snow Showers", wmoCondition(85))
	assert.Equal(t, "Thunderstorm", wmoCondition(95))
	assert.Equal(t, "Unknown", wmoCondition(999))
}

func TestAdapters_ErrorPathsAndDispatch(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/500", "/api/template", "/qnap-ok-502/cgi-bin/management/manaRequest.cgi":
			w.WriteHeader(http.StatusInternalServerError)
		case "/badjson", "/unifi-badjson/proxy/network/api/s/default/stat/health":
			_, _ = w.Write([]byte(`{not json`))
		case "/api/auth/login", "/unifi-badhealth/proxy/network/api/s/default/stat/health":
			w.WriteHeader(http.StatusUnauthorized)
		case "/cgi-bin/authLogin.cgi", "/qnap-ok-badxml/cgi-bin/management/manaRequest.cgi":
			_, _ = w.Write([]byte(`<not xml`))
		case "/qnap-ok-badxml/cgi-bin/authLogin.cgi", "/qnap-ok-502/cgi-bin/authLogin.cgi":
			_, _ = w.Write([]byte(`<QDocRoot><authPassed>1</authPassed><authSid>s1</authSid></QDocRoot>`))
		case "/unifi-badhealth/api/auth/login", "/unifi-badjson/api/auth/login", "/unifi-skip/api/auth/login":
			w.WriteHeader(http.StatusOK)
		case "/unifi-skip/proxy/network/api/s/default/stat/health":
			_, _ = w.Write([]byte(`{"data":[{"subsystem":"","status":"ok"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	_, err := fetchJSONAPI(context.Background(), client, WidgetConfig{URL: "bad"}, "")
	require.Error(t, err)
	_, err = fetchJSONAPI(context.Background(), client, WidgetConfig{URL: srv.URL + "/500"}, "")
	require.ErrorContains(t, err, "HTTP 500")
	_, err = fetchJSONAPI(context.Background(), client, WidgetConfig{URL: srv.URL + "/badjson"}, "")
	require.ErrorContains(t, err, "decode json_api")

	_, err = fetchHomeAssistant(context.Background(), client, WidgetConfig{URL: "bad"}, "")
	require.Error(t, err)
	_, err = fetchHomeAssistant(context.Background(), client, WidgetConfig{
		URL:       srv.URL,
		Templates: []HATemplate{{Label: "T", Template: "{{ 1 }}"}},
	}, "")
	require.ErrorContains(t, err, "HTTP 500")

	ha500Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(ha500Srv.Close)
	_, err = fetchHomeAssistant(context.Background(), ha500Srv.Client(), WidgetConfig{
		URL:       ha500Srv.URL,
		Templates: []HATemplate{{Label: "T", Template: "{{ 1 }}"}},
	}, "")
	require.ErrorContains(t, err, "HTTP 403")

	_, err = fetchWeather(context.Background(), client, "bad", WeatherConfig{})
	require.Error(t, err)
	_, err = fetchWeather(context.Background(), ha500Srv.Client(), ha500Srv.URL, WeatherConfig{})
	require.ErrorContains(t, err, "HTTP 403")
	badJSONWeatherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{bad`))
	}))
	t.Cleanup(badJSONWeatherSrv.Close)
	_, err = fetchWeather(context.Background(), badJSONWeatherSrv.Client(), badJSONWeatherSrv.URL, WeatherConfig{})
	require.ErrorContains(t, err, "decoding weather")

	_, err = fetchUniFi(context.Background(), client.Transport, WidgetConfig{URL: "bad"}, "")
	require.Error(t, err)
	_, err = fetchUniFi(context.Background(), client.Transport, WidgetConfig{URL: srv.URL}, "")
	require.ErrorContains(t, err, "HTTP 401")
	_, err = fetchUniFi(context.Background(), client.Transport, WidgetConfig{URL: srv.URL + "/unifi-badhealth"}, "")
	require.ErrorContains(t, err, "HTTP 401")
	_, err = fetchUniFi(context.Background(), client.Transport, WidgetConfig{URL: srv.URL + "/unifi-badjson"}, "")
	require.ErrorContains(t, err, "decoding UniFi")
	uRes, err := fetchUniFi(context.Background(), client.Transport, WidgetConfig{URL: srv.URL + "/unifi-skip"}, "")
	require.NoError(t, err)
	assert.Empty(t, uRes.Rows)

	_, err = fetchQNAP(context.Background(), client, WidgetConfig{URL: "bad"}, "")
	require.Error(t, err)
	_, err = fetchQNAP(context.Background(), ha500Srv.Client(), WidgetConfig{URL: ha500Srv.URL}, "")
	require.ErrorContains(t, err, "HTTP 403")
	_, err = fetchQNAP(context.Background(), client, WidgetConfig{URL: srv.URL}, "")
	require.ErrorContains(t, err, "decoding QNAP auth")
	_, err = fetchQNAP(context.Background(), client, WidgetConfig{URL: srv.URL + "/qnap-ok-502"}, "")
	require.ErrorContains(t, err, "HTTP 500")
	_, err = fetchQNAP(context.Background(), client, WidgetConfig{URL: srv.URL + "/qnap-ok-badxml"}, "")
	require.ErrorContains(t, err, "decoding QNAP stats")

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":"tls-ok"}`))
	}))
	t.Cleanup(tlsSrv.Close)

	// Dispatch all widget types through WidgetEngine with specific type + error assertions.
	engine := NewWidgetEngine(Config{}, nil)
	t.Cleanup(engine.Close)
	engine.weatherBaseURL = srv.URL

	wxRes := engine.dispatchWidget(context.Background(), "c-wx", WidgetConfig{Type: WidgetTypeWeather})
	assert.Equal(t, WidgetTypeWeather, wxRes.Type)
	assert.Equal(t, "weather not configured", wxRes.Error)

	haRes := engine.dispatchWidget(context.Background(), "c-ha", WidgetConfig{Type: WidgetTypeHomeAssistant, URL: ha500Srv.URL, Templates: []HATemplate{{Label: "T", Template: "1"}}})
	assert.Equal(t, WidgetTypeHomeAssistant, haRes.Type)
	assert.Equal(t, "HTTP 403", haRes.Error)

	unifiRes := engine.dispatchWidget(context.Background(), "c-unifi", WidgetConfig{Type: WidgetTypeUniFi, URL: srv.URL})
	assert.Equal(t, WidgetTypeUniFi, unifiRes.Type)
	assert.Equal(t, "auth HTTP 401", unifiRes.Error)

	qnapRes := engine.dispatchWidget(context.Background(), "c-qnap", WidgetConfig{Type: WidgetTypeQNAP, URL: srv.URL})
	assert.Equal(t, WidgetTypeQNAP, qnapRes.Type)
	assert.Equal(t, "invalid auth XML", qnapRes.Error)

	glanceRes := engine.dispatchWidget(context.Background(), "c-glance", WidgetConfig{Type: WidgetTypeGlanceCustomAPI, Template: "<p>ok</p>"})
	assert.Equal(t, WidgetTypeGlanceCustomAPI, glanceRes.Type)
	assert.Equal(t, "ok", glanceRes.Status)
	assert.Equal(t, "<p>ok</p>", glanceRes.HTML)

	// TLSInsecureSkipVerify must be honored by clientFor on self-signed TLS servers.
	tlsFail := engine.dispatchWidget(context.Background(), "c-tls-fail", WidgetConfig{Type: WidgetTypeJSONAPI, URL: tlsSrv.URL, TLSInsecureSkipVerify: false})
	assert.Equal(t, "error", tlsFail.Status)
	tlsOK := engine.dispatchWidget(context.Background(), "c-tls-ok", WidgetConfig{
		Type:                  WidgetTypeJSONAPI,
		URL:                   tlsSrv.URL,
		TLSInsecureSkipVerify: true,
		Mappings:              []FieldMapping{{Field: "ok", Label: "OK"}},
	})
	assert.Equal(t, "ok", tlsOK.Status)
	require.Len(t, tlsOK.Rows, 1)
	assert.Equal(t, "tls-ok", tlsOK.Rows[0].Value)

	qRows, err := buildQNAPRows(qnapSysInfoXML{TotalMemory: "100", FreeMemory: "200"})
	require.NoError(t, err)
	require.Len(t, qRows, 1)
	assert.Equal(t, "0%", qRows[0].Value)
}

func TestFormattingGlanceAndSanitizerGuards(t *testing.T) {
	t.Parallel()
	warn := 50.0
	crit := 80.0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "val", r.URL.Query().Get("k"))
		_, _ = w.Write([]byte(`{"msg":"hi"}`))
	}))
	t.Cleanup(srv.Close)
	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	// Formatting, threshold, origin, and dotPath edge cases.
	assert.Equal(t, "ok", thresholdTone(float64(20), &warn, &crit))
	assert.Equal(t, "warn", thresholdTone(60, &warn, &crit))
	assert.Equal(t, "crit", thresholdTone(int64(90), &warn, &crit))
	assert.Empty(t, thresholdTone("nonnum", &warn, &crit))
	assert.Equal(t, "512 B", formatBytesValue(512))
	assert.Equal(t, "2026-not-a-date", formatDateValue("2026-not-a-date", "short"))
	assert.Empty(t, formatDateValue("  ", "short"))
	v, tTone := formatMappedValue("abc", FieldMapping{Format: "number"})
	assert.Equal(t, "abc", v)
	assert.Empty(t, tTone)
	v, tTone = formatMappedValue("abc", FieldMapping{Format: "percent"})
	assert.Equal(t, "abc", v)
	assert.Empty(t, tTone)
	v, tTone = formatMappedValue("abc", FieldMapping{Format: "bytes"})
	assert.Equal(t, "abc", v)
	assert.Empty(t, tTone)
	_, ok := dotPathLookup(map[string]any{"a": []any{"x"}}, "a.5")
	assert.False(t, ok)
	_, ok = dotPathLookup(42, "a")
	assert.False(t, ok)
	_, ok = dotPathLookup(map[string]any{"a": 1}, "")
	assert.True(t, ok)
	assert.Equal(t, "https://example.com", normalizedOrigin(mustParseURL(t, "https://EXAMPLE.COM:443/path").URL))
	assert.Equal(t, "http://example.com:8080", normalizedOrigin(mustParseURL(t, "http://example.com:8080/path").URL))
	assert.Equal(t, "http://example.com", normalizedOrigin(mustParseURL(t, "http://example.com:80/path").URL))

	// Glance error paths and empty JSON/context values.
	emptyJSON := &glanceJSON{}
	assert.False(t, emptyJSON.Exists("a"))
	assert.Empty(t, emptyJSON.String("a"))
	assert.Zero(t, emptyJSON.Int("a"))
	assert.Zero(t, emptyJSON.Float("a"))
	assert.False(t, emptyJSON.Bool("a"))
	assert.Empty(t, newGlanceJSON([]byte(`{"a":1}`)).String("missing"))
	assert.Zero(t, newGlanceJSON([]byte(`{"a":"x"}`)).Int("a"))
	assert.Zero(t, newGlanceJSON([]byte(`{"a":"x"}`)).Float("a"))
	assert.False(t, newGlanceJSON([]byte(`{"a":"x"}`)).Bool("a"))
	assert.Nil(t, newGlanceJSON([]byte(`{"a":"x"}`)).Array("a"))
	assert.Empty(t, (&glanceTemplateContext{}).Subrequest("x").JSON.String("a"))
	assert.Empty(t, (&glanceTemplateContext{subrequests: map[string]*glanceTemplateContext{}}).Subrequest("missing").JSON.String("a"))
	assert.Equal(t, "abc", formatApproxNumber("abc"))
	assert.Empty(t, toRelativeTime("", time.Now()))

	_, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		URL:      "bad",
		Template: "<div>x</div>",
	}, "", nil, time.Now)
	require.Error(t, err)
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:        WidgetTypeGlanceCustomAPI,
		URL:         srv.URL + "/glance",
		Parameters:  map[string]string{"k": "val"},
		Subrequests: []SubrequestConfig{{Name: "bad", URL: "bad"}},
		Template:    "<div>{{ .JSON.String \"msg\" }}</div>",
	}, "", nil, time.Now)
	require.Error(t, err)
	_, err = executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:     WidgetTypeGlanceCustomAPI,
		Template: "{{ bad",
	}, "", nil, time.Now)
	require.ErrorContains(t, err, "parse glance template")
	gRes, err := executeGlanceCustomAPI(context.Background(), client, WidgetConfig{
		Type:       WidgetTypeGlanceCustomAPI,
		URL:        srv.URL + "/glance",
		Parameters: map[string]string{"k": "val"},
		Headers:    map[string]string{"Authorization": "Bearer custom"},
		Template:   `<div>{{ .JSON.String "msg" }}</div>`,
	}, "ignored-secret", nil, time.Now)
	require.NoError(t, err)
	assert.Equal(t, "<div>hi</div>", gRes.HTML)

	// Transform extra branches: comments, rel replacement, target preservation, verbatim attrs.
	out, err := TransformGlanceHTML(`<!-- comment --><a href="https://example.com" rel="nofollow" target="_blank">x</a><a target="_self">y</a><a target="_top">z</a><img src="/a.png"/>`)
	require.NoError(t, err)
	assert.Equal(t, `<a href="https://example.com" rel="noopener noreferrer" target="_blank">x</a><a target="_self">y</a><a target="_top">z</a><img src="/a.png"/>`, out)
}

func mustParseURL(t *testing.T, raw string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, raw, http.NoBody)
	require.NoError(t, err)
	return req
}

func TestRedactURLError_StripsQueryAndUserinfo(t *testing.T) {
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	engine := NewWidgetEngine(Config{}, nil)
	t.Cleanup(engine.Close)

	secretURL := strings.Replace(closedURL, "http://", "http://secret-user:top-secret-pass@", 1) + "/cgi-bin/management/manaRequest.cgi?sid=super-secret-sid"
	res := engine.dispatchWidget(context.Background(), "nas-card", WidgetConfig{
		Type: WidgetTypeJSONAPI,
		URL:  secretURL,
	})
	assert.Equal(t, "error", res.Status)

	logged := logBuf.String()
	assert.Contains(t, logged, "nas-card")
	assert.Contains(t, logged, "/cgi-bin/management/manaRequest.cgi")
	assert.NotContains(t, logged, "super-secret-sid")
	assert.NotContains(t, logged, "secret-user")
	assert.NotContains(t, logged, "top-secret-pass")

	_, badErr := appendQueryParams("not-a-url?api_key=secret-key-123", nil)
	require.Error(t, badErr)
	assert.NotContains(t, badErr.Error(), "secret-key-123")
}
