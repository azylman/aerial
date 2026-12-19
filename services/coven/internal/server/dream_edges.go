package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	// DefaultEdgeConsolidationMinSim is the minimum pairwise cosine similarity required
	// for all edges in a complete-linkage cluster to be consolidated into a single edge.
	DefaultEdgeConsolidationMinSim = 0.75

	// DefaultEdgeLLMMinEdges is the minimum number of surviving edges on an undirected
	// entity pair (min(source_entity_id, target_entity_id), max(source_entity_id, target_entity_id))
	// required to trigger the LLM cleanup pass.
	DefaultEdgeLLMMinEdges = 3

	// EdgeConsolidationWatermarkThreadID is the sentinel thread_id stored in extraction_watermarks
	// to track the last completed entity edge consolidation pass.
	EdgeConsolidationWatermarkThreadID = "__coven_dream_entity_edges__"

	maxEdgeConsolidationPasses = 10
	maxEdgeLLMCandidatePairs   = 25
)

type edgePairKey struct {
	entityA int64
	entityB int64
}

func canonicalEdgePairKey(srcID, dstID int64) edgePairKey {
	if srcID <= dstID {
		return edgePairKey{entityA: srcID, entityB: dstID}
	}
	return edgePairKey{entityA: dstID, entityB: srcID}
}

type edgeLLMMergeAction struct {
	KeepID  int64   `json:"keep_id"`
	DropIDs []int64 `json:"drop_ids"`
	Reason  string  `json:"reason"`
}

type edgeLLMDeleteAction struct {
	EdgeID int64  `json:"edge_id"`
	Reason string `json:"reason"`
}

type edgeConsolidationLLMResponse struct {
	Merges  []edgeLLMMergeAction  `json:"merges"`
	Deletes []edgeLLMDeleteAction `json:"deletes"`
}

func normalizeEdgeRelation(rel string) string {
	return strings.ToLower(strings.TrimSpace(rel))
}

func humanizeEdgeRelation(normRel string) string {
	return strings.ReplaceAll(normRel, "_", " ")
}

