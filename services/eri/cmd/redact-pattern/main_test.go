package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestRun_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		secrets     map[string]string
		extra       string
		withExtra   bool
		noOut       bool
		statements  bool
		extraArgs   []string
		missingFile bool
		wantCode    int
		wantStdout  string
		wantGroups  int
		matches     []string
		nonMatches  []string
	}{
		{
			name:       "secrets dir and extra file",
			secrets:    map[string]string{"API_KEY": "dummy_api_value_one", "DB_PASS": "dummy \"db\" pass.*", ".hidden": "dummy_hidden_value"},
			extra:      "dummy-canary-value\n\n  \nabc\n",
			withExtra:  true,
			wantCode:   0,
			wantStdout: "redact-pattern: wrote pattern for 4 values\n",
			matches:    []string{"k=dummy_api_value_one;", `x dummy "db" pass.* y`, "span dummy-canary-value end", "ZHVtbXktY2FuYXJ5LXZhbHVl"},
			nonMatches: []string{"dummy_hidden_value", "abc", "dummy db pass"},
		},
		{
			name:       "statements and pattern from one run",
			secrets:    map[string]string{"API_KEY": "dummy_api_value_one", "DB_PASS": "dummy \"db\" pass.*", ".hidden": "dummy_hidden_value"},
			extra:      "dummy-canary-value\n\n  \nabc\n",
			withExtra:  true,
			statements: true,
			wantCode:   0,
			wantStdout: "redact-pattern: wrote pattern for 4 values\nredact-pattern: wrote statements for 4 values in 1 groups\n",
			wantGroups: 1,
			matches:    []string{"k=dummy_api_value_one;", `x dummy "db" pass.* y`, "span dummy-canary-value end", "ZHVtbXktY2FuYXJ5LXZhbHVl"},
			nonMatches: []string{"dummy_hidden_value", "abc", "dummy db pass"},
		},
		{
			name:       "statements only split into one group per value",
			secrets:    map[string]string{"API_KEY": "dummy_api_value_one", "DB_PASS": "dummy \"db\" pass.*"},
			extra:      "dummy-canary-value\nabc\n",
			withExtra:  true,
			noOut:      true,
			statements: true,
			extraArgs:  []string{"-max-pattern-bytes", "50"},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote statements for 4 values in 3 groups\n",
			wantGroups: 3,
			matches:    []string{"k=dummy_api_value_one;", `x dummy "db" pass.* y`, "span dummy-canary-value end", "ZHVtbXktY2FuYXJ5LXZhbHVl"},
			nonMatches: []string{"abc", "dummy db pass"},
		},
		{
			name:       "empty secrets statements match nothing",
			secrets:    map[string]string{},
			noOut:      true,
			statements: true,
			wantCode:   0,
			wantStdout: "redact-pattern: wrote statements for 0 values in 0 groups\n",
			wantGroups: 1,
			nonMatches: []string{"", "anything"},
		},
		{
			name:       "invalid utf-8 value fails statements",
			secrets:    map[string]string{"API_KEY": "dummy\xffvalue"},
			noOut:      true,
			statements: true,
			wantCode:   1,
		},
		{
			name:      "unwritable statements path fails",
			secrets:   map[string]string{"API_KEY": "dummy_api_value_six"},
			noOut:     true,
			extraArgs: []string{"-statements-out", "/nonexistent-redact-dir/statements.yaml"},
			wantCode:  1,
		},
		{
			name:      "non-positive max pattern bytes fails",
			secrets:   map[string]string{"API_KEY": "dummy_api_value_seven"},
			extraArgs: []string{"-max-pattern-bytes", "0"},
			wantCode:  2,
		},
		{
			name:       "empty secrets dir without extra file matches nothing",
			secrets:    map[string]string{},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote pattern for 0 values\n",
			nonMatches: []string{"", "anything"},
		},
		{
			name:        "missing extra file fails",
			secrets:     map[string]string{"API_KEY": "dummy_api_value_two"},
			withExtra:   true,
			missingFile: true,
			wantCode:    1,
		},
		{
			name:      "unknown flag fails",
			secrets:   map[string]string{"API_KEY": "dummy_api_value_four"},
			extraArgs: []string{"-bogus"},
			wantCode:  2,
		},
		{
			name:      "unwritable out path fails",
			secrets:   map[string]string{"API_KEY": "dummy_api_value_five"},
			extraArgs: []string{"-out", "/nonexistent-redact-dir/pattern"},
			wantCode:  1,
		},
		{
			name:     "missing out flag fails",
			secrets:  map[string]string{"API_KEY": "dummy_api_value_three"},
			noOut:    true,
			wantCode: 2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			args := buildArgs(t, root, tc.secrets, tc.extra, tc.withExtra, tc.missingFile, tc.noOut, tc.statements)
			args = append(args, tc.extraArgs...)

			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			require.Equal(t, tc.wantCode, code, "run() (stderr %q)", stderr.String())
			if tc.wantStdout != "" {
				assert.Equal(t, tc.wantStdout, stdout.String(), "stdout")
			}
			assertNoLeak(t, stdout.String()+stderr.String(), tc.secrets, tc.extra)
			if tc.wantCode == 0 && !tc.noOut {
				assertPattern(t, filepath.Join(root, "pattern"), tc.matches, tc.nonMatches)
			}
			if tc.wantCode == 0 && tc.statements {
				assertStatements(t, filepath.Join(root, "statements.yaml"), tc.wantGroups, tc.matches, tc.nonMatches)
			}
		})
	}
}

