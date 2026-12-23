package api

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/setup"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Applications (ADR 0017). Reading needs proofs:read; changes need a person (admin scope).

var proofCheckModes = map[string]bool{"": true, "remind": true, "block": true, "off": true}

func toRepository(r store.Repository) *provav1.Repository {
	out := &provav1.Repository{
		Id: r.ID.String(), FullName: r.FullName(), Provider: r.Provider, DefaultBranch: r.DefaultBranch,
		AppInstalled: r.InstallationID != 0, ProofCount: int32(r.ProofCount), Connection: r.Connection,
		ApplicationName: r.AppName, PrWorkflow: r.PRWorkflow, PrWorkflowOverride: r.PRWorkflowOverride,
		PrWorkflowVariable: r.PRWorkflowVariable, PrWorkflowError: r.PRWorkflowError, PrWorkflowFound: r.PRWorkflowFound,
	}
	if r.AppID != uuid.Nil {
		out.ApplicationId = r.AppID.String()
	}
	return out
}

func toApplication(a store.App, repos []store.Repository) *provav1.Application {
	out := &provav1.Application{
		Id: a.ID.String(), Name: a.Name, Description: a.Description,
		Automation: &provav1.ApplicationAutomation{
			ArchiveOnMerge: a.Automation.ArchiveOnMerge, ArchiveOnClose: a.Automation.ArchiveOnClose,
			PrComment: a.Automation.PRComment, ProofCheck: a.Automation.ProofCheck, PrHandoff: a.Automation.PRHandoff,
		},
		ProofCount: int32(a.ProofCount), InboxCount: int32(a.InboxCount), InboxUnviewedCount: int32(a.InboxUnviewed),
		CreateTime: ts(a.CreatedAt), LastProofTime: tsp(a.LastProofAt), Restricted: a.Restricted,
		PrWorkflow: a.PRWorkflow, SetPrWorkflowVariable: a.SetWorkflowVariable, WithoutRepository: a.WithoutRepository, ReviewRule: a.ReviewRule,
	}
	for _, r := range repos {
		if r.AppID == a.ID {
			out.Repositories = append(out.Repositories, toRepository(r))
		}
	}
	return out
}

func (s *Server) loadApp(ctx context.Context, ref string) (store.App, []store.Repository, error) {
	p := principal(ctx)
	rd := reader(ctx)
	a, err := s.st.GetApp(ctx, p.OrgID, strings.TrimSpace(ref), viewer(p), rd)
	if err != nil {
		return a, nil, storeErr(err, "application")
	}
	repos, err := s.st.ListRepositories(ctx, p.OrgID)
	return a, repos, storeErr(err, "repositories")
}

// editableApp loads an application the caller may change (an editor of it, or any person
// when it is not restricted; team admins always).
func (s *Server) editableApp(ctx context.Context, ref string) (store.App, error) {
	a, _, err := s.loadApp(ctx, ref)
	if err != nil {
		return a, err
	}
	role, err := s.appRole(ctx, a.Name)
	if err != nil {
		return a, err
	}
	return a, roleErr(role, true, "application")
}

// fullApplication is an application with its members and the caller's role.
func (s *Server) fullApplication(ctx context.Context, a store.App, repos []store.Repository) (*provav1.Application, error) {
	out := toApplication(a, repos)
	role, err := s.appRole(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	out.MyRole = role
	if err := s.addPeople(ctx, out); err != nil {
		return nil, err
	}
	if a.Restricted {
		ms, err := s.st.AppMembers(ctx, a.OrgID, a.ID)
		if err != nil {
			return nil, storeErr(err, "members")
		}
		for _, m := range ms {
			x := &provav1.ApplicationMember{UserId: m.UserID.String(), Email: m.Email, Name: m.Name, Role: m.Role}
			switch {
			case m.Source == store.AppRoleProvider && s.providerRoles():
				out.ProviderMembers = append(out.ProviderMembers, x)
			case len(out.Members) > 0 && out.Members[len(out.Members)-1].UserId == x.UserId:
				// The provider no longer manages roles, but gave this person one while it did.
				last := out.Members[len(out.Members)-1]
				last.Role = store.HigherAppRole(last.Role, x.Role)
			default:
				out.Members = append(out.Members, x)
			}
		}
	}
	return out, nil
}

func appNameArg(v string) (string, error) {
	name, err := normalizeApp(v)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", invalid("name is required")
	}
	return name, nil
}

func appStoreErr(err error) error {
	if errors.Is(err, store.ErrAppExists) {
		return connect.NewError(connect.CodeAlreadyExists, errors.New("an application with that name already exists; merge into it instead"))
	}
	return storeErr(err, "application")
}

