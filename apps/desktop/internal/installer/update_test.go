package installer

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompareSemver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current string
		latest  string
		want    int
	}{
		{name: "equal_plain", current: "0.1.0", latest: "0.1.0", want: 0},
		{name: "equal_with_prefixes", current: "v0.2.3", latest: "desktop/v0.2.3", want: 0},
		{name: "equal_vm_prefix", current: "vm/v0.2.3", latest: "v0.2.3", want: 0},
		{name: "older_vm_prefix", current: "vm/v0.1.0", latest: "vm/v0.2.0", want: -1},
		{name: "newer_vm_prefix", current: "vm/v0.3.0", latest: "vm/v0.2.0", want: 1},
		{name: "older_patch", current: "0.1.0", latest: "desktop/v0.1.1", want: -1},
		{name: "older_minor", current: "v0.1.9", latest: "desktop/v0.2.0", want: -1},
		{name: "older_major", current: "desktop/v0.9.9", latest: "desktop/v1.0.0", want: -1},
		{name: "newer_major", current: "v2.0.0", latest: "desktop/v1.9.9", want: 1},
		{name: "newer_minor", current: "0.3.0", latest: "desktop/v0.2.9", want: 1},
		{name: "newer_patch", current: "0.2.5", latest: "desktop/v0.2.4", want: 1},
		{name: "dev_current", current: "dev", latest: "desktop/v0.2.0", want: 0},
		{name: "empty_current", current: "", latest: "desktop/v0.2.0", want: 0},
		{name: "prerelease_unparseable", current: "0.2.0-rc.1", latest: "0.2.0", want: 0},
		{name: "two_segment_unparseable", current: "0.2", latest: "0.2.0", want: 0},
		{name: "empty_segment_unparseable", current: "0..0", latest: "0.2.0", want: 0},
		{name: "overflow_segment_unparseable", current: "99999999999999999999999.0.0", latest: "0.2.0", want: 0},
		{name: "signed_part_unparseable", current: "+0.2.0", latest: "0.2.0", want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CompareSemver(tc.current, tc.latest))
		})
	}
}