func buildArgs(t *testing.T, root string, secrets map[string]string, extra string, withExtra, missingFile, noOut, statements bool) []string {
	t.Helper()
	secretsDir := filepath.Join(root, "secrets")
	require.NoError(t, os.Mkdir(secretsDir, 0o700))
	for k, v := range secrets {
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, k), []byte(v+"\n"), 0o600))
	}
	args := []string{"-secrets-dir", secretsDir}
	if !noOut {
		args = append(args, "-out", filepath.Join(root, "pattern"))
	}
	if statements {
		args = append(args, "-statements-out", filepath.Join(root, "statements.yaml"))
	}
	if !withExtra {
		return args
	}
	extraPath := filepath.Join(root, "extra")
	if !missingFile {
		require.NoError(t, os.WriteFile(extraPath, []byte(extra), 0o600))
	}
	return append(args, "-extra-file", extraPath)
}

func assertNoLeak(t *testing.T, output string, secrets map[string]string, extra string) {
	t.Helper()
	values := make([]string, 0, len(secrets))
	for _, v := range secrets {
		values = append(values, v)
	}
	for line := range strings.SplitSeq(extra, "\n") {
		values = append(values, line)
	}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			assert.NotContains(t, output, v, "output leaked a configured value")
		}
	}
}

func assertPattern(t *testing.T, outPath string, matches, nonMatches []string) {
	t.Helper()
	body, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assertMatches(t, []*regexp.Regexp{compileBody(t, string(body))}, matches, nonMatches)
}

// compileBody compiles an OTTL-escaped pattern body.
func compileBody(t *testing.T, body string) *regexp.Regexp {
	t.Helper()
	re, err := regexp.Compile(strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(body))
	require.NoError(t, err, "pattern does not compile")
	return re
}

// assertMatches checks each match is redacted by applying every pattern in order and that
// each non-match survives untouched.
func assertMatches(t *testing.T, res []*regexp.Regexp, matches, nonMatches []string) {
	t.Helper()
	redact := func(s string) string {
		for _, re := range res {
			s = re.ReplaceAllString(s, "[REDACTED]")
		}
		return s
	}
	for _, s := range matches {
		assert.Contains(t, redact(s), "[REDACTED]", "patterns should redact %q", s)
	}
	for _, s := range nonMatches {
		assert.Equal(t, s, redact(s), "patterns should not touch %q", s)
	}
}

// statementBody extracts the OTTL-escaped pattern literal from a redaction statement.
var statementBody = regexp.MustCompile(`"((?:[^"\\]|\\.)*)", "\[REDACTED\]"\)$`)

