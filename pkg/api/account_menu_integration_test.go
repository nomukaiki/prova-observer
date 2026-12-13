package api_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestGetMeAccountMenu: GetMe carries the distribution's menu for people, asked with the
// request's team and the person, and never for agents (ADR 0033).
func TestGetMeAccountMenu(t *testing.T) {
	var gotTeam, gotUser uuid.UUID
	e := setup(t, func(o *api.Options) {
		o.AccountMenu = func(_ context.Context, team, user uuid.UUID) (*api.AccountMenu, error) {
			gotTeam, gotUser = team, user
			return &api.AccountMenu{
				Teams:   []api.AccountMenuTeam{{Name: "Web", URL: "https://web.example", Current: true, Role: store.RoleMember}, {Name: "Ops", URL: "https://ops.example", Role: store.RoleOwner}},
				Links:   []api.AccountMenuLink{{Label: "Create a team", URL: "https://account.example/#create"}},
				TopLink: &api.AccountMenuLink{Label: "Invite people", URL: "https://account.example/invite"},
			}, nil
		}
	})
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	me, err := e.personAccess("a.test", alice).GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	m := me.Msg.GetAccountMenu()
	if len(m.GetTeams()) != 2 || !m.GetTeams()[0].GetCurrent() || m.GetTeams()[1].GetRole() != "owner" || m.GetLinks()[0].GetLabel() != "Create a team" || m.GetTopLink().GetLabel() != "Invite people" {
		t.Fatalf("menu: %+v", m)
	}
	if gotTeam != e.orgA || gotUser != alice.id {
		t.Fatalf("asked for team %s user %s", gotTeam, gotUser)
	}
	agent, err := provav1connect.NewAccessServiceClient(e.http("a.test", e.agentA), e.srv.URL+"/api").GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || agent.Msg.GetAccountMenu() != nil {
		t.Fatalf("agent: %+v %v", agent.Msg.GetAccountMenu(), err)
	}
}
