package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Roles from the identity provider (docs/adr/0050-identity-provider-roles.md): a claim of
// the provider holds role or group names, and a map turns them into Prova roles.

// Where the roles claim is read (RolesOptions.Source).
const (
	RolesFromIDToken     = "id_token"
	RolesFromUserInfo    = "userinfo"
	RolesFromAccessToken = "access_token"
)

// RoleGrant gives everyone whose claim holds Value a team role, a role on an application,
// or both.
type RoleGrant struct {
	Value    string `json:"value"`
	TeamRole string `json:"team_role,omitempty"` // owner or member
	App      string `json:"app,omitempty"`       // application name, letter case ignored
	AppRole  string `json:"app_role,omitempty"`  // viewer or editor
}

// RolesOptions turns on roles from the identity provider.
type RolesOptions struct {
	// Claim is a JSON Pointer (RFC 6901) to a string or an array of strings, such as
	// /groups or /resource_access/prova/roles.
	Claim string
	// Source is RolesFromIDToken (default), RolesFromUserInfo or RolesFromAccessToken.
	Source string
	Map    []RoleGrant
	// MaxAge pauses people, with their MCP clients and API tokens, once the provider has not
	// confirmed their roles for this long (ADR 0053). 0 never does.
	MaxAge time.Duration
}

// minRolesMaxAge keeps a mistyped PROVA_OIDC_ROLES_MAX_AGE from signing everyone out all the
// time.
const minRolesMaxAge = 5 * time.Minute