// assertStatements parses the statements YAML, checks its 4 contexts carry 8 statements (the live config's 8 shapes)
// per group with every field listing the same group patterns in the same order, then
// checks redaction through those patterns.
func assertStatements(t *testing.T, path string, wantGroups int, matches, nonMatches []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var got []statementContext
	require.NoError(t, yaml.Unmarshal(data, &got), "statements YAML does not parse")
	contexts := make([]string, len(got))
	total := 0
	var groupBodies []string
	for i, c := range got {
		contexts[i] = c.Context
		total += len(c.Statements)
		for j, st := range c.Statements {
			m := statementBody.FindStringSubmatch(st)
			require.NotNil(t, m, "statement %q has no pattern literal", st)
			if i == 0 {
				groupBodies = append(groupBodies, m[1])
			} else {
				assert.Equal(t, groupBodies[j%len(groupBodies)], m[1], "context %s statement %d uses a different pattern than group %d", c.Context, j, j%len(groupBodies))
			}
		}
	}
	assert.Equal(t, []string{"resource", "scope", "span", "spanevent"}, contexts, "contexts")
	require.Len(t, groupBodies, wantGroups, "groups")
	require.Equal(t, 8*wantGroups, total, "statements")
	res := make([]*regexp.Regexp, len(groupBodies))
	for i, b := range groupBodies {
		res[i] = compileBody(t, b)
	}
	assertMatches(t, res, matches, nonMatches)
}

func TestGroupValues_TableDriven(t *testing.T) {
	t.Parallel()
	// OTTL-escaped pattern sizes (hand-checked against sanitizer.ValuePattern):
	// alpha-secret-0001 = 41, beta-secret-0002 = 39, gamma-secret-03 = 36,
	// alpha+beta = 81, alpha+beta+gamma = 118, beta+gamma = 76.
	const (
		alpha = "alpha-secret-0001"
		beta  = "beta-secret-0002"
		gamma = "gamma-secret-03"
	)
	tests := []struct {
		name     string
		values   []string
		maxBytes int
		want     [][]string
	}{
		{name: "empty input", values: nil, maxBytes: 8192, want: [][]string{}},
		{name: "all fit in one group longest first", values: []string{gamma, alpha, beta}, maxBytes: 8192, want: [][]string{{alpha, beta, gamma}}},
		{name: "packs up to the exact budget", values: []string{gamma, beta, alpha}, maxBytes: 81, want: [][]string{{alpha, beta}, {gamma}}},
		{name: "one byte under budget splits", values: []string{gamma, beta, alpha}, maxBytes: 80, want: [][]string{{alpha}, {beta, gamma}}},
		{name: "oversized single value gets its own group", values: []string{gamma, alpha}, maxBytes: 40, want: [][]string{{alpha}, {gamma}}},
		{name: "superstring lands before its substring", values: []string{"token-1234", "prefix-token-1234-suffix"}, maxBytes: 1, want: [][]string{{"prefix-token-1234-suffix"}, {"token-1234"}}},
		{name: "equal lengths order lexically", values: []string{"wxyz-002", "abcd-001"}, maxBytes: 1, want: [][]string{{"abcd-001"}, {"wxyz-002"}}},
		{name: "duplicates and unregistered short values drop", values: []string{"xyz", alpha, " " + alpha + " ", ""}, maxBytes: 8192, want: [][]string{{alpha}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, groupValues(tc.values, tc.maxBytes), "groupValues()")
		})
	}
}

