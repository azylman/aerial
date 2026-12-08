package oauthbroker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/samber/oops"
)

const (
	// StatusActive indicates a connected OAuth2 provider with a usable token.
	StatusActive = "active"
	// StatusNeedsReauth indicates a permanent OAuth2 error requiring user re-authorization.
	StatusNeedsReauth = "needs_reauth"
	// MaxPendingPKCEStates caps concurrent pending PKCE flows per provider.
	MaxPendingPKCEStates = 20
)

var (
	// ErrNotFound is returned when an OAuth2 connection does not exist in Postgres.
	ErrNotFound = errors.New("oauth connection not found")
	// ErrInvalidPKCEState is returned when a callback state is missing, expired, or already consumed.
	ErrInvalidPKCEState = errors.New("invalid or expired pkce state")
	// ErrTooManyPKCEStates is returned when a provider already has MaxPendingPKCEStates pending.
	ErrTooManyPKCEStates = errors.New("too many pending pkce states for provider")
	// ErrNeedsReauth is returned when a provider requires manual re-authorization.
	ErrNeedsReauth = errors.New("oauth provider requires re-authorization")
)

// ConnectionKey uniquely identifies an OAuth2 connection by (provider, account).
type ConnectionKey struct {
	Provider string
	Account  string
}

// Connection represents a decrypted oauth_connections row.
type Connection struct {
	Provider        string
	Account         string
	AccessToken     string
	RefreshToken    string
	TokenType       string
	Scope           string
	ExpiresAt       *time.Time
	Status          string
	LastError       string
	AlertedAt       *time.Time
	LastRefreshedAt *time.Time
	UpdatedAt       time.Time
}

// ConnectionStatus holds non-secret metadata from oauth_connections.
type ConnectionStatus struct {
	Provider        string     `json:"provider"`
	Account         string     `json:"account"`
	Status          string     `json:"status"`
	Scope           string     `json:"scope,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	AlertedAt       *time.Time `json:"alerted_at,omitempty"`
	LastRefreshedAt *time.Time `json:"last_refreshed_at,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// RefreshUpdate describes the state transition inside WithLockedConnection.
type RefreshUpdate struct {
	NoChange     bool
	PermanentErr string
	AccessToken  string
	RefreshToken string
	TokenType    string
	Scope        string
	ExpiresAt    *time.Time
}

// LockedResult returns the committed connection state and whether an alert should fire.
type LockedResult struct {
	Connection  *Connection
	ShouldAlert bool
	Permanent   bool
}

// Store persists encrypted OAuth2 tokens and PKCE states in PostgreSQL.
type Store struct {
	pool   *pgxpool.Pool
	cipher *Cipher
}

// NewStore creates a Store backed by pool and cipher.
func NewStore(pool *pgxpool.Pool, cipher *Cipher) (*Store, error) {
	if pool == nil {
		return nil, oops.In(errDomain).New("pgx pool is nil")
	}
	if cipher == nil {
		return nil, oops.In(errDomain).New("cipher is nil")
	}
	return &Store{pool: pool, cipher: cipher}, nil
}

// GetConnection reads and decrypts a single oauth_connections row.
func (s *Store) GetConnection(ctx context.Context, provider, account string) (*Connection, error) {
	acc := normalizeAccount(account)
	var (
		accessEnc  []byte
		refreshEnc []byte
		conn       = Connection{Provider: provider, Account: acc}
	)
	err := s.pool.QueryRow(ctx, `
		SELECT access_token_enc, refresh_token_enc, token_type, scope,
		       expires_at, status, last_error, alerted_at, last_refreshed_at, updated_at
		FROM oauth_connections
		WHERE provider = $1 AND account = $2
	`, provider, acc).Scan(
		&accessEnc, &refreshEnc, &conn.TokenType, &conn.Scope,
		&conn.ExpiresAt, &conn.Status, &conn.LastError,
		&conn.AlertedAt, &conn.LastRefreshedAt, &conn.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "query oauth connection")
	}
	if err := s.decryptTokens(&conn, accessEnc, refreshEnc); err != nil {
		return nil, err
	}
	return &conn, nil
}

