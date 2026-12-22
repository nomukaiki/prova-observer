package api_test

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// providerRoles makes the deployment take roles from its identity provider.
func providerRoles(t *testing.T) func(*api.Options) {
	return func(o *api.Options) {
		roles, err := auth.ParseRoles("/groups", "", `[{"value":"admins","team_role":"owner"}]`, "")
		if err != nil {
			t.Fatal(err)
		}
		s, err := auth.NewSessions(context.Background(), auth.SessionsOptions{Store: o.Store, PublicURL: "http://a.test", Issuer: fakeIssuer(t),
			ClientID: "id", ClientSecret: "s", OrgID: func(r *http.Request) (uuid.UUID, error) { return o.ResolveOrganization(r) }, Roles: roles})
		if err != nil {
			t.Fatal(err)
		}
		o.Sessions, o.Auth.Sessions = s, s
	}
}

// TestProviderRolesInTheAPI: while the provider manages roles nobody is invited or promoted
// in Prova, people can still be removed, and saving an application's access keeps the
// provider's members apart from the ones added by hand.
func TestProviderRolesInTheAPI(t *testing.T) {
	e := setup(t, providerRoles(t))
	ctx := context.Background()
	owner, alice, bob, carol := e.join(t, e.orgA, store.RoleOwner), e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	o := e.personAccess("a.test", owner)
	if _, err := o.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: "x@example.com"})); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("inviting: %v", err)
	}
	if _, err := o.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: alice.id.String(), Role: "owner"})); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("promoting: %v", err)
	}
	if _, err := e.personAccess("a.test", alice).SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: alice.id.String(), Role: "owner"})); code(err) != connect.CodePermissionDenied {
		t.Errorf("a member promoting: %v", err)
	}
	ms, err := o.ListMembers(ctx, connect.NewRequest(&provav1.ListMembersRequest{}))
	if err != nil || !ms.Msg.GetProviderRoles() || ms.Msg.GetMembers()[0].GetRolesConfirmTime() != nil {
		t.Fatalf("list: %v %v", ms, err)
	}

	// The provider makes alice an editor and bob a viewer; bob is also added by hand.
	created, err := e.personApps("a.test", alice).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Checkout" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	app := created.Msg.GetApplication()
	for p, role := range map[*person]string{alice: "editor", bob: "viewer"} {
		if _, err := e.st.PG.Exec(ctx, `INSERT INTO app_members (app_id, user_id, role, source) VALUES ($1, $2, $3, 'oidc')`, app.GetId(), p.id, role); err != nil {
			t.Fatal(err)
		}
	}
	save := func(env *env, as *person, members ...*provav1.ApplicationMember) *provav1.Application {
		t.Helper()
		res, err := env.personApps("a.test", as).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true, Members: members}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetApplication()
	}
	roles := func(ms []*provav1.ApplicationMember) map[string]string {
		out := map[string]string{}
		for _, m := range ms {
			out[m.GetUserId()] = m.GetRole()
		}
		return out
	}
	// Alice restricts it: she edits through the provider, so she gets no second role that
	// would outlive it.
	got := save(e, alice)
	if len(got.GetMembers()) != 0 || len(roles(got.GetProviderMembers())) != 2 || got.GetMyRole() != "editor" {
		t.Fatalf("after restricting: %v", got)
	}
	// Echoing members back, as the page does, keeps both lists as they are.
	got = save(e, alice, &provav1.ApplicationMember{UserId: carol.id.String(), Role: "viewer"}, &provav1.ApplicationMember{UserId: bob.id.String(), Role: "editor"})
	got = save(e, alice, got.GetMembers()...)
	if m, p := roles(got.GetMembers()), roles(got.GetProviderMembers()); len(m) != 2 || m[bob.id.String()] != "editor" || len(p) != 2 || p[bob.id.String()] != "viewer" || p[alice.id.String()] != "editor" {
		t.Fatalf("members %v, from the provider %v", m, p)
	}
	if r, err := e.st.AppRole(ctx, e.orgA, app.GetName(), bob.id); err != nil || r != "editor" {
		t.Fatalf("bob's higher role: %q %v", r, err)
	}

	if _, err := o.RemoveMember(ctx, connect.NewRequest(&provav1.RemoveMemberRequest{UserId: carol.id.String()})); err != nil {
		t.Errorf("removing: %v", err)
	}
}

// TestProviderRolesTurnedOff: application roles left from the provider are ordinary members
// once it no longer manages roles, so they can be seen and removed.
func TestProviderRolesTurnedOff(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice, bob := e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	apps := e.personApps("a.test", alice)
	created, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Old" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.GetApplication().GetId()
	set := func(ms ...*provav1.ApplicationMember) *provav1.Application {
		t.Helper()
		res, err := apps.SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: id, Restricted: true, Members: ms}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetApplication()
	}
	set(&provav1.ApplicationMember{UserId: bob.id.String(), Role: "viewer"})
	if _, err := e.st.PG.Exec(ctx, `INSERT INTO app_members (app_id, user_id, role, source) VALUES ($1, $2, 'editor', 'oidc')`, id, bob.id); err != nil {
		t.Fatal(err)
	}
	got, err := apps.GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: id}))
	if err != nil {
		t.Fatal(err)
	}
	a := got.Msg.GetApplication()
	if len(a.GetMembers()) != 2 || len(a.GetProviderMembers()) != 0 {
		t.Fatalf("members %v, provider %v", a.GetMembers(), a.GetProviderMembers())
	}
	set()
	if r, err := e.st.AppRole(ctx, e.orgA, created.Msg.GetApplication().GetName(), bob.id); err != nil || r != "" {
		t.Fatalf("removed, but still %q %v", r, err)
	}
}
