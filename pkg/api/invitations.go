package api

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Invitations is a distribution's own team invitations and join links (ADR 0034). Every
// function acts for a team admin (by) of team org; an error that is a *connect.Error reaches
// the person as it is.
type Invitations struct {
	// List returns the team's open invitations.
	List func(ctx context.Context, org uuid.UUID) ([]store.Invitation, error)
	// Create invites email to the team with role (owner or member) and returns the link to
	// send them, if any.
	Create func(ctx context.Context, org, by uuid.UUID, email, role string) (inv store.Invitation, link string, err error)
	// Revoke withdraws an open invitation of the team.
	Revoke func(ctx context.Context, org, by, id uuid.UUID) error
	// GetJoinLink and SetJoinLink manage the team's join link (nil: the distribution has
	// none). SetJoinLink with enabled false turns it off and returns nil.
	GetJoinLink func(ctx context.Context, org, by uuid.UUID) (JoinLinkState, error)
	SetJoinLink func(ctx context.Context, org, by uuid.UUID, change JoinLinkChange) (*JoinLink, error)
}

// JoinLinkChange is what an admin asks of a team's join link.
type JoinLinkChange struct {
	// Enabled false turns the link off.
	Enabled bool
	// Domains replaces the allowed e-mail domains (nil: keep them; a new link starts with
	// the admin's).
	Domains []string
	// KeepAddress keeps the link's address; otherwise it gets a new one.
	KeepAddress bool
}

// JoinLink lets anyone with a verified address at one of Domains join a team as a member.
type JoinLink struct {
	URL     string
	Domains []string
	Created time.Time
}

// JoinLinkState is a team's join link (nil: off), the domain a new one would be for, and why
// the admin cannot make one, if they cannot.
type JoinLinkState struct {
	Link        *JoinLink
	Domain      string
	Unavailable string
}

func hookErr(err error, what string) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	return memberErr(err, what)
}

func toJoinLink(l *JoinLink) *provav1.JoinLink {
	if l == nil {
		return nil
	}
	out := &provav1.JoinLink{Url: l.URL, Domains: l.Domains, CreateTime: ts(l.Created)}
	if len(l.Domains) > 0 {
		out.Domain = l.Domains[0]
	}
	return out
}

func (s *Server) joinLinks() bool {
	return s.o.Invitations != nil && s.o.Invitations.GetJoinLink != nil && s.o.Invitations.SetJoinLink != nil
}

// GetJoinLink implements AccessService.
func (s *Server) GetJoinLink(ctx context.Context, _ *connect.Request[provav1.GetJoinLinkRequest]) (*connect.Response[provav1.GetJoinLinkResponse], error) {
	p := principal(ctx)
	if err := needTeamAdmin(p); err != nil {
		return nil, err
	}
	if !s.joinLinks() || p.Kind != auth.KindUser {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this deployment has no join links"))
	}
	st, err := s.o.Invitations.GetJoinLink(ctx, p.OrgID, p.UserID)
	if err != nil {
		return nil, hookErr(err, "join link")
	}
	return connect.NewResponse(&provav1.GetJoinLinkResponse{JoinLink: toJoinLink(st.Link), Domain: st.Domain, UnavailableReason: st.Unavailable}), nil
}

// SetJoinLink implements AccessService.
func (s *Server) SetJoinLink(ctx context.Context, req *connect.Request[provav1.SetJoinLinkRequest]) (*connect.Response[provav1.SetJoinLinkResponse], error) {
	p := principal(ctx)
	if err := needTeamAdmin(p); err != nil {
		return nil, err
	}
	if !s.joinLinks() || p.Kind != auth.KindUser {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this deployment has no join links"))
	}
	l, err := s.o.Invitations.SetJoinLink(ctx, p.OrgID, p.UserID, JoinLinkChange{
		Enabled: req.Msg.GetEnabled(), Domains: req.Msg.GetDomains(), KeepAddress: req.Msg.GetKeepAddress()})
	if err != nil {
		return nil, hookErr(err, "join link")
	}
	action := "join_link.off"
	if l != nil {
		action = "join_link.on"
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, action, "", nil)
	return connect.NewResponse(&provav1.SetJoinLinkResponse{JoinLink: toJoinLink(l)}), nil
}
