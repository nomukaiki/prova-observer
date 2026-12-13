package api_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestDistributionInvitations: with Options.Invitations, team admins invite people and manage
// the join link from Settings although AccountURL is set; members cannot (ADR 0034).
func TestDistributionInvitations(t *testing.T) {
	var invs []store.Invitation
	var link *api.JoinLink
	e := setup(t, func(o *api.Options) {
		o.AccountURL = "https://account.example"
		o.Invitations = &api.Invitations{
			List: func(context.Context, uuid.UUID) ([]store.Invitation, error) { return invs, nil },
			Create: func(_ context.Context, org, by uuid.UUID, email, role string) (store.Invitation, string, error) {
				inv := store.Invitation{ID: uuid.New(), Email: email, Role: role, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
				invs = append(invs, inv)
				return inv, "https://account.example/invite/TOKEN", nil
			},
			Revoke: func(_ context.Context, _, _, id uuid.UUID) error { invs = nil; return nil },
			GetJoinLink: func(context.Context, uuid.UUID, uuid.UUID) (api.JoinLinkState, error) {
				return api.JoinLinkState{Link: link, Domain: "a.test"}, nil
			},
			SetJoinLink: func(_ context.Context, _, _ uuid.UUID, c api.JoinLinkChange) (*api.JoinLink, error) {
				link = nil
				if c.Enabled {
					d := []string{"a.test"}
					if c.Domains != nil {
						d = c.Domains
					}
					link = &api.JoinLink{URL: "https://team.example/join/X", Domains: d, Created: time.Now()}
				}
				return link, nil
			},
		}
	})
	ctx := context.Background()
	admin := e.join(t, e.orgA, store.RoleOwner)
	member := e.join(t, e.orgA, store.RoleMember)
	ac := e.personAccess("a.test", admin)
	me, err := ac.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || !me.Msg.GetTeamInvitations() || !me.Msg.GetJoinLinks() {
		t.Fatalf("GetMe flags: %+v %v", me.Msg, err)
	}
	res, err := ac.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: "bob@a.test", Role: "owner"}))
	if err != nil || res.Msg.GetLink() == "" || res.Msg.GetInvitation().GetRole() != "owner" {
		t.Fatalf("invite: %+v %v", res, err)
	}
	list, err := ac.ListMembers(ctx, connect.NewRequest(&provav1.ListMembersRequest{}))
	if err != nil || len(list.Msg.GetInvitations()) != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := ac.RevokeInvitation(ctx, connect.NewRequest(&provav1.RevokeInvitationRequest{Id: res.Msg.GetInvitation().GetId()})); err != nil || len(invs) != 0 {
		t.Fatalf("revoke: %v", err)
	}
	on, err := ac.SetJoinLink(ctx, connect.NewRequest(&provav1.SetJoinLinkRequest{Enabled: true}))
	if err != nil || on.Msg.GetJoinLink().GetDomain() != "a.test" || len(on.Msg.GetJoinLink().GetDomains()) != 1 {
		t.Fatalf("join link on: %+v %v", on, err)
	}
	got, err := ac.GetJoinLink(ctx, connect.NewRequest(&provav1.GetJoinLinkRequest{}))
	if err != nil || got.Msg.GetJoinLink().GetUrl() == "" {
		t.Fatalf("get join link: %+v %v", got, err)
	}
	mc := e.personAccess("a.test", member)
	if _, err := mc.SetJoinLink(ctx, connect.NewRequest(&provav1.SetJoinLinkRequest{Enabled: false})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("member turns the link off: %v", err)
	}
	if _, err := mc.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: "eve@a.test"})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("member invites: %v", err)
	}
}
