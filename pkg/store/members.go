package store

import (
	"context"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Team membership: who may sign in to a team, invitations and removal
// (docs/adr/0012-team-membership.md).

// Team roles, highest first (ADR 0052; auth.RolePermissions says what each may do). An owner
// is a team admin: only owners invite, remove and promote people. A person who reviews has
// TeamReviewer; RoleReviewer is an MCP client's role (agents.go).
const (
	RoleOwner    = "owner"
	RoleMember   = "member"
	TeamReviewer = "reviewer"
	TeamViewer   = "viewer"
)

// TeamRoles are the team roles, lowest first.
var TeamRoles = []string{TeamViewer, TeamReviewer, RoleMember, RoleOwner}

// ValidTeamRole reports whether role is a team role.
func ValidTeamRole(role string) bool { return slices.Contains(TeamRoles, role) }

// HigherTeamRole returns the higher of two team roles; "" is lower than any.
func HigherTeamRole(a, b string) string {
	if slices.Index(TeamRoles, b) > slices.Index(TeamRoles, a) {
		return b
	}
	return a
}

// InvitationTTL is how long a team invitation stays open.
const InvitationTTL = 14 * 24 * time.Hour

var (
	// ErrNotInvited is returned by Admit when a new person has no way in.
	ErrNotInvited = errors.New("not invited")
	// ErrLastOwner is returned when a change would leave the team without an owner.
	ErrLastOwner = errors.New("last owner")
	// ErrAlreadyMember is returned when inviting someone who is already in the team.
	ErrAlreadyMember = errors.New("already a member")
	// ErrInvalidEmail is returned for an address that is not a bare e-mail address.
	ErrInvalidEmail = errors.New("invalid e-mail address")
)

// NormalizeEmail returns the lower-case bare address or ErrInvalidEmail.
func NormalizeEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" || !strings.Contains(s, "@") || len(s) > 320 {
		return "", ErrInvalidEmail
	}
	return strings.ToLower(s), nil
}

// Admission says who may become a member at sign-in.
type Admission struct {
	// DomainAllowed: the person's verified e-mail domain may join without an invitation.
	DomainAllowed bool
}

// Admit signs a verified person in to team org: existing members keep their role; a new
// person joins as the first owner of an empty team, with an open invitation for their
// e-mail address (which is then accepted), or as a member when their domain is allowed.
// Anyone else gets ErrNotInvited and nothing is stored, not even the user row.
func (s *Store) Admit(ctx context.Context, org uuid.UUID, u User, a Admission) (User, string, error) {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return u, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize sign-ins to one team so "first member becomes owner" holds once.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE`, org); err != nil {
		return u, "", err
	}
	if u.ID, err = upsertSignIn(ctx, tx, u); err != nil {
		return u, "", err
	}
	var role string
	err = tx.QueryRow(ctx, `SELECT role FROM memberships WHERE org_id = $1 AND user_id = $2`, org, u.ID).Scan(&role)
	switch {
	case err == nil:
		return u, role, tx.Commit(ctx)
	case !errors.Is(err, pgx.ErrNoRows):
		return u, "", err
	}

	var empty bool
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM memberships WHERE org_id = $1)`, org).Scan(&empty); err != nil {
		return u, "", err
	}
	var invID uuid.UUID
	switch {
	case empty:
		role = RoleOwner
	case u.EmailVerified:
		err := tx.QueryRow(ctx, `SELECT id, role FROM team_invitations
			WHERE org_id = $1 AND email = $2 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()
			FOR UPDATE`, org, strings.ToLower(u.Email)).Scan(&invID, &role)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return u, "", err
		}
	}
	if role == "" && a.DomainAllowed && u.EmailVerified {
		role = RoleMember
	}
	if role == "" {
		return u, "", ErrNotInvited
	}
	if _, err := tx.Exec(ctx, `INSERT INTO memberships (org_id, user_id, role) VALUES ($1, $2, $3)`, org, u.ID, role); err != nil {
		return u, "", err
	}
	if invID != uuid.Nil {
		if _, err := tx.Exec(ctx, `UPDATE team_invitations SET accepted_at = now(), accepted_by = $2 WHERE id = $1`, invID, u.ID); err != nil {
			return u, "", err
		}
	}
	return u, role, tx.Commit(ctx)
}

