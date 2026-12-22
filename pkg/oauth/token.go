package oauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOAuthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "body must be application/x-www-form-urlencoded")
		return
	}
	f := r.PostForm
	if f.Get("grant_type") == grantTokenExchange {
		s.tokenExchange(w, r)
		return
	}
	if _, _, ok := r.BasicAuth(); ok || f.Get("client_secret") != "" {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "only public clients are supported (token_endpoint_auth_method none)")
		return
	}
	if f.Get("grant_type") == grantJWTBearer {
		s.assertionGrant(w, r)
		return
	}
	if res := f.Get("resource"); res != "" && res != s.resource {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "unknown resource")
		return
	}
	switch f.Get("grant_type") {
	case "authorization_code":
		s.exchangeCode(w, r)
	case "refresh_token":
		s.refresh(w, r)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code, refresh_token or "+grantJWTBearer)
	}
}

func (s *Server) exchangeCode(w http.ResponseWriter, r *http.Request) {
	f, ctx := r.PostForm, r.Context()
	code, err := s.o.Store.consumeCode(ctx, f.Get("code"))
	if err != nil {
		s.log.Error("oauth: consume code", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	switch {
	case code == nil:
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "unknown, used or expired authorization code")
		return
	case code.clientID != f.Get("client_id"):
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the code was issued to another client")
		return
	case code.redirectURI != f.Get("redirect_uri") && f.Get("redirect_uri") != "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
		return
	case !pkceMatches(f.Get("code_verifier"), code.challenge):
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "PKCE verification failed")
		return
	}
	s.issue(w, r, tokenRow{family: uuid.New(), clientID: code.clientID, scope: code.scope, resource: code.resource, orgID: code.orgID, agentID: code.agentID})
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	f, ctx := r.PostForm, r.Context()
	// A paused person's client keeps its refresh token, so that it works again after they
	// sign in (ADR 0053). Check before the token is used up.
	if t, err := s.o.Store.peekRefresh(ctx, f.Get("refresh_token")); err == nil && t != nil && !s.agentActive(w, r, t.agentID) {
		return
	}
	t, reused, err := s.o.Store.useRefresh(ctx, f.Get("refresh_token"))
	if err != nil {
		s.log.Error("oauth: refresh", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	if reused {
		// A rotated refresh token came back: it may have been stolen. Revoke everything
		// derived from the same authorization (OAuth 2.1 §4.3.1).
		s.log.Warn("oauth: refresh token reuse, revoking grant", "client_id", t.clientID, "agent_id", t.agentID)
		if err := s.o.Store.revokeFamily(ctx, t.family); err != nil {
			s.log.Error("oauth: revoke family", "err", err)
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "refresh token already used")
		return
	}
	if t == nil || t.clientID != f.Get("client_id") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "unknown, revoked or expired refresh token")
		return
	}
	if req := strings.Fields(f.Get("scope")); len(req) > 0 {
		granted := strings.Fields(t.scope)
		for _, sc := range req {
			if !slices.Contains(granted, sc) {
				writeOAuthError(w, http.StatusBadRequest, "invalid_scope", fmt.Sprintf("scope %q was not granted", sc))
				return
			}
		}
		t.scope = strings.Join(req, " ")
	}
	s.issue(w, r, *t)
}

// agentActive reports whether the agent may still get tokens, and answers the request when it
// may not.
func (s *Server) agentActive(w http.ResponseWriter, r *http.Request, agent uuid.UUID) bool {
	_, err := s.o.Data.ActiveAgent(r.Context(), agent)
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrNotFound):
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the agent was revoked, or its sponsor left the team or has to sign in to Prova again")
	default:
		s.log.Error("oauth: agent", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
	}
	return false
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request, t tokenRow) {
	if !s.agentActive(w, r, t.agentID) {
		return
	}
	out, err := s.o.Store.issue(r.Context(), t, "pat_", s.o.AccessTTL, s.o.RefreshTTL)
	if err != nil {
		s.log.Error("oauth: issue tokens", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  out.access,
		"token_type":    "Bearer",
		"expires_in":    int(out.accessTTL.Seconds()),
		"refresh_token": out.refresh,
		"scope":         out.scope,
	})
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "body must be application/x-www-form-urlencoded")
		return
	}
	if err := s.o.Store.revoke(r.Context(), r.PostForm.Get("token"), r.PostForm.Get("client_id")); err != nil {
		s.log.Error("oauth: revoke", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	w.WriteHeader(http.StatusOK)
}
