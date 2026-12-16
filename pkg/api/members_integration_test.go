package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// person is a signed-in person with a browser session in one team.
type person struct {
	id     uuid.UUID
	email  string
	cookie string
	csrf   string
	agent  string // an agent token they sponsor
	apiTok string // an API token they created
}

// join creates a person, makes them a member of org with role and signs them in there.
func (e *env) join(t *testing.T, org uuid.UUID, role string) *person {
	t.Helper()
	ctx := context.Background()
	p := &person{email: "p" + uuid.NewString()[:8] + "@example.com"}
	u, err := e.st.UpsertUser(ctx, store.User{Issuer: "test", Subject: p.email, Email: p.email, EmailVerified: true, Name: p.email})
	if err != nil {
		t.Fatal(err)
	}
	p.id = u.ID
	if _, err := e.st.AddMember(ctx, org, u.ID, role); err != nil {
		t.Fatal(err)
	}
	p.cookie, p.csrf = uuid.NewString(), uuid.NewString()
	if err := e.st.CreateSession(ctx, tokens.Hash(p.cookie), store.Session{UserID: u.ID, OrgID: org, CSRF: p.csrf}, time.Hour); err != nil {
		t.Fatal(err)
	}
	ag, _ := tokens.New(tokens.Agent)
	if _, err := e.st.CreateTokenAgent(ctx, org, u.ID, "Claude", ag.PublicID, ag.SecretHash, nil); err != nil {
		t.Fatal(err)
	}
	p.agent = ag.String()
	at, _ := tokens.New(tokens.API)
	if _, err := e.st.CreateAPIToken(ctx, store.APIToken{OrgID: org, Name: "ci", PublicID: at.PublicID, SecretHash: at.SecretHash,
		Scopes: auth.AgentScopes, ExpiresAt: farFuture()}, u.ID); err != nil {
		t.Fatal(err)
	}
	p.apiTok = at.String()
	return p
}

type sessionTransport struct{ host, cookie, csrf string }

func (s sessionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = s.host
	r.AddCookie(&http.Cookie{Name: "prova_session", Value: s.cookie})
	r.Header.Set("X-Prova-CSRF", s.csrf)
	return http.DefaultTransport.RoundTrip(r)
}

func (e *env) asPerson(host string, p *person) *http.Client {
	return &http.Client{Transport: sessionTransport{host, p.cookie, p.csrf}}
}

func (e *env) personProofs(host string, p *person) provav1connect.ProofServiceClient {
	return provav1connect.NewProofServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

func (e *env) personAccess(host string, p *person) provav1connect.AccessServiceClient {
	return provav1connect.NewAccessServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

func listIDs(t *testing.T, c provav1connect.ProofServiceClient) (map[string]bool, error) {
	t.Helper()
	res, err := c.ListProofs(context.Background(), connect.NewRequest(&provav1.ListProofsRequest{}))
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, p := range res.Msg.GetProofs() {
		ids[p.GetId()] = true
	}
	return ids, nil
}

// TestPeopleOnlySeeTheirTeamsProofs: a person in team A never lists or opens team B's
// proofs, and their session does not work on team B at all.
func TestPeopleOnlySeeTheirTeamsProofs(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	pa := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	pb := e.createProof(t, "b.test", e.agentB, "beta/api"+e.suffix)
	alice := e.join(t, e.orgA, store.RoleOwner)

	ids, err := listIDs(t, e.personProofs("a.test", alice))
	if err != nil {
		t.Fatal(err)
	}
	if !ids[pa.GetId()] || ids[pb.GetId()] {
		t.Fatalf("team A's list: has A %v, has B %v", ids[pa.GetId()], ids[pb.GetId()])
	}
	if _, err := e.personProofs("a.test", alice).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: pb.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("person in A opening B's proof: %v", err)
	}
	if _, err := listIDs(t, e.personProofs("b.test", alice)); code(err) != connect.CodeUnauthenticated {
		t.Fatalf("team A's session on team B: %v", err)
	}
	if _, err := e.personAccess("b.test", alice).ListMembers(ctx, connect.NewRequest(&provav1.ListMembersRequest{})); code(err) != connect.CodeUnauthenticated {
		t.Fatalf("team A's session listing team B's members: %v", err)
	}
	// Members of A are not listed in B and cannot be removed through B.
	bob := e.join(t, e.orgB, store.RoleOwner)
	if _, err := e.personAccess("a.test", alice).RemoveMember(ctx, connect.NewRequest(&provav1.RemoveMemberRequest{UserId: bob.id.String()})); code(err) != connect.CodeNotFound {
		t.Fatalf("A's owner removing B's owner: %v", err)
	}
	res, err := e.personAccess("b.test", bob).ListMembers(ctx, connect.NewRequest(&provav1.ListMembersRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range res.Msg.GetMembers() {
		if m.GetUserId() == alice.id.String() {
			t.Fatal("team B lists a member of team A")
		}
	}
}

// TestOnlyAdminsManagePeople: members, agents and API tokens cannot invite, remove or
// promote anyone; the last admin stays.
func TestOnlyAdminsManagePeople(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner := e.join(t, e.orgA, store.RoleOwner)
	member := e.join(t, e.orgA, store.RoleMember)
	m := e.personAccess("a.test", member)

	if _, err := m.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: "x@example.com"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member inviting: %v", err)
	}
	if _, err := m.RemoveMember(ctx, connect.NewRequest(&provav1.RemoveMemberRequest{UserId: owner.id.String()})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member removing the owner: %v", err)
	}
	if _, err := m.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: member.id.String(), Role: "owner"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member promoting themselves: %v", err)
	}
	if _, err := m.ListMembers(ctx, connect.NewRequest(&provav1.ListMembersRequest{})); err != nil {
		t.Fatalf("member listing members: %v", err)
	}
	for name, tok := range map[string]string{"agent": member.agent, "API token": member.apiTok} {
		acc := provav1connect.NewAccessServiceClient(e.http("a.test", tok), e.srv.URL+"/api")
		if _, err := acc.ListMembers(ctx, connect.NewRequest(&provav1.ListMembersRequest{})); code(err) != connect.CodePermissionDenied {
			t.Fatalf("%s listing members: %v", name, err)
		}
		if _, err := acc.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: "x@example.com"})); code(err) != connect.CodePermissionDenied {
			t.Fatalf("%s inviting: %v", name, err)
		}
	}

	o := e.personAccess("a.test", owner)
	if _, err := o.RemoveMember(ctx, connect.NewRequest(&provav1.RemoveMemberRequest{UserId: owner.id.String()})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("last owner leaving: %v", err)
	}
	if _, err := o.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: owner.id.String(), Role: "member"})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("last owner stepping down: %v", err)
	}
	inv, err := o.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: " New@Example.com "}))
	if err != nil {
		t.Fatal(err)
	}
	if inv.Msg.GetInvitation().GetEmail() != "new@example.com" || inv.Msg.GetInvitation().GetRole() != "member" {
		t.Fatalf("invitation: %+v", inv.Msg.GetInvitation())
	}
	if _, err := o.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: member.email})); code(err) != connect.CodeAlreadyExists {
		t.Fatalf("inviting a member: %v", err)
	}
	if _, err := o.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: member.id.String(), Role: "owner"})); err != nil {
		t.Fatalf("owner promoting a member: %v", err)
	}
	// Now two owners: one may step down, and a member may always leave.
	if _, err := o.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: owner.id.String(), Role: "member"})); err != nil {
		t.Fatalf("owner stepping down with another owner: %v", err)
	}
	if _, err := e.personAccess("a.test", owner).RemoveMember(ctx, connect.NewRequest(&provav1.RemoveMemberRequest{UserId: owner.id.String()})); err != nil {
		t.Fatalf("member leaving: %v", err)
	}
}

