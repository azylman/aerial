package configrepo

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsPlaceholder(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"": true, "  ": true, "Example-User": true,
		"your-github-username": true, "example-repo": true, "alice": false,
	}
	for v, want := range cases {
		assert.Equal(t, want, IsPlaceholder(v), v)
	}
}

func TestParseRepoURL(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, owner, repo string }{
		{"https", "https://github.com/a/b", "a", "b"},
		{"http git", " http://github.com/a/b.git ", "a", "b"},
		{"ssh", "ssh://git@github.com/a/b.git", "a", "b"},
		{"scp", "git@github.com:a/b.git", "a", "b"},
		{"slashes", "https://github.com/a/b/", "a", "b"},
		{"malformed", "https://github.com/a", "", ""},
		{"other host", "https://x.com/a/b", "", ""},
		{"placeholder", "https://github.com/example-user/b", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o, r := ParseRepoURL(tc.in)
			assert.Equal(t, tc.owner, o)
			assert.Equal(t, tc.repo, r)
		})
	}
}

func TestRootConfigPathFromServicePath(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "", RootConfigPathFromServicePath(""))
	assert.Equal(t, "/cfg/config.yaml", RootConfigPathFromServicePath("/cfg/services/coven/coven.yaml"))
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolve(t *testing.T) {
	t.Parallel()
	full := []byte("config_repo:\n  owner: yo\n  name: yn\n  github_app_id: y1\n  github_app_installation_id: y2\ngithub_app_id: top1\ngithub_app_installation_id: top2\n")
	top := []byte("config_repo:\n  owner: example-user\ngithub_app_id: top1\ngithub_app_installation_id: top2\n")
	legacy := LegacyValues{Owner: "/lo/", Name: "ln", GitHubAppID: "l1", GitHubAppInstallationID: "l2"}
	e := map[string]string{"AERIAL_CONFIG_REPO_URL": "https://github.com/eo/en", "GITHUB_APP_ID": "e1", "GITHUB_APP_INSTALLATION_ID": "e2"}
	tests := []struct {
		name   string
		data   []byte
		legacy LegacyValues
		getenv map[string]string
		want   ConfigRepo
	}{
		{"yaml wins", full, legacy, e, ConfigRepo{"yo", "yn", "y1", "y2"}},
		{"top-level app ids and legacy owner", top, legacy, e, ConfigRepo{"lo", "ln", "top1", "top2"}},
		{"legacy", nil, legacy, e, ConfigRepo{"lo", "ln", "l1", "l2"}},
		{"env", nil, LegacyValues{Owner: "your-github-username"}, e, ConfigRepo{"eo", "en", "e1", "e2"}},
		{"nil getenv", nil, LegacyValues{}, nil, ConfigRepo{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var getenv func(string) string
			if tc.getenv != nil {
				getenv = env(tc.getenv)
			}
			got, err := Resolve(tc.data, tc.legacy, getenv)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	_, err := Resolve([]byte("config_repo: [x"), LegacyValues{}, nil)
	require.Error(t, err)
}

func TestLoad(t *testing.T) {
	t.Parallel()
	ok := func(string) ([]byte, error) { return []byte("config_repo:\n  owner: o\n"), nil }
	missing := func(string) ([]byte, error) { return nil, os.ErrNotExist }
	bad := func(string) ([]byte, error) { return nil, errors.New("boom") }

	got, err := Load("p", ok, LegacyValues{}, nil)
	require.NoError(t, err)
	assert.Equal(t, "o", got.Owner)

	got, err = Load("p", missing, LegacyValues{Owner: "l"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "l", got.Owner)

	_, err = Load("p", bad, LegacyValues{}, nil)
	require.Error(t, err)

	got, err = Load("", ok, LegacyValues{Owner: "l"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "l", got.Owner)

	got, err = Load("p", nil, LegacyValues{Owner: "l"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "l", got.Owner)
}
