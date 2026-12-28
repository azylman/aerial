package startpage

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

// secretEnvPrefix namespaces startpage secrets so secret_ref values cannot read arbitrary env vars.
const secretEnvPrefix = "STARTPAGE_SECRET_"

// LoadStartpageConfig reads an optional user YAML overlay from path and merges it over CoreDefaults.
// When path is empty or the file does not exist, it returns CoreDefaults with a nil error.
func LoadStartpageConfig(path string) (Config, error) {
	base := CoreDefaults()
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return base, nil
	}
	cleanPath = filepath.Clean(cleanPath)

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return base, nil
		}
		return Config{}, oops.In(errDomain).Wrapf(err, "startpage: failed to read config %s", cleanPath)
	}

	var overlay Config
	if err := yaml.Unmarshal(data, &overlay); err != nil {
		return Config{}, oops.In(errDomain).Wrapf(err, "startpage: failed to parse YAML from %s", cleanPath)
	}
	return MergeConfigs(base, overlay), nil
}

// MergeConfigs overlays user configuration on top of base configuration using name matching.
// Hidden groups, cards, and bookmarks are omitted from the merged result.
func MergeConfigs(base, overlay Config) Config {
	out := Config{
		Title:     base.Title,
		Weather:   cloneWeather(base.Weather),
		Groups:    mergeGroups(base.Groups, overlay.Groups),
		Bookmarks: mergeBookmarkGroups(base.Bookmarks, overlay.Bookmarks),
	}
	if t := strings.TrimSpace(overlay.Title); t != "" {
		out.Title = t
	}
	if overlay.Weather != nil {
		out.Weather = cloneWeather(overlay.Weather)
	}
	return out
}

func cloneWeather(w *WeatherConfig) *WeatherConfig {
	if w == nil {
		return nil
	}
	cp := *w
	return &cp
}

func cloneWidget(w *WidgetConfig) *WidgetConfig {
	if w == nil {
		return nil
	}
	cp := *w
	if w.Mappings != nil {
		cp.Mappings = make([]FieldMapping, len(w.Mappings))
		for i, m := range w.Mappings {
			cp.Mappings[i] = cloneFieldMapping(m)
		}
	}
	if w.Templates != nil {
		cp.Templates = append([]HATemplate(nil), w.Templates...)
	}
	if w.Headers != nil {
		cp.Headers = maps.Clone(w.Headers)
	}
	if w.Parameters != nil {
		cp.Parameters = maps.Clone(w.Parameters)
	}
	if w.Subrequests != nil {
		cp.Subrequests = make([]SubrequestConfig, len(w.Subrequests))
		for i, s := range w.Subrequests {
			cp.Subrequests[i] = SubrequestConfig{
				Name:       s.Name,
				URL:        s.URL,
				Method:     s.Method,
				SecretRef:  s.SecretRef,
				Headers:    maps.Clone(s.Headers),
				Parameters: maps.Clone(s.Parameters),
			}
		}
	}
	return &cp
}

func cloneFieldMapping(m FieldMapping) FieldMapping {
	cp := m
	if m.WarnAbove != nil {
		v := *m.WarnAbove
		cp.WarnAbove = &v
	}
	if m.CritAbove != nil {
		v := *m.CritAbove
		cp.CritAbove = &v
	}
	return cp
}

func cloneCard(c CardConfig) CardConfig {
	cp := c
	cp.Widget = cloneWidget(c.Widget)
	return cp
}

func overrideCard(dst *CardConfig, src CardConfig) {
	if v := strings.TrimSpace(src.Href); v != "" {
		dst.Href = v
	}
	if v := strings.TrimSpace(src.Icon); v != "" {
		dst.Icon = v
	}
	if v := strings.TrimSpace(src.Description); v != "" {
		dst.Description = v
	}
	if v := strings.TrimSpace(src.HealthURL); v != "" {
		dst.HealthURL = v
	}
	if src.Widget != nil {
		dst.Widget = cloneWidget(src.Widget)
	}
}