// ListConnectionStatuses returns non-secret metadata for all stored OAuth2 connections.
func (s *Store) ListConnectionStatuses(ctx context.Context) (map[ConnectionKey]ConnectionStatus, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT provider, account, status, scope, expires_at, last_error, alerted_at, last_refreshed_at, updated_at
		FROM oauth_connections
		ORDER BY provider, account
	`)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "list oauth connections")
	}
	defer rows.Close()

	out := make(map[ConnectionKey]ConnectionStatus)
	for rows.Next() {
		var cs ConnectionStatus
		if err := rows.Scan(
			&cs.Provider, &cs.Account, &cs.Status, &cs.Scope, &cs.ExpiresAt,
			&cs.LastError, &cs.AlertedAt, &cs.LastRefreshedAt, &cs.UpdatedAt,
		); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "scan oauth connection status")
		}
		cs.Account = normalizeAccount(cs.Account)
		out[ConnectionKey{Provider: cs.Provider, Account: cs.Account}] = cs
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "iterate oauth connection statuses")
	}
	return out, nil
}

// UpsertConnection encrypts tokens and inserts or replaces an active oauth_connections row.
func (s *Store) UpsertConnection(ctx context.Context, conn *Connection) error {
	acc := normalizeAccount(conn.Account)
	accessEnc, err := s.cipher.Encrypt(conn.AccessToken)
	if err != nil {
		return oops.In(errDomain).With("provider", conn.Provider).With("account", acc).Wrapf(err, "encrypt access token")
	}
	var refreshEnc []byte
	if conn.RefreshToken != "" {
		refreshEnc, err = s.cipher.Encrypt(conn.RefreshToken)
		if err != nil {
			return oops.In(errDomain).With("provider", conn.Provider).With("account", acc).Wrapf(err, "encrypt refresh token")
		}
	}
	tokenType := conn.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO oauth_connections (
			provider, account, access_token_enc, refresh_token_enc, token_type, scope,
			expires_at, status, last_error, alerted_at, last_refreshed_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'active', '', NULL, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT (provider, account) DO UPDATE SET
			access_token_enc  = EXCLUDED.access_token_enc,
			refresh_token_enc = COALESCE(EXCLUDED.refresh_token_enc, oauth_connections.refresh_token_enc),
			token_type        = EXCLUDED.token_type,
			scope             = EXCLUDED.scope,
			expires_at        = EXCLUDED.expires_at,
			status            = 'active',
			last_error        = '',
			alerted_at        = NULL,
			last_refreshed_at = CURRENT_TIMESTAMP,
			updated_at        = CURRENT_TIMESTAMP
	`, conn.Provider, acc, accessEnc, refreshEnc, tokenType, conn.Scope, conn.ExpiresAt)
	if err != nil {
		return oops.In(errDomain).With("provider", conn.Provider).With("account", acc).Wrapf(err, "upsert oauth connection")
	}
	return nil
}

