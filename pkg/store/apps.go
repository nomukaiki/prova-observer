package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrAppExists is returned when another app of the team already has the name.
var ErrAppExists = errors.New("an app with that name exists")

// App is an application of the team (ADR 0017). Proofs name it in proofs.app, matched
// case-insensitively; renaming an app renames it on its proofs.
type App struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	Name        string
	Description string
	Automation  Automation
	// Restricted apps are visible only to team admins and their members (ADR 0018).
	Restricted bool
	// PRWorkflow is how agents open the app's pull requests (ADR 0038): "ready", "draft"
	// or "draft-automerge".
	PRWorkflow string
	// SetWorkflowVariable lets Prova write PR_WORKFLOW on the app's repositories.
	SetWorkflowVariable bool
	// WithoutRepository apps have no repository (ADR 0055): a proof without a pull request is
	// finished by its review.
	WithoutRepository bool
	// ReviewRule is how many of the app's reviewers must approve a proof (ADR 0056):
	// ReviewRuleOne or ReviewRuleAll.
	ReviewRule string
	CreatedAt  time.Time
	// Set by ListApps / GetApp.
	ProofCount, InboxCount, InboxUnviewed int
	LastProofAt                           *time.Time
}

// Automation is what Prova does on its own for an app.
type Automation struct {
	// ArchiveOnMerge / ArchiveOnClose move proofs out of the Inbox when all their pull
	// requests merged / closed; when false they stay in the Inbox.
	ArchiveOnMerge, ArchiveOnClose bool
	// PRComment keeps Prova's summary comment on pull requests.
	PRComment bool
	// ProofCheck is the check mode for repositories without .prova.yml: "" (remind),
	// "remind", "block" or "off".
	ProofCheck string
	// PRHandoff posts the outcome of a proof's review (approved, changes requested or
	// rejected) for the coding agent on its pull requests (ADR 0031).
	PRHandoff bool
}

// DefaultAutomation is a new app's automation: today's behaviour.
var DefaultAutomation = Automation{ArchiveOnMerge: true, ArchiveOnClose: true, PRComment: true}

const appCols = `a.id, a.org_id, a.name, a.description, a.archive_on_merge, a.archive_on_close, a.pr_comment, a.proof_check, a.restricted, a.created_at, a.pr_handoff, a.pr_workflow, a.pr_workflow_variable, a.without_repository, a.review_rule`

func scanApp(row pgx.Row, extra ...any) (App, error) {
	var a App
	dest := append([]any{&a.ID, &a.OrgID, &a.Name, &a.Description, &a.Automation.ArchiveOnMerge, &a.Automation.ArchiveOnClose,
		&a.Automation.PRComment, &a.Automation.ProofCheck, &a.Restricted, &a.CreatedAt, &a.Automation.PRHandoff, &a.PRWorkflow, &a.SetWorkflowVariable, &a.WithoutRepository, &a.ReviewRule}, extra...)
	return a, notFound(row.Scan(dest...))
}

func appErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrAppExists
	}
	return err
}

// appStats are the per-app counts; $2 is the viewer ("" for none).
const appStats = `,
	(SELECT count(*) FROM proofs p WHERE p.org_id = a.org_id AND lower(p.app) = lower(a.name) AND p.deleted_at IS NULL),
	(SELECT count(*) FROM proofs p WHERE p.org_id = a.org_id AND lower(p.app) = lower(a.name) AND p.deleted_at IS NULL AND ` + folderExpr + ` = 'inbox'),
	(SELECT count(*) FROM proofs p WHERE p.org_id = a.org_id AND lower(p.app) = lower(a.name) AND p.deleted_at IS NULL AND ` + folderExpr + ` = 'inbox'
		AND $2 <> '' AND NOT EXISTS (SELECT 1 FROM proof_views v WHERE v.proof_id = p.id AND v.viewer = $2)),
	(SELECT max(p.created_at) FROM proofs p WHERE p.org_id = a.org_id AND lower(p.app) = lower(a.name) AND p.deleted_at IS NULL)`

