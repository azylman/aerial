package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samber/oops"
)

func isBlockedEntityAlias(alias string) bool {
	norm := strings.ToLower(strings.TrimSpace(alias))
	if utf8.RuneCountInString(norm) < minMatchTermRunes {
		return true
	}
	switch norm {
	case "link", "home", "work", "mail", "test", "code", "book", "file", "page", "chat", "time", "date", "name", "user", "help", "info", "data", "note", "plan", "list", "task", "call", "send", "read", "open", "save", "sync", "prod", "main", "root", "node", "host", "port", "path", "logs", "docs", "apps", "tool", "news", "week", "days", "ac", "npm", "go", "ok", "no", "hi":
		return true
	}
	return false
}

func (s *SQLStore) lookupEntityIDByNameOrAlias(ctx context.Context, name string) (canonicalID, aliasEntityID int64, err error) {
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT id FROM entities WHERE LOWER(canonical_name) = LOWER($1) LIMIT 1`,
		name,
	).Scan(&canonicalID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, oops.In(errDomain).With("canonical_name", name).Wrapf(err, "failed to look up entity by canonical name")
	}
	if canonicalID != 0 {
		return canonicalID, 0, nil
	}
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT entity_id FROM entity_aliases WHERE LOWER(alias) = LOWER($1) LIMIT 1`,
		name,
	).Scan(&aliasEntityID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, oops.In(errDomain).With("canonical_name", name).Wrapf(err, "failed to look up entity alias")
	}
	return 0, aliasEntityID, nil
}

func (s *SQLStore) upsertEntityAliases(ctx context.Context, nameToID map[string]int64, id int64, aliases []string, untrusted bool) error {
	for _, alias := range aliases {
		trimmedAlias := strings.TrimSpace(alias)
		aliasKey := strings.ToLower(trimmedAlias)
		if isBlockedEntityAlias(trimmedAlias) {
			// Never persist new blocked alias rows, and never shadow an existing persisted
			// canonical entity or legacy entity_aliases owner; only map in-batch to id when
			// unowned so same-batch facts do not spawn a generic canonical entity.
			if aliasKey == "" {
				continue
			}
			if _, exists := nameToID[aliasKey]; !exists {
				canonicalID, aliasEntityID, lookupErr := s.lookupEntityIDByNameOrAlias(ctx, trimmedAlias)
				if lookupErr != nil {
					return lookupErr
				}
				switch {
				case canonicalID != 0:
					nameToID[aliasKey] = canonicalID
				case aliasEntityID != 0:
					nameToID[aliasKey] = aliasEntityID
				default:
					nameToID[aliasKey] = id
				}
			}
			continue
		}
		aliasQuery := `INSERT INTO entity_aliases (entity_id, alias)
			VALUES ($1, $2)
			ON CONFLICT (LOWER(alias)) DO UPDATE SET entity_id = EXCLUDED.entity_id`
		if untrusted {
			aliasQuery = `INSERT INTO entity_aliases (entity_id, alias)
			VALUES ($1, $2)
			ON CONFLICT (LOWER(alias)) DO NOTHING`
		}
		res, aliasErr := s.db.ExecContext(ctx, aliasQuery, id, trimmedAlias)
		if aliasErr != nil {
			return oops.In(errDomain).With("alias", trimmedAlias).Wrapf(aliasErr, "failed to upsert entity alias")
		}
		if untrusted {
			if affected, affErr := res.RowsAffected(); affErr == nil && affected == 0 {
				continue
			}
		}
		nameToID[aliasKey] = id
	}
	return nil
}

func (s *SQLStore) matchEntityAliases(ctx context.Context, textLower string, hasEntity func(int64) bool, allNames map[int64]string, matchedSet map[int64]struct{}, excludeSet map[string]struct{}, matchedAliases map[string]string) error {
	excludedIDs := make(map[int64]struct{})
	err := s.queryEachRow(ctx, "entity aliases", `SELECT entity_id, alias FROM entity_aliases`, func(rows *sql.Rows) error {
		var entityID int64
		var alias string
		if err := rows.Scan(&entityID, &alias); err != nil {
			return err
		}
		canonical, known := allNames[entityID]
		if !known {
			return nil
		}
		aliasLower := strings.ToLower(strings.TrimSpace(alias))
		if containsWordBoundary(textLower, aliasLower) {
			if !strings.EqualFold(aliasLower, strings.TrimSpace(canonical)) {
				matchedAliases[aliasLower] = canonical
			}
			if !hasEntity(entityID) {
				return nil
			}
			if _, excluded := excludeSet[aliasLower]; excluded {
				excludedIDs[entityID] = struct{}{}
				return nil
			}
			matchedSet[entityID] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for id := range excludedIDs {
		delete(matchedSet, id)
	}
	return nil
}

// DeleteEntityAlias removes a specific alias from an entity.
func (s *SQLStore) DeleteEntityAlias(ctx context.Context, entityID int64, alias string) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(alias)
	if entityID <= 0 || trimmed == "" {
		return oops.In(errDomain).Errorf("entity_id must be positive and alias must be non-empty")
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.db.ExecContext(queryCtx, `DELETE FROM entity_aliases WHERE entity_id = $1 AND LOWER(alias) = LOWER($2)`, entityID, trimmed); err != nil {
		return oops.In(errDomain).With("entity_id", entityID).With("alias", trimmed).Wrapf(err, "failed to delete entity alias")
	}
	return nil
}

// ListEntityAliases returns a map of lowercase trimmed alias -> trimmed canonical entity name
// from entity_aliases joined with entities for speaker-capable kinds (person, family, doctor,
// teacher, agent). Non-speaker kinds (org, place, project, etc.) are excluded so handles or email
// addresses cannot be relabelled as non-person entities; non-speaker aliases still feed entity
// and context enrichment via MatchEntityRefs. Note: entity_aliases does not carry a provenance
// column today, so filtering untrusted-source rows would require a schema migration.
func (s *SQLStore) ListEntityAliases(ctx context.Context) (map[string]string, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const query = `SELECT LOWER(TRIM(ea.alias)), TRIM(e.canonical_name)
		FROM entity_aliases ea
		JOIN entities e ON e.id = ea.entity_id
		WHERE TRIM(ea.alias) != '' AND TRIM(e.canonical_name) != ''
		  AND LOWER(TRIM(e.kind)) IN ('person', 'family', 'doctor', 'teacher', 'agent')
		ORDER BY ea.entity_id ASC, ea.id ASC`

	aliases := make(map[string]string)
	err := s.queryEachRow(queryCtx, "entity aliases", query, func(rows *sql.Rows) error {
		var alias, canonical string
		if scanErr := rows.Scan(&alias, &canonical); scanErr != nil {
			return scanErr
		}
		aliases[alias] = canonical
		return nil
	})
	if err != nil {
		return nil, err
	}
	return aliases, nil
}
