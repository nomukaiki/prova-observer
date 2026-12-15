package worker_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

type fakeGitHub struct {
	mu       sync.Mutex
	requests []string
	body     string
	// files lists the pull request's changed paths; config is .prova.yml ("" = none).
	files    []string
	config   string
	comments []map[string]any
	checks   []map[string]any
	// deleted: the summary comment was deleted on GitHub, so editing it is a 404.
	deleted bool
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/access_tokens"):
		_, _ = w.Write([]byte(`{"token":"ghs_test","expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`))
	case strings.HasSuffix(r.URL.Path, "/files"):
		var out []map[string]string
		if r.URL.Query().Get("page") == "1" {
			for _, p := range f.files {
				out = append(out, map[string]string{"filename": p})
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	case strings.Contains(r.URL.Path, "/contents/"):
		if f.config == "" {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(f.config))})
	case strings.HasSuffix(r.URL.Path, "/check-runs"):
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.checks = append(f.checks, in)
		_, _ = w.Write([]byte(`{"id":5}`))
	case strings.Contains(r.URL.Path, "/pulls/"):
		_, _ = w.Write([]byte(`{"number":7,"title":"Add search","state":"open","html_url":"https://github.com/acme/shop/pull/7","user":{"login":"dev"},"head":{"ref":"feat/search","sha":"abc1234def"},"base":{"ref":"main"}}`))
	case strings.Contains(r.URL.Path, "/comments") && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(f.comments)
	case strings.Contains(r.URL.Path, "/comments/") && r.Method == http.MethodPatch && f.deleted:
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
	case strings.Contains(r.URL.Path, "/comments"):
		var in struct{ Body string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.body = in.Body
		if r.Method == http.MethodPost {
			f.comments = append(f.comments, map[string]any{"id": 99, "body": in.Body})
		}
		_, _ = w.Write([]byte(`{"id":99}`))
	default:
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{}`)
	}
}

func (f *fakeGitHub) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

// TestPRComment: sync fills PR metadata; the comment lists proofs without evidence links,
// is skipped when unchanged and edited in place when proofs change.
func TestPRComment(t *testing.T) {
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
	if _, err := pg.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'W', $2)`, org, "w"+strings.ReplaceAll(org.String()[:13], "-", "")); err != nil {
		t.Fatal(err)
	}
	repoName := "shop" + org.String()[:6]
	if err := st.SetRepositoryInstallation(ctx, org, "acme", repoName, 1, 4242, "main"); err != nil {
		t.Fatal(err)
	}
	repo, _ := st.FindRepository(ctx, org, "acme", repoName)
	prID, err := st.EnsurePullRequest(ctx, org, repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	addProof := func(title, status string) {
		id, err := st.CreateProof(ctx, store.Proof{OrgID: org, Title: title, Status: status, AuthorKind: "agent", AuthorID: "a", AuthorName: "Claude", CommitSHA: "0ld0000"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateEvidence(ctx, store.Evidence{OrgID: org, ProofID: id, Kind: "screenshot", DataSource: "synthetic", StorageKey: "k/" + id.String(), ContentType: "image/png"}); err != nil {
			t.Fatal(err)
		}
		if err := st.Link(ctx, id, repo.ID, &prID, ""); err != nil {
			t.Fatal(err)
		}
	}
	addProof("Search finds mugs", "passed")

	gh := &fakeGitHub{}
	srv := httptest.NewServer(gh)
	defer srv.Close()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	app, err := github.NewApp(1, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), "s")
	if err != nil {
		t.Fatal(err)
	}
	app.APIURL = srv.URL
	blobs, _ := blob.NewLocal(t.TempDir())
	w := worker.New(worker.Options{Store: st, Blob: blobs, GitHub: app, PublicURL: "https://prova.example.com"})
	payload, _ := json.Marshal(map[string]string{"pull_request_id": prID.String()})

	if err := w.Handle(ctx, store.Job{Kind: store.JobSyncPR, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	pr, _, _, _ := st.GetPullRequestByID(ctx, prID)
	if pr.Title != "Add search" || pr.HeadSHA != "abc1234def" {
		t.Fatalf("synced PR: %+v", pr)
	}
	if err := w.Handle(ctx, store.Job{Kind: store.JobPRComment, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if gh.count("POST /repos/acme/"+repoName+"/issues/7/comments") != 1 {
		t.Fatalf("requests: %v", gh.requests)
	}
	for _, want := range []string{github.Marker, "Search finds mugs", "https://prova.example.com/proofs/", "ran on 0ld0000, head is abc1234"} {
		if !strings.Contains(gh.body, want) {
			t.Fatalf("comment lacks %q:\n%s", want, gh.body)
		}
	}
	if strings.Contains(gh.body, "/blobs/") || strings.Contains(gh.body, "k/") {
		t.Fatalf("comment embeds evidence:\n%s", gh.body)
	}
	if err := w.Handle(ctx, store.Job{Kind: store.JobPRComment, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if gh.count("PATCH") != 0 || gh.count("POST /repos/") != 1 {
		t.Fatalf("unchanged comment was sent again: %v", gh.requests)
	}
	addProof("Empty search shows hint", "failed")
	if err := w.Handle(ctx, store.Job{Kind: store.JobPRComment, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if gh.count("PATCH /repos/acme/"+repoName+"/issues/comments/99") != 1 || !strings.Contains(gh.body, "1 passed, 1 failed") {
		t.Fatalf("edit: %v\n%s", gh.requests, gh.body)
	}
}

// TestPRCommentHidesEmails: a comment posted when agents were named with their sponsor's
// e-mail address is posted again without it after migration 0018 (ADR 0039), also when it
// was deleted on GitHub.
func TestPRCommentHidesEmails(t *testing.T) {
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
	if _, err := pg.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'W', $2)`, org, "w"+strings.ReplaceAll(org.String()[:13], "-", "")); err != nil {
		t.Fatal(err)
	}
	email := "ana" + org.String()[:8] + "@example.com"
	if _, err := pg.Exec(ctx, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'test', $2, $3, 'Ana Lima')`, uuid.New(), email, email); err != nil {
		t.Fatal(err)
	}
	repoName := "shop" + org.String()[:6]
	if err := st.SetRepositoryInstallation(ctx, org, "acme", repoName, 1, 4242, "main"); err != nil {
		t.Fatal(err)
	}
	repo, _ := st.FindRepository(ctx, org, "acme", repoName)
	prID, err := st.EnsurePullRequest(ctx, org, repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	// Written before the change: the agent's name carries its sponsor's address.
	id, err := st.CreateProof(ctx, store.Proof{OrgID: org, Title: "Search finds mugs", Status: "passed", AuthorKind: "agent", AuthorID: "a", AuthorName: "Claude (for " + email + ")"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Link(ctx, id, repo.ID, &prID, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePRComment(ctx, prID, 99, "old"); err != nil {
		t.Fatal(err)
	}

	sql, err := os.ReadFile("../migrations/postgres/0018_hide_sponsor_emails.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pg.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, string(sql))
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	var payload []byte
	if err := pg.QueryRow(ctx, `SELECT payload FROM jobs WHERE kind = 'pr_comment' AND key = $1`, prID.String()).Scan(&payload); err != nil {
		t.Fatalf("no comment refresh scheduled: %v", err)
	}

	gh := &fakeGitHub{deleted: true}
	srv := httptest.NewServer(gh)
	defer srv.Close()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	app, err := github.NewApp(1, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), "s")
	if err != nil {
		t.Fatal(err)
	}
	app.APIURL = srv.URL
	blobs, _ := blob.NewLocal(t.TempDir())
	w := worker.New(worker.Options{Store: st, Blob: blobs, GitHub: app, PublicURL: "https://prova.example.com"})
	if err := w.Handle(ctx, store.Job{Kind: store.JobPRComment, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if gh.count("POST /repos/acme/"+repoName+"/issues/7/comments") != 1 {
		t.Fatalf("deleted comment was not posted again: %v", gh.requests)
	}
	if strings.Contains(gh.body, "@") || !strings.Contains(gh.body, "<sub>Claude (for Ana Lima)</sub>") {
		t.Fatalf("comment:\n%s", gh.body)
	}
	t.Logf("comment posted on GitHub:\n%s", gh.body)
}

// TestPRCheck: a pull request that changes UI paths without a proof gets a neutral check
// and Prova's comment; .prova.yml can make the check fail or turn it off; linking a proof
// turns the check green and the comment into the proofs summary (still one comment).
func TestPRCheck(t *testing.T) {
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
	if _, err := pg.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'C', $2)`, org, "c"+strings.ReplaceAll(org.String()[:13], "-", "")); err != nil {
		t.Fatal(err)
	}
	repoName := "shop" + org.String()[:6]
	if err := st.SetRepositoryInstallation(ctx, org, "acme", repoName, 2, 4343, "main"); err != nil {
		t.Fatal(err)
	}

	gh := &fakeGitHub{files: []string{"web/src/pages/Search.tsx", "web/src/styles.css", "pkg/api/search.go"}}
	srv := httptest.NewServer(gh)
	defer srv.Close()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	app, err := github.NewApp(1, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), "s")
	if err != nil {
		t.Fatal(err)
	}
	app.APIURL = srv.URL
	blobs, _ := blob.NewLocal(t.TempDir())
	w := worker.New(worker.Options{Store: st, Blob: blobs, GitHub: app, PublicURL: "https://prova.example.com"})
	run := func() map[string]any {
		t.Helper()
		gh.checks = nil
		payload, _ := json.Marshal(worker.CheckPayload{OrgID: org, InstallationID: 4343, Repository: "acme/" + repoName, Number: 7, HeadSHA: "abc1234def"})
		if err := w.Handle(ctx, store.Job{Kind: store.JobPRCheck, Payload: payload}); err != nil {
			t.Fatal(err)
		}
		if len(gh.checks) == 0 {
			return nil
		}
		return gh.checks[len(gh.checks)-1]
	}

	// UI changed, no proof: neutral check, one comment naming the UI files only.
	c := run()
	if c["conclusion"] != "neutral" || c["name"] != worker.CheckName || c["head_sha"] != "abc1234def" {
		t.Fatalf("check: %v", c)
	}
	if len(gh.comments) != 1 || !strings.Contains(gh.body, "web/src/pages/Search.tsx") || strings.Contains(gh.body, "search.go") || !strings.HasPrefix(gh.body, github.Marker) {
		t.Fatalf("comments %d:\n%s", len(gh.comments), gh.body)
	}
	run()
	if len(gh.comments) != 1 {
		t.Fatalf("second run added a comment: %v", gh.requests)
	}

	// .prova.yml: block fails the check; other UI paths; off skips it.
	gh.config = "proof_check: block\n"
	if c := run(); c["conclusion"] != "failure" {
		t.Fatalf("block: %v", c)
	}
	gh.config = "ui_paths:\n  - \"docs/**\"\n"
	if c := run(); c["conclusion"] != "success" {
		t.Fatalf("custom ui_paths: %v", c)
	}
	gh.config = "proof_check: off\n"
	if c := run(); c != nil {
		t.Fatalf("off: %v", c)
	}
	gh.config = ""

	// A linked proof: the check passes, and the proofs summary replaces the reminder in the
	// same comment.
	repo, _ := st.FindRepository(ctx, org, "acme", repoName)
	prID, err := st.EnsurePullRequest(ctx, org, repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateProof(ctx, store.Proof{OrgID: org, Title: "Search shows results", Status: "passed", AuthorKind: "agent", AuthorID: "a", AuthorName: "Claude", CommitSHA: "abc1234def"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Link(ctx, id, repo.ID, &prID, ""); err != nil {
		t.Fatal(err)
	}
	if c := run(); c["conclusion"] != "success" {
		t.Fatalf("with proof: %v", c)
	}
	payload, _ := json.Marshal(map[string]string{"pull_request_id": prID.String()})
	if err := w.Handle(ctx, store.Job{Kind: store.JobPRComment, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if len(gh.comments) != 1 || gh.count("PATCH /repos/acme/"+repoName+"/issues/comments/99") == 0 || !strings.Contains(gh.body, "Search shows results") {
		t.Fatalf("summary did not replace the reminder: %v\n%s", gh.requests, gh.body)
	}
}