// ParseRoles reads PROVA_OIDC_ROLES_CLAIM, PROVA_OIDC_ROLES_SOURCE, PROVA_OIDC_ROLE_MAP and
// PROVA_OIDC_ROLES_MAX_AGE. It returns nil when none is set.
func ParseRoles(claim, source, roleMap, maxAge string) (*RolesOptions, error) {
	if claim == "" {
		if source != "" || roleMap != "" || maxAge != "" {
			return nil, errors.New("PROVA_OIDC_ROLES_SOURCE, PROVA_OIDC_ROLE_MAP and PROVA_OIDC_ROLES_MAX_AGE need PROVA_OIDC_ROLES_CLAIM")
		}
		return nil, nil
	}
	o := &RolesOptions{Claim: claim, Source: source}
	if roleMap == "" {
		return nil, errors.New("PROVA_OIDC_ROLES_CLAIM needs PROVA_OIDC_ROLE_MAP, otherwise nobody could sign in")
	}
	d := json.NewDecoder(strings.NewReader(roleMap))
	d.DisallowUnknownFields()
	if err := d.Decode(&o.Map); err != nil {
		return nil, fmt.Errorf("PROVA_OIDC_ROLE_MAP is not a JSON list of role mappings: %w", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("PROVA_OIDC_ROLE_MAP has text after the JSON list")
	}
	if maxAge != "" {
		var err error
		if o.MaxAge, err = time.ParseDuration(maxAge); err != nil || o.MaxAge < minRolesMaxAge {
			return nil, fmt.Errorf("PROVA_OIDC_ROLES_MAX_AGE must be a duration of at least 5m, such as 12h, not %q", maxAge)
		}
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *RolesOptions) check() error {
	if _, err := parsePointer(o.Claim); err != nil {
		return fmt.Errorf("PROVA_OIDC_ROLES_CLAIM: %w", err)
	}
	switch o.Source {
	case "", RolesFromIDToken, RolesFromUserInfo, RolesFromAccessToken:
	default:
		return fmt.Errorf("PROVA_OIDC_ROLES_SOURCE must be id_token, userinfo or access_token, not %q", o.Source)
	}
	admits := false
	for i, g := range o.Map {
		bad := func(msg string) error {
			return fmt.Errorf("PROVA_OIDC_ROLE_MAP entry %d (value %q): %s", i+1, g.Value, msg)
		}
		switch {
		case g.Value == "":
			return bad("value is required")
		case g.TeamRole != "" && !store.ValidTeamRole(g.TeamRole):
			return bad("team_role must be owner, member, reviewer or viewer")
		case (g.App == "") != (g.AppRole == ""):
			return bad("app and app_role go together")
		case g.App != strings.TrimSpace(g.App):
			return bad("app has spaces around it")
		case g.AppRole != "" && g.AppRole != store.AppViewer && g.AppRole != store.AppEditor:
			return bad("app_role must be viewer or editor")
		case g.TeamRole == "" && g.App == "":
			return bad("give a team_role, or an app and an app_role")
		}
		admits = admits || g.TeamRole != ""
	}
	if !admits {
		return errors.New("PROVA_OIDC_ROLE_MAP gives nobody a team_role, so nobody could sign in")
	}
	return nil
}

// hasOwner reports whether the map can make anyone a team admin.
func (o *RolesOptions) hasOwner() bool {
	for _, g := range o.Map {
		if g.TeamRole == store.RoleOwner {
			return true
		}
	}
	return false
}

// roles maps claim values to Prova roles; the highest role wins, for the team and for each
// application.
func (o *RolesOptions) roles(values []string) store.ProviderRoles {
	has := map[string]bool{}
	for _, v := range values {
		has[v] = true
	}
	out := store.ProviderRoles{Apps: map[string]string{}}
	for _, g := range o.Map {
		if !has[g.Value] {
			continue
		}
		out.TeamRole = store.HigherTeamRole(out.TeamRole, g.TeamRole)
		if g.App != "" {
			out.Apps[g.App] = store.HigherAppRole(out.Apps[g.App], g.AppRole)
		}
	}
	return out
}

func parsePointer(p string) ([]string, error) {
	if !strings.HasPrefix(p, "/") {
		return nil, errors.New("a JSON Pointer starts with /, for example /groups")
	}
	parts := strings.Split(p[1:], "/")
	for i, s := range parts {
		if rest := strings.NewReplacer("~0", "", "~1", "").Replace(s); strings.Contains(rest, "~") {
			return nil, errors.New("in a JSON Pointer ~ is written ~0 and / is written ~1")
		}
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

// errRolesUnreadable means the provider did not say which roles the person has: the claim
// has an unexpected shape or was left out for size. It is not the same as having no roles.
var errRolesUnreadable = errors.New("the roles claim cannot be read")

// claimValues returns the strings at pointer. A claim that is absent means no roles, since
// providers leave it out for people without any. Errors never carry claim contents.
func claimValues(claims map[string]any, pointer string) ([]string, error) {
	path, err := parsePointer(pointer)
	if err != nil {
		return nil, err
	}
	var v any = claims
	for _, key := range path {
		switch c := v.(type) {
		case map[string]any:
			v = c[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 {
				return nil, fmt.Errorf("%w: found an array where an object was expected", errRolesUnreadable)
			}
			v = nil
			if i < len(c) {
				v = c[i]
			}
		default:
			return nil, fmt.Errorf("%w: found a %T on the way to it", errRolesUnreadable, v)
		}
		if v == nil {
			// Microsoft Entra ID replaces a groups claim that is too long with a pointer to it.
			names, _ := claims["_claim_names"].(map[string]any)
			more, _ := claims["hasgroups"].(bool)
			if _, moved := names[path[0]]; moved || (more && path[0] == "groups") {
				return nil, fmt.Errorf("%w: the provider left it out because the person is in too many groups", errRolesUnreadable)
			}
			return nil, nil
		}
	}
	switch c := v.(type) {
	case string:
		return []string{c}, nil
	case []any:
		out := make([]string, 0, len(c))
		for _, x := range c {
			s, ok := x.(string)
			if !ok {
				return nil, fmt.Errorf("%w: the list holds a %T, not only strings", errRolesUnreadable, x)
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: it is a %T, not a string or a list of strings", errRolesUnreadable, v)
}

// providerRoles reads the person's roles after a verified sign-in. Any error means the
// sign-in must be refused without changing anything.
func (s *Sessions) providerRoles(ctx context.Context, tok *oauth2.Token, idt *oidc.IDToken) (store.ProviderRoles, error) {
	var claims map[string]any
	switch s.o.Roles.Source {
	case RolesFromUserInfo:
		ui, err := s.provider.UserInfo(ctx, oauth2.StaticTokenSource(tok))
		if err != nil {
			// The library's error can quote the response, so it is not passed on.
			return store.ProviderRoles{}, errors.New("the userinfo request failed or its answer was invalid")
		}
		if ui.Subject == "" || ui.Subject != idt.Subject {
			return store.ProviderRoles{}, errors.New("userinfo is about another subject than the ID token")
		}
		if err := ui.Claims(&claims); err != nil {
			return store.ProviderRoles{}, errors.New("userinfo is not a JSON object")
		}
	case RolesFromAccessToken:
		var err error
		if claims, err = s.accessTokenClaims(ctx, tok.AccessToken, idt); err != nil {
			return store.ProviderRoles{}, err
		}
	default:
		if err := idt.Claims(&claims); err != nil {
			return store.ProviderRoles{}, errors.New("the ID token is not a JSON object")
		}
	}
	values, err := claimValues(claims, s.o.Roles.Claim)
	if err != nil {
		return store.ProviderRoles{}, err
	}
	return s.o.Roles.roles(values), nil
}

// accessTokenClaims verifies a JWT access token (signature, issuer, expiry), that it was
// issued to this client and, when the ID token says so (at_hash), that both belong together.
func (s *Sessions) accessTokenClaims(ctx context.Context, raw string, idt *oidc.IDToken) (map[string]any, error) {
	// The audience of an access token is an API, not this client: the client is checked below.
	at, err := s.provider.Verifier(&oidc.Config{SkipClientIDCheck: true}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("the access token is opaque or cannot be verified: %w", err)
	}
	if idt.AccessTokenHash != "" {
		if err := idt.VerifyAccessToken(raw); err != nil {
			return nil, errors.New("the access token does not match the ID token's at_hash")
		}
	}
	var claims map[string]any
	if err := at.Claims(&claims); err != nil {
		return nil, errors.New("the access token is not a JSON object")
	}
	// azp (OpenID Connect), client_id (RFC 9068) and cid (Okta) name the client. At least
	// one is there and every one that is names this client.
	found := false
	for _, name := range []string{"azp", "client_id", "cid"} {
		v, ok := claims[name]
		if !ok {
			continue
		}
		if v != s.o.ClientID {
			return nil, errors.New("the access token was issued to another client")
		}
		found = true
	}
	if !found {
		return nil, errors.New("the access token does not say which client it was issued to (azp or client_id)")
	}
	return claims, nil
}

// ManagesRoles reports whether team and application roles come from the identity provider,
// so people are not invited or promoted in Prova.
func (s *Sessions) ManagesRoles() bool { return s != nil && s.o.Roles != nil }

// admitProvider finishes the sign-in of u with the provider's roles. It answers the request
// itself and returns false when the person does not get in.
func (s *Sessions) admitProvider(w http.ResponseWriter, r *http.Request, org uuid.UUID, u *store.User, tok *oauth2.Token, idt *oidc.IDToken, domain string) (string, bool) {
	ctx := r.Context()
	roles, err := s.providerRoles(ctx, tok, idt)
	if err != nil {
		s.o.Log.Error("auth: sign-in refused, the identity provider's roles could not be read; nothing changed", "source", s.o.Roles.Source, "err", err)
		s.fail(w, http.StatusForbidden, "Prova could not read your roles from the identity provider. Ask the person who runs this Prova server to check its sign-in settings.")
		return "", false
	}
	var sync store.ProviderSync
	*u, sync, err = s.o.Store.AdmitProvider(ctx, org, *u, roles)
	if sync.NoOwner && (err == nil || errors.Is(err, store.ErrNoProviderRole)) {
		s.o.Log.Warn("auth: the identity provider lowered or removed the team's last admin; the next person with an owner role becomes one", "user", u.ID)
	}
	if errors.Is(err, store.ErrNoProviderRole) {
		s.o.Log.Info("auth: sign-in refused, no role from the identity provider", "domain", domain, "removed", sync.PreviousRole != "")
		s.fail(w, http.StatusForbidden, "Your account ("+u.Email+") has no role for this Prova team at the identity provider. Ask the person who manages access there, then sign in again.")
		return "", false
	}
	if err != nil {
		s.o.Log.Error("auth: admit", "err", err)
		s.fail(w, http.StatusServiceUnavailable, "Sign-in is unavailable. Try again later.")
		return "", false
	}
	if len(sync.UnknownApps) > 0 {
		s.o.Log.Warn("auth: PROVA_OIDC_ROLE_MAP names applications the team does not have", "apps", sync.UnknownApps)
	}
	return roles.TeamRole, true
}