// ListApplications implements ApplicationService.
func (s *Server) ListApplications(ctx context.Context, _ *connect.Request[provav1.ListApplicationsRequest]) (*connect.Response[provav1.ListApplicationsResponse], error) {
	p := principal(ctx)
	rd := reader(ctx)
	apps, err := s.st.ListApps(ctx, p.OrgID, viewer(p), rd)
	if err != nil {
		return nil, storeErr(err, "applications")
	}
	repos, err := s.st.ListRepositories(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "repositories")
	}
	out := &provav1.ListApplicationsResponse{GithubAppInstallUrl: s.installURL(ctx)}
	for _, a := range apps {
		v := toApplication(a, repos)
		if v.MyRole, err = s.appRole(ctx, a.Name); err != nil {
			return nil, err
		}
		out.Applications = append(out.Applications, v)
	}
	if err := s.addPeople(ctx, out.Applications...); err != nil {
		return nil, err
	}
	for _, r := range repos {
		if r.AppID == uuid.Nil {
			out.UnassignedRepositories = append(out.UnassignedRepositories, toRepository(r))
		}
	}
	return connect.NewResponse(out), nil
}

// GetApplication implements ApplicationService.
func (s *Server) GetApplication(ctx context.Context, req *connect.Request[provav1.GetApplicationRequest]) (*connect.Response[provav1.GetApplicationResponse], error) {
	a, repos, err := s.loadApp(ctx, req.Msg.GetApplication())
	if err != nil {
		return nil, err
	}
	origin := s.publicURL(ctx)
	full, err := s.fullApplication(ctx, a, repos)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.GetApplicationResponse{
		Application: full,
		Setup: &provav1.ApplicationSetup{
			AgentRule:           setup.RuleBlock(),
			PrProofSection:      setup.PRProofSection(),
			AppHint:             setup.AppHint(a.Name, a.ID.String()),
			GithubAppInstallUrl: s.installURL(ctx),
			McpUrl:              origin + "/mcp",
			AgentPrompt:         setup.AgentPromptWorkflow(origin, a.Name, a.ID.String(), s.workflowSummary(ctx, a.OrgID, a.PRWorkflow)),
			CiPrompt:            setup.CIPrompt(origin),
			PrWorkflowGuideUrl:  origin + "/setup/pr-workflow.md",
			StandalonePrompt:    setup.StandalonePrompt(origin, a.Name, a.ID.String()),
			StandaloneRule:      setup.StandaloneRule(a.Name, a.ID.String()),
		},
	}), nil
}

// CreateApplication implements ApplicationService.
func (s *Server) CreateApplication(ctx context.Context, req *connect.Request[provav1.CreateApplicationRequest]) (*connect.Response[provav1.CreateApplicationResponse], error) {
	m := req.Msg
	name, err := appNameArg(m.GetName())
	if err != nil {
		return nil, err
	}
	if err := validateText("description", m.GetDescription(), 500); err != nil {
		return nil, err
	}
	if m.GetWithoutRepository() && len(m.GetRepositories()) > 0 {
		return nil, invalid("without_repository and repositories cannot be combined")
	}
	p := principal(ctx)
	type repoRef struct{ owner, name string }
	var refs []repoRef
	for _, full := range m.GetRepositories() {
		owner, rn, err := store.SplitRepo(full)
		if err != nil {
			return nil, invalid("repositories must be OWNER/REPO")
		}
		refs = append(refs, repoRef{owner, rn})
	}
	a, err := s.st.CreateApp(ctx, p.OrgID, name, strings.TrimSpace(m.GetDescription()), m.GetWithoutRepository())
	if err != nil {
		return nil, appStoreErr(err)
	}
	var joined []uuid.UUID
	for _, r := range refs {
		repo, err := s.st.EnsureRepository(ctx, p.OrgID, r.owner, r.name)
		if err != nil {
			return nil, storeErr(err, "repository")
		}
		if err := s.st.SetRepositoryApp(ctx, p.OrgID, repo.ID, a.ID); err != nil {
			return nil, storeErr(err, "repository")
		}
		joined = append(joined, repo.ID)
	}
	s.writeWorkflows(ctx, p.OrgID, uuid.Nil, joined, nil)
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.create", a.ID.String(), map[string]any{"name": name})
	a, repos, err := s.loadApp(ctx, a.ID.String())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.CreateApplicationResponse{Application: toApplication(a, repos)}), nil
}

