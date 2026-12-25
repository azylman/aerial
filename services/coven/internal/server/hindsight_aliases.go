package server

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// hindsightResolvedConfig pairs the static Hindsight config with the in-memory speaker alias map
// resolved from Postgres entity_aliases plus implicit role defaults. The map is never read from YAML.
type hindsightResolvedConfig struct {
	config.HindsightConfig

	SpeakerAliases map[string]string
}

// hindsightAliasOverrides returns the high-precedence alias overrides from implicit role defaults
// ("user" -> DefaultUserName, "assistant" -> AssistantName). Returns nil when none are configured.
func hindsightAliasOverrides(cfg config.HindsightConfig) map[string]string {
	overrides := make(map[string]string)
	if user := strings.TrimSpace(cfg.DefaultUserName); user != "" {
		overrides["user"] = user
	}
	if assistant := strings.TrimSpace(cfg.AssistantName); assistant != "" {
		overrides["assistant"] = assistant
	}
	if len(overrides) == 0 {
		return nil
	}
	return overrides
}

// loadDynamicHindsightConfig builds the speaker alias map from Postgres entity_aliases (lowest) and
// implicit role defaults ("user" -> DefaultUserName, "assistant" -> AssistantName, highest). On nil
// store or DB error, it logs a warning (for DB errors) and continues with the role defaults.
func loadDynamicHindsightConfig(ctx context.Context, st store.Store, cfg config.HindsightConfig) hindsightResolvedConfig {
	merged := make(map[string]string)
	if st != nil {
		dbCtx, cancel := context.WithTimeout(ctx, hindsightDBTimeout)
		dbAliases, err := st.ListEntityAliases(dbCtx)
		cancel()
		if err != nil {
			slog.WarnContext(ctx, "[hindsight] failed to load entity aliases from database; falling back to role defaults", "error", err)
		} else {
			keys := make([]string, 0, len(dbAliases))
			for k := range dbAliases {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, rawKey := range keys {
				k := strings.ToLower(strings.TrimSpace(rawKey))
				v := strings.TrimSpace(dbAliases[rawKey])
				if k == "" || v == "" {
					continue
				}
				merged[k] = v
			}
		}
	}
	maps.Copy(merged, hindsightAliasOverrides(cfg))
	resolved := hindsightResolvedConfig{HindsightConfig: cfg}
	if len(merged) > 0 {
		resolved.SpeakerAliases = merged
	}
	return resolved
}

func mapHindsightEntityType(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "person", "family", "doctor", "teacher":
		return "PERSON"
	case "org":
		return "ORG"
	case "place":
		return "LOCATION"
	case "agent", "project":
		return "CONCEPT"
	default:
		return ""
	}
}

func applyHindsightAliasOverrides(matchedAliases, overrides map[string]string) (effective map[string]string, retained map[string]struct{}, overridden map[string][]string) {
	effective = make(map[string]string, len(matchedAliases))
	retained = make(map[string]struct{}, len(matchedAliases))
	overridden = make(map[string][]string)
	for alias, canonical := range matchedAliases {
		a := strings.ToLower(strings.TrimSpace(alias))
		c := strings.TrimSpace(canonical)
		if a == "" || c == "" {
			continue
		}
		ovr, hasOvr := overrides[a]
		if !hasOvr || ovr == "" {
			effective[a] = c
			retained[strings.ToLower(c)] = struct{}{}
			continue
		}
		isSelf := strings.EqualFold(a, ovr)
		if !isSelf {
			effective[a] = ovr
		}
		if strings.EqualFold(c, ovr) {
			continue
		}
		key := strings.ToLower(c)
		if isSelf {
			if _, exists := overridden[key]; !exists {
				overridden[key] = nil
			}
			continue
		}
		overridden[key] = append(overridden[key], ovr)
	}
	return effective, retained, overridden
}

