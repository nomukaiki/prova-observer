package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Claude auto-connect (ADR 0040): team admins list the Claude organizations whose members
// Claude may sign in to the team with identity assertions instead of the consent screen.

func needIssuerAdmin(p *auth.Principal) error {
	if !isTeamAdmin(p) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can change Claude auto-connect"))
	}
	return nil
}

func toTrustedIssuer(t store.TrustedIssuer) *provav1.TrustedIssuer {
	return &provav1.TrustedIssuer{Issuer: t.Issuer, CreateTime: ts(t.CreatedAt), CreatedBy: t.CreatedBy}
}

// ListTrustedIssuers implements AccessService.
func (s *Server) ListTrustedIssuers(ctx context.Context, _ *connect.Request[provav1.ListTrustedIssuersRequest]) (*connect.Response[provav1.ListTrustedIssuersResponse], error) {
	p := principal(ctx)
	if p.Kind != auth.KindUser && p.Kind != auth.KindOperator {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("people only"))
	}
	list, err := s.st.ListTrustedIssuers(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "trusted issuers")
	}
	out := &provav1.ListTrustedIssuersResponse{AuthorizationServer: s.publicURL(ctx)}
	for _, t := range list {
		out.Issuers = append(out.Issuers, toTrustedIssuer(t))
	}
	return connect.NewResponse(out), nil
}

// AddTrustedIssuer implements AccessService.
func (s *Server) AddTrustedIssuer(ctx context.Context, req *connect.Request[provav1.AddTrustedIssuerRequest]) (*connect.Response[provav1.AddTrustedIssuerResponse], error) {
	p := principal(ctx)
	if err := needIssuerAdmin(p); err != nil {
		return nil, err
	}
	issuer, err := oauth.NormalizeClaudeIssuer(req.Msg.GetIssuer())
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	switch err := s.st.AddTrustedIssuer(ctx, p.OrgID, p.UserID, issuer); {
	case errors.Is(err, store.ErrTooManyIssuers):
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("a team trusts at most 20 Claude organizations: remove one first"))
	case err != nil:
		return nil, storeErr(err, "trusted issuers")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "trusted_issuer.add", issuer, nil)
	list, err := s.st.ListTrustedIssuers(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "trusted issuers")
	}
	for _, t := range list {
		if t.Issuer == issuer {
			return connect.NewResponse(&provav1.AddTrustedIssuerResponse{Issuer: toTrustedIssuer(t)}), nil
		}
	}
	return nil, storeErr(store.ErrNotFound, "trusted issuer")
}

// RemoveTrustedIssuer implements AccessService.
func (s *Server) RemoveTrustedIssuer(ctx context.Context, req *connect.Request[provav1.RemoveTrustedIssuerRequest]) (*connect.Response[provav1.RemoveTrustedIssuerResponse], error) {
	p := principal(ctx)
	if err := needIssuerAdmin(p); err != nil {
		return nil, err
	}
	switch err := s.st.RemoveTrustedIssuer(ctx, p.OrgID, req.Msg.GetIssuer()); {
	case errors.Is(err, store.ErrNotFound):
		return nil, connect.NewError(connect.CodeNotFound, errors.New("this team does not trust that issuer"))
	case err != nil:
		return nil, storeErr(err, "trusted issuers")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "trusted_issuer.remove", req.Msg.GetIssuer(), nil)
	return connect.NewResponse(&provav1.RemoveTrustedIssuerResponse{}), nil
}
