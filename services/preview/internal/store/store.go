// Package store provides atomic, concurrency-safe filesystem storage for
// versioned preview bundles, metadata, and pick events.
package store

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/preview/internal/config"
	"github.com/azylman/aerial/services/preview/internal/model"
)

const (
	errDomain = "preview.store"

	dirMode           = 0o755
	fileMode          = 0o644
	peekHeaderSize    = 512
	copyBufSize       = 32 << 10
	maxPickLineLen    = 1 << 20
	tarEntryOverhead  = 1024
	tarTrailerReserve = 10 << 10
	metaSuffix        = ".json"
	eventsSuffix      = ".jsonl"
	tempMetaPrefix    = ".tmp-"
	versionsSubdir    = "versions"
	stagingSubdir     = "_staging"
	metaSubdir        = "_meta"
	eventsSubdir      = "_events"
)

// Store persists versioned preview bundles under cfg.DataDir.
type Store struct {
	cfg config.Config
	mu  sync.RWMutex
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// New initializes the on-disk directory layout under cfg.DataDir and returns a Store.
func New(cfg config.Config) (*Store, error) {
	if strings.TrimSpace(cfg.DataDir) == "" {
		return nil, oops.In(errDomain).New("data dir must not be empty")
	}
	if cfg.DefaultTTL <= 0 || cfg.MaxBundleBytes <= 0 || cfg.MaxExtractedBytes <= 0 || cfg.MaxFiles <= 0 || cfg.MaxPreviews <= 0 {
		return nil, oops.In(errDomain).New("store limits and default TTL must be positive")
	}
	s := &Store{cfg: cfg}
	if err := os.RemoveAll(s.stagingDir()); err != nil {
		return nil, oops.In(errDomain).With("dir", s.stagingDir()).Wrapf(err, "clear staging directory")
	}
	for _, dir := range []string{s.versionsDir(), s.stagingDir(), s.metaDir(), s.eventsDir()} {
		if err := os.MkdirAll(dir, dirMode); err != nil {
			return nil, oops.In(errDomain).With("dir", dir).Wrapf(err, "create store directory")
		}
	}
	return s, nil
}

// PublishTar extracts a raw or gzip-compressed tar archive into an isolated
// staging directory without holding the store lock, then briefly locks to move
// the staged directory into place and atomically swap metadata. Post-commit
// version pruning and eviction are best effort.
func (s *Store) PublishTar(ctx context.Context, slug, title string, ttl time.Duration, r io.Reader) (meta model.PreviewMeta, err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(ctxErr, "publish canceled")
	}
	if vErr := model.ValidateSlug(slug); vErr != nil {
		return model.PreviewMeta{}, vErr
	}
	if r == nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(model.ErrInvalidArchive, "archive reader is nil")
	}
	if ttl <= 0 {
		ttl = s.cfg.DefaultTTL
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = slug
	}

	versionID := newVersionID(time.Now().UTC())
	stageDir := filepath.Join(s.stagingDir(), versionID)
	if mkErr := os.MkdirAll(stageDir, dirMode); mkErr != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(mkErr, "create stage directory")
	}
	moved := false
	defer func() {
		if !moved {
			err = errors.Join(err, os.RemoveAll(stageDir))
		}
	}()

	maxDecompressed := maxDecompressedLimit(s.cfg)
	tr, decompressed, cr, closeStream, err := openTarStream(r, slug, s.cfg.MaxBundleBytes, maxDecompressed)
	if err != nil {
		return model.PreviewMeta{}, err
	}
	filesCount, bytesTotal, extractErr := s.extractTar(ctx, slug, stageDir, tr, decompressed, cr, maxDecompressed)
	if closeErr := closeStream(); extractErr == nil && closeErr != nil {
		extractErr = oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, closeErr), "close archive stream")
	}
	if extractErr != nil {
		return model.PreviewMeta{}, extractErr
	}

	deltaBytes, inlineErr := inlineIndexAssets(stageDir, s.cfg.MaxExtractedBytes)
	if inlineErr != nil {
		return model.PreviewMeta{}, inlineErr
	}
	if deltaBytes > 0 && deltaBytes > s.cfg.MaxExtractedBytes-bytesTotal {
		return model.PreviewMeta{}, bundleTooLargeErr(slug, "inlined bundle exceeds %d bytes", s.cfg.MaxExtractedBytes)
	}
	bytesTotal += deltaBytes

	meta = model.PreviewMeta{
		Slug:          slug,
		Title:         title,
		ActiveVersion: versionID,
		FilesCount:    filesCount,
		BytesTotal:    bytesTotal,
	}
	return s.commitVersion(slug, versionID, stageDir, meta, ttl, &moved)
}

