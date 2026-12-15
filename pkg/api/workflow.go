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
	mode, source, app, err := s.st.RepositoryWorkflow(ctx, principal(ctx).OrgID, owner, name)
	if err != nil {
		return nil, storeErr(err, "repository")
	}
	return connect.NewResponse(&provav1.GetPullRequestWorkflowResponse{Repository: owner + "/" + name, Mode: mode, Source: source, Application: app}), nil
}

// SetPullRequestWorkflow implements ApplicationService.
func (s *Server) SetPullRequestWorkflow(ctx context.Context, req *connect.Request[provav1.SetPullRequestWorkflowRequest]) (*connect.Response[provav1.SetPullRequestWorkflowResponse], error) {
	m := req.Msg
	id, err := parseID("application_id", m.GetApplicationId())
	if err != nil {
		return nil, err
	}
	if !store.ValidWorkflow(m.GetMode()) {
		return nil, invalid("mode must be ready, draft or draft-automerge")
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
		if rw.GetMode() != "" && !store.ValidWorkflow(rw.GetMode()) {
			return nil, invalid("a repository's mode must be empty, ready, draft or draft-automerge")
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
	for _, t := range targets {
		if !t.Enabled {
			continue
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
