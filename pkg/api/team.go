package api

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TeamAddress is how a distribution gives each team its own address, such as
// <label>.prova.observer (docs/adr/0032-team-name-and-address.md). The label is the
// team's slug.
type TeamAddress struct {
	// Prefix and Suffix surround the label, e.g. "https://" and ".prova.observer".
	Prefix, Suffix string
	// ForwardDays is how long an old address keeps forwarding people and serving
	// connected agents after a change; shown in the web UI.
	ForwardDays int
	// Change gives team org the address label. It validates the label and keeps it
	// unique; an error that is a *connect.Error reaches the person as it is.
	Change func(ctx context.Context, org uuid.UUID, label string) error
}

func (s *Server) teamAddress(org store.Org) *provav1.TeamAddress {
	a := s.o.TeamAddress
	if a == nil {
		return nil
	}
	return &provav1.TeamAddress{Label: org.Slug, Prefix: a.Prefix, Suffix: a.Suffix, ForwardDays: int32(a.ForwardDays)}
}

// UpdateTeam implements AccessService: team admins rename their team and, where the
// distribution allows it, change its address.
func (s *Server) UpdateTeam(ctx context.Context, req *connect.Request[provav1.UpdateTeamRequest]) (*connect.Response[provav1.UpdateTeamResponse], error) {
	p := principal(ctx)
	if !isTeamAdmin(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can rename the team"))
	}
	if s.o.TeamSettingsURL != nil {
		// The distribution manages teams elsewhere (ADR 0036).
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("rename the team in its settings on the account site"))
	}
	name := strings.TrimSpace(req.Msg.Name)
	if req.Msg.Name != "" && (name == "" || len([]rune(name)) > 100) {
		return nil, invalid("enter a team name (at most 100 characters)")
	}
	org, err := s.st.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "team")
	}
	origin := s.publicURL(ctx)
	if label := strings.ToLower(strings.TrimSpace(req.Msg.Address)); label != "" && label != org.Slug {
		a := s.o.TeamAddress
		if a == nil || a.Change == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this deployment has no team addresses"))
		}
		if err := a.Change(ctx, org.ID, label); err != nil {
			var ce *connect.Error
			if errors.As(err, &ce) {
				return nil, ce
			}
			s.log.Error("team address", "err", err)
			return nil, connect.NewError(connect.CodeInternal, errors.New("the address could not be changed"))
		}
		org.Slug = label
		origin = a.Prefix + label + a.Suffix
	}
	if name != "" && name != org.Name {
		if err := s.st.RenameOrg(ctx, org.ID, name); err != nil {
			return nil, storeErr(err, "team")
		}
		org.Name = name
	}
	return connect.NewResponse(&provav1.UpdateTeamResponse{Name: org.Name, PublicUrl: origin, TeamAddress: s.teamAddress(org)}), nil
}