func (s *Store) commitVersion(slug, versionID, stageDir string, meta model.PreviewMeta, ttl time.Duration, moved *bool) (out model.PreviewMeta, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	meta.CreatedAt = now
	meta.ExpiresAt = now.Add(ttl)

	if mkErr := os.MkdirAll(s.slugVersionsDir(slug), dirMode); mkErr != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(mkErr, "create slug versions directory")
	}
	targetDir := filepath.Join(s.slugVersionsDir(slug), versionID)
	if renErr := os.Rename(stageDir, targetDir); renErr != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(renErr, "move staged preview")
	}
	*moved = true

	committed := false
	defer func() {
		if !committed {
			err = errors.Join(err, os.RemoveAll(targetDir))
		}
	}()

	if prev, prevErr := s.readMetaLocked(slug); prevErr == nil && isExpired(prev, now) {
		if rmErr := os.Remove(s.eventsPath(slug)); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(rmErr, "clear expired events file")
		}
	}
	if writeErr := s.writeMetaAtomic(meta); writeErr != nil {
		return model.PreviewMeta{}, writeErr
	}
	committed = true

	if pruneErr := s.pruneOldVersions(slug, versionID); pruneErr != nil {
		slog.Warn("preview old version prune failed", "slug", slug, "error", pruneErr)
	}
	if evictErr := s.evictExcessPreviews(slug, now); evictErr != nil {
		slog.Warn("preview eviction failed", "slug", slug, "error", evictErr)
	}
	return meta, nil
}

// GetMeta returns active metadata for slug, or ErrNotFound / ErrExpired.
func (s *Store) GetMeta(slug string) (model.PreviewMeta, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return model.PreviewMeta{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.getActiveMetaLocked(slug, time.Now().UTC())
}

// List returns metadata for all non-expired previews ordered newest first.
func (s *Store) List() ([]model.PreviewMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	all, err := s.readAllMetasLocked()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	active := make([]model.PreviewMeta, 0, len(all))
	for _, m := range all {
		if !isExpired(m, now) {
			active = append(active, m)
		}
	}
	slices.SortFunc(active, func(a, b model.PreviewMeta) int {
		if cmp := b.CreatedAt.Compare(a.CreatedAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Slug, b.Slug)
	})
	return active, nil
}

// OpenSiteRoot opens the active version directory for slug via os.OpenRoot.
func (s *Store) OpenSiteRoot(slug string) (*os.Root, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	meta, err := s.getActiveMetaLocked(slug, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	siteDir := filepath.Join(s.slugVersionsDir(slug), meta.ActiveVersion)
	root, err := os.OpenRoot(siteDir)
	if err != nil {
		return nil, oops.In(errDomain).With("slug", slug).Wrapf(err, "open site root")
	}
	return root, nil
}

// RecordPick appends a pick event to slug's JSONL event log.
// Events whose serialized JSON line exceeds maxPickLineLen are rejected with ErrPickTooLarge.
func (s *Store) RecordPick(slug string, ev model.PickEvent) (model.PickEvent, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return model.PickEvent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.getActiveMetaLocked(slug, time.Now().UTC()); err != nil {
		return model.PickEvent{}, err
	}
	if ev.PickedAt.IsZero() {
		ev.PickedAt = time.Now().UTC()
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return model.PickEvent{}, oops.In(errDomain).With("slug", slug).Wrapf(err, "marshal pick event")
	}
	if len(line) >= maxPickLineLen {
		return model.PickEvent{}, oops.In(errDomain).With("slug", slug).Wrapf(model.ErrPickTooLarge, "pick event exceeds %d bytes", maxPickLineLen-1)
	}
	line = append(line, '\n')

	f, err := os.OpenFile(s.eventsPath(slug), os.O_CREATE|os.O_APPEND|os.O_WRONLY, fileMode)
	if err != nil {
		return model.PickEvent{}, oops.In(errDomain).With("slug", slug).Wrapf(err, "open events file")
	}
	_, writeErr := f.Write(line)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return model.PickEvent{}, oops.In(errDomain).With("slug", slug).Wrapf(err, "append pick event")
	}
	return ev, nil
}

// ListPicks returns all recorded pick events for an active preview.
func (s *Store) ListPicks(slug string) ([]model.PickEvent, error) {
	if err := model.ValidateSlug(slug); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, err := s.getActiveMetaLocked(slug, time.Now().UTC()); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.eventsPath(slug))
	if errors.Is(err, os.ErrNotExist) {
		return []model.PickEvent{}, nil
	}
	if err != nil {
		return nil, oops.In(errDomain).With("slug", slug).Wrapf(err, "read events file")
	}
	return parsePickEvents(slug, data)
}

