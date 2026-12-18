package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samber/oops"
)

const (
	maxProvenanceDepth      = 10
	maxFactsPerEntityMatch  = 5
	minMatchTermRunes       = 2
	defaultEntityQueryLimit = 10
	maxEntityQueryLimit     = 50
)

// Entity represents a node in the relational entity graph.
type Entity struct {
	ID            int64     `json:"id"`
	CanonicalName string    `json:"canonical_name"`
	Kind          string    `json:"kind"`
	Summary       string    `json:"summary"`
	SourceAgent   string    `json:"source_agent,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// EntityAlias represents an alternative name for an entity.
type EntityAlias struct {
	ID        int64     `json:"id"`
	EntityID  int64     `json:"entity_id"`
	Alias     string    `json:"alias"`
	CreatedAt time.Time `json:"created_at"`
}

// EntityEdge represents a directed relationship between two entities.
type EntityEdge struct {
	ID             int64     `json:"id"`
	SourceEntityID int64     `json:"source_entity_id"`
	TargetEntityID int64     `json:"target_entity_id"`
	SourceName     string    `json:"source_name,omitempty"`
	TargetName     string    `json:"target_name,omitempty"`
	Relation       string    `json:"relation"`
	Notes          string    `json:"notes,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// EntityFact represents a fact linked to an entity.
type EntityFact struct {
	ID             int64     `json:"id"`
	EntityID       int64     `json:"entity_id"`
	EntityName     string    `json:"entity_name,omitempty"`
	FactID         *int64    `json:"fact_id,omitempty"`
	FactText       string    `json:"fact_text"`
	SourceThreadID string    `json:"source_thread_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// MatchedEntity is an entity matched in inbound text along with its edges and recent facts.
type MatchedEntity struct {
	ID            int64        `json:"id"`
	CanonicalName string       `json:"canonical_name"`
	Kind          string       `json:"kind"`
	Summary       string       `json:"summary"`
	Edges         []EntityEdge `json:"edges"`
	Facts         []EntityFact `json:"facts"`
}

// EntityGraphNode represents a node in the full relational entity graph snapshot.
type EntityGraphNode struct {
	ID            int64        `json:"id"`
	CanonicalName string       `json:"canonical_name"`
	Kind          string       `json:"kind"`
	Summary       string       `json:"summary"`
	SourceAgent   string       `json:"source_agent,omitempty"`
	Aliases       []string     `json:"aliases"`
	Facts         []EntityFact `json:"facts"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

// EntityGraphSnapshot represents the full relational entity graph for visualization.
type EntityGraphSnapshot struct {
	Entities []EntityGraphNode `json:"entities"`
	Edges    []EntityEdge      `json:"edges"`
	Status   string            `json:"status,omitempty"`
}

// EntityQueryFilter defines optional filters for querying the relational entity graph.
type EntityQueryFilter struct {
	Query string
	Kind  string
	Limit int
}

// FactProvenance captures a fact, its supersession chain, and linked entity_facts.
type FactProvenance struct {
	Fact              Fact         `json:"fact"`
	SupersessionChain []Fact       `json:"supersession_chain"`
	LinkedEntities    []EntityFact `json:"linked_entities"`
}

// EntityUpsertInput describes an entity node and optional aliases to upsert.
type EntityUpsertInput struct {
	CanonicalName string   `json:"canonical_name"`
	Kind          string   `json:"kind,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	SourceAgent   string   `json:"source_agent,omitempty"`
	Aliases       []string `json:"aliases,omitempty"`
}

// EntityEdgeUpsertInput describes a directed edge between two named entities.
type EntityEdgeUpsertInput struct {
	SourceName string `json:"source_name"`
	TargetName string `json:"target_name"`
	Relation   string `json:"relation"`
	Notes      string `json:"notes,omitempty"`
}

// EntityFactUpsertInput describes a fact linked to a named entity.
type EntityFactUpsertInput struct {
	EntityName     string `json:"entity_name"`
	FactID         *int64 `json:"fact_id,omitempty"`
	FactText       string `json:"fact_text"`
	SourceThreadID string `json:"source_thread_id,omitempty"`
}

// EntityGraphUpdate encapsulates an entity graph upsert batch.
type EntityGraphUpdate struct {
	Entities []EntityUpsertInput     `json:"entities,omitempty"`
	Edges    []EntityEdgeUpsertInput `json:"edges,omitempty"`
	Facts    []EntityFactUpsertInput `json:"facts,omitempty"`
}

func (s *SQLStore) getFactByID(ctx context.Context, id int64) (*Fact, error) {
	query := `SELECT id, fact_text, created_at,
		COALESCE(last_reinforced_at, created_at),
		COALESCE(reinforce_count, 1),
		source_agent, source_thread_id, superseded_from_id
		FROM facts WHERE id = $1`
	var f Fact
	var createdAt, lastReinforced FactTime
	var supersededFrom sql.NullInt64
	err := s.db.QueryRowContext(ctx, query, id).Scan(
		&f.ID, &f.FactText, &createdAt, &lastReinforced,
		&f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrFactNotFound
	}
	if err != nil {
		return nil, oops.In(errDomain).With("fact_id", id).Wrapf(err, "failed to load fact")
	}
	f.CreatedAt = createdAt.Time
	f.LastReinforcedAt = lastReinforced.Time
	if supersededFrom.Valid {
		v := supersededFrom.Int64
		f.SupersededFromID = &v
	}
	return &f, nil
}

// GetFactProvenance returns a fact along with its supersession chain (up to depth 10 with cycle guard)
// and any linked entity_facts rows.
func (s *SQLStore) GetFactProvenance(ctx context.Context, factID int64) (*FactProvenance, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if factID <= 0 {
		return nil, oops.In(errDomain).Errorf("fact_id must be positive")
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	root, err := s.getFactByID(queryCtx, factID)
	if err != nil {
		return nil, err
	}

	chain := make([]Fact, 0)
	visited := map[int64]struct{}{root.ID: {}}
	nextID := root.SupersededFromID
	for depth := 0; nextID != nil && depth < maxProvenanceDepth; depth++ {
		if _, seen := visited[*nextID]; seen {
			break
		}
		visited[*nextID] = struct{}{}
		prev, loadErr := s.getFactByID(queryCtx, *nextID)
		if errors.Is(loadErr, ErrFactNotFound) {
			break
		}
		if loadErr != nil {
			return nil, loadErr
		}
		chain = append(chain, *prev)
		nextID = prev.SupersededFromID
	}

	linked, err := s.getEntityFactsByFactID(queryCtx, root.ID)
	if err != nil {
		return nil, err
	}

	return &FactProvenance{
		Fact:              *root,
		SupersessionChain: chain,
		LinkedEntities:    linked,
	}, nil
}

func (s *SQLStore) queryEachRow(ctx context.Context, op, query string, scanFn func(*sql.Rows) error, args ...any) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to query %s", op)
	}
	defer rows.Close()
	for rows.Next() {
		if scanErr := scanFn(rows); scanErr != nil {
			return oops.In(errDomain).Wrapf(scanErr, "failed to scan %s", op)
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return oops.In(errDomain).Wrapf(rowsErr, "failed to read %s rows", op)
	}
	return nil
}

func (s *SQLStore) getEntityFactsByFactID(ctx context.Context, factID int64) ([]EntityFact, error) {
	query := `SELECT ef.id, ef.entity_id, e.canonical_name, ef.fact_id, ef.fact_text, ef.source_thread_id, ef.created_at, ef.updated_at
		FROM entity_facts ef
		JOIN entities e ON e.id = ef.entity_id
		WHERE ef.fact_id = $1
		ORDER BY ef.updated_at DESC, ef.id DESC`
	linked := make([]EntityFact, 0)
	err := s.queryEachRow(ctx, "linked entity facts", query, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		if err := rows.Scan(&ef.ID, &ef.EntityID, &ef.EntityName, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		linked = append(linked, ef)
		return nil
	}, factID)
	if err != nil {
		return nil, err
	}
	return linked, nil
}

func (s *SQLStore) upsertEntity(ctx context.Context, name, kind, summary, sourceAgent string) (int64, error) {
	name = strings.TrimSpace(name)
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "person"
	}
	summary = strings.TrimSpace(summary)
	agent := strings.TrimSpace(sourceAgent)
	if agent == "" {
		agent = s.effectiveStack()
	}
	query := `INSERT INTO entities (canonical_name, kind, summary, source_agent)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (LOWER(canonical_name)) DO UPDATE SET
			kind = COALESCE(NULLIF(EXCLUDED.kind, ''), entities.kind),
			summary = COALESCE(NULLIF(EXCLUDED.summary, ''), entities.summary),
			source_agent = COALESCE(NULLIF(EXCLUDED.source_agent, ''), entities.source_agent),
			updated_at = NOW()
		RETURNING id`
	var id int64
	if err := s.db.QueryRowContext(ctx, query, name, kind, summary, agent).Scan(&id); err != nil {
		return 0, oops.In(errDomain).With("canonical_name", name).Wrapf(err, "failed to upsert entity")
	}
	return id, nil
}

func (s *SQLStore) resolveEntityID(ctx context.Context, nameToID map[string]int64, name string) (int64, error) {
	trimmed := strings.TrimSpace(name)
	key := strings.ToLower(trimmed)
	if id, ok := nameToID[key]; ok {
		return id, nil
	}
	id, err := s.upsertEntity(ctx, trimmed, "person", "", "")
	if err != nil {
		return 0, err
	}
	nameToID[key] = id
	return id, nil
}

// UpsertEntityGraph atomically upserts entities, aliases, edges, and entity facts.
func (s *SQLStore) UpsertEntityGraph(ctx context.Context, update EntityGraphUpdate) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	nameToID := make(map[string]int64, len(update.Entities))
	if err := s.upsertEntityNodes(queryCtx, nameToID, update.Entities); err != nil {
		return err
	}
	if err := s.upsertEntityEdges(queryCtx, nameToID, update.Edges); err != nil {
		return err
	}
	return s.upsertEntityFacts(queryCtx, nameToID, update.Facts)
}

func (s *SQLStore) upsertEntityNodes(ctx context.Context, nameToID map[string]int64, entities []EntityUpsertInput) error {
	for _, ent := range entities {
		name := strings.TrimSpace(ent.CanonicalName)
		if name == "" {
			continue
		}
		id, err := s.upsertEntity(ctx, name, ent.Kind, ent.Summary, ent.SourceAgent)
		if err != nil {
			return err
		}
		nameToID[strings.ToLower(name)] = id

		for _, alias := range ent.Aliases {
			trimmedAlias := strings.TrimSpace(alias)
			if utf8.RuneCountInString(trimmedAlias) < minMatchTermRunes {
				continue
			}
			aliasQuery := `INSERT INTO entity_aliases (entity_id, alias)
				VALUES ($1, $2)
				ON CONFLICT (LOWER(alias)) DO UPDATE SET entity_id = EXCLUDED.entity_id`
			if _, aliasErr := s.db.ExecContext(ctx, aliasQuery, id, trimmedAlias); aliasErr != nil {
				return oops.In(errDomain).With("alias", trimmedAlias).Wrapf(aliasErr, "failed to upsert entity alias")
			}
		}
	}
	return nil
}

func (s *SQLStore) upsertEntityEdges(ctx context.Context, nameToID map[string]int64, edges []EntityEdgeUpsertInput) error {
	for _, edge := range edges {
		srcName := strings.TrimSpace(edge.SourceName)
		dstName := strings.TrimSpace(edge.TargetName)
		relation := strings.TrimSpace(edge.Relation)
		if srcName == "" || dstName == "" || relation == "" {
			continue
		}
		srcID, err := s.resolveEntityID(ctx, nameToID, srcName)
		if err != nil {
			return err
		}
		dstID, err := s.resolveEntityID(ctx, nameToID, dstName)
		if err != nil {
			return err
		}
		edgeQuery := `INSERT INTO entity_edges (source_entity_id, target_entity_id, relation, notes, updated_at)
			VALUES ($1, $2, $3, $4, NOW())
			ON CONFLICT (source_entity_id, target_entity_id, LOWER(relation)) DO UPDATE SET
				notes = COALESCE(NULLIF(EXCLUDED.notes, ''), entity_edges.notes),
				updated_at = NOW()`
		if _, edgeErr := s.db.ExecContext(ctx, edgeQuery, srcID, dstID, relation, strings.TrimSpace(edge.Notes)); edgeErr != nil {
			return oops.In(errDomain).With("relation", relation).Wrapf(edgeErr, "failed to upsert entity edge")
		}
	}
	return nil
}

func (s *SQLStore) upsertEntityFacts(ctx context.Context, nameToID map[string]int64, facts []EntityFactUpsertInput) error {
	for _, ef := range facts {
		entName := strings.TrimSpace(ef.EntityName)
		factText := strings.TrimSpace(ef.FactText)
		if entName == "" || factText == "" {
			continue
		}
		entID, err := s.resolveEntityID(ctx, nameToID, entName)
		if err != nil {
			return err
		}
		var existingID int64
		findErr := s.db.QueryRowContext(
			ctx,
			`SELECT id FROM entity_facts WHERE entity_id = $1 AND LOWER(fact_text) = LOWER($2) LIMIT 1`,
			entID, factText,
		).Scan(&existingID)
		if findErr == nil {
			_, updErr := s.db.ExecContext(
				ctx,
				`UPDATE entity_facts SET fact_id = COALESCE($1, fact_id), source_thread_id = COALESCE(NULLIF($2, ''), source_thread_id), updated_at = NOW() WHERE id = $3`,
				ef.FactID, strings.TrimSpace(ef.SourceThreadID), existingID,
			)
			if updErr != nil {
				return oops.In(errDomain).Wrapf(updErr, "failed to update entity fact")
			}
			continue
		}
		if !errors.Is(findErr, sql.ErrNoRows) {
			return oops.In(errDomain).Wrapf(findErr, "failed to check existing entity fact")
		}
		_, insErr := s.db.ExecContext(
			ctx,
			`INSERT INTO entity_facts (entity_id, fact_id, fact_text, source_thread_id) VALUES ($1, $2, $3, $4)`,
			entID, ef.FactID, factText, strings.TrimSpace(ef.SourceThreadID),
		)
		if insErr != nil {
			return oops.In(errDomain).Wrapf(insErr, "failed to insert entity fact")
		}
	}
	return nil
}

// containsWordBoundary returns true if termLower appears in textLower on Unicode word boundaries.
// Terms shorter than minMatchTermRunes are ignored.
func containsWordBoundary(textLower, termLower string) bool {
	if utf8.RuneCountInString(termLower) < minMatchTermRunes || textLower == "" {
		return false
	}
	offset := 0
	for offset <= len(textLower)-len(termLower) {
		idx := strings.Index(textLower[offset:], termLower)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(termLower)

		leftOK := true
		if start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(textLower[:start])
			leftOK = !isWordRune(prev)
		}
		rightOK := true
		if end < len(textLower) {
			next, _ := utf8.DecodeRuneInString(textLower[end:])
			rightOK = !isWordRune(next)
		}
		if leftOK && rightOK {
			return true
		}
		_, step := utf8.DecodeRuneInString(textLower[start:])
		if step <= 0 {
			step = 1
		}
		offset = start + step
	}
	return false
}

// MatchEntitiesInText performs a fast, non-LLM, case-insensitive word-boundary match of text
// against entities.canonical_name and entity_aliases.alias (ignoring <2-char aliases),
// returning matched entities with their edges and up to 5 most recent entity_facts each.
func (s *SQLStore) MatchEntitiesInText(ctx context.Context, text string) ([]MatchedEntity, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	textLower := strings.ToLower(strings.TrimSpace(text))
	if textLower == "" {
		return []MatchedEntity{}, nil
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	byID, matchedSet, err := s.loadAndMatchEntities(queryCtx, textLower)
	if err != nil {
		return nil, err
	}
	if len(byID) == 0 {
		return []MatchedEntity{}, nil
	}
	if err = s.matchEntityAliases(queryCtx, textLower, byID, matchedSet); err != nil {
		return nil, err
	}
	if len(matchedSet) == 0 {
		return []MatchedEntity{}, nil
	}

	matchedIDs := make([]int64, 0, len(matchedSet))
	for id := range matchedSet {
		matchedIDs = append(matchedIDs, id)
	}
	slices.Sort(matchedIDs)

	if err = s.attachMatchedEdges(queryCtx, matchedIDs, matchedSet, byID); err != nil {
		return nil, err
	}
	if err = s.attachMatchedFacts(queryCtx, matchedIDs, byID); err != nil {
		return nil, err
	}

	results := make([]MatchedEntity, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		results = append(results, *byID[id])
	}
	return results, nil
}

// QueryEntities searches the relational entity graph by optional case-insensitive substring
// (canonical name, summary, or alias) and optional exact lowercase kind filter.
// Each returned MatchedEntity includes its incident edges and recent linked facts,
// ordered deterministically by updated_at DESC, id ASC.
func (s *SQLStore) QueryEntities(ctx context.Context, filter EntityQueryFilter) ([]MatchedEntity, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}

	queryLower := strings.ToLower(strings.TrimSpace(filter.Query))
	kindLower := strings.ToLower(strings.TrimSpace(filter.Kind))
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultEntityQueryLimit
	}
	if limit > maxEntityQueryLimit {
		limit = maxEntityQueryLimit
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const sqlQuery = `SELECT e.id, e.canonical_name, e.kind, e.summary
		FROM entities e
		WHERE ($1 = '' OR LOWER(e.kind) = $1)
		  AND ($2 = '' OR STRPOS(LOWER(e.canonical_name), $2) > 0
		       OR STRPOS(LOWER(e.summary), $2) > 0
		       OR EXISTS (
		           SELECT 1 FROM entity_aliases ea
		           WHERE ea.entity_id = e.id AND STRPOS(LOWER(ea.alias), $2) > 0
		       ))
		ORDER BY e.updated_at DESC, e.id ASC
		LIMIT $3`

	matchedIDs := make([]int64, 0)
	matchedSet := make(map[int64]struct{})
	byID := make(map[int64]*MatchedEntity)

	err := s.queryEachRow(queryCtx, "entities", sqlQuery, func(rows *sql.Rows) error {
		var m MatchedEntity
		if err := rows.Scan(&m.ID, &m.CanonicalName, &m.Kind, &m.Summary); err != nil {
			return err
		}
		m.Edges = []EntityEdge{}
		m.Facts = []EntityFact{}
		matchedIDs = append(matchedIDs, m.ID)
		matchedSet[m.ID] = struct{}{}
		byID[m.ID] = &m
		return nil
	}, kindLower, queryLower, limit)
	if err != nil {
		return nil, err
	}
	if len(matchedIDs) == 0 {
		return []MatchedEntity{}, nil
	}

	if err := s.attachMatchedEdges(queryCtx, matchedIDs, matchedSet, byID); err != nil {
		return nil, err
	}
	if err := s.attachMatchedFacts(queryCtx, matchedIDs, byID); err != nil {
		return nil, err
	}

	results := make([]MatchedEntity, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		results = append(results, *byID[id])
	}
	return results, nil
}

// GetEntityGraphSnapshot returns the full relational entity graph (nodes with aliases and
// up to maxFactsPerEntityMatch recent facts, plus all directed edges).
func (s *SQLStore) GetEntityGraphSnapshot(ctx context.Context) (*EntityGraphSnapshot, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	nodes := make([]EntityGraphNode, 0)
	byID := make(map[int64]int)
	const entityQuery = `SELECT id, canonical_name, kind, summary, COALESCE(source_agent, ''), updated_at
		FROM entities
		ORDER BY id ASC`
	if err := s.queryEachRow(queryCtx, "entities", entityQuery, func(rows *sql.Rows) error {
		var node EntityGraphNode
		var updatedAt FactTime
		if err := rows.Scan(&node.ID, &node.CanonicalName, &node.Kind, &node.Summary, &node.SourceAgent, &updatedAt); err != nil {
			return err
		}
		node.Aliases = []string{}
		node.Facts = []EntityFact{}
		node.UpdatedAt = updatedAt.Time
		byID[node.ID] = len(nodes)
		nodes = append(nodes, node)
		return nil
	}); err != nil {
		return nil, err
	}

	if len(nodes) == 0 {
		return &EntityGraphSnapshot{
			Entities: nodes,
			Edges:    []EntityEdge{},
			Status:   "ok",
		}, nil
	}

	const aliasQuery = `SELECT entity_id, alias FROM entity_aliases ORDER BY alias ASC`
	if err := s.queryEachRow(queryCtx, "entity aliases", aliasQuery, func(rows *sql.Rows) error {
		var entityID int64
		var alias string
		if err := rows.Scan(&entityID, &alias); err != nil {
			return err
		}
		if idx, ok := byID[entityID]; ok {
			nodes[idx].Aliases = append(nodes[idx].Aliases, alias)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	const factQuery = `WITH ranked AS (
		SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at,
		       ROW_NUMBER() OVER (PARTITION BY entity_id ORDER BY updated_at DESC, id DESC) AS rn
		FROM entity_facts
	)
	SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at
	FROM ranked
	WHERE rn <= $1
	ORDER BY entity_id ASC, rn ASC`
	if err := s.queryEachRow(queryCtx, "entity facts", factQuery, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		if err := rows.Scan(&ef.ID, &ef.EntityID, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		if idx, ok := byID[ef.EntityID]; ok {
			ef.EntityName = nodes[idx].CanonicalName
			nodes[idx].Facts = append(nodes[idx].Facts, ef)
		}
		return nil
	}, maxFactsPerEntityMatch); err != nil {
		return nil, err
	}

	edges := make([]EntityEdge, 0)
	const edgeQuery = `SELECT ee.id, ee.source_entity_id, ee.target_entity_id, src.canonical_name, dst.canonical_name, ee.relation, ee.notes, ee.updated_at
		FROM entity_edges ee
		JOIN entities src ON src.id = ee.source_entity_id
		JOIN entities dst ON dst.id = ee.target_entity_id
		ORDER BY ee.updated_at DESC, ee.id ASC`
	if err := s.queryEachRow(queryCtx, "entity edges", edgeQuery, func(rows *sql.Rows) error {
		var e EntityEdge
		var updatedAt FactTime
		if err := rows.Scan(&e.ID, &e.SourceEntityID, &e.TargetEntityID, &e.SourceName, &e.TargetName, &e.Relation, &e.Notes, &updatedAt); err != nil {
			return err
		}
		e.UpdatedAt = updatedAt.Time
		edges = append(edges, e)
		return nil
	}); err != nil {
		return nil, err
	}

	return &EntityGraphSnapshot{
		Entities: nodes,
		Edges:    edges,
		Status:   "ok",
	}, nil
}

func (s *SQLStore) loadAndMatchEntities(ctx context.Context, textLower string) (map[int64]*MatchedEntity, map[int64]struct{}, error) {
	byID := make(map[int64]*MatchedEntity)
	matchedSet := make(map[int64]struct{})
	err := s.queryEachRow(ctx, "entities", `SELECT id, canonical_name, kind, summary FROM entities ORDER BY id ASC`, func(rows *sql.Rows) error {
		var m MatchedEntity
		if err := rows.Scan(&m.ID, &m.CanonicalName, &m.Kind, &m.Summary); err != nil {
			return err
		}
		m.Edges = []EntityEdge{}
		m.Facts = []EntityFact{}
		byID[m.ID] = &m
		if containsWordBoundary(textLower, strings.ToLower(strings.TrimSpace(m.CanonicalName))) {
			matchedSet[m.ID] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return byID, matchedSet, nil
}

func (s *SQLStore) matchEntityAliases(ctx context.Context, textLower string, byID map[int64]*MatchedEntity, matchedSet map[int64]struct{}) error {
	return s.queryEachRow(ctx, "entity aliases", `SELECT entity_id, alias FROM entity_aliases`, func(rows *sql.Rows) error {
		var entityID int64
		var alias string
		if err := rows.Scan(&entityID, &alias); err != nil {
			return err
		}
		if _, exists := byID[entityID]; !exists {
			return nil
		}
		if containsWordBoundary(textLower, strings.ToLower(strings.TrimSpace(alias))) {
			matchedSet[entityID] = struct{}{}
		}
		return nil
	})
}

func (s *SQLStore) attachMatchedEdges(ctx context.Context, matchedIDs []int64, matchedSet map[int64]struct{}, byID map[int64]*MatchedEntity) error {
	edgeQuery := `SELECT ee.id, ee.source_entity_id, ee.target_entity_id, src.canonical_name, dst.canonical_name, ee.relation, ee.notes, ee.updated_at
		FROM entity_edges ee
		JOIN entities src ON src.id = ee.source_entity_id
		JOIN entities dst ON dst.id = ee.target_entity_id
		WHERE ee.source_entity_id = ANY($1) OR ee.target_entity_id = ANY($1)
		ORDER BY ee.updated_at DESC, ee.id ASC`
	return s.queryEachRow(ctx, "entity edges", edgeQuery, func(rows *sql.Rows) error {
		var e EntityEdge
		var updatedAt FactTime
		if err := rows.Scan(&e.ID, &e.SourceEntityID, &e.TargetEntityID, &e.SourceName, &e.TargetName, &e.Relation, &e.Notes, &updatedAt); err != nil {
			return err
		}
		e.UpdatedAt = updatedAt.Time
		if _, ok := matchedSet[e.SourceEntityID]; ok {
			byID[e.SourceEntityID].Edges = append(byID[e.SourceEntityID].Edges, e)
		}
		if e.TargetEntityID != e.SourceEntityID {
			if _, ok := matchedSet[e.TargetEntityID]; ok {
				byID[e.TargetEntityID].Edges = append(byID[e.TargetEntityID].Edges, e)
			}
		}
		return nil
	}, matchedIDs)
}

func (s *SQLStore) attachMatchedFacts(ctx context.Context, matchedIDs []int64, byID map[int64]*MatchedEntity) error {
	factQuery := `WITH ranked AS (
		SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at,
		       ROW_NUMBER() OVER (PARTITION BY entity_id ORDER BY updated_at DESC, id DESC) AS rn
		FROM entity_facts
		WHERE entity_id = ANY($1)
	)
	SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at
	FROM ranked
	WHERE rn <= $2
	ORDER BY entity_id ASC, rn ASC`
	return s.queryEachRow(ctx, "entity facts", factQuery, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		if err := rows.Scan(&ef.ID, &ef.EntityID, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		if m, ok := byID[ef.EntityID]; ok {
			ef.EntityName = m.CanonicalName
			m.Facts = append(m.Facts, ef)
		}
		return nil
	}, matchedIDs, maxFactsPerEntityMatch)
}

// FormatRelationshipContext renders matched entities into a compact block ready for <RELATIONSHIP_CONTEXT> injection.
// Returns an empty string when entities is empty.
func FormatRelationshipContext(entities []MatchedEntity) string {
	if len(entities) == 0 {
		return ""
	}
	var b strings.Builder
	for i, ent := range entities {
		if i > 0 {
			b.WriteByte('\n')
		}
		header := fmt.Sprintf("- %s (%s)", ent.CanonicalName, ent.Kind)
		if s := strings.TrimSpace(ent.Summary); s != "" {
			header += ": " + s
		}
		b.WriteString(header)

		if len(ent.Edges) > 0 {
			parts := make([]string, 0, len(ent.Edges))
			for _, e := range ent.Edges {
				var rel string
				if e.SourceEntityID == ent.ID {
					rel = fmt.Sprintf("%s -> %s", e.Relation, e.TargetName)
				} else {
					rel = fmt.Sprintf("%s -> %s (%s)", e.SourceName, ent.CanonicalName, e.Relation)
				}
				if notes := strings.TrimSpace(e.Notes); notes != "" {
					rel += " [" + notes + "]"
				}
				parts = append(parts, rel)
			}
			b.WriteString("\n  Relations: " + strings.Join(parts, "; "))
		}

		if len(ent.Facts) > 0 {
			parts := make([]string, 0, len(ent.Facts))
			for _, f := range ent.Facts {
				parts = append(parts, f.FactText)
			}
			b.WriteString("\n  Facts: " + strings.Join(parts, "; "))
		}
	}
	return b.String()
}
