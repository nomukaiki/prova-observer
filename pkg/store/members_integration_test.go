package store_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

func newStore(t *testing.T) (*store.Store, uuid.UUID) {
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
	org := uuid.New()
	if _, err := pg.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Team', $2)`, org, "t"+strings.ReplaceAll(org.String()[:13], "-", "")); err != nil {
		t.Fatal(err)
	}
	return store.New(pg), org
}

func person(email string) store.User {
	return store.User{Issuer: "test", Subject: email + uuid.NewString(), Email: email, EmailVerified: true, Name: email}
}

// TestAdmit: the first person owns an empty team; after that only invited people (or an
// allowed domain) get in, and a refused person leaves no trace.
func TestAdmit(t *testing.T) {
	st, org := newStore(t)
	ctx := context.Background()
	sfx := uuid.NewString()[:8]

	first, role, err := st.Admit(ctx, org, person("owner"+sfx+"@example.com"), store.Admission{})
	if err != nil || role != store.RoleOwner {
		t.Fatalf("first person: %q %v", role, err)
	}
	stranger := person("stranger" + sfx + "@gmail.com")
	if _, _, err := st.Admit(ctx, org, stranger, store.Admission{}); !errors.Is(err, store.ErrNotInvited) {
		t.Fatalf("stranger: %v", err)
	}
	var n int
	if err := st.PG.QueryRow(ctx, `SELECT count(*) FROM users WHERE oidc_subject = $1`, stranger.Subject).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused person stored: %d %v", n, err)
	}
	if _, role, err := st.Admit(ctx, org, person("colleague"+sfx+"@acme.test"), store.Admission{DomainAllowed: true}); err != nil || role != store.RoleMember {
		t.Fatalf("allowed domain: %q %v", role, err)
	}

	invited := person("Invited" + sfx + "@Gmail.com")
	if _, err := st.CreateInvitation(ctx, org, first.ID, "invited"+sfx+"@gmail.com", store.RoleOwner); err != nil {
		t.Fatal(err)
	}
	unverified := invited
	unverified.EmailVerified = false
	unverified.Subject += "-other"
	if _, _, err := st.Admit(ctx, org, unverified, store.Admission{}); !errors.Is(err, store.ErrNotInvited) {
		t.Fatalf("unverified address with an invitation: %v", err)
	}
	if _, role, err := st.Admit(ctx, org, invited, store.Admission{}); err != nil || role != store.RoleOwner {
		t.Fatalf("invited person: %q %v", role, err)
	}
	invs, err := st.ListInvitations(ctx, org)
	if err != nil || len(invs) != 0 {
		t.Fatalf("invitation still open after acceptance: %v %v", invs, err)
	}

	// A revoked invitation lets nobody in.
	late := person("late" + sfx + "@gmail.com")
	inv, err := st.CreateInvitation(ctx, org, first.ID, late.Email, store.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeInvitation(ctx, org, inv.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Admit(ctx, org, late, store.Admission{}); !errors.Is(err, store.ErrNotInvited) {
		t.Fatalf("revoked invitation: %v", err)
	}

	// A removed person cannot sign back in without a new invitation.
	colleague := person("removed" + sfx + "@gmail.com")
	if _, err := st.CreateInvitation(ctx, org, first.ID, colleague.Email, store.RoleMember); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.Admit(ctx, org, colleague, store.Admission{})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveMember(ctx, org, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Admit(ctx, org, colleague, store.Admission{}); !errors.Is(err, store.ErrNotInvited) {
		t.Fatalf("removed person signing back in: %v", err)
	}
}

// TestInvitationIsPerTeam: an invitation to one team does not admit anyone to another.
func TestInvitationIsPerTeam(t *testing.T) {
	st, orgA := newStore(t)
	_, orgB := newStore(t)
	ctx := context.Background()
	sfx := uuid.NewString()[:8]
	a, _, err := st.Admit(ctx, orgA, person("a"+sfx+"@example.com"), store.Admission{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Admit(ctx, orgB, person("b"+sfx+"@example.com"), store.Admission{}); err != nil {
		t.Fatal(err)
	}
	guest := person("guest" + sfx + "@example.com")
	if _, err := st.CreateInvitation(ctx, orgA, a.ID, guest.Email, store.RoleMember); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Admit(ctx, orgB, guest, store.Admission{}); !errors.Is(err, store.ErrNotInvited) {
		t.Fatalf("team A's invitation used on team B: %v", err)
	}
	if _, _, err := st.Admit(ctx, orgA, guest, store.Admission{}); err != nil {
		t.Fatalf("team A's invitation on team A: %v", err)
	}
}