func TestReleaseFetcher_CheckDesktopUpdate(t *testing.T) {
	t.Parallel()

	const sampleFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><id>invalid-id-without-repository</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/vm/v9.9.9</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/desktop/vinvalid</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/desktop/v0.3.0-rc.1</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/desktop/v0.1.5</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/desktop/v0.2.0</id></entry>
</feed>`

	const vmOnlyFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><id>tag:github.com,2008:Repository/12345/vm/v1.2.3</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/desktop/v0.2.0-beta.1</id></entry>
</feed>`

	tests := []struct {
		name           string
		currentVersion string
		baseURL        string
		feedBody       string
		statusCode     int
		want           DesktopUpdateInfo
		wantErr        bool
	}{
		{
			name:           "newer_stable_release_available",
			currentVersion: "v0.1.5",
			baseURL:        DefaultBaseURL,
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "v0.1.5",
				LatestVersion:   "desktop/v0.2.0",
				ReleaseURL:      "https://github.com/azylman/aerial/releases/tag/desktop/v0.2.0",
				UpdateAvailable: true,
			},
		},
		{
			name:           "already_up_to_date",
			currentVersion: "desktop/v0.2.0",
			baseURL:        DefaultBaseURL,
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "desktop/v0.2.0",
				LatestVersion:   "desktop/v0.2.0",
				ReleaseURL:      "https://github.com/azylman/aerial/releases/tag/desktop/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "ahead_of_latest_release",
			currentVersion: "0.2.1",
			baseURL:        "https://github.example.com/org/aerial/releases/download",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "0.2.1",
				LatestVersion:   "desktop/v0.2.0",
				ReleaseURL:      "https://github.example.com/org/aerial/releases/tag/desktop/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "custom_base_url_without_download_suffix",
			currentVersion: "0.1.0",
			baseURL:        "https://mirror.example.com/aerial",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "0.1.0",
				LatestVersion:   "desktop/v0.2.0",
				ReleaseURL:      "https://mirror.example.com/aerial/releases/tag/desktop/v0.2.0",
				UpdateAvailable: true,
			},
		},
		{
			name:           "dev_version_suppressed",
			currentVersion: "dev",
			baseURL:        DefaultBaseURL,
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "dev",
				LatestVersion:   "desktop/v0.2.0",
				ReleaseURL:      "https://github.com/azylman/aerial/releases/tag/desktop/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "empty_version_suppressed",
			currentVersion: "",
			baseURL:        DefaultBaseURL,
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "",
				LatestVersion:   "desktop/v0.2.0",
				ReleaseURL:      "https://github.com/azylman/aerial/releases/tag/desktop/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "ignores_vm_and_prerelease_only_feed",
			currentVersion: "0.1.0",
			baseURL:        DefaultBaseURL,
			feedBody:       vmOnlyFeed,
			statusCode:     http.StatusOK,
			want: DesktopUpdateInfo{
				CurrentVersion:  "0.1.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "http_error_propagated",
			currentVersion: "0.1.0",
			baseURL:        DefaultBaseURL,
			statusCode:     http.StatusBadGateway,
			wantErr:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.statusCode != http.StatusOK {
					w.WriteHeader(tc.statusCode)
					return
				}
				w.Header().Set("Content-Type", "application/atom+xml")
				_, _ = w.Write([]byte(tc.feedBody))
			}))
			t.Cleanup(srv.Close)

			fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
				BaseURL:         tc.baseURL,
				ReleasesFeedURL: srv.URL,
				HTTPClient:      srv.Client(),
			})

			got, err := fetcher.CheckDesktopUpdate(t.Context(), tc.currentVersion)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestReleaseFetcher_CheckVMUpdate(t *testing.T) {
	t.Parallel()

	const sampleFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><id>tag:github.com,2008:Repository/12345/desktop/v9.9.9</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/vm/v0.3.0-rc.1</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/vm/v0.2.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/12345/vm/v0.1.5</id></entry>
</feed>`

	tests := []struct {
		name           string
		currentVersion string
		feedBody       string
		statusCode     int
		want           VMUpdateInfo
		wantErr        bool
	}{
		{
			name:           "newer_vm_release_available",
			currentVersion: "vm/v0.1.5",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: VMUpdateInfo{
				CurrentVersion:  "vm/v0.1.5",
				LatestVersion:   "vm/v0.2.0",
				UpdateAvailable: true,
			},
		},
		{
			name:           "already_up_to_date",
			currentVersion: "vm/v0.2.0",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: VMUpdateInfo{
				CurrentVersion:  "vm/v0.2.0",
				LatestVersion:   "vm/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "ahead_of_latest",
			currentVersion: "vm/v0.2.1",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: VMUpdateInfo{
				CurrentVersion:  "vm/v0.2.1",
				LatestVersion:   "vm/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "dev_version_suppressed",
			currentVersion: "dev",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: VMUpdateInfo{
				CurrentVersion:  "dev",
				LatestVersion:   "vm/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "latest_version_suppressed",
			currentVersion: "latest",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: VMUpdateInfo{
				CurrentVersion:  "latest",
				LatestVersion:   "vm/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "empty_version_suppressed",
			currentVersion: "",
			feedBody:       sampleFeed,
			statusCode:     http.StatusOK,
			want: VMUpdateInfo{
				CurrentVersion:  "",
				LatestVersion:   "vm/v0.2.0",
				UpdateAvailable: false,
			},
		},
		{
			name:           "http_error_propagated",
			currentVersion: "vm/v0.1.5",
			statusCode:     http.StatusBadGateway,
			wantErr:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.statusCode != http.StatusOK {
					w.WriteHeader(tc.statusCode)
					return
				}
				w.Header().Set("Content-Type", "application/atom+xml")
				_, _ = w.Write([]byte(tc.feedBody))
			}))
			t.Cleanup(srv.Close)

			fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
				ReleasesFeedURL: srv.URL,
				HTTPClient:      srv.Client(),
			})

			got, err := fetcher.CheckVMUpdate(t.Context(), tc.currentVersion)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