func mergeNamedItems[T any](
	base, overlay []T,
	nameOf func(T) string,
	hiddenOf func(T) bool,
	cloneItem func(T) T,
	overrideItem func(dst *T, src T),
	setName func(dst *T, name string),
) []T {
	result := make([]T, 0, len(base)+len(overlay))
	indexByName := make(map[string]int, len(base))

	for _, item := range base {
		if hiddenOf(item) || strings.TrimSpace(nameOf(item)) == "" {
			continue
		}
		indexByName[nameOf(item)] = len(result)
		result = append(result, cloneItem(item))
	}

	hidden := make(map[string]bool)
	for _, ov := range overlay {
		name := strings.TrimSpace(nameOf(ov))
		if name == "" {
			continue
		}
		if hiddenOf(ov) {
			hidden[name] = true
			continue
		}
		delete(hidden, name)
		if idx, exists := indexByName[name]; exists {
			overrideItem(&result[idx], ov)
			continue
		}
		cp := cloneItem(ov)
		setName(&cp, name)
		indexByName[name] = len(result)
		result = append(result, cp)
	}

	filtered := make([]T, 0, len(result))
	for _, item := range result {
		if !hidden[nameOf(item)] {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func mergeCards(base, overlay []CardConfig) []CardConfig {
	return mergeNamedItems(
		base, overlay,
		func(c CardConfig) string { return c.Name },
		func(c CardConfig) bool { return c.Hidden },
		cloneCard,
		overrideCard,
		func(dst *CardConfig, name string) { dst.Name = name },
	)
}

func mergeGroups(base, overlay []GroupConfig) []GroupConfig {
	merged := mergeNamedItems(
		base, overlay,
		func(g GroupConfig) string { return g.Name },
		func(g GroupConfig) bool { return g.Hidden },
		func(g GroupConfig) GroupConfig {
			return GroupConfig{
				Name:    g.Name,
				Order:   g.Order,
				Columns: g.Columns,
				Items:   mergeCards(nil, g.Items),
			}
		},
		func(dst *GroupConfig, src GroupConfig) {
			if src.Order != 0 {
				dst.Order = src.Order
			}
			if src.Columns != 0 {
				dst.Columns = src.Columns
			}
			dst.Items = mergeCards(dst.Items, src.Items)
		},
		func(dst *GroupConfig, name string) { dst.Name = name },
	)
	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].Order < merged[j].Order
	})
	return merged
}

func overrideBookmarkItem(dst *BookmarkItemConfig, src BookmarkItemConfig) {
	if v := strings.TrimSpace(src.Abbr); v != "" {
		dst.Abbr = v
	}
	if v := strings.TrimSpace(src.Href); v != "" {
		dst.Href = v
	}
	if v := strings.TrimSpace(src.Icon); v != "" {
		dst.Icon = v
	}
	if v := strings.TrimSpace(src.Description); v != "" {
		dst.Description = v
	}
}

func mergeBookmarkItems(base, overlay []BookmarkItemConfig) []BookmarkItemConfig {
	return mergeNamedItems(
		base, overlay,
		func(i BookmarkItemConfig) string { return i.Name },
		func(i BookmarkItemConfig) bool { return i.Hidden },
		func(i BookmarkItemConfig) BookmarkItemConfig { return i },
		overrideBookmarkItem,
		func(dst *BookmarkItemConfig, name string) { dst.Name = name },
	)
}

func mergeBookmarkGroups(base, overlay []BookmarkGroupConfig) []BookmarkGroupConfig {
	merged := mergeNamedItems(
		base, overlay,
		func(g BookmarkGroupConfig) string { return g.Name },
		func(g BookmarkGroupConfig) bool { return g.Hidden },
		func(g BookmarkGroupConfig) BookmarkGroupConfig {
			return BookmarkGroupConfig{
				Name:  g.Name,
				Order: g.Order,
				Items: mergeBookmarkItems(nil, g.Items),
			}
		},
		func(dst *BookmarkGroupConfig, src BookmarkGroupConfig) {
			if src.Order != 0 {
				dst.Order = src.Order
			}
			dst.Items = mergeBookmarkItems(dst.Items, src.Items)
		},
		func(dst *BookmarkGroupConfig, name string) { dst.Name = name },
	)
	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].Order < merged[j].Order
	})
	return merged
}