func sortEdgesForSurvivor(edges []store.EntityEdge, relFreq map[string]int) {
	slices.SortStableFunc(edges, func(a, b store.EntityEdge) int {
		freqA := relFreq[normalizeEdgeRelation(a.Relation)]
		freqB := relFreq[normalizeEdgeRelation(b.Relation)]
		if c := cmp.Compare(freqB, freqA); c != 0 {
			return c
		}
		lenA := len(strings.TrimSpace(a.Relation))
		lenB := len(strings.TrimSpace(b.Relation))
		if c := cmp.Compare(lenA, lenB); c != 0 {
			return c
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

func clusterEdgesCompleteLinkage(edges []store.EntityEdge, embeddings map[string][]float32, minSim float64) [][]store.EntityEdge {
	assigned := make([]bool, len(edges))
	clusters := make([][]store.EntityEdge, 0)

	for i := range edges {
		if assigned[i] {
			continue
		}
		assigned[i] = true
		cluster := []store.EntityEdge{edges[i]}

		for j := i + 1; j < len(edges); j++ {
			if assigned[j] {
				continue
			}
			candNorm := normalizeEdgeRelation(edges[j].Relation)
			candEmb := embeddings[candNorm]
			fits := true
			for _, member := range cluster {
				memberNorm := normalizeEdgeRelation(member.Relation)
				if memberNorm == candNorm {
					continue
				}
				memberEmb := embeddings[memberNorm]
				if len(memberEmb) == 0 || len(candEmb) == 0 || CosineSimilarity(memberEmb, candEmb) < minSim {
					fits = false
					break
				}
			}
			if fits {
				assigned[j] = true
				cluster = append(cluster, edges[j])
			}
		}
		if len(cluster) >= 2 {
			clusters = append(clusters, cluster)
		}
	}
	return clusters
}

func mergeEdgeNotes(cluster []store.EntityEdge) string {
	var parts []string
	var lowerParts []string

	for _, e := range cluster {
		trimmed := strings.TrimSpace(e.Notes)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		duplicate := false
		for _, existing := range lowerParts {
			if existing == lower || strings.Contains(existing, lower) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		parts = append(parts, trimmed)
		lowerParts = append(lowerParts, lower)
	}
	return strings.Join(parts, "; ")
}

// ConsolidateEntityEdges merges redundant synonymous and reciprocal entity_edges rows sharing
// the same undirected entity pair (in either direction) using a complete-linkage cosine
// similarity convergence loop, followed by a bounded LLM cleanup pass for undirected pairs that
// still have at least DefaultEdgeLLMMinEdges surviving edges.
func ConsolidateEntityEdges(ctx context.Context, s store.Store, client store.OllamaClient, llmFunc LLMClientFunc) (int, error) {
	return ConsolidateEntityEdgesWithOptions(ctx, s, client, llmFunc, false)
}

// ConsolidateEntityEdgesWithOptions runs hybrid entity edge consolidation, optionally bypassing
// the dirty-pair watermark check when force is true.
func ConsolidateEntityEdgesWithOptions(ctx context.Context, s store.Store, client store.OllamaClient, llmFunc LLMClientFunc, force bool) (int, error) {
	if s == nil || client == nil {
		return 0, nil
	}

	snap, err := s.GetEntityGraphSnapshot(ctx)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to load entity graph snapshot")
	}
	if snap == nil || len(snap.Edges) < 2 {
		return 0, nil
	}

	var lastRunAt *time.Time
	if !force {
		var wmErr error
		_, lastRunAt, wmErr = s.GetConversationFactWatermark(ctx, EdgeConsolidationWatermarkThreadID)
		if wmErr != nil {
			log.Printf("[coven-edges] warning: failed to read edge consolidation watermark, evaluating all pairs: %v", wmErr)
			lastRunAt = nil
		}
	}

	relFreq, byPair, pairKeys, sortedRels, maxEdgeID := selectDirtyEdgePairs(snap.Edges, lastRunAt, force)
	if len(pairKeys) == 0 {
		return 0, nil
	}

	embeddings, err := embedEdgeRelations(ctx, client, sortedRels)
	if err != nil {
		return 0, err
	}

	totalDropped := 0
	for _, key := range pairKeys {
		remaining, dropped, pairErr := consolidateEdgePairDeterministic(ctx, s, byPair[key], relFreq, embeddings)
		totalDropped += dropped
		if pairErr != nil {
			return totalDropped, pairErr
		}
		byPair[key] = remaining
	}

	llmFailed := false
	if llmFunc != nil {
		llmDropped, failed, llmErr := consolidateEntityEdgesWithLLM(ctx, s, snap.Entities, pairKeys, byPair, llmFunc)
		totalDropped += llmDropped
		if llmErr != nil {
			return totalDropped, llmErr
		}
		llmFailed = failed
	}

	if !llmFailed {
		if wmUpdateErr := s.UpdateConversationFactWatermark(ctx, EdgeConsolidationWatermarkThreadID, maxEdgeID); wmUpdateErr != nil {
			log.Printf("[coven-edges] warning: failed to update edge consolidation watermark: %v", wmUpdateErr)
		}
	}
	return totalDropped, nil
}

func selectDirtyEdgePairs(
	edges []store.EntityEdge,
	lastRunAt *time.Time,
	force bool,
) (map[string]int, map[edgePairKey][]store.EntityEdge, []edgePairKey, []string, int64) {
	relFreq := make(map[string]int, len(edges))
	byPair := make(map[edgePairKey][]store.EntityEdge)
	var maxEdgeID int64
	for _, e := range edges {
		if e.ID > maxEdgeID {
			maxEdgeID = e.ID
		}
		norm := normalizeEdgeRelation(e.Relation)
		if norm == "" {
			continue
		}
		relFreq[norm]++
		key := canonicalEdgePairKey(e.SourceEntityID, e.TargetEntityID)
		byPair[key] = append(byPair[key], e)
	}

	pairKeys := make([]edgePairKey, 0, len(byPair))
	uniqueRels := make(map[string]struct{})
	for k, pairEdges := range byPair {
		if len(pairEdges) < 2 {
			continue
		}
		if !force && lastRunAt != nil && !edgePairDirty(pairEdges, *lastRunAt) {
			continue
		}
		pairKeys = append(pairKeys, k)
		for _, e := range pairEdges {
			uniqueRels[normalizeEdgeRelation(e.Relation)] = struct{}{}
		}
	}
	slices.SortFunc(pairKeys, func(a, b edgePairKey) int {
		if c := cmp.Compare(a.entityA, b.entityA); c != 0 {
			return c
		}
		return cmp.Compare(a.entityB, b.entityB)
	})

	sortedRels := make([]string, 0, len(uniqueRels))
	for rel := range uniqueRels {
		sortedRels = append(sortedRels, rel)
	}
	slices.Sort(sortedRels)
	return relFreq, byPair, pairKeys, sortedRels, maxEdgeID
}

func embedEdgeRelations(ctx context.Context, client store.OllamaClient, sortedRels []string) (map[string][]float32, error) {
	embeddings := make(map[string][]float32, len(sortedRels))
	for _, rel := range sortedRels {
		emb, embErr := client.GenerateEmbedding(ctx, humanizeEdgeRelation(rel), false, 2)
		if embErr != nil {
			return nil, oops.In(errDomain).With("relation", rel).Wrapf(embErr, "failed to embed edge relation")
		}
		embeddings[rel] = emb
	}
	return embeddings, nil
}

func edgePairDirty(edges []store.EntityEdge, lastRunAt time.Time) bool {
	for _, e := range edges {
		if e.UpdatedAt.After(lastRunAt) {
			return true
		}
	}
	return false
}

func consolidateEdgePairDeterministic(
	ctx context.Context,
	s store.Store,
	edges []store.EntityEdge,
	relFreq map[string]int,
	embeddings map[string][]float32,
) ([]store.EntityEdge, int, error) {
	totalDropped := 0
	for pass := 0; pass < maxEdgeConsolidationPasses && len(edges) >= 2; pass++ {
		sortEdgesForSurvivor(edges, relFreq)
		clusters := clusterEdgesCompleteLinkage(edges, embeddings, DefaultEdgeConsolidationMinSim)
		if len(clusters) == 0 {
			break
		}
		droppedIDs := make(map[int64]struct{})
		updatedNotes := make(map[int64]string, len(clusters))
		for _, cluster := range clusters {
			survivor := cluster[0]
			dropIDs := make([]int64, 0, len(cluster)-1)
			for _, dropped := range cluster[1:] {
				dropIDs = append(dropIDs, dropped.ID)
			}
			mergedNotes := mergeEdgeNotes(cluster)
			if mergeErr := s.MergeDuplicateEntityEdges(ctx, survivor.ID, dropIDs, mergedNotes); mergeErr != nil {
				return edges, totalDropped, oops.In(errDomain).With("keep_id", survivor.ID).Wrapf(mergeErr, "failed to merge duplicate entity edges")
			}
			totalDropped += len(dropIDs)
			updatedNotes[survivor.ID] = mergedNotes
			for _, id := range dropIDs {
				droppedIDs[id] = struct{}{}
			}
		}
		edges = pruneConsolidatedEdges(edges, droppedIDs, updatedNotes)
	}
	return edges, totalDropped, nil
}

func pruneConsolidatedEdges(edges []store.EntityEdge, droppedIDs map[int64]struct{}, updatedNotes map[int64]string) []store.EntityEdge {
	remaining := make([]store.EntityEdge, 0, len(edges)-len(droppedIDs))
	for _, e := range edges {
		if _, dropped := droppedIDs[e.ID]; dropped {
			continue
		}
		if notes, ok := updatedNotes[e.ID]; ok {
			e.Notes = notes
		}
		remaining = append(remaining, e)
	}
	return remaining
}

func consolidateEntityEdgesWithLLM(
	ctx context.Context,
	s store.Store,
	entities []store.EntityGraphNode,
	pairKeys []edgePairKey,
	byPair map[edgePairKey][]store.EntityEdge,
	llmFunc LLMClientFunc,
) (int, bool, error) {
	candidatePairs := make([]edgePairKey, 0)
	for _, key := range pairKeys {
		if len(byPair[key]) >= DefaultEdgeLLMMinEdges {
			candidatePairs = append(candidatePairs, key)
		}
	}
	if len(candidatePairs) == 0 {
		return 0, false, nil
	}
	if len(candidatePairs) > maxEdgeLLMCandidatePairs {
		slices.SortFunc(candidatePairs, func(a, b edgePairKey) int {
			if c := cmp.Compare(len(byPair[b]), len(byPair[a])); c != 0 {
				return c
			}
			if c := cmp.Compare(a.entityA, b.entityA); c != 0 {
				return c
			}
			return cmp.Compare(a.entityB, b.entityB)
		})
	}

	entitiesByID := make(map[int64]store.EntityGraphNode, len(entities))
	for _, ent := range entities {
		entitiesByID[ent.ID] = ent
	}

	totalApplied := 0
	for start := 0; start < len(candidatePairs); start += maxEdgeLLMCandidatePairs {
		end := min(start+maxEdgeLLMCandidatePairs, len(candidatePairs))
		batch := candidatePairs[start:end]

		prompt, sig := buildEdgeConsolidationLLMPrompt(batch, byPair, entitiesByID)
		llmKey := dreamLLMKey("coven:entity-edges:"+hash16(sig), dreamKeyAttemptFrom(ctx))
		rawResp, llmErr := llmFunc(withLLMKey(ctx, llmKey), prompt)
		if llmErr != nil {
			if errors.Is(llmErr, eriwire.ErrRateLimited) {
				return totalApplied, true, llmErr
			}
			log.Printf("[coven-edges] warning: entity edge consolidation llm call failed: %v", llmErr)
			return totalApplied, true, nil
		}

		parsed, parseErr := parseEdgeConsolidationLLMResponse(rawResp)
		if parseErr != nil {
			log.Printf("[coven-edges] warning: invalid edge consolidation LLM response: %v", parseErr)
			return totalApplied, true, nil
		}

		applied, applyErr := applyEdgeConsolidationLLMPlan(ctx, s, batch, byPair, parsed)
		totalApplied += applied
		if applyErr != nil {
			return totalApplied, true, applyErr
		}
	}
	return totalApplied, false, nil
}

func buildEdgeConsolidationLLMPrompt(
	candidatePairs []edgePairKey,
	byPair map[edgePairKey][]store.EntityEdge,
	entitiesByID map[int64]store.EntityGraphNode,
) (string, string) {
	var sb strings.Builder
	sb.WriteString("You are auditing entity_edges in a relational knowledge graph where the same undirected entity pair still has multiple edges (in either direction).\n")
	sb.WriteString("For each undirected pair (A <-> B), identify:\n")
	sb.WriteString("1. merges: redundant reciprocal, inverse, or synonymous edges between the EXACT same two entities across either direction (keep the clearest canonical direction and relation as keep_id and list redundant edge IDs in drop_ids).\n")
	sb.WriteString("2. deletes: clearly bogus, nonsensical, or contradictory edges that do not make sense for the two entity types/summaries (never delete all edges on a pair; preserve distinct valid relationships).\n")
	sb.WriteString("Never merge edges across different entity pairs. Return ONLY a JSON object with this schema:\n")
	sb.WriteString(`{"merges":[{"keep_id":1,"drop_ids":[2],"reason":"..."}],"deletes":[{"edge_id":3,"reason":"..."}]}` + "\n\n")
	sb.WriteString("Candidate entity pairs:\n")

	sigParts := make([]string, 0, len(candidatePairs))
	for _, key := range candidatePairs {
		entA := entitiesByID[key.entityA]
		entB := entitiesByID[key.entityB]
		nameA := entA.CanonicalName
		if nameA == "" {
			nameA = strconv.FormatInt(key.entityA, 10)
		}
		nameB := entB.CanonicalName
		if nameB == "" {
			nameB = strconv.FormatInt(key.entityB, 10)
		}
		fmt.Fprintf(&sb, "\nPair %d <-> %d:\n", key.entityA, key.entityB)
		fmt.Fprintf(&sb, "  Entity A: id=%d name=%q kind=%q summary=%q\n",
			key.entityA, nameA, entA.Kind, truncateDreamText(entA.Summary, 160))
		fmt.Fprintf(&sb, "  Entity B: id=%d name=%q kind=%q summary=%q\n",
			key.entityB, nameB, entB.Kind, truncateDreamText(entB.Summary, 160))
		sb.WriteString("  Edges:\n")

		edges := byPair[key]
		edgeIDParts := make([]string, 0, len(edges))
		for _, e := range edges {
			edgeIDParts = append(edgeIDParts, strconv.FormatInt(e.ID, 10))
			fmt.Fprintf(&sb, "    - id=%d %d -> %d relation=%q notes=%q\n",
				e.ID, e.SourceEntityID, e.TargetEntityID, e.Relation, truncateDreamText(e.Notes, 160))
		}
		slices.Sort(edgeIDParts)
		sigParts = append(sigParts, fmt.Sprintf("%d<->%d:%s", key.entityA, key.entityB, strings.Join(edgeIDParts, ",")))
	}

	return sb.String(), strings.Join(sigParts, ";")
}

func parseEdgeConsolidationLLMResponse(raw string) (*edgeConsolidationLLMResponse, error) {
	clean := cleanOuterCodeFences(raw)
	firstBrace := strings.Index(clean, "{")
	if firstBrace == -1 {
		return nil, oops.In(errDomain).New("no json object found in edge consolidation response")
	}
	var resp edgeConsolidationLLMResponse
	if err := json.NewDecoder(strings.NewReader(clean[firstBrace:])).Decode(&resp); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to decode edge consolidation response")
	}
	return &resp, nil
}

type edgeLLMPlanState struct {
	edgeByID       map[int64]store.EntityEdge
	pairOfEdge     map[int64]edgePairKey
	remainingCount map[edgePairKey]int
	dropped        map[int64]bool
	kept           map[int64]bool
}

func newEdgeLLMPlanState(candidatePairs []edgePairKey, byPair map[edgePairKey][]store.EntityEdge) *edgeLLMPlanState {
	st := &edgeLLMPlanState{
		edgeByID:       make(map[int64]store.EntityEdge),
		pairOfEdge:     make(map[int64]edgePairKey),
		remainingCount: make(map[edgePairKey]int, len(candidatePairs)),
		dropped:        make(map[int64]bool),
		kept:           make(map[int64]bool),
	}
	for _, key := range candidatePairs {
		canonKey := canonicalEdgePairKey(key.entityA, key.entityB)
		edges := byPair[key]
		st.remainingCount[canonKey] += len(edges)
		for _, e := range edges {
			st.edgeByID[e.ID] = e
			st.pairOfEdge[e.ID] = canonicalEdgePairKey(e.SourceEntityID, e.TargetEntityID)
		}
	}
	return st
}

func (st *edgeLLMPlanState) validateMerge(m edgeLLMMergeAction) (store.EntityEdge, edgePairKey, []int64, []store.EntityEdge, bool) {
	if m.KeepID <= 0 || st.dropped[m.KeepID] {
		return store.EntityEdge{}, edgePairKey{}, nil, nil, false
	}
	keepEdge, ok := st.edgeByID[m.KeepID]
	if !ok {
		return store.EntityEdge{}, edgePairKey{}, nil, nil, false
	}
	keepPair := st.pairOfEdge[m.KeepID]

	dropSeen := make(map[int64]struct{}, len(m.DropIDs))
	validDropIDs := make([]int64, 0, len(m.DropIDs))
	cluster := make([]store.EntityEdge, 1, 1+len(m.DropIDs))
	cluster[0] = keepEdge

	for _, id := range m.DropIDs {
		if id <= 0 || id == m.KeepID || st.dropped[id] {
			continue
		}
		if _, dup := dropSeen[id]; dup {
			continue
		}
		dropEdge, exists := st.edgeByID[id]
		if !exists || st.pairOfEdge[id] != keepPair {
			continue
		}
		dropSeen[id] = struct{}{}
		validDropIDs = append(validDropIDs, id)
		cluster = append(cluster, dropEdge)
	}
	return keepEdge, keepPair, validDropIDs, cluster, len(validDropIDs) > 0
}

func (st *edgeLLMPlanState) collectDeleteIDs(deletes []edgeLLMDeleteAction) []int64 {
	deleteIDs := make([]int64, 0, len(deletes))
	for _, d := range deletes {
		if d.EdgeID <= 0 || st.dropped[d.EdgeID] || st.kept[d.EdgeID] {
			continue
		}
		if _, exists := st.edgeByID[d.EdgeID]; !exists {
			continue
		}
		pair := st.pairOfEdge[d.EdgeID]
		if st.remainingCount[pair] <= 1 {
			continue
		}
		st.dropped[d.EdgeID] = true
		st.remainingCount[pair]--
		deleteIDs = append(deleteIDs, d.EdgeID)
	}
	return deleteIDs
}

func applyEdgeConsolidationLLMPlan(
	ctx context.Context,
	s store.Store,
	candidatePairs []edgePairKey,
	byPair map[edgePairKey][]store.EntityEdge,
	parsed *edgeConsolidationLLMResponse,
) (int, error) {
	st := newEdgeLLMPlanState(candidatePairs, byPair)
	applied := 0

	for _, m := range parsed.Merges {
		keepEdge, keepPair, validDropIDs, cluster, ok := st.validateMerge(m)
		if !ok {
			continue
		}
		mergedNotes := mergeEdgeNotes(cluster)
		if mergeErr := s.MergeDuplicateEntityEdges(ctx, m.KeepID, validDropIDs, mergedNotes); mergeErr != nil {
			return applied, oops.In(errDomain).With("keep_id", m.KeepID).Wrapf(mergeErr, "failed to merge llm-consolidated entity edges")
		}
		keepEdge.Notes = mergedNotes
		st.edgeByID[m.KeepID] = keepEdge
		st.kept[m.KeepID] = true
		for _, id := range validDropIDs {
			st.dropped[id] = true
		}
		st.remainingCount[keepPair] -= len(validDropIDs)
		applied += len(validDropIDs)
	}

	deleteIDs := st.collectDeleteIDs(parsed.Deletes)
	if len(deleteIDs) > 0 {
		if delErr := s.DeleteEntityEdges(ctx, deleteIDs); delErr != nil {
			return applied, oops.In(errDomain).Wrapf(delErr, "failed to delete bogus entity edges")
		}
		applied += len(deleteIDs)
	}

	return applied, nil
}
