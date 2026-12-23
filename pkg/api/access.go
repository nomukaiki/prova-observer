package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/buildinfo"
	"github.com/nomukaiki/prova-observer/pkg/setup"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// GetMe implements AccessService.
func (s *Server) GetMe(ctx context.Context, _ *connect.Request[provav1.GetMeRequest]) (*connect.Response[provav1.GetMeResponse], error) {
	p := principal(ctx)
	origin := s.publicURL(ctx)
	out := &provav1.GetMeResponse{
		Kind: string(p.Kind), Id: p.ID, DisplayName: p.Name, Email: p.Email, Role: p.Role, Permissions: p.Permissions(),
		TeamId: p.OrgID.String(), Scopes: p.Scopes, PublicUrl: origin, McpUrl: origin + "/mcp",
		AccountUrl: s.o.AccountURL, Version: buildinfo.Version,
	}
	if org, err := s.st.GetOrg(ctx, p.OrgID); err == nil {
		out.TeamName = org.Name
		out.TeamAddress = s.teamAddress(org)
		if f := s.o.TeamSettingsURL; f != nil {
			out.TeamSettingsUrl = f(org)
		}
		if f := s.o.TeamIconURL; f != nil {
			out.TeamIconUrl = f(ctx, org)
		}
	}
	out.AccountMenu = s.accountMenu(ctx, p)
	out.JoinLinks = s.joinLinks()
	out.TeamInvitations = s.o.Invitations != nil
	if s.o.Sessions != nil && p.SessionCSRF != "" {
		out.SignOutUrl = s.o.Sessions.SignOutPath()
	}
	return connect.NewResponse(out), nil
}

func toAgent(p *auth.Principal, a store.Agent) *provav1.Agent {
	return &provav1.Agent{
		Id: a.ID.String(), Name: a.Name, Source: a.Source, ClientId: a.ClientID, SponsorEmail: a.SponsorEmail,
		CreateTime: ts(a.CreatedAt), LastSeenTime: tsp(a.LastSeenAt), RevokeTime: tsp(a.RevokedAt),
		Roles: a.Roles, CanEdit: a.RevokedAt == nil && canEditAgent(p, a),
	}
}

// canEditAgent reports whether p may change an agent's roles and credentials: the person who sponsors it,
// a team admin or the operator (ADR 0043, 0052).
func canEditAgent(p *auth.Principal, a store.Agent) bool {
	if p == nil || !p.Can(auth.ScopeAdmin) {
		return false
	}
	return p.Has(auth.PermAllClients) || (p.Kind == auth.KindUser && p.UserID != uuid.Nil && a.SponsorUserID == p.UserID)
}

// editableAgent loads an agent whose credentials the caller may change (canEditAgent).
func (s *Server) editableAgent(ctx context.Context, id uuid.UUID) (store.Agent, error) {
	p := principal(ctx)
	a, err := s.st.GetAgent(ctx, p.OrgID, id)
	if err != nil {
		return a, storeErr(err, "agent")
	}
	if !canEditAgent(p, a) {
		return a, connect.NewError(connect.CodePermissionDenied, errors.New("only the person who connected this MCP client or a team admin can change it"))
	}
	return a, nil
}

// agentRoles checks roles for an agent: "builder" and/or "reviewer", each once, in that
// order; empty means builder.
func agentRoles(in []string) ([]string, error) {
	if len(in) == 0 {
		return []string{store.RoleBuilder}, nil
	}
	var out []string
	for _, r := range []string{store.RoleBuilder, store.RoleReviewer} {
		if slices.Contains(in, r) {
			out = append(out, r)
		}
	}
	for _, r := range in {
		if r != store.RoleBuilder && r != store.RoleReviewer {
			return nil, invalid("role %q is not builder or reviewer", r)
		}
	}
	return out, nil
}

func agentName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 100 {
		return "", invalid("name is required (at most 100 characters), for example Claude")
	}
	return n, nil
}

// setupPrompt is the prompt for client (see setup.Client*). With token it is the variant
// for an agent token; it holds no secret either way: the token is returned in its own
// field and reaches the agent through PROVA_TOKEN.
func (s *Server) setupPrompt(ctx context.Context, client string, token bool) string {
	origin := s.publicURL(ctx)
	return setup.Render(setup.Options{PublicURL: origin, MCPURL: origin + "/mcp", Token: token, Client: client})
}