// CreatePKCEState prunes expired PKCE states, enforces maxPending per provider,
// and stores an encrypted code_verifier for state.
func (s *Store) CreatePKCEState(ctx context.Context, provider, account, state, verifier string, expiresAt time.Time, maxPending int) error {
	acc := normalizeAccount(account)
	if maxPending <= 0 {
		maxPending = MaxPendingPKCEStates
	}
	verifierEnc, err := s.cipher.Encrypt(verifier)
	if err != nil {
		return oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "encrypt pkce verifier")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "begin pkce state tx")
	}
	defer rollbackTx(ctx, tx)

	if _, err := tx.Exec(ctx, `DELETE FROM oauth_pkce_states WHERE expires_at <= CURRENT_TIMESTAMP`); err != nil {
		return oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "prune expired pkce states")
	}

	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM oauth_pkce_states WHERE provider = $1`, provider).Scan(&count); err != nil {
		return oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "count pending pkce states")
	}
	if count >= maxPending {
		return ErrTooManyPKCEStates
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO oauth_pkce_states (state, provider, account, code_verifier_enc, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, state, provider, acc, verifierEnc, expiresAt); err != nil {
		return oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "insert pkce state")
	}

	if err := tx.Commit(ctx); err != nil {
		return oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "commit pkce state tx")
	}
	return nil
}

// ConsumePKCEState atomically deletes an unexpired PKCE state and returns its account and decrypted code_verifier.
func (s *Store) ConsumePKCEState(ctx context.Context, provider, state string) (string, string, error) {
	var (
		account     string
		verifierEnc []byte
	)
	err := s.pool.QueryRow(ctx, `
		DELETE FROM oauth_pkce_states
		WHERE state = $1 AND provider = $2 AND expires_at > CURRENT_TIMESTAMP
		RETURNING account, code_verifier_enc
	`, state, provider).Scan(&account, &verifierEnc)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", ErrInvalidPKCEState
		}
		return "", "", oops.In(errDomain).With("provider", provider).Wrapf(err, "consume pkce state")
	}
	verifier, err := s.cipher.Decrypt(verifierEnc)
	if err != nil {
		return "", "", oops.In(errDomain).With("provider", provider).With("account", account).Wrapf(err, "decrypt pkce verifier")
	}
	return normalizeAccount(account), verifier, nil
}

// WithLockedConnection serializes refresh operations for (provider, account) using a single
// Postgres transaction with SELECT ... FOR UPDATE. Transient errors returned by fn
// roll back the transaction without mutating refresh_token_enc or status.
func (s *Store) WithLockedConnection(
	ctx context.Context,
	provider string,
	account string,
	fn func(ctx context.Context, conn *Connection) (*RefreshUpdate, error),
) (*LockedResult, error) {
	acc := normalizeAccount(account)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "begin refresh tx")
	}
	// Roll back with a fresh detached timeout context so early-return paths
	// (including caller cancellation during lock wait) can still clean up.
	defer func() {
		rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer rbCancel()
		rollbackTx(rbCtx, tx)
	}()

	var (
		accessEnc  []byte
		refreshEnc []byte
		conn       = Connection{Provider: provider, Account: acc}
	)
	err = tx.QueryRow(ctx, `
		SELECT access_token_enc, refresh_token_enc, token_type, scope,
		       expires_at, status, last_error, alerted_at, last_refreshed_at, updated_at
		FROM oauth_connections
		WHERE provider = $1 AND account = $2
		FOR UPDATE
	`, provider, acc).Scan(
		&accessEnc, &refreshEnc, &conn.TokenType, &conn.Scope,
		&conn.ExpiresAt, &conn.Status, &conn.LastError,
		&conn.AlertedAt, &conn.LastRefreshedAt, &conn.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "lock oauth connection")
	}
	if err = s.decryptTokens(&conn, accessEnc, refreshEnc); err != nil {
		return nil, err
	}

	// Start the 25s detached budget only after acquiring the row lock so lock
	// wait time does not eat into the token refresh and commit deadline.
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer cancel()

	upd, err := fn(opCtx, &conn)
	if err != nil {
		return nil, err
	}

	if upd.NoChange {
		if err = tx.Commit(opCtx); err != nil {
			return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "commit unchanged refresh tx")
		}
		return &LockedResult{Connection: &conn}, nil
	}

	if upd.PermanentErr != "" {
		shouldAlert := conn.AlertedAt == nil
		_, err = tx.Exec(opCtx, `
			UPDATE oauth_connections
			SET status     = 'needs_reauth',
			    last_error = $3,
			    alerted_at = COALESCE(alerted_at, CURRENT_TIMESTAMP),
			    updated_at = CURRENT_TIMESTAMP
			WHERE provider = $1 AND account = $2
		`, provider, acc, upd.PermanentErr)
		if err != nil {
			return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "mark oauth connection needs_reauth")
		}
		if err = tx.Commit(opCtx); err != nil {
			return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "commit needs_reauth tx")
		}
		conn.Status = StatusNeedsReauth
		conn.LastError = upd.PermanentErr
		return &LockedResult{Connection: &conn, ShouldAlert: shouldAlert, Permanent: true}, nil
	}

	newAccessEnc, err := s.cipher.Encrypt(upd.AccessToken)
	if err != nil {
		return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "encrypt refreshed access token")
	}
	newRefreshEnc := refreshEnc
	if upd.RefreshToken != "" {
		newRefreshEnc, err = s.cipher.Encrypt(upd.RefreshToken)
		if err != nil {
			return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "encrypt rotated refresh token")
		}
		conn.RefreshToken = upd.RefreshToken
	}
	tokenType := upd.TokenType
	if tokenType == "" {
		tokenType = conn.TokenType
	}
	if tokenType == "" {
		tokenType = "Bearer"
	}
	scope := upd.Scope
	if scope == "" {
		scope = conn.Scope
	}

	_, err = tx.Exec(opCtx, `
		UPDATE oauth_connections
		SET access_token_enc  = $3,
		    refresh_token_enc = $4,
		    token_type        = $5,
		    scope             = $6,
		    expires_at        = $7,
		    status            = 'active',
		    last_error        = '',
		    alerted_at        = NULL,
		    last_refreshed_at = CURRENT_TIMESTAMP,
		    updated_at        = CURRENT_TIMESTAMP
		WHERE provider = $1 AND account = $2
	`, provider, acc, newAccessEnc, newRefreshEnc, tokenType, scope, upd.ExpiresAt)
	if err != nil {
		return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "update refreshed oauth connection")
	}
	if err = tx.Commit(opCtx); err != nil {
		return nil, oops.In(errDomain).With("provider", provider).With("account", acc).Wrapf(err, "commit refreshed oauth connection")
	}

	conn.AccessToken = upd.AccessToken
	conn.TokenType = tokenType
	conn.Scope = scope
	conn.ExpiresAt = upd.ExpiresAt
	conn.Status = StatusActive
	conn.LastError = ""
	conn.AlertedAt = nil
	return &LockedResult{Connection: &conn}, nil
}

func (s *Store) decryptTokens(conn *Connection, accessEnc, refreshEnc []byte) error {
	access, err := s.cipher.Decrypt(accessEnc)
	if err != nil {
		return oops.In(errDomain).With("provider", conn.Provider).Wrapf(err, "decrypt access token")
	}
	conn.AccessToken = access
	if len(refreshEnc) > 0 {
		refresh, err := s.cipher.Decrypt(refreshEnc)
		if err != nil {
			return oops.In(errDomain).With("provider", conn.Provider).Wrapf(err, "decrypt refresh token")
		}
		conn.RefreshToken = refresh
	}
	return nil
}

func rollbackTx(ctx context.Context, tx pgx.Tx) {
	if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		slog.Warn("oauthbroker: rollback tx failed", "error", err)
	}
}
