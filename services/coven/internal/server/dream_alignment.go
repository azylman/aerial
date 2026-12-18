package server

import (
	"context"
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
	alignmentLookbackWindow = 24 * time.Hour
	alignmentTurnLimit      = 50
)

type alignmentOpenRepairItem struct {
	Summary        string `json:"summary"`
	SourceThreadID string `json:"source_thread_id"`
}

type alignmentReflectionResponse struct {
	OpenRepairs      []alignmentOpenRepairItem `json:"open_repairs"`
	ResolveRepairIDs []int64                   `json:"resolve_repair_ids"`
	Synthesis        string                    `json:"synthesis"`
}

// RunAlignmentReflection reviews recent 24h turns for the agent, detects user friction or behavioral
// ruptures, opens or resolves alignment_repairs, and refreshes alignment_synthesis.
func RunAlignmentReflection(ctx context.Context, s store.Store, llmFunc LLMClientFunc, agent string, now time.Time) (int, error) {
	if s == nil || llmFunc == nil {
		return 0, oops.In(errDomain).New("store and llmFunc cannot be nil")
	}
	targetAgent := config.NormalizeStack(agent)
	if now.IsZero() {
		now = time.Now().UTC()
	}

	turns, err := s.ListRecentAdminTurns(ctx, targetAgent, now.Add(-alignmentLookbackWindow), alignmentTurnLimit)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list recent admin turns")
	}
	openRepairs, err := s.ListOpenAlignmentRepairs(ctx, targetAgent)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list open alignment repairs")
	}
	if len(turns) == 0 && len(openRepairs) == 0 {
		return 0, nil
	}

	prompt, sig := buildAlignmentReflectionPrompt(targetAgent, turns, openRepairs)
	llmKey := dreamLLMKey("coven:alignment:"+targetAgent+":"+hash16(sig), dreamKeyAttemptFrom(ctx))
	rawResp, err := llmFunc(withLLMKey(ctx, llmKey), prompt)
	if err != nil {
		if errors.Is(err, eriwire.ErrRateLimited) {
			return 0, err
		}
		return 0, oops.In(errDomain).Wrapf(err, "alignment reflection llm call failed")
	}

	parsed, err := parseAlignmentReflectionResponse(rawResp)
	if err != nil {
		log.Printf("[coven-alignment] warning: invalid reflection response: %v", err)
		return 0, nil
	}

	updates := 0
	for _, item := range parsed.OpenRepairs {
		summary := strings.TrimSpace(item.Summary)
		if summary == "" {
			continue
		}
		if _, upsertErr := s.UpsertAlignmentRepair(ctx, targetAgent, summary, item.SourceThreadID); upsertErr != nil {
			log.Printf("[coven-alignment] warning upserting repair: %v", upsertErr)
			continue
		}
		updates++
	}

	for _, id := range parsed.ResolveRepairIDs {
		if id <= 0 {
			continue
		}
		if resErr := s.ResolveAlignmentRepair(ctx, targetAgent, id); resErr != nil {
			if !errors.Is(resErr, store.ErrAlignmentRepairNotFound) {
				log.Printf("[coven-alignment] warning resolving repair %d: %v", id, resErr)
			}
			continue
		}
		updates++
	}

	if synErr := s.UpsertAlignmentSynthesis(ctx, targetAgent, parsed.Synthesis); synErr != nil {
		return updates, oops.In(errDomain).Wrapf(synErr, "failed to upsert alignment synthesis")
	}
	updates++

	return updates, nil
}

func buildAlignmentReflectionPrompt(agent string, turns []store.Message, openRepairs []store.AlignmentRepair) (string, string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "You are performing a nightly behavioral alignment reflection for assistant %q.\n", agent)
	sb.WriteString("Review the last 24 hours of completed turns and currently open alignment repairs.\n")
	sb.WriteString("Detect concrete user corrections, frustrations, or behavioral ruptures to open as repairs; resolve existing repairs that are clearly no longer recurring; and synthesize concise active behavioral guidance (or empty string if none).\n")
	sb.WriteString("Return ONLY a JSON object with this schema:\n")
	sb.WriteString(`{"open_repairs":[{"summary":"...","source_thread_id":"..."}],"resolve_repair_ids":[1],"synthesis":"..."}` + "\n\n")

	sigParts := make([]string, 0, len(openRepairs)+len(turns))
	sb.WriteString("Open Alignment Repairs:\n")
	for _, r := range openRepairs {
		sigParts = append(sigParts, "r:"+strconv.FormatInt(r.ID, 10))
		fmt.Fprintf(&sb, "- id=%d thread=%q summary=%q\n", r.ID, r.SourceThreadID, r.Summary)
	}
	sb.WriteString("\nRecent Turns (24h):\n")
	for _, m := range turns {
		sigParts = append(sigParts, "m:"+strconv.FormatInt(m.RowID, 10))
		fmt.Fprintf(&sb, "- thread=%q user=%q assistant=%q\n",
			m.ThreadID, truncateDreamText(m.Content, 300), truncateDreamText(m.ResponseText, 300))
	}
	return sb.String(), strings.Join(sigParts, ",")
}

func parseAlignmentReflectionResponse(raw string) (*alignmentReflectionResponse, error) {
	clean := cleanOuterCodeFences(raw)
	firstBrace := strings.Index(clean, "{")
	if firstBrace == -1 {
		return nil, oops.In(errDomain).New("no json object found in alignment reflection response")
	}
	var resp alignmentReflectionResponse
	if err := json.NewDecoder(strings.NewReader(clean[firstBrace:])).Decode(&resp); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to decode alignment reflection response")
	}
	return &resp, nil
}
