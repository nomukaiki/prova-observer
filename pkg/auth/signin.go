package auth

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

// LocalSignIn is the OAuth sign-in hook for open local development (no OIDC provider and
// no admin token): every browser is the local user dev@localhost, so MCP clients can be
// connected with OAuth on a laptop. Never use it on a reachable deployment.
type LocalSignIn struct {
	Store *store.Store
	OrgID func(r *http.Request) (uuid.UUID, error)
}

// CurrentUser returns the local user, creating it and its membership.
func (l *LocalSignIn) CurrentUser(r *http.Request) (*Principal, error) {
	org, err := l.OrgID(r)
	if err != nil {
		return nil, err
	}
	u, err := l.Store.UpsertUser(r.Context(), store.User{Issuer: "local", Subject: "dev", Email: "dev@localhost", EmailVerified: true, Name: "Local developer"})
	if err != nil {
		return nil, err
	}
	role, err := l.Store.JoinOrg(r.Context(), org, u.ID)
	if err != nil {
		return nil, err
	}
	return &Principal{Kind: KindUser, ID: u.ID.String(), UserID: u.ID, OrgID: org, Name: u.Name, Email: u.Email, Role: role, Scopes: AllScopes}, nil
}

// StartSignIn is never reached: CurrentUser always returns a user.
func (l *LocalSignIn) StartSignIn(w http.ResponseWriter, r *http.Request, returnTo string) {
	http.Redirect(w, r, returnTo, http.StatusFound)
}

// NoSignIn is the OAuth sign-in hook when browser sign-in is not configured: OAuth
// authorization is unavailable, while agent tokens keep working through token exchange.
type NoSignIn struct{}

// CurrentUser always returns nil.
func (NoSignIn) CurrentUser(*http.Request) (*Principal, error) { return nil, nil }

// StartSignIn explains how to enable sign-in.
func (NoSignIn) StartSignIn(w http.ResponseWriter, _ *http.Request, _ string) {
	http.Error(w, "Sign-in is not configured on this Prova deployment (set PROVA_OIDC_CLIENT_ID and PROVA_OIDC_CLIENT_SECRET). Use an agent token from Settings > MCP clients instead.", http.StatusServiceUnavailable)
}
