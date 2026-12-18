package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/coven/internal/store"
)

type entityMergeAction struct {
	KeepID int64  `json:"keep_id"`
	DropID int64  `json:"drop_id"`
	Reason string `json:"reason"`
}

type entityAliasPruneAction struct {
	EntityID int64  `json:"entity_id"`
	Alias    string `json:"alias"`
	Reason   string `json:"reason"`
}

type entityConsolidationResponse struct {
	Merges       []entityMergeAction      `json:"merges"`
	PruneAliases []entityAliasPruneAction `json:"prune_aliases"`
}

// EntityConsolidationWatermarkThreadID is the sentinel thread_id stored in extraction_watermarks
// to track the last completed entity consolidation pass.
const EntityConsolidationWatermarkThreadID = "__coven_dream_entities__"

// ConsolidateEntities audits stored entities and aliases using the LLM to merge duplicate entities
// and prune non-name or generic slang aliases.
func ConsolidateEntities(ctx context.Context, s store.Store, llmFunc LLMClientFunc) (int, error) {
	return ConsolidateEntitiesWithOptions(ctx, s, llmFunc, false)
}

// ConsolidateEntitiesWithOptions audits stored entities and aliases using the LLM.
// When force is true, it bypasses the EntityConsolidationWatermarkThreadID skip check
// while still advancing the watermark after a valid parsed response.
func ConsolidateEntitiesWithOptions(ctx context.Context, s store.Store, llmFunc LLMClientFunc, force bool) (int, error) {
	if s == nil || llmFunc == nil {
		return 0, oops.In(errDomain).New("store and llmFunc cannot be nil")
	}

	items, err := s.ListEntitiesForConsolidation(ctx)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list entities for consolidation")
	}
	if len(items) == 0 {
		return 0, nil
	}

	var maxEntityID int64
	for _, it := range items {
		if it.ID > maxEntityID {
			maxEntityID = it.ID
		}
	}

	if !force && !entitiesNeedConsolidation(ctx, s, items) {
		return 0, nil
	}

	prompt, sig := buildEntityConsolidationPrompt(items)
	llmKey := dreamLLMKey("coven:entities:all:"+hash16(sig), dreamKeyAttemptFrom(ctx))
	rawResp, err := llmFunc(withLLMKey(ctx, llmKey), prompt)
	if err != nil {
		if errors.Is(err, eriwire.ErrRateLimited) {
			return 0, err
		}
		return 0, oops.In(errDomain).Wrapf(err, "entity consolidation llm call failed")
	}

	parsed, err := parseEntityConsolidationResponse(rawResp)
	if err != nil {
		log.Printf("[coven-entities] warning: invalid consolidation response: %v", err)
		return 0, nil
	}

	applied := applyEntityConsolidationPlan(ctx, s, items, parsed)
	if wmUpdateErr := s.UpdateConversationFactWatermark(ctx, EntityConsolidationWatermarkThreadID, maxEntityID); wmUpdateErr != nil {
		log.Printf("[coven-entities] warning: failed to update entity consolidation watermark: %v", wmUpdateErr)
	}
	return applied, nil
}

func entitiesNeedConsolidation(ctx context.Context, s store.Store, items []store.EntityConsolidationItem) bool {
	_, lastRunAt, wmErr := s.GetConversationFactWatermark(ctx, EntityConsolidationWatermarkThreadID)
	if wmErr != nil {
		log.Printf("[coven-entities] warning: failed to read entity consolidation watermark, evaluating all entities: %v", wmErr)
		return true
	}
	if lastRunAt == nil {
		return true
	}
	for _, it := range items {
		if it.UpdatedAt.After(*lastRunAt) {
			return true
		}
	}
	return false
}

func applyEntityConsolidationPlan(ctx context.Context, s store.Store, items []store.EntityConsolidationItem, parsed *entityConsolidationResponse) int {
	validIDs := make(map[int64]bool, len(items))
	for _, it := range items {
		validIDs[it.ID] = true
	}

	dropped := make(map[int64]bool)
	applied := 0

	for _, m := range parsed.Merges {
		if m.KeepID <= 0 || m.DropID <= 0 || m.KeepID == m.DropID {
			continue
		}
		if !validIDs[m.KeepID] || !validIDs[m.DropID] || dropped[m.KeepID] || dropped[m.DropID] {
			continue
		}
		if mergeErr := s.MergeDuplicateEntities(ctx, m.KeepID, m.DropID); mergeErr != nil {
			log.Printf("[coven-entities] warning merging entity %d into %d: %v", m.DropID, m.KeepID, mergeErr)
			continue
		}
		dropped[m.DropID] = true
		applied++
	}

	for _, p := range parsed.PruneAliases {
		alias := strings.TrimSpace(p.Alias)
		if p.EntityID <= 0 || alias == "" || !validIDs[p.EntityID] || dropped[p.EntityID] {
			continue
		}
		if delErr := s.DeleteEntityAlias(ctx, p.EntityID, alias); delErr != nil {
			log.Printf("[coven-entities] warning pruning alias %q from entity %d: %v", alias, p.EntityID, delErr)
			continue
		}
		applied++
	}

	return applied
}

func buildEntityConsolidationPrompt(items []store.EntityConsolidationItem) (string, string) {
	var sb strings.Builder
	sb.WriteString("You are auditing a relational entity graph for duplicates and noisy aliases.\n")
	sb.WriteString("Identify ONLY obvious duplicate entities that represent the exact same person/place/thing (prefer keeping the entity with higher edge/fact count or more complete canonical_name), and aliases that are generic slang/non-names (e.g. 'bro', 'dude', 'user', 'me', 'buddy', 'pal').\n")
	sb.WriteString("Return ONLY a JSON object with this schema:\n")
	sb.WriteString(`{"merges":[{"keep_id":1,"drop_id":2,"reason":"..."}],"prune_aliases":[{"entity_id":1,"alias":"bro","reason":"..."}]}` + "\n\n")
	sb.WriteString("Entities:\n")

	sigParts := make([]string, 0, len(items))
	for _, it := range items {
		sigParts = append(sigParts, strconv.FormatInt(it.ID, 10)+":"+strconv.Itoa(len(it.Aliases)))
		fmt.Fprintf(&sb, "- id=%d name=%q kind=%q edges=%d facts=%d aliases=%v summary=%q\n",
			it.ID, it.CanonicalName, it.Kind, it.EdgeCount, it.FactCount, it.Aliases, truncateDreamText(it.Summary, 160))
	}
	slices.Sort(sigParts)
	return sb.String(), strings.Join(sigParts, ",")
}

func parseEntityConsolidationResponse(raw string) (*entityConsolidationResponse, error) {
	clean := cleanOuterCodeFences(raw)
	firstBrace := strings.Index(clean, "{")
	if firstBrace == -1 {
		return nil, oops.In(errDomain).New("no json object found in entity consolidation response")
	}
	var resp entityConsolidationResponse
	if err := json.NewDecoder(strings.NewReader(clean[firstBrace:])).Decode(&resp); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to decode entity consolidation response")
	}
	return &resp, nil
}

func truncateDreamText(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= maxLen {
		return trimmed
	}
	return trimmed[:maxLen] + "..."
}
