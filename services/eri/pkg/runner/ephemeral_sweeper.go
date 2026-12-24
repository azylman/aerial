package runner

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultEphemeralSweepInterval is the default interval between TTL sweeps of ephemeral runtime state.
	DefaultEphemeralSweepInterval = 1 * time.Minute
	// DefaultEphemeralSweepTTL is the default age threshold after which inactive ephemeral session artifacts are pruned.
	DefaultEphemeralSweepTTL = 2 * time.Minute
)

var (
	ephemeralFlatSessionDirs = []string{
		filepath.Join(".gemini", "antigravity-cli", "conversations"),
		filepath.Join(".gemini", "antigravity-cli", "brain"),
		filepath.Join(".gemini", "antigravity-cli", "presence"),
	}
	ephemeralNestedSessionDirs = []string{
		filepath.Join(".claude", "projects"),
		filepath.Join(".codex", "sessions"),
		filepath.Join(".local", "share", "muse", "sessions"),
	}
)

// sweepEphemeralRuntimeHome removes inactive session artifacts older than ttl under an ephemeral runtime home.
// Symlinked directories and entries are skipped so persistent homes (which symlink conversations/brain) are never touched.
func sweepEphemeralRuntimeHome(homeDir string, ttl time.Duration, now time.Time, activeIDs map[string]struct{}) int {
	cleanHome := strings.TrimSpace(homeDir)
	if cleanHome == "" || ttl <= 0 {
		return 0
	}
	removed := 0
	for _, rel := range ephemeralFlatSessionDirs {
		removed += sweepFlatSessionDir(filepath.Join(cleanHome, rel), ttl, now, activeIDs)
	}
	for _, rel := range ephemeralNestedSessionDirs {
		removed += sweepNestedSessionDir(filepath.Join(cleanHome, rel), ttl, now, activeIDs, true)
	}
	return removed
}

func isRealDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir()
}

func matchesActiveSession(name string, activeIDs map[string]struct{}) bool {
	if len(activeIDs) == 0 || name == "" {
		return false
	}
	for id := range activeIDs {
		if id != "" && strings.Contains(name, id) {
			return true
		}
	}
	return false
}

func dirHasRecentEntry(dir string, ttl time.Duration, now time.Time) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		fullPath := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(fullPath)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if now.Sub(info.ModTime()) < ttl {
			return true
		}
		if info.IsDir() && dirHasRecentEntry(fullPath, ttl, now) {
			return true
		}
	}
	return false
}

func sweepFlatSessionDir(dir string, ttl time.Duration, now time.Time, activeIDs map[string]struct{}) int {
	if !isRealDir(dir) {
		return 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		name := entry.Name()
		if matchesActiveSession(name, activeIDs) {
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, err := os.Lstat(fullPath)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if now.Sub(info.ModTime()) < ttl {
			continue
		}
		if info.IsDir() {
			if dirHasRecentEntry(fullPath, ttl, now) {
				continue
			}
			if err := os.RemoveAll(fullPath); err == nil {
				removed++
			}
		} else if err := os.Remove(fullPath); err == nil {
			removed++
		}
	}
	return removed
}

func sweepNestedSessionDir(dir string, ttl time.Duration, now time.Time, activeIDs map[string]struct{}, isRoot bool) int {
	dirInfo, err := os.Lstat(dir)
	if err != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return 0
	}
	dirModTime := dirInfo.ModTime()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		name := entry.Name()
		if matchesActiveSession(name, activeIDs) {
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, err := os.Lstat(fullPath)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			removed += sweepNestedSessionDir(fullPath, ttl, now, activeIDs, false)
			continue
		}
		if now.Sub(info.ModTime()) < ttl {
			continue
		}
		if err := os.Remove(fullPath); err == nil {
			removed++
		}
	}
	if !isRoot && now.Sub(dirModTime) >= ttl {
		remaining, err := os.ReadDir(dir)
		if err == nil && len(remaining) == 0 {
			if err := os.Remove(dir); err == nil {
				removed++
			}
		}
	}
	return removed
}

func (p *InterchangeablePool) startSweeper() {
	if p == nil || p.sweepInterval <= 0 || p.underlying == nil {
		return
	}
	if p.underlying.GeminiHomeDir() == "" {
		return
	}
	p.sweepOnce.Do(func() {
		p.mu.Lock()
		if p.closed.Load() {
			p.mu.Unlock()
			return
		}
		p.bgWg.Add(1)
		p.mu.Unlock()

		go func() {
			defer p.bgWg.Done()
			p.sweepEphemeralNow()
			ticker := time.NewTicker(p.sweepInterval)
			defer ticker.Stop()
			for {
				select {
				case <-p.ctx.Done():
					return
				case <-ticker.C:
					p.sweepEphemeralNow()
				}
			}
		}()
	})
}

func (p *InterchangeablePool) sweepEphemeralNow() {
	if p == nil || p.underlying == nil {
		return
	}
	home := p.underlying.GeminiHomeDir()
	if home == "" {
		return
	}
	removed := sweepEphemeralRuntimeHome(home, p.sweepTTL, time.Now(), p.underlying.ActiveSessionIDs())
	if removed > 0 {
		log.Printf("[InterchangeablePool] Pruned %d expired ephemeral runtime artifacts under %s", removed, home)
	}
}

// GeminiHomeDir returns the configured runtime home directory for daemons in this pool.
func (p *UnifiedProcessPool) GeminiHomeDir() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return strings.TrimSpace(p.cfg.GeminiHomeDir)
}

func addTrimmedSessionID(ids map[string]struct{}, raw string) {
	if id := strings.TrimSpace(raw); id != "" {
		ids[id] = struct{}{}
	}
}

func (d *StreamingDaemon) appendActiveSessionIDs(ids map[string]struct{}) {
	if d == nil || d.State() == StateClosed {
		return
	}
	addTrimmedSessionID(ids, d.SessionID())

	d.inflightMu.Lock()
	defer d.inflightMu.Unlock()
	for _, turn := range d.inflight {
		if turn == nil {
			continue
		}
		for _, sub := range turn.pendingAgySubagents {
			addTrimmedSessionID(ids, sub.conversationID)
		}
		for childID := range turn.museChildParentID {
			addTrimmedSessionID(ids, childID)
		}
		for childID := range turn.museSubscribedChildren {
			addTrimmedSessionID(ids, childID)
		}
		for _, childID := range turn.museItemChildSession {
			addTrimmedSessionID(ids, childID)
		}
	}
}

// ActiveSessionIDs returns the set of non-empty CLI session IDs and tracked in-flight
// child/subagent session IDs currently owned by live daemons.
func (p *UnifiedProcessPool) ActiveSessionIDs() map[string]struct{} {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	daemons := make([]*StreamingDaemon, 0, len(p.daemons))
	for _, d := range p.daemons {
		if d != nil {
			daemons = append(daemons, d)
		}
	}
	p.mu.RUnlock()

	ids := make(map[string]struct{}, len(daemons))
	for _, d := range daemons {
		d.appendActiveSessionIDs(ids)
	}
	return ids
}
