package store

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/preview/internal/model"
)

type inlineCase struct {
	name        string
	entries     []tarEntry
	wantContain []string
	wantAbsent  []string
	wantExact   string
}

func runInlineCases(t *testing.T, tests []inlineCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, err := New(defaultTestConfig(t.TempDir()))
			require.NoError(t, err)

			raw := buildTar(t, tc.entries)
			var rawTotal int64
			for _, e := range tc.entries {
				rawTotal += int64(len(e.body))
			}

			meta, err := st.PublishTar(t.Context(), "inline-case", "Inline", time.Hour, bytes.NewReader(raw))
			require.NoError(t, err)

			root, err := st.OpenSiteRoot("inline-case")
			require.NoError(t, err)
			defer func() {
				assert.NoError(t, root.Close())
			}()

			got, err := root.ReadFile("index.html")
			require.NoError(t, err)
			gotStr := string(got)

			if tc.wantExact != "" {
				assert.Equal(t, tc.wantExact, gotStr)
				assert.Equal(t, rawTotal, meta.BytesTotal)
			}
			for _, sub := range tc.wantContain {
				assert.Contains(t, gotStr, sub)
			}
			for _, sub := range tc.wantAbsent {
				assert.NotContains(t, gotStr, sub)
			}

			var origIndexLen int64
			for _, e := range tc.entries {
				if e.name == "index.html" {
					origIndexLen = int64(len(e.body))
				}
			}
			assert.Equal(t, rawTotal+int64(len(got))-origIndexLen, meta.BytesTotal)
		})
	}
}

