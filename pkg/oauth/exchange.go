package oauth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

const (
	grantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	tokenTypeAccess    = "urn:ietf:params:oauth:token-type:access_token"
)

// tokenExchange implements RFC 8693 for the MCP server: it authenticates with its client
// secret and presents the bearer token an MCP client sent it (an OAuth access token for
// the MCP endpoint, or a prova_agt_ agent token). It gets back a short-lived token for the
// API acting as the same agent, so the client's token is never forwarded.
func (s *Server) tokenExchange(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	id, secret, ok := r.BasicAuth()
	if s.o.ExchangeClientSecret == "" || !ok || id != s.o.ExchangeClientID ||
		subtle.ConstantTimeCompare([]byte(secret), []byte(s.o.ExchangeClientSecret)) != 1 {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "token exchange is only available to the Prova MCP server")
		return
	}
	if res := f.Get("resource"); res != "" && res != s.apiResource {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "token exchange issues tokens for "+s.apiResource)
		return
	}
	g, err := s.subjectGrant(r.Context(), f.Get("subject_token"))
	if err != nil {
		s.log.Error("oauth: token exchange", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	if g == nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the subject token is invalid, expired or revoked")
		return
	}
	ttl := s.o.ExchangeTTL
	if !g.ExpiresAt.IsZero() {
		ttl = min(ttl, time.Until(g.ExpiresAt))
	}
	if ttl < time.Second {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the subject token is about to expire")
		return
	}
	// Only what the MCP server offers depends on this; the API checks the switch itself.
	eventsOn, err := s.o.Data.EventsEnabled(r.Context(), g.OrgID)
	if err != nil {
		s.log.Warn("oauth: read the team's events switch", "err", err)
	}
	out, err := s.o.Store.issue(r.Context(), tokenRow{
		family: uuid.New(), clientID: s.o.ExchangeClientID, scope: strings.Join(g.Scopes, " "),
		resource: s.apiResource, orgID: g.OrgID, agentID: g.AgentID,
	}, "pat_", ttl, 0)
	if err != nil {
		s.log.Error("oauth: issue exchanged token", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":      out.access,
		"issued_token_type": tokenTypeAccess,
		"token_type":        "Bearer",
		"expires_in":        int(out.accessTTL.Seconds()),
		"scope":             out.scope,
		// Shown by the MCP server in its monitoring (hashed), never trusted for access.
		"agent_id": g.AgentID.String(),
		"team_id":  g.OrgID.String(),
		// What the agent may do (ADR 0043): the MCP server lists only those tools. The API
		// checks roles again on every call.
		"roles": g.Roles,
		// Whether the team's agents may subscribe to events (ADR 0051).
		"events": eventsOn,
	})
}

// subjectGrant resolves a token presented to the MCP endpoint. It returns nil for unknown,
// expired or revoked tokens and for revoked agents.
func (s *Server) subjectGrant(ctx context.Context, token string) (*Grant, error) {
	var g *Grant
	switch {
	case strings.HasPrefix(token, "pat_"):
		t, err := s.o.Store.lookupAccess(ctx, token)
		if err != nil || t == nil || t.resource != s.resource {
			return nil, err
		}
		g = t.grant()
	case tokens.KindOf(token) == tokens.Agent:
		pub, sec, err := tokens.Parse(tokens.Agent, token)
		if err != nil {
			return nil, nil
		}
		id, hash, err := s.o.Data.AgentByToken(ctx, pub)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !tokens.Equal(sec, hash)) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		a, err := s.o.Data.ActiveAgent(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		g = &Grant{OrgID: a.OrgID, AgentID: a.ID, ClientID: "agent-token", Scopes: s.scopeNames(), Resource: s.resource}
	default:
		return nil, nil
	}
	a, err := s.o.Data.ActiveAgent(ctx, g.AgentID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var teamRole string
	if a.SponsorUserID != uuid.Nil {
		if teamRole, err = s.o.Data.Role(ctx, a.OrgID, a.SponsorUserID); err != nil {
			return nil, err
		}
	}
	// Only the roles its person may give it (ADR 0052): a viewer's client lists no tools that
	// publish. Never nil, which would mean "unknown".
	p := &auth.Principal{Kind: auth.KindAgent, UserID: a.SponsorUserID, Role: teamRole}
	g.Roles = []string{}
	for _, r := range a.Roles {
		if (r == store.RoleBuilder && p.Has(auth.PermPublish)) || (r == store.RoleReviewer && p.Has(auth.PermReview)) {
			g.Roles = append(g.Roles, r)
		}
	}
	return g, nil
}

// LookupAPIToken resolves a pat_ token issued by token exchange for the API. It returns nil
// for unknown, expired or revoked tokens and for tokens bound to another resource.
func (s *Server) LookupAPIToken(ctx context.Context, token string) (*Grant, error) {
	t, err := s.o.Store.lookupAccess(ctx, token)
	if err != nil || t == nil || t.resource != s.apiResource {
		return nil, err
	}
	return t.grant(), nil
}

// IsExchangeClient reports whether r authenticates (HTTP Basic) as the MCP server's token
// exchange client. Routes only the MCP server may call, such as a team's Sancho
// connection (ADR 0042), use it.
func (s *Server) IsExchangeClient(r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	return s != nil && s.o.ExchangeClientSecret != "" && ok && id == s.o.ExchangeClientID &&
		subtle.ConstantTimeCompare([]byte(secret), []byte(s.o.ExchangeClientSecret)) == 1
}