// Delete removes metadata, events, and all version directories for slug.
func (s *Store) Delete(slug string) error {
	if err := model.ValidateSlug(slug); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := os.Stat(s.metaPath(slug)); errors.Is(err, os.ErrNotExist) {
		return oops.In(errDomain).With("slug", slug).Wrapf(model.ErrNotFound, "preview %q not found", slug)
	} else if err != nil {
		return oops.In(errDomain).With("slug", slug).Wrapf(err, "stat preview metadata")
	}
	return s.removeSlugFilesLocked(slug)
}

// SweepExpired removes all previews whose ExpiresAt is at or before now.
func (s *Store) SweepExpired(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	all, err := s.readAllMetasLocked()
	if err != nil {
		return 0, err
	}
	swept := 0
	for _, m := range all {
		if err := ctx.Err(); err != nil {
			return swept, oops.In(errDomain).Wrapf(err, "sweep canceled")
		}
		if !isExpired(m, now) {
			continue
		}
		if err := s.removeSlugFilesLocked(m.Slug); err != nil {
			return swept, err
		}
		swept++
	}
	return swept, nil
}

func (s *Store) versionsDir() string {
	return filepath.Join(s.cfg.DataDir, versionsSubdir)
}

func (s *Store) stagingDir() string {
	return filepath.Join(s.cfg.DataDir, stagingSubdir)
}

func (s *Store) metaDir() string {
	return filepath.Join(s.cfg.DataDir, metaSubdir)
}

func (s *Store) eventsDir() string {
	return filepath.Join(s.cfg.DataDir, eventsSubdir)
}

func (s *Store) slugVersionsDir(slug string) string {
	return filepath.Join(s.versionsDir(), slug)
}

func (s *Store) metaPath(slug string) string {
	return filepath.Join(s.metaDir(), slug+metaSuffix)
}

func (s *Store) eventsPath(slug string) string {
	return filepath.Join(s.eventsDir(), slug+eventsSuffix)
}

func (s *Store) getActiveMetaLocked(slug string, now time.Time) (model.PreviewMeta, error) {
	meta, err := s.readMetaLocked(slug)
	if err != nil {
		return model.PreviewMeta{}, err
	}
	if isExpired(meta, now) {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(model.ErrExpired, "preview %q expired", slug)
	}
	return meta, nil
}

func (s *Store) readMetaLocked(slug string) (model.PreviewMeta, error) {
	return readMetaFile(s.metaPath(slug), slug)
}

func readMetaFile(p, slug string) (model.PreviewMeta, error) {
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(model.ErrNotFound, "preview %q not found", slug)
	}
	if err != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(err, "read preview metadata")
	}
	var meta model.PreviewMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(err, "decode preview metadata")
	}
	return meta, nil
}

func (s *Store) readAllMetasLocked() ([]model.PreviewMeta, error) {
	entries, err := os.ReadDir(s.metaDir())
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read meta directory")
	}
	metas := make([]model.PreviewMeta, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, tempMetaPrefix) || !strings.HasSuffix(name, metaSuffix) {
			continue
		}
		slug := strings.TrimSuffix(name, metaSuffix)
		meta, err := readMetaFile(filepath.Join(s.metaDir(), name), slug)
		if err != nil {
			slog.Warn("skipping unreadable preview metadata", "slug", slug, "error", err)
			continue
		}
		metas = append(metas, meta)
	}
	return metas, nil
}