func TestStore_PublishTar_InlineAssets(t *testing.T) {
	t.Parallel()

	fontBytes := []byte("fake-woff2-font-data")
	fontB64 := base64.StdEncoding.EncodeToString(fontBytes)
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	pngB64 := base64.StdEncoding.EncodeToString(pngBytes)

	runInlineCases(t, []inlineCase{
		{
			name: "vite multi-file dist inlines module js css fonts images and strips preload and manifest",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<!doctype html><html><head>` +
						`<link rel="manifest" href="/manifest.webmanifest">` +
						`<link rel="modulepreload" crossorigin href="/assets/vendor.js">` +
						`<link href="/assets/app.css" rel="stylesheet" crossorigin>` +
						`<link rel="icon" href="/favicon.svg">` +
						`<link rel="alternate stylesheet" href="/assets/alt.css">` +
						`<script type="module" crossorigin src="/assets/app.js"></script>` +
						`</head><body><div id="root"></div></body></html>`,
				},
				{name: "assets/app.js", body: `console.log("vite-module");`},
				{
					name: "assets/app.css",
					body: `@font-face{src:url(./inter.woff2?v=1#iefix) format("woff2")}` +
						`.bg{background:url('../img/dot.png')}` +
						`.ext{background:url("https://cdn.example.com/bg.png")}` +
						`.data{background:url("data:image/gif;base64,R0lGODlh")}` +
						`.frag{filter:url(#blur)}` +
						`.miss{background:url(./missing.png)}` +
						`.skip{src:url(./legacy.eot)}`,
				},
				{name: "assets/inter.woff2", body: string(fontBytes)},
				{name: "img/dot.png", body: string(pngBytes)},
				{name: "assets/alt.css", body: `body{color:red}`},
				{name: "assets/vendor.js", body: `console.log("vendor");`},
				{name: "manifest.webmanifest", body: `{}`},
				{name: "favicon.svg", body: `<svg/>`},
			},
			wantContain: []string{
				`<script type="module">console.log("vite-module");</script>`,
				`<style>@font-face{src:url(data:font/woff2;base64,` + fontB64 + `) format("woff2")}`,
				`.bg{background:url(data:image/png;base64,` + pngB64 + `)}`,
				`.ext{background:url("https://cdn.example.com/bg.png")}`,
				`.data{background:url("data:image/gif;base64,R0lGODlh")}`,
				`.frag{filter:url(#blur)}`,
				`.miss{background:url(./missing.png)}`,
				`.skip{src:url(./legacy.eot)}`,
				`</style>`,
				`<link rel="icon" href="/favicon.svg">`,
				`<link rel="alternate stylesheet" href="/assets/alt.css">`,
			},
			wantAbsent: []string{
				`rel="manifest"`,
				`rel="modulepreload"`,
				`src="/assets/app.js"`,
				`href="/assets/app.css"`,
			},
		},
		{
			name: "classic script escapes closing script tags and stylesheet escapes closing style tags",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<link rel="stylesheet" href="style.css" /><script src="app.js">fallback</script>`,
				},
				{name: "app.js", body: `const a = "</script>"; const b = "</SCRIPT>";`},
				{name: "style.css", body: `.x::before{content:"</style>"}`},
			},
			wantContain: []string{
				`<script>const a = "<\/script>"; const b = "<\/SCRIPT>";</script>`,
				`<style>.x::before{content:"<\/style>"}</style>`,
			},
			wantAbsent: []string{
				`fallback`,
				`src="app.js"`,
				`href="style.css"`,
			},
		},
	})
}

func TestStore_PublishTar_InlineAttrsAndScriptTypes(t *testing.T) {
	t.Parallel()

	runInlineCases(t, []inlineCase{
		{
			name: "stylesheet preserves media and title while dropping link metadata and skipping disabled",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<link rel="stylesheet" media="print" href="print.css">` +
						`<link rel="stylesheet" media="screen and (min-width: 600px)" title="Wide" crossorigin integrity="sha384-abc" href="wide.css">` +
						`<link rel="stylesheet" media="" href="plain.css">` +
						`<link rel="stylesheet" disabled href="off.css">`,
				},
				{name: "print.css", body: `body{color:black}`},
				{name: "wide.css", body: `.grid{display:grid}`},
				{name: "plain.css", body: `p{margin:0}`},
				{name: "off.css", body: `body{display:none}`},
			},
			wantContain: []string{
				`<style media="print">body{color:black}</style>`,
				`<style media="screen and (min-width: 600px)" title="Wide">.grid{display:grid}</style>`,
				`<style>p{margin:0}</style>`,
				`<link rel="stylesheet" disabled href="off.css">`,
			},
			wantAbsent: []string{
				`href="print.css"`,
				`href="wide.css"`,
				`href="plain.css"`,
				`integrity="sha384-abc"`,
				`crossorigin`,
				`display:none`,
			},
		},
		{
			name: "script inlines only executable js types and leaves non-js script blocks untouched",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<script type="text/javascript" src="a.js"></script>` +
						`<script type="application/javascript" src="b.js"></script>` +
						`<script type="" src="c.js"></script>` +
						`<script type="MODULE" src="m.js"></script>` +
						`<script type="application/json" src="data.json"></script>` +
						`<script type="text/template" src="tpl.html"></script>` +
						`<script type="importmap" src="map.json"></script>` +
						`<script type="text/javascript; charset=utf-8" src="param.js"></script>`,
				},
				{name: "a.js", body: `a();`},
				{name: "b.js", body: `b();`},
				{name: "c.js", body: `c();`},
				{name: "m.js", body: `m();`},
				{name: "data.json", body: `{"k":1}`},
				{name: "tpl.html", body: `<div>tpl</div>`},
				{name: "map.json", body: `{"imports":{}}`},
				{name: "param.js", body: `p();`},
			},
			wantContain: []string{
				`<script>a();</script>`,
				`<script>b();</script>`,
				`<script>c();</script>`,
				`<script type="module">m();</script>`,
				`<script type="application/json" src="data.json"></script>`,
				`<script type="text/template" src="tpl.html"></script>`,
				`<script type="importmap" src="map.json"></script>`,
				`<script type="text/javascript; charset=utf-8" src="param.js"></script>`,
			},
			wantAbsent: []string{
				`{"k":1}`,
				`<div>tpl</div>`,
				`{"imports":{}}`,
				`p();`,
			},
		},
	})
}

func TestStore_PublishTar_InlineIgnoredAndPreserved(t *testing.T) {
	t.Parallel()

	runInlineCases(t, []inlineCase{
		{
			name: "external cdn and data urls left untouched",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<link rel="stylesheet" href="https://cdn.example.com/a.css">` +
						`<link rel="stylesheet" href="http://cdn.example.com/b.css">` +
						`<link rel="stylesheet" href="//cdn.example.com/c.css">` +
						`<script src="https://cdn.example.com/a.js"></script>` +
						`<script src="data:text/javascript,alert(1)"></script>` +
						`<script>window.ok=true;</script>`,
				},
			},
			wantExact: `<link rel="stylesheet" href="https://cdn.example.com/a.css">` +
				`<link rel="stylesheet" href="http://cdn.example.com/b.css">` +
				`<link rel="stylesheet" href="//cdn.example.com/c.css">` +
				`<script src="https://cdn.example.com/a.js"></script>` +
				`<script src="data:text/javascript,alert(1)"></script>` +
				`<script>window.ok=true;</script>`,
		},
		{
			name: "path traversal and missing local asset references safely ignored",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<script src="../secret.js"></script>` +
						`<script src="/../secret.js"></script>` +
						`<script src="a\\b.js"></script>` +
						`<link rel="stylesheet" href="../../etc/passwd">` +
						`<link rel="stylesheet" href="/missing.css">` +
						`<script src="/missing.js"></script>` +
						`<script src="/assets/ok.js"></script>`,
				},
				{name: "assets/ok.js", body: `ok();`},
			},
			wantContain: []string{
				`<script src="../secret.js"></script>`,
				`<script src="/../secret.js"></script>`,
				`<script src="a\\b.js"></script>`,
				`<link rel="stylesheet" href="../../etc/passwd">`,
				`<link rel="stylesheet" href="/missing.css">`,
				`<script src="/missing.js"></script>`,
				`<script>ok();</script>`,
			},
		},
		{
			name: "already inlined html preserved byte-for-byte",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<!DOCTYPE html><html><head><style>body{margin:0}</style></head><body><script type="module">console.log("inlined")</script></body></html>`,
				},
			},
			wantExact: `<!DOCTYPE html><html><head><style>body{margin:0}</style></head><body><script type="module">console.log("inlined")</script></body></html>`,
		},
		{
			name: "link without rel or href and self-closing script ignored",
			entries: []tarEntry{
				{
					name: "index.html",
					body: `<link href="/a.css"><link rel="stylesheet"><script src="/a.js"/>`,
				},
				{name: "a.css", body: `body{}`},
				{name: "a.js", body: `1;`},
			},
			wantExact: `<link href="/a.css"><link rel="stylesheet"><script src="/a.js"/>`,
		},
	})
}

