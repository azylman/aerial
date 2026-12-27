package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/preview/internal/config"
	"github.com/azylman/aerial/services/preview/internal/model"
)

type tarEntry struct {
	name     string
	body     string
	typeflag byte
	linkname string
}

func defaultTestConfig(dir string) config.Config {
	return config.Config{
		Port:              config.DefaultPort,
		DataDir:           dir,
		DefaultTTL:        time.Hour,
		MaxBundleBytes:    1 << 20,
		MaxExtractedBytes: 2 << 20,
		MaxFiles:          50,
		MaxPreviews:       5,
		SweepInterval:     time.Minute,
	}
}

func buildTar(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Linkname: e.linkname,
		}
		if tf == tar.TypeDir {
			hdr.Mode = 0o755
			hdr.Size = 0
		} else if tf != tar.TypeReg {
			hdr.Size = 0
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if tf == tar.TypeReg && e.body != "" {
			_, err := tw.Write([]byte(e.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	return buf.Bytes()
}

func buildTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	raw := buildTar(t, entries)
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	_, err := gw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, gw.Close())
	return buf.Bytes()
}

func overwriteMeta(t *testing.T, cfg config.Config, meta model.PreviewMeta) {
	t.Helper()
	data, err := json.Marshal(meta)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(cfg.DataDir, "_meta", meta.Slug+".json"), data, 0o644)
	require.NoError(t, err)
}

func TestNew_ValidationAndLayout(t *testing.T) {
	t.Parallel()

	_, err := New(config.Config{})
	require.Error(t, err)

	cfg := defaultTestConfig(t.TempDir())
	cfg.MaxFiles = 0
	_, err = New(cfg)
	require.Error(t, err)

	dir := t.TempDir()
	st, err := New(defaultTestConfig(dir))
	require.NoError(t, err)
	assert.NotNil(t, st)
	for _, sub := range []string{"versions", "_meta", "_events"} {
		info, statErr := os.Stat(filepath.Join(dir, sub))
		require.NoError(t, statErr)
		assert.True(t, info.IsDir())
	}
}

func TestStore_PublishRawAndGzipAndRepublishPrunesOld(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{
		{name: ".", typeflag: tar.TypeDir},
		{name: "assets", typeflag: tar.TypeDir},
		{name: "index.html", body: "<h1>v1</h1>"},
		{name: "assets/app.js", body: "console.log(1);"},
	})
	meta1, err := st.PublishTar(t.Context(), "demo", "", 0, bytes.NewReader(raw))
	require.NoError(t, err)
	assert.Equal(t, "demo", meta1.Slug)
	assert.Equal(t, "demo", meta1.Title)
	assert.Equal(t, 2, meta1.FilesCount)
	assert.Equal(t, int64(len("<h1>v1</h1>")+len("console.log(1);")), meta1.BytesTotal)
	assert.True(t, meta1.ExpiresAt.After(meta1.CreatedAt))

	root1, err := st.OpenSiteRoot("demo")
	require.NoError(t, err)
	data, err := root1.ReadFile("index.html")
	require.NoError(t, err)
	assert.Equal(t, "<h1>v1</h1>", string(data))
	require.NoError(t, root1.Close())

	gz := buildTarGz(t, []tarEntry{
		{name: "index.html", body: "<h1>v2</h1>"},
		{name: "nested/style.css", body: "body{}"},
	})
	meta2, err := st.PublishTar(t.Context(), "demo", "Demo v2", 2*time.Hour, bytes.NewReader(gz))
	require.NoError(t, err)
	assert.Equal(t, "Demo v2", meta2.Title)
	assert.NotEqual(t, meta1.ActiveVersion, meta2.ActiveVersion)

	entries, err := os.ReadDir(filepath.Join(cfg.DataDir, "versions", "demo"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, meta2.ActiveVersion, entries[0].Name())

	got, err := st.GetMeta("demo")
	require.NoError(t, err)
	assert.Equal(t, meta2.ActiveVersion, got.ActiveVersion)

	root2, err := st.OpenSiteRoot("demo")
	require.NoError(t, err)
	data, err = root2.ReadFile("nested/style.css")
	require.NoError(t, err)
	assert.Equal(t, "body{}", string(data))
	require.NoError(t, root2.Close())
}