// UpdateApplication implements ApplicationService.
func (s *Server) UpdateApplication(ctx context.Context, req *connect.Request[provav1.UpdateApplicationRequest]) (*connect.Response[provav1.UpdateApplicationResponse], error) {
	m := req.Msg
	id, err := parseID("id", m.GetId())
	if err != nil {
		return nil, err
	}
	u := store.AppUpdate{WithoutRepository: m.WithoutRepository}
	if m.Name != nil {
		name, err := appNameArg(m.GetName())
		if err != nil {
			return nil, err
		}
		u.Name = &name
	}
	if m.Description != nil {
		d := strings.TrimSpace(m.GetDescription())
		if err := validateText("description", d, 500); err != nil {
			return nil, err
		}
		u.Description = &d
	}
	if au := m.GetAutomation(); au != nil {
		if !proofCheckModes[au.GetProofCheck()] {
			return nil, invalid("proof_check must be remind, block or off")
		}
		u.Automation = &store.Automation{ArchiveOnMerge: au.GetArchiveOnMerge(), ArchiveOnClose: au.GetArchiveOnClose(), PRComment: au.GetPrComment(), ProofCheck: au.GetProofCheck(), PRHandoff: au.GetPrHandoff()}
	}
	p := principal(ctx)
	if _, err := s.editableApp(ctx, id.String()); err != nil {
		return nil, err
	}
	if err := s.st.UpdateApp(ctx, p.OrgID, id, u); err != nil {
		return nil, appStoreErr(err)
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.update", id.String(), nil)
	a, repos, err := s.loadApp(ctx, id.String())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.UpdateApplicationResponse{Application: toApplication(a, repos)}), nil
}

