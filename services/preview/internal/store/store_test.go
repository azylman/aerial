package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

type failingReader struct {
	err error
}

func (f *failingReader) Read([]byte) (int, error) {
	return 0, f.err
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

type blockingReader struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	r       io.Reader
}

func (b *blockingReader) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return b.r.Read(p)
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
	for _, sub := range []string{"versions", "_staging", "_meta", "_events"} {
		info, statErr := os.Stat(filepath.Join(dir, sub))
		require.NoError(t, statErr)
		assert.True(t, info.IsDir())
	}

	// Restarting Store clears leftover _staging entries while preserving published previews.
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "keep"}})
	_, err = st.PublishTar(t.Context(), "kept", "Kept", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	staleStage := filepath.Join(dir, "_staging", "crashed-upload")
	require.NoError(t, os.MkdirAll(staleStage, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(staleStage, "partial.html"), []byte("x"), 0o644))

	st2, err := New(defaultTestConfig(dir))
	require.NoError(t, err)
	_, statErr := os.Stat(staleStage)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
	got, err := st2.GetMeta("kept")
	require.NoError(t, err)
	assert.Equal(t, "kept", got.Slug)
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

	_, err = st.RecordPick("demo", model.PickEvent{OptionID: "keep-on-live-republish", Label: "Keep"})
	require.NoError(t, err)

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

	picks, err := st.ListPicks("demo")
	require.NoError(t, err)
	require.Len(t, picks, 1)
	assert.Equal(t, "keep-on-live-republish", picks[0].OptionID)

	root2, err := st.OpenSiteRoot("demo")
	require.NoError(t, err)
	data, err = root2.ReadFile("nested/style.css")
	require.NoError(t, err)
	assert.Equal(t, "body{}", string(data))
	require.NoError(t, root2.Close())
}

func TestStore_PublishDoesNotBlockReadsWhileReadingUpload(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "live"}})
	_, err = st.PublishTar(t.Context(), "existing", "Existing", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)

	br := &blockingReader{
		started: make(chan struct{}),
		release: make(chan struct{}),
		r:       bytes.NewReader(raw),
	}
	errCh := make(chan error, 1)
	go func() {
		_, pubErr := st.PublishTar(t.Context(), "slow", "Slow", time.Hour, br)
		errCh <- pubErr
	}()

	<-br.started
	got, err := st.GetMeta("existing")
	require.NoError(t, err)
	assert.Equal(t, "existing", got.Slug)
	list, err := st.List()
	require.NoError(t, err)
	require.Len(t, list, 1)

	root, err := st.OpenSiteRoot("existing")
	require.NoError(t, err)
	require.NoError(t, root.Close())

	close(br.release)
	require.NoError(t, <-errCh)
}

func TestStore_RepublishOverExpiredClearsOldPicks(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "v1"}})
	meta, err := st.PublishTar(t.Context(), "reuse", "v1", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	_, err = st.RecordPick("reuse", model.PickEvent{OptionID: "stale"})
	require.NoError(t, err)

	meta.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	overwriteMeta(t, cfg, meta)

	_, err = st.PublishTar(t.Context(), "reuse", "v2", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	picks, err := st.ListPicks("reuse")
	require.NoError(t, err)
	assert.Empty(t, picks)
}

func TestStore_RepublishExpiringMidUploadUsesCommitTime(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "v1"}})
	meta, err := st.PublishTar(t.Context(), "mid-expire", "v1", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	_, err = st.RecordPick("mid-expire", model.PickEvent{OptionID: "old-pick"})
	require.NoError(t, err)

	br := &blockingReader{
		started: make(chan struct{}),
		release: make(chan struct{}),
		r:       bytes.NewReader(raw),
	}
	resCh := make(chan model.PreviewMeta, 1)
	errCh := make(chan error, 1)
	go func() {
		published, pubErr := st.PublishTar(t.Context(), "mid-expire", "v2", time.Hour, br)
		resCh <- published
		errCh <- pubErr
	}()

	<-br.started
	// Expire the previous preview while the replacement upload is still in flight.
	meta.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	overwriteMeta(t, cfg, meta)
	releaseTime := time.Now().UTC()
	close(br.release)

	require.NoError(t, <-errCh)
	published := <-resCh
	assert.False(t, published.CreatedAt.Before(releaseTime))
	picks, err := st.ListPicks("mid-expire")
	require.NoError(t, err)
	assert.Empty(t, picks)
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

	t.Run("repeated root dot entries hit cap", func(t *testing.T) {
		t.Parallel()
		cfg := defaultTestConfig(t.TempDir())
		cfg.MaxFiles = 3
		st, err := New(cfg)
		require.NoError(t, err)
		entries := []tarEntry{
			{name: "./", typeflag: tar.TypeDir},
			{name: "./", typeflag: tar.TypeDir},
			{name: "./", typeflag: tar.TypeDir},
			{name: "index.html", body: "ok"},
		}
		_, err = st.PublishTar(t.Context(), "dot-flood", "Flood", time.Hour, bytes.NewReader(buildTarGz(t, entries)))
		require.ErrorIs(t, err, model.ErrBundleTooLarge)
	})
}