func (s *Store) writeMetaAtomic(meta model.PreviewMeta) (err error) {
	payload, err := json.Marshal(meta)
	if err != nil {
		return oops.In(errDomain).With("slug", meta.Slug).Wrapf(err, "marshal preview metadata")
	}
	tmp, err := os.CreateTemp(s.metaDir(), tempMetaPrefix+meta.Slug+"-*"+metaSuffix)
	if err != nil {
		return oops.In(errDomain).With("slug", meta.Slug).Wrapf(err, "create temp metadata file")
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				err = errors.Join(err, rmErr)
			}
		}
	}()

	_, writeErr := tmp.Write(payload)
	chmodErr := tmp.Chmod(fileMode)
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if joinErr := errors.Join(writeErr, chmodErr, syncErr, closeErr); joinErr != nil {
		return oops.In(errDomain).With("slug", meta.Slug).Wrapf(joinErr, "write temp metadata file")
	}
	if err := os.Rename(tmpName, s.metaPath(meta.Slug)); err != nil {
		return oops.In(errDomain).With("slug", meta.Slug).Wrapf(err, "commit preview metadata")
	}
	renamed = true
	return nil
}

func (s *Store) pruneOldVersions(slug, activeVersion string) error {
	dir := s.slugVersionsDir(slug)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return oops.In(errDomain).With("slug", slug).Wrapf(err, "read slug versions directory")
	}
	for _, entry := range entries {
		if entry.Name() == activeVersion {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return oops.In(errDomain).With("slug", slug).With("version", entry.Name()).Wrapf(err, "prune old version")
		}
	}
	return nil
}

func (s *Store) evictExcessPreviews(keepSlug string, now time.Time) error {
	all, err := s.readAllMetasLocked()
	if err != nil {
		return err
	}
	excess := len(all) - s.cfg.MaxPreviews
	if excess <= 0 {
		return nil
	}
	slices.SortFunc(all, func(a, b model.PreviewMeta) int {
		aExp, bExp := isExpired(a, now), isExpired(b, now)
		if aExp != bExp {
			if aExp {
				return -1
			}
			return 1
		}
		if cmp := a.CreatedAt.Compare(b.CreatedAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Slug, b.Slug)
	})
	for _, m := range all {
		if excess <= 0 {
			break
		}
		if m.Slug == keepSlug {
			continue
		}
		if err := s.removeSlugFilesLocked(m.Slug); err != nil {
			return err
		}
		excess--
	}
	return nil
}

func (s *Store) removeSlugFilesLocked(slug string) error {
	err := os.Remove(s.metaPath(slug))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	evErr := os.Remove(s.eventsPath(slug))
	if errors.Is(evErr, os.ErrNotExist) {
		evErr = nil
	}
	verErr := os.RemoveAll(s.slugVersionsDir(slug))
	if joinErr := errors.Join(err, evErr, verErr); joinErr != nil {
		return oops.In(errDomain).With("slug", slug).Wrapf(joinErr, "remove preview files")
	}
	return nil
}