func setupClient(c string) (string, error) {
	if !setup.KnownClient(c) {
		return "", invalid("client %q is not one of claude-code, codex, cursor, gemini-cli, copilot or empty", c)
	}
	return c, nil
}

// GetSetupPrompt implements AccessService: the prompt in the Add MCP client dialog.
func (s *Server) GetSetupPrompt(ctx context.Context, req *connect.Request[provav1.GetSetupPromptRequest]) (*connect.Response[provav1.GetSetupPromptResponse], error) {
	client, err := setupClient(req.Msg.GetClient())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.GetSetupPromptResponse{SetupPrompt: s.setupPrompt(ctx, client, req.Msg.GetToken())}), nil
}

// CreateAgent implements AccessService: "Add MCP client" in the dashboard.
func (s *Server) CreateAgent(ctx context.Context, req *connect.Request[provav1.CreateAgentRequest]) (*connect.Response[provav1.CreateAgentResponse], error) {
	p := principal(ctx)
	name, err := agentName(req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	client := setup.ClientFromName(name)
	if req.Msg.Client != nil {
		if client, err = setupClient(req.Msg.GetClient()); err != nil {
			return nil, err
		}
	}
	roles, err := agentRoles(req.Msg.GetRoles())
	if err != nil {
		return nil, err
	}
	tok, err := tokens.New(tokens.Agent)
	if err != nil {
		return nil, storeErr(err, "agent")
	}
	a, err := s.st.CreateTokenAgent(ctx, p.OrgID, p.UserID, name, tok.PublicID, tok.SecretHash, roles)
	if err != nil {
		return nil, storeErr(err, "agent")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "agent.create", a.ID.String(), map[string]any{"name": name, "roles": roles})
	return connect.NewResponse(&provav1.CreateAgentResponse{Agent: toAgent(p, a), Token: tok.String(), SetupPrompt: s.setupPrompt(ctx, client, true)}), nil
}

// ListAgents implements AccessService.
func (s *Server) ListAgents(ctx context.Context, _ *connect.Request[provav1.ListAgentsRequest]) (*connect.Response[provav1.ListAgentsResponse], error) {
	p := principal(ctx)
	agents, err := s.st.ListAgents(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "agents")
	}
	paused := map[uuid.UUID]bool{}
	if s.st.RolesMaxAge > 0 {
		members, err := s.st.ListMembers(ctx, p.OrgID)
		if err != nil {
			return nil, storeErr(err, "members")
		}
		for _, m := range members {
			paused[m.UserID] = m.Paused
		}
	}
	out := &provav1.ListAgentsResponse{}
	for _, a := range agents {
		x := toAgent(p, a)
		x.Paused = a.RevokedAt == nil && paused[a.SponsorUserID]
		out.Agents = append(out.Agents, x)
	}
	return connect.NewResponse(out), nil
}