func TestStore_EvictsExpiredBeforeOldestAndKeepsCurrent(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	cfg.MaxPreviews = 2
	st, err := New(cfg)
	require.NoError(t, err)

	base := time.Now().UTC().Add(-10 * time.Minute)
	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})

	oldestLive, err := st.PublishTar(t.Context(), "oldest-live", "live", 2*time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	oldestLive.CreatedAt = base
	overwriteMeta(t, cfg, oldestLive)

	newerExpired, err := st.PublishTar(t.Context(), "newer-expired", "exp", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	newerExpired.CreatedAt = base.Add(5 * time.Minute)
	newerExpired.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	overwriteMeta(t, cfg, newerExpired)

	_, err = st.PublishTar(t.Context(), "third", "third", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)

	_, err = st.GetMeta("newer-expired")
	require.ErrorIs(t, err, model.ErrNotFound)
	_, err = st.GetMeta("oldest-live")
	require.NoError(t, err)
	_, err = st.GetMeta("third")
	require.NoError(t, err)
}

func TestStore_PicksLifecycleValidationAndDelete(t *testing.T) {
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

	// Oversized escaped pick is rejected without corrupting subsequent ListPicks calls.
	_, err = st.RecordPick("picks", model.PickEvent{
		OptionID: "too-big",
		Note:     strings.Repeat("<", 200000),
	})
	require.ErrorIs(t, err, model.ErrPickTooLarge)

	// Exact boundary: maxPickLineLen-1 round-trips; maxPickLineLen is rejected.
	fixedTS := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	base := model.PickEvent{OptionID: "edge", Label: "Edge", PickedAt: fixedTS}
	baseJSON, err := json.Marshal(base)
	require.NoError(t, err)
	exactNoteLen := (maxPickLineLen - 1) - len(baseJSON) - len(`,"note":""`)
	boundaryOK := model.PickEvent{OptionID: "edge", Label: "Edge", Note: strings.Repeat("n", exactNoteLen), PickedAt: fixedTS}
	boundaryOKJSON, err := json.Marshal(boundaryOK)
	require.NoError(t, err)
	require.Len(t, boundaryOKJSON, maxPickLineLen-1)
	_, err = st.RecordPick("picks", boundaryOK)
	require.NoError(t, err)

	boundaryTooBig := model.PickEvent{OptionID: "edge", Label: "Edge", Note: strings.Repeat("n", exactNoteLen+1), PickedAt: fixedTS}
	boundaryTooBigJSON, err := json.Marshal(boundaryTooBig)
	require.NoError(t, err)
	require.Len(t, boundaryTooBigJSON, maxPickLineLen)
	_, err = st.RecordPick("picks", boundaryTooBig)
	require.ErrorIs(t, err, model.ErrPickTooLarge)

	customTime := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	ev2, err := st.RecordPick("picks", model.PickEvent{OptionID: "opt-b", Label: "Option B", PickedAt: customTime})
	require.NoError(t, err)
	assert.Equal(t, customTime, ev2.PickedAt)

	got, err := st.ListPicks("picks")
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, "opt-a", got[0].OptionID)
	assert.Equal(t, "clean", got[0].Note)
	assert.Equal(t, "edge", got[1].OptionID)
	assert.Len(t, got[1].Note, exactNoteLen)
	assert.Equal(t, "opt-b", got[2].OptionID)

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

func TestStore_CorruptMetadataSkippedOnListAndSweep(t *testing.T) {
	t.Parallel()

	cfg := defaultTestConfig(t.TempDir())
	st, err := New(cfg)
	require.NoError(t, err)

	// Valid, unexpired temp metadata file must be ignored via tempMetaPrefix filter.
	tempMeta, err := json.Marshal(model.PreviewMeta{
		Slug:          "temp-ghost",
		Title:         "Ghost",
		ActiveVersion: "v1",
		CreatedAt:     time.Now().UTC(),
		ExpiresAt:     time.Now().UTC().Add(time.Hour),
		FilesCount:    1,
		BytesTotal:    2,
	})
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(cfg.DataDir, "_meta", ".tmp-partial.json"), tempMeta, 0o644)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(cfg.DataDir, "_meta", "broken.json"), []byte("{bad"), 0o644)
	require.NoError(t, err)

	raw := buildTar(t, []tarEntry{{name: "index.html", body: "ok"}})
	_, err = st.PublishTar(t.Context(), "healthy", "Healthy", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)

	_, err = st.GetMeta("broken")
	require.Error(t, err)

	list, err := st.List()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "healthy", list[0].Slug)

	swept, err := st.SweepExpired(t.Context(), time.Now().UTC())
	require.NoError(t, err)
	assert.Zero(t, swept)

	err = os.WriteFile(filepath.Join(cfg.DataDir, "_events", "healthy.jsonl"), []byte("\n{bad-json\n"), 0o644)
	require.NoError(t, err)
	_, err = st.ListPicks("healthy")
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

	// Truncated tar body mid-file classifies as ErrInvalidArchive.
	longRaw := buildTar(t, []tarEntry{{name: "big.txt", body: strings.Repeat("x", 1000)}})
	_, err = st.PublishTar(t.Context(), "truncated-body", "Trunc", time.Hour, bytes.NewReader(longRaw[:600]))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	// Overflow guard in maxDecompressedLimit and direct copyArchiveEntry error paths.
	assert.Equal(t, int64(math.MaxInt64-1), maxDecompressedLimit(config.Config{
		MaxExtractedBytes: math.MaxInt64 - 10,
		MaxFiles:          10,
	}))
	_, err = copyArchiveEntry("s", "f", &failingWriter{err: errors.New("disk full")}, bytes.NewReader([]byte("abc")))
	require.ErrorContains(t, err, "disk full")
	assert.NotErrorIs(t, err, model.ErrInvalidArchive)
	_, err = copyArchiveEntry("s", "f", io.Discard, &failingReader{err: context.Canceled})
	require.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, model.ErrInvalidArchive)

	// Decompressed stream cap rejects a gzip bomb (oversized PAX header) during tar.Next.
	decompCfg := defaultTestConfig(t.TempDir())
	decompCfg.MaxBundleBytes = 1 << 20
	decompCfg.MaxExtractedBytes = 10
	decompCfg.MaxFiles = 1
	decompSt, err := New(decompCfg)
	require.NoError(t, err)
	var paxTar bytes.Buffer
	tw := tar.NewWriter(&paxTar)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name:       "index.html",
		Typeflag:   tar.TypeReg,
		Size:       2,
		Mode:       0o644,
		PAXRecords: map[string]string{"comment": strings.Repeat("x", 12000)},
	}))
	_, err = tw.Write([]byte("ok"))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	var gzBomb bytes.Buffer
	gw := gzip.NewWriter(&gzBomb)
	_, err = gw.Write(paxTar.Bytes())
	require.NoError(t, err)
	require.NoError(t, gw.Close())
	_, err = decompSt.PublishTar(t.Context(), "decomp-bomb", "bomb", time.Hour, bytes.NewReader(gzBomb.Bytes()))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)
}