func TestStore_PublishInvalidArchives(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		entries []tarEntry
	}{
		{name: "empty archive", entries: nil},
		{name: "only root dir", entries: []tarEntry{{name: ".", typeflag: tar.TypeDir}}},
		{name: "file named dot", entries: []tarEntry{{name: ".", body: "x"}}},
		{name: "symlink", entries: []tarEntry{{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}}},
		{name: "hard link", entries: []tarEntry{{name: "hard", typeflag: tar.TypeLink, linkname: "index.html"}}},
		{name: "fifo", entries: []tarEntry{{name: "pipe", typeflag: tar.TypeFifo}}},
		{name: "absolute path", entries: []tarEntry{{name: "/etc/passwd", body: "x"}}},
		{name: "parent traversal", entries: []tarEntry{{name: "../escape.txt", body: "x"}}},
		{name: "nested traversal", entries: []tarEntry{{name: "a/../../escape.txt", body: "x"}}},
		{name: "backslash path", entries: []tarEntry{{name: `a\b.txt`, body: "x"}}},
		{name: "duplicate file", entries: []tarEntry{{name: "index.html", body: "1"}, {name: "index.html", body: "2"}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			st, err := New(defaultTestConfig(dir))
			require.NoError(t, err)

			_, err = st.PublishTar(t.Context(), "bad-slug", "Bad", time.Hour, bytes.NewReader(buildTar(t, tc.entries)))
			require.ErrorIs(t, err, model.ErrInvalidArchive)

			_, statErr := os.Stat(filepath.Join(dir, "versions", "bad-slug"))
			assert.ErrorIs(t, statErr, os.ErrNotExist)
		})
	}
}

func TestStore_PublishBadStreamsAndInputs(t *testing.T) {
	t.Parallel()

	st, err := New(defaultTestConfig(t.TempDir()))
	require.NoError(t, err)

	_, err = st.PublishTar(t.Context(), "BAD", "Bad", time.Hour, bytes.NewReader(nil))
	require.ErrorIs(t, err, model.ErrInvalidSlug)

	_, err = st.PublishTar(t.Context(), "nil-reader", "Bad", time.Hour, nil)
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	_, err = st.PublishTar(t.Context(), "bad-gzip", "Bad", time.Hour, bytes.NewReader([]byte{0x1f, 0x8b, 0x00, 0x01}))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	_, err = st.PublishTar(t.Context(), "corrupt-tar", "Bad", time.Hour, bytes.NewReader(bytes.Repeat([]byte("z"), 600)))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "hi"}})
	_, err = st.PublishTar(ctx, "canceled", "Canceled", time.Hour, bytes.NewReader(raw))
	require.ErrorIs(t, err, context.Canceled)
}

func TestStore_PublishSizeAndFileCaps(t *testing.T) {
	t.Parallel()

	t.Run("bundle cap", func(t *testing.T) {
		t.Parallel()
		cfg := defaultTestConfig(t.TempDir())
		cfg.MaxBundleBytes = 256
		st, err := New(cfg)
		require.NoError(t, err)
		raw := buildTar(t, []tarEntry{{name: "index.html", body: "hello world"}})
		_, err = st.PublishTar(t.Context(), "too-big", "Big", time.Hour, bytes.NewReader(raw))
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})

	t.Run("extracted cap", func(t *testing.T) {
		t.Parallel()
		cfg := defaultTestConfig(t.TempDir())
		cfg.MaxExtractedBytes = 10
		st, err := New(cfg)
		require.NoError(t, err)
		raw := buildTar(t, []tarEntry{{name: "index.html", body: "0123456789abcdef"}})
		_, err = st.PublishTar(t.Context(), "too-expanded", "Big", time.Hour, bytes.NewReader(raw))
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})

	t.Run("file count cap", func(t *testing.T) {
		t.Parallel()
		cfg := defaultTestConfig(t.TempDir())
		cfg.MaxFiles = 2
		st, err := New(cfg)
		require.NoError(t, err)
		raw := buildTar(t, []tarEntry{
			{name: "a.html", body: "a"},
			{name: "b.html", body: "b"},
			{name: "c.html", body: "c"},
		})
		_, err = st.PublishTar(t.Context(), "too-many", "Many", time.Hour, bytes.NewReader(raw))
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})
}

