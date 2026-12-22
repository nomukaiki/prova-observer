package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// App roles (ADR 0018).
const (
	AppViewer = "viewer"
	AppEditor = "editor"
)

// Reader is who reads: a person limited to the apps they may see, or everyone (team admins,
// the operator, CI and credentials without a person). The zero value sees everything.
type Reader struct {
	// UserID is the person; uuid.Nil (or All) sees every app.
	UserID uuid.UUID
	All    bool
}

// param is the person to bind in SQL, or nil when every app is visible.
func (r Reader) param() *uuid.UUID {
	if !r.Limited() {
		return nil
	}
	return &r.UserID
}

// Limited reports whether restricted apps are hidden unless the person is a member.
func (r Reader) Limited() bool { return !r.All && r.UserID != uuid.Nil }

// visibleExpr is true when proof p is visible to the person bound at param: it has no app,
// its app is not restricted, or the person is a member of it.
func visibleExpr(param string) string {
	return `(p.app = '' OR NOT EXISTS (SELECT 1 FROM apps va WHERE va.org_id = p.org_id AND lower(va.name) = lower(p.app) AND va.restricted
		AND NOT EXISTS (SELECT 1 FROM app_members vm WHERE vm.app_id = va.id AND vm.user_id = ` + param + `)))`
}

// appVisibleExpr is true when app a is visible to the person bound at param.
func appVisibleExpr(param string) string {
	return `(NOT a.restricted OR EXISTS (SELECT 1 FROM app_members vm WHERE vm.app_id = a.id AND vm.user_id = ` + param + `))`
}

// AppMember is a person with access to a restricted app.
type AppMember struct {
	UserID      uuid.UUID
	Email, Name string
	Role        string
	Source      string // AppRoleManual or AppRoleProvider
}

// AppRole returns the person's role on the team's app called name (case-insensitive):
// AppEditor for apps that are not restricted (and for a name no app has), the member's
// role on a restricted app (the higher one when they have a role from Prova and one from
// the identity provider), or "" when the person is not a member of it.
func (s *Store) AppRole(ctx context.Context, org uuid.UUID, name string, user uuid.UUID) (string, error) {
	var restricted bool
	var role *string
	err := s.PG.QueryRow(ctx, `SELECT a.restricted, (SELECT m.role FROM app_members m WHERE m.app_id = a.id AND m.user_id = $3
			ORDER BY m.role = 'editor' DESC LIMIT 1)
		FROM apps a WHERE a.org_id = $1 AND lower(a.name) = lower($2)`, org, name, user).Scan(&restricted, &role)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return AppEditor, nil
	case err != nil:
		return "", err
	case !restricted:
		return AppEditor, nil
	case role != nil:
		return *role, nil
	}
	return "", nil
}

// AppMembers returns the members of an app, by name: one entry per source for a person with
// a role from Prova and one from the identity provider.
func (s *Store) AppMembers(ctx context.Context, org, app uuid.UUID) ([]AppMember, error) {
	rows, err := s.PG.Query(ctx, `SELECT u.id, u.email, u.name, m.role, m.source FROM app_members m JOIN apps a ON a.id = m.app_id JOIN users u ON u.id = m.user_id
		WHERE a.org_id = $1 AND a.id = $2 ORDER BY lower(u.name), u.email, u.id, m.source`, org, app)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppMember, error) {
		var m AppMember
		return m, r.Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.Source)
	})
}

// SetAppAccess sets whether an app is restricted and replaces the members given in Prova.
// Every member must belong to the team. With keepProvider, roles from the identity provider
// stay: only sign-in changes them. Without it (the provider does not manage roles, or no
// longer does) they are replaced too.
func (s *Store) SetAppAccess(ctx context.Context, org, app uuid.UUID, restricted bool, members []AppMember, keepProvider bool) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE apps SET restricted = $3, updated_at = now() WHERE org_id = $1 AND id = $2`, org, app, restricted)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM app_members WHERE app_id = $1 AND (source = 'manual' OR NOT $2)`, app, keepProvider); err != nil {
		return err
	}
	for _, m := range members {
		if m.Role != AppViewer && m.Role != AppEditor {
			return fmt.Errorf("store: app role %q", m.Role)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO app_members (app_id, user_id, role)
			SELECT $1, $2, $3 WHERE EXISTS (SELECT 1 FROM memberships WHERE org_id = $4 AND user_id = $2)
			ON CONFLICT (app_id, user_id, source) DO UPDATE SET role = EXCLUDED.role`, app, m.UserID, m.Role, org)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
	}
	return tx.Commit(ctx)
}

// MemberRole returns a person's team role ("owner" or "member"); ErrNotFound when not a member.
func (s *Store) MemberRole(ctx context.Context, org, user uuid.UUID) (string, error) {
	var role string
	err := s.PG.QueryRow(ctx, `SELECT role FROM memberships WHERE org_id = $1 AND user_id = $2`, org, user).Scan(&role)
	return role, notFound(err)
}

// APITokenCreator returns the person who created an API token of the team (uuid.Nil when
// none: created by the operator).
func (s *Store) APITokenCreator(ctx context.Context, org, id uuid.UUID) (uuid.UUID, error) {
	var by *uuid.UUID
	err := s.PG.QueryRow(ctx, `SELECT created_by FROM api_tokens WHERE org_id = $1 AND id = $2`, org, id).Scan(&by)
	if err != nil || by == nil {
		return uuid.Nil, notFound(err)
	}
	return *by, nil
}
