package progresscard

import (
	"context"
	"embed"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"golang.org/x/sync/singleflight"
)

//go:embed assets/*.png
var emojiAssets embed.FS

const (
	emojiRequestTimeout = 2 * time.Second
	emojiFailureBackoff = 60 * time.Second
)

type emojiSpec struct {
	badge        string
	name         string
	assetPath    string
	unicodeGlyph string
}

var emojiSpecs = []emojiSpec{
	{badge: BadgeDone, name: "ae_done_v4", assetPath: "assets/ae_done.png", unicodeGlyph: "✓"},
	{badge: BadgeActive, name: "ae_active_v4", assetPath: "assets/ae_active.png", unicodeGlyph: "▸"},
	{badge: BadgePR, name: "ae_pr_v4", assetPath: "assets/ae_pr.png", unicodeGlyph: "⑂"},
	{badge: BadgeDeploy, name: "ae_deploy_v4", assetPath: "assets/ae_deploy.png", unicodeGlyph: "↓"},
	{badge: BadgeFailed, name: "ae_failed_v4", assetPath: "assets/ae_failed.png", unicodeGlyph: "✕"},
	{badge: BadgeCancelled, name: "ae_cancelled_v4", assetPath: "assets/ae_cancelled.png", unicodeGlyph: "−"},
	{badge: BadgeQueued, name: "ae_queued_v4", assetPath: "assets/ae_queued.png", unicodeGlyph: "○"},
}

// DefaultGlyph returns the clean Unicode fallback glyph for a canonical badge key.
func DefaultGlyph(badge string) string {
	switch strings.ToLower(strings.TrimSpace(badge)) {
	case BadgeDone:
		return "✓"
	case BadgeActive:
		return "▸"
	case BadgePR:
		return "⑂"
	case BadgeDeploy:
		return "↓"
	case BadgeFailed:
		return "✕"
	case BadgeCancelled:
		return "−"
	default:
		return "○"
	}
}

// EmojiSet holds resolved Discord Application Emoji strings keyed by canonical badge name.
type EmojiSet struct {
	glyphs map[string]string
}

// NewEmojiSet constructs an EmojiSet from a map of canonical badge keys to rendered Discord emoji strings.
func NewEmojiSet(glyphs map[string]string) *EmojiSet {
	if len(glyphs) == 0 {
		return nil
	}
	cp := make(map[string]string, len(glyphs))
	for k, v := range glyphs {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			cp[strings.ToLower(strings.TrimSpace(k))] = trimmed
		}
	}
	if len(cp) == 0 {
		return nil
	}
	return &EmojiSet{glyphs: cp}
}

// Glyph returns the resolved Discord Application Emoji for badge, or the Unicode fallback when unavailable.
func (s *EmojiSet) Glyph(badge string) string {
	key := strings.ToLower(strings.TrimSpace(badge))
	if s != nil {
		if g, ok := s.glyphs[key]; ok && g != "" {
			return g
		}
	}
	return DefaultGlyph(key)
}

// ComponentEmoji returns a *discordgo.ComponentEmoji for badge when a custom Discord Application Emoji
// is resolved in the set, or nil when unavailable.
func (s *EmojiSet) ComponentEmoji(badge string) *discordgo.ComponentEmoji {
	if s == nil {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(badge))
	raw, ok := s.glyphs[key]
	if !ok || raw == "" {
		return nil
	}
	name, id, animated, valid := parseCustomEmoji(raw)
	if !valid {
		return nil
	}
	return &discordgo.ComponentEmoji{
		Name:     name,
		ID:       id,
		Animated: animated,
	}
}

func parseCustomEmoji(raw string) (name, id string, animated, ok bool) {
	s := strings.TrimSpace(raw)
	var body string
	switch {
	case strings.HasPrefix(s, "<a:") && strings.HasSuffix(s, ">"):
		animated = true
		body = s[3 : len(s)-1]
	case strings.HasPrefix(s, "<:") && strings.HasSuffix(s, ">"):
		body = s[2 : len(s)-1]
	default:
		return "", "", false, false
	}
	name, id, found := strings.Cut(body, ":")
	if !found || name == "" || id == "" {
		return "", "", false, false
	}
	for i := range len(id) {
		if id[i] < '0' || id[i] > '9' {
			return "", "", false, false
		}
	}
	return name, id, animated, true
}

// ApplicationEmojiClient is the minimal Discord REST interface required for Application Emoji provisioning.
// *discordgo.Session satisfies this interface natively.
type ApplicationEmojiClient interface {
	Application(appID string) (*discordgo.Application, error)
	ApplicationEmojis(appID string, options ...discordgo.RequestOption) ([]*discordgo.Emoji, error)
	ApplicationEmojiCreate(appID string, data *discordgo.EmojiParams, options ...discordgo.RequestOption) (*discordgo.Emoji, error)
}