func (s *Store) extractTar(ctx context.Context, slug, stageDir string, tr *tar.Reader, decompressed, cr *countingReader, maxDecompressed int64) (filesCount int, bytesTotal int64, err error) {
	root, err := os.OpenRoot(stageDir)
	if err != nil {
		return 0, 0, oops.In(errDomain).With("slug", slug).Wrapf(err, "open stage root")
	}
	defer func() {
		err = errors.Join(err, root.Close())
	}()

	entries := 0
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, 0, oops.In(errDomain).With("slug", slug).Wrapf(ctxErr, "extract canceled")
		}
		hdr, nextErr := tr.Next()
		if sizeErr := s.checkStreamLimits(slug, cr, decompressed, maxDecompressed); sizeErr != nil {
			return 0, 0, sizeErr
		}
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return 0, 0, oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, nextErr), "read tar header")
		}
		entries++
		if entries > s.cfg.MaxFiles {
			return 0, 0, bundleTooLargeErr(slug, "archive exceeds %d entries", s.cfg.MaxFiles)
		}
		cleaned, skip, pathErr := cleanArchivePath(slug, hdr.Name, hdr.Typeflag)
		if pathErr != nil {
			return 0, 0, pathErr
		}
		if skip {
			continue
		}
		written, isFile, entryErr := s.applyTarEntry(root, slug, cleaned, hdr, tr, bytesTotal, cr, decompressed, maxDecompressed)
		if entryErr != nil {
			return 0, 0, entryErr
		}
		if isFile {
			filesCount++
			bytesTotal += written
		}
	}

	if drainErr := s.drainAndValidateStream(slug, decompressed, cr, maxDecompressed, filesCount); drainErr != nil {
		return 0, 0, drainErr
	}
	return filesCount, bytesTotal, nil
}

func (s *Store) applyTarEntry(root *os.Root, slug, cleaned string, hdr *tar.Header, tr *tar.Reader, bytesTotal int64, cr, decompressed *countingReader, maxDecompressed int64) (int64, bool, error) {
	switch hdr.Typeflag {
	case tar.TypeDir:
		if mkErr := root.MkdirAll(cleaned, dirMode); mkErr != nil {
			return 0, false, wrapMkdirErr(slug, cleaned, mkErr)
		}
		return 0, false, nil
	case tar.TypeReg:
		written, wErr := writeArchiveFile(root, slug, cleaned, hdr.Size, tr, s.cfg.MaxExtractedBytes-bytesTotal)
		if wErr != nil {
			if sizeErr := s.checkStreamLimits(slug, cr, decompressed, maxDecompressed); sizeErr != nil {
				return 0, false, sizeErr
			}
			return 0, false, wErr
		}
		return written, true, nil
	default:
		return 0, false, oops.In(errDomain).With("slug", slug).With("entry", hdr.Name).Wrapf(model.ErrInvalidArchive, "unsupported tar entry type %d", hdr.Typeflag)
	}
}

func (s *Store) checkStreamLimits(slug string, cr, decompressed *countingReader, maxDecompressed int64) error {
	if cr.n > s.cfg.MaxBundleBytes {
		return bundleTooLargeErr(slug, "compressed bundle exceeds %d bytes", s.cfg.MaxBundleBytes)
	}
	if decompressed.n > maxDecompressed {
		return bundleTooLargeErr(slug, "decompressed bundle exceeds %d bytes", maxDecompressed)
	}
	return nil
}

func (s *Store) drainAndValidateStream(slug string, decompressed, cr *countingReader, maxDecompressed int64, filesCount int) error {
	if _, drainErr := io.Copy(io.Discard, decompressed); drainErr != nil {
		return oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, drainErr), "drain archive stream")
	}
	if sizeErr := s.checkStreamLimits(slug, cr, decompressed, maxDecompressed); sizeErr != nil {
		return sizeErr
	}
	if filesCount == 0 {
		return oops.In(errDomain).With("slug", slug).Wrapf(model.ErrInvalidArchive, "archive contains no files")
	}
	return nil
}

func openTarStream(r io.Reader, slug string, maxBundleBytes, maxDecompressed int64) (*tar.Reader, *countingReader, *countingReader, func() error, error) {
	cr := &countingReader{r: io.LimitReader(r, maxBundleBytes+1)}
	br := bufio.NewReaderSize(cr, peekHeaderSize)
	magic, err := br.Peek(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, nil, nil, oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, err), "peek archive header")
	}
	if cr.n > maxBundleBytes {
		return nil, nil, nil, nil, bundleTooLargeErr(slug, "compressed bundle exceeds %d bytes", maxBundleBytes)
	}
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gzErr := gzip.NewReader(br)
		if gzErr != nil {
			return nil, nil, nil, nil, oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, gzErr), "open gzip stream")
		}
		decompressed := &countingReader{r: io.LimitReader(gz, maxDecompressed+1)}
		return tar.NewReader(decompressed), decompressed, cr, gz.Close, nil
	}
	decompressed := &countingReader{r: io.LimitReader(br, maxDecompressed+1)}
	return tar.NewReader(decompressed), decompressed, cr, func() error { return nil }, nil
}

