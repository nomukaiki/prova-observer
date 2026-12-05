package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	url := os.Getenv("PROVA_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("PROVA_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pg, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	if err := migrations.Postgres(ctx, pg, t.Logf); err != nil {
		t.Fatal(err)
	}
	return store.New(pg)
}

func newUser(t *testing.T, st *store.Store, name string) store.User {
	t.Helper()
	u, err := st.UpsertUser(context.Background(), store.User{Issuer: "test", Subject: uuid.NewString(), Email: name + "@example.com", EmailVerified: true, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func slug() string { return "t" + strings.ReplaceAll(uuid.NewString()[:13], "-", "") }

func TestHostedTeams(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	ana, bo := newUser(t, st, "ana"), newUser(t, st, "bo")

	s1, s2 := slug(), slug()
	o1, err := st.CreateOrg(ctx, "Zeta", s1, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateOrg(ctx, "Other", s1, bo.ID); !errors.Is(err, store.ErrSlugTaken) {
		t.Fatalf("duplicate slug: got %v, want ErrSlugTaken", err)
	}
	o2, err := st.CreateOrg(ctx, "Alpha", s2, bo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if role, err := st.AddMember(ctx, o2.ID, ana.ID, "member"); err != nil || role != "member" {
		t.Fatalf("AddMember = %q, %v", role, err)
	}
	if role, _ := st.AddMember(ctx, o2.ID, bo.ID, "member"); role != "owner" {
		t.Fatalf("AddMember changed an owner to %q", role)
	}
	got, err := st.GetOrgBySlug(ctx, s1)
	if err != nil || got.ID != o1.ID {
		t.Fatalf("GetOrgBySlug = %v, %v", got, err)
	}
	if _, err := st.GetOrgBySlug(ctx, slug()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown slug: %v", err)
	}
	ms, err := st.ListUserOrgs(ctx, ana.ID)
	if err != nil || len(ms) != 2 || ms[0].Org.Name != "Alpha" || ms[0].Role != "member" || ms[1].Role != "owner" {
		t.Fatalf("ListUserOrgs = %+v, %v", ms, err)
	}
}

func TestSessionsExternalSignIn(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	ana, bo := newUser(t, st, "ana"), newUser(t, st, "bo")
	team, err := st.CreateOrg(ctx, "Team", slug(), ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	s, err := auth.NewSessions(ctx, auth.SessionsOptions{
		Store: st, PublicURL: "https://team.example.com",
		OrgID: func(*http.Request) (uuid.UUID, error) { return team.ID, nil },
		SignInURL: func(_ *http.Request, ret string) string {
			return "https://app.example.com/teams/team?return=" + ret
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)

	// /auth/login goes to the account service; there is no callback here.
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "https://team.example.com/auth/login?return=/proofs", nil))
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || loc != "https://app.example.com/teams/team?return=/proofs" {
		t.Fatalf("login: %d %q", w.Code, loc)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "https://team.example.com/auth/callback", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("callback should not be served, got %d", w.Code)
	}

	// Start refuses people outside the team.
	w = httptest.NewRecorder()
	if err := s.Start(w, httptest.NewRequest("GET", "/", nil), bo.ID, team.ID, "/"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Start for a non-member: %v", err)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("cookies set for a non-member")
	}

	// A member gets a session that authenticates in this team.
	w = httptest.NewRecorder()
	if err := s.Start(w, httptest.NewRequest("GET", "/", nil), ana.ID, team.ID, "//evil.example"); err != nil {
		t.Fatal(err)
	}
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Fatalf("unsafe return kept: %q", loc)
	}
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	p, err := s.Principal(r, team.ID)
	if err != nil || p == nil || p.UserID != ana.ID || p.Role != "owner" {
		t.Fatalf("Principal = %+v, %v", p, err)
	}
	if p, _ := s.Principal(r, uuid.New()); p != nil {
		t.Fatal("session authenticated in another team")
	}
	if err := st.DeleteUserSessions(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Principal(r, team.ID); p != nil {
		t.Fatal("session survived DeleteUserSessions")
	}
}
