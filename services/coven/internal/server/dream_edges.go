package server

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/coven/internal/store"
)

// DefaultEdgeConsolidationMinSim is the minimum pairwise cosine similarity required
// for all edges in a complete-linkage cluster to be consolidated into a single edge.
const DefaultEdgeConsolidationMinSim = 0.80

type edgePairKey struct {
	sourceID int64
	targetID int64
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
			candEmb := embeddings[normalizeEdgeRelation(edges[j].Relation)]
			if len(candEmb) == 0 {
				continue
			}
			fits := true
			for _, member := range cluster {
				memberEmb := embeddings[normalizeEdgeRelation(member.Relation)]
				if len(memberEmb) == 0 || CosineSimilarity(memberEmb, candEmb) < minSim {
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

// ConsolidateEntityEdges deterministically merges redundant synonymous entity_edges rows
// sharing the exact same directed (source_entity_id, target_entity_id) pair using complete-linkage
// cosine similarity clustering over bge-small-en-v1.5 embeddings of humanized relation labels.
func ConsolidateEntityEdges(ctx context.Context, s store.Store, client store.OllamaClient) (int, error) {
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

	relFreq := make(map[string]int, len(snap.Edges))
	byPair := make(map[edgePairKey][]store.EntityEdge)
	for _, e := range snap.Edges {
		norm := normalizeEdgeRelation(e.Relation)
		if norm == "" {
			continue
		}
		relFreq[norm]++
		key := edgePairKey{sourceID: e.SourceEntityID, targetID: e.TargetEntityID}
		byPair[key] = append(byPair[key], e)
	}

	pairKeys := make([]edgePairKey, 0, len(byPair))
	uniqueRels := make(map[string]struct{})
	for k, edges := range byPair {
		if len(edges) < 2 {
			continue
		}
		pairKeys = append(pairKeys, k)
		for _, e := range edges {
			uniqueRels[normalizeEdgeRelation(e.Relation)] = struct{}{}
		}
	}
	if len(pairKeys) == 0 {
		return 0, nil
	}

	slices.SortFunc(pairKeys, func(a, b edgePairKey) int {
		if c := cmp.Compare(a.sourceID, b.sourceID); c != 0 {
			return c
		}
		return cmp.Compare(a.targetID, b.targetID)
	})

	sortedRels := make([]string, 0, len(uniqueRels))
	for rel := range uniqueRels {
		sortedRels = append(sortedRels, rel)
	}
	slices.Sort(sortedRels)

	embeddings := make(map[string][]float32, len(sortedRels))
	for _, rel := range sortedRels {
		emb, embErr := client.GenerateEmbedding(ctx, humanizeEdgeRelation(rel), false, 2)
		if embErr != nil {
			return 0, oops.In(errDomain).With("relation", rel).Wrapf(embErr, "failed to embed edge relation")
		}
		embeddings[rel] = emb
	}

	totalDropped := 0
	for _, key := range pairKeys {
		edges := byPair[key]
		sortEdgesForSurvivor(edges, relFreq)
		clusters := clusterEdgesCompleteLinkage(edges, embeddings, DefaultEdgeConsolidationMinSim)
		for _, cluster := range clusters {
			survivor := cluster[0]
			dropIDs := make([]int64, 0, len(cluster)-1)
			for _, dropped := range cluster[1:] {
				dropIDs = append(dropIDs, dropped.ID)
			}
			mergedNotes := mergeEdgeNotes(cluster)
			if mergeErr := s.MergeDuplicateEntityEdges(ctx, survivor.ID, dropIDs, mergedNotes); mergeErr != nil {
				return totalDropped, oops.In(errDomain).With("keep_id", survivor.ID).Wrapf(mergeErr, "failed to merge duplicate entity edges")
			}
			totalDropped += len(dropIDs)
		}
	}
	return totalDropped, nil
}