func TestStore_EvictsOldestWhenMaxPreviewsExceeded(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	cfg.MaxPreviews = 2
	st, err := New(cfg)
	require.NoError(t, err)

	base := time.Now().UTC().Add(-10 * time.Minute)
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	for i, slug := range []string{"first", "second", "third"} {
		meta, pubErr := st.PublishTar(t.Context(), slug, slug, time.Hour, bytes.NewReader(raw))
		require.NoError(t, pubErr)
		if i < 2 {
			meta.CreatedAt = base.Add(time.Duration(i) * time.Minute)
			overwriteMeta(t, cfg, meta)
		}
	}

	list, err := st.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "third", list[0].Slug)
	assert.Equal(t, "second", list[1].Slug)

	_, err = st.GetMeta("first")
	require.ErrorIs(t, err, model.ErrNotFound)
}

func TestStore_PicksLifecycleAndDelete(t *testing.T) {
	t.Parallel()

	st, err := New(defaultTestConfig(t.TempDir()))
	require.NoError(t, err)

	_, err = st.RecordPick("BAD", model.PickEvent{OptionID: "a"})
	require.ErrorIs(t, err, model.ErrInvalidSlug)
	_, err = st.ListPicks("BAD")
	require.ErrorIs(t, err, model.ErrInvalidSlug)
	_, err = st.GetMeta("BAD")
	require.ErrorIs(t, err, model.ErrInvalidSlug)
	_, err = st.OpenSiteRoot("BAD")
	require.ErrorIs(t, err, model.ErrInvalidSlug)
	err = st.Delete("BAD")
	require.ErrorIs(t, err, model.ErrInvalidSlug)

	_, err = st.RecordPick("missing", model.PickEvent{OptionID: "a"})
	require.ErrorIs(t, err, model.ErrNotFound)
	_, err = st.ListPicks("missing")
	require.ErrorIs(t, err, model.ErrNotFound)
	err = st.Delete("missing")
	require.ErrorIs(t, err, model.ErrNotFound)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	_, err = st.PublishTar(t.Context(), "picks", "Picks", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)

	empty, err := st.ListPicks("picks")
	require.NoError(t, err)
	assert.Empty(t, empty)

	ev1, err := st.RecordPick("picks", model.PickEvent{OptionID: "opt-a", Label: "Option A", Note: "clean"})
	require.NoError(t, err)
	assert.False(t, ev1.PickedAt.IsZero())

	customTime := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	ev2, err := st.RecordPick("picks", model.PickEvent{OptionID: "opt-b", Label: "Option B", PickedAt: customTime})
	require.NoError(t, err)
	assert.Equal(t, customTime, ev2.PickedAt)

	got, err := st.ListPicks("picks")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "opt-a", got[0].OptionID)
	assert.Equal(t, "clean", got[0].Note)
	assert.Equal(t, "opt-b", got[1].OptionID)

	require.NoError(t, st.Delete("picks"))
	_, err = st.GetMeta("picks")
	require.ErrorIs(t, err, model.ErrNotFound)
}

func TestStore_ExpiredAndSweep(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	metaOld, err := st.PublishTar(t.Context(), "old", "Old", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	metaOld.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	overwriteMeta(t, cfg, metaOld)

	_, err = st.PublishTar(t.Context(), "fresh", "Fresh", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)

	_, err = st.GetMeta("old")
	require.ErrorIs(t, err, model.ErrExpired)
	_, err = st.OpenSiteRoot("old")
	require.ErrorIs(t, err, model.ErrExpired)
	_, err = st.RecordPick("old", model.PickEvent{OptionID: "x"})
	require.ErrorIs(t, err, model.ErrExpired)
	_, err = st.ListPicks("old")
	require.ErrorIs(t, err, model.ErrExpired)

	list, err := st.List()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "fresh", list[0].Slug)

	swept, err := st.SweepExpired(t.Context(), time.Time{})
	require.NoError(t, err)
	assert.Equal(t, 1, swept)

	_, err = st.GetMeta("old")
	require.ErrorIs(t, err, model.ErrNotFound)
	_, err = st.GetMeta("fresh")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = st.SweepExpired(ctx, time.Now().UTC().Add(2*time.Hour))
	require.ErrorIs(t, err, context.Canceled)
}

