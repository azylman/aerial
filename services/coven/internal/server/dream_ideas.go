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
	maxDailyCuratedIdeas    = 3
	curatedIdeaTTL          = 14 * 24 * time.Hour
	ideasRecentTurnLimit    = 30
	ideasRecentFactLimit    = 25
	ideasEntityLimit        = 25
	ideasActiveLimit        = 15
	minIdeaFeasibilityScore = 0.5
	minIdeaFitScore         = 0.65
	minIdeaNoveltyScore     = 0.65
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

	activeIdeas, err := s.ListActiveCuratedIdeas(ctx, targetAgent, ideasActiveLimit)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list active curated ideas")
	}

	prompt, sig := buildCurateIdeasPrompt(targetAgent, turns, facts, entities, activeIdeas)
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
		feasibility := clampUnitScore(cand.FeasibilityScore)
		fit := clampUnitScore(cand.FitScore)
		novelty := clampUnitScore(cand.NoveltyScore)
		if feasibility < minIdeaFeasibilityScore || fit < minIdeaFitScore || novelty < minIdeaNoveltyScore {
			continue
		}
		idea := store.CuratedIdea{
			Agent:            targetAgent,
			Title:            title,
			Summary:          summary,
			Rationale:        strings.TrimSpace(cand.Rationale),
			FeasibilityScore: feasibility,
			FitScore:         fit,
			NoveltyScore:     novelty,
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

func buildCurateIdeasPrompt(agent string, turns []store.Message, facts []store.Fact, entities []store.EntityConsolidationItem, activeIdeas []store.CuratedIdea) (string, string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "You are curating 0 to %d ambitious, high-leverage projects, tools, workflows, or deep syntheses that assistant %q could build or pull together for the user to browse on demand via /ideas—things that would genuinely delight or surprise the user if built.\n", maxDailyCuratedIdeas, agent)
	sb.WriteString("Quality over quota: if there is no genuinely high-ambition, high-signal opportunity today, return {\"ideas\":[]}.\n\n")
	sb.WriteString("Target Ambition Level (examples of what to aim for):\n")
	sb.WriteString("- A custom interactive dashboard, kiosk widget, or web app tailored to the user's routines or data.\n")
	sb.WriteString("- A new end-to-end automation or cross-service integration connecting separate tools or feeds.\n")
	sb.WriteString("- A deep multi-source research or comparison brief that synthesizes tradeoffs and options.\n")
	sb.WriteString("- A new reusable skill or MCP capability that unlocks a recurring workflow.\n")
	sb.WriteString("- A creative personal or household project connecting multiple facts or relationships.\n\n")
	sb.WriteString("Grounding & Strict Bans:\n")
	sb.WriteString("- Ground every idea in specific evidence from the recent turns, stored facts, or entities below.\n")
	sb.WriteString("- Ban one-off status checks, portal lookups, or \"check X status\" chores (assume scheduled watches and heartbeats already monitor routine state).\n")
	sb.WriteString("- Ban simple reminders, calendar pings, or single-command tasks the user could ask for in one sentence.\n")
	sb.WriteString("- Ban obvious immediate next steps already actively being worked on in the recent turns.\n")
	sb.WriteString("- Ban generic productivity advice, vague self-help, tasks already completed or cancelled, and light paraphrases of Already Active Ideas.\n\n")
	sb.WriteString("Field Expectations:\n")
	sb.WriteString("- title: short, scannable, action-oriented (<= 8 words).\n")
	sb.WriteString("- summary: 1-2 sentences describing what the assistant will build or do and deliver.\n")
	sb.WriteString("- rationale: 1 sentence citing the concrete context signal that motivated it.\n\n")
	sb.WriteString("Scoring Rubrics (0.0 to 1.0):\n")
	sb.WriteString("- feasibility_score: 1.0 = executable end-to-end with available tools/context; 0.5 = needs one quick user input; <= 0.3 = speculative or blocked.\n")
	sb.WriteString("- fit_score: 1.0 = directly addresses an active pain point, recurring routine, or current interest; 0.5 = plausible nice-to-have; <= 0.3 = generic.\n")
	sb.WriteString("- novelty_score: 1.0 = bold, non-obvious synthesis or build connecting multiple signals that the user hasn't asked for; 0.5 = solid incremental feature; <= 0.3 = routine status check, reminder, or obvious next step.\n\n")
	sb.WriteString("Return ONLY a JSON object with this schema:\n")
	sb.WriteString(`{"ideas":[{"title":"...","summary":"...","rationale":"...","feasibility_score":0.8,"fit_score":0.9,"novelty_score":0.7}]}` + "\n\n")

	var sigParts []string
	if len(activeIdeas) > 0 {
		sb.WriteString("Already Active Ideas (do not repeat or lightly paraphrase):\n")
		for _, idea := range activeIdeas {
			sigParts = append(sigParts, "i:"+strconv.FormatInt(idea.ID, 10))
			fmt.Fprintf(&sb, "- %s: %s\n", idea.Title, truncateDreamText(idea.Summary, 160))
		}
		sb.WriteString("\n")
	}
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
