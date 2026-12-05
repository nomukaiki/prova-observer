package worker_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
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
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/access_tokens"):
		_, _ = w.Write([]byte(`{"token":"ghs_test","expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`))
	case strings.Contains(r.URL.Path, "/pulls/"):
		_, _ = w.Write([]byte(`{"number":7,"title":"Add search","state":"open","html_url":"https://github.com/acme/shop/pull/7","user":{"login":"dev"},"head":{"ref":"feat/search","sha":"abc1234def"},"base":{"ref":"main"}}`))
	case strings.Contains(r.URL.Path, "/comments"):
		var in struct{ Body string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.body = in.Body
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
	if n := len(gh.requests); gh.count("PATCH") != 0 || n != 3 {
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
