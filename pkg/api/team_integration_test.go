package api_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestOnlyAdminsRenameTheTeam: team admins rename their own team; members, agents and API
// tokens cannot. Without TeamAddress the address cannot change.
func TestOnlyAdminsRenameTheTeam(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner := e.join(t, e.orgA, store.RoleOwner)
	member := e.join(t, e.orgA, store.RoleMember)

	if _, err := e.personAccess("a.test", member).UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Name: "Mine"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member renaming: %v", err)
	}
	for name, tok := range map[string]string{"agent": member.agent, "API token": member.apiTok} {
		acc := provav1connect.NewAccessServiceClient(e.http("a.test", tok), e.srv.URL+"/api")
		if _, err := acc.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Name: "Mine"})); code(err) != connect.CodePermissionDenied {
			t.Fatalf("%s renaming: %v", name, err)
		}
	}
	o := e.personAccess("a.test", owner)
	if _, err := o.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Name: "   "})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank name: %v", err)
	}
	res, err := o.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Name: "  Acme Labs "}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetName() != "Acme Labs" || res.Msg.GetTeamAddress() != nil {
		t.Fatalf("rename: %+v", res.Msg)
	}
	me, err := o.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || me.Msg.GetTeamName() != "Acme Labs" || me.Msg.GetTeamAddress() != nil {
		t.Fatalf("GetMe after rename: %+v %v", me.Msg, err)
	}
	if b, _ := e.st.GetOrg(ctx, e.orgB); b.Name == "Acme Labs" {
		t.Fatal("renamed the other team")
	}
	if _, err := o.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Address: "acme-labs"})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("address without TeamAddress: %v", err)
	}
}

// TestTeamAddressChange: with TeamAddress, GetMe shows the address and UpdateTeam passes a
// new label to the distribution, which may refuse it.
func TestTeamAddressChange(t *testing.T) {
	var got struct {
		org   uuid.UUID
		label string
	}
	e := setup(t, func(o *api.Options) {
		o.TeamAddress = &api.TeamAddress{Prefix: "https://", Suffix: ".prova.test", ForwardDays: 365,
			Change: func(_ context.Context, org uuid.UUID, label string) error {
				if label == "taken" {
					return connect.NewError(connect.CodeAlreadyExists, errors.New("that team address is taken"))
				}
				got.org, got.label = org, label
				return nil
			}}
	})
	ctx := context.Background()
	o := e.personAccess("a.test", e.join(t, e.orgA, store.RoleOwner))
	me, err := o.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	a := me.Msg.GetTeamAddress()
	if a.GetSuffix() != ".prova.test" || a.GetForwardDays() != 365 || a.GetLabel() == "" {
		t.Fatalf("team address: %+v", a)
	}
	if _, err := o.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Address: "taken", Name: "Never"})); code(err) != connect.CodeAlreadyExists {
		t.Fatalf("taken address: %v", err)
	}
	if org, _ := e.st.GetOrg(ctx, e.orgA); org.Name == "Never" {
		t.Fatal("a refused address still renamed the team")
	}
	res, err := o.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Address: " Acme-Labs ", Name: "Acme Labs"}))
	if err != nil {
		t.Fatal(err)
	}
	if got.org != e.orgA || got.label != "acme-labs" {
		t.Fatalf("Change got %v %q", got.org, got.label)
	}
	if res.Msg.GetPublicUrl() != "https://acme-labs.prova.test" || res.Msg.GetTeamAddress().GetLabel() != "acme-labs" || res.Msg.GetName() != "Acme Labs" {
		t.Fatalf("response: %+v", res.Msg)
	}
}
