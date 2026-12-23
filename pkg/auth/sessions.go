package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// SessionsOptions configures browser sign-in through an OIDC provider (Google by default).
type SessionsOptions struct {
	Store *store.Store
	// PublicURL is the origin people open, e.g. https://prova.example.com.
	PublicURL string
	// Issuer defaults to https://accounts.google.com.
	Issuer       string
	ClientID     string
	ClientSecret string
	// AllowedDomains are e-mail domains whose people may join the team without an
	// invitation. Everyone else needs an invitation from a team owner (store.Admit); the
	// first person to sign in to an empty team becomes its owner.
	AllowedDomains []string
	// OrgID resolves the team a request acts in.
	OrgID func(r *http.Request) (uuid.UUID, error)
	TTL   time.Duration // default 14 days
	Log   *slog.Logger

	// Scopes are requested besides openid, email and profile, for providers that need one
	// to return roles or groups.
	Scopes []string
	// Roles takes team and application roles from a claim of the provider on every sign-in
	// (store.AdmitProvider), instead of invitations, AllowedDomains and the first person
	// becoming owner (ADR 0050). Nil leaves roles to Prova. Not with SignInURL.
	Roles *RolesOptions

	// SignInURL hands sign-in to another origin, such as a distribution's account service
	// that serves many teams. When set, no OIDC client is configured here: /auth/login
	// redirects to SignInURL(r, returnTo), /auth/callback is not served, and the other
	// service sends people back to a route of its own that calls Start.
	SignInURL func(r *http.Request, returnTo string) string
}

// Sessions signs people in with OIDC and keeps them signed in with a cookie. The first
// person to sign in becomes the team's owner; later people need an invitation or an
// allowed e-mail domain (store.Admit). With
// SessionsOptions.SignInURL, sign-in happens elsewhere and Sessions only keeps the cookie.
type Sessions struct {
	o        SessionsOptions
	provider *oidc.Provider
	oauth    oauth2.Config
	secure   bool
}

// NewSessions discovers the provider.
func NewSessions(ctx context.Context, o SessionsOptions) (*Sessions, error) {
	if o.Store == nil || o.OrgID == nil {
		return nil, errors.New("auth: Store and OrgID are required")
	}
	if o.TTL <= 0 {
		o.TTL = 14 * 24 * time.Hour
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	pub := strings.TrimSuffix(o.PublicURL, "/")
	if o.Roles != nil {
		if o.SignInURL != nil {
			return nil, errors.New("auth: Roles needs sign-in here, not SignInURL")
		}
		if err := o.Roles.check(); err != nil {
			return nil, fmt.Errorf("auth: %w", err)
		}
		if !o.Roles.hasOwner() {
			o.Log.Warn("auth: PROVA_OIDC_ROLE_MAP makes nobody an owner: nobody new can manage the team")
		}
		o.Store.RolesMaxAge = o.Roles.MaxAge
	}
	if o.SignInURL != nil {
		return &Sessions{o: o, secure: strings.HasPrefix(pub, "https://")}, nil
	}
	if o.ClientID == "" || o.ClientSecret == "" {
		return nil, errors.New("auth: OIDC client id and secret are required")
	}
	if o.Issuer == "" {
		o.Issuer = "https://accounts.google.com"
	}
	p, err := oidc.NewProvider(ctx, o.Issuer)
	if err != nil {
		return nil, fmt.Errorf("auth: discover %s: %w", o.Issuer, err)
	}
	scopes := []string{oidc.ScopeOpenID, "email", "profile"}
	for _, sc := range o.Scopes {
		if !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	return &Sessions{
		o: o, provider: p, secure: strings.HasPrefix(pub, "https://"),
		oauth: oauth2.Config{
			ClientID: o.ClientID, ClientSecret: o.ClientSecret, Endpoint: p.Endpoint(),
			RedirectURL: pub + "/auth/callback", Scopes: scopes,
		},
	}, nil
}

// SignInPath is where the UI sends people who are not signed in.
func (s *Sessions) SignInPath() string { return "/auth/login" }

// SignOutPath accepts POST with the CSRF header.
func (s *Sessions) SignOutPath() string { return "/auth/logout" }

func (s *Sessions) name(base string) string {
	if s.secure {
		return "__Host-" + base
	}
	return base
}

func (s *Sessions) cookie(base, value string, maxAge int, httpOnly bool) *http.Cookie {
	return &http.Cookie{Name: s.name(base), Value: value, Path: "/", MaxAge: maxAge, HttpOnly: httpOnly, Secure: s.secure, SameSite: http.SameSiteLaxMode}
}

// Principal returns the signed-in person of r in team org, or nil.
func (s *Sessions) Principal(r *http.Request, org uuid.UUID) (*Principal, error) {
	c, err := r.Cookie(s.name("prova_session"))
	if err != nil || c.Value == "" {
		return nil, nil
	}
	sess, err := s.o.Store.GetSession(r.Context(), tokens.Hash(c.Value))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if sess.OrgID != org {
		return nil, nil
	}
	role, err := s.o.Store.Role(r.Context(), org, sess.UserID)
	if err != nil || role == "" {
		return nil, err
	}
	u, err := s.o.Store.GetUser(r.Context(), sess.UserID)
	if err != nil {
		return nil, err
	}
	return &Principal{Kind: KindUser, ID: u.ID.String(), UserID: u.ID, OrgID: org, Name: u.Name, Email: u.Email, Role: role, Scopes: AllScopes, SessionCSRF: sess.CSRF}, nil
}

// CurrentUser implements oauth.SignIn.
func (s *Sessions) CurrentUser(r *http.Request) (*Principal, error) {
	org, err := s.o.OrgID(r)
	if err != nil {
		return nil, err
	}
	return s.Principal(r, org)
}

// StartSignIn implements oauth.SignIn.
func (s *Sessions) StartSignIn(w http.ResponseWriter, r *http.Request, returnTo string) {
	http.Redirect(w, r, "/auth/login?return="+url.QueryEscape(returnTo), http.StatusFound)
}

// RegisterRoutes adds /auth/login, /auth/callback (unless sign-in happens elsewhere) and
// /auth/logout.
func (s *Sessions) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", s.login)
	if s.o.SignInURL == nil {
		mux.HandleFunc("GET /auth/callback", s.callback)
	}
	mux.HandleFunc("POST /auth/logout", s.logout)
}

type loginState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Return   string `json:"r"`
}