func resolveHindsightEnrichment(content string, matched []store.Entity, matchedAliases, overrides map[string]string) ([]store.Entity, map[string]string) {
	if len(overrides) == 0 {
		return matched, matchedAliases
	}
	effectiveAliases, retainedCanonical, overriddenTargets := applyHindsightAliasOverrides(matchedAliases, overrides)
	if len(overriddenTargets) == 0 {
		return matched, effectiveAliases
	}

	contentLower := strings.ToLower(content)
	kept := make([]store.Entity, 0, len(matched))
	var replacements []store.Entity
	for _, m := range matched {
		key := strings.ToLower(strings.TrimSpace(m.CanonicalName))
		ovrs, isOverridden := overriddenTargets[key]
		if !isOverridden {
			kept = append(kept, m)
			continue
		}
		if _, hasOtherAlias := retainedCanonical[key]; hasOtherAlias || store.ContainsWordBoundary(contentLower, key) {
			kept = append(kept, m)
		}
		for _, ovr := range ovrs {
			if !strings.EqualFold(ovr, m.CanonicalName) {
				replacements = append(replacements, store.Entity{CanonicalName: ovr, Kind: m.Kind})
			}
		}
	}
	return append(kept, replacements...), effectiveAliases
}

func mergeHindsightEntities(existing []HindsightEntityInput, matched []store.Entity) []HindsightEntityInput {
	seen := make(map[string]struct{}, len(existing)+len(matched))
	entities := make([]HindsightEntityInput, 0, len(existing)+len(matched))
	addEntity := func(text, entityType string) {
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		entities = append(entities, HindsightEntityInput{
			Text: trimmed,
			Type: strings.TrimSpace(entityType),
		})
	}
	for _, e := range existing {
		addEntity(e.Text, e.Type)
	}
	for _, m := range matched {
		addEntity(m.CanonicalName, mapHindsightEntityType(m.Kind))
	}
	if len(entities) == 0 {
		return nil
	}
	slices.SortFunc(entities, func(a, b HindsightEntityInput) int {
		if c := strings.Compare(a.Text, b.Text); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})
	return entities
}

func appendHindsightAliasContext(base string, matchedAliases map[string]string) string {
	pairMap := make(map[string]string, len(matchedAliases))
	for alias, canonical := range matchedAliases {
		a := strings.ToLower(strings.TrimSpace(alias))
		c := strings.TrimSpace(canonical)
		if a == "" || c == "" || strings.EqualFold(a, c) {
			continue
		}
		pairMap[a] = c
	}
	if len(pairMap) == 0 {
		return base
	}
	keys := make([]string, 0, len(pairMap))
	for k := range pairMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if len(keys) > maxHindsightAliasContextPairs {
		keys = keys[:maxHindsightAliasContextPairs]
	}
	pairs := make([]string, len(keys))
	for j, k := range keys {
		pairs[j] = k + "=" + pairMap[k]
	}
	aliasSuffix := "aliases: " + strings.Join(pairs, ", ")
	if trimmed := strings.TrimSpace(base); trimmed != "" {
		return trimmed + " — " + aliasSuffix
	}
	return aliasSuffix
}

// enrichHindsightRetainItems performs fast, uncapped word-boundary entity/alias matching (zero
// embedding calls or edge/fact loads) on each item's Content, applying high-precedence alias
// overrides (role defaults) so conflicting DB rows never disagree
// with rendered speaker names. Populates deduplicated sorted item.Entities and appends up to
// maxHindsightAliasContextPairs matched alias=Canonical hints to item.Context. Best-effort:
// returns items unchanged when st is nil or DB matching fails.
func enrichHindsightRetainItems(ctx context.Context, st store.Store, overrides map[string]string, items []HindsightRetainItem) []HindsightRetainItem {
	if st == nil || len(items) == 0 {
		return items
	}
	out := slices.Clone(items)
	for i := range out {
		content := strings.TrimSpace(out[i].Content)
		if content == "" {
			continue
		}
		dbCtx, cancel := context.WithTimeout(ctx, hindsightDBTimeout)
		matched, matchedAliases, err := st.MatchEntityRefs(dbCtx, content)
		cancel()
		if err != nil {
			slog.WarnContext(ctx, "[hindsight] failed to enrich retain item with entity aliases",
				"document_id", out[i].DocumentID,
				"error", err,
			)
			continue
		}
		matched, matchedAliases = resolveHindsightEnrichment(content, matched, matchedAliases, overrides)
		if entities := mergeHindsightEntities(out[i].Entities, matched); len(entities) > 0 {
			out[i].Entities = entities
		}
		out[i].Context = appendHindsightAliasContext(out[i].Context, matchedAliases)
	}
	return out
}
