package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Per-application access (ADR 0018). Restricted apps and their proofs are visible only to
// team admins and the app's members. An agent acts with its sponsor's access and an API
// token with its creator's; the operator, CI workloads and credentials without a person
// see every app.

// reader returns whose app access limits what the caller sees.
func (s *Server) reader(ctx context.Context) (store.Reader, error) {
	p := principal(ctx)
	user := p.UserID
	if p.Kind == auth.KindToken {
		// An API token acts with the access of the person who created it.
		if id, err := uuid.Parse(p.ID); err == nil {
			by, err := s.st.APITokenCreator(ctx, p.OrgID, id)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return store.Reader{}, storeErr(err, "token")
			}
			user = by
		}
	}
	if p.Kind == auth.KindOperator || user == uuid.Nil {
		return store.Reader{All: true}, nil
	}
	role := p.Role
	if p.Kind != auth.KindUser {
		r, err := s.st.MemberRole(ctx, p.OrgID, user)
		if errors.Is(err, store.ErrNotFound) {
			// The sponsor left the team: no person to act for, so nothing restricted.
			return store.Reader{UserID: uuid.New()}, nil
		}
		if err != nil {
			return store.Reader{}, storeErr(err, "member")
		}
		role = r
	}
	if role == store.RoleOwner {
		return store.Reader{All: true}, nil
	}
	return store.Reader{UserID: user}, nil
}

// appRole is the caller's role on the app called name: store.AppEditor when the app is not
// restricted or the caller sees every app, the member's role, or "" without access.
func (s *Server) appRole(ctx context.Context, name string) (string, error) {
	if name == "" {
		return store.AppEditor, nil
	}
	rd, err := s.reader(ctx)
	if err != nil {
		return "", err
	}
	if !rd.Limited() {
		return store.AppEditor, nil
	}
	role, err := s.st.AppRole(ctx, principal(ctx).OrgID, name, rd.UserID)
	return role, storeErr(err, "app")
}

// checkProofAccess returns not_found when the caller may not see the proof's app, and
// permission_denied when editor is needed and the caller is only a viewer.
func (s *Server) checkProofAccess(ctx context.Context, pr store.Proof, editor bool) error {
	role, err := s.appRole(ctx, pr.App)
	if err != nil {
		return err
	}
	return roleErr(role, editor, "proof")
}

func roleErr(role string, editor bool, what string) error {
	switch {
	case role == "":
		return connect.NewError(connect.CodeNotFound, errors.New(what+" not found"))
	case editor && role != store.AppEditor:
		return connect.NewError(connect.CodePermissionDenied, errors.New("this needs an editor of the application"))
	}
	return nil
}
