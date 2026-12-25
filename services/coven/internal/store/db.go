package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "github.com/jackc/pgx/v5/stdlib" // register pgx stdlib driver for database/sql
	"github.com/pgvector/pgvector-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/services/coven/internal/config"
)

const errDomain = "coven.store"

// ErrFactNotFound indicates that the requested fact does not exist in the store.
var ErrFactNotFound = errors.New("fact not found")

const (
	DefaultSparseBoost     = 0.05
	DefaultBM25SaturationK = 6.0
	DefaultMinScore        = 0.08
	DefaultMaxFacts        = 10
	DefaultCandidateLimit  = 30
	ExpectedEmbeddingDim   = 384
)

// Fact represents a stored piece of semantic knowledge.
type Fact struct {
	ID               int64     `json:"id"`
	FactText         string    `json:"fact_text"`
	CreatedAt        time.Time `json:"created_at"`
	LastReinforcedAt time.Time `json:"last_reinforced_at"`
	ReinforceCount   int       `json:"reinforce_count"`
	SourceAgent      string    `json:"source_agent,omitempty"`
	SourceThreadID   string    `json:"source_thread_id,omitempty"`
	SupersededFromID *int64    `json:"superseded_from_id,omitempty"`
}

// ScoredFact couples a fact with its retrieval relevance score.
type ScoredFact struct {
	Fact  Fact    `json:"fact"`
	Score float64 `json:"score"`
}

// ScoredFactWithEmbedding holds a candidate fact, its vector embedding, and hybrid retrieval score.
type ScoredFactWithEmbedding struct {
	Fact      Fact
	Embedding []float32
	Score     float64
}

