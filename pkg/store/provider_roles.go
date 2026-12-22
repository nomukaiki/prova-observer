package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Roles from the identity provider (docs/adr/0050-identity-provider-roles.md).

// Sources of an application role (app_members.source).
const (
	AppRoleManual   = "manual" // added in Prova
	AppRoleProvider = "oidc"   // mapped from the identity provider at sign-in
)

// ErrNoProviderRole is returned by AdmitProvider when the identity provider gives the
// person no role in the team.
var ErrNoProviderRole = errors.New("no role from the identity provider")

// ProviderRoles is what the identity provider says a person may do.
type ProviderRoles struct {
	// TeamRole is RoleOwner, RoleMember or "" (not in the team).
	TeamRole string
	// Apps maps application names to AppViewer or AppEditor.
	Apps map[string]string
}

// ProviderSync says what AdmitProvider changed.
type ProviderSync struct {
	// PreviousRole is the role before this sign-in, "" for a new member.
	PreviousRole string
	// NoOwner: this sign-in lowered or removed the team's last owner.
	NoOwner bool
	// UnknownApps are mapped application names the team has no application for.
	UnknownApps []string
}

// AdmitProvider signs a verified person in to team org with the roles the identity provider
// gives them, instead of Admit. Their team role and their mapped application roles become
// exactly r, up or down; application roles given in Prova stay. Without a team role they get
// ErrNoProviderRole: a member is removed as RemoveMember does, and nothing is stored about
// anyone else. The provider may lower or remove the last owner. Changes are written to the
// audit log in the same transaction.
func (s *Store) AdmitProvider(ctx context.Context, org uuid.UUID, u User, r ProviderRoles) (User, ProviderSync, error) {
	var out ProviderSync
	if r.TeamRole != "" && r.TeamRole != RoleOwner && r.TeamRole != RoleMember {
		return u, out, errors.New("store: unknown role " + r.TeamRole)
	}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return u, out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize sign-ins to one team, as Admit does.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE`, org); err != nil {
		return u, out, err
	}
	owners, err := lockOwners(ctx, tx, org)
	if err != nil {
		return u, out, err
	}
	err = tx.QueryRow(ctx, `SELECT u.id, m.role FROM users u JOIN memberships m ON m.user_id = u.id
		WHERE m.org_id = $1 AND u.oidc_issuer = $2 AND u.oidc_subject = $3 FOR UPDATE OF m`, org, u.Issuer, u.Subject).Scan(&u.ID, &out.PreviousRole)
	member := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return u, out, err
	}
	out.NoOwner = out.PreviousRole == RoleOwner && r.TeamRole != RoleOwner && owners <= 1

	if r.TeamRole == "" {
		if !member {
			return u, out, ErrNoProviderRole
		}
		if err := removeMember(ctx, tx, org, u.ID); err != nil {
			return u, out, err
		}
		if err := auditProvider(ctx, tx, org, "member.remove", u.ID, map[string]any{"old_role": out.PreviousRole, "new_role": ""}); err != nil {
			return u, out, err
		}
		if err := tx.Commit(ctx); err != nil {
			return u, out, err
		}
		return u, out, ErrNoProviderRole
	}

	if u.ID, err = upsertSignIn(ctx, tx, u); err != nil {
		return u, out, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO memberships (org_id, user_id, role, roles_confirmed_at) VALUES ($1, $2, $3, now())
		ON CONFLICT (org_id, user_id) DO UPDATE SET role = EXCLUDED.role, roles_confirmed_at = now()`, org, u.ID, r.TeamRole); err != nil {
		return u, out, err
	}
	if out.PreviousRole != r.TeamRole {
		action := "member.role"
		if !member {
			action = "member.join"
		}
		if err := auditProvider(ctx, tx, org, action, u.ID, map[string]any{"old_role": out.PreviousRole, "new_role": r.TeamRole}); err != nil {
			return u, out, err
		}
	}
	if out.UnknownApps, err = syncProviderApps(ctx, tx, org, u.ID, r.Apps); err != nil {
		return u, out, err
	}
	return u, out, tx.Commit(ctx)
}

// syncProviderApps makes the person's application roles from the provider exactly want
// (by application name, case-insensitive) and returns the names no application has.
func syncProviderApps(ctx context.Context, tx pgx.Tx, org, user uuid.UUID, want map[string]string) ([]string, error) {
	byName := map[string]string{} // lower-cased name -> role
	unknown := map[string]string{}
	for name, role := range want {
		if role != AppViewer && role != AppEditor {
			return nil, errors.New("store: app role " + role)
		}
		k := strings.ToLower(name)
		byName[k] = HigherAppRole(byName[k], role)
		unknown[k] = name
	}
	type change struct {
		app      uuid.UUID
		old, new string
	}
	// Every application the person has a provider role on, or should have.
	rows, err := tx.Query(ctx, `SELECT a.id, lower(a.name), COALESCE(m.role, '') FROM apps a
		LEFT JOIN app_members m ON m.app_id = a.id AND m.user_id = $2 AND m.source = 'oidc'
		WHERE a.org_id = $1 AND (m.role IS NOT NULL OR lower(a.name) = ANY($3)) ORDER BY a.id`, org, user, keys(byName))
	if err != nil {
		return nil, err
	}
	changes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (change, error) {
		var c change
		var name string
		err := r.Scan(&c.app, &name, &c.old)
		c.new = byName[name]
		delete(unknown, name)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		if c.old == c.new {
			continue
		}
		if c.new == "" {
			_, err = tx.Exec(ctx, `DELETE FROM app_members WHERE app_id = $1 AND user_id = $2 AND source = 'oidc'`, c.app, user)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO app_members (app_id, user_id, role, source) VALUES ($1, $2, $3, 'oidc')
				ON CONFLICT (app_id, user_id, source) DO UPDATE SET role = EXCLUDED.role`, c.app, user, c.new)
		}
		if err != nil {
			return nil, err
		}
		if err := auditProvider(ctx, tx, org, "app.member", user, map[string]any{"app": c.app.String(), "old_role": c.old, "new_role": c.new}); err != nil {
			return nil, err
		}
	}
	var names []string
	for _, n := range unknown {
		names = append(names, n)
	}
	slices.Sort(names)
	return names, nil
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// HigherAppRole returns the application role that allows more ("" allows nothing).
func HigherAppRole(a, b string) string {
	if a == AppEditor || b == "" {
		return a
	}
	return b
}

// auditProvider records a change the identity provider made to a person, in tx.
func auditProvider(ctx context.Context, tx pgx.Tx, org uuid.UUID, action string, user uuid.UUID, details map[string]any) error {
	b, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_log (org_id, actor_kind, actor_id, action, target, details) VALUES ($1, 'system', 'oidc', $2, $3, $4)`,
		org, action, user.String(), b)
	return err
}
