package oauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// handlerTransport answers every request in process, standing in for the internet.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

const claudeClientID = "https://claude.ai/oauth/mcp-oauth-client-metadata"

func TestClaudeAutoConnect(t *testing.T) {
	pgURL := os.Getenv("PROVA_TEST_POSTGRES_URL")
	if pgURL == "" {
		t.Skip("PROVA_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pg, err := pgxpool.New(ctx, pgURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	if err := migrations.Postgres(ctx, pg, t.Logf); err != nil {
		t.Fatal(err)
	}
	data := store.New(pg)
	run := strings.ToLower(rand.Text()[:10])

	// A team with a verified member, an unverified one, and the trusted Claude issuer.
	newUser := func(email string, verified bool) uuid.UUID {
		u, err := data.UpsertUser(ctx, store.User{Issuer: "https://accounts.google.com", Subject: run + email, Email: email, EmailVerified: verified, Name: "Avery Morgan"})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	owner := newUser("avery-"+run+"@example.com", true)
	unverified := newUser("sam-"+run+"@example.com", false)
	org, err := data.CreateOrg(ctx, "Auto "+run, "auto-"+run, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.AddMember(ctx, org.ID, unverified, store.RoleMember); err != nil {
		t.Fatal(err)
	}
	issuer := "https://identity.anthropic.com/issuers/iss_" + run
	if err := data.AddTrustedIssuer(ctx, org.ID, owner, issuer); err != nil {
		t.Fatal(err)
	}

	// Claude: its client metadata document and the issuer's discovery document and keys.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	jwk := jose.JSONWebKey{Key: &key.PublicKey, KeyID: "k1", Algorithm: "ES256", Use: "sig"}
	internet := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.String() {
		case claudeClientID:
			fmt.Fprintf(w, claudeDocument, claudeClientID, "")
		case issuer + "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "jwks_uri": issuer + "/jwks.json"})
		case issuer + "/jwks.json":
			w.Header().Set("Cache-Control", "max-age=300")
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwk}})
		default:
			http.NotFound(w, r)
		}
	})
	team := "https://auto-" + run + ".prova.test"
	srv, err := NewServer(Options{
		Issuer: team, ResourcePath: "/mcp", ResourceName: "Prova", Scopes: AgentScopes,
		Store: NewStore(pg), Data: data, SignIn: noSignIn{},
		MetadataClient: &http.Client{Transport: handlerTransport{internet}},
		Organization:   func(*http.Request) (uuid.UUID, error) { return org.ID, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	type claims map[string]any
	base := func(email string) claims {
		now := time.Now()
		return claims{
			"iss": issuer, "sub": "opaque" + email, "email": email, "aud": []string{team},
			"client_id": claudeClientID, "resource": team + "/mcp", "aud_tenant": "anything",
			"iat": now.Unix(), "exp": now.Add(45 * time.Second).Unix(), "jti": rand.Text(),
		}
	}
	sign := func(c claims, typ string, k any, alg jose.SignatureAlgorithm) string {
		opts := (&jose.SignerOptions{}).WithHeader(jose.HeaderKey("kid"), "k1")
		if typ != "" {
			opts = opts.WithType(jose.ContentType(typ))
		}
		s, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: k}, opts)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(c)
		obj, err := s.Sign(b)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := obj.CompactSerialize()
		return out
	}
	good := func(c claims) string { return sign(c, "oauth-id-jag+jwt", key, jose.ES256) }
	post := func(assertion string, extra url.Values) (int, map[string]any) {
		f := url.Values{"grant_type": {grantJWTBearer}, "assertion": {assertion}, "client_id": {claudeClientID}, "resource": {team + "/mcp"}}
		for k, v := range extra {
			f[k] = v
		}
		req := httptest.NewRequest(http.MethodPost, team+"/oauth/token", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	refused := func(name, wantErr string, code int, body map[string]any) {
		t.Helper()
		if code < 400 || body["error"] != wantErr {
			t.Errorf("%s: got %d %v, want %s", name, code, body, wantErr)
		}
	}

	// The metadata advertises the grant.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, team+"/.well-known/oauth-authorization-server", nil))
	if !strings.Contains(rec.Body.String(), grantJWTBearer) {
		t.Fatalf("metadata lacks jwt-bearer: %s", rec.Body.String())
	}

	// A member's assertion gets an access token, no refresh token, for an agent they sponsor.
	member := base("Avery-" + run + "@Example.com") // letter case differs from Prova's copy
	assertion := good(member)
	code, body := post(assertion, nil)
	if code != http.StatusOK || body["access_token"] == nil || body["refresh_token"] != nil || body["scope"] != "proofs:read proofs:write evidence:write" {
		t.Fatalf("member: %d %v", code, body)
	}
	g, err := srv.subjectGrant(ctx, body["access_token"].(string))
	if err != nil || g == nil || g.OrgID != org.ID {
		t.Fatalf("grant: %+v %v", g, err)
	}
	agent, err := data.GetAgent(ctx, org.ID, g.AgentID)
	if err != nil || agent.SponsorUserID != owner || agent.Name != "Claude" || agent.Source != "oauth" {
		t.Fatalf("agent: %+v %v", agent, err)
	}

	// The same assertion again is a replay.
	code, body = post(assertion, nil)
	refused("replay", "invalid_grant", code, body)

	// Without a resource parameter or claim it still works, for this server.
	c := base("avery-" + run + "@example.com")
	delete(c, "resource")
	if code, body := post(good(c), url.Values{"resource": {""}}); code != http.StatusOK {
		t.Fatalf("no resource: %d %v", code, body)
	}

	cases := []struct {
		name    string
		mutate  func(claims)
		raw     func(claims) string
		extra   url.Values
		wantErr string
	}{
		{name: "issuer differs only in path", mutate: func(c claims) { c["iss"] = issuer + "x" }, wantErr: "invalid_grant"},
		{name: "another team's audience", mutate: func(c claims) { c["aud"] = []string{"https://other.prova.test"} }, wantErr: "invalid_grant"},
		{name: "two audiences", mutate: func(c claims) { c["aud"] = []string{team, "https://other.prova.test"} }, wantErr: "invalid_grant"},
		{name: "client mismatch", mutate: func(c claims) { c["client_id"] = "https://evil.example/client" }, wantErr: "invalid_grant"},
		{name: "expired", mutate: func(c claims) { c["exp"] = time.Now().Add(-2 * time.Minute).Unix() }, wantErr: "invalid_grant"},
		{name: "no jti", mutate: func(c claims) { delete(c, "jti") }, wantErr: "invalid_grant"},
		{name: "no sub", mutate: func(c claims) { delete(c, "sub") }, wantErr: "invalid_grant"},
		{name: "resource claim for another server", mutate: func(c claims) { c["resource"] = "https://other.prova.test/mcp" }, wantErr: "invalid_grant"},
		{name: "resource parameter for another server", extra: url.Values{"resource": {"https://other.prova.test/mcp"}}, wantErr: "invalid_target"},
		{name: "not a member", mutate: func(c claims) { c["email"] = "stranger-" + run + "@example.com" }, wantErr: "access_denied"},
		{name: "unverified address", mutate: func(c claims) { c["email"] = "sam-" + run + "@example.com" }, wantErr: "access_denied"},
		{name: "wrong typ", raw: func(c claims) string { return sign(c, "JWT", key, jose.ES256) }, wantErr: "invalid_grant"},
		{name: "HMAC", raw: func(c claims) string {
			return sign(c, "oauth-id-jag+jwt", []byte("0123456789abcdef0123456789abcdef"), jose.HS256)
		}, wantErr: "invalid_grant"},
		{name: "another key", raw: func(c claims) string {
			other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			return sign(c, "oauth-id-jag+jwt", other, jose.ES256)
		}, wantErr: "invalid_grant"},
	}
	for _, tc := range cases {
		c := base("avery-" + run + "@example.com")
		if tc.mutate != nil {
			tc.mutate(c)
		}
		raw := good(c)
		if tc.raw != nil {
			raw = tc.raw(c)
		}
		code, body := post(raw, tc.extra)
		refused(tc.name, tc.wantErr, code, body)
	}

	// Claude's word is not enough while the person is paused (ADR 0053).
	data.RolesMaxAge = time.Hour
	code, body = post(good(base("avery-"+run+"@example.com")), nil)
	refused("paused", "access_denied", code, body)
	data.RolesMaxAge = 0

	// Once the admin removes the issuer, its assertions stop working.
	if err := data.RemoveTrustedIssuer(ctx, org.ID, issuer); err != nil {
		t.Fatal(err)
	}
	code, body = post(good(base("avery-"+run+"@example.com")), nil)
	refused("removed issuer", "invalid_grant", code, body)

	// A server without Organization does not offer the grant.
	off, _ := NewServer(Options{Issuer: team, ResourcePath: "/mcp", Store: NewStore(pg), Data: data, SignIn: noSignIn{}, Logger: slog.Default()})
	offMux := http.NewServeMux()
	off.RegisterRoutes(offMux)
	rec = httptest.NewRecorder()
	offMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, team+"/.well-known/oauth-authorization-server", nil))
	if strings.Contains(rec.Body.String(), grantJWTBearer) {
		t.Fatal("grant advertised without Organization")
	}
}

type noSignIn struct{}

func (noSignIn) CurrentUser(*http.Request) (*auth.Principal, error) { return nil, nil }
func (noSignIn) StartSignIn(w http.ResponseWriter, _ *http.Request, _ string) {
	http.Error(w, "no sign-in", http.StatusForbidden)
}
