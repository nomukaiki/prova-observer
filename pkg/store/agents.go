package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Agent is an MCP client acting for its sponsor.
type Agent struct {
	ID            uuid.UUID
	OrgID         uuid.UUID
	SponsorUserID uuid.UUID
	SponsorEmail  string
	SponsorName   string // the sponsor's display name, "" when unknown
	Name          string
	Source        string // token or oauth
	ClientID      string
	CreatedAt     time.Time
	LastSeenAt    *time.Time
	RevokedAt     *time.Time
	// Roles say what the client may do: RoleBuilder and/or RoleReviewer (ADR 0043).
	Roles []string
}

// Agent roles (ADR 0043).
const (
	// RoleBuilder creates proofs and evidence.
	RoleBuilder = "builder"
	// RoleReviewer reviews proofs other clients created.
	RoleReviewer = "reviewer"
)

// HasRole reports whether the agent has role.
func (a Agent) HasRole(role string) bool { return slices.Contains(a.Roles, role) }

const agentCols = `a.id, a.org_id, COALESCE(a.sponsor_user_id, '00000000-0000-0000-0000-000000000000'), COALESCE(u.email, ''), COALESCE(u.name, ''), a.name, a.source, a.client_id, a.created_at, a.last_seen_at, a.revoked_at, a.roles`

func scanAgent(row pgx.Row) (Agent, error) {
	var a Agent
	err := row.Scan(&a.ID, &a.OrgID, &a.SponsorUserID, &a.SponsorEmail, &a.SponsorName, &a.Name, &a.Source, &a.ClientID, &a.CreatedAt, &a.LastSeenAt, &a.RevokedAt, &a.Roles)
	return a, notFound(err)
}

// CreateTokenAgent adds an agent from "Add MCP client" with a hashed token.
func (s *Store) CreateTokenAgent(ctx context.Context, org, sponsor uuid.UUID, name, publicID string, secretHash []byte, roles []string) (Agent, error) {
	id := newID()
	if len(roles) == 0 {
		roles = []string{RoleBuilder}
	}
	var sp *uuid.UUID
	if sponsor != uuid.Nil {
		sp = &sponsor
	}
	if _, err := s.PG.Exec(ctx, `INSERT INTO agents (id, org_id, sponsor_user_id, name, source, token_public_id, token_hash, roles) VALUES ($1, $2, $3, $4, 'token', $5, $6, $7)`,
		id, org, sp, name, publicID, secretHash, roles); err != nil {
		return Agent{}, err
	}
	return s.GetAgent(ctx, org, id)
}

// EnsureOAuthAgent returns the active OAuth agent of (sponsor, client), creating it.
func (s *Store) EnsureOAuthAgent(ctx context.Context, org, sponsor uuid.UUID, clientID, name string) (Agent, error) {
	a, err := scanAgent(s.PG.QueryRow(ctx, `SELECT `+agentCols+` FROM agents a LEFT JOIN users u ON u.id = a.sponsor_user_id
		WHERE a.org_id = $1 AND a.sponsor_user_id = $2 AND a.client_id = $3 AND a.source = 'oauth' AND a.revoked_at IS NULL`, org, sponsor, clientID))
	if err == nil {
		if a.Name != name && name != "" {
			_, _ = s.PG.Exec(ctx, `UPDATE agents SET name = $2 WHERE id = $1`, a.ID, name)
			a.Name = name
		}
		return a, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return a, err
	}
	if name == "" {
		name = "MCP client"
	}
	id := newID()
	if _, err := s.PG.Exec(ctx, `INSERT INTO agents (id, org_id, sponsor_user_id, name, source, client_id) VALUES ($1, $2, $3, $4, 'oauth', $5)
		ON CONFLICT DO NOTHING`, id, org, sponsor, name, clientID); err != nil {
		return Agent{}, err
	}
	return scanAgent(s.PG.QueryRow(ctx, `SELECT `+agentCols+` FROM agents a LEFT JOIN users u ON u.id = a.sponsor_user_id
		WHERE a.org_id = $1 AND a.sponsor_user_id = $2 AND a.client_id = $3 AND a.source = 'oauth' AND a.revoked_at IS NULL`, org, sponsor, clientID))
}

