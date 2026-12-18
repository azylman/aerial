package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	maxDailyCuratedIdeas = 3
	curatedIdeaTTL       = 14 * 24 * time.Hour
	ideasRecentTurnLimit = 30
	ideasRecentFactLimit = 25
	ideasEntityLimit     = 25
)

type curatedIdeaCandidate struct {
	Title            string  `json:"title"`
	Summary          string  `json:"summary"`
	Rationale        string  `json:"rationale"`
	FeasibilityScore float64 `json:"feasibility_score"`
	FitScore         float64 `json:"fit_score"`
	NoveltyScore     float64 `json:"novelty_score"`
}

type curateIdeasResponse struct {
	Ideas []curatedIdeaCandidate `json:"ideas"`
}

// CurateDailyIdeas expires stale ideas and generates up to 3 high-signal ideas from recent context,
// facts, and entities, deduplicated by normalized title hash with a 14-day TTL.
// It writes strictly to Postgres and never emits proactive Discord messages.
func CurateDailyIdeas(ctx context.Context, s store.Store, llmFunc LLMClientFunc, agent string, now time.Time) (int, error) {
	if s == nil || llmFunc == nil {
		return 0, oops.In(errDomain).New("store and llmFunc cannot be nil")
	}
	targetAgent := config.NormalizeStack(agent)
	if now.IsZero() {
		now = time.Now().UTC()
	}

	if _, err := s.ExpireStaleCuratedIdeas(ctx, now); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to expire stale curated ideas")
	}

	turns, err := s.ListRecentAdminTurns(ctx, targetAgent, now.Add(-alignmentLookbackWindow), ideasRecentTurnLimit)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list recent turns for ideas")
	}
	factsRes, err := s.GetFactsPaginated(ctx, store.FactsFilter{Limit: ideasRecentFactLimit})
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list facts for ideas")
	}
	entities, err := s.ListEntitiesForConsolidation(ctx)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list entities for ideas")
	}
	if len(entities) > ideasEntityLimit {
		entities = entities[:ideasEntityLimit]
	}

	var facts []store.Fact
	if factsRes != nil {
		facts = factsRes.Facts
	}
	if len(turns) == 0 && len(facts) == 0 && len(entities) == 0 {
		return 0, nil
	}

	prompt, sig := buildCurateIdeasPrompt(targetAgent, turns, facts, entities)
	llmKey := dreamLLMKey("coven:ideas:"+targetAgent+":"+hash16(sig), dreamKeyAttemptFrom(ctx))
	rawResp, err := llmFunc(withLLMKey(ctx, llmKey), prompt)
	if err != nil {
		if errors.Is(err, eriwire.ErrRateLimited) {
			return 0, err
		}
		return 0, oops.In(errDomain).Wrapf(err, "curate ideas llm call failed")
	}

	parsed, err := parseCurateIdeasResponse(rawResp)
	if err != nil {
		log.Printf("[coven-ideas] warning: invalid ideas response: %v", err)
		return 0, nil
	}

	return persistCuratedIdeas(ctx, s, targetAgent, now, parsed.Ideas), nil
}

func persistCuratedIdeas(ctx context.Context, s store.Store, targetAgent string, now time.Time, candidates []curatedIdeaCandidate) int {
	stored := 0
	expiresAt := now.Add(curatedIdeaTTL)
	for _, cand := range candidates {
		if stored >= maxDailyCuratedIdeas {
			break
		}
		title := strings.TrimSpace(cand.Title)
		summary := strings.TrimSpace(cand.Summary)
		if title == "" || summary == "" {
			continue
		}
		idea := store.CuratedIdea{
			Agent:            targetAgent,
			Title:            title,
			Summary:          summary,
			Rationale:        strings.TrimSpace(cand.Rationale),
			FeasibilityScore: clampUnitScore(cand.FeasibilityScore),
			FitScore:         clampUnitScore(cand.FitScore),
			NoveltyScore:     clampUnitScore(cand.NoveltyScore),
			DedupHash:        ideaDedupHash(title),
			ExpiresAt:        expiresAt,
		}
		if _, upsertErr := s.UpsertCuratedIdea(ctx, idea); upsertErr != nil {
			log.Printf("[coven-ideas] warning upserting curated idea %q: %v", title, upsertErr)
			continue
		}
		stored++
	}
	return stored
}

func clampUnitScore(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func ideaDedupHash(title string) string {
	normalized := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(title))), " ")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func buildCurateIdeasPrompt(agent string, turns []store.Message, facts []store.Fact, entities []store.EntityConsolidationItem) (string, string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "You are curating up to %d high-signal, actionable ideas for assistant %q's user to browse on demand via /ideas.\n", maxDailyCuratedIdeas, agent)
	sb.WriteString("Ground each idea in the recent conversations, stored facts, and entities below. Score each idea from 0.0 to 1.0 on feasibility_score, fit_score, and novelty_score.\n")
	sb.WriteString("Return ONLY a JSON object with this schema:\n")
	sb.WriteString(`{"ideas":[{"title":"...","summary":"...","rationale":"...","feasibility_score":0.8,"fit_score":0.9,"novelty_score":0.7}]}` + "\n\n")

	var sigParts []string
	if len(turns) > 0 {
		sb.WriteString("Recent Turns:\n")
		for _, m := range turns {
			sigParts = append(sigParts, "m:"+strconv.FormatInt(m.RowID, 10))
			fmt.Fprintf(&sb, "- user=%q assistant=%q\n", truncateDreamText(m.Content, 200), truncateDreamText(m.ResponseText, 200))
		}
	}
	if len(facts) > 0 {
		sb.WriteString("\nStored Facts:\n")
		for _, f := range facts {
			sigParts = append(sigParts, "f:"+strconv.FormatInt(f.ID, 10))
			fmt.Fprintf(&sb, "- %s\n", truncateDreamText(f.FactText, 200))
		}
	}
	if len(entities) > 0 {
		sb.WriteString("\nEntities:\n")
		for _, e := range entities {
			sigParts = append(sigParts, "e:"+strconv.FormatInt(e.ID, 10))
			fmt.Fprintf(&sb, "- %s (%s): %s\n", e.CanonicalName, e.Kind, truncateDreamText(e.Summary, 160))
		}
	}
	return sb.String(), strings.Join(sigParts, ",")
}

func parseCurateIdeasResponse(raw string) (*curateIdeasResponse, error) {
	clean := cleanOuterCodeFences(raw)
	firstBrace := strings.Index(clean, "{")
	if firstBrace == -1 {
		return nil, oops.In(errDomain).New("no json object found in curate ideas response")
	}
	var resp curateIdeasResponse
	if err := json.NewDecoder(strings.NewReader(clean[firstBrace:])).Decode(&resp); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to decode curate ideas response")
	}
	return &resp, nil
}
