package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TeamMonitoring is a team's connection to Sancho (ADR 0042): when enabled, the MCP
// server reports the team's MCP usage to the Sancho collector at Endpoint.
type TeamMonitoring struct {
	Enabled      bool
	Endpoint     string
	TokenSealed  []byte
	TokenHint    string // the token's public prefix, shown in Settings
	IdentitySalt string
	UpdatedBy    string // name (or e-mail) of the admin who last changed it
	UpdatedAt    time.Time
}

// GetTeamMonitoring returns the team's Sancho connection, or ErrNotFound when it never had
// one.
func (s *Store) GetTeamMonitoring(ctx context.Context, org uuid.UUID) (TeamMonitoring, error) {
	var m TeamMonitoring
	err := s.PG.QueryRow(ctx, `SELECT t.enabled, t.endpoint, t.token_sealed, t.token_hint, t.identity_salt,
		COALESCE(NULLIF(u.name, ''), u.email, ''), t.updated_at
		FROM team_monitoring t LEFT JOIN users u ON u.id = t.updated_by WHERE t.org_id = $1`, org).
		Scan(&m.Enabled, &m.Endpoint, &m.TokenSealed, &m.TokenHint, &m.IdentitySalt, &m.UpdatedBy, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// SaveTeamMonitoring stores the team's Sancho connection. The identity salt of an existing
// connection is kept, so hashed ids stay stable when the token changes.
func (s *Store) SaveTeamMonitoring(ctx context.Context, org, by uuid.UUID, m TeamMonitoring) error {
	var editor *uuid.UUID
	if by != uuid.Nil {
		editor = &by
	}
	_, err := s.PG.Exec(ctx, `INSERT INTO team_monitoring (org_id, enabled, endpoint, token_sealed, token_hint, identity_salt, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (org_id) DO UPDATE SET enabled = EXCLUDED.enabled, endpoint = EXCLUDED.endpoint,
			token_sealed = EXCLUDED.token_sealed, token_hint = EXCLUDED.token_hint,
			updated_by = EXCLUDED.updated_by, updated_at = now()`,
		org, m.Enabled, m.Endpoint, m.TokenSealed, m.TokenHint, m.IdentitySalt, editor)
	return err
}

// DeleteTeamMonitoring forgets the team's Sancho connection.
func (s *Store) DeleteTeamMonitoring(ctx context.Context, org uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM team_monitoring WHERE org_id = $1`, org)
	return err
}