// ListApps returns the team's apps, sorted by name, with proof counts. viewer is whose
// unopened inbox proofs to count ("" for none).
func (s *Store) ListApps(ctx context.Context, org uuid.UUID, viewer string, rd Reader) ([]App, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+appCols+appStats+` FROM apps a WHERE a.org_id = $1 AND ($3::uuid IS NULL OR `+appVisibleExpr("$3")+`)
		ORDER BY lower(a.name)`, org, viewer, rd.param())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []App
	for rows.Next() {
		var pc, ic, iu int
		var last *time.Time
		a, err := scanApp(rows, &pc, &ic, &iu, &last)
		if err != nil {
			return nil, err
		}
		a.ProofCount, a.InboxCount, a.InboxUnviewed, a.LastProofAt = pc, ic, iu, last
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetApp returns an app of the team by id, or by name (case-insensitive) when ref is not
// an id.
func (s *Store) GetApp(ctx context.Context, org uuid.UUID, ref, viewer string, rd Reader) (App, error) {
	var pc, ic, iu int
	var last *time.Time
	where := `lower(a.name) = lower($3)`
	if _, err := uuid.Parse(ref); err == nil {
		where = `a.id::text = $3`
	}
	a, err := scanApp(s.PG.QueryRow(ctx, `SELECT `+appCols+appStats+` FROM apps a WHERE a.org_id = $1 AND `+where+`
		AND ($4::uuid IS NULL OR `+appVisibleExpr("$4")+`)`, org, viewer, ref, rd.param()), &pc, &ic, &iu, &last)
	a.ProofCount, a.InboxCount, a.InboxUnviewed, a.LastProofAt = pc, ic, iu, last
	return a, err
}

// CreateApp adds an app; ErrAppExists when the name is taken.
func (s *Store) CreateApp(ctx context.Context, org uuid.UUID, name, description string, withoutRepository bool) (App, error) {
	d := DefaultAutomation
	a, err := scanApp(s.PG.QueryRow(ctx, `INSERT INTO apps AS a (id, org_id, name, description, archive_on_merge, archive_on_close, pr_comment, without_repository)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+appCols, newID(), org, name, description, d.ArchiveOnMerge, d.ArchiveOnClose, d.PRComment, withoutRepository))
	return a, appErr(err)
}

// EnsureApp returns the team's app called name (case-insensitive), creating it. Proofs
// that name an unknown app create it, so agents are never blocked by a missing app.
func (s *Store) EnsureApp(ctx context.Context, org uuid.UUID, name string) (App, error) {
	a, _, err := s.EnsureAppCreated(ctx, org, name)
	return a, err
}

// AppUpdate holds the fields to change; nil stays unchanged.
type AppUpdate struct {
	Name, Description *string
	Automation        *Automation
	WithoutRepository *bool
}

// UpdateApp changes an app. A new name is also set on the app's proofs.
func (s *Store) UpdateApp(ctx context.Context, org, id uuid.UUID, u AppUpdate) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var old string
	if err := tx.QueryRow(ctx, `SELECT name FROM apps WHERE org_id = $1 AND id = $2 FOR UPDATE`, org, id).Scan(&old); err != nil {
		return notFound(err)
	}
	if u.Name != nil && *u.Name != old {
		if _, err := tx.Exec(ctx, `UPDATE apps SET name = $3, updated_at = now() WHERE org_id = $1 AND id = $2`, org, id, *u.Name); err != nil {
			return appErr(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE proofs SET app = $3 WHERE org_id = $1 AND lower(app) = lower($2)`, org, old, *u.Name); err != nil {
			return err
		}
	}
	if u.Description != nil {
		if _, err := tx.Exec(ctx, `UPDATE apps SET description = $3, updated_at = now() WHERE org_id = $1 AND id = $2`, org, id, *u.Description); err != nil {
			return err
		}
	}
	if a := u.Automation; a != nil {
		if _, err := tx.Exec(ctx, `UPDATE apps SET archive_on_merge = $3, archive_on_close = $4, pr_comment = $5, proof_check = $6, pr_handoff = $7, updated_at = now()
			WHERE org_id = $1 AND id = $2`, org, id, a.ArchiveOnMerge, a.ArchiveOnClose, a.PRComment, a.ProofCheck, a.PRHandoff); err != nil {
			return err
		}
	}
	if u.WithoutRepository != nil {
		if _, err := tx.Exec(ctx, `UPDATE apps SET without_repository = $3, updated_at = now() WHERE org_id = $1 AND id = $2`, org, id, *u.WithoutRepository); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeleteApp deletes an app; its proofs lose their app and its repositories are released.
func (s *Store) DeleteApp(ctx context.Context, org, id uuid.UUID) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var name string
	if err := tx.QueryRow(ctx, `DELETE FROM apps WHERE org_id = $1 AND id = $2 RETURNING name`, org, id).Scan(&name); err != nil {
		return notFound(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE proofs SET app = '', updated_at = now() WHERE org_id = $1 AND lower(app) = lower($2)`, org, name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MergeApp moves app id's proofs and repositories into app into and deletes id.
func (s *Store) MergeApp(ctx context.Context, org, id, into uuid.UUID) error {
	if id == into {
		return nil
	}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var from, to string
	if err := tx.QueryRow(ctx, `SELECT name FROM apps WHERE org_id = $1 AND id = $2`, org, into).Scan(&to); err != nil {
		return notFound(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE repositories SET app_id = $3 WHERE org_id = $1 AND app_id = $2`, org, id, into); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `DELETE FROM apps WHERE org_id = $1 AND id = $2 RETURNING name`, org, id).Scan(&from); err != nil {
		return notFound(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE proofs SET app = $3, updated_at = now() WHERE org_id = $1 AND lower(app) = lower($2)`, org, from, to); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetRepositoryApp puts the team's repository in app (uuid.Nil removes it from its app).
// Its proofs without an app get the app's name.
func (s *Store) SetRepositoryApp(ctx context.Context, org, repoID, app uuid.UUID) error {
	var appID *uuid.UUID
	if app != uuid.Nil {
		appID = &app
		var ok bool
		if err := s.PG.QueryRow(ctx, `SELECT true FROM apps WHERE org_id = $1 AND id = $2`, org, app).Scan(&ok); err != nil {
			return notFound(err)
		}
	}
	tag, err := s.PG.Exec(ctx, `UPDATE repositories SET app_id = $3 WHERE org_id = $1 AND id = $2`, org, repoID, appID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if appID == nil {
		return nil
	}
	_, err = s.PG.Exec(ctx, `UPDATE proofs p SET app = a.name, updated_at = now() FROM apps a
		WHERE a.id = $2 AND p.org_id = $1 AND p.app = '' AND EXISTS (SELECT 1 FROM proof_links l WHERE l.proof_id = p.id AND l.repository_id = $3)`,
		org, app, repoID)
	return err
}

// ClaimRepositoryApp puts the team's repository in app unless it already belongs to another
// app, and reports the app it belongs to afterwards. Its proofs without an app get the app's
// name, as with SetRepositoryApp.
func (s *Store) ClaimRepositoryApp(ctx context.Context, org, repoID, app uuid.UUID) (uuid.UUID, error) {
	var ok bool
	if err := s.PG.QueryRow(ctx, `SELECT true FROM apps WHERE org_id = $1 AND id = $2`, org, app).Scan(&ok); err != nil {
		return uuid.Nil, notFound(err)
	}
	var got *uuid.UUID
	err := s.PG.QueryRow(ctx, `UPDATE repositories SET app_id = COALESCE(app_id, $3) WHERE org_id = $1 AND id = $2 RETURNING app_id`,
		org, repoID, app).Scan(&got)
	if err != nil {
		return uuid.Nil, notFound(err)
	}
	if got == nil || *got != app {
		if got == nil {
			return uuid.Nil, nil
		}
		return *got, nil
	}
	_, err = s.PG.Exec(ctx, `UPDATE proofs p SET app = a.name, updated_at = now() FROM apps a
		WHERE a.id = $2 AND p.org_id = $1 AND p.app = '' AND EXISTS (SELECT 1 FROM proof_links l WHERE l.proof_id = p.id AND l.repository_id = $3)`,
		org, app, repoID)
	return app, err
}

// RepositoryAutomation returns the automation of the app a repository belongs to, or
// DefaultAutomation when it belongs to none.
func (s *Store) RepositoryAutomation(ctx context.Context, repoID uuid.UUID) (Automation, error) {
	a := DefaultAutomation
	err := s.PG.QueryRow(ctx, `SELECT a.archive_on_merge, a.archive_on_close, a.pr_comment, a.proof_check, a.pr_handoff
		FROM repositories r JOIN apps a ON a.id = r.app_id WHERE r.id = $1`, repoID).
		Scan(&a.ArchiveOnMerge, &a.ArchiveOnClose, &a.PRComment, &a.ProofCheck, &a.PRHandoff)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultAutomation, nil
	}
	return a, err
}
