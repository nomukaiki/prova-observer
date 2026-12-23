package oauth

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// A paused person's client gets no tokens, and keeps its refresh token for after the next
// sign-in (ADR 0053).
func TestPausedPersonsClient(t *testing.T) {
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
	data.RolesMaxAge = time.Hour
	run := strings.ToLower(rand.Text()[:10])
	u, err := data.UpsertUser(ctx, store.User{Issuer: "test", Subject: run, Email: run + "@example.com", EmailVerified: true, Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := data.CreateOrg(ctx, "Paused "+run, "paused-"+run, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	confirmed := func(ago string) {
		t.Helper()
		if _, err := pg.Exec(ctx, `UPDATE memberships SET roles_confirmed_at = now() - $2::interval WHERE org_id = $1`, org.ID, ago); err != nil {
			t.Fatal(err)
		}
	}
	confirmed("1 minute")
	srv, err := NewServer(Options{Issuer: "http://localhost:8080", ResourcePath: "/mcp", Store: NewStore(pg), Data: data, SignIn: noSignIn{}, Scopes: AgentScopes})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)
	agent, err := data.EnsureOAuthAgent(ctx, org.ID, u.ID, "client", "Claude")
	if err != nil {
		t.Fatal(err)
	}
	first, err := srv.o.Store.issue(ctx, tokenRow{family: uuid.New(), clientID: "client", scope: "proofs:read", resource: srv.resource, orgID: org.ID, agentID: agent.ID}, "pat_", time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() (int, string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(url.Values{"grant_type": {"refresh_token"}, "client_id": {"client"}, "refresh_token": {first.refresh}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	exchangeable := func() bool {
		t.Helper()
		g, err := srv.subjectGrant(ctx, first.access)
		if err != nil {
			t.Fatal(err)
		}
		return g != nil
	}
	if !exchangeable() {
		t.Fatal("no exchange before the pause")
	}
	confirmed("2 hours")
	if exchangeable() {
		t.Error("the access token is exchanged during the pause")
	}
	for range 2 { // a retry must not count as reuse, which revokes the grant
		if code, body := refresh(); code != http.StatusBadRequest || !strings.Contains(body, "sign in to Prova again") {
			t.Errorf("refresh during the pause: %d %s", code, body)
		}
	}
	confirmed("1 minute")
	if !exchangeable() {
		t.Error("the access token does not work after the pause")
	}
	if code, body := refresh(); code != http.StatusOK {
		t.Errorf("refresh after the pause: %d %s", code, body)
	}
	if code, _ := refresh(); code != http.StatusBadRequest || exchangeable() {
		t.Errorf("a replayed refresh token no longer revokes the grant: %d", code)
	}
}

// The MCP server lists tools by the roles the exchange returns: those of the client that its
// person's team role allows (ADR 0052), and never nil, which would list every tool.
func TestExchangeRolesFollowThePerson(t *testing.T) {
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
	user := func(name string) uuid.UUID {
		u, err := data.UpsertUser(ctx, store.User{Issuer: "test", Subject: run + name, Email: name + run + "@example.com", EmailVerified: true, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	org, err := data.CreateOrg(ctx, "Roles "+run, "roles-"+run, user("owner"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Options{Issuer: "http://localhost:8080", ResourcePath: "/mcp", Store: NewStore(pg), Data: data, SignIn: noSignIn{}, Scopes: AgentScopes})
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string][]string{
		"": {"builder", "reviewer"}, store.RoleMember: {"builder", "reviewer"}, store.TeamReviewer: {"reviewer"}, store.TeamViewer: {},
	} {
		sponsor := uuid.Nil
		if role != "" {
			sponsor = user(role)
			if _, err := data.AddMember(ctx, org.ID, sponsor, role); err != nil {
				t.Fatal(err)
			}
		}
		tok, _ := tokens.New(tokens.Agent)
		if _, err := data.CreateTokenAgent(ctx, org.ID, sponsor, "Claude", tok.PublicID, tok.SecretHash, []string{"builder", "reviewer"}); err != nil {
			t.Fatal(err)
		}
		g, err := srv.subjectGrant(ctx, tok.String())
		if err != nil || g == nil || g.Roles == nil || !slices.Equal(g.Roles, want) {
			t.Errorf("client of %q: %+v %v, want %v", role, g, err, want)
		}
	}
}