// ProceduralCandidate represents a staged procedural skill pattern extracted from trajectory friction.
type ProceduralCandidate struct {
	ID          int64     `json:"id"`
	ThreadID    string    `json:"thread_id"`
	Domain      string    `json:"domain"`
	LoadedSkill string    `json:"loaded_skill"`
	Trigger     string    `json:"trigger"`
	Steps       []string  `json:"steps"`
	Avoid       []string  `json:"avoid"`
	Embedding   []float32 `json:"-"`
	Status      string    `json:"status"`
	PRNumber    int       `json:"pr_number,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	Agent       string    `json:"agent,omitempty"`
}

// BlockedCoreSkills defines immutable core aerial and superpower skill names blocked from dynamic mutation.
var BlockedCoreSkills = map[string]struct{}{
	"self-improvement":               {},
	"vanadis-build-orchestration":    {},
	"writing-go":                     {},
	"ci-remediation":                 {},
	"incident-triage":                {},
	"transcript-search":              {},
	"brainstorming":                  {},
	"writing-plans":                  {},
	"test-driven-development":        {},
	"systematic-debugging":           {},
	"verification-before-completion": {},
	"receiving-code-review":          {},
	"dispatching-parallel-agents":    {},
	"writing-skills":                 {},
	"agy-customizations":             {},
	"antigravity-guide":              {},
}

// FactsFilter defines filtering options for paginated fact queries.
type FactsFilter struct {
	Query  string `json:"query"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

// FactsResult represents the paginated facts response contract.
type FactsResult struct {
	Facts  []Fact `json:"facts"`
	Total  int    `json:"total"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
	Status string `json:"status,omitempty"`
}

// Message represents a stored turn message.
type Message struct {
	ID           string    `json:"id"`
	RowID        int64     `json:"row_id,omitempty"`
	ThreadID     string    `json:"thread_id"`
	ChannelID    string    `json:"channel_id,omitempty"`
	Content      string    `json:"content"`
	ResponseText string    `json:"response_text,omitempty"`
	Status       string    `json:"status"`
	IsAdmin      bool      `json:"is_admin,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ConversationMessage represents a completed Discord message for conversation extraction and replay.
// ResponseText is populated for Hindsight conversation replay, while formatRelationshipThread
// intentionally ignores it to prevent self-echo loops. HasResponse flags whether ResponseText
// satisfies HasExtractableResponse so HindsightIngest can skip turns already sent by HindsightThread.
type ConversationMessage struct {
	ID                string    `json:"id"`
	RowID             int64     `json:"row_id,omitempty"`
	ThreadID          string    `json:"thread_id"`
	ChannelID         string    `json:"channel_id,omitempty"`
	ChannelName       string    `json:"channel_name,omitempty"`
	ThreadName        string    `json:"thread_name,omitempty"`
	AuthorID          string    `json:"author_id,omitempty"`
	AuthorName        string    `json:"author_name,omitempty"`
	AuthorGlobalName  string    `json:"author_global_name,omitempty"`
	AuthorBot         bool      `json:"author_bot,omitempty"`
	IsAdmin           bool      `json:"is_admin,omitempty"`
	HasResponse       bool      `json:"has_response,omitempty"`
	ReplyingToAuthor  string    `json:"replying_to_author,omitempty"`
	ReplyingToContent string    `json:"replying_to_content,omitempty"`
	Content           string    `json:"content"`
	ResponseText      string    `json:"response_text,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// HasExtractableResponse reports whether resp is non-empty after trimming and does not start with "[".
func HasExtractableResponse(resp string) bool {
	trimmed := strings.TrimSpace(resp)
	return trimmed != "" && !strings.HasPrefix(trimmed, "[")
}

// IsExtractableAdminTurn returns true if the message is completed, from an admin, and has non-empty, non-bracket response text.
func IsExtractableAdminTurn(m Message) bool {
	if m.Status != "COMPLETED" || !m.IsAdmin {
		return false
	}
	return HasExtractableResponse(m.ResponseText)
}

// DBTX abstracts common SQL execution methods shared by *sql.DB and *sql.Tx.
type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store defines persistent storage operations for facts, entity graphs, and procedural candidates.
type Store interface {
	InsertFact(ctx context.Context, factText string, embedding []float32, sourceAgent ...string) (int64, error)
	InsertFactWithProvenance(ctx context.Context, factText string, embedding []float32, sourceAgent, sourceThreadID string, supersededFromID *int64) (int64, error)
	UpdateFact(ctx context.Context, id int64, factText string, embedding []float32) error
	ReinforceFact(ctx context.Context, id int64) error
	DeleteFact(ctx context.Context, id int64) error
	GetFactProvenance(ctx context.Context, factID int64) (*FactProvenance, error)
	UpsertEntityGraph(ctx context.Context, update EntityGraphUpdate) error
	MatchEntitiesInText(ctx context.Context, text string) ([]MatchedEntity, error)
	MatchEntitiesWithAliases(ctx context.Context, text string, excludeEntities []string, embedFn func(context.Context) []float32) ([]MatchedEntity, map[string]string, error)
	MatchEntityRefs(ctx context.Context, text string) ([]Entity, map[string]string, error)
	MatchEntitiesInTextWithEmbedding(ctx context.Context, text string, excludeEntities []string, embedFn func(context.Context) []float32) ([]MatchedEntity, error)
	QueryEntities(ctx context.Context, filter EntityQueryFilter) ([]MatchedEntity, error)
	GetEntityGraphSnapshot(ctx context.Context) (*EntityGraphSnapshot, error)
	ListEntitiesForConsolidation(ctx context.Context) ([]EntityConsolidationItem, error)
	ListUnembeddedEntityFacts(ctx context.Context, limit int) ([]EntityFact, error)
	UpdateEntityFactEmbedding(ctx context.Context, id int64, embedding []float32) error
	FindNearestScoredEntityFacts(ctx context.Context, entityName string, embedding []float32, limit int, minSim float64) ([]ScoredFact, error)
	UpdateEntityFact(ctx context.Context, id int64, factText string, embedding []float32) error
	ReinforceEntityFact(ctx context.Context, id int64) error
	DeleteEntityFact(ctx context.Context, id int64) error
	ListEntityFactsWithEmbeddings(ctx context.Context) ([]ScoredEntityFactWithEmbedding, error)
	MergeDuplicateEntities(ctx context.Context, keepID, dropID int64) error
	MergeDuplicateEntityEdges(ctx context.Context, keepID int64, dropIDs []int64, mergedNotes string) error
	MergeDuplicateEntityFacts(ctx context.Context, keepID int64, dropIDs []int64, mergedText string, mergedEmbedding []float32) error
	DeleteEntityEdges(ctx context.Context, edgeIDs []int64) error
	DeleteEntityAlias(ctx context.Context, entityID int64, alias string) error
	ListEntityAliases(ctx context.Context) (map[string]string, error)
	ListOpenAlignmentRepairs(ctx context.Context, agent string) ([]AlignmentRepair, error)
	UpsertAlignmentRepair(ctx context.Context, agent, summary, threadID string) (int64, error)
	ResolveAlignmentRepair(ctx context.Context, agent string, id int64) error
	GetAlignmentSynthesis(ctx context.Context, agent string) (*AlignmentSynthesis, error)
	UpsertAlignmentSynthesis(ctx context.Context, agent, text string) error
	RecordSkillCalibration(ctx context.Context, rec SkillCalibrationRecord) (int64, error)
	ListPendingSkillCalibrations(ctx context.Context, agent string, olderThan time.Time) ([]SkillCalibrationRecord, error)
	ComputeSkillCalibrationStats(ctx context.Context, agent, skillName string, since time.Time) (SkillCalibrationStats, error)
	MarkSkillCalibrationAudited(ctx context.Context, agent string, id int64, status string, activationCount, frictionCount, auditPRNumber int) error
	UpsertCuratedIdea(ctx context.Context, idea CuratedIdea) (int64, error)
	ListActiveCuratedIdeas(ctx context.Context, agent string, limit int) ([]CuratedIdea, error)
	UpdateCuratedIdeaStatus(ctx context.Context, agent string, id int64, status string) error
	ExpireStaleCuratedIdeas(ctx context.Context, now time.Time) (int64, error)
	ListRecentAdminTurns(ctx context.Context, agent string, since time.Time, limit int) ([]Message, error)
	FindDuplicateFact(ctx context.Context, embedding []float32, minSim float64) (*Fact, float64, error)
	SearchCandidateFacts(ctx context.Context, embedding []float32, queryText string, candidateLimit int, minScore float64) ([]ScoredFactWithEmbedding, error)
	SearchCandidateEntityFacts(ctx context.Context, embedding []float32, queryText string, candidateLimit int, minScore float64) ([]ScoredEntityFactWithEmbedding, error)
	GetFactsPaginated(ctx context.Context, filter FactsFilter) (*FactsResult, error)
	GetAllFactsWithEmbeddings(ctx context.Context) ([]ScoredFactWithEmbedding, error)
	GetUnextractedAdminTurns(ctx context.Context, threadID string, limit int, agent ...string) ([]Message, error)
	GetAdminTurnsAfterRowID(ctx context.Context, threadID string, afterRowID int64, limit int, agent string) ([]Message, error)
	GetUnextractedConversationMessages(ctx context.Context, afterRowID int64, limit int, agent string, includeBots bool, excludedChannelIDs, excludedAuthorIDs []string) ([]ConversationMessage, error)
	GetConversationMessagesInRange(ctx context.Context, afterRowID, maxRowID int64, limit int, agent string, includeBots bool, excludedChannelIDs, excludedAuthorIDs []string) ([]ConversationMessage, error)
	GetConversationSeedRowID(ctx context.Context, agent string, lookback time.Duration) (int64, error)
	GetOldestInFlightMessageRowID(ctx context.Context, afterRowID int64, agent string, maxAge time.Duration) (int64, error)
	GetMaxMessageRowID(ctx context.Context, threadID string, agent ...string) (int64, error)
	GetConversationFactWatermark(ctx context.Context, threadID string, agent ...string) (int64, *time.Time, error)
	UpdateConversationFactWatermark(ctx context.Context, threadID string, maxRowID int64, agent ...string) error
	GetThreadContextBeforeWatermark(ctx context.Context, threadID string, priorTurnLimit int, agent ...string) (string, []Message, error)
	GetThreadTrajectoryContext(ctx context.Context, threadID string, agent ...string) (retrievedFacts []string, toolCalls []string, err error)
	FindNearestScoredFacts(ctx context.Context, embedding []float32, limit int, minSim float64) ([]ScoredFact, error)
	InsertProceduralCandidate(ctx context.Context, cand ProceduralCandidate) (int64, error)
	GetPendingProceduralCandidates(ctx context.Context) ([]ProceduralCandidate, error)
	MarkProceduralCandidatesConsolidated(ctx context.Context, ids []int64, prNumber int) error
	MarkProceduralCandidatesSkipped(ctx context.Context, ids []int64) error
}

// SQLStore implements Store backed by PostgreSQL and Eri HTTP APIs.
type SQLStore struct {
	db            DBTX
	stack         string
	indexerClient *IndexerClient
}

// NewSQLStore creates a new SQLStore instance for db.
func NewSQLStore(db DBTX) *SQLStore {
	return &SQLStore{db: db, stack: config.DefaultStack}
}

// SetStack sets the stack namespace on an existing SQLStore.
func (s *SQLStore) SetStack(stack string) {
	if s != nil {
		s.stack = config.NormalizeStack(stack)
	}
}

func (s *SQLStore) effectiveStack() string {
	if s != nil && strings.TrimSpace(s.stack) != "" {
		return config.NormalizeStack(s.stack)
	}
	return config.DefaultStack
}

func (s *SQLStore) effectiveAgent() string {
	return s.effectiveStack()
}

// SetIndexerClient sets the IndexerClient used for trajectory lookups.
func (s *SQLStore) SetIndexerClient(client *IndexerClient) {
	if s != nil {
		s.indexerClient = client
	}
}

// WithDB returns a shallow copy of SQLStore with db replaced by conn.
func (s *SQLStore) WithDB(conn DBTX) *SQLStore {
	if s == nil {
		return nil
	}
	clone := *s
	clone.db = conn
	return &clone
}

// WithPinnedConn returns a shallow copy of s whose queries and mutations execute on conn.
func (s *SQLStore) WithPinnedConn(conn *sql.Conn) Store {
	if s == nil {
		return nil
	}
	if conn == nil {
		return s
	}
	return s.WithDB(conn)
}

// DB returns the underlying DBTX.
func (s *SQLStore) DB() DBTX {
	if s != nil {
		return s.db
	}
	return nil
}

// ConnProvider represents a store that can provide a pinned database connection.
type ConnProvider interface {
	Conn(ctx context.Context) (*sql.Conn, error)
	DB() DBTX
}

var ErrNoPinnedConn = errors.New("underlying DBTX does not support pinned connection")

// Conn returns a pinned connection to the database if s.db is *sql.DB or *sql.Conn.
func (s *SQLStore) Conn(ctx context.Context) (*sql.Conn, error) {
	if s == nil || s.db == nil {
		return nil, oops.In(errDomain).Errorf("database connection is not initialized")
	}
	if db, ok := s.db.(*sql.DB); ok {
		return db.Conn(ctx)
	}
	if conn, ok := s.db.(*sql.Conn); ok {
		return conn, nil
	}
	return nil, ErrNoPinnedConn
}

func (s *SQLStore) checkDB() error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).Errorf("database connection is not initialized")
	}
	return nil
}

func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, d)
}

// EscapeSQLLike escapes characters with special meaning in SQL LIKE clauses.
func EscapeSQLLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	return strings.ReplaceAll(s, "_", "\\_")
}

// FactTime scans a nullable TIMESTAMPTZ column as a UTC time.
type FactTime struct {
	Time  time.Time
	Valid bool
}

func (ft *FactTime) Scan(src any) error {
	*ft = FactTime{}
	switch v := src.(type) {
	case nil:
		return nil
	case time.Time:
		ft.Time, ft.Valid = v.UTC(), true
		return nil
	default:
		return oops.In(errDomain).Errorf("cannot scan %T into FactTime", src)
	}
}

// InsertFact persists a new fact into the database.
func (s *SQLStore) InsertFact(ctx context.Context, factText string, embedding []float32, sourceAgent ...string) (int64, error) {
	agent := ""
	if len(sourceAgent) > 0 {
		agent = sourceAgent[0]
	}
	return s.InsertFactWithProvenance(ctx, factText, embedding, agent, "", nil)
}

// InsertFactWithProvenance persists a new fact with explicit agent, thread, and supersession provenance.
func (s *SQLStore) InsertFactWithProvenance(ctx context.Context, factText string, embedding []float32, sourceAgent, sourceThreadID string, supersededFromID *int64) (int64, error) {
	if err := s.checkDB(); err != nil {
		return 0, err
	}
	factText = strings.TrimSpace(factText)
	if factText == "" {
		return 0, oops.In(errDomain).Errorf("fact text cannot be empty")
	}
	if len(embedding) != ExpectedEmbeddingDim {
		return 0, oops.In(errDomain).Errorf("invalid embedding dimension: expected %d, got %d", ExpectedEmbeddingDim, len(embedding))
	}
	agent := strings.TrimSpace(sourceAgent)
	if agent == "" {
		agent = s.effectiveStack()
	}
	threadID := strings.TrimSpace(sourceThreadID)
	now := time.Now().UTC()
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	query := `INSERT INTO facts (fact_text, embedding, created_at, last_reinforced_at, reinforce_count, source_agent, source_thread_id, superseded_from_id) VALUES ($1, $2, $3, $3, 1, $4, $5, $6) RETURNING id`
	var id int64
	err := s.db.QueryRowContext(queryCtx, query, factText, pgvector.NewVector(embedding), now, agent, threadID, supersededFromID).Scan(&id)
	return id, err
}

func (s *SQLStore) execFactMutation(ctx context.Context, op, query string, args ...any) error {
	return s.execExpectRow(ctx, op+" fact", query, ErrFactNotFound, args...)
}

// UpdateFact updates an existing fact with new values and increments reinforce_count.
func (s *SQLStore) UpdateFact(ctx context.Context, id int64, factText string, embedding []float32) error {
	factText = strings.TrimSpace(factText)
	if factText == "" {
		return oops.In(errDomain).Errorf("fact text cannot be empty")
	}
	if len(embedding) != ExpectedEmbeddingDim {
		return oops.In(errDomain).Errorf("invalid embedding dimension: expected %d, got %d", ExpectedEmbeddingDim, len(embedding))
	}
	query := `UPDATE facts SET fact_text = $1, embedding = $2, last_reinforced_at = NOW(), reinforce_count = COALESCE(reinforce_count, 1) + 1 WHERE id = $3`
	return s.execFactMutation(ctx, "update", query, factText, pgvector.NewVector(embedding), id)
}

// ReinforceFact strengthens an existing fact by updating last_reinforced_at and incrementing reinforce_count.
func (s *SQLStore) ReinforceFact(ctx context.Context, id int64) error {
	now := time.Now().UTC()
	query := `UPDATE facts SET last_reinforced_at = $1, reinforce_count = COALESCE(reinforce_count, 1) + 1 WHERE id = $2`
	return s.execFactMutation(ctx, "reinforce", query, now, id)
}

// DeleteFact removes a fact by ID.
func (s *SQLStore) DeleteFact(ctx context.Context, id int64) error {
	return s.execFactMutation(ctx, "delete", `DELETE FROM facts WHERE id = $1`, id)
}

// FindDuplicateFact finds an existing fact highly similar to the provided embedding vector.
func (s *SQLStore) FindDuplicateFact(ctx context.Context, embedding []float32, minSim float64) (*Fact, float64, error) {
	if err := s.checkDB(); err != nil {
		return nil, 0, err
	}
	if len(embedding) != ExpectedEmbeddingDim {
		return nil, 0, nil
	}
	if minSim <= 0 {
		minSim = 0.85
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	query := `SELECT id, fact_text, created_at, COALESCE(last_reinforced_at, created_at), COALESCE(reinforce_count, 1), source_agent, source_thread_id, superseded_from_id, (1.0 - (embedding <=> $1)) AS similarity FROM facts WHERE embedding IS NOT NULL ORDER BY embedding <=> $1 LIMIT 1;`
	var f Fact
	var sim float64
	var createdAt, lastReinforced FactTime
	var supersededFrom sql.NullInt64
	err := s.db.QueryRowContext(queryCtx, query, pgvector.NewVector(embedding)).Scan(
		&f.ID, &f.FactText, &createdAt, &lastReinforced, &f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom, &sim,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, oops.In(errDomain).Wrapf(err, "failed to find duplicate fact")
	}
	f.CreatedAt, f.LastReinforcedAt = createdAt.Time, lastReinforced.Time
	if supersededFrom.Valid {
		v := supersededFrom.Int64
		f.SupersededFromID = &v
	}
	if sim >= minSim {
		return &f, sim, nil
	}
	return nil, sim, nil
}

var ftsStopwords = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "and": {}, "or": {}, "for": {}, "of": {}, "to": {},
	"in": {}, "on": {}, "at": {}, "is": {}, "are": {}, "was": {}, "were": {}, "be": {},
	"been": {}, "with": {}, "by": {}, "from": {}, "about": {}, "any": {}, "do": {},
	"does": {}, "did": {}, "have": {}, "has": {}, "had": {}, "need": {}, "needs": {},
	"their": {}, "his": {}, "her": {}, "my": {}, "our": {}, "your": {}, "this": {}, "that": {},
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

func quoteTSQueryLexeme(tok string) string {
	hasSpecial := false
	for _, r := range tok {
		if !isWordRune(r) {
			hasSpecial = true
			break
		}
	}
	if !hasSpecial {
		return tok
	}
	escaped := strings.ReplaceAll(tok, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `''`)
	return "'" + escaped + "'"
}

// ExtractQueryLexemes normalizes queryText into deduplicated, safely quoted
// PostgreSQL to_tsquery('simple', ...) lexemes. It preserves compound lexemes
// such as filenames, paths, emails, and versions (e.g. config.yaml, internal/llm,
// 1.27) alongside alphanumeric sub-parts while dropping 1-char tokens and common
// English stopwords in first-seen order. Always returns a non-nil slice.
func ExtractQueryLexemes(queryText string) []string {
	fields := strings.Fields(strings.ToLower(queryText))
	if len(fields) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(fields))
	tokens := make([]string, 0, len(fields))
	addToken := func(tok string) {
		if utf8.RuneCountInString(tok) <= 1 {
			return
		}
		if _, stop := ftsStopwords[tok]; stop {
			return
		}
		expr := quoteTSQueryLexeme(tok)
		if _, dup := seen[expr]; dup {
			return
		}
		seen[expr] = struct{}{}
		tokens = append(tokens, expr)
	}

	for _, field := range fields {
		trimmed := strings.TrimFunc(field, func(r rune) bool { return !isWordRune(r) })
		if trimmed == "" {
			continue
		}
		addToken(trimmed)
		parts := strings.FieldsFunc(trimmed, func(r rune) bool { return !isWordRune(r) })
		if len(parts) > 1 {
			for _, part := range parts {
				addToken(part)
			}
		}
	}
	return tokens
}

// SearchCandidateFacts performs hybrid retrieval over stored facts using raw cosine
// similarity plus a gentle saturating IDF-BM25 sparse boost and bounded reinforcement
// and recency tie-breakers.
func (s *SQLStore) SearchCandidateFacts(ctx context.Context, embedding []float32, queryText string, candidateLimit int, minScore float64) ([]ScoredFactWithEmbedding, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	queryText = strings.TrimSpace(queryText)
	if len(embedding) != ExpectedEmbeddingDim || queryText == "" {
		return nil, nil
	}
	if candidateLimit <= 0 {
		candidateLimit = DefaultCandidateLimit
	}
	if minScore <= 0 {
		minScore = DefaultMinScore
	}

	lexemes := ExtractQueryLexemes(queryText)

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	query := `WITH corpus_stats AS (
	SELECT GREATEST(COUNT(*)::float8, 1.0) AS total_docs,
	       GREATEST(COALESCE(AVG(GREATEST(1, length(fts_tokens))::float8), 1.0), 1.0) AS avg_len
	FROM facts
), query_terms AS (
	SELECT DISTINCT to_tsquery('simple', lexeme) AS tsq
	FROM unnest($3::text[]) AS u(lexeme)
), term_idf AS (
	SELECT q.tsq,
	       LN((cs.total_docs + 1.0) / (COUNT(f.id)::float8 + 1.0)) AS idf
	FROM query_terms q
	CROSS JOIN corpus_stats cs
	LEFT JOIN facts f ON f.fts_tokens @@ q.tsq
	GROUP BY q.tsq, cs.total_docs
), sparse_hits AS (
	SELECT f.id,
	       SUM(t.idf) / (0.25 + 0.75 * GREATEST(1, length(f.fts_tokens))::float8 / cs.avg_len) AS bm25
	FROM facts f
	JOIN term_idf t ON f.fts_tokens @@ t.tsq
	CROSS JOIN corpus_stats cs
	GROUP BY f.id, f.fts_tokens, cs.avg_len
	ORDER BY bm25 DESC
	LIMIT $2
), dense_hits AS (
	SELECT id
	FROM facts
	ORDER BY embedding <=> $1
	LIMIT $2
), candidate_ids AS (
	SELECT id FROM dense_hits
	UNION
	SELECT id FROM sparse_hits
), scored AS (
	SELECT f.id, f.fact_text, f.created_at,
	       COALESCE(f.last_reinforced_at, f.created_at) AS last_reinforced_at,
	       COALESCE(f.reinforce_count, 1) AS reinforce_count,
	       f.source_agent, f.source_thread_id, f.superseded_from_id,
	       f.embedding,
	       (GREATEST(0.0, (1.0 - (f.embedding <=> $1))::float8) + $4::float8 * (COALESCE(b.bm25, 0.0) / (COALESCE(b.bm25, 0.0) + $5::float8)))
	       * (1.0 + 0.05 * LN(1.0 + COALESCE(f.reinforce_count, 1)::float8))
	       * (0.90 + 0.10 * POWER(1.0 + GREATEST(0.0, EXTRACT(EPOCH FROM (NOW() - COALESCE(f.last_reinforced_at, f.created_at))) / 86400.0) / 30.0, -0.35)) AS score
	FROM candidate_ids c
	JOIN facts f ON f.id = c.id
	LEFT JOIN sparse_hits b ON b.id = f.id
)
SELECT id, fact_text, created_at, last_reinforced_at, reinforce_count, source_agent, source_thread_id, superseded_from_id, embedding, score
FROM scored
WHERE score >= $6
ORDER BY score DESC LIMIT $2;`

	rows, err := s.db.QueryContext(queryCtx, query, pgvector.NewVector(embedding), candidateLimit, lexemes, DefaultSparseBoost, DefaultBM25SaturationK, minScore)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "candidate search failed")
	}
	defer rows.Close()

	var results []ScoredFactWithEmbedding
	for rows.Next() {
		var f Fact
		var vec pgvector.Vector
		var score float64
		var createdAt, lastReinforced FactTime
		var supersededFrom sql.NullInt64
		if err := rows.Scan(
			&f.ID, &f.FactText, &createdAt, &lastReinforced,
			&f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom, &vec, &score,
		); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to scan candidate fact")
		}
		f.CreatedAt = createdAt.Time
		f.LastReinforcedAt = lastReinforced.Time
		if supersededFrom.Valid {
			v := supersededFrom.Int64
			f.SupersededFromID = &v
		}
		results = append(results, ScoredFactWithEmbedding{
			Fact:      f,
			Embedding: vec.Slice(),
			Score:     score,
		})
	}
	return results, rows.Err()
}

// GetFactsPaginated retrieves facts matching the filter with total count.
func (s *SQLStore) GetFactsPaginated(ctx context.Context, filter FactsFilter) (*FactsResult, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	var whereClauses []string
	var args []any
	argIdx := 1
	if q := strings.TrimSpace(filter.Query); q != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("LOWER(fact_text) LIKE LOWER($%d) ESCAPE '\\'", argIdx))
		args = append(args, "%"+EscapeSQLLike(q)+"%")
	}
	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	var total int
	if err := s.db.QueryRowContext(queryCtx, "SELECT COUNT(*) FROM facts"+whereSQL, args...).Scan(&total); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to count facts")
	}

	paginationSQL := ""
	limit := filter.Limit
	if limit > 0 {
		paginationSQL = fmt.Sprintf(" LIMIT %d OFFSET %d", limit, filter.Offset)
	} else if filter.Offset > 0 {
		paginationSQL = fmt.Sprintf(" OFFSET %d", filter.Offset)
	}

	selectQuery := fmt.Sprintf(`SELECT id, fact_text, created_at, COALESCE(last_reinforced_at, created_at) AS last_reinforced_at, COALESCE(reinforce_count, 1) AS reinforce_count, source_agent, source_thread_id, superseded_from_id FROM facts%s ORDER BY COALESCE(reinforce_count, 1) DESC, COALESCE(last_reinforced_at, created_at) DESC, id DESC%s`, whereSQL, paginationSQL)
	rows, err := s.db.QueryContext(queryCtx, selectQuery, args...)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to query facts")
	}
	defer rows.Close()

	facts, err := scanFacts(rows)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to scan fact")
	}

	return &FactsResult{
		Facts:  facts,
		Total:  total,
		Limit:  filter.Limit,
		Offset: filter.Offset,
		Status: "ok",
	}, nil
}

func scanFacts(rows *sql.Rows) ([]Fact, error) {
	if rows == nil {
		return nil, nil
	}
	facts := make([]Fact, 0)
	for rows.Next() {
		var f Fact
		var createdAt, lastReinforced FactTime
		var supersededFrom sql.NullInt64
		if err := rows.Scan(
			&f.ID, &f.FactText,
			&createdAt, &lastReinforced,
			&f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom,
		); err != nil {
			return nil, err
		}
		f.CreatedAt, f.LastReinforcedAt = createdAt.Time, lastReinforced.Time
		if supersededFrom.Valid {
			v := supersededFrom.Int64
			f.SupersededFromID = &v
		}
		facts = append(facts, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return facts, nil
}

// FindNearestScoredFacts returns top-K facts with cosine similarity >= minSim along with their scores.
func (s *SQLStore) FindNearestScoredFacts(ctx context.Context, embedding []float32, limit int, minSim float64) ([]ScoredFact, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if len(embedding) != ExpectedEmbeddingDim {
		return nil, nil
	}
	if limit <= 0 {
		limit = 5
	}
	if minSim <= 0 {
		minSim = FactTier3MinSimilarity
	}
	candidateLimit := max(limit*3, 15)
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	query := `WITH candidates AS (
		SELECT id, fact_text, created_at,
		       COALESCE(last_reinforced_at, created_at) AS last_reinforced_at,
		       COALESCE(reinforce_count, 1) AS reinforce_count,
		       source_agent, source_thread_id, superseded_from_id,
		       (1.0 - (embedding <=> $1)) AS similarity
		FROM facts
		WHERE embedding IS NOT NULL
		ORDER BY embedding <=> $1
		LIMIT $2
	)
	SELECT id, fact_text, created_at, last_reinforced_at, reinforce_count, source_agent, source_thread_id, superseded_from_id, similarity
	FROM candidates
	WHERE similarity >= $3
	ORDER BY similarity DESC
	LIMIT $4;`

	rows, err := s.db.QueryContext(queryCtx, query, pgvector.NewVector(embedding), candidateLimit, minSim, limit)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to find nearest scored facts")
	}
	defer rows.Close()

	var results []ScoredFact
	for rows.Next() {
		var f Fact
		var sim float64
		var createdAt, lastReinforced FactTime
		var supersededFrom sql.NullInt64
		if err := rows.Scan(
			&f.ID, &f.FactText,
			&createdAt, &lastReinforced,
			&f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom, &sim,
		); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to scan nearest scored fact")
		}
		f.CreatedAt = createdAt.Time
		f.LastReinforcedAt = lastReinforced.Time
		if supersededFrom.Valid {
			v := supersededFrom.Int64
			f.SupersededFromID = &v
		}
		results = append(results, ScoredFact{
			Fact:  f,
			Score: sim,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to read nearest scored facts rows")
	}
	return results, nil
}

// GetAllFactsWithEmbeddings retrieves all facts that possess a vector embedding for clustering and consolidation.
func (s *SQLStore) GetAllFactsWithEmbeddings(ctx context.Context) ([]ScoredFactWithEmbedding, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	query := `SELECT id, fact_text, created_at,
		       COALESCE(last_reinforced_at, created_at),
		       COALESCE(reinforce_count, 1),
		       source_agent, source_thread_id, superseded_from_id,
		       embedding
		FROM facts
		WHERE embedding IS NOT NULL
		ORDER BY id ASC`

	rows, err := s.db.QueryContext(queryCtx, query)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to query facts with embeddings")
	}
	defer rows.Close()

	var results []ScoredFactWithEmbedding
	for rows.Next() {
		var f Fact
		var vec pgvector.Vector
		var createdAt, lastReinforced FactTime
		var supersededFrom sql.NullInt64
		if err := rows.Scan(
			&f.ID, &f.FactText,
			&createdAt, &lastReinforced,
			&f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom, &vec,
		); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to scan fact with embedding")
		}
		f.CreatedAt = createdAt.Time
		f.LastReinforcedAt = lastReinforced.Time
		if supersededFrom.Valid {
			v := supersededFrom.Int64
			f.SupersededFromID = &v
		}
		results = append(results, ScoredFactWithEmbedding{
			Fact:      f,
			Embedding: vec.Slice(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to read facts with embeddings rows")
	}
	return results, nil
}

// OpenDB initializes database connection based on config.
func OpenDB(ctx context.Context, cfg *config.Config) (*sql.DB, error) {
	if cfg == nil {
		return nil, oops.In(errDomain).Errorf("config cannot be nil")
	}
	return openDB(ctx, cfg.DatabaseURL)
}

func openDB(ctx context.Context, connStr string) (*sql.DB, error) {
	// Startup ignores cancellation; RunApp's lifecycle handles shutdown right after startup.
	return pgutil.OpenSQL(context.WithoutCancel(ctx), connStr, pgutil.SQLOptions{})
}