// RotateAgentToken implements AccessService. The old token stops working immediately.
func (s *Server) RotateAgentToken(ctx context.Context, req *connect.Request[provav1.RotateAgentTokenRequest]) (*connect.Response[provav1.RotateAgentTokenResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	a, err := s.editableAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	tok, err := tokens.New(tokens.Agent)
	if err != nil {
		return nil, storeErr(err, "agent")
	}
	if err := s.st.RotateAgentToken(ctx, p.OrgID, id, tok.PublicID, tok.SecretHash); err != nil {
		return nil, storeErr(err, "agent")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "agent.rotate", id.String(), nil)
	return connect.NewResponse(&provav1.RotateAgentTokenResponse{Token: tok.String(), SetupPrompt: s.setupPrompt(ctx, setup.ClientFromName(a.Name), true)}), nil
}

// RevokeAgent implements AccessService.
func (s *Server) RevokeAgent(ctx context.Context, req *connect.Request[provav1.RevokeAgentRequest]) (*connect.Response[provav1.RevokeAgentResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if _, err := s.editableAgent(ctx, id); err != nil {
		return nil, err
	}
	if err := s.st.RevokeAgent(ctx, p.OrgID, id); err != nil {
		return nil, storeErr(err, "agent")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "agent.revoke", id.String(), nil)
	return connect.NewResponse(&provav1.RevokeAgentResponse{}), nil
}

// SetAgentRoles implements AccessService: what an MCP client may do (ADR 0043). Its sponsor
// or a team owner may change it.
func (s *Server) SetAgentRoles(ctx context.Context, req *connect.Request[provav1.SetAgentRolesRequest]) (*connect.Response[provav1.SetAgentRolesResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if len(req.Msg.GetRoles()) == 0 {
		return nil, invalid("give at least one role: builder or reviewer")
	}
	roles, err := agentRoles(req.Msg.GetRoles())
	if err != nil {
		return nil, err
	}
	a, err := s.editableAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.RevokedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this MCP client was revoked"))
	}
	if err := s.st.SetAgentRoles(ctx, p.OrgID, id, roles); err != nil {
		return nil, storeErr(err, "agent")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "agent.roles", id.String(), map[string]any{"roles": roles})
	a.Roles = roles
	return connect.NewResponse(&provav1.SetAgentRolesResponse{Agent: toAgent(p, a)}), nil
}

func checkScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return slices.Clone(auth.AgentScopes), nil
	}
	for _, sc := range scopes {
		if !slices.Contains(auth.AgentScopes, sc) {
			return nil, invalid("scope %q is not one of %s", sc, strings.Join(auth.AgentScopes, ", "))
		}
	}
	return scopes, nil
}

func checkRepos(repos []string) error {
	for _, r := range repos {
		if _, _, err := store.SplitRepo(r); err != nil {
			return invalid("repository %q must be OWNER/REPO", r)
		}
	}
	return nil
}

func toAPIToken(t store.APIToken) *provav1.ApiToken {
	return &provav1.ApiToken{
		Id: t.ID.String(), Name: t.Name, Prefix: tokens.DisplayPrefix(tokens.API, t.PublicID), Scopes: t.Scopes, Repositories: t.Repositories,
		CreateTime: ts(t.CreatedAt), ExpireTime: ts(t.ExpiresAt), LastUsedTime: tsp(t.LastUsedAt),
	}
}

// CreateApiToken implements AccessService (CI fallback when OIDC is not available).
func (s *Server) CreateApiToken(ctx context.Context, req *connect.Request[provav1.CreateApiTokenRequest]) (*connect.Response[provav1.CreateApiTokenResponse], error) {
	p, m := principal(ctx), req.Msg
	name, err := agentName(m.GetName())
	if err != nil {
		return nil, err
	}
	scopes, err := checkScopes(m.GetScopes())
	if err != nil {
		return nil, err
	}
	if err := checkRepos(m.GetRepositories()); err != nil {
		return nil, err
	}
	days := m.GetTtlDays()
	if days == 0 {
		days = 90
	}
	if days < 1 || days > 366 {
		return nil, invalid("ttl_days must be between 1 and 366")
	}
	tok, err := tokens.New(tokens.API)
	if err != nil {
		return nil, storeErr(err, "token")
	}
	t, err := s.st.CreateAPIToken(ctx, store.APIToken{
		OrgID: p.OrgID, Name: name, PublicID: tok.PublicID, SecretHash: tok.SecretHash, Scopes: scopes,
		Repositories: m.GetRepositories(), ExpiresAt: time.Now().Add(time.Duration(days) * 24 * time.Hour),
	}, p.UserID)
	if err != nil {
		return nil, storeErr(err, "token")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "api_token.create", t.ID.String(), map[string]any{"name": name})
	return connect.NewResponse(&provav1.CreateApiTokenResponse{ApiToken: toAPIToken(t), Token: tok.String()}), nil
}

// ListApiTokens implements AccessService.
func (s *Server) ListApiTokens(ctx context.Context, _ *connect.Request[provav1.ListApiTokensRequest]) (*connect.Response[provav1.ListApiTokensResponse], error) {
	list, err := s.st.ListAPITokens(ctx, principal(ctx).OrgID)
	if err != nil {
		return nil, storeErr(err, "tokens")
	}
	out := &provav1.ListApiTokensResponse{}
	for _, t := range list {
		out.ApiTokens = append(out.ApiTokens, toAPIToken(t))
	}
	return connect.NewResponse(out), nil
}