// upsertSignIn stores the person who is signing in and returns their id.
func upsertSignIn(ctx context.Context, tx pgx.Tx, u User) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, email_verified, name, avatar_url, last_login_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (oidc_issuer, oidc_subject) DO UPDATE SET email = EXCLUDED.email, email_verified = EXCLUDED.email_verified,
			name = EXCLUDED.name, avatar_url = EXCLUDED.avatar_url, last_login_at = now()
		RETURNING id`, newID(), u.Issuer, u.Subject, u.Email, u.EmailVerified, u.Name, u.AvatarURL).Scan(&id)
	return id, err
}

// Member is a person in a team.
type Member struct {
	UserID    uuid.UUID
	Email     string
	Name      string
	AvatarURL string
	Role      string
	JoinedAt  time.Time
	LastLogin *time.Time
	// RolesConfirmed is when the identity provider last gave the person their role
	// (AdmitProvider); nil when it was given in Prova.
	RolesConfirmed *time.Time
	// Paused is set while the roles are unconfirmed for longer than Store.RolesMaxAge.
	Paused bool
}

// ListMembers returns the team's members, owners first.
func (s *Store) ListMembers(ctx context.Context, org uuid.UUID) ([]Member, error) {
	rows, err := s.PG.Query(ctx, `SELECT u.id, u.email, u.name, u.avatar_url, m.role, m.created_at, u.last_login_at, m.roles_confirmed_at, NOT `+rolesFresh("$2")+`
		FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.org_id = $1 ORDER BY m.role = 'owner' DESC, lower(u.email)`, org, s.RolesMaxAge)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.Email, &m.Name, &m.AvatarURL, &m.Role, &m.JoinedAt, &m.LastLogin, &m.RolesConfirmed, &m.Paused); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// lockOwners locks the team's owner rows so two concurrent changes cannot both remove the
// last owners, and returns how many there are.
func lockOwners(ctx context.Context, tx pgx.Tx, org uuid.UUID) (int, error) {
	rows, err := tx.Query(ctx, `SELECT user_id FROM memberships WHERE org_id = $1 AND role = 'owner' FOR UPDATE`, org)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	return n, rows.Err()
}

// SetMemberRole changes a member's role. Demoting the last owner returns ErrLastOwner.
func (s *Store) SetMemberRole(ctx context.Context, org, user uuid.UUID, role string) error {
	if !ValidTeamRole(role) {
		return errors.New("store: unknown role " + role)
	}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	owners, err := lockOwners(ctx, tx, org)
	if err != nil {
		return err
	}
	var current string
	if err := tx.QueryRow(ctx, `SELECT role FROM memberships WHERE org_id = $1 AND user_id = $2 FOR UPDATE`, org, user).Scan(&current); err != nil {
		return notFound(err)
	}
	if current == RoleOwner && role != RoleOwner && owners <= 1 {
		return ErrLastOwner
	}
	if _, err := tx.Exec(ctx, `UPDATE memberships SET role = $3 WHERE org_id = $1 AND user_id = $2`, org, user, role); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RemoveMember takes user out of team org and cuts every way they acted in it: their
// sessions in the team, the MCP clients they sponsor (and those clients' OAuth tokens), the
// API tokens they created and the invitations they sent. Removing the last owner returns
// ErrLastOwner.
func (s *Store) RemoveMember(ctx context.Context, org, user uuid.UUID) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	owners, err := lockOwners(ctx, tx, org)
	if err != nil {
		return err
	}
	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM memberships WHERE org_id = $1 AND user_id = $2 FOR UPDATE`, org, user).Scan(&role); err != nil {
		return notFound(err)
	}
	if role == RoleOwner && owners <= 1 {
		return ErrLastOwner
	}
	if err := removeMember(ctx, tx, org, user); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// removeMember deletes the membership and every way the person acted in the team, in tx.
