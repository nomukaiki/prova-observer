package api

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TeamDeletion lets team admins delete their team (docs/adr/0036-delete-a-team.md). The
// engine serves one team, so only a distribution that hosts many turns it on.
type TeamDeletion struct {
	// AddressHoldDays is how long the deleted team's address stays held, shown in the
	// confirmation.
	AddressHoldDays int
	// RedirectURL is where the web UI goes after the team is gone.
	RedirectURL string
	// Before runs just before the team is deleted, e.g. to hold its address. An error stops
	// the deletion; one that is a *connect.Error reaches the person as it is.
	Before func(ctx context.Context, org store.Org, by uuid.UUID) error
	// After runs once the team is gone, e.g. to drop it from caches.
	After func(ctx context.Context, org store.Org)
}

func (s *Server) teamDeletion() *provav1.TeamDeletion {
	d := s.o.TeamDeletion
	if d == nil {
		return nil
	}
	return &provav1.TeamDeletion{AddressHoldDays: int32(d.AddressHoldDays)}
}

// canDeleteTeam: people who are team owners, on a deployment that deletes teams.
func (s *Server) canDeleteTeam(p *auth.Principal) error {
	if s.o.TeamDeletion == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this deployment does not delete teams"))
	}
	if p.Kind != auth.KindUser || p.Role != store.RoleOwner {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can delete the team"))
	}
	return nil
}

// confirmText is what the admin types to delete the team: its address where teams have
// one, otherwise its name.
func (s *Server) confirmText(org store.Org) string {
	if s.o.TeamAddress != nil {
		return org.Slug
	}
	return org.Name
}

// PreviewTeamDeletion implements AccessService.
func (s *Server) PreviewTeamDeletion(ctx context.Context, _ *connect.Request[provav1.PreviewTeamDeletionRequest]) (*connect.Response[provav1.PreviewTeamDeletionResponse], error) {
	p := principal(ctx)
	if err := s.canDeleteTeam(p); err != nil {
		return nil, err
	}
	org, err := s.st.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "team")
	}
	c, err := s.st.TeamContents(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "team")
	}
	return connect.NewResponse(&provav1.PreviewTeamDeletionResponse{
		Proofs: c.Proofs, Applications: c.Apps, EvidenceBytes: c.EvidenceBytes, People: c.People,
		McpClients: c.MCPClients, ApiTokens: c.APITokens, Repositories: c.Repositories,
		GithubAccounts: c.GitHubAccounts, SlackWorkspace: c.SlackWorkspace, ConfirmText: s.confirmText(org),
	}), nil
}

// DeleteTeam implements AccessService: a team admin deletes the team for good.
func (s *Server) DeleteTeam(ctx context.Context, req *connect.Request[provav1.DeleteTeamRequest]) (*connect.Response[provav1.DeleteTeamResponse], error) {
	p := principal(ctx)
	if err := s.canDeleteTeam(p); err != nil {
		return nil, err
	}
	org, err := s.st.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "team")
	}
	// The server checks the typed confirmation too, so no request deletes a team by mistake.
	want := s.confirmText(org)
	if got := strings.TrimSpace(req.Msg.Confirm); got == "" || !strings.EqualFold(got, want) {
		return nil, invalid("type %s to delete the team", want)
	}
	d := s.o.TeamDeletion
	if d.Before != nil {
		if err := d.Before(ctx, org, p.UserID); err != nil {
			var ce *connect.Error
			if errors.As(err, &ce) {
				return nil, ce
			}
			s.log.Error("team deletion", "err", err)
			return nil, connect.NewError(connect.CodeInternal, errors.New("the team could not be deleted"))
		}
	}
	// Best effort, as in DisconnectSlack: the bot token stops working at once.
	if s.o.Slack != nil {
		if ws, err := s.st.GetSlackWorkspace(ctx, org.ID); err == nil {
			if tok, err := s.o.Slack.Open(ws.BotToken); err == nil {
				if err := s.o.Slack.Revoke(ctx, tok); err != nil && !slack.Revoked(err) {
					s.log.Warn("slack revoke", "err", err)
				}
			}
		}
	}
	if err := s.st.DeleteOrg(ctx, org.ID); err != nil {
		return nil, storeErr(err, "team")
	}
	// The team's audit log went with it, so the deletion is recorded in the server log.
	s.log.Info("team deleted", "team", org.ID, "slug", org.Slug, "by", p.UserID)
	if d.After != nil {
		d.After(ctx, org)
	}
	return connect.NewResponse(&provav1.DeleteTeamResponse{RedirectUrl: d.RedirectURL}), nil
}
