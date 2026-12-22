package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// APIToken is a long-lived token for CI systems without OIDC.
type APIToken struct {
	ID           uuid.UUID
	OrgID        uuid.UUID
	Name         string
	PublicID     string
	SecretHash   []byte
	Scopes       []string
	Repositories []string // owner/name
	CreatedAt    time.Time
	ExpiresAt    time.Time
	LastUsedAt   *time.Time
	RevokedAt    *time.Time
	// CreatedBy is the person it acts for; uuid.Nil when the operator made it.
	CreatedBy uuid.UUID
}

// CreateAPIToken stores a token. Repositories are created when missing.
func (s *Store) CreateAPIToken(ctx context.Context, t APIToken, createdBy uuid.UUID) (APIToken, error) {
	t.ID = newID()
	var repoIDs []uuid.UUID
	for _, full := range t.Repositories {
		owner, name, err := SplitRepo(full)
		if err != nil {
			return t, err
		}
		r, err := s.EnsureRepository(ctx, t.OrgID, owner, name)
		if err != nil {
			return t, err
		}
		repoIDs = append(repoIDs, r.ID)
	}
	if repoIDs == nil {
		repoIDs = []uuid.UUID{}
	}
	var cb *uuid.UUID
	if createdBy != uuid.Nil {
		cb = &createdBy
	}
	_, err := s.PG.Exec(ctx, `INSERT INTO api_tokens (id, org_id, name, public_id, secret_hash, scopes, repository_ids, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, t.ID, t.OrgID, t.Name, t.PublicID, t.SecretHash, t.Scopes, repoIDs, cb, t.ExpiresAt)
	if err != nil {
		return t, err
	}
	return s.getAPIToken(ctx, `t.id = $1`, t.ID)
}

const apiTokenCols = `t.id, t.org_id, t.name, t.public_id, t.secret_hash, t.scopes,
	COALESCE((SELECT array_agg(r.owner || '/' || r.name ORDER BY r.owner, r.name) FROM repositories r WHERE r.id = ANY(t.repository_ids)), '{}'),
	t.created_at, t.expires_at, t.last_used_at, t.revoked_at,
	COALESCE(t.created_by, '00000000-0000-0000-0000-000000000000')`

func scanAPIToken(row pgx.Row) (APIToken, error) {
	var t APIToken
	err := row.Scan(&t.ID, &t.OrgID, &t.Name, &t.PublicID, &t.SecretHash, &t.Scopes, &t.Repositories, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt, &t.CreatedBy)
	return t, notFound(err)
}

func (s *Store) getAPIToken(ctx context.Context, cond string, args ...any) (APIToken, error) {
	return scanAPIToken(s.PG.QueryRow(ctx, `SELECT `+apiTokenCols+` FROM api_tokens t WHERE `+cond, args...))
}

// GetAPIToken returns an unrevoked token of the team.
func (s *Store) GetAPIToken(ctx context.Context, org, id uuid.UUID) (APIToken, error) {
	return s.getAPIToken(ctx, `t.org_id = $1 AND t.id = $2 AND t.revoked_at IS NULL`, org, id)
}

// APITokenByPublicID returns an active (unrevoked, unexpired) token and records its use.
func (s *Store) APITokenByPublicID(ctx context.Context, publicID string) (APIToken, error) {
	t, err := s.getAPIToken(ctx, `t.public_id = $1 AND t.revoked_at IS NULL AND t.expires_at > now()`, publicID)
	if err == nil && (t.LastUsedAt == nil || time.Since(*t.LastUsedAt) > time.Minute) {
		_, _ = s.PG.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, t.ID)
	}
	return t, err
}

// ListAPITokens lists the team's tokens, newest first.
func (s *Store) ListAPITokens(ctx context.Context, org uuid.UUID) ([]APIToken, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+apiTokenCols+` FROM api_tokens t WHERE t.org_id = $1 AND t.revoked_at IS NULL ORDER BY t.created_at DESC`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		t, err := scanAPIToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeAPIToken revokes a token of the team.
func (s *Store) RevokeAPIToken(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE org_id = $1 AND id = $2 AND revoked_at IS NULL`, org, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// TrustPolicy accepts OIDC tokens from a CI issuer.
type TrustPolicy struct {
	ID           uuid.UUID
	OrgID        uuid.UUID
	Issuer       string
	Audience     string
	Repositories []string
	RefPattern   string
	Scopes       []string
	CreatedAt    time.Time
}

const policyCols = `id, org_id, issuer, audience, repositories, ref_pattern, scopes, created_at`

func scanPolicy(row pgx.Row) (TrustPolicy, error) {
	var p TrustPolicy
	err := row.Scan(&p.ID, &p.OrgID, &p.Issuer, &p.Audience, &p.Repositories, &p.RefPattern, &p.Scopes, &p.CreatedAt)
	return p, notFound(err)
}

// CreateTrustPolicy stores a policy.
func (s *Store) CreateTrustPolicy(ctx context.Context, p TrustPolicy) (TrustPolicy, error) {
	p.ID = newID()
	return scanPolicy(s.PG.QueryRow(ctx, `INSERT INTO trust_policies (id, org_id, issuer, audience, repositories, ref_pattern, scopes)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+policyCols, p.ID, p.OrgID, p.Issuer, p.Audience, p.Repositories, p.RefPattern, p.Scopes))
}

// ListTrustPolicies lists the team's policies; org uuid.Nil lists every team's (used to
// match incoming CI tokens).
func (s *Store) ListTrustPolicies(ctx context.Context, org uuid.UUID) ([]TrustPolicy, error) {
	q := `SELECT ` + policyCols + ` FROM trust_policies`
	var args []any
	if org != uuid.Nil {
		q += ` WHERE org_id = $1`
		args = append(args, org)
	}
	rows, err := s.PG.Query(ctx, q+` ORDER BY created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrustPolicy
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteTrustPolicy deletes a policy of the team.
func (s *Store) DeleteTrustPolicy(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `DELETE FROM trust_policies WHERE org_id = $1 AND id = $2`, org, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
