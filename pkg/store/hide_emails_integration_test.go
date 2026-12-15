package store_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
)

// TestHideSponsorEmailsMigration: migration 0018 names agents' sponsors by display name
// instead of e-mail address in stored names (ADR 0039), and leaves other names alone.
func TestHideSponsorEmailsMigration(t *testing.T) {
	st, org := newStore(t)
	ctx := context.Background()
	sfx := uuid.NewString()[:8]
	named, unnamed := "ana"+sfx+"@example.com", "bo"+sfx+"@example.com"
	for _, u := range []struct{ email, name string }{{named, "Ana Lima"}, {unnamed, ""}} {
		if _, err := st.PG.Exec(ctx, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'test', $2, $3, $4)`,
			uuid.New(), u.email+uuid.NewString(), u.email, u.name); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]string{
		"Claude (for " + named + ")":          "Claude (for Ana Lima)",
		"Claude Code (for " + unnamed + ")":   "Claude Code",
		"Claude (for gone" + sfx + "@x.test)": "Claude",
		"Joao Martins":                        "Joao Martins",
		"API token deploy":                    "API token deploy",
	}
	ids := map[string]uuid.UUID{}
	for before := range cases {
		id := uuid.New()
		ids[before] = id
		if _, err := st.PG.Exec(ctx, `INSERT INTO proofs (id, org_id, title, author_kind, author_id, author_name, reviewer_name) VALUES ($1, $2, 't', 'agent', 'a', $3, $3)`,
			id, org, before); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := os.ReadFile("../migrations/postgres/0018_hide_sponsor_emails.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := st.PG.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	for before, want := range cases {
		var author, reviewer string
		if err := st.PG.QueryRow(ctx, `SELECT author_name, reviewer_name FROM proofs WHERE id = $1`, ids[before]).Scan(&author, &reviewer); err != nil {
			t.Fatal(err)
		}
		if author != want || reviewer != want {
			t.Errorf("%q became %q / %q, want %q", before, author, reviewer, want)
		}
	}
}
