package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// TrustedIssuer is a Claude organization whose identity assertions sign the team's
// members in to Prova from Claude without the OAuth consent screen (ADR 0040).
type TrustedIssuer struct {
	Issuer    string
	CreatedBy string // name (or e-mail) of the admin who added it, "" when unknown
	CreatedAt time.Time
}

// ErrTooManyIssuers is returned when a team already trusts the most issuers allowed.
var ErrTooManyIssuers = errors.New("too many trusted issuers")

// MaxTrustedIssuers is how many issuers one team can trust.
const MaxTrustedIssuers = 20

// ListTrustedIssuers returns the team's trusted issuers, oldest first.
func (s *Store) ListTrustedIssuers(ctx context.Context, org uuid.UUID) ([]TrustedIssuer, error) {
	rows, err := s.PG.Query(ctx, `SELECT t.issuer, COALESCE(NULLIF(u.name, ''), u.email, ''), t.created_at FROM oauth_trusted_issuers t
		LEFT JOIN users u ON u.id = t.created_by WHERE t.org_id = $1 ORDER BY t.created_at, t.issuer`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrustedIssuer
	for rows.Next() {
		var t TrustedIssuer
		if err := rows.Scan(&t.Issuer, &t.CreatedBy, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AddTrustedIssuer trusts issuer for the team. Adding one that is already trusted does
// nothing.
func (s *Store) AddTrustedIssuer(ctx context.Context, org, by uuid.UUID, issuer string) error {
	var creator *uuid.UUID
	if by != uuid.Nil {
		creator = &by
	}
	tag, err := s.PG.Exec(ctx, `INSERT INTO oauth_trusted_issuers (org_id, issuer, created_by)
		SELECT $1, $2, $3 WHERE (SELECT count(*) FROM oauth_trusted_issuers WHERE org_id = $1) < $4
		ON CONFLICT DO NOTHING`, org, issuer, creator, MaxTrustedIssuers)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		trusted, err := s.IsTrustedIssuer(ctx, org, issuer)
		if err != nil {
			return err
		}
		if !trusted {
			return ErrTooManyIssuers
		}
	}
	return nil
}

// RemoveTrustedIssuer stops trusting issuer. Access tokens it already led to stay valid
// until they expire (an hour).
func (s *Store) RemoveTrustedIssuer(ctx context.Context, org uuid.UUID, issuer string) error {
	tag, err := s.PG.Exec(ctx, `DELETE FROM oauth_trusted_issuers WHERE org_id = $1 AND issuer = $2`, org, issuer)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// IsTrustedIssuer reports whether the team trusts issuer (an exact match).
func (s *Store) IsTrustedIssuer(ctx context.Context, org uuid.UUID, issuer string) (bool, error) {
	var ok bool
	err := s.PG.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM oauth_trusted_issuers WHERE org_id = $1 AND issuer = $2)`, org, issuer).Scan(&ok)
	return ok, err
}

// MemberByEmail returns the team member with this e-mail address (whole address, letter
// case ignored) and whether Prova has verified that address. ErrNotFound when no member
// has it.
func (s *Store) MemberByEmail(ctx context.Context, org uuid.UUID, email string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	var verified bool
	// Several accounts can share an address (one per sign-in provider): prefer a verified one.
	err := s.PG.QueryRow(ctx, `SELECT u.id, u.email_verified FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.org_id = $1 AND lower(u.email) = lower($2)
		ORDER BY u.email_verified DESC, u.last_login_at DESC NULLS LAST LIMIT 1`, org, email).Scan(&id, &verified)
	return id, verified, notFound(err)
}