// DeleteApplication implements ApplicationService.
func (s *Server) DeleteApplication(ctx context.Context, req *connect.Request[provav1.DeleteApplicationRequest]) (*connect.Response[provav1.DeleteApplicationResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	p := principal(ctx)
	if _, err := s.editableApp(ctx, id.String()); err != nil {
		return nil, err
	}
	if err := s.changingPeople(ctx, func() error { return s.st.DeleteApp(ctx, p.OrgID, id) }); err != nil {
		return nil, storeErr(err, "application")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.delete", id.String(), nil)
	return connect.NewResponse(&provav1.DeleteApplicationResponse{}), nil
}

// MergeApplication implements ApplicationService.
func (s *Server) MergeApplication(ctx context.Context, req *connect.Request[provav1.MergeApplicationRequest]) (*connect.Response[provav1.MergeApplicationResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	into, err := parseID("into_id", req.Msg.GetIntoId())
	if err != nil {
		return nil, err
	}
	if id == into {
		return nil, invalid("an application cannot merge into itself")
	}
	p := principal(ctx)
	for _, ref := range []uuid.UUID{id, into} {
		if _, err := s.editableApp(ctx, ref.String()); err != nil {
			return nil, err
		}
	}
	if err := s.changingPeople(ctx, func() error { return s.st.MergeApp(ctx, p.OrgID, id, into) }); err != nil {
		return nil, storeErr(err, "application")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.merge", id.String(), map[string]any{"into": into.String()})
	s.writeWorkflows(ctx, p.OrgID, into, nil, nil)
	a, repos, err := s.loadApp(ctx, into.String())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.MergeApplicationResponse{Application: toApplication(a, repos)}), nil
}

// SetRepositoryApplication implements ApplicationService.
func (s *Server) SetRepositoryApplication(ctx context.Context, req *connect.Request[provav1.SetRepositoryApplicationRequest]) (*connect.Response[provav1.SetRepositoryApplicationResponse], error) {
	m := req.Msg
	owner, name, err := store.SplitRepo(m.GetRepository())
	if err != nil {
		return nil, invalid("repository must be OWNER/REPO")
	}
	app := uuid.Nil
	if m.GetApplicationId() != "" {
		if app, err = parseID("application_id", m.GetApplicationId()); err != nil {
			return nil, err
		}
	}
	p := principal(ctx)
	if app != uuid.Nil {
		if _, err := s.editableApp(ctx, app.String()); err != nil {
			return nil, err
		}
	}
	repo, err := s.st.EnsureRepository(ctx, p.OrgID, owner, name)
	if err != nil {
		return nil, storeErr(err, "repository")
	}
	// Taking a repository away from an app needs an editor of that app too.
	if repos, err := s.st.ListRepositories(ctx, p.OrgID); err == nil {
		for _, r := range repos {
			if r.ID == repo.ID && r.AppID != uuid.Nil && r.AppID != app {
				if _, err := s.editableApp(ctx, r.AppID.String()); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := s.st.SetRepositoryApp(ctx, p.OrgID, repo.ID, app); err != nil {
		return nil, storeErr(err, "application")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.repository", repo.ID.String(), map[string]any{"repository": repo.FullName(), "app": m.GetApplicationId()})
	s.writeWorkflows(ctx, p.OrgID, uuid.Nil, []uuid.UUID{repo.ID}, nil)
	repos, err := s.st.ListRepositories(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "repositories")
	}
	for _, r := range repos {
		if r.ID == repo.ID {
			return connect.NewResponse(&provav1.SetRepositoryApplicationResponse{Repository: toRepository(r)}), nil
		}
	}
	return nil, storeErr(store.ErrNotFound, "repository")
}

// ConnectRepository implements ApplicationService: agents connect the repository they work
// in to an application at setup (ADR 0020). Unlike SetRepositoryApplication it never takes
// a repository from another application; proofs that name the application still go to it.
func (s *Server) ConnectRepository(ctx context.Context, req *connect.Request[provav1.ConnectRepositoryRequest]) (*connect.Response[provav1.ConnectRepositoryResponse], error) {
	m := req.Msg
	owner, name, err := store.SplitRepo(m.GetRepository())
	if err != nil {
		return nil, invalid("repository must be OWNER/REPO")
	}
	if strings.TrimSpace(m.GetApplication()) == "" {
		return nil, invalid("application is required: its id or name")
	}
	p := principal(ctx)
	if !p.AllowsRepository(owner + "/" + name) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may not use "+owner+"/"+name))
	}
	a, err := s.editableApp(ctx, m.GetApplication())
	if err != nil {
		return nil, err
	}
	repo, err := s.st.EnsureRepository(ctx, p.OrgID, owner, name)
	if err != nil {
		return nil, storeErr(err, "repository")
	}
	got, err := s.st.ClaimRepositoryApp(ctx, p.OrgID, repo.ID, a.ID)
	if err != nil {
		return nil, storeErr(err, "application")
	}
	out := &provav1.ConnectRepositoryResponse{Connected: got == a.ID}
	if out.Connected {
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.repository", repo.ID.String(), map[string]any{"repository": repo.FullName(), "app": a.ID.String()})
		s.writeWorkflows(ctx, p.OrgID, uuid.Nil, []uuid.UUID{repo.ID}, nil)
	}
	a, repos, err := s.loadApp(ctx, a.ID.String())
	if err != nil {
		return nil, err
	}
	if out.Application, err = s.fullApplication(ctx, a, repos); err != nil {
		return nil, err
	}
	for _, r := range repos {
		if r.ID == repo.ID {
			out.Repository = toRepository(r)
			if !out.Connected {
				out.OtherApplication = r.AppName
			}
		}
	}
	return connect.NewResponse(out), nil
}

// providerEditor reports whether the identity provider makes the person an editor of the app.
func (s *Server) providerEditor(ctx context.Context, org, app, user uuid.UUID) (bool, error) {
	if !s.providerRoles() {
		return false, nil
	}
	ms, err := s.st.AppMembers(ctx, org, app)
	if err != nil {
		return false, storeErr(err, "members")
	}
	return slices.ContainsFunc(ms, func(m store.AppMember) bool {
		return m.UserID == user && m.Source == store.AppRoleProvider && m.Role == store.AppEditor
	}), nil
}

// SetApplicationAccess implements ApplicationService.
func (s *Server) SetApplicationAccess(ctx context.Context, req *connect.Request[provav1.SetApplicationAccessRequest]) (*connect.Response[provav1.SetApplicationAccessResponse], error) {
	m := req.Msg
	id, err := parseID("id", m.GetId())
	if err != nil {
		return nil, err
	}
	a, err := s.editableApp(ctx, id.String())
	if err != nil {
		return nil, err
	}
	p := principal(ctx)
	var members []store.AppMember
	seen := map[uuid.UUID]bool{}
	for _, x := range m.GetMembers() {
		uid, err := parseID("members.user_id", x.GetUserId())
		if err != nil {
			return nil, err
		}
		if x.GetRole() != store.AppViewer && x.GetRole() != store.AppEditor {
			return nil, invalid("members.role must be viewer or editor")
		}
		if !seen[uid] {
			seen[uid] = true
			members = append(members, store.AppMember{UserID: uid, Role: x.GetRole()})
		}
	}
	// A person who restricts an app they only see as a member keeps editing it.
	rd := reader(ctx)
	// An editor's role from the identity provider already does that; a role given here on
	// top of it would outlive it.
	if m.GetRestricted() && rd.Limited() {
		has, err := s.providerEditor(ctx, p.OrgID, a.ID, rd.UserID)
		if err != nil {
			return nil, err
		}
		if !has && !seen[rd.UserID] {
			members = append(members, store.AppMember{UserID: rd.UserID})
		}
		for i := range members {
			if !has && members[i].UserID == rd.UserID {
				members[i].Role = store.AppEditor
			}
		}
	}
	if err := s.changingPeople(ctx, func() error {
		return s.st.SetAppAccess(ctx, p.OrgID, a.ID, m.GetRestricted(), members, s.providerRoles())
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, invalid("every member must belong to the team")
		}
		return nil, storeErr(err, "application")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.access", a.ID.String(), map[string]any{"restricted": m.GetRestricted(), "members": len(members)})
	a, repos, err := s.loadApp(ctx, a.ID.String())
	if err != nil {
		return nil, err
	}
	full, err := s.fullApplication(ctx, a, repos)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.SetApplicationAccessResponse{Application: full}), nil
}