func TestStore_CorruptMetadataAndPickLog(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(cfg.DataDir, "_meta", ".tmp-partial.json"), []byte("{"), 0o644)
	require.NoError(t, err)
	list, err := st.List()
	require.NoError(t, err)
	assert.Empty(t, list)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	_, err = st.PublishTar(t.Context(), "picks-corrupt", "Picks", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(cfg.DataDir, "_events", "picks-corrupt.jsonl"), []byte("\n{bad-json\n"), 0o644)
	require.NoError(t, err)
	_, err = st.ListPicks("picks-corrupt")
	require.Error(t, err)

	err = os.WriteFile(filepath.Join(cfg.DataDir, "_meta", "broken.json"), []byte("{bad"), 0o644)
	require.NoError(t, err)
	_, err = st.GetMeta("broken")
	require.Error(t, err)
	_, err = st.List()
	require.Error(t, err)
	_, err = st.SweepExpired(t.Context(), time.Now().UTC())
	require.Error(t, err)
}

func TestStore_ConcurrentPublishAndSweep(t *testing.T) {
	t.Parallel()

	st, err := New(defaultTestConfig(t.TempDir()))
	require.NoError(t, err)
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "concurrent"}})

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for range 8 {
		wg.Go(func() {
			_, pubErr := st.PublishTar(t.Context(), "shared", "Shared", time.Hour, bytes.NewReader(raw))
			if pubErr != nil {
				errCh <- pubErr
			}
		})
		wg.Go(func() {
			_, swErr := st.SweepExpired(t.Context(), time.Now().UTC())
			if swErr != nil {
				errCh <- swErr
			}
		})
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		assert.NoError(t, e)
	}

	root, err := st.OpenSiteRoot("shared")
	require.NoError(t, err)
	data, err := root.ReadFile("index.html")
	require.NoError(t, err)
	assert.Equal(t, "concurrent", string(data))
	require.NoError(t, root.Close())
}

func TestStore_TrailingOversizeAndCorruptBody(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	cfg.MaxBundleBytes = 2048
	st, err := New(cfg)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	padded := slices.Concat(raw, make([]byte, 3000))
	_, err = st.PublishTar(t.Context(), "padded", "Padded", time.Hour, bytes.NewReader(padded))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	_, err = st.PublishTar(t.Context(), "err-reader", "Err", time.Hour, &failingReader{err: io.ErrUnexpectedEOF})
	require.ErrorIs(t, err, model.ErrInvalidArchive)
}

type failingReader struct {
	err error
}

func (f *failingReader) Read([]byte) (int, error) {
	return 0, f.err
}

