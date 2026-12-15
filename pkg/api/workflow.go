package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/setup"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Pull request workflows (ADR 0038): an application's mode, overridable per repository,
// tells agents how to open pull requests (GetPullRequestWorkflow, MCP get_workflow) and
// tells CI through the Actions variable PR_WORKFLOW, which Prova writes with the GitHub App.

// Outcomes of writing PR_WORKFLOW stored in repositories.pr_workflow_error.
const (
	workflowNoApp        = "no_app"
	workflowNoPermission = "no_permission"
	// Someone else set PR_WORKFLOW; Prova leaves it (repositories.pr_workflow_found).
	workflowKept = "kept"
)

// GetPullRequestWorkflow implements RepositoryService.
func (s *Server) GetPullRequestWorkflow(ctx context.Context, req *connect.Request[provav1.GetPullRequestWorkflowRequest]) (*connect.Response[provav1.GetPullRequestWorkflowResponse], error) {
	owner, name, err := store.SplitRepo(strings.TrimSpace(req.Msg.GetRepository()))
	if err != nil {
		return nil, invalid("repository must be OWNER/REPO")
	}
	org := principal(ctx).OrgID
	mode, source, app, err := s.st.RepositoryWorkflow(ctx, org, owner, name)
	if err != nil {
		return nil, storeErr(err, "repository")
	}
	w, err := s.st.ResolveWorkflow(ctx, org, mode)
	if errors.Is(err, store.ErrNotFound) {
		// A workflow deleted under the app: fall back to the default.
		w, _ = store.BuiltinWorkflow(store.WorkflowReady)
	} else if err != nil {
		return nil, storeErr(err, "workflow")
	}
	return connect.NewResponse(&provav1.GetPullRequestWorkflowResponse{Repository: owner + "/" + name, Mode: w.Variable(), Source: source,
		Application: app, Workflow: toWorkflow(w)}), nil
}

// workflowSummary names the team's workflow id and says what it means for agents, for the
// setup prompt.
func (s *Server) workflowSummary(ctx context.Context, org uuid.UUID, id string) string {
	w, err := s.st.ResolveWorkflow(ctx, org, id)
	if err != nil {
		w, _ = store.BuiltinWorkflow(store.WorkflowReady)
	}
	return fmt.Sprintf("%q (PR_WORKFLOW=%s): %s", w.Name, w.Variable(), setup.WorkflowInstructions(w.OpenAs, w.ReadyBy, w.MergeBy))
}

func toWorkflow(w store.Workflow) *provav1.PullRequestWorkflow {
	return &provav1.PullRequestWorkflow{Id: w.ID, Name: w.Name, Builtin: w.Builtin, OpenAs: w.OpenAs, ReadyBy: w.ReadyBy, MergeBy: w.MergeBy, Variable: w.Variable()}
}

// ListPullRequestWorkflows implements ApplicationService.
func (s *Server) ListPullRequestWorkflows(ctx context.Context, _ *connect.Request[provav1.ListPullRequestWorkflowsRequest]) (*connect.Response[provav1.ListPullRequestWorkflowsResponse], error) {
	ws, err := s.st.Workflows(ctx, principal(ctx).OrgID)
	if err != nil {
		return nil, storeErr(err, "workflows")
	}
	out := &provav1.ListPullRequestWorkflowsResponse{}
	for _, w := range ws {
		out.Workflows = append(out.Workflows, toWorkflow(w))
	}
	return connect.NewResponse(out), nil
}

