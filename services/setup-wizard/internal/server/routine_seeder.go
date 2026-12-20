package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
)

const (
	seededBuiltinRoutinesKey    = "SEEDED_BUILTIN_ROUTINES"
	routineSeederInitialBackoff = 3 * time.Second
	routineSeederMaxBackoff     = 30 * time.Second
	routineSeederMaxAttempts    = 20
)

// ReconcileBuiltinRoutines seeds net-new built-in silent proactive routines in Haro
// for an already-bootstrapped cluster and persists seeded keys in Kubernetes wizard
// state so user deletions/opt-outs are permanently respected.
//
// It returns done == true when no further retries are needed (either all built-in
// routines are already recorded, the cluster is unbootstrapped, or seeding succeeded).
// It returns done == false with a non-nil error on transient failures so the startup
// loop can retry with backoff.
func (s *Server) ReconcileBuiltinRoutines(ctx context.Context) (bool, error) {
	if s.deps.K8s == nil || s.deps.Haro == nil {
		return true, nil
	}

	state, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "read wizard state for built-in routine seeding")
	}

	alreadySeeded := parseSeededBuiltinRoutines(ctx, state[seededBuiltinRoutinesKey])
	if allBuiltinRoutinesSeeded(alreadySeeded) {
		return true, nil
	}

	channelID := strings.TrimSpace(state[discordDefaultChannelIDKey])
	if channelID == "" {
		chID, chErr := s.deps.Haro.DefaultChannelID(ctx)
		if chErr != nil {
			return false, oops.In(errDomain).Wrapf(chErr, "resolve default discord channel from haro")
		}
		channelID = strings.TrimSpace(chID)
	}
	if channelID == "" {
		return true, nil
	}

	tz, err := s.resolveConfigTimezone(ctx)
	if err != nil {
		return false, err
	}
	newlySeeded, err := s.deps.Haro.SeedNewProactiveRoutines(ctx, haroclient.RoutineScheduleOptions{
		ChannelID: channelID,
		Timezone:  tz,
	}, alreadySeeded)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "seed built-in proactive routines")
	}

	for _, key := range newlySeeded {
		if trimmed := strings.TrimSpace(key); trimmed != "" {
			alreadySeeded[trimmed] = true
		}
	}
	merged := make([]string, 0, len(alreadySeeded))
	for key := range alreadySeeded {
		merged = append(merged, key)
	}
	slices.Sort(merged)

	encoded, err := json.Marshal(merged)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "marshal seeded built-in routines")
	}
	if err := s.deps.K8s.ApplyWizardState(ctx, map[string][]byte{
		seededBuiltinRoutinesKey: encoded,
	}); err != nil {
		return false, oops.In(errDomain).Wrapf(err, "persist seeded built-in routines")
	}

	slog.InfoContext(ctx, "reconciled built-in proactive routines",
		"seeded_count", len(newlySeeded),
		"seeded_keys", newlySeeded,
		"total_seeded", len(merged),
	)
	return true, nil
}

// StartRoutineAutoSeeder launches a bounded background goroutine that reconciles
// net-new built-in proactive routines on startup, retrying transient Haro/K8s
// startup races with exponential backoff.
func (s *Server) StartRoutineAutoSeeder(ctx context.Context) {
	go s.runRoutineAutoSeeder(ctx, routineSeederInitialBackoff, routineSeederMaxBackoff, routineSeederMaxAttempts)
}

func (s *Server) runRoutineAutoSeeder(ctx context.Context, initialBackoff, maxBackoff time.Duration, maxAttempts int) {
	backoff := initialBackoff
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		done, err := s.ReconcileBuiltinRoutines(ctx)
		if done && err == nil {
			return
		}
		lastErr = err
		if attempt == maxAttempts {
			break
		}
		slog.WarnContext(ctx, "built-in proactive routine auto-seed attempt failed; retrying",
			"attempt", attempt,
			"max_attempts", maxAttempts,
			"backoff", backoff,
			"error", err,
		)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
	slog.WarnContext(ctx, "built-in proactive routine auto-seed exhausted retries",
		"max_attempts", maxAttempts,
		"error", lastErr,
	)
}

func parseSeededBuiltinRoutines(ctx context.Context, raw string) map[string]bool {
	out := make(map[string]bool)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out
	}
	var keys []string
	if err := json.Unmarshal([]byte(trimmed), &keys); err != nil {
		slog.WarnContext(ctx, "corrupt SEEDED_BUILTIN_ROUTINES wizard state; treating as empty", "error", err)
		return out
	}
	for _, key := range keys {
		if k := strings.TrimSpace(key); k != "" {
			out[k] = true
		}
	}
	return out
}

func allBuiltinRoutinesSeeded(alreadySeeded map[string]bool) bool {
	for _, key := range haroclient.BuiltinProactiveRoutineKeys() {
		if !alreadySeeded[key] {
			return false
		}
	}
	return true
}

func (s *Server) resolveConfigTimezone(ctx context.Context) (string, error) {
	if s.ghApp == nil {
		return "", nil
	}
	prParams := s.resolvePRParams(ctx, configPRParams{})
	if !prParams.isConfigured() {
		return "", nil
	}
	raw, exists, err := s.ghApp.ReadFile(ctx, githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
	}, configYAMLPath)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read %s for routine seeding timezone", configYAMLPath)
	}
	if !exists || strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return parseConfigTimezone(raw), nil
}

func parseConfigTimezone(raw string) string {
	var doc struct {
		Timezone string `yaml:"timezone"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Timezone)
}
