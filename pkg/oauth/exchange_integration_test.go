package oauth

import (
	"context"
	"crypto/rand"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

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