// SavePullRequestWorkflow implements ApplicationService.
func (s *Server) SavePullRequestWorkflow(ctx context.Context, req *connect.Request[provav1.SavePullRequestWorkflowRequest]) (*connect.Response[provav1.SavePullRequestWorkflowResponse], error) {
	p := principal(ctx)
	if !isTeamAdmin(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can build pull request workflows"))
	}
	in := req.Msg.GetWorkflow()
	w := store.Workflow{ID: strings.TrimSpace(in.GetId()), Name: strings.TrimSpace(in.GetName()), OpenAs: in.GetOpenAs(), ReadyBy: in.GetReadyBy(), MergeBy: in.GetMergeBy()}
	if w.OpenAs == store.OpenReady {
		w.ReadyBy = ""
	}
	switch {
	case store.ValidWorkflow(w.ID):
		return nil, invalid("built-in workflows can't change")
	case w.Name == "" || len(w.Name) > 60:
		return nil, invalid("name is required (at most 60 characters)")
	case !store.ValidWorkflowChoices(w):
		return nil, invalid("open_as must be ready or draft, ready_by user or agent for drafts, merge_by user or auto")
	}
	w, err := s.st.SaveWorkflow(ctx, p.OrgID, w)
	if errors.Is(err, store.ErrWorkflowExists) {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("a workflow with that name already exists"))
	}
	if err != nil {
		return nil, storeErr(err, "workflow")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "pr_workflow.save", w.ID, map[string]any{"name": w.Name, "variable": w.Variable(), "ready_by": w.ReadyBy})
	if in.GetId() != "" {
		ids, err := s.st.WorkflowRepositoryIDs(ctx, p.OrgID, w.ID)
		if err != nil {
			s.log.Warn("pr workflow repositories", "err", err)
		}
		s.writeWorkflows(ctx, p.OrgID, uuid.Nil, ids, nil)
	}
	return connect.NewResponse(&provav1.SavePullRequestWorkflowResponse{Workflow: toWorkflow(w)}), nil
}

// DeletePullRequestWorkflow implements ApplicationService.
func (s *Server) DeletePullRequestWorkflow(ctx context.Context, req *connect.Request[provav1.DeletePullRequestWorkflowRequest]) (*connect.Response[provav1.DeletePullRequestWorkflowResponse], error) {
	p := principal(ctx)
	if !isTeamAdmin(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can delete pull request workflows"))
	}
	id := strings.TrimSpace(req.Msg.GetId())
	if store.ValidWorkflow(id) {
		return nil, invalid("built-in workflows can't be deleted")
	}
	users, err := s.st.WorkflowUsers(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "workflow")
	}
	if len(users) > 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the workflow is in use by %s; choose another workflow there first", strings.Join(users, ", ")))
	}
	if err := s.st.DeleteWorkflow(ctx, p.OrgID, id); err != nil {
		return nil, storeErr(err, "workflow")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "pr_workflow.delete", id, nil)
	return connect.NewResponse(&provav1.DeletePullRequestWorkflowResponse{}), nil
}

// SetPullRequestWorkflow implements ApplicationService.
func (s *Server) SetPullRequestWorkflow(ctx context.Context, req *connect.Request[provav1.SetPullRequestWorkflowRequest]) (*connect.Response[provav1.SetPullRequestWorkflowResponse], error) {
	m := req.Msg
	id, err := parseID("application_id", m.GetApplicationId())
	if err != nil {
		return nil, err
	}
	org := principal(ctx).OrgID
	if _, err := s.st.ResolveWorkflow(ctx, org, m.GetMode()); err != nil {
		return nil, invalid("mode must be ready, draft, draft-automerge or one of the team's workflows")
	}
	a, repos, err := s.loadApp(ctx, id.String())
	if err != nil {
		return nil, err
	}
	if _, err := s.editableApp(ctx, id.String()); err != nil {
		return nil, err
	}
	byName := map[string]uuid.UUID{}
	for _, r := range repos {
		if r.AppID == a.ID {
			byName[strings.ToLower(r.FullName())] = r.ID
		}
	}
	own := map[uuid.UUID]string{}
	for _, rw := range m.GetRepositories() {
		rid, ok := byName[strings.ToLower(strings.TrimSpace(rw.GetRepository()))]
		if !ok {
			return nil, invalid("%s is not a repository of %s", rw.GetRepository(), a.Name)
		}
		if rw.GetMode() != "" {
			if _, err := s.st.ResolveWorkflow(ctx, org, rw.GetMode()); err != nil {
				return nil, invalid("a repository's mode must be empty or one of the team's workflows")
			}
		}
		own[rid] = rw.GetMode()
	}
	replace := map[uuid.UUID]bool{}
	for _, full := range m.GetReplaceVariable() {
		rid, ok := byName[strings.ToLower(strings.TrimSpace(full))]
		if !ok {
			return nil, invalid("%s is not a repository of %s", full, a.Name)
		}
		replace[rid] = true
	}
	p := principal(ctx)
	if err := s.st.SetAppWorkflow(ctx, p.OrgID, a.ID, m.GetMode(), m.SetVariable, own); err != nil {
		return nil, storeErr(err, "application")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.pr_workflow", a.ID.String(), map[string]any{"mode": m.GetMode(), "repositories": len(own),
		"set_variable": m.SetVariable, "replace_variable": len(replace)})
	s.writeWorkflows(ctx, p.OrgID, a.ID, nil, replace)
	a, repos, err = s.loadApp(ctx, a.ID.String())
	if err != nil {
		return nil, err
	}
	full, err := s.fullApplication(ctx, a, repos)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.SetPullRequestWorkflowResponse{Application: full}), nil
}