func TestRenderStatements_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		patterns []string
		want     []statementContext
		wantErr  bool
	}{
		{
			name:     "one escaped pattern",
			patterns: []string{`a\\.b\"c`},
			want: []statementContext{
				{Context: "resource", Statements: []string{`replace_all_patterns(resource.attributes, "value", "a\\.b\"c", "[REDACTED]")`}},
				{Context: "scope", Statements: []string{
					`replace_all_patterns(scope.attributes, "value", "a\\.b\"c", "[REDACTED]")`,
					`replace_pattern(scope.name, "a\\.b\"c", "[REDACTED]")`,
				}},
				{Context: "span", Statements: []string{
					`replace_all_patterns(span.attributes, "value", "a\\.b\"c", "[REDACTED]")`,
					`replace_pattern(span.name, "a\\.b\"c", "[REDACTED]")`,
					`replace_pattern(span.status.message, "a\\.b\"c", "[REDACTED]")`,
				}},
				{Context: "spanevent", Statements: []string{
					`replace_pattern(spanevent.name, "a\\.b\"c", "[REDACTED]")`,
					`replace_all_patterns(spanevent.attributes, "value", "a\\.b\"c", "[REDACTED]")`,
				}},
			},
		},
		{
			name:     "groups stay in order per field",
			patterns: []string{"p1", "it's\n%s"},
			want: []statementContext{
				{Context: "resource", Statements: []string{
					`replace_all_patterns(resource.attributes, "value", "p1", "[REDACTED]")`,
					"replace_all_patterns(resource.attributes, \"value\", \"it's\n%s\", \"[REDACTED]\")",
				}},
				{Context: "scope", Statements: []string{
					`replace_all_patterns(scope.attributes, "value", "p1", "[REDACTED]")`,
					"replace_all_patterns(scope.attributes, \"value\", \"it's\n%s\", \"[REDACTED]\")",
					`replace_pattern(scope.name, "p1", "[REDACTED]")`,
					"replace_pattern(scope.name, \"it's\n%s\", \"[REDACTED]\")",
				}},
				{Context: "span", Statements: []string{
					`replace_all_patterns(span.attributes, "value", "p1", "[REDACTED]")`,
					"replace_all_patterns(span.attributes, \"value\", \"it's\n%s\", \"[REDACTED]\")",
					`replace_pattern(span.name, "p1", "[REDACTED]")`,
					"replace_pattern(span.name, \"it's\n%s\", \"[REDACTED]\")",
					`replace_pattern(span.status.message, "p1", "[REDACTED]")`,
					"replace_pattern(span.status.message, \"it's\n%s\", \"[REDACTED]\")",
				}},
				{Context: "spanevent", Statements: []string{
					`replace_pattern(spanevent.name, "p1", "[REDACTED]")`,
					"replace_pattern(spanevent.name, \"it's\n%s\", \"[REDACTED]\")",
					`replace_all_patterns(spanevent.attributes, "value", "p1", "[REDACTED]")`,
					"replace_all_patterns(spanevent.attributes, \"value\", \"it's\n%s\", \"[REDACTED]\")",
				}},
			},
		},
		{name: "invalid utf-8 refused", patterns: []string{"ok", "bad\xff"}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, err := renderStatements(tc.patterns)
			if tc.wantErr {
				require.Error(t, err, "renderStatements()")
				return
			}
			require.NoError(t, err, "renderStatements()")
			var got []statementContext
			require.NoError(t, yaml.Unmarshal(doc, &got), "rendered YAML does not parse")
			assert.Equal(t, tc.want, got, "statements")
		})
	}
}

func TestRunValuesOut_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		files      map[string]string
		subdirs    []string
		symlinks   map[string]string
		extraArgs  []string
		missingDir bool
		wantCode   int
		wantStdout string
		wantValues []byte
	}{
		{
			name: "sorted raw bytes with NUL delimiter preserves JSON and PEM",
			files: map[string]string{
				"Z_TOKEN":    "dummy_z_secret\n",
				"A_JSON":     `{"client_secret":"dummy_json_secret","nested":{"k":"v"}}`,
				"M_PEM":      "-----BEGIN " + "PRIVATE KEY-----\ndummy_pem_line\n-----END " + "PRIVATE KEY-----\n",
				".hidden":    "dummy_hidden_secret",
				"..2026_dir": "dummy_k8s_meta",
			},
			subdirs:    []string{"subdir", "nested.dir"},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote 3 secret values\n",
			wantValues: []byte("{\"client_secret\":\"dummy_json_secret\",\"nested\":{\"k\":\"v\"}}\x00" +
				"-----BEGIN " + "PRIVATE KEY-----\ndummy_pem_line\n-----END " + "PRIVATE KEY-----\n\x00" +
				"dummy_z_secret\n\x00"),
		},
		{
			name: "symlinks to regular files are followed",
			files: map[string]string{
				"..data_target": "dummy_symlink_target",
			},
			symlinks: map[string]string{
				"LINK_SECRET": "..data_target",
			},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote 1 secret values\n",
			wantValues: []byte("dummy_symlink_target\x00"),
		},
		{
			name:       "empty secrets dir writes empty file",
			files:      map[string]string{},
			subdirs:    []string{"only_a_dir"},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote 0 secret values\n",
			wantValues: []byte{},
		},
		{
			name:       "missing secrets dir fails",
			missingDir: true,
			wantCode:   1,
		},
		{
			name:      "unwritable values-out path fails",
			files:     map[string]string{"API_KEY": "dummy_api_secret"},
			extraArgs: []string{"-values-out", "/nonexistent-redact-dir/values"},
			wantCode:  1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			secretsDir := filepath.Join(root, "secrets")
			if !tc.missingDir {
				require.NoError(t, os.Mkdir(secretsDir, 0o700))
				for _, sub := range tc.subdirs {
					require.NoError(t, os.Mkdir(filepath.Join(secretsDir, sub), 0o700))
				}
				for k, v := range tc.files {
					require.NoError(t, os.WriteFile(filepath.Join(secretsDir, k), []byte(v), 0o600))
				}
				for link, target := range tc.symlinks {
					require.NoError(t, os.Symlink(target, filepath.Join(secretsDir, link)))
				}
			}

			outPath := filepath.Join(root, "values")
			args := []string{"-secrets-dir", secretsDir, "-values-out", outPath}
			if len(tc.extraArgs) > 0 {
				args = []string{"-secrets-dir", secretsDir}
				args = append(args, tc.extraArgs...)
			}

			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			require.Equal(t, tc.wantCode, code, "run() (stderr %q)", stderr.String())
			assertNoLeak(t, stdout.String()+stderr.String(), tc.files, "")
			if tc.wantStdout != "" {
				assert.Equal(t, tc.wantStdout, stdout.String(), "stdout")
			}
			if tc.wantCode == 0 {
				got, err := os.ReadFile(outPath)
				require.NoError(t, err)
				assert.Equal(t, tc.wantValues, got, "values output bytes")
			}
		})
	}
}

