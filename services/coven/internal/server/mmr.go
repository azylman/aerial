package server

import (
	"math"

	"github.com/azylman/aerial/services/coven/internal/store"
)

// CosineSimilarity calculates the cosine similarity between two float vectors.
func CosineSimilarity(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0.0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		normA += float64(a[i]) * float64(a[i])
		normB += float64(b[i]) * float64(b[i])
	}
	if normA == 0 || normB == 0 {
		return 0.0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

func normalizeScores(scores []float64) []float64 {
	minScore := scores[0]
	maxScore := scores[0]
	for _, s := range scores[1:] {
		if s < minScore {
			minScore = s
		}
		if s > maxScore {
			maxScore = s
		}
	}

	normScores := make([]float64, len(scores))
	scoreRange := maxScore - minScore
	for i, s := range scores {
		if scoreRange > 1e-9 {
			normScores[i] = (s - minScore) / scoreRange
		} else {
			normScores[i] = 1.0
		}
	}
	return normScores
}

func maxSimilarityToSelected(emb []float32, selectedEmbeddings [][]float32) float64 {
	if len(emb) == 0 {
		return 0.0
	}
	maxSim := 0.0
	for _, sEmb := range selectedEmbeddings {
		if len(sEmb) > 0 {
			sim := CosineSimilarity(emb, sEmb)
			if sim > maxSim {
				maxSim = sim
			}
		}
	}
	return maxSim
}

func mmrSelectIndices(scores []float64, embeddings [][]float32, lambda float64, limit int) []int {
	if len(scores) == 0 || limit <= 0 {
		return nil
	}
	if limit > len(scores) {
		limit = len(scores)
	}
	if lambda <= 0.0 || lambda > 1.0 {
		lambda = 0.70
	}

	normScores := normalizeScores(scores)
	selected := make([]int, 0, limit)
	selectedEmbeddings := make([][]float32, 0, limit)
	selectedIndices := make(map[int]bool, limit)

	for len(selected) < limit {
		bestIdx := -1
		bestMMR := -math.MaxFloat64

		for i := range scores {
			if selectedIndices[i] {
				continue
			}

			maxSim := maxSimilarityToSelected(embeddings[i], selectedEmbeddings)
			mmrScore := lambda*normScores[i] - (1.0-lambda)*maxSim
			if mmrScore > bestMMR {
				bestMMR = mmrScore
				bestIdx = i
			}
		}

		if bestIdx == -1 {
			break
		}

		selectedIndices[bestIdx] = true
		selected = append(selected, bestIdx)
		selectedEmbeddings = append(selectedEmbeddings, embeddings[bestIdx])
	}

	return selected
}

// MMRSelect performs Maximal Marginal Relevance diversity re-ranking on candidate facts.
// Iteratively picks candidate c maximizing:
//
//	lambda * normScore(c) - (1-lambda) * max_{s in S} cosineSim(c.Embedding, s.Embedding)
func MMRSelect(candidates []store.ScoredFactWithEmbedding, lambda float64, limit int) []store.ScoredFact {
	if len(candidates) == 0 || limit <= 0 {
		return nil
	}
	scores := make([]float64, len(candidates))
	embeddings := make([][]float32, len(candidates))
	for i, c := range candidates {
		scores[i] = c.Score
		embeddings[i] = c.Embedding
	}
	indices := mmrSelectIndices(scores, embeddings, lambda, limit)
	selected := make([]store.ScoredFact, len(indices))
	for i, idx := range indices {
		selected[i] = store.ScoredFact{
			Fact:  candidates[idx].Fact,
			Score: candidates[idx].Score,
		}
	}
	return selected
}

// MMRSelectEntityFacts performs Maximal Marginal Relevance diversity re-ranking on candidate
// entity facts, gracefully falling back to score order when embeddings are nil or empty.
func MMRSelectEntityFacts(candidates []store.ScoredEntityFactWithEmbedding, lambda float64, limit int) []store.ScoredEntityFactWithEmbedding {
	if len(candidates) == 0 || limit <= 0 {
		return nil
	}
	scores := make([]float64, len(candidates))
	embeddings := make([][]float32, len(candidates))
	for i, c := range candidates {
		scores[i] = c.Score
		embeddings[i] = c.Embedding
	}
	indices := mmrSelectIndices(scores, embeddings, lambda, limit)
	selected := make([]store.ScoredEntityFactWithEmbedding, len(indices))
	for i, idx := range indices {
		selected[i] = candidates[idx]
	}
	return selected
}
