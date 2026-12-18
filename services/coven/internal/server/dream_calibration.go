package server

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	skillCalibrationWindow   = 14 * 24 * time.Hour
	skillFrictionRetireRatio = 0.50
	skillFrictionMinCount    = 2
)

type pendingSkillRetirement struct {
	rec   store.SkillCalibrationRecord
	stats store.SkillCalibrationStats
}

func shouldRetireSkill(stats store.SkillCalibrationStats) bool {
	if stats.ActivationCount == 0 {
		return true
	}
	if stats.FrictionCount >= skillFrictionMinCount &&
		float64(stats.FrictionCount)/float64(stats.ActivationCount) >= skillFrictionRetireRatio {
		return true
	}
	return false
}

// AuditSkillCalibrations evaluates monitoring skill calibration records older than 14 days.
// Healthy skills are marked healthy; unused or high-friction skills are proposed for retirement
// via a review-gated GitOps PR.
func AuditSkillCalibrations(ctx context.Context, s store.Store, publisher SkillPublisher, customSkillsDir, agent string, now time.Time) (int, error) {
	if s == nil {
		return 0, oops.In(errDomain).New("store cannot be nil")
	}
	targetAgent := config.NormalizeStack(agent)
	if now.IsZero() {
		now = time.Now().UTC()
	}

	pending, err := s.ListPendingSkillCalibrations(ctx, targetAgent, now.Add(-skillCalibrationWindow))
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to list pending skill calibrations")
	}
	if len(pending) == 0 {
		return 0, nil
	}

	cleanDir := strings.TrimSpace(customSkillsDir)
	if cleanDir == "" {
		cleanDir = config.DefaultCustomSkillsDir
	}
	diskSkills, scanErr := ScanCustomSkills(ctx, cleanDir, nil)
	if scanErr != nil {
		log.Printf("[coven-calibration] warning scanning custom skills from %s: %v", cleanDir, scanErr)
	}
	skillPaths := make(map[string]string, len(diskSkills))
	for _, ds := range diskSkills {
		skillPaths[ds.Name] = ds.RelPath
	}

	audited := 0
	var retirements []pendingSkillRetirement
	var retireChanges []SkillFileChange

	for _, rec := range pending {
		stats, statsErr := s.ComputeSkillCalibrationStats(ctx, targetAgent, rec.SkillName, rec.CreatedAt)
		if statsErr != nil {
			log.Printf("[coven-calibration] warning computing stats for skill %s: %v", rec.SkillName, statsErr)
			continue
		}
		if !shouldRetireSkill(stats) {
			if markErr := s.MarkSkillCalibrationAudited(ctx, targetAgent, rec.ID, "healthy", stats.ActivationCount, stats.FrictionCount, 0); markErr != nil {
				log.Printf("[coven-calibration] warning marking skill %s healthy: %v", rec.SkillName, markErr)
				continue
			}
			audited++
			continue
		}

		relPath, ok := skillPaths[rec.SkillName]
		if !ok || relPath == "" {
			log.Printf("[coven-calibration] warning skipping retirement for skill %s: no on-disk SKILL.md found", rec.SkillName)
			continue
		}
		retirements = append(retirements, pendingSkillRetirement{rec: rec, stats: stats})
		retireChanges = append(retireChanges, SkillFileChange{
			RelPath:       relPath,
			Action:        actionDelete,
			SkillName:     rec.SkillName,
			CommitSummary: fmt.Sprintf("retire low-value skill %s (activations=%d, friction=%d)", rec.SkillName, stats.ActivationCount, stats.FrictionCount),
			RequireReview: true,
		})
	}

	if len(retireChanges) == 0 || publisher == nil {
		return audited, nil
	}

	auditPRNum, pubErr := publisher.PublishSkillChanges(ctx, retireChanges)
	if pubErr != nil {
		return audited, oops.In(errDomain).Wrapf(pubErr, "failed to publish skill retirement PR")
	}
	if auditPRNum <= 0 {
		return audited, nil
	}

	for _, item := range retirements {
		if markErr := s.MarkSkillCalibrationAudited(ctx, targetAgent, item.rec.ID, "retired", item.stats.ActivationCount, item.stats.FrictionCount, auditPRNum); markErr != nil {
			log.Printf("[coven-calibration] warning marking skill %s retired: %v", item.rec.SkillName, markErr)
			continue
		}
		audited++
	}

	return audited, nil
}
