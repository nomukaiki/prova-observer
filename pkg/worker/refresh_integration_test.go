package worker_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// TestRefreshWithoutApp: a pull request in a repository without the GitHub App is synced
// anonymously; once GitHub says it is merged its proof moves from the inbox to Merged and
// the pull request is no longer refreshed. Drafts stay in the inbox.
func TestRefreshWithoutApp(t *testing.T) {
	url := os.Getenv("PROVA_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("PROVA_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pg, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := migrations.Postgres(ctx, pg, t.Logf); err != nil {
		t.Fatal(err)
	}
	st := store.New(pg)
	org := uuid.New()
	if _, err := pg.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'R', $2)`, org, "r"+strings.ReplaceAll(org.String()[:13], "-", "")); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	pr := map[string]any{"number": 3, "title": "Tidy", "state": "open", "draft": true, "html_url": "https://github.com/acme/x/pull/3",
		"user": map[string]string{"login": "dev"}, "head": map[string]string{"ref": "tidy", "sha": "abc"}, "base": map[string]string{"ref": "main"}}
	var auth []string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth = append(auth, r.Header.Get("Authorization"))
		if !strings.HasSuffix(r.URL.Path, "/pulls/3") {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(pr)
	}))
	defer gh.Close()

	repo, err := st.EnsureRepository(ctx, org, "acme", "x"+org.String()[:6])
	if err != nil {
		t.Fatal(err)
	}
	prID, err := st.EnsurePullRequest(ctx, org, repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	proofID, err := st.CreateProof(ctx, store.Proof{OrgID: org, Title: "Tidy works", Status: "passed", AuthorKind: "agent", AuthorID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Link(ctx, proofID, repo.ID, &prID, ""); err != nil {
		t.Fatal(err)
	}
	folder := func() string {
		t.Helper()
		ps, _, err := st.ListProofs(ctx, org, store.ProofFilter{})
		if err != nil || len(ps) != 1 {
			t.Fatalf("list: %v %d", err, len(ps))
		}
		return ps[0].Folder + "/" + ps[0].Links[0].PRState
	}
	stale := func() bool {
		t.Helper()
		ps, err := st.StalePullRequests(ctx, time.Now(), 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p.ID == prID {
				if p.Installed {
					t.Fatal("reported as installed")
				}
				return true
			}
		}
		return false
	}
	if got := folder(); got != "inbox/" {
		t.Fatalf("before sync: %s", got)
	}
	if !stale() {
		t.Fatal("never-synced pull request is not due for refresh")
	}

	w := worker.New(worker.Options{Store: st, GitHubAPIURL: gh.URL})
	job := store.Job{Kind: store.JobSyncPR, Payload: []byte(`{"pull_request_id":"` + prID.String() + `"}`)}
	if err := w.Handle(ctx, job); err != nil {
		t.Fatal(err)
	}
	if got := folder(); got != "inbox/draft" {
		t.Fatalf("draft: %s", got)
	}

	mu.Lock()
	pr["draft"], pr["state"], pr["merged_at"] = false, "closed", time.Now().UTC().Format(time.RFC3339)
	mu.Unlock()
	if err := w.Handle(ctx, job); err != nil {
		t.Fatal(err)
	}
	if got := folder(); got != "merged/merged" {
		t.Fatalf("merged: %s", got)
	}
	if stale() {
		t.Fatal("merged pull request is still refreshed")
	}
	c, err := st.CountProofs(ctx, org, store.ProofFilter{}, uuid.Nil)
	if err != nil || c.Inbox != 0 || c.Merged != 1 {
		t.Fatalf("counts %+v %v", c, err)
	}
	for _, a := range auth {
		if a != "" {
			t.Fatalf("anonymous sync sent credentials %q", a)
		}
	}
}