func TestStore_TieBreaksAndKeepSlugEviction(t *testing.T) {
	t.Parallel()

	// Tie-break sorting in List and evictExcessPreviews when CreatedAt matches.
	cfg := defaultTestConfig(t.TempDir())
	cfg.MaxPreviews = 2
	st, err := New(cfg)
	require.NoError(t, err)
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	sharedTime := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	for _, slug := range []string{"beta", "alpha"} {
		m, pubErr := st.PublishTar(t.Context(), slug, slug, time.Hour, bytes.NewReader(raw))
		require.NoError(t, pubErr)
		m.CreatedAt = sharedTime
		overwriteMeta(t, cfg, m)
	}
	list, err := st.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "alpha", list[0].Slug)
	assert.Equal(t, "beta", list[1].Slug)

	// Publishing a third with the same timestamp evicts "alpha" (lexicographically first).
	_, err = st.PublishTar(t.Context(), "gamma", "gamma", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	_, err = st.GetMeta("alpha")
	require.ErrorIs(t, err, model.ErrNotFound)

	// Keep-slug is skipped during eviction even when it has the oldest CreatedAt.
	evictCfg := defaultTestConfig(t.TempDir())
	evictCfg.MaxPreviews = 1
	evictSt, err := New(evictCfg)
	require.NoError(t, err)
	newer, err := evictSt.PublishTar(t.Context(), "newer", "new", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	newer.CreatedAt = time.Now().UTC().Add(10 * time.Minute)
	overwriteMeta(t, evictCfg, newer)
	_, err = evictSt.PublishTar(t.Context(), "kept", "kept", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	_, err = evictSt.GetMeta("kept")
	require.NoError(t, err)
	_, err = evictSt.GetMeta("newer")
	require.ErrorIs(t, err, model.ErrNotFound)
}

func TestStore_ArchiveStreamFaults(t *testing.T) {
	t.Parallel()

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	st, err := New(defaultTestConfig(t.TempDir()))
	require.NoError(t, err)

	// Corrupt gzip CRC triggers drainAndValidateStream error path.
	gz := buildTarGz(t, []tarEntry{{name: "index.html", body: "crc"}})
	gz[len(gz)-5] ^= 0xff
	_, err = st.PublishTar(t.Context(), "bad-crc", "bad-crc", time.Hour, bytes.NewReader(gz))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	// File blocking parent directory inside archive fails MkdirAll.
	conflicting := buildTar(t, []tarEntry{
		{name: "dir", body: "file"},
		{name: "dir/sub.html", body: "blocked"},
	})
	_, err = st.PublishTar(t.Context(), "dir-conflict", "conflict", time.Hour, bytes.NewReader(conflicting))
	require.Error(t, err)

	// File blocking directory entry inside archive fails MkdirAll on TypeDir.
	conflictingDir := buildTar(t, []tarEntry{
		{name: "node", body: "file"},
		{name: "node/sub", typeflag: tar.TypeDir},
	})
	_, err = st.PublishTar(t.Context(), "dir-entry-conflict", "conflict", time.Hour, bytes.NewReader(conflictingDir))
	require.Error(t, err)

	// Oversized bundle detected while reading header/body of single large file.
	smallCfg := defaultTestConfig(t.TempDir())
	smallCfg.MaxBundleBytes = 600
	smallSt, err := New(smallCfg)
	require.NoError(t, err)
	bigFile := buildTar(t, []tarEntry{{name: "big.bin", body: string(bytes.Repeat([]byte("a"), 2000))}})
	_, err = smallSt.PublishTar(t.Context(), "mid-stream-big", "big", time.Hour, bytes.NewReader(bigFile))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Trailing uncompressed bytes exceeding MaxExtractedBytes fail with ErrBundleTooLarge.
	bombCfg := defaultTestConfig(t.TempDir())
	bombCfg.MaxBundleBytes = 10000
	bombCfg.MaxExtractedBytes = 64
	bombSt, err := New(bombCfg)
	require.NoError(t, err)
	trailingBomb := slices.Concat(raw, make([]byte, 200))
	_, err = bombSt.PublishTar(t.Context(), "trailing-bomb", "x", time.Hour, bytes.NewReader(trailingBomb))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Mid-archive context cancellation stops extraction cleanly.
	ctx, cancel := context.WithCancel(t.Context())
	_, err = st.PublishTar(ctx, "mid-cancel", "cancel", time.Hour, &cancelOnReadReader{
		data:   raw,
		cancel: cancel,
	})
	require.ErrorIs(t, err, context.Canceled)

	// Read error after a valid gzip stream triggers rawDrainErr.
	validGz := buildTarGz(t, []tarEntry{{name: "index.html", body: "ok"}})
	_, err = st.PublishTar(t.Context(), "post-gz-err", "err", time.Hour, io.MultiReader(
		bytes.NewReader(validGz),
		bytes.NewReader(make([]byte, 1024)),
		&failingReader{err: io.ErrUnexpectedEOF},
	))
	require.ErrorIs(t, err, model.ErrInvalidArchive)
}

func TestStore_FilesystemFaults(t *testing.T) {
	t.Parallel()

	// New fails when DataDir points to a regular file.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
	_, err := New(defaultTestConfig(blocker))
	require.Error(t, err)

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	betaMeta, err := st.PublishTar(t.Context(), "beta", "beta", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)

	// Missing active version directory fails OpenSiteRoot.
	require.NoError(t, os.RemoveAll(filepath.Join(cfg.DataDir, "versions", "beta", betaMeta.ActiveVersion)))
	_, err = st.OpenSiteRoot("beta")
	require.Error(t, err)

	// Events path replaced by a directory fails RecordPick and ListPicks.
	require.NoError(t, os.Mkdir(filepath.Join(cfg.DataDir, "_events", "beta.jsonl"), 0o755))
	_, err = st.RecordPick("beta", model.PickEvent{OptionID: "x"})
	require.Error(t, err)
	_, err = st.ListPicks("beta")
	require.Error(t, err)

	// Removing _meta directory surfaces errors in PublishTar, List, SweepExpired.
	require.NoError(t, os.RemoveAll(filepath.Join(cfg.DataDir, "_meta")))
	_, err = st.PublishTar(t.Context(), "no-meta-dir", "x", time.Hour, bytes.NewReader(raw))
	require.Error(t, err)
	_, err = st.List()
	require.Error(t, err)
	_, err = st.SweepExpired(t.Context(), time.Now().UTC())
	require.Error(t, err)

	// Missing _meta file replaced by a regular file at _meta fails Delete stat.
	require.NoError(t, os.WriteFile(filepath.Join(cfg.DataDir, "_meta"), []byte("x"), 0o644))
	err = st.Delete("beta")
	require.Error(t, err)

	// Replacing versions/<slug> with a file fails stage directory creation.
	verCfg := defaultTestConfig(t.TempDir())
	verSt, err := New(verCfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(verCfg.DataDir, "versions", "file-block"), []byte("x"), 0o644))
	_, err = verSt.PublishTar(t.Context(), "file-block", "x", time.Hour, bytes.NewReader(raw))
	require.Error(t, err)

	// Oversized JSONL line triggers scanner error and stale version dir gets pruned.
	evCfg := defaultTestConfig(t.TempDir())
	evSt, err := New(evCfg)
	require.NoError(t, err)
	_, err = evSt.PublishTar(t.Context(), "huge-ev", "x", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	hugeLine := append(bytes.Repeat([]byte("a"), maxPickLineLen+10), '\n')
	require.NoError(t, os.WriteFile(filepath.Join(evCfg.DataDir, "_events", "huge-ev.jsonl"), hugeLine, 0o644))
	_, err = evSt.ListPicks("huge-ev")
	require.Error(t, err)
	oldDir := filepath.Join(evCfg.DataDir, "versions", "huge-ev", "stale-old")
	require.NoError(t, os.MkdirAll(oldDir, 0o755))
	meta2, err := evSt.PublishTar(t.Context(), "huge-ev", "x2", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	_, statErr := os.Stat(oldDir)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
	_, err = evSt.GetMeta(meta2.Slug)
	require.NoError(t, err)

	// Non-directory metadata file read error & atomic rename cleanup when target is a directory.
	renameCfg := defaultTestConfig(t.TempDir())
	renameSt, err := New(renameCfg)
	require.NoError(t, err)
	metaDirTarget := filepath.Join(renameCfg.DataDir, "_meta", "rename-fail.json")
	require.NoError(t, os.MkdirAll(filepath.Join(metaDirTarget, "keep"), 0o755))
	_, err = renameSt.GetMeta("rename-fail")
	require.Error(t, err)
	_, err = renameSt.PublishTar(t.Context(), "rename-fail", "x", time.Hour, bytes.NewReader(raw))
	require.Error(t, err)
	tmpLeftovers, err := os.ReadDir(filepath.Join(renameCfg.DataDir, "_meta"))
	require.NoError(t, err)
	require.Len(t, tmpLeftovers, 1)
	assert.Equal(t, "rename-fail.json", tmpLeftovers[0].Name())

	// Non-empty directory at _events/<slug>.jsonl fails SweepExpired cleanup.
	swCfg := defaultTestConfig(t.TempDir())
	swSt, err := New(swCfg)
	require.NoError(t, err)
	expMeta, err := swSt.PublishTar(t.Context(), "stuck", "stuck", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	expMeta.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	overwriteMeta(t, swCfg, expMeta)
	require.NoError(t, os.MkdirAll(filepath.Join(swCfg.DataDir, "_events", "stuck.jsonl", "child"), 0o755))
	_, err = swSt.SweepExpired(t.Context(), time.Now().UTC())
	require.Error(t, err)

	// Non-empty directory at oldest preview events path surfaces error during eviction.
	overwriteMeta(t, swCfg, expMeta)
	swCfg.MaxPreviews = 1
	swSt2, err := New(swCfg)
	require.NoError(t, err)
	_, err = swSt2.PublishTar(t.Context(), "newer-evict", "new", time.Hour, bytes.NewReader(raw))
	require.Error(t, err)
}

type cancelOnReadReader struct {
	data   []byte
	off    int
	cancel context.CancelFunc
}

func (c *cancelOnReadReader) Read(p []byte) (int, error) {
	if c.off >= len(c.data) {
		return 0, io.EOF
	}
	n := copy(p, c.data[c.off:])
	c.off += n
	c.cancel()
	return n, nil
}