var _ ApplicationEmojiClient = (*discordgo.Session)(nil)

type emojiCacheEntry struct {
	set        *EmojiSet
	retryAfter time.Time
}

// EmojiCache lazily resolves and provisions Discord Application Emojis per agent/bot key.
// It uses synchronous singleflight deduplication with zero background goroutines.
type EmojiCache struct {
	mu      sync.RWMutex
	entries map[string]emojiCacheEntry
	group   singleflight.Group
	now     func() time.Time
}

// NewEmojiCache creates a new per-bot Application Emoji cache.
func NewEmojiCache() *EmojiCache {
	return &EmojiCache{
		entries: make(map[string]emojiCacheEntry),
		now:     time.Now,
	}
}

func (c *EmojiCache) currentTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Resolve returns the cached EmojiSet for agentKey, lazily provisioning any missing Application Emojis.
// On any error or rate-limit, it caches a 60-second negative backoff and returns nil so callers fall back to Unicode.
func (c *EmojiCache) Resolve(ctx context.Context, agentKey string, client ApplicationEmojiClient) *EmojiSet {
	if c == nil || client == nil {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(agentKey))
	now := c.currentTime()

	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if ok {
		if entry.set != nil {
			return entry.set
		}
		if now.Before(entry.retryAfter) {
			return nil
		}
	}

	v, err, _ := c.group.Do(key, func() (any, error) {
		now := c.currentTime()
		c.mu.RLock()
		cached, found := c.entries[key]
		c.mu.RUnlock()
		if found {
			if cached.set != nil {
				return cached.set, nil
			}
			if now.Before(cached.retryAfter) {
				return (*EmojiSet)(nil), nil
			}
		}

		set := syncApplicationEmojis(ctx, client)
		c.mu.Lock()
		if c.entries == nil {
			c.entries = make(map[string]emojiCacheEntry)
		}
		if set != nil {
			c.entries[key] = emojiCacheEntry{set: set}
		} else {
			c.entries[key] = emojiCacheEntry{retryAfter: c.currentTime().Add(emojiFailureBackoff)}
		}
		c.mu.Unlock()
		return set, nil
	})
	if err != nil {
		return nil
	}
	set, ok := v.(*EmojiSet)
	if !ok {
		return nil
	}
	return set
}

func syncApplicationEmojis(ctx context.Context, client ApplicationEmojiClient) *EmojiSet {
	reqCtx, cancel := context.WithTimeout(ctx, emojiRequestTimeout)
	defer cancel()

	opts := []discordgo.RequestOption{
		discordgo.WithContext(reqCtx),
		discordgo.WithRetryOnRatelimit(false),
	}

	app, err := client.Application("@me")
	if err != nil || app == nil || strings.TrimSpace(app.ID) == "" {
		return nil
	}
	appID := strings.TrimSpace(app.ID)

	existingList, err := client.ApplicationEmojis(appID, opts...)
	if err != nil {
		return nil
	}
	byName := indexEmojisByName(existingList)

	glyphs := make(map[string]string, len(emojiSpecs))
	relisted := false
	for _, spec := range emojiSpecs {
		if id, ok := byName[spec.name]; ok {
			glyphs[spec.badge] = formatCustomEmoji(spec.name, id)
			continue
		}
		pngBytes, readErr := emojiAssets.ReadFile(spec.assetPath)
		if readErr != nil {
			return nil
		}
		dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
		created, createErr := client.ApplicationEmojiCreate(appID, &discordgo.EmojiParams{
			Name:  spec.name,
			Image: dataURI,
		}, opts...)
		if createErr == nil && created != nil && strings.TrimSpace(created.ID) != "" {
			id := strings.TrimSpace(created.ID)
			byName[spec.name] = id
			glyphs[spec.badge] = formatCustomEmoji(spec.name, id)
			continue
		}
		// Concurrent multi-pod startup race: re-list once to pick up an emoji created by another pod.
		if !relisted {
			relisted = true
			if refreshed, listErr := client.ApplicationEmojis(appID, opts...); listErr == nil {
				byName = indexEmojisByName(refreshed)
				if id, ok := byName[spec.name]; ok {
					glyphs[spec.badge] = formatCustomEmoji(spec.name, id)
					continue
				}
			}
		}
		return nil
	}
	return NewEmojiSet(glyphs)
}

func indexEmojisByName(list []*discordgo.Emoji) map[string]string {
	out := make(map[string]string, len(list))
	for _, e := range list {
		if e == nil {
			continue
		}
		name := strings.TrimSpace(e.Name)
		id := strings.TrimSpace(e.ID)
		if name != "" && id != "" {
			out[name] = id
		}
	}
	return out
}

func formatCustomEmoji(name, id string) string {
	return fmt.Sprintf("<:%s:%s>", name, id)
}