func removeMember(ctx context.Context, tx pgx.Tx, org, user uuid.UUID) error {
	for _, q := range []string{
		`DELETE FROM memberships WHERE org_id = $1 AND user_id = $2`,
		`DELETE FROM sessions WHERE org_id = $1 AND user_id = $2`,
		`DELETE FROM app_members WHERE user_id = $2 AND app_id IN (SELECT id FROM apps WHERE org_id = $1)`,
		`DELETE FROM app_people WHERE user_id = $2 AND app_id IN (SELECT id FROM apps WHERE org_id = $1)`,
		`DELETE FROM proof_reviewers WHERE user_id = $2 AND proof_id IN (SELECT id FROM proofs WHERE org_id = $1)`,
		`UPDATE oauth_tokens SET revoked_at = now() WHERE revoked_at IS NULL
			AND agent_id IN (SELECT id FROM agents WHERE org_id = $1 AND sponsor_user_id = $2)`,
		`UPDATE agents SET revoked_at = now(), token_public_id = NULL, token_hash = NULL
			WHERE org_id = $1 AND sponsor_user_id = $2 AND revoked_at IS NULL`,
		`UPDATE api_tokens SET revoked_at = now() WHERE org_id = $1 AND created_by = $2 AND revoked_at IS NULL`,
		`UPDATE team_invitations SET revoked_at = now()
			WHERE org_id = $1 AND invited_by = $2 AND accepted_at IS NULL AND revoked_at IS NULL`,
	} {
		if _, err := tx.Exec(ctx, q, org, user); err != nil {
			return err
		}
	}
	return nil
}

// Invitation is an invitation to join a team, bound to one e-mail address.
type Invitation struct {
	ID        uuid.UUID
	Email     string
	Role      string
	InvitedBy string // e-mail address of the inviter, if known
	CreatedAt time.Time
	ExpiresAt time.Time
}

// CreateInvitation invites email to team org with role, replacing an open invitation for
// the same address. Inviting an existing member returns ErrAlreadyMember.
func (s *Store) CreateInvitation(ctx context.Context, org, inviter uuid.UUID, email, role string) (Invitation, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Invitation{}, err
	}
	if !ValidTeamRole(role) {
		return Invitation{}, errors.New("store: unknown role " + role)
	}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return Invitation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var member bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.org_id = $1 AND lower(u.email) = $2)`, org, email).Scan(&member); err != nil {
		return Invitation{}, err
	}
	if member {
		return Invitation{}, ErrAlreadyMember
	}
	if _, err := tx.Exec(ctx, `UPDATE team_invitations SET revoked_at = now()
		WHERE org_id = $1 AND email = $2 AND accepted_at IS NULL AND revoked_at IS NULL`, org, email); err != nil {
		return Invitation{}, err
	}
	var by *uuid.UUID
	if inviter != uuid.Nil {
		by = &inviter
	}
	inv := Invitation{ID: newID(), Email: email, Role: role}
	err = tx.QueryRow(ctx, `INSERT INTO team_invitations (id, org_id, email, role, invited_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6)) RETURNING created_at, expires_at`,
		inv.ID, org, email, role, by, InvitationTTL.Seconds()).Scan(&inv.CreatedAt, &inv.ExpiresAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Invitation{}, errors.New("store: concurrent invitation for " + email)
	}
	if err != nil {
		return Invitation{}, err
	}
	if inviter != uuid.Nil {
		_ = tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, inviter).Scan(&inv.InvitedBy)
	}
	return inv, tx.Commit(ctx)
}

// ListInvitations returns the team's open invitations, newest first.
func (s *Store) ListInvitations(ctx context.Context, org uuid.UUID) ([]Invitation, error) {
	rows, err := s.PG.Query(ctx, `SELECT i.id, i.email, i.role, coalesce(u.email, ''), i.created_at, i.expires_at
		FROM team_invitations i LEFT JOIN users u ON u.id = i.invited_by
		WHERE i.org_id = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
		ORDER BY i.created_at DESC`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invitation
	for rows.Next() {
		var i Invitation
		if err := rows.Scan(&i.ID, &i.Email, &i.Role, &i.InvitedBy, &i.CreatedAt, &i.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// RevokeInvitation revokes an open invitation of team org.
func (s *Store) RevokeInvitation(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `UPDATE team_invitations SET revoked_at = now()
		WHERE org_id = $1 AND id = $2 AND accepted_at IS NULL AND revoked_at IS NULL`, org, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