func safeReturn(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return "/"
	}
	return p
}

func (s *Sessions) login(w http.ResponseWriter, r *http.Request) {
	if s.o.SignInURL != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, s.o.SignInURL(r, safeReturn(r.URL.Query().Get("return"))), http.StatusFound)
		return
	}
	st := loginState{State: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier(), Return: safeReturn(r.URL.Query().Get("return"))}
	b, _ := json.Marshal(st)
	http.SetCookie(w, s.cookie("prova_login", base64.RawURLEncoding.EncodeToString(b), 600, true))
	http.Redirect(w, r, s.oauth.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier), oauth2.SetAuthURLParam("prompt", "select_account")), http.StatusFound)
}

func (s *Sessions) fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Sign-in failed</title><body style="font:15px system-ui;margin:3rem"><h1>Sign-in failed</h1><p>%s</p><p><a href="/auth/login">Try again</a></p>`, htmlEscape(msg))
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func (s *Sessions) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := r.Cookie(s.name("prova_login"))
	if err != nil {
		s.fail(w, http.StatusBadRequest, "The sign-in took too long or cookies are blocked.")
		return
	}
	http.SetCookie(w, s.cookie("prova_login", "", -1, true))
	var st loginState
	if b, err := base64.RawURLEncoding.DecodeString(c.Value); err != nil || json.Unmarshal(b, &st) != nil {
		s.fail(w, http.StatusBadRequest, "Invalid sign-in state.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(st.State), []byte(r.URL.Query().Get("state"))) != 1 {
		s.fail(w, http.StatusBadRequest, "Invalid sign-in state.")
		return
	}
	tok, err := s.oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		s.o.Log.Info("auth: code exchange failed", "err", err)
		s.fail(w, http.StatusBadRequest, "The identity provider rejected the sign-in.")
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := s.provider.Verifier(&oidc.Config{ClientID: s.o.ClientID}).Verify(ctx, raw)
	if err != nil || idt.Nonce != st.Nonce {
		s.fail(w, http.StatusBadRequest, "The identity token is invalid.")
		return
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
		Name     string `json:"name"`
		Picture  string `json:"picture"`
	}
	if err := idt.Claims(&claims); err != nil || claims.Email == "" || !claims.Verified {
		s.fail(w, http.StatusForbidden, "Your e-mail address is not verified by the identity provider.")
		return
	}
	_, domain, _ := strings.Cut(strings.ToLower(claims.Email), "@")
	org, err := s.o.OrgID(r)
	if err != nil {
		s.fail(w, http.StatusServiceUnavailable, "Sign-in is unavailable. Try again later.")
		return
	}
	u := store.User{Issuer: idt.Issuer, Subject: idt.Subject, Email: claims.Email, EmailVerified: true, Name: claims.Name, AvatarURL: claims.Picture}
	var role string
	if s.o.Roles != nil {
		var ok bool
		if role, ok = s.admitProvider(w, r, org, &u, tok, idt, domain); !ok {
			return
		}
	} else {
		u, role, err = s.o.Store.Admit(ctx, org, u, store.Admission{DomainAllowed: slices.Contains(s.o.AllowedDomains, domain)})
		if errors.Is(err, store.ErrNotInvited) {
			s.o.Log.Info("auth: sign-in refused, not invited", "domain", domain)
			s.fail(w, http.StatusForbidden, "You are not a member of this Prova team. Ask a team admin to invite "+claims.Email+", then sign in again.")
			return
		}
		if err != nil {
			s.o.Log.Error("auth: admit", "err", err)
			s.fail(w, http.StatusServiceUnavailable, "Sign-in is unavailable. Try again later.")
			return
		}
	}
	if err := s.issue(w, r, u.ID, org); err != nil {
		s.fail(w, http.StatusServiceUnavailable, "Sign-in is unavailable. Try again later.")
		return
	}
	s.o.Store.Audit(ctx, org, "user", u.ID.String(), "user.signed_in", u.Email, map[string]any{"role": role})
	http.Redirect(w, r, st.Return, http.StatusFound)
}

// Start signs user in to team org on this origin after a sign-in that happened elsewhere
// (SessionsOptions.SignInURL): it checks the membership, sets the session and CSRF
// cookies and redirects to returnTo (a path on this origin). The caller must have
// verified who the person is, for example with a one-time code from its account service.
func (s *Sessions) Start(w http.ResponseWriter, r *http.Request, user, org uuid.UUID, returnTo string) error {
	role, err := s.o.Store.Role(r.Context(), org, user)
	if err != nil {
		return err
	}
	if role == "" {
		return store.ErrNotFound
	}
	if err := s.issue(w, r, user, org); err != nil {
		return err
	}
	u, _ := s.o.Store.GetUser(r.Context(), user)
	s.o.Store.Audit(r.Context(), org, "user", user.String(), "user.signed_in", u.Email, map[string]any{"role": role})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, safeReturn(returnTo), http.StatusFound)
	return nil
}

func (s *Sessions) issue(w http.ResponseWriter, r *http.Request, user, org uuid.UUID) error {
	value, csrf := rand.Text()+rand.Text(), rand.Text()
	if err := s.o.Store.CreateSession(r.Context(), tokens.Hash(value), store.Session{UserID: user, OrgID: org, CSRF: csrf}, s.o.TTL); err != nil {
		return err
	}
	maxAge := int(s.o.TTL.Seconds())
	http.SetCookie(w, s.cookie("prova_session", value, maxAge, true))
	http.SetCookie(w, s.cookie("prova_csrf", csrf, maxAge, false))
	return nil
}

func (s *Sessions) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.name("prova_session")); err == nil {
		sess, err := s.o.Store.GetSession(r.Context(), tokens.Hash(c.Value))
		if err == nil && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Prova-CSRF")), []byte(sess.CSRF)) != 1 {
			http.Error(w, "missing or invalid X-Prova-CSRF header", http.StatusForbidden)
			return
		}
		_ = s.o.Store.DeleteSession(r.Context(), tokens.Hash(c.Value))
	}
	http.SetCookie(w, s.cookie("prova_session", "", -1, true))
	http.SetCookie(w, s.cookie("prova_csrf", "", -1, false))
	w.WriteHeader(http.StatusNoContent)
}