// RevokeApiToken implements AccessService.
func (s *Server) RevokeApiToken(ctx context.Context, req *connect.Request[provav1.RevokeApiTokenRequest]) (*connect.Response[provav1.RevokeApiTokenResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	t, err := s.st.GetAPIToken(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "token")
	}
	if !p.Has(auth.PermAllClients) && (p.UserID == uuid.Nil || t.CreatedBy != p.UserID) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the person who created this API token or a team admin can revoke it"))
	}
	if err := s.st.RevokeAPIToken(ctx, p.OrgID, id); err != nil {
		return nil, storeErr(err, "token")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "api_token.revoke", id.String(), nil)
	return connect.NewResponse(&provav1.RevokeApiTokenResponse{}), nil
}

func toPolicy(t store.TrustPolicy) *provav1.TrustPolicy {
	return &provav1.TrustPolicy{Id: t.ID.String(), Issuer: t.Issuer, Audience: t.Audience, Repositories: t.Repositories, RefPattern: t.RefPattern, Scopes: t.Scopes, CreateTime: ts(t.CreatedAt)}
}

// CreateTrustPolicy implements AccessService: lets CI workloads from the listed
// repositories sign in with their OIDC token.
func (s *Server) CreateTrustPolicy(ctx context.Context, req *connect.Request[provav1.CreateTrustPolicyRequest]) (*connect.Response[provav1.CreateTrustPolicyResponse], error) {
	p, in := principal(ctx), req.Msg.GetPolicy()
	if in == nil || len(in.GetRepositories()) == 0 {
		return nil, invalid("policy.repositories is required")
	}
	if err := checkRepos(in.GetRepositories()); err != nil {
		return nil, err
	}
	scopes, err := checkScopes(in.GetScopes())
	if err != nil {
		return nil, err
	}
	issuer := in.GetIssuer()
	if issuer == "" {
		issuer = auth.GitHubActionsIssuer
	}
	if !strings.HasPrefix(issuer, "https://") {
		return nil, invalid("policy.issuer must be an https URL")
	}
	origin := s.publicURL(ctx)
	aud := in.GetAudience()
	if aud == "" {
		aud = origin
	}
	t, err := s.st.CreateTrustPolicy(ctx, store.TrustPolicy{OrgID: p.OrgID, Issuer: issuer, Audience: aud, Repositories: in.GetRepositories(), RefPattern: in.GetRefPattern(), Scopes: scopes})
	if err != nil {
		return nil, storeErr(err, "policy")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "trust_policy.create", t.ID.String(), map[string]any{"repositories": t.Repositories})
	return connect.NewResponse(&provav1.CreateTrustPolicyResponse{Policy: toPolicy(t), WorkflowSnippet: setup.WorkflowSnippet(origin)}), nil
}

// ListTrustPolicies implements AccessService.
func (s *Server) ListTrustPolicies(ctx context.Context, _ *connect.Request[provav1.ListTrustPoliciesRequest]) (*connect.Response[provav1.ListTrustPoliciesResponse], error) {
	ps, err := s.st.ListTrustPolicies(ctx, principal(ctx).OrgID)
	if err != nil {
		return nil, storeErr(err, "policies")
	}
	out := &provav1.ListTrustPoliciesResponse{}
	for _, t := range ps {
		out.Policies = append(out.Policies, toPolicy(t))
	}
	return connect.NewResponse(out), nil
}

// DeleteTrustPolicy implements AccessService.
func (s *Server) DeleteTrustPolicy(ctx context.Context, req *connect.Request[provav1.DeleteTrustPolicyRequest]) (*connect.Response[provav1.DeleteTrustPolicyResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.st.DeleteTrustPolicy(ctx, p.OrgID, id); err != nil {
		return nil, storeErr(err, "policy")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "trust_policy.delete", id.String(), nil)
	return connect.NewResponse(&provav1.DeleteTrustPolicyResponse{}), nil
}
