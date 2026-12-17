package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/haro/internal/model"
)

// UpsertPreferenceResult reports the persisted preference and whether it was
// created, updated, or skipped (e.g. dream_inferred blocked by user_explicit).
type UpsertPreferenceResult struct {
	Preference model.ProactivePreference `json:"preference"`
	Status     string                    `json:"status"`
}

func scanProactivePreference(r rowScanner) (model.ProactivePreference, error) {
	var p model.ProactivePreference
	err := r.Scan(&p.ID, &p.Agent, &p.Scope, &p.RuleText, &p.Source, &p.Active, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return p, err
	}
	p.Agent = model.NormalizeAgent(p.Agent)
	return p, nil
}

// ListProactivePreferences lists active proactive preferences for an agent,
// optionally filtered to a set of scopes.
func ListProactivePreferences(ctx context.Context, database *sql.DB, agent string, scopes ...string) ([]model.ProactivePreference, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}

	normAgent := model.NormalizeAgent(agent)
	var cleanScopes []string
	seen := make(map[string]struct{}, len(scopes))
	for _, s := range scopes {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed] = struct{}{}
				cleanScopes = append(cleanScopes, trimmed)
			}
		}
	}

	query := `SELECT id, agent, scope, rule_text, source, active, created_at, updated_at FROM proactive_preferences WHERE agent = $1 AND active = TRUE`
	args := []any{normAgent}
	if len(cleanScopes) > 0 {
		placeholders := make([]string, len(cleanScopes))
		for i, s := range cleanScopes {
			args = append(args, s)
			placeholders[i] = fmt.Sprintf("$%d", len(args))
		}
		query += fmt.Sprintf(" AND scope IN (%s)", strings.Join(placeholders, ", "))
	}
	query += " ORDER BY id ASC"

	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "query proactive preferences")
	}
	defer rows.Close()

	prefs := make([]model.ProactivePreference, 0)
	for rows.Next() {
		p, scanErr := scanProactivePreference(rows)
		if scanErr != nil {
			return nil, oops.In(errDomain).Wrapf(scanErr, "scan proactive preference")
		}
		prefs = append(prefs, p)
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "iterate proactive preferences")
	}
	return prefs, nil
}

// UpsertProactivePreference inserts or updates a proactive preference.
// Guardrail: a dream_inferred upsert NEVER overwrites or deactivates an
// existing user_explicit preference with matching scope and rule_text (or ID),
// returning Status="skipped" with the preserved row instead.
func UpsertProactivePreference(ctx context.Context, database *sql.DB, pref model.ProactivePreference) (UpsertPreferenceResult, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return UpsertPreferenceResult{}, err
	}

	pref.Agent = model.NormalizeAgent(pref.Agent)
	pref.Scope = model.NormalizePreferenceScope(pref.Scope)
	pref.RuleText = strings.TrimSpace(pref.RuleText)
	if pref.RuleText == "" {
		return UpsertPreferenceResult{}, oops.In(errDomain).Errorf("rule_text cannot be empty")
	}
	normSource, err := model.NormalizePreferenceSource(pref.Source)
	if err != nil {
		return UpsertPreferenceResult{}, err
	}
	pref.Source = normSource

	var existing model.ProactivePreference
	var found bool
	if pref.ID > 0 {
		const byID = `SELECT id, agent, scope, rule_text, source, active, created_at, updated_at FROM proactive_preferences WHERE id = $1 AND agent = $2`
		row, scanErr := scanProactivePreference(database.QueryRowContext(ctx, byID, pref.ID, pref.Agent))
		if scanErr == nil {
			existing = row
			found = true
		} else if !errors.Is(scanErr, sql.ErrNoRows) {
			return UpsertPreferenceResult{}, oops.In(errDomain).Wrapf(scanErr, "lookup proactive preference by id")
		}
	}
	if !found {
		const byScopeRule = `SELECT id, agent, scope, rule_text, source, active, created_at, updated_at FROM proactive_preferences WHERE agent = $1 AND scope = $2 AND LOWER(BTRIM(rule_text)) = LOWER($3) ORDER BY id ASC LIMIT 1`
		row, scanErr := scanProactivePreference(database.QueryRowContext(ctx, byScopeRule, pref.Agent, pref.Scope, pref.RuleText))
		if scanErr == nil {
			existing = row
			found = true
		} else if !errors.Is(scanErr, sql.ErrNoRows) {
			return UpsertPreferenceResult{}, oops.In(errDomain).Wrapf(scanErr, "lookup proactive preference by scope and rule")
		}
	}

	if found {
		if existing.Source == model.SourceUserExplicit && pref.Source == model.SourceDreamInferred {
			return UpsertPreferenceResult{Preference: existing, Status: "skipped"}, nil
		}
		const updateQuery = `UPDATE proactive_preferences SET scope = $1, rule_text = $2, source = $3, active = $4, updated_at = NOW() WHERE id = $5 AND agent = $6 RETURNING id, agent, scope, rule_text, source, active, created_at, updated_at`
		updated, scanErr := scanProactivePreference(database.QueryRowContext(ctx, updateQuery, pref.Scope, pref.RuleText, pref.Source, pref.Active, existing.ID, pref.Agent))
		if scanErr != nil {
			return UpsertPreferenceResult{}, oops.In(errDomain).Wrapf(scanErr, "update proactive preference")
		}
		return UpsertPreferenceResult{Preference: updated, Status: "updated"}, nil
	}

	const insertQuery = `INSERT INTO proactive_preferences (agent, scope, rule_text, source, active) VALUES ($1, $2, $3, $4, $5) RETURNING id, agent, scope, rule_text, source, active, created_at, updated_at`
	created, scanErr := scanProactivePreference(database.QueryRowContext(ctx, insertQuery, pref.Agent, pref.Scope, pref.RuleText, pref.Source, pref.Active))
	if scanErr != nil {
		return UpsertPreferenceResult{}, oops.In(errDomain).Wrapf(scanErr, "insert proactive preference")
	}
	return UpsertPreferenceResult{Preference: created, Status: "created"}, nil
}

// DeleteProactivePreference deletes a proactive preference by id and agent.
func DeleteProactivePreference(ctx context.Context, database *sql.DB, agent string, id int64) (bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return false, err
	}
	if id <= 0 {
		return false, oops.In(errDomain).Errorf("preference id must be positive")
	}
	normAgent := model.NormalizeAgent(agent)
	res, err := database.ExecContext(ctx, `DELETE FROM proactive_preferences WHERE id = $1 AND agent = $2`, id, normAgent)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "delete proactive preference")
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "delete proactive preference rows affected")
	}
	return rows > 0, nil
}
