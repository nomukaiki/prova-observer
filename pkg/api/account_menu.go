package api

import (
	"context"

	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
)

// AccountMenu is what Options.AccountMenu returns: a distribution's additions to the menu
// under the person's name (ADR 0033).
type AccountMenu struct {
	// Teams the person is in, the current one included.
	Teams []AccountMenuTeam
	// Links in menu order.
	Links []AccountMenuLink
	// TopLink is also shown in the top bar (e.g. Invite people while the team is new).
	TopLink *AccountMenuLink
}

// AccountMenuTeam is a team in the menu.
type AccountMenuTeam struct {
	Name, URL string
	Current   bool
	Role      string // store.RoleOwner or store.RoleMember
}

// AccountMenuLink is a link in the menu.
type AccountMenuLink struct{ Label, URL string }

// accountMenu fills GetMe's menu for people; agents and tokens get none.
func (s *Server) accountMenu(ctx context.Context, p *auth.Principal) *provav1.AccountMenu {
	if s.o.AccountMenu == nil || p.Kind != auth.KindUser || p.UserID == uuid.Nil {
		return nil
	}
	m, err := s.o.AccountMenu(ctx, p.OrgID, p.UserID)
	if err != nil {
		s.log.Warn("api: account menu", "err", err)
		return nil
	}
	if m == nil {
		return nil
	}
	out := &provav1.AccountMenu{}
	for _, t := range m.Teams {
		out.Teams = append(out.Teams, &provav1.AccountMenuTeam{Name: t.Name, Url: t.URL, Current: t.Current, Role: t.Role})
	}
	for _, l := range m.Links {
		out.Links = append(out.Links, &provav1.AccountMenuLink{Label: l.Label, Url: l.URL})
	}
	if m.TopLink != nil {
		out.TopLink = &provav1.AccountMenuLink{Label: m.TopLink.Label, Url: m.TopLink.URL}
	}
	return out
}