// TestRemovedMemberLosesAccess: removal ends the person's session and revokes the MCP
// clients and API tokens they created, at once.
func TestRemovedMemberLosesAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner := e.join(t, e.orgA, store.RoleOwner)
	gone := e.join(t, e.orgA, store.RoleMember)
	e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)

	creds := map[string]provav1connect.ProofServiceClient{
		"session":   e.personProofs("a.test", gone),
		"agent":     e.proofs("a.test", gone.agent),
		"API token": e.proofs("a.test", gone.apiTok),
	}
	for name, c := range creds {
		if _, err := listIDs(t, c); err != nil {
			t.Fatalf("%s before removal: %v", name, err)
		}
	}
	if _, err := e.personAccess("a.test", owner).RemoveMember(ctx, connect.NewRequest(&provav1.RemoveMemberRequest{UserId: gone.id.String()})); err != nil {
		t.Fatal(err)
	}
	for name, c := range creds {
		if _, err := listIDs(t, c); code(err) != connect.CodeUnauthenticated {
			t.Fatalf("%s after removal: %v", name, err)
		}
	}
	if _, err := listIDs(t, e.personProofs("a.test", owner)); err != nil {
		t.Fatalf("owner after removing someone: %v", err)
	}
}

// TestSetupPromptAndAgentClient: the Add MCP client dialog's prompts (OAuth by default,
// token on request, never a secret) and a token agent whose client is named explicitly.
func TestSetupPromptAndAgentClient(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	acc := e.personAccess("a.test", e.join(t, e.orgA, "member"))
	oauth, err := acc.GetSetupPrompt(ctx, connect.NewRequest(&provav1.GetSetupPromptRequest{Client: "codex"}))
	if err != nil || !strings.Contains(oauth.Msg.GetSetupPrompt(), "codex mcp login prova") || strings.Contains(oauth.Msg.GetSetupPrompt(), "PROVA_TOKEN") {
		t.Fatalf("OAuth prompt: %v %q", err, oauth.Msg.GetSetupPrompt())
	}
	tok, err := acc.GetSetupPrompt(ctx, connect.NewRequest(&provav1.GetSetupPromptRequest{Client: "codex", Token: true}))
	if err != nil || !strings.Contains(tok.Msg.GetSetupPrompt(), "--bearer-token-env-var PROVA_TOKEN") {
		t.Fatalf("token prompt: %v %q", err, tok.Msg.GetSetupPrompt())
	}
	if _, err := acc.GetSetupPrompt(ctx, connect.NewRequest(&provav1.GetSetupPromptRequest{Client: "aider"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown client: %v", err)
	}
	// The name says nothing about the client; the explicit client picks the prompt.
	client := "cursor"
	res, err := acc.CreateAgent(ctx, connect.NewRequest(&provav1.CreateAgentRequest{Name: "Laptop in CI", Client: &client}))
	if err != nil || res.Msg.GetAgent().GetName() != "Laptop in CI" || !strings.Contains(res.Msg.GetSetupPrompt(), "${env:PROVA_TOKEN}") ||
		strings.Contains(res.Msg.GetSetupPrompt(), res.Msg.GetToken()) {
		t.Fatalf("CreateAgent with client: %v %+v", err, res)
	}
}