func maxDecompressedLimit(cfg config.Config) int64 {
	overhead := int64(cfg.MaxFiles)*tarEntryOverhead + tarTrailerReserve
	if cfg.MaxExtractedBytes > math.MaxInt64-overhead-1 {
		return math.MaxInt64 - 1
	}
	return cfg.MaxExtractedBytes + overhead
}

func cleanArchivePath(slug, raw string, typeflag byte) (string, bool, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') || strings.ContainsRune(raw, '\\') {
		return "", false, oops.In(errDomain).With("slug", slug).With("entry", raw).Wrapf(model.ErrInvalidArchive, "unsafe archive path %q", raw)
	}
	if strings.HasPrefix(raw, "/") || slices.Contains(strings.Split(raw, "/"), "..") {
		return "", false, oops.In(errDomain).With("slug", slug).With("entry", raw).Wrapf(model.ErrInvalidArchive, "path traversal in archive entry %q", raw)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		if typeflag == tar.TypeDir {
			return "", true, nil
		}
		return "", false, oops.In(errDomain).With("slug", slug).With("entry", raw).Wrapf(model.ErrInvalidArchive, "invalid archive file path %q", raw)
	}
	return cleaned, false, nil
}

func writeArchiveFile(root *os.Root, slug, name string, hdrSize int64, r io.Reader, remaining int64) (int64, error) {
	if hdrSize > remaining {
		return 0, bundleTooLargeErr(slug, "extracted bundle exceeds max bytes")
	}
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, dirMode); err != nil {
			return 0, wrapMkdirErr(slug, name, err)
		}
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(errors.Join(model.ErrInvalidArchive, err), "duplicate archive entry %q", name)
		}
		return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(err, "create archive file")
	}
	written, copyErr := copyArchiveEntry(slug, name, f, io.LimitReader(r, remaining))
	closeErr := f.Close()
	if copyErr != nil {
		return 0, errors.Join(copyErr, closeErr)
	}
	if closeErr != nil {
		return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(closeErr, "close archive file")
	}
	return written, nil
}

func copyArchiveEntry(slug, name string, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, copyBufSize)
	var written int64
	for {
		n, rErr := src.Read(buf)
		if n > 0 {
			nw, wErr := dst.Write(buf[:n])
			written += int64(nw)
			if wErr != nil {
				return written, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(wErr, "write archive file")
			}
		}
		if errors.Is(rErr, io.EOF) {
			return written, nil
		}
		if rErr != nil {
			if errors.Is(rErr, context.Canceled) || errors.Is(rErr, context.DeadlineExceeded) {
				return written, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(rErr, "read archive file canceled")
			}
			return written, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(errors.Join(model.ErrInvalidArchive, rErr), "read archive file")
		}
	}
}

func wrapMkdirErr(slug, entry string, err error) error {
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EEXIST) || errors.Is(err, os.ErrExist) {
		return oops.In(errDomain).With("slug", slug).With("entry", entry).Wrapf(errors.Join(model.ErrInvalidArchive, err), "archive directory conflict")
	}
	return oops.In(errDomain).With("slug", slug).With("entry", entry).Wrapf(err, "create archive directory")
}

func parsePickEvents(slug string, data []byte) ([]model.PickEvent, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 4096), maxPickLineLen)
	events := []model.PickEvent{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev model.PickEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return nil, oops.In(errDomain).With("slug", slug).Wrapf(err, "decode pick event")
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return nil, oops.In(errDomain).With("slug", slug).Wrapf(err, "scan pick events")
	}
	return events, nil
}

func newVersionID(now time.Time) string {
	return fmt.Sprintf("%d-%s", now.UnixNano(), strings.ToLower(rand.Text()[:12]))
}

func isExpired(meta model.PreviewMeta, now time.Time) bool {
	return !now.Before(meta.ExpiresAt)
}

func bundleTooLargeErr(slug, format string, args ...any) error {
	return oops.In(errDomain).With("slug", slug).Wrapf(model.ErrBundleTooLarge, format, args...)
}