// GetAgent returns an agent of the team.
func (s *Store) GetAgent(ctx context.Context, org, id uuid.UUID) (Agent, error) {
	return scanAgent(s.PG.QueryRow(ctx, `SELECT `+agentCols+` FROM agents a LEFT JOIN users u ON u.id = a.sponsor_user_id WHERE a.org_id = $1 AND a.id = $2`, org, id))
}

// ActiveAgent returns an unrevoked agent whose sponsor (if any) is still a team member and
// not paused (RolesMaxAge).
// It also records that the agent was seen.
func (s *Store) ActiveAgent(ctx context.Context, id uuid.UUID) (Agent, error) {
	a, err := scanAgent(s.PG.QueryRow(ctx, `SELECT `+agentCols+` FROM agents a LEFT JOIN users u ON u.id = a.sponsor_user_id
		WHERE a.id = $1 AND a.revoked_at IS NULL
		AND (a.sponsor_user_id IS NULL OR EXISTS (SELECT 1 FROM memberships m WHERE m.org_id = a.org_id AND m.user_id = a.sponsor_user_id AND `+rolesFresh("$2")+`))`, id, s.RolesMaxAge))
	if err == nil && (a.LastSeenAt == nil || time.Since(*a.LastSeenAt) > time.Minute) {
		_, _ = s.PG.Exec(ctx, `UPDATE agents SET last_seen_at = now() WHERE id = $1`, id)
	}
	return a, err
}

// AgentByToken resolves an agent token's public id and returns the agent and its hash.
func (s *Store) AgentByToken(ctx context.Context, publicID string) (uuid.UUID, []byte, error) {
	var id uuid.UUID
	var hash []byte
	err := s.PG.QueryRow(ctx, `SELECT id, token_hash FROM agents WHERE token_public_id = $1 AND revoked_at IS NULL`, publicID).Scan(&id, &hash)
	return id, hash, notFound(err)
}

// ListAgents lists the team's agents, newest first.
func (s *Store) ListAgents(ctx context.Context, org uuid.UUID) ([]Agent, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+agentCols+` FROM agents a LEFT JOIN users u ON u.id = a.sponsor_user_id WHERE a.org_id = $1 ORDER BY a.created_at DESC`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RotateAgentToken replaces a token agent's credentials.
func (s *Store) RotateAgentToken(ctx context.Context, org, id uuid.UUID, publicID string, secretHash []byte) error {
	tag, err := s.PG.Exec(ctx, `UPDATE agents SET token_public_id = $3, token_hash = $4 WHERE org_id = $1 AND id = $2 AND source = 'token' AND revoked_at IS NULL`,
		org, id, publicID, secretHash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// RevokeAgent revokes an agent and every OAuth token issued to it.
func (s *Store) RevokeAgent(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `UPDATE agents SET revoked_at = now(), token_public_id = NULL, token_hash = NULL WHERE org_id = $1 AND id = $2 AND revoked_at IS NULL`, org, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	_, err = s.PG.Exec(ctx, `UPDATE oauth_tokens SET revoked_at = now() WHERE agent_id = $1 AND revoked_at IS NULL`, id)
	return err
}

// SetAgentRoles replaces an unrevoked agent's roles (at least one of RoleBuilder and
// RoleReviewer).
func (s *Store) SetAgentRoles(ctx context.Context, org, id uuid.UUID, roles []string) error {
	tag, err := s.PG.Exec(ctx, `UPDATE agents SET roles = $3 WHERE org_id = $1 AND id = $2 AND revoked_at IS NULL`, org, id, roles)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
