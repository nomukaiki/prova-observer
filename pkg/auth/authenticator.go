package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// APITokenLookup resolves OAuth access tokens issued to the MCP server for the API (token
// exchange). It returns the agent and the token's scopes, or uuid.Nil.
type APITokenLookup func(ctx context.Context, token string) (agentID uuid.UUID, scopes []string, err error)

// Authenticator turns requests into Principals. Bearer tokens are tried first (agent
// tokens, API tokens, exchanged MCP tokens, CI OIDC tokens, the admin token), then the
// browser session. Without sign-in configured and without an admin token every request
// is the operator (open local development mode).
type Authenticator struct {
	Store *store.Store
	// OrgID resolves the team a request acts in. The engine has one team per deployment;
	// prova-cloud maps the Host header to a team.
	OrgID func(r *http.Request) (uuid.UUID, error)
	// AdminToken (PROVA_ADMIN_TOKEN) is accepted as the operator.
	AdminToken string
	Sessions   *Sessions
	CI         *CIVerifier
	APITokens  APITokenLookup
	// Open makes unauthenticated requests the operator (no sign-in and no admin token).
	Open bool
	Log  *slog.Logger
}

// ErrUnauthenticated means no credentials were presented or they are invalid.
var ErrUnauthenticated = errors.New("unauthenticated")

// Authenticate returns the principal of r, or nil when the request has no valid
// credentials.
func (a *Authenticator) Authenticate(r *http.Request) (*Principal, error) {
	ctx := r.Context()
	org, err := a.OrgID(r)
	if err != nil {
		return nil, err
	}
	if bearer := tokens.FromAuthorization(r.Header.Get("Authorization")); bearer != "" {
		return a.bearer(ctx, org, bearer)
	}
	if a.Sessions != nil {
		p, err := a.Sessions.Principal(r, org)
		if err != nil || p != nil {
			return p, err
		}
	}
	if a.Open {
		return a.operator(org), nil
	}
	return nil, nil
}

func (a *Authenticator) operator(org uuid.UUID) *Principal {
	return &Principal{Kind: KindOperator, ID: "operator", OrgID: org, Name: "Operator", Role: "owner", Scopes: AllScopes}
}

func (a *Authenticator) bearer(ctx context.Context, org uuid.UUID, tok string) (*Principal, error) {
	switch {
	case a.AdminToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(a.AdminToken)) == 1:
		return a.operator(org), nil
	case tokens.KindOf(tok) == tokens.Agent:
		pub, sec, err := tokens.Parse(tokens.Agent, tok)
		if err != nil {
			return nil, nil
		}
		id, hash, err := a.Store.AgentByToken(ctx, pub)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !tokens.Equal(sec, hash)) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return a.agent(ctx, org, id, AgentScopes)
	case tokens.KindOf(tok) == tokens.API:
		pub, sec, err := tokens.Parse(tokens.API, tok)
		if err != nil {
			return nil, nil
		}
		t, err := a.Store.APITokenByPublicID(ctx, pub)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !tokens.Equal(sec, t.SecretHash)) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if t.OrgID != org {
			return nil, nil
		}
		var role string
		if t.CreatedBy != uuid.Nil {
			// It acts for the person who created it, and ends with their membership.
			if role, err = a.Store.Role(ctx, org, t.CreatedBy); err != nil || role == "" {
				return nil, err
			}
		}
		var repos []string
		if len(t.Repositories) > 0 {
			repos = t.Repositories
		}
		return &Principal{Kind: KindToken, ID: t.ID.String(), OrgID: t.OrgID, UserID: t.CreatedBy, Role: role, Name: "API token " + t.Name, Scopes: t.Scopes, Repositories: repos}, nil
	case strings.HasPrefix(tok, "pat_") && a.APITokens != nil:
		id, scopes, err := a.APITokens(ctx, tok)
		if err != nil || id == uuid.Nil {
			return nil, err
		}
		return a.agent(ctx, org, id, scopes)
	case LooksLikeJWT(tok) && a.CI != nil:
		p, err := a.CI.Verify(ctx, tok)
		if err != nil || p == nil {
			return nil, err
		}
		if p.OrgID != org {
			return nil, nil
		}
		return p, nil
	}
	return nil, nil
}

func (a *Authenticator) agent(ctx context.Context, org, id uuid.UUID, scopes []string) (*Principal, error) {
	ag, err := a.Store.ActiveAgent(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if ag.OrgID != org {
		return nil, nil
	}
	var role string
	if ag.SponsorUserID != uuid.Nil {
		if role, err = a.Store.Role(ctx, org, ag.SponsorUserID); err != nil || role == "" {
			return nil, err
		}
	}
	return &Principal{Kind: KindAgent, ID: ag.ID.String(), AgentID: ag.ID, UserID: ag.SponsorUserID, Role: role, OrgID: ag.OrgID, Name: AgentName(ag), Scopes: scopes, Roles: ag.Roles}, nil
}

// AgentName is how an agent is named on what it does: "Claude (for Ana Lima)". The name is
// stored with proofs, comments and reviews and reaches GitHub, so it names the sponsor by
// display name and never by e-mail address (ADR 0039); without a display name it is the
// client's name alone.
func AgentName(ag store.Agent) string {
	name := ag.Name
	if sponsor := strings.TrimSpace(ag.SponsorName); sponsor != "" && !strings.Contains(sponsor, "@") {
		name += " (for " + sponsor + ")"
	}
	return name
}

// Middleware stores the principal in the request context. Requests without one get 401
// with X-Prova-Sign-In when sign-in is configured. Unsafe requests authenticated by a
// session cookie must echo its CSRF token in X-Prova-CSRF.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Authenticate(r)
		if err != nil {
			a.log().Error("authenticate", "err", err)
			http.Error(w, "authentication unavailable", http.StatusServiceUnavailable)
			return
		}
		if p == nil {
			if a.Sessions != nil {
				w.Header().Set("X-Prova-Sign-In", a.Sessions.SignInPath())
			}
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		if p.SessionCSRF != "" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Prova-CSRF")), []byte(p.SessionCSRF)) != 1 {
				http.Error(w, "missing or invalid X-Prova-CSRF header", http.StatusForbidden)
				return
			}
		}
		if a.Sessions != nil && p.SessionCSRF != "" {
			w.Header().Set("X-Prova-Sign-Out", a.Sessions.SignOutPath())
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

func (a *Authenticator) log() *slog.Logger {
	if a.Log != nil {
		return a.Log
	}
	return slog.Default()
}
