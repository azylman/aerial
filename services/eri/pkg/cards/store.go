package cards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/azylman/aerial/services/eri/pkg/db"
)

// ErrCardNotFound is returned when no discord_cards row exists for a card_key.
var ErrCardNotFound = errors.New("cards: card not found")

// CardRecord represents a persisted row in eri's discord_cards table.
type CardRecord struct {
	CardKey          string          `json:"card_key"`
	Agent            string          `json:"agent"`
	ChannelID        string          `json:"channel_id"`
	MessageID        string          `json:"message_id"`
	BuildID          string          `json:"build_id"`
	ChecklistJSON    json.RawMessage `json:"checklist_json"`
	SinkRequestedSeq int64           `json:"sink_requested_seq"`
	SinkAppliedSeq   int64           `json:"sink_applied_seq"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// Store defines persistence operations on eri's discord_cards table.
type Store interface {
	UpsertChecklist(ctx context.Context, cardKey, agent, channelID string, checklistJSON json.RawMessage) error
	AttachBuild(ctx context.Context, cardKey, agent, channelID, buildID, legacyMessageID string) error
	GetCard(ctx context.Context, cardKey string) (*CardRecord, error)
	RecordDelivery(ctx context.Context, cardKey, messageID string, sinkAppliedSeq int64) error
}

// SQLStore implements Store backed by PostgreSQL.
type SQLStore struct {
	db db.DBTX
}

// NewSQLStore constructs a SQLStore using the provided DBTX handle.
func NewSQLStore(database db.DBTX) *SQLStore {
	if database == nil {
		return nil
	}
	return &SQLStore{db: database}
}

func normalizeAgent(agent string) string {
	if clean := strings.TrimSpace(agent); clean != "" {
		return clean
	}
	return db.DefaultAgent
}

// UpsertChecklist inserts or updates a checklist card's state in discord_cards.
func (s *SQLStore) UpsertChecklist(ctx context.Context, cardKey, agent, channelID string, checklistJSON json.RawMessage) error {
	if s == nil || s.db == nil {
		return db.ErrNilDatabase
	}
	cardKey = strings.TrimSpace(cardKey)
	channelID = strings.TrimSpace(channelID)
	if cardKey == "" {
		return fmt.Errorf("cards: card_key is required")
	}
	if channelID == "" {
		return fmt.Errorf("cards: channel_id is required")
	}
	payload := strings.TrimSpace(string(checklistJSON))
	if payload == "" {
		payload = "{}"
	}
	const q = `
INSERT INTO discord_cards (card_key, agent, channel_id, checklist_json, updated_at)
VALUES ($1, $2, $3, $4::jsonb, CURRENT_TIMESTAMP)
ON CONFLICT (card_key) DO UPDATE SET
	agent = CASE WHEN EXCLUDED.agent <> '' THEN EXCLUDED.agent ELSE discord_cards.agent END,
	channel_id = CASE WHEN EXCLUDED.channel_id <> '' THEN EXCLUDED.channel_id ELSE discord_cards.channel_id END,
	checklist_json = EXCLUDED.checklist_json,
	updated_at = CURRENT_TIMESTAMP`
	_, err := s.db.ExecContext(ctx, q, cardKey, normalizeAgent(agent), channelID, payload)
	return err
}

// AttachBuild attaches a Vanadis build to an existing card_key or seeds a new row
// with legacyMessageID for in-flight build continuity.
func (s *SQLStore) AttachBuild(ctx context.Context, cardKey, agent, channelID, buildID, legacyMessageID string) error {
	if s == nil || s.db == nil {
		return db.ErrNilDatabase
	}
	cardKey = strings.TrimSpace(cardKey)
	buildID = strings.TrimSpace(buildID)
	channelID = strings.TrimSpace(channelID)
	legacyMessageID = strings.TrimSpace(legacyMessageID)
	if cardKey == "" {
		return fmt.Errorf("cards: card_key is required")
	}
	if buildID == "" {
		return fmt.Errorf("cards: build_id is required")
	}
	const q = `
INSERT INTO discord_cards (card_key, agent, channel_id, message_id, build_id, updated_at)
VALUES ($1, $2, $3, $4, $5, CURRENT_TIMESTAMP)
ON CONFLICT (card_key) DO UPDATE SET
	agent = CASE WHEN EXCLUDED.agent <> '' THEN EXCLUDED.agent ELSE discord_cards.agent END,
	channel_id = CASE WHEN EXCLUDED.channel_id <> '' THEN EXCLUDED.channel_id ELSE discord_cards.channel_id END,
	message_id = CASE WHEN discord_cards.message_id = '' AND EXCLUDED.message_id <> '' THEN EXCLUDED.message_id ELSE discord_cards.message_id END,
	build_id = CASE WHEN EXCLUDED.build_id <> '' THEN EXCLUDED.build_id ELSE discord_cards.build_id END,
	updated_at = CURRENT_TIMESTAMP`
	_, err := s.db.ExecContext(ctx, q, cardKey, normalizeAgent(agent), channelID, legacyMessageID, buildID)
	return err
}

// GetCard fetches a single discord_cards row by card_key.
func (s *SQLStore) GetCard(ctx context.Context, cardKey string) (*CardRecord, error) {
	if s == nil || s.db == nil {
		return nil, db.ErrNilDatabase
	}
	cardKey = strings.TrimSpace(cardKey)
	if cardKey == "" {
		return nil, ErrCardNotFound
	}
	const q = `
SELECT card_key, agent, channel_id, message_id, build_id, checklist_json,
       sink_requested_seq, sink_applied_seq, created_at, updated_at
FROM discord_cards
WHERE card_key = $1`
	var rec CardRecord
	var rawJSON []byte
	err := s.db.QueryRowContext(ctx, q, cardKey).Scan(
		&rec.CardKey,
		&rec.Agent,
		&rec.ChannelID,
		&rec.MessageID,
		&rec.BuildID,
		&rawJSON,
		&rec.SinkRequestedSeq,
		&rec.SinkAppliedSeq,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCardNotFound
	}
	if err != nil {
		return nil, err
	}
	rec.ChecklistJSON = json.RawMessage(rawJSON)
	return &rec, nil
}

// RecordDelivery updates the persisted Discord message_id and sink_applied_seq for a card.
func (s *SQLStore) RecordDelivery(ctx context.Context, cardKey, messageID string, sinkAppliedSeq int64) error {
	if s == nil || s.db == nil {
		return db.ErrNilDatabase
	}
	cardKey = strings.TrimSpace(cardKey)
	if cardKey == "" {
		return fmt.Errorf("cards: card_key is required")
	}
	const q = `
UPDATE discord_cards
SET message_id = $2,
    sink_applied_seq = GREATEST(sink_applied_seq, $3),
    updated_at = CURRENT_TIMESTAMP
WHERE card_key = $1`
	res, err := s.db.ExecContext(ctx, q, cardKey, strings.TrimSpace(messageID), sinkAppliedSeq)
	if err != nil {
		return err
	}
	if rows, rErr := res.RowsAffected(); rErr == nil && rows == 0 {
		return ErrCardNotFound
	}
	return nil
}
