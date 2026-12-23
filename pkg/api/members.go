package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Team membership (docs/adr/0012-team-membership.md). Every method acts in the caller's
// team only; people from other teams are not_found. The interceptor already limits these
// methods to the admin scope, which only people and the operator have; changes also need
// the owner role.

// isTeamAdmin reports whether p may invite, remove and promote people in its team.
func isTeamAdmin(p *auth.Principal) bool {
	return p.Kind == auth.KindOperator || (p.Kind == auth.KindUser && p.Has(auth.PermTeam))
}

func needTeamAdmin(p *auth.Principal) error {
	if !isTeamAdmin(p) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can manage people"))
	}
	return nil
}

// providerRoles reports whether roles come from the identity provider (ADR 0050).
func (s *Server) providerRoles() bool { return s.o.Sessions.ManagesRoles() }

// rolesInProva refuses to invite or promote people while the identity provider decides.
func (s *Server) rolesInProva() error {
	if s.providerRoles() {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("roles come from your identity provider: give the person a role there and they get it the next time they sign in"))
	}
	return nil
}

func memberErr(err error, what string) error {
	switch {
	case errors.Is(err, store.ErrLastOwner):
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the team needs at least one admin: make someone else an admin first"))
	case errors.Is(err, store.ErrAlreadyMember):
		return connect.NewError(connect.CodeAlreadyExists, errors.New("that person is already in the team"))
	case errors.Is(err, store.ErrInvalidEmail):
		return invalid("enter a valid e-mail address")
	}
	return storeErr(err, what)
}

func errRole() error { return invalid("role must be owner, member, reviewer or viewer") }

func role(r string) (string, error) {
	switch r {
	case "", store.RoleMember:
		return store.RoleMember, nil
	case store.RoleOwner, "admin":
		return store.RoleOwner, nil
	case store.TeamViewer, store.TeamReviewer:
		return r, nil
	}
	return "", errRole()
}

// ListMembers implements AccessService.
func (s *Server) ListMembers(ctx context.Context, _ *connect.Request[provav1.ListMembersRequest]) (*connect.Response[provav1.ListMembersResponse], error) {
	p := principal(ctx)
	members, err := s.st.ListMembers(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "members")
	}
	var invs []store.Invitation
	if s.o.Invitations != nil {
		invs, err = s.o.Invitations.List(ctx, p.OrgID)
	} else {
		invs, err = s.st.ListInvitations(ctx, p.OrgID)
	}
	if err != nil {
		return nil, storeErr(err, "invitations")
	}
	out := &provav1.ListMembersResponse{ProviderRoles: s.providerRoles()}
	for _, m := range members {
		out.Members = append(out.Members, &provav1.Member{
			UserId: m.UserID.String(), Email: m.Email, DisplayName: m.Name, AvatarUrl: m.AvatarURL, Role: m.Role,
			JoinTime: ts(m.JoinedAt), LastSignInTime: tsp(m.LastLogin), RolesConfirmTime: tsp(m.RolesConfirmed), Paused: m.Paused,
		})
	}
	for _, i := range invs {
		out.Invitations = append(out.Invitations, toInvitation(i))
	}
	return connect.NewResponse(out), nil
}

func toInvitation(i store.Invitation) *provav1.Invitation {
	return &provav1.Invitation{Id: i.ID.String(), Email: i.Email, Role: i.Role, InvitedBy: i.InvitedBy, CreateTime: ts(i.CreatedAt), ExpireTime: ts(i.ExpiresAt)}
}

// CreateInvitation implements AccessService.
func (s *Server) CreateInvitation(ctx context.Context, req *connect.Request[provav1.CreateInvitationRequest]) (*connect.Response[provav1.CreateInvitationResponse], error) {
	p := principal(ctx)
	if err := needTeamAdmin(p); err != nil {
		return nil, err
	}
	if err := s.rolesInProva(); err != nil {
		return nil, err
	}
	r, err := role(req.Msg.GetRole())
	if err != nil {
		return nil, err
	}
	if s.o.Invitations != nil {
		if p.Kind != auth.KindUser {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people can invite people here"))
		}
		inv, link, err := s.o.Invitations.Create(ctx, p.OrgID, p.UserID, req.Msg.GetEmail(), r)
		if err != nil {
			return nil, hookErr(err, "invitation")
		}
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "member.invite", inv.Email, map[string]any{"role": r})
		return connect.NewResponse(&provav1.CreateInvitationResponse{Invitation: toInvitation(inv), Link: link}), nil
	}
	if s.o.AccountURL != "" {
		// A distribution signs people in on its account service, which keeps its own
		// invitations; an engine invitation would never be used.
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("invite people from "+s.o.AccountURL))
	}
	inv, err := s.st.CreateInvitation(ctx, p.OrgID, p.UserID, req.Msg.GetEmail(), r)
	if err != nil {
		return nil, memberErr(err, "invitation")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "member.invite", inv.Email, map[string]any{"role": r})
	return connect.NewResponse(&provav1.CreateInvitationResponse{Invitation: toInvitation(inv)}), nil
}

// RevokeInvitation implements AccessService.
func (s *Server) RevokeInvitation(ctx context.Context, req *connect.Request[provav1.RevokeInvitationRequest]) (*connect.Response[provav1.RevokeInvitationResponse], error) {
	p := principal(ctx)
	if err := needTeamAdmin(p); err != nil {
		return nil, err
	}
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if s.o.Invitations != nil {
		err = s.o.Invitations.Revoke(ctx, p.OrgID, p.UserID, id)
	} else {
		err = s.st.RevokeInvitation(ctx, p.OrgID, id)
	}
	if err != nil {
		return nil, storeErr(err, "invitation")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "member.invite_revoke", id.String(), nil)
	return connect.NewResponse(&provav1.RevokeInvitationResponse{}), nil
}

// RemoveMember implements AccessService.
func (s *Server) RemoveMember(ctx context.Context, req *connect.Request[provav1.RemoveMemberRequest]) (*connect.Response[provav1.RemoveMemberResponse], error) {
	p := principal(ctx)
	id, err := parseID("user_id", req.Msg.GetUserId())
	if err != nil {
		return nil, err
	}
	leaving := p.Kind == auth.KindUser && p.UserID == id
	if !leaving {
		if err := needTeamAdmin(p); err != nil {
			return nil, err
		}
	}
	if err := s.changingPeople(ctx, func() error { return s.st.RemoveMember(ctx, p.OrgID, id) }); err != nil {
		return nil, memberErr(err, "member")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "member.remove", id.String(), map[string]any{"self": leaving})
	return connect.NewResponse(&provav1.RemoveMemberResponse{}), nil
}

// SetMemberRole implements AccessService.
func (s *Server) SetMemberRole(ctx context.Context, req *connect.Request[provav1.SetMemberRoleRequest]) (*connect.Response[provav1.SetMemberRoleResponse], error) {
	p := principal(ctx)
	if err := needTeamAdmin(p); err != nil {
		return nil, err
	}
	if err := s.rolesInProva(); err != nil {
		return nil, err
	}
	id, err := parseID("user_id", req.Msg.GetUserId())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetRole() == "" {
		return nil, errRole()
	}
	r, err := role(req.Msg.GetRole())
	if err != nil {
		return nil, err
	}
	if err := s.changingPeople(ctx, func() error { return s.st.SetMemberRole(ctx, p.OrgID, id, r) }); err != nil {
		return nil, memberErr(err, "member")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "member.role", id.String(), map[string]any{"role": r})
	return connect.NewResponse(&provav1.SetMemberRoleResponse{}), nil
}
