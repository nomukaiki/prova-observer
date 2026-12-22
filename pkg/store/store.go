// Package store is Prova's Postgres data access. Every method that reads or writes team
// data takes the team (org) id and filters by it, so a caller can never reach another
// team's rows by guessing ids (ADR 0006).
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when a row does not exist in the caller's team.
var ErrNotFound = errors.New("not found")

// Store wraps the connection pool.
type Store struct {
	PG *pgxpool.Pool
	// RolesMaxAge pauses people whose roles the identity provider has not confirmed for this
	// long, with their MCP clients and API tokens (ADR 0053). Nothing is revoked: signing in
	// confirms the roles and ends the pause. 0 never pauses. auth.NewSessions sets it.
	RolesMaxAge time.Duration
}

// rolesFresh is the SQL condition that membership m is not paused; the arg placeholder takes
// RolesMaxAge. A membership the provider never confirmed is paused too.
func rolesFresh(arg string) string {
	return `(` + arg + `::interval = interval '0' OR COALESCE(m.roles_confirmed_at > now() - ` + arg + `::interval, false))`
}

// New returns a Store.
func New(pg *pgxpool.Pool) *Store { return &Store{PG: pg} }

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Org is a team.
type Org struct {
	ID        uuid.UUID
	Name      string
	Slug      string
	CreatedAt time.Time
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns a team name into a slug ("Acme Inc." -> "acme-inc").
func Slugify(name string) string {
	s := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	for len(s) < 3 {
		s += "-team"
		s = strings.TrimPrefix(s, "-")
	}
	return s
}

// EnsureDefaultOrg returns the only team of a single-team deployment, creating it with
// name when there is none.
func (s *Store) EnsureDefaultOrg(ctx context.Context, name string) (Org, error) {
	var o Org
	err := s.PG.QueryRow(ctx, `SELECT id, name, slug, created_at FROM organizations ORDER BY created_at LIMIT 1`).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt)
	if err == nil {
		return o, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return o, err
	}
	o = Org{ID: newID(), Name: name, Slug: Slugify(name)}
	err = s.PG.QueryRow(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, $2, $3)
		ON CONFLICT (slug) DO UPDATE SET slug = EXCLUDED.slug RETURNING id, name, slug, created_at`, o.ID, o.Name, o.Slug).
		Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt)
	return o, err
}

// GetOrg returns a team by id.
func (s *Store) GetOrg(ctx context.Context, id uuid.UUID) (Org, error) {
	var o Org
	err := s.PG.QueryRow(ctx, `SELECT id, name, slug, created_at FROM organizations WHERE id = $1`, id).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt)
	return o, notFound(err)
}

// User is a person signed in through OIDC.
type User struct {
	ID            uuid.UUID
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	AvatarURL     string
}

// UpsertUser creates or updates the user with (issuer, subject).
func (s *Store) UpsertUser(ctx context.Context, u User) (User, error) {
	err := s.PG.QueryRow(ctx, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, email_verified, name, avatar_url, last_login_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (oidc_issuer, oidc_subject) DO UPDATE SET email = EXCLUDED.email, email_verified = EXCLUDED.email_verified,
			name = EXCLUDED.name, avatar_url = EXCLUDED.avatar_url, last_login_at = now()
		RETURNING id`, newID(), u.Issuer, u.Subject, u.Email, u.EmailVerified, u.Name, u.AvatarURL).Scan(&u.ID)
	return u, err
}

// GetUser returns a user by id.
func (s *Store) GetUser(ctx context.Context, id uuid.UUID) (User, error) {
	var u User
	err := s.PG.QueryRow(ctx, `SELECT id, oidc_issuer, oidc_subject, email, email_verified, name, avatar_url FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Issuer, &u.Subject, &u.Email, &u.EmailVerified, &u.Name, &u.AvatarURL)
	return u, notFound(err)
}

// Role returns the user's role in the team, or "" when they are not a member or are paused
// (RolesMaxAge).
func (s *Store) Role(ctx context.Context, org, user uuid.UUID) (string, error) {
	var role string
	err := s.PG.QueryRow(ctx, `SELECT m.role FROM memberships m WHERE m.org_id = $1 AND m.user_id = $2 AND `+rolesFresh("$3"), org, user, s.RolesMaxAge).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// JoinOrg adds the user to the team: the first member becomes owner, later ones members.
// It returns the role. Only for open local development (auth.LocalSignIn); real sign-in
// goes through Admit, which needs an invitation.
func (s *Store) JoinOrg(ctx context.Context, org, user uuid.UUID) (string, error) {
	var role string
	err := s.PG.QueryRow(ctx, `INSERT INTO memberships (org_id, user_id, role)
		VALUES ($1, $2, CASE WHEN EXISTS (SELECT 1 FROM memberships WHERE org_id = $1) THEN 'member' ELSE 'owner' END)
		ON CONFLICT (org_id, user_id) DO UPDATE SET role = memberships.role RETURNING role`, org, user).Scan(&role)
	return role, err
}

// Session is a browser session.
type Session struct {
	UserID uuid.UUID
	OrgID  uuid.UUID
	CSRF   string
}

// CreateSession stores a session under the hash of its cookie value.
func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, sess Session, ttl time.Duration) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, org_id, csrf, expires_at) VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5))`,
		tokenHash, sess.UserID, sess.OrgID, sess.CSRF, ttl.Seconds())
	return err
}

// GetSession returns an unexpired session.
func (s *Store) GetSession(ctx context.Context, tokenHash []byte) (Session, error) {
	var sess Session
	err := s.PG.QueryRow(ctx, `SELECT user_id, org_id, csrf FROM sessions WHERE token_hash = $1 AND expires_at > now()`, tokenHash).
		Scan(&sess.UserID, &sess.OrgID, &sess.CSRF)
	return sess, notFound(err)
}

// DeleteSession signs a session out.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

// Audit records a change made by actor.
func (s *Store) Audit(ctx context.Context, org uuid.UUID, actorKind, actorID, action, target string, details map[string]any) {
	b, _ := json.Marshal(details)
	if details == nil {
		b = []byte("{}")
	}
	_, _ = s.PG.Exec(ctx, `INSERT INTO audit_log (org_id, actor_kind, actor_id, action, target, details) VALUES ($1, $2, $3, $4, $5, $6)`,
		org, actorKind, actorID, action, target, b)
}

// Cleanup removes expired sessions.
func (s *Store) Cleanup(ctx context.Context) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`)
	return err
}

func clampPage(n int32) int {
	switch {
	case n <= 0:
		return 50
	case n > 200:
		return 200
	}
	return int(n)
}

// SplitRepo parses "owner/name".
func SplitRepo(full string) (owner, name string, err error) {
	owner, name, ok := strings.Cut(strings.TrimSpace(full), "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("repository must be owner/name, got %q", full)
	}
	return owner, name, nil
}
