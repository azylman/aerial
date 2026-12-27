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
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/preview/internal/config"
	"github.com/azylman/aerial/services/preview/internal/model"
)

const (
	errDomain = "preview.store"

	dirMode        = 0o755
	fileMode       = 0o644
	peekHeaderSize = 512
	maxPickLineLen = 1 << 20
	metaSuffix     = ".json"
	eventsSuffix   = ".jsonl"
	tempMetaPrefix = ".tmp-"
	versionsSubdir = "versions"
	metaSubdir     = "_meta"
	eventsSubdir   = "_events"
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
	for _, dir := range []string{s.versionsDir(), s.metaDir(), s.eventsDir()} {
		if err := os.MkdirAll(dir, dirMode); err != nil {
			return nil, oops.In(errDomain).With("dir", dir).Wrapf(err, "create store directory")
		}
	}
	return s, nil
}

// PublishTar extracts a raw or gzip-compressed tar archive into a new version
// directory for slug, atomically swaps its metadata file, prunes superseded
// version directories, and evicts oldest slugs when MaxPreviews is exceeded.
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

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	versionID := newVersionID(now)
	slugDir := s.slugVersionsDir(slug)
	stageDir := filepath.Join(slugDir, versionID)
	if mkErr := os.MkdirAll(stageDir, dirMode); mkErr != nil {
		return model.PreviewMeta{}, oops.In(errDomain).With("slug", slug).Wrapf(mkErr, "create stage directory")
	}

	committed := false
	defer func() {
		if !committed {
			err = errors.Join(err, s.cleanupFailedStage(slug, stageDir))
		}
	}()

	tr, innerReader, cr, closeStream, err := openTarStream(r, slug, s.cfg.MaxBundleBytes)
	if err != nil {
		return model.PreviewMeta{}, err
	}
	filesCount, bytesTotal, extractErr := s.extractTar(ctx, slug, stageDir, tr, innerReader, cr)
	if closeErr := closeStream(); extractErr == nil && closeErr != nil {
		extractErr = oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, closeErr), "close archive stream")
	}
	if extractErr != nil {
		return model.PreviewMeta{}, extractErr
	}

	meta = model.PreviewMeta{
		Slug:          slug,
		Title:         title,
		ActiveVersion: versionID,
		CreatedAt:     now,
		ExpiresAt:     now.Add(ttl),
		FilesCount:    filesCount,
		BytesTotal:    bytesTotal,
	}
	if err := s.writeMetaAtomic(meta); err != nil {
		return model.PreviewMeta{}, err
	}
	committed = true

	if err := s.pruneOldVersions(slug, versionID); err != nil {
		return model.PreviewMeta{}, err
	}
	if err := s.evictExcessPreviews(slug); err != nil {
		return model.PreviewMeta{}, err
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

func (s *Store) cleanupFailedStage(slug, stageDir string) error {
	rmErr := os.RemoveAll(stageDir)
	if _, err := os.Stat(s.metaPath(slug)); errors.Is(err, os.ErrNotExist) {
		rmErr = errors.Join(rmErr, os.RemoveAll(s.slugVersionsDir(slug)))
	}
	return rmErr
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
			return nil, err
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

func (s *Store) evictExcessPreviews(keepSlug string) error {
	all, err := s.readAllMetasLocked()
	if err != nil {
		return err
	}
	excess := len(all) - s.cfg.MaxPreviews
	if excess <= 0 {
		return nil
	}
	slices.SortFunc(all, func(a, b model.PreviewMeta) int {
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

func (s *Store) extractTar(ctx context.Context, slug, stageDir string, tr *tar.Reader, innerReader io.Reader, cr *countingReader) (filesCount int, bytesTotal int64, err error) {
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
		if cr.n > s.cfg.MaxBundleBytes {
			return 0, 0, bundleTooLargeErr(slug, "compressed bundle exceeds %d bytes", s.cfg.MaxBundleBytes)
		}
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return 0, 0, oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, nextErr), "read tar header")
		}
		cleaned, skip, pathErr := cleanArchivePath(slug, hdr.Name, hdr.Typeflag)
		if pathErr != nil {
			return 0, 0, pathErr
		}
		if skip {
			continue
		}
		entries++
		if entries > s.cfg.MaxFiles {
			return 0, 0, bundleTooLargeErr(slug, "archive exceeds %d entries", s.cfg.MaxFiles)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if mkErr := root.MkdirAll(cleaned, dirMode); mkErr != nil {
				return 0, 0, oops.In(errDomain).With("slug", slug).With("entry", cleaned).Wrapf(mkErr, "create archive directory")
			}
		case tar.TypeReg:
			written, wErr := writeArchiveFile(root, slug, cleaned, hdr.Size, tr, s.cfg.MaxExtractedBytes-bytesTotal)
			if wErr != nil {
				if cr.n > s.cfg.MaxBundleBytes {
					return 0, 0, bundleTooLargeErr(slug, "compressed bundle exceeds %d bytes", s.cfg.MaxBundleBytes)
				}
				return 0, 0, wErr
			}
			filesCount++
			bytesTotal += written
		default:
			return 0, 0, oops.In(errDomain).With("slug", slug).With("entry", hdr.Name).Wrapf(model.ErrInvalidArchive, "unsupported tar entry type %d", hdr.Typeflag)
		}
	}

	if drainErr := s.drainAndValidateStream(slug, innerReader, cr, filesCount, bytesTotal); drainErr != nil {
		return 0, 0, drainErr
	}
	return filesCount, bytesTotal, nil
}

func (s *Store) drainAndValidateStream(slug string, innerReader io.Reader, cr *countingReader, filesCount int, bytesTotal int64) error {
	remaining := s.cfg.MaxExtractedBytes - bytesTotal
	drained, drainErr := io.Copy(io.Discard, io.LimitReader(innerReader, remaining+1))
	if drainErr != nil {
		return oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, drainErr), "drain archive stream")
	}
	if drained > remaining {
		return bundleTooLargeErr(slug, "extracted bundle exceeds max bytes")
	}
	if _, rawDrainErr := io.Copy(io.Discard, cr); rawDrainErr != nil {
		return oops.In(errDomain).With("slug", slug).Wrapf(errors.Join(model.ErrInvalidArchive, rawDrainErr), "drain compressed stream")
	}
	if cr.n > s.cfg.MaxBundleBytes {
		return bundleTooLargeErr(slug, "compressed bundle exceeds %d bytes", s.cfg.MaxBundleBytes)
	}
	if filesCount == 0 {
		return oops.In(errDomain).With("slug", slug).Wrapf(model.ErrInvalidArchive, "archive contains no files")
	}
	return nil
}

func openTarStream(r io.Reader, slug string, maxBundleBytes int64) (*tar.Reader, io.Reader, *countingReader, func() error, error) {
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
		return tar.NewReader(gz), gz, cr, gz.Close, nil
	}
	return tar.NewReader(br), br, cr, func() error { return nil }, nil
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
			return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(err, "create parent directory")
		}
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(errors.Join(model.ErrInvalidArchive, err), "duplicate archive entry %q", name)
		}
		return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(err, "create archive file")
	}
	written, copyErr := io.Copy(f, io.LimitReader(r, remaining))
	closeErr := f.Close()
	if joinErr := errors.Join(copyErr, closeErr); joinErr != nil {
		return 0, oops.In(errDomain).With("slug", slug).With("entry", name).Wrapf(joinErr, "write archive file")
	}
	return written, nil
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