// writeWorkflows writes PR_WORKFLOW on the team's repositories among ids (all of app's when
// app is set) whose application lets Prova write it, and records each outcome. Prova only
// replaces a value it wrote itself or that already matches: a PR_WORKFLOW someone else set
// stays ("kept") unless replace names the repository. Failures are recorded, not returned:
// the change that started the write stands.
func (s *Server) writeWorkflows(ctx context.Context, org, app uuid.UUID, ids []uuid.UUID, replace map[uuid.UUID]bool) {
	if app == uuid.Nil && len(ids) == 0 {
		return
	}
	targets, err := s.st.WorkflowTargets(ctx, org, app, ids)
	if err != nil {
		s.log.Warn("pr workflow targets", "err", err)
		return
	}
	ws, err := s.st.Workflows(ctx, org)
	if err != nil {
		s.log.Warn("pr workflows", "err", err)
		return
	}
	variable := map[string]string{}
	for _, w := range ws {
		variable[w.ID] = w.Variable()
	}
	for _, t := range targets {
		if !t.Enabled {
			continue
		}
		if t.Mode = variable[t.Mode]; t.Mode == "" {
			t.Mode = store.WorkflowReady
		}
		errText, found := s.writeWorkflow(ctx, t, replace[t.RepoID])
		if errText != "" {
			s.log.Info("pr workflow not written", "repository", t.FullName, "error", errText)
		}
		if err := s.st.RecordWorkflowWrite(context.WithoutCancel(ctx), t.RepoID, t.Mode, errText, found); err != nil {
			s.log.Warn("record pr workflow write", "err", err)
		}
	}
}

func (s *Server) writeWorkflow(ctx context.Context, t store.WorkflowTarget, replace bool) (errText, found string) {
	if s.o.GitHub == nil || t.InstallationID == 0 {
		return workflowNoApp, ""
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cur, exists, err := s.o.GitHub.GetRepositoryVariable(ctx, t.InstallationID, t.FullName, github.WorkflowVariable)
	if err == nil && exists && cur != t.Mode && cur != t.Written && !replace {
		return workflowKept, cur
	}
	if err == nil && !(exists && cur == t.Mode) {
		err = s.o.GitHub.SetRepositoryVariable(ctx, t.InstallationID, t.FullName, github.WorkflowVariable, t.Mode)
	}
	return workflowErr(err), ""
}

func workflowErr(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, github.ErrNoVariablesPermission):
		return workflowNoPermission
	}
	var ae *github.APIError
	if errors.As(err, &ae) {
		var body struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal([]byte(ae.Body), &body)
		if body.Message != "" {
			return fmt.Sprintf("GitHub: %s (HTTP %d)", truncate(body.Message, 200), ae.Status)
		}
		return fmt.Sprintf("GitHub answered HTTP %d", ae.Status)
	}
	return truncate(err.Error(), 200)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
