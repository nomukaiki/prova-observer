package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Pull request workflows (ADR 0038): how coding agents open pull requests and when CI runs.
const (
	WorkflowReady          = "ready"
	WorkflowDraft          = "draft"
	WorkflowDraftAutomerge = "draft-automerge"
)

// ValidWorkflow reports whether mode is a pull request workflow.
func ValidWorkflow(mode string) bool {
	return mode == WorkflowReady || mode == WorkflowDraft || mode == WorkflowDraftAutomerge
}

// workflowExpr is a repository's workflow in effect, for queries on repositories r LEFT
// JOIN apps a: its own, else its app's, else ready.
const workflowExpr = `COALESCE(NULLIF(r.pr_workflow, ''), a.pr_workflow, 'ready')`

// SetAppWorkflow sets an app's workflow, whether Prova writes PR_WORKFLOW on its
// repositories (nil leaves it), and the own workflow of some of its repositories
// (repository id -> mode, "" following the app). A repository of another app is ErrNotFound.
func (s *Store) SetAppWorkflow(ctx context.Context, org, app uuid.UUID, mode string, setVariable *bool, repos map[uuid.UUID]string) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE apps SET pr_workflow = $3, pr_workflow_variable = COALESCE($4, pr_workflow_variable), updated_at = now()
		WHERE org_id = $1 AND id = $2`, org, app, mode, setVariable)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	for id, m := range repos {
		tag, err := tx.Exec(ctx, `UPDATE repositories SET pr_workflow = $4 WHERE org_id = $1 AND app_id = $2 AND id = $3`, org, app, id, m)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
	}
	return tx.Commit(ctx)
}

// RepositoryWorkflow returns the workflow in effect for the team's repository owner/name,
// where it comes from ("repository", "application" or "default") and the repository's app
// ("" when none). An unknown repository gets the default.
func (s *Store) RepositoryWorkflow(ctx context.Context, org uuid.UUID, owner, name string) (mode, source, app string, err error) {
	var own string
	var appName, appMode *string
	err = s.PG.QueryRow(ctx, `SELECT r.pr_workflow, a.name, a.pr_workflow FROM repositories r LEFT JOIN apps a ON a.id = r.app_id
		WHERE r.org_id = $1 AND lower(r.owner) = lower($2) AND lower(r.name) = lower($3)`, org, owner, name).Scan(&own, &appName, &appMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkflowReady, "default", "", nil
	}
	if err != nil {
		return "", "", "", err
	}
	if appName != nil {
		app = *appName
	}
	switch {
	case own != "":
		return own, "repository", app, nil
	case appMode != nil:
		return *appMode, "application", app, nil
	}
	return WorkflowReady, "default", app, nil
}

// WorkflowTarget is a repository whose PR_WORKFLOW variable Prova writes.
type WorkflowTarget struct {
	RepoID         uuid.UUID
	FullName       string
	InstallationID int64
	// Mode is the workflow in effect; Written the value last written ("" never).
	Mode, Written string
	// Enabled is true when the repository's app lets Prova write PR_WORKFLOW.
	Enabled bool
}

// WorkflowTargets returns the team's repositories among ids (all of the app's when app is
// set) with the workflow in effect.
func (s *Store) WorkflowTargets(ctx context.Context, org, app uuid.UUID, ids []uuid.UUID) ([]WorkflowTarget, error) {
	rows, err := s.PG.Query(ctx, `SELECT r.id, r.owner || '/' || r.name, COALESCE(r.installation_id, 0), `+workflowExpr+`, r.pr_workflow_variable, COALESCE(a.pr_workflow_variable, false)
		FROM repositories r LEFT JOIN apps a ON a.id = r.app_id
		WHERE r.org_id = $1 AND (r.id = ANY($3) OR ($2::uuid IS NOT NULL AND r.app_id = $2))
		ORDER BY lower(r.owner), lower(r.name)`, org, nullID(app), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkflowTarget
	for rows.Next() {
		var t WorkflowTarget
		if err := rows.Scan(&t.RepoID, &t.FullName, &t.InstallationID, &t.Mode, &t.Written, &t.Enabled); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// InstallationRepositoryIDs returns the team repositories an installation covers.
func (s *Store) InstallationRepositoryIDs(ctx context.Context, installationID int64) ([]uuid.UUID, []uuid.UUID, error) {
	rows, err := s.PG.Query(ctx, `SELECT org_id, id FROM repositories WHERE installation_id = $1`, installationID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var orgs, ids []uuid.UUID
	for rows.Next() {
		var o, id uuid.UUID
		if err := rows.Scan(&o, &id); err != nil {
			return nil, nil, err
		}
		orgs, ids = append(orgs, o), append(ids, id)
	}
	return orgs, ids, rows.Err()
}

// RecordWorkflowWrite records the outcome of writing a repository's PR_WORKFLOW variable:
// the value written (kept from before when the write failed), the error ("" none) and the
// value someone else set that Prova kept (error "kept").
func (s *Store) RecordWorkflowWrite(ctx context.Context, repoID uuid.UUID, written, errText, found string) error {
	_, err := s.PG.Exec(ctx, `UPDATE repositories SET pr_workflow_variable = CASE WHEN $3 = '' THEN $2 ELSE pr_workflow_variable END,
		pr_workflow_error = $3, pr_workflow_found = $4, pr_workflow_synced_at = now() WHERE id = $1`, repoID, written, errText, found)
	return err
}