func TestEscapeLuaString_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty string", in: "", want: `""`},
		{name: "printable ascii", in: "abc-XYZ_019!#$%&'()*+,-./:;<=>?@[]^`{|}~ ", want: `"abc-XYZ_019!#$%&'()*+,-./:;<=>?@[]^` + "`" + `{|}~ "`},
		{name: "quotes backslashes newlines cr", in: "a\\b\"c\nd\re", want: `"a\\b\"c\nd\re"`},
		{name: "nul before digits uses 3-digit escape", in: "\x00123", want: `"\000123"`},
		{name: "control chars and del", in: "\t\x01\x1f\x7f", want: `"\009\001\031\127"`},
		{name: "non-ascii and invalid utf8 bytes", in: "\x80\xfe\xff", want: `"\128\254\255"`},
		{name: "json escaped spelling roundtrip form", in: `\\\"\n`, want: `"\\\\\\\"\\n"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, escapeLuaString(tc.in), "escapeLuaString()")
		})
	}
}

func TestExtractFTSTargets_TableDriven(t *testing.T) {
	t.Parallel()
	const pemHeader = "-----BEGIN " + "PRIVATE KEY-----"
	const pemFooter = "-----END " + "PRIVATE KEY-----"
	tests := []struct {
		name        string
		files       map[string]string
		subdirs     []string
		symlinks    map[string]string
		missingDir  bool
		wantErr     bool
		wantValues  int
		wantNoJSON  int
		wantTargets []string
	}{
		{
			name: "json nested keys pem plain escaping and dedup",
			files: map[string]string{
				"01_json": `{
					"token": "tok_alpha_0001",
					"access_token": "acc_token_0002",
					"empty_password": "",
					"password": "",
					"other": "ignored_non_secret_value",
					"nested": {
						"refresh_token": "ref_token_0003",
						"client_secret": "cli_secret_0004",
						"items": [
							{"password": "pw_with\"quote\\slash\nline"},
							{"private_key": "` + pemHeader + `\npem_json_body_line\n` + pemFooter + `\n"}
						]
					}
				}`,
				"02_pem":     pemHeader + "\r\npem_line_one\r\n\r\npem_line_two\n" + pemFooter + "\n",
				"03_plain":   "plain\"val\\x\ny\r\n",
				"04_double":  "plain_double_nl\n\n",
				"05_empty":   "",
				"06_dup":     "tok_alpha_0001\n",
				".hidden":    "hidden_should_skip",
				"07_no_keys": `{"unrelated":"keep_me"}`,
				"08_bad_j":   `{not-valid-json`,
			},
			subdirs:    []string{"ignored_dir"},
			wantValues: 7,
			wantNoJSON: 2,
			wantTargets: []string{
				pemHeader + `\npem_json_body_line\n` + pemFooter + `\n`,
				pemHeader + "\npem_json_body_line\n" + pemFooter + "\n",
				"pw_with\\\"quote\\\\slash\\nline",
				"pw_with\"quote\\slash\nline",
				"pem_json_body_line",
				"plain_double_nl\\n",
				"plain\\\"val\\\\x\\ny",
				"plain_double_nl\n",
				"cli_secret_0004",
				"acc_token_0002",
				"ref_token_0003",
				"tok_alpha_0001",
				"plain\"val\\x\ny",
				"pem_line_one",
				"pem_line_two",
			},
		},
		{
			name: "longest first with lexicographic tie break",
			files: map[string]string{
				"a_sub":   "secret_mid\n",
				"b_super": "prefix_secret_mid_suffix\n",
				"c_tie2":  "same_len_b\n",
				"d_tie1":  "same_len_a\n",
			},
			wantValues: 4,
			wantNoJSON: 0,
			wantTargets: []string{
				"prefix_secret_mid_suffix",
				"same_len_a",
				"same_len_b",
				"secret_mid",
			},
		},
		{
			name: "symlinks to regular files are followed",
			files: map[string]string{
				"..data_secret": "symlinked_secret_val\r\n",
			},
			symlinks: map[string]string{
				"LINK": "..data_secret",
			},
			wantValues:  1,
			wantNoJSON:  0,
			wantTargets: []string{"symlinked_secret_val"},
		},
		{
			name:        "empty secrets dir",
			files:       map[string]string{},
			subdirs:     []string{"only_dir"},
			wantValues:  0,
			wantNoJSON:  0,
			wantTargets: []string{},
		},
		{
			name:       "missing secrets dir returns error",
			missingDir: true,
			wantErr:    true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			secretsDir := filepath.Join(root, "secrets")
			if !tc.missingDir {
				require.NoError(t, os.Mkdir(secretsDir, 0o700))
				for _, sub := range tc.subdirs {
					require.NoError(t, os.Mkdir(filepath.Join(secretsDir, sub), 0o700))
				}
				for k, v := range tc.files {
					require.NoError(t, os.WriteFile(filepath.Join(secretsDir, k), []byte(v), 0o600))
				}
				for link, target := range tc.symlinks {
					require.NoError(t, os.Symlink(target, filepath.Join(secretsDir, link)))
				}
			}

			got, err := extractFTSTargets(secretsDir)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantValues, got.values, "values count")
			assert.Equal(t, tc.wantNoJSON, got.jsonWithoutSecrets, "jsonWithoutSecrets count")
			assert.Equal(t, tc.wantTargets, got.targets, "targets")
		})
	}
}

var (
	blockedFTSGlobals = regexp.MustCompile(`\b(io|os|debug|jit|ffi|package|coroutine|module|load|loadfile|loadstring|dofile|print|warn)\b`)
	targetsBlockRE    = regexp.MustCompile(`(?s)local targets = \{.*?\n\}`)
)

func TestRunFTSScriptOut_TableDriven(t *testing.T) {
	t.Parallel()
	const pemHeader = "-----BEGIN " + "CERTIFICATE-----"
	const pemFooter = "-----END " + "CERTIFICATE-----"
	tests := []struct {
		name           string
		files          map[string]string
		extraArgs      []string
		missingDir     bool
		withValuesOut  bool
		wantCode       int
		wantStdout     string
		wantStderrSubs []string
		wantTargets    []string
	}{
		{
			name: "generates self-contained fts script with escaping and warnings",
			files: map[string]string{
				"A_JSON":   `{"access_token":"dummy_fts_json_token"}`,
				"B_PEM":    pemHeader + "\ndummy_fts_pem_body\n" + pemFooter + "\n",
				"C_TRICKY": "q\"b\\n\nr\r\x001\xfe\xff\n",
				"D_NOKEYS": `{"host":"example.local"}`,
				".hidden":  "dummy_hidden_fts_secret",
			},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote fts script with 4 targets from 4 secret values\n",
			wantStderrSubs: []string{
				"WARNING: 1 JSON secret values had no recognized secret fields",
			},
			wantTargets: []string{
				"dummy_fts_json_token",
				"dummy_fts_pem_body",
				`q\\\"b\\\\n\\nr\r\0001\254\255`,
				`q\"b\\n\nr\r\0001\254\255`,
			},
		},
		{
			name: "coexists with values-out in single invocation",
			files: map[string]string{
				"TOKEN": "dummy_coexist_token\n",
			},
			withValuesOut: true,
			wantCode:      0,
			wantStdout:    "redact-pattern: wrote 1 secret values\nredact-pattern: wrote fts script with 1 targets from 1 secret values\n",
			wantTargets:   []string{"dummy_coexist_token"},
		},
		{
			name:       "empty secrets dir writes inert script and warns",
			files:      map[string]string{},
			wantCode:   0,
			wantStdout: "redact-pattern: wrote fts script with 0 targets from 0 secret values\n",
			wantStderrSubs: []string{
				"WARNING: 0 redaction targets loaded from 0 secret values; logs pass through unredacted",
			},
			wantTargets: []string{},
		},
		{
			name:       "missing secrets dir fails",
			missingDir: true,
			wantCode:   1,
		},
		{
			name:      "unwritable fts-script-out path fails",
			files:     map[string]string{"TOKEN": "dummy_unwritable_fts_secret"},
			extraArgs: []string{"-fts-script-out", "/nonexistent-redact-dir/redact.lua"},
			wantCode:  1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			secretsDir := filepath.Join(root, "secrets")
			if !tc.missingDir {
				require.NoError(t, os.Mkdir(secretsDir, 0o700))
				for k, v := range tc.files {
					require.NoError(t, os.WriteFile(filepath.Join(secretsDir, k), []byte(v), 0o600))
				}
			}

			ftsPath := filepath.Join(root, "redact.lua")
			valuesPath := filepath.Join(root, "values")
			args := []string{"-secrets-dir", secretsDir}
			if tc.withValuesOut {
				args = append(args, "-values-out", valuesPath)
			}
			if len(tc.extraArgs) > 0 {
				args = append(args, tc.extraArgs...)
			} else {
				args = append(args, "-fts-script-out", ftsPath)
			}

			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			require.Equal(t, tc.wantCode, code, "run() (stderr %q)", stderr.String())
			assertNoLeak(t, stdout.String()+stderr.String(), tc.files, "")
			if tc.wantStdout != "" {
				assert.Equal(t, tc.wantStdout, stdout.String(), "stdout")
			}
			for _, sub := range tc.wantStderrSubs {
				assert.Contains(t, stderr.String(), sub, "stderr warning")
			}
			if tc.wantCode != 0 {
				return
			}
			if tc.withValuesOut {
				vals, err := os.ReadFile(valuesPath)
				require.NoError(t, err)
				assert.Equal(t, []byte("dummy_coexist_token\n\x00"), vals)
			}
			info, err := os.Stat(ftsPath)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "fts script permissions")

			data, err := os.ReadFile(ftsPath)
			require.NoError(t, err)
			script := string(data)

			var wantBlock strings.Builder
			wantBlock.WriteString("local targets = {\n")
			for _, lit := range tc.wantTargets {
				wantBlock.WriteString("  \"")
				wantBlock.WriteString(lit)
				wantBlock.WriteString("\",\n")
			}
			wantBlock.WriteString("}")
			gotBlock := targetsBlockRE.FindString(script)
			assert.Equal(t, wantBlock.String(), gotBlock, "targets table block")

			codeWithoutTargets := targetsBlockRE.ReplaceAllString(script, "")
			assert.Nil(t, blockedFTSGlobals.FindStringSubmatch(codeWithoutTargets), "script must not reference FTS-blocked globals")
			assert.Contains(t, script, `local fb = require("fluentbit")`)
			assert.Contains(t, script, "string.find, string.sub, table.concat")
			assert.Contains(t, script, "ipairs(")
			assert.Contains(t, script, "function process(log)")
			assert.Contains(t, script, "return fb.KEEP")
			assert.Contains(t, script, "v:keys()")
			assert.Contains(t, script, "v:len()")
			assert.Contains(t, script, "child:type()")
			assert.Contains(t, script, "child:value()")
			assert.Contains(t, script, "container:set(k, s)")
			assert.NotContains(t, script, "dummy_hidden_fts_secret")
		})
	}
}
