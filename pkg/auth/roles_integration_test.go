package auth_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// idp is an OpenID provider that signs in whoever the test says, with its claims.
type idp struct {
	srv      *httptest.Server
	key, bad *rsa.PrivateKey
	nonce    string
	id       map[string]any // more ID token claims
	access   any            // access token: claims to sign, or a string sent as is
	badSig   bool           // sign the access token with a key the provider does not publish
	userinfo map[string]any
	scope    string // what the last authorization asked for
}

func newIDP(t *testing.T) *idp {
	t.Helper()
	p := &idp{access: "opaque"}
	for _, k := range []**rsa.PrivateKey{&p.key, &p.bad} {
		var err error
		if *k, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		u := p.srv.URL
		reply(w, map[string]any{"issuer": u, "authorization_endpoint": u + "/authorize", "token_endpoint": u + "/token",
			"jwks_uri": u + "/jwks", "userinfo_endpoint": u + "/userinfo", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: p.key.Public(), KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		access, ok := p.access.(string)
		if !ok {
			key := p.key
			if p.badSig {
				key = p.bad
			}
			access = p.sign(t, key, p.access.(map[string]any))
		}
		reply(w, map[string]any{"access_token": access, "token_type": "Bearer", "id_token": p.sign(t, p.key, p.id)})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, _ *http.Request) {
		if p.userinfo == nil {
			http.Error(w, "secret-claim-value", http.StatusInternalServerError)
			return
		}
		reply(w, p.userinfo)
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *idp) sign(t *testing.T, key *rsa.PrivateKey, more map[string]any) string {
	claims := map[string]any{"iss": p.srv.URL, "aud": "prova", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": p.nonce}
	maps.Copy(claims, more)
	b, _ := json.Marshal(claims)
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
	if err != nil {
		t.Error(err)
		return ""
	}
	sig, err := s.Sign(b)
	if err != nil {
		t.Error(err)
		return ""
	}
	out, _ := sig.CompactSerialize()
	return out
}

// deployment is one team with sign-in from an idp and roles from it.
type deployment struct {
	*idp
	st  *store.Store
	org uuid.UUID
	mux *http.ServeMux
	log bytes.Buffer
	s   *auth.Sessions
	// cookies of the last sign-in
	cookies []*http.Cookie
}

func deploy(t *testing.T, claim, source, roleMap string, change ...func(*auth.SessionsOptions)) *deployment {
	t.Helper()
	d := &deployment{idp: newIDP(t), st: testStore(t), org: uuid.New(), mux: http.NewServeMux()}
	if _, err := d.st.PG.Exec(context.Background(), `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Team', $2)`, d.org, slug()); err != nil {
		t.Fatal(err)
	}
	roles, err := auth.ParseRoles(claim, source, roleMap, "")
	if err != nil {
		t.Fatal(err)
	}
	o := auth.SessionsOptions{Store: d.st, PublicURL: "https://prova.test", Issuer: d.srv.URL, ClientID: "prova", ClientSecret: "s",
		OrgID: func(*http.Request) (uuid.UUID, error) { return d.org, nil }, Roles: roles, Log: slog.New(slog.NewTextHandler(&d.log, nil))}
	for _, f := range change {
		f(&o)
	}
	s, err := auth.NewSessions(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	s.RegisterRoutes(d.mux)
	d.s = s
	return d
}

// signIn runs the whole browser flow as sub with more ID token claims and returns the
// callback's status (302: signed in) and page.
func (d *deployment) signIn(t *testing.T, sub string, more map[string]any) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	d.mux.ServeHTTP(w, httptest.NewRequest("GET", "https://prova.test/auth/login", nil))
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	d.nonce, d.scope = loc.Query().Get("nonce"), loc.Query().Get("scope")
	d.id = map[string]any{"sub": sub, "email": sub + "@example.com", "email_verified": true, "name": sub}
	maps.Copy(d.id, more)
	r := httptest.NewRequest("GET", "https://prova.test/auth/callback?code=c&state="+url.QueryEscape(loc.Query().Get("state")), nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	w = httptest.NewRecorder()
	d.mux.ServeHTTP(w, r)
	d.cookies = w.Result().Cookies()
	return w.Code, w.Body.String()
}

// member returns the person's id and team role ("" when not a member), and whether Prova
// stores anything about them.
func (d *deployment) member(t *testing.T, sub string) (id uuid.UUID, role string, stored bool) {
	t.Helper()
	err := d.st.PG.QueryRow(context.Background(), `SELECT u.id, COALESCE((SELECT role FROM memberships WHERE org_id = $1 AND user_id = u.id), '')
		FROM users u WHERE oidc_issuer = $2 AND oidc_subject = $3`, d.org, d.srv.URL, sub).Scan(&id, &role)
	return id, role, err == nil
}

func groups(v ...string) map[string]any { return map[string]any{"groups": v} }

const teamMap = `[{"value":"admins","team_role":"owner"},{"value":"users","team_role":"member"}]`

// TestRolesFromEverySource: each claim layout works from each source.
func TestRolesFromEverySource(t *testing.T) {
	layouts := map[string]struct {
		pointer string
		claim   map[string]any
	}{
		"flat":       {"/groups", groups("other", "admins")},
		"nested":     {"/resource_access/prova/roles", map[string]any{"resource_access": map[string]any{"prova": map[string]any{"roles": []string{"admins"}}}}},
		"string":     {"/role", map[string]any{"role": "admins"}},
		"namespaced": {"/https:~1~1example.com~1roles", map[string]any{"https://example.com/roles": []string{"admins"}}},
	}
	for _, source := range []string{"", "id_token", "userinfo", "access_token"} {
		for name, l := range layouts {
			t.Run(source+"/"+name, func(t *testing.T) {
				d := deploy(t, l.pointer, source, teamMap)
				id := map[string]any{}
				switch source {
				case "userinfo":
					d.userinfo = map[string]any{"sub": "ana"}
					maps.Copy(d.userinfo, l.claim)
				case "access_token":
					at := map[string]any{"sub": "ana", "azp": "prova", "aud": "account"}
					maps.Copy(at, l.claim)
					d.access = at
				default:
					id = l.claim
				}
				if code, body := d.signIn(t, "ana", id); code != http.StatusFound {
					t.Fatalf("sign-in: %d %s\n%s", code, body, d.log.String())
				}
				if _, role, _ := d.member(t, "ana"); role != store.RoleOwner {
					t.Fatalf("role %q", role)
				}
			})
		}
	}
}

// TestNoRoleNoEntry: without a mapped team role nobody gets in, not even as the first person,
// with an invitation or from an allowed domain, and nothing is stored about them.
func TestNoRoleNoEntry(t *testing.T) {
	d := deploy(t, "/groups", "", `[{"value":"admins","team_role":"owner"},{"value":"guests","app":"Checkout","app_role":"viewer"}]`,
		func(o *auth.SessionsOptions) {
			o.AllowedDomains = []string{"example.com"}
			o.Scopes = []string{"groups", "email"}
		})
	if _, err := d.st.CreateInvitation(context.Background(), d.org, uuid.Nil, "eve@example.com", store.RoleOwner); err != nil {
		t.Fatal(err)
	}
	for name, claims := range map[string]map[string]any{"no claim": nil, "empty": groups(), "other": groups("staff"), "app role only": groups("guests"), "malformed": {"groups": 7}} {
		if code, _ := d.signIn(t, "eve", claims); code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
		if _, _, stored := d.member(t, "eve"); stored {
			t.Errorf("%s: something was stored", name)
		}
	}
	if d.scope != "openid email profile groups" {
		t.Errorf("scopes %q", d.scope)
	}
	var n int
	if err := d.st.PG.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE org_id = $1`, d.org).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d audit entries, %v", n, err)
	}
	// The verified e-mail check stays.
	if code, _ := d.signIn(t, "eve", map[string]any{"groups": []string{"admins"}, "email_verified": false}); code != http.StatusForbidden {
		t.Errorf("unverified address: %d", code)
	}
}

// TestRolesFollowTheProvider: a role goes up and down at the next sign-in, the last owner
// included; losing every role ends the membership and every credential; an unreadable claim
// refuses the sign-in and changes nothing.
func TestRolesFollowTheProvider(t *testing.T) {
	ctx := context.Background()
	d := deploy(t, "/groups", "", teamMap)
	enter := func(g ...string) (uuid.UUID, string) {
		t.Helper()
		if code, body := d.signIn(t, "ana", groups(g...)); code != http.StatusFound {
			t.Fatalf("sign-in with %v: %d %s", g, code, body)
		}
		id, role, _ := d.member(t, "ana")
		return id, role
	}
	id, role := enter("admins", "users")
	if role != store.RoleOwner {
		t.Fatalf("role %q", role)
	}
	if _, role = enter("users"); role != store.RoleMember {
		t.Fatalf("after losing admins: %q", role)
	}
	if !strings.Contains(d.log.String(), "last admin") {
		t.Error("no warning about the last admin")
	}
	enter("users") // unchanged: no audit entry

	agent, api := mustToken(t, tokens.Agent), mustToken(t, tokens.API)
	ag, err := d.st.CreateTokenAgent(ctx, d.org, id, "Claude", agent.PublicID, agent.SecretHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.st.CreateAPIToken(ctx, store.APIToken{OrgID: d.org, Name: "ci", PublicID: api.PublicID, SecretHash: api.SecretHash,
		Scopes: auth.AgentScopes, ExpiresAt: time.Now().Add(time.Hour)}, id); err != nil {
		t.Fatal(err)
	}
	alive := func() (agentOK, tokenOK bool, sessions int) {
		t.Helper()
		_, e1 := d.st.ActiveAgent(ctx, ag.ID)
		_, e2 := d.st.APITokenByPublicID(ctx, api.PublicID)
		if err := d.st.PG.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE org_id = $1 AND user_id = $2`, d.org, id).Scan(&sessions); err != nil {
			t.Fatal(err)
		}
		return e1 == nil, e2 == nil, sessions
	}
	for _, unreadable := range []map[string]any{{"groups": map[string]any{"x": 1}}, {"_claim_names": map[string]any{"groups": "src1"}, "_claim_sources": map[string]any{"src1": map[string]any{"endpoint": "https://graph.example"}}}} {
		if code, _ := d.signIn(t, "ana", unreadable); code != http.StatusForbidden {
			t.Fatalf("unreadable claim: %d", code)
		}
		if a, tok, n := alive(); !a || !tok || n != 3 {
			t.Fatalf("an unreadable claim changed something: agent %v, token %v, %d sessions", a, tok, n)
		}
	}
	if code, body := d.signIn(t, "ana", nil); code != http.StatusForbidden || !strings.Contains(body, "no role") {
		t.Fatalf("without roles: %d %s", code, body)
	}
	if _, role, _ := d.member(t, "ana"); role != "" {
		t.Fatalf("still a %s", role)
	}
	if a, tok, n := alive(); a || tok || n != 0 {
		t.Fatalf("left behind: agent %v, token %v, %d sessions", a, tok, n)
	}

	rows, err := d.st.PG.Query(ctx, `SELECT action || ' ' || (details->>'old_role') || '>' || (details->>'new_role') FROM audit_log
		WHERE org_id = $1 AND actor_kind = 'system' AND target = $2 ORDER BY id`, d.org, id.String())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if s := strings.Join(got, ", "); s != "member.join >owner, member.role owner>member, member.remove member>" {
		t.Errorf("audit log: %s", s)
	}
}

// TestRolesMaxAge: people whose roles were not confirmed for too long are paused with their
// credentials, nothing is revoked, and signing in ends the pause (ADR 0053).
func TestRolesMaxAge(t *testing.T) {
	ctx := context.Background()
	d := deploy(t, "/groups", "", teamMap, func(o *auth.SessionsOptions) { o.Roles.MaxAge = time.Hour })
	if code, body := d.signIn(t, "ana", groups("users")); code != http.StatusFound {
		t.Fatalf("sign-in: %d %s", code, body)
	}
	ana, _, _ := d.member(t, "ana")
	cookies := d.cookies

	token := func(sponsor uuid.UUID) string {
		tok := mustToken(t, tokens.Agent)
		if _, err := d.st.CreateTokenAgent(ctx, d.org, sponsor, "Claude", tok.PublicID, tok.SecretHash, nil); err != nil {
			t.Fatal(err)
		}
		return tok.String()
	}
	apiTok := mustToken(t, tokens.API)
	if _, err := d.st.CreateAPIToken(ctx, store.APIToken{OrgID: d.org, Name: "script", PublicID: apiTok.PublicID, SecretHash: apiTok.SecretHash,
		Scopes: auth.AgentScopes, ExpiresAt: time.Now().Add(time.Hour)}, ana); err != nil {
		t.Fatal(err)
	}
	a := &auth.Authenticator{Store: d.st, OrgID: func(*http.Request) (uuid.UUID, error) { return d.org, nil }, Sessions: d.s, AdminToken: "operator-token"}
	who := func(bearer string) bool {
		t.Helper()
		r := httptest.NewRequest("GET", "https://prova.test/api", nil)
		if bearer == "" {
			for _, c := range cookies {
				r.AddCookie(c)
			}
		} else {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		p, err := a.Authenticate(r)
		if err != nil {
			t.Fatal(err)
		}
		return p != nil
	}
	mine := map[string]string{"session": "", "MCP client": token(ana), "API token": apiTok.String()}
	others := map[string]string{"operator": "operator-token", "client without a person": token(uuid.Nil)}
	check := func(when string, want bool) {
		t.Helper()
		for name, tok := range mine {
			if who(tok) != want {
				t.Errorf("%s: %s works: %v", when, name, !want)
			}
		}
		for name, tok := range others {
			if !who(tok) {
				t.Errorf("%s: %s stopped working", when, name)
			}
		}
		ms, err := d.st.ListMembers(ctx, d.org)
		if err != nil || len(ms) != 1 || ms[0].Paused == want {
			t.Errorf("%s: members %+v %v", when, ms, err)
		}
	}
	confirmed := func(sql string) {
		t.Helper()
		if _, err := d.st.PG.Exec(ctx, `UPDATE memberships SET roles_confirmed_at = `+sql+` WHERE org_id = $1`, d.org); err != nil {
			t.Fatal(err)
		}
	}
	check("just signed in", true)
	confirmed("now() - interval '59 minutes'")
	check("before the limit", true)
	confirmed("now() - interval '61 minutes'")
	check("after the limit", false)
	if code, _ := d.signIn(t, "ana", groups("users")); code != http.StatusFound {
		t.Fatal("a paused person cannot sign in")
	}
	check("signed in again", true) // with the same old cookie and tokens
	confirmed("NULL")
	check("never confirmed", false)
	d.st.RolesMaxAge = 0
	check("no limit", true)
}

func mustToken(t *testing.T, kind string) tokens.Token {
	t.Helper()
	tok, err := tokens.New(kind)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// TestAppRolesFollowTheProvider: mapped application roles come and go with the claim; roles
// given in Prova and other people's stay; the higher of the two applies.
func TestAppRolesFollowTheProvider(t *testing.T) {
	ctx := context.Background()
	d := deploy(t, "/groups", "", `[{"value":"users","team_role":"member"},{"value":"checkout","app":"checkOUT","app_role":"editor"},
		{"value":"guests","app":"Checkout","app_role":"viewer"},{"value":"users","app":"Nowhere","app_role":"viewer"}]`)
	app := uuid.New()
	if _, err := d.st.PG.Exec(ctx, `INSERT INTO apps (id, org_id, name, restricted) VALUES ($1, $2, 'Checkout', true)`, app, d.org); err != nil {
		t.Fatal(err)
	}
	role := func(sub string, g ...string) string {
		t.Helper()
		if code, body := d.signIn(t, sub, groups(g...)); code != http.StatusFound {
			t.Fatalf("%s: %d %s", sub, code, body)
		}
		id, _, _ := d.member(t, sub)
		r, err := d.st.AppRole(ctx, d.org, "Checkout", id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := role("bo", "users"); r != "" {
		t.Fatalf("bo without a mapped app role: %q", r)
	}
	bo, _, _ := d.member(t, "bo")
	if err := d.st.SetAppAccess(ctx, d.org, app, true, []store.AppMember{{UserID: bo, Role: store.AppViewer}}, true); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		sub, want string
		groups    []string
	}{
		{"ana", "editor", []string{"users", "guests", "checkout"}},
		{"ana", "viewer", []string{"users", "guests"}},
		{"ana", "", []string{"users"}},
		{"bo", "editor", []string{"users", "checkout"}}, // manual viewer, provider editor
		{"bo", "viewer", []string{"users"}},             // the manual role is left
	} {
		if r := role(step.sub, step.groups...); r != step.want {
			t.Errorf("%s with %v: %q, want %q", step.sub, step.groups, r, step.want)
		}
	}
	var n int
	if err := d.st.PG.QueryRow(ctx, `SELECT count(*) FROM apps WHERE org_id = $1`, d.org).Scan(&n); err != nil || n != 1 {
		t.Errorf("a mapping created an application: %d %v", n, err)
	}
	if !strings.Contains(d.log.String(), "Nowhere") {
		t.Error("the unknown application was not logged")
	}
}

// TestAccessTokenChecks: roles are read only from an access token this provider signed for
// this client.
func TestAccessTokenChecks(t *testing.T) {
	d := deploy(t, "/groups", "access_token", teamMap)
	with := func(more map[string]any) map[string]any {
		c := map[string]any{"sub": "ana", "azp": "prova", "groups": []string{"admins"}}
		maps.Copy(c, more)
		for k, v := range c {
			if v == nil {
				delete(c, k)
			}
		}
		return c
	}
	for name, tc := range map[string]struct {
		access any
		badSig bool
		id     map[string]any
	}{
		"opaque":            {access: "opaque"},
		"bad signature":     {access: with(nil), badSig: true},
		"another issuer":    {access: with(map[string]any{"iss": "https://other.test"})},
		"expired":           {access: with(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})},
		"another client":    {access: with(map[string]any{"azp": "other"})},
		"clients disagree":  {access: with(map[string]any{"client_id": "other"})},
		"no client":         {access: with(map[string]any{"azp": nil})},
		"client not a text": {access: with(map[string]any{"azp": []string{"prova"}})},
		"at_hash mismatch":  {access: with(nil), id: map[string]any{"at_hash": "AAAA"}},
	} {
		d.access, d.badSig = tc.access, tc.badSig
		if code, _ := d.signIn(t, "ana", tc.id); code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
	if _, _, stored := d.member(t, "ana"); stored {
		t.Fatal("a refused sign-in stored something")
	}
	d.badSig = false
	for name, claims := range map[string]map[string]any{"client_id": {"azp": nil, "client_id": "prova"}, "cid (Okta)": {"azp": nil, "cid": "prova"}} {
		d.access = with(claims)
		if code, _ := d.signIn(t, "ana", nil); code != http.StatusFound {
			t.Errorf("%s: %d", name, code)
		}
	}
	raw := d.sign(t, d.key, with(nil))
	sum := sha256.Sum256([]byte(raw))
	d.access = raw
	if code, _ := d.signIn(t, "ana", map[string]any{"at_hash": base64.RawURLEncoding.EncodeToString(sum[:16])}); code != http.StatusFound {
		t.Errorf("matching at_hash: %d", code)
	}
}

// TestUserInfoChecks: userinfo must answer, about the same person; what it says is not logged.
func TestUserInfoChecks(t *testing.T) {
	d := deploy(t, "/groups", "userinfo", teamMap)
	for name, ui := range map[string]map[string]any{
		"another subject": {"sub": "bo", "groups": []string{"admins"}},
		"no subject":      {"groups": []string{"admins"}},
		"unavailable":     nil,
	} {
		d.userinfo = ui
		if code, _ := d.signIn(t, "ana", nil); code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
	if strings.Contains(d.log.String(), "secret-claim-value") {
		t.Error("the userinfo answer was logged")
	}
}

// TestRolesNeedSignInHere: a distribution that signs people in elsewhere cannot set Roles.
func TestRolesNeedSignInHere(t *testing.T) {
	roles, err := auth.ParseRoles("/groups", "", teamMap, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.NewSessions(context.Background(), auth.SessionsOptions{Store: store.New(nil), OrgID: func(*http.Request) (uuid.UUID, error) { return uuid.Nil, nil },
		SignInURL: func(*http.Request, string) string { return "" }, Roles: roles}); err == nil {
		t.Fatal("accepted Roles with SignInURL")
	}
}
