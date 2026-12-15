package store

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Pull request workflows (ADR 0038): how coding agents open pull requests and when CI runs.
// Three are built in; a team can build its own (pr_workflows), referred to by id.
const (
	WorkflowReady          = "ready"
	WorkflowDraft          = "draft"
	WorkflowDraftAutomerge = "draft-automerge"
)

// Choices of a workflow's steps.
const (
	OpenReady = "ready"
	OpenDraft = "draft"
	ByUser    = "user"
	ByAgent   = "agent"
	MergeAuto = "auto"
)

// ErrWorkflowExists: the team already has a workflow with that name.
var ErrWorkflowExists = errors.New("a workflow with that name exists")

// Workflow is a pull request workflow: built in or one of the team's own.
type Workflow struct {
	// ID is "ready", "draft", "draft-automerge" or the id of the team's own workflow.
	ID      string
	Name    string
	Builtin bool
	// OpenAs is how the agent opens the pull request: OpenReady or OpenDraft.
	OpenAs string
	// ReadyBy marks a draft ready: ByUser or ByAgent (once its proof is approved); "" when
	// opened ready.
	ReadyBy string
	// MergeBy is ByUser or MergeAuto (merges itself once every check passed).
	MergeBy string
}

// Variable is the value of the Actions variable PR_WORKFLOW for the workflow: "ready",
// "draft", "ready-automerge" or "draft-automerge".
func (w Workflow) Variable() string {
	if w.MergeBy == MergeAuto {
		return w.OpenAs + "-automerge"
	}
	return w.OpenAs
}

// BuiltinWorkflows are the workflows every team has.
var BuiltinWorkflows = []Workflow{
	{ID: WorkflowReady, Name: "Ready for review", Builtin: true, OpenAs: OpenReady, MergeBy: ByUser},
	{ID: WorkflowDraft, Name: "Draft", Builtin: true, OpenAs: OpenDraft, ReadyBy: ByUser, MergeBy: ByUser},
	{ID: WorkflowDraftAutomerge, Name: "Draft + auto-merge", Builtin: true, OpenAs: OpenDraft, ReadyBy: ByUser, MergeBy: MergeAuto},
}

// BuiltinWorkflow returns the built-in workflow id.
func BuiltinWorkflow(id string) (Workflow, bool) {
	for _, w := range BuiltinWorkflows {
		if w.ID == id {
			return w, true
		}
	}
	return Workflow{}, false
}

// ValidWorkflow reports whether mode is a built-in pull request workflow.
func ValidWorkflow(mode string) bool {
	_, ok := BuiltinWorkflow(mode)
	return ok
}

// ValidWorkflowChoices reports whether a workflow's step choices fit together.
func ValidWorkflowChoices(w Workflow) bool {
	switch w.OpenAs {
	case OpenReady:
		if w.ReadyBy != "" {
			return false
		}
	case OpenDraft:
		if w.ReadyBy != ByUser && w.ReadyBy != ByAgent {
			return false
		}
	default:
		return false
	}
	return w.MergeBy == ByUser || w.MergeBy == MergeAuto
}

// Workflows returns the built-in workflows, then the team's own by name.
func (s *Store) Workflows(ctx context.Context, org uuid.UUID) ([]Workflow, error) {
	rows, err := s.PG.Query(ctx, `SELECT id, name, open_as, ready_by, merge_by FROM pr_workflows WHERE org_id = $1 ORDER BY lower(name)`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := append([]Workflow(nil), BuiltinWorkflows...)
	for rows.Next() {
		var w Workflow
		var id uuid.UUID
		if err := rows.Scan(&id, &w.Name, &w.OpenAs, &w.ReadyBy, &w.MergeBy); err != nil {
			return nil, err
		}
		w.ID = id.String()
		out = append(out, w)
	}
	return out, rows.Err()
}

// ResolveWorkflow returns the team's workflow id (built in or its own); ErrNotFound when the
// team has no such workflow.
func (s *Store) ResolveWorkflow(ctx context.Context, org uuid.UUID, id string) (Workflow, error) {
	if w, ok := BuiltinWorkflow(id); ok {
		return w, nil
	}
	wid, err := uuid.Parse(id)
	if err != nil {
		return Workflow{}, ErrNotFound
	}
	w := Workflow{ID: wid.String()}
	err = s.PG.QueryRow(ctx, `SELECT name, open_as, ready_by, merge_by FROM pr_workflows WHERE org_id = $1 AND id = $2`, org, wid).
		Scan(&w.Name, &w.OpenAs, &w.ReadyBy, &w.MergeBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workflow{}, ErrNotFound
	}
	return w, err
}

// SaveWorkflow creates the team's own workflow (empty ID) or updates it. A name another of
// the team's workflows uses (or a built-in one's) is ErrWorkflowExists.
func (s *Store) SaveWorkflow(ctx context.Context, org uuid.UUID, w Workflow) (Workflow, error) {
	for _, b := range BuiltinWorkflows {
		if strings.EqualFold(b.Name, w.Name) {
			return Workflow{}, ErrWorkflowExists
		}
	}
	var err error
	var tag pgconn.CommandTag
	if w.ID == "" {
		id := newID()
		w.ID = id.String()
		tag, err = s.PG.Exec(ctx, `INSERT INTO pr_workflows (id, org_id, name, open_as, ready_by, merge_by) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, org, w.Name, w.OpenAs, w.ReadyBy, w.MergeBy)
	} else {
		id, perr := uuid.Parse(w.ID)
		if perr != nil {
			return Workflow{}, ErrNotFound
		}
		tag, err = s.PG.Exec(ctx, `UPDATE pr_workflows SET name = $3, open_as = $4, ready_by = $5, merge_by = $6, updated_at = now()
			WHERE org_id = $1 AND id = $2`, org, id, w.Name, w.OpenAs, w.ReadyBy, w.MergeBy)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Workflow{}, ErrWorkflowExists
	}
	if err != nil {
		return Workflow{}, err
	}
	if tag.RowsAffected() == 0 {
		return Workflow{}, ErrNotFound
	}
	return w, nil
}

// WorkflowUsers returns the names of the team's apps and repositories ("owner/name") that
// use workflow id.
func (s *Store) WorkflowUsers(ctx context.Context, org uuid.UUID, id string) ([]string, error) {
	rows, err := s.PG.Query(ctx, `SELECT name FROM apps WHERE org_id = $1 AND pr_workflow = $2
		UNION ALL SELECT owner || '/' || name FROM repositories WHERE org_id = $1 AND pr_workflow = $2`, org, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// DeleteWorkflow deletes the team's own workflow id.
func (s *Store) DeleteWorkflow(ctx context.Context, org uuid.UUID, id string) error {
	wid, err := uuid.Parse(id)
	if err != nil {
		return ErrNotFound
	}
	tag, err := s.PG.Exec(ctx, `DELETE FROM pr_workflows WHERE org_id = $1 AND id = $2`, org, wid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// WorkflowRepositoryIDs returns the team's repositories whose workflow in effect is id.
func (s *Store) WorkflowRepositoryIDs(ctx context.Context, org uuid.UUID, id string) ([]uuid.UUID, error) {
	rows, err := s.PG.Query(ctx, `SELECT r.id FROM repositories r LEFT JOIN apps a ON a.id = r.app_id
		WHERE r.org_id = $1 AND `+workflowExpr+` = $2`, org, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var rid uuid.UUID
		if err := rows.Scan(&rid); err != nil {
			return nil, err
		}
		out = append(out, rid)
	}
	return out, rows.Err()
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