type failingWriter struct {
	err error
}

func (f *failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestStore_TieBreaksAndKeepSlugEviction(t *testing.T) {
	t.Parallel()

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

	_, err = st.PublishTar(t.Context(), "gamma", "gamma", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	_, err = st.GetMeta("alpha")
	require.ErrorIs(t, err, model.ErrNotFound)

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

	// Non-gzip data trailing a valid gzip member is rejected with ErrInvalidArchive.
	validGz := buildTarGz(t, []tarEntry{{name: "index.html", body: "ok"}})
	_, err = st.PublishTar(t.Context(), "post-gz-junk", "junk", time.Hour, io.MultiReader(
		bytes.NewReader(validGz),
		bytes.NewReader(make([]byte, 1024)),
	))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	// File blocking parent directory or directory entry classifies as ErrInvalidArchive.
	conflicting := buildTar(t, []tarEntry{
		{name: "dir", body: "file"},
		{name: "dir/sub.html", body: "blocked"},
	})
	_, err = st.PublishTar(t.Context(), "dir-conflict", "conflict", time.Hour, bytes.NewReader(conflicting))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	conflictingDir := buildTar(t, []tarEntry{
		{name: "node", body: "file"},
		{name: "node/sub", typeflag: tar.TypeDir},
	})
	_, err = st.PublishTar(t.Context(), "dir-entry-conflict", "conflict", time.Hour, bytes.NewReader(conflictingDir))
	require.ErrorIs(t, err, model.ErrInvalidArchive)

	// Oversized bundle detected while reading header/body of single large file.
	smallCfg := defaultTestConfig(t.TempDir())
	smallCfg.MaxBundleBytes = 600
	smallSt, err := New(smallCfg)
	require.NoError(t, err)
	bigFile := buildTar(t, []tarEntry{{name: "big.bin", body: strings.Repeat("a", 2000)}})
	_, err = smallSt.PublishTar(t.Context(), "mid-stream-big", "big", time.Hour, bytes.NewReader(bigFile))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// GNU-tar record padding (10 KiB) succeeds when file bytes are within MaxExtractedBytes,
	// while trailing data exceeding maxDecompressed fails with ErrBundleTooLarge.
	bombCfg := defaultTestConfig(t.TempDir())
	bombCfg.MaxBundleBytes = 1 << 20
	bombCfg.MaxExtractedBytes = 64
	bombCfg.MaxFiles = 1
	bombSt, err := New(bombCfg)
	require.NoError(t, err)
	paddedValid := slices.Concat(raw, make([]byte, 8192))
	_, err = bombSt.PublishTar(t.Context(), "gnu-padded", "padded", time.Hour, bytes.NewReader(paddedValid))
	require.NoError(t, err)
	trailingBomb := slices.Concat(raw, make([]byte, 20000))
	_, err = bombSt.PublishTar(t.Context(), "trailing-bomb", "x", time.Hour, bytes.NewReader(trailingBomb))
	require.ErrorIs(t, err, model.ErrBundleTooLarge)

	// Mid-archive context cancellation stops extraction cleanly.
	ctx, cancel := context.WithCancel(t.Context())
	_, err = st.PublishTar(ctx, "mid-cancel", "cancel", time.Hour, &cancelOnReadReader{
		data:   raw,
		cancel: cancel,
	})
	require.ErrorIs(t, err, context.Canceled)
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

	// Missing _meta path replaced by a regular file fails Delete stat.
	require.NoError(t, os.WriteFile(filepath.Join(cfg.DataDir, "_meta"), []byte("x"), 0o644))
	err = st.Delete("beta")
	require.Error(t, err)

	// Replacing versions/<slug> with a file fails commitVersion directory creation.
	verCfg := defaultTestConfig(t.TempDir())
	verSt, err := New(verCfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(verCfg.DataDir, "versions", "file-block"), []byte("x"), 0o644))
	_, err = verSt.PublishTar(t.Context(), "file-block", "x", time.Hour, bytes.NewReader(raw))
	require.Error(t, err)

	// Oversized JSONL line triggers scanner error in ListPicks.
	evCfg := defaultTestConfig(t.TempDir())
	evSt, err := New(evCfg)
	require.NoError(t, err)
	_, err = evSt.PublishTar(t.Context(), "huge-ev", "x", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	hugeLine := append(bytes.Repeat([]byte("a"), maxPickLineLen+10), '\n')
	require.NoError(t, os.WriteFile(filepath.Join(evCfg.DataDir, "_events", "huge-ev.jsonl"), hugeLine, 0o644))
	_, err = evSt.ListPicks("huge-ev")
	require.Error(t, err)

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

	// Non-empty directory at _events/<slug>.jsonl fails SweepExpired, and best-effort eviction still commits.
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

	overwriteMeta(t, swCfg, expMeta)
	_, err = swSt.PublishTar(t.Context(), "stuck", "repub-fail", time.Hour, bytes.NewReader(raw))
	require.Error(t, err)

	overwriteMeta(t, swCfg, expMeta)
	swCfg.MaxPreviews = 1
	swSt2, err := New(swCfg)
	require.NoError(t, err)
	committed, err := swSt2.PublishTar(t.Context(), "post-commit-ok", "ok", time.Hour, bytes.NewReader(raw))
	require.NoError(t, err)
	assert.Equal(t, "post-commit-ok", committed.Slug)
}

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