func TestStore_PublishTar_NoIndexHTML(t *testing.T) {
	t.Parallel()

	st, err := New(defaultTestConfig(t.TempDir()))
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "app.js", body: "console.log(1);"}})
	meta, err := st.PublishTar(t.Context(), "no-index", "No Index", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	assert.Equal(t, int64(len("console.log(1);")), meta.BytesTotal)
}

func TestStore_PublishTar_InlineMaxExtractedBytes(t *testing.T) {
	t.Parallel()

	t.Run("combined bytesTotal after inlining exceeds limit", func(t *testing.T) {
		t.Parallel()
		index := `<script src="a.js"></script><script src="a.js"></script>`
		js := strings.Repeat("x", 100)
		cfg := defaultTestConfig(t.TempDir())
		cfg.MaxExtractedBytes = int64(len(index) + len(js) + 50)
		st, err := New(cfg)
		require.NoError(t, err)

		raw := buildTar(t, []tarEntry{
			{name: "index.html", body: index},
			{name: "a.js", body: js},
		})
		_, err = st.PublishTar(t.Context(), "inline-total-cap", "Cap", time.Hour, bytes.NewReader(raw))
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})

	t.Run("base64 data URI expansion exceeds limit", func(t *testing.T) {
		t.Parallel()
		index := `<link rel="stylesheet" href="a.css">`
		css := `a{src:url(f.woff2)}b{src:url(f.woff2)}`
		font := strings.Repeat("f", 200)
		cfg := defaultTestConfig(t.TempDir())
		cfg.MaxExtractedBytes = int64(len(index) + len(css) + len(font) + 80)
		st, err := New(cfg)
		require.NoError(t, err)

		raw := buildTar(t, []tarEntry{
			{name: "index.html", body: index},
			{name: "a.css", body: css},
			{name: "f.woff2", body: font},
		})
		_, err = st.PublishTar(t.Context(), "inline-b64-cap", "Cap", time.Hour, bytes.NewReader(raw))
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})

	t.Run("single referenced asset larger than inlined index limit", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<script src="big.js"></script>`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "big.js"), []byte(strings.Repeat("j", 100)), 0o644))

		_, err := inlineIndexAssets(dir, 50)
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})
}

func TestInlineIndexAssets_EdgeGuards(t *testing.T) {
	t.Parallel()

	_, err := inlineIndexAssets(t.TempDir(), 0)
	require.Error(t, err)

	_, err = inlineIndexAssets(filepath.Join(t.TempDir(), "does-not-exist"), 1024)
	require.Error(t, err)

	// index.html as directory is ignored.
	dirIndex := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dirIndex, "index.html"), 0o755))
	delta, err := inlineIndexAssets(dirIndex, 1024)
	require.NoError(t, err)
	assert.Zero(t, delta)

	// index.html exceeding maxBytes returns ErrBundleTooLarge.
	bigIndex := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bigIndex, "index.html"), []byte(strings.Repeat("h", 64)), 0o644))
	_, err = inlineIndexAssets(bigIndex, 16)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Symlink escaping stageDir is safely ignored by os.Root.
	outside := filepath.Join(t.TempDir(), "secret.js")
	require.NoError(t, os.WriteFile(outside, []byte("secret()"), 0o644))
	symDir := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(symDir, "escape.js")))
	symHTML := `<script src="escape.js"></script>`
	require.NoError(t, os.WriteFile(filepath.Join(symDir, "index.html"), []byte(symHTML), 0o644))
	delta, err = inlineIndexAssets(symDir, 1024)
	require.NoError(t, err)
	assert.Zero(t, delta)
	got, err := os.ReadFile(filepath.Join(symDir, "index.html"))
	require.NoError(t, err)
	assert.Equal(t, symHTML, string(got))

	// Base64 encoded single asset exceeding maxBytes returns ErrBundleTooLarge.
	b64Dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(b64Dir, "index.html"), []byte(`<link rel="stylesheet" href="a.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(b64Dir, "a.css"), []byte(`a{src:url(f.woff2)}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(b64Dir, "f.woff2"), []byte(strings.Repeat("w", 40)), 0o644))
	_, err = inlineIndexAssets(b64Dir, 50)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Helper edge branches: resolveLocalAsset empty/root-relative/baseDir, limitedBuffer overflow.
	_, ok := resolveLocalAsset("   ", ".")
	assert.False(t, ok)
	rel, ok := resolveLocalAsset("assets/a.js", "")
	assert.True(t, ok)
	assert.Equal(t, "assets/a.js", rel)

	lb := limitedBuffer{limit: 4}
	require.NoError(t, lb.writeString("ab"))
	require.ErrorIs(t, lb.writeString("cde"), model.ErrBundleTooLarge)
	require.ErrorIs(t, lb.write([]byte("cde")), model.ErrBundleTooLarge)
	assert.Equal(t, "", firstNonEmptySubmatch([]byte("x"), []int{0, 1, -1, -1}))

	// Unclosed local script tag consumes until EOF cleanly.
	unclosedDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(unclosedDir, "index.html"), []byte(`<script src="a.js">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(unclosedDir, "a.js"), []byte(`1;`), 0o644))
	delta, err = inlineIndexAssets(unclosedDir, 1024)
	require.NoError(t, err)
	assert.Equal(t, int64(len(`<script>1;</script>`)-len(`<script src="a.js">`)), delta)

	// Oversized stylesheet and CSS output boundary errors.
	bigCSSDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bigCSSDir, "index.html"), []byte(`<link rel="stylesheet" href="a.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(bigCSSDir, "a.css"), []byte(strings.Repeat("a", 60)), 0o644))
	_, err = inlineIndexAssets(bigCSSDir, 50)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	cssStyleCapDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(cssStyleCapDir, "index.html"), []byte(`<link rel="stylesheet" href="a.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(cssStyleCapDir, "a.css"), []byte(`body{color:red;background:white;margin:0}`), 0o644))
	_, err = inlineIndexAssets(cssStyleCapDir, 42)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Atomic write errors: missing dir and non-empty directory at index.html.
	err = writeIndexAtomic(filepath.Join(t.TempDir(), "missing"), []byte("x"))
	require.Error(t, err)
	blockDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(blockDir, "index.html", "child"), 0o755))
	err = writeIndexAtomic(blockDir, []byte("x"))
	require.Error(t, err)
	leftovers, err := os.ReadDir(blockDir)
	require.NoError(t, err)
	require.Len(t, leftovers, 1)
	assert.Equal(t, "index.html", leftovers[0].Name())

	// Escaped script tag pushing output over maxBytes fails cleanly.
	scriptCapDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(scriptCapDir, "index.html"), []byte(`<script src="a.js"></script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(scriptCapDir, "a.js"), []byte(`"</script>1234567890"`), 0o644))
	_, err = inlineIndexAssets(scriptCapDir, 36)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Output buffer overflow while writing untouched raw tokens.
	rawCapDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(rawCapDir, "index.html"), []byte(`<script src="a.js"></script><p>tail</p>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(rawCapDir, "a.js"), []byte(`12345678901234567890`), 0o644))
	_, err = inlineIndexAssets(rawCapDir, 40)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// CSS URL reference write failing output buffer cap.
	urlCapDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(urlCapDir, "index.html"), []byte(`<link rel="stylesheet" href="a.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(urlCapDir, "a.css"), []byte(`a{src:url(f.woff2)}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(urlCapDir, "f.woff2"), []byte(`12345`), 0o644))
	_, err = inlineIndexAssets(urlCapDir, 48)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)
}

func TestInlineIndexAssets_BoundaryAndFaultPaths(t *testing.T) {
	t.Parallel()

	// Referenced font asset larger than maxBytes triggers readAssetFile error in CSS.
	bigFontDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bigFontDir, "index.html"), []byte(`<link rel="stylesheet" href="a.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(bigFontDir, "a.css"), []byte(`a{src:url(f.woff2)}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(bigFontDir, "f.woff2"), []byte(strings.Repeat("z", 100)), 0o644))
	_, err := inlineIndexAssets(bigFontDir, 50)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Symlinked index.html escaping stageDir returns open error.
	escIdxDir := t.TempDir()
	outsideIdx := filepath.Join(t.TempDir(), "outside.html")
	require.NoError(t, os.WriteFile(outsideIdx, []byte("secret"), 0o644))
	require.NoError(t, os.Symlink(outsideIdx, filepath.Join(escIdxDir, "index.html")))
	_, err = inlineIndexAssets(escIdxDir, 1024)
	require.Error(t, err)

	// Read-only stageDir causes atomic write error from inlineIndexAssets.
	roDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(roDir, "index.html"), []byte(`<script src="a.js"></script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(roDir, "a.js"), []byte(`ok();`), 0o644))
	require.NoError(t, os.Chmod(roDir, 0o555))
	t.Cleanup(func() {
		assert.NoError(t, os.Chmod(roDir, 0o755))
	})
	_, err = inlineIndexAssets(roDir, 1024)
	require.Error(t, err)

	// Opening and closing tag buffer limits for inline script and stylesheet tags.
	twoScriptDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(twoScriptDir, "index.html"), []byte(`<script src="a.js"></script><script src="b.js"></script>`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(twoScriptDir, "a.js"), []byte(strings.Repeat("a", 45)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(twoScriptDir, "b.js"), []byte(`1`), 0o644))
	_, err = inlineIndexAssets(twoScriptDir, 65)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	styleOpenCapDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(styleOpenCapDir, "index.html"), []byte(`<script src="a.js"></script><link rel="stylesheet" href="b.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(styleOpenCapDir, "a.js"), []byte(strings.Repeat("a", 47)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(styleOpenCapDir, "b.css"), []byte(`x`), 0o644))
	_, err = inlineIndexAssets(styleOpenCapDir, 65)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	styleCloseCapDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(styleCloseCapDir, "index.html"), []byte(`<script src="a.js"></script><link rel="stylesheet" href="b.css">`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(styleCloseCapDir, "a.js"), []byte(strings.Repeat("a", 38)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(styleCloseCapDir, "b.css"), []byte(`x`), 0o644))
	_, err = inlineIndexAssets(styleCloseCapDir, 65)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Direct inlineCSSURLs boundary errors: prefix, untouched match, trailing suffix.
	emptyRoot, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, emptyRoot.Close())
	})
	_, err = inlineCSSURLs(emptyRoot, []byte(`0123456789{background:url(missing.png)}`), ".", 5)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)
	_, err = inlineCSSURLs(emptyRoot, []byte(`a{src:url(https://cdn.example.com/a.woff2)}`), ".", 20)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)
	_, err = inlineCSSURLs(emptyRoot, []byte(`a{src:url(x.eot)}1234567890`), ".", 20)
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// PublishTar propagates error directly from inlineIndexAssets.
	inlineErrCfg := defaultTestConfig(t.TempDir())
	inlineErrCfg.MaxExtractedBytes = 350
	inlineErrSt, err := New(inlineErrCfg)
	require.NoError(t, err)
	inlineErrTar := buildTar(t, []tarEntry{
		{name: "index.html", body: `<link rel="stylesheet" href="a.css">`},
		{name: "a.css", body: strings.Repeat(`a{src:url(f.woff2)}`, 10)},
		{name: "f.woff2", body: strings.Repeat("w", 30)},
	})
	_, err = inlineErrSt.PublishTar(t.Context(), "inline-direct-err", "Err", time.Hour, bytes.NewReader(inlineErrTar))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)
}
