package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/prospera/internal/model"
)

// SaveVoiceMessage inserts a voice message record. Returns true if inserted, false if already exists (idempotent).
func (s *PGStore) SaveVoiceMessage(ctx context.Context, msg model.VoiceMessage) (bool, error) {
	mediaJSON, err := json.Marshal(msg.MediaURLs)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "store: marshal media urls")
	}
	if msg.MediaURLs == nil {
		mediaJSON = []byte("[]")
	}

	createdAt := msg.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	var relCallID sql.NullString
	if msg.RelatedCallID != "" {
		relCallID = sql.NullString{String: msg.RelatedCallID, Valid: true}
	}

	query := `INSERT INTO voice_messages (
		message_sid, direction, from_number, to_number, body,
		media_urls, related_call_id, discord_delivered,
		delivery_status, error_code, error_message, created_at
	) VALUES (
		$1, $2, $3, $4, $5,
		$6, $7, $8,
		$9, $10, $11, $12
	) ON CONFLICT (message_sid) DO NOTHING`

	res, err := s.db.ExecContext(ctx, query,
		msg.MessageSID, msg.Direction, msg.FromNumber, msg.ToNumber, msg.Body,
		string(mediaJSON), relCallID, msg.DiscordDelivered,
		msg.DeliveryStatus, msg.ErrorCode, msg.ErrorMessage, createdAt,
	)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "store: insert message")
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "store: check rows affected")
	}
	return rows > 0, nil
}

// MarkVoiceMessageDelivered updates discord_delivered to true for a message.
func (s *PGStore) MarkVoiceMessageDelivered(ctx context.Context, messageSID string) error {
	res, err := s.db.ExecContext(ctx,
		"UPDATE voice_messages SET discord_delivered = TRUE WHERE message_sid = $1",
		messageSID,
	)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "store: mark message delivered")
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "store: rows affected")
	}
	if rows == 0 {
		return ErrMessageNotFound
	}
	return nil
}

// UpdateVoiceMessageStatus updates delivery_status, error_code, and error_message for a message,
// returning the previous delivery_status and the updated message. Transitions are monotonic:
// once a message is in a terminal state (delivered, undelivered, failed), non-terminal or empty
// statuses do not overwrite the stored status or error details. If no row exists for messageSID,
// it returns ("", nil, nil).
func (s *PGStore) UpdateVoiceMessageStatus(ctx context.Context, messageSID, status, errorCode, errorMessage string) (string, *model.VoiceMessage, error) {
	query := `UPDATE voice_messages vm
		SET delivery_status = CASE
				WHEN prev.prev_status IN ('delivered', 'undelivered', 'failed')
					AND $2 NOT IN ('delivered', 'undelivered', 'failed')
				THEN vm.delivery_status
				ELSE $2
			END,
			error_code = CASE
				WHEN prev.prev_status IN ('delivered', 'undelivered', 'failed')
					AND $2 NOT IN ('delivered', 'undelivered', 'failed')
				THEN vm.error_code
				ELSE $3
			END,
			error_message = CASE
				WHEN prev.prev_status IN ('delivered', 'undelivered', 'failed')
					AND $2 NOT IN ('delivered', 'undelivered', 'failed')
				THEN vm.error_message
				ELSE $4
			END
		FROM (
			SELECT message_sid, delivery_status AS prev_status
			FROM voice_messages
			WHERE message_sid = $1
			FOR UPDATE
		) prev
		WHERE vm.message_sid = prev.message_sid
		RETURNING prev.prev_status,
			vm.message_sid, vm.direction, vm.from_number, vm.to_number, vm.body,
			vm.media_urls, vm.related_call_id, vm.discord_delivered,
			vm.delivery_status, vm.error_code, vm.error_message, vm.created_at`

	var prevStatus string
	var m model.VoiceMessage
	var mediaRaw string
	var relCallID sql.NullString
	err := s.db.QueryRowContext(ctx, query, messageSID, status, errorCode, errorMessage).Scan(
		&prevStatus,
		&m.MessageSID, &m.Direction, &m.FromNumber, &m.ToNumber, &m.Body,
		&mediaRaw, &relCallID, &m.DiscordDelivered,
		&m.DeliveryStatus, &m.ErrorCode, &m.ErrorMessage, &m.CreatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil, nil
		}
		return "", nil, oops.In(errDomain).Wrapf(err, "store: update voice message status")
	}
	if err := populateVoiceMessageFields(&m, mediaRaw, relCallID); err != nil {
		return "", nil, err
	}
	return prevStatus, &m, nil
}

func populateVoiceMessageFields(m *model.VoiceMessage, mediaRaw string, relCallID sql.NullString) error {
	if relCallID.Valid {
		m.RelatedCallID = relCallID.String
	}
	if mediaRaw != "" {
		if err := json.Unmarshal([]byte(mediaRaw), &m.MediaURLs); err != nil {
			return oops.In(errDomain).Wrapf(err, "store: unmarshal media urls")
		}
	}
	if m.MediaURLs == nil {
		m.MediaURLs = []string{}
	}
	return nil
}

// ListVoiceMessages lists recent voice messages ordered by created_at DESC.
func (s *PGStore) ListVoiceMessages(ctx context.Context, limit int) ([]model.VoiceMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT message_sid, direction, from_number, to_number, body,
		media_urls, related_call_id, discord_delivered,
		delivery_status, error_code, error_message, created_at
		FROM voice_messages ORDER BY created_at DESC LIMIT $1`
	rows, err := s.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "store: query voice messages")
	}
	defer rows.Close()

	var msgs []model.VoiceMessage
	for rows.Next() {
		var m model.VoiceMessage
		var mediaRaw string
		var relCallID sql.NullString
		if err := rows.Scan(
			&m.MessageSID, &m.Direction, &m.FromNumber, &m.ToNumber, &m.Body,
			&mediaRaw, &relCallID, &m.DiscordDelivered,
			&m.DeliveryStatus, &m.ErrorCode, &m.ErrorMessage, &m.CreatedAt,
		); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "store: scan voice message")
		}
		if err := populateVoiceMessageFields(&m, mediaRaw, relCallID); err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "store: iterate voice messages")
	}
	return msgs, nil
}
