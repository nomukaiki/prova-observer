package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// These methods serve distributions that host many teams on one deployment (prova-cloud).
// The single-team engine itself only uses EnsureDefaultOrg, RenameOrg, and members.go for
// sign-in.

// ErrSlugTaken is returned by CreateOrg when another team already has the slug.
var ErrSlugTaken = errors.New("slug taken")

// GetOrgBySlug returns a team by its slug.
func (s *Store) GetOrgBySlug(ctx context.Context, slug string) (Org, error) {
	var o Org
	err := s.PG.QueryRow(ctx, `SELECT id, name, slug, created_at FROM organizations WHERE slug = $1`, slug).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt)
	return o, notFound(err)
}

// CreateOrg creates a team with owner as its owner. The slug must match the organizations
// check constraint; a slug already in use returns ErrSlugTaken.
func (s *Store) CreateOrg(ctx context.Context, name, slug string, owner uuid.UUID) (Org, error) {
	o := Org{ID: newID(), Name: name, Slug: slug}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return o, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	err = tx.QueryRow(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, $2, $3) RETURNING created_at`, o.ID, o.Name, o.Slug).Scan(&o.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return o, ErrSlugTaken
	}
	if err != nil {
		return o, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO memberships (org_id, user_id, role) VALUES ($1, $2, 'owner')`, o.ID, owner); err != nil {
		return o, err
	}
	return o, tx.Commit(ctx)
}

// RenameOrg changes a team's name.
func (s *Store) RenameOrg(ctx context.Context, id uuid.UUID, name string) error {
	tag, err := s.PG.Exec(ctx, `UPDATE organizations SET name = $2 WHERE id = $1`, id, name)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// AddMember adds the user to the team with role (owner or member). An existing membership
// keeps its role. It returns the role the user has.
func (s *Store) AddMember(ctx context.Context, org, user uuid.UUID, role string) (string, error) {
	err := s.PG.QueryRow(ctx, `INSERT INTO memberships (org_id, user_id, role) VALUES ($1, $2, $3)
		ON CONFLICT (org_id, user_id) DO UPDATE SET role = memberships.role RETURNING role`, org, user, role).Scan(&role)
	return role, err
}

// Membership is one of a user's teams.
type Membership struct {
	Org      Org
	Role     string
	JoinedAt time.Time
}

// ListUserOrgs returns the user's teams, by name.
func (s *Store) ListUserOrgs(ctx context.Context, user uuid.UUID) ([]Membership, error) {
	rows, err := s.PG.Query(ctx, `SELECT o.id, o.name, o.slug, o.created_at, m.role, m.created_at
		FROM memberships m JOIN organizations o ON o.id = m.org_id WHERE m.user_id = $1 ORDER BY lower(o.name), o.slug`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Membership
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.Org.ID, &m.Org.Name, &m.Org.Slug, &m.Org.CreatedAt, &m.Role, &m.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteUserSessions signs the user out of every team.
func (s *Store) DeleteUserSessions(ctx context.Context, user uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, user)
	return err
}

// JobPurgeTeamObjects deletes the stored evidence objects of a deleted team (payload
// TeamObjects).
const JobPurgeTeamObjects = "purge_team_objects"

// TeamObjects is the payload of JobPurgeTeamObjects.
type TeamObjects struct {
	OrgID uuid.UUID `json:"org_id"`
}

// DeleteOrg deletes a team for good with everything it owns (every team table cascades
// from organizations) and queues the deletion of its stored objects in the same
// transaction, so the objects go only if the team did.
func (s *Store) DeleteOrg(ctx context.Context, id uuid.UUID) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	b, err := json.Marshal(TeamObjects{OrgID: id})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO jobs (kind, key, payload) VALUES ($1, $2, $3)
		ON CONFLICT (kind, key) DO UPDATE SET payload = EXCLUDED.payload, run_at = now(), attempts = 0`,
		JobPurgeTeamObjects, id.String(), b); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// TeamContents is what deleting a team removes, for the confirmation.
type TeamContents struct {
	Proofs, Apps, EvidenceBytes                 int64
	People, MCPClients, APITokens, Repositories int32
	GitHubAccounts                              []string
	SlackWorkspace                              string
}

// TeamContents counts what the team owns.
func (s *Store) TeamContents(ctx context.Context, org uuid.UUID) (TeamContents, error) {
	var c TeamContents
	err := s.PG.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM proofs WHERE org_id = $1),
		(SELECT count(*) FROM apps WHERE org_id = $1),
		(SELECT coalesce(sum(size_bytes), 0)::bigint FROM evidence WHERE org_id = $1),
		(SELECT count(*) FROM memberships WHERE org_id = $1)::int,
		(SELECT count(*) FROM agents WHERE org_id = $1 AND revoked_at IS NULL)::int,
		(SELECT count(*) FROM api_tokens WHERE org_id = $1 AND revoked_at IS NULL AND expires_at > now())::int,
		(SELECT count(*) FROM repositories WHERE org_id = $1)::int,
		coalesce((SELECT array_agg(account_login ORDER BY account_login) FROM github_installations WHERE org_id = $1), '{}'),
		coalesce((SELECT team_name FROM slack_workspaces WHERE org_id = $1), '')`, org).
		Scan(&c.Proofs, &c.Apps, &c.EvidenceBytes, &c.People, &c.MCPClients, &c.APITokens, &c.Repositories, &c.GitHubAccounts, &c.SlackWorkspace)
	return c, err
}