// ResolveSecret resolves secretRef from STARTPAGE_SECRET_<KEY> via lookup.
// Invalid keys containing characters outside [A-Za-z0-9_-] return "".
func ResolveSecret(lookup func(string) string, secretRef string) string {
	key := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secretRef), "-", "_"))
	if key == "" {
		return ""
	}
	for _, r := range key {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return ""
		}
	}
	if lookup == nil {
		lookup = os.Getenv
	}
	return strings.TrimSpace(lookup(secretEnvPrefix + key))
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// CardID returns a deterministic slug ID for a group/card pair.
func CardID(groupName, cardName string) string {
	g := slugify(groupName)
	c := slugify(cardName)
	if g == "" {
		g = "group"
	}
	if c == "" {
		c = "card"
	}
	return g + "--" + c
}

type assignedCard struct {
	id   string
	card CardConfig
}

func assignCardIDs(groups []GroupConfig) [][]assignedCard {
	seen := make(map[string]int)
	out := make([][]assignedCard, len(groups))
	for gi, g := range groups {
		cards := make([]assignedCard, 0, len(g.Items))
		for _, c := range g.Items {
			baseID := CardID(g.Name, c.Name)
			seen[baseID]++
			id := baseID
			if count := seen[baseID]; count > 1 {
				id = baseID + "-" + strconv.Itoa(count)
			}
			cards = append(cards, assignedCard{id: id, card: c})
		}
		out[gi] = cards
	}
	return out
}

// BuildPublicConfig returns a sanitized configuration DTO safe to expose over HTTP.
func BuildPublicConfig(cfg Config) PublicConfig {
	assigned := assignCardIDs(cfg.Groups)
	groups := make([]PublicGroup, 0, len(cfg.Groups))
	for gi, g := range cfg.Groups {
		items := make([]PublicCard, 0, len(assigned[gi]))
		for _, ac := range assigned[gi] {
			pc := PublicCard{
				ID:          ac.id,
				Name:        ac.card.Name,
				Href:        ac.card.Href,
				Icon:        ac.card.Icon,
				Description: ac.card.Description,
				HasHealth:   strings.TrimSpace(ac.card.HealthURL) != "",
			}
			if ac.card.Widget != nil {
				pc.WidgetType = strings.TrimSpace(ac.card.Widget.Type)
				if ac.card.Widget.RefreshSeconds > 0 {
					pc.RefreshSeconds = ac.card.Widget.RefreshSeconds
				}
			}
			items = append(items, pc)
		}
		groups = append(groups, PublicGroup{
			Name:    g.Name,
			Order:   g.Order,
			Columns: g.Columns,
			Items:   items,
		})
	}

	bookmarks := make([]PublicBookmarkGroup, 0, len(cfg.Bookmarks))
	for _, bg := range cfg.Bookmarks {
		items := make([]PublicBookmarkItem, 0, len(bg.Items))
		for _, item := range bg.Items {
			items = append(items, PublicBookmarkItem{
				Name:        item.Name,
				Abbr:        item.Abbr,
				Href:        item.Href,
				Icon:        item.Icon,
				Description: item.Description,
			})
		}
		bookmarks = append(bookmarks, PublicBookmarkGroup{
			Name:  bg.Name,
			Order: bg.Order,
			Items: items,
		})
	}

	title := strings.TrimSpace(cfg.Title)
	if title == "" {
		title = "Aerial"
	}

	return PublicConfig{
		Title:          title,
		WeatherEnabled: cfg.Weather != nil,
		Groups:         groups,
		Bookmarks:      bookmarks,
	}
}
