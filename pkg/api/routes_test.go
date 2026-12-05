package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// fakeIssuer serves just enough OIDC discovery for auth.NewSessions.
func fakeIssuer(t *testing.T) string {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                srv.URL,
			"authorization_endpoint":                srv.URL + "/authorize",
			"token_endpoint":                        srv.URL + "/token",
			"jwks_uri":                              srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// With OIDC sign-in, the OAuth server's SignIn hook is the Sessions value that NewHandler
// also receives: its /auth/* routes must be registered once (a duplicate panics at start).
func TestNewHandlerWithOIDCSignIn(t *testing.T) {
	ctx := context.Background()
	st := store.New(nil)
	org := uuid.New()
	orgOf := func(*http.Request) (uuid.UUID, error) { return org, nil }
	sessions, err := auth.NewSessions(ctx, auth.SessionsOptions{
		Store: st, PublicURL: "http://localhost:8080", Issuer: fakeIssuer(t),
		ClientID: "id", ClientSecret: "secret", OrgID: orgOf,
	})
	if err != nil {
		t.Fatal(err)
	}
	oa, err := oauth.NewServer(oauth.Options{
		Issuer: "http://localhost:8080", ResourcePath: "/mcp", Store: oauth.NewStore(nil),
		Data: st, SignIn: sessions, Scopes: oauth.AgentScopes,
	})
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, err := api.NewHandler(api.Options{
		Store: st, Blob: blobs, PublicURL: "http://localhost:8080", ResolveOrganization: orgOf,
		SigningKey: bytes.Repeat([]byte("k"), 32), Auth: &auth.Authenticator{Store: st, OrgID: orgOf},
		OAuth: oa, Sessions: sessions,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /auth/login: %d, want a redirect to the provider", rec.Code)
	}
}
