package api_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// pagedGitHub answers installation inst's GET /installation/repositories with repos, 100 per
// page like GitHub.
type pagedGitHub struct {
	mu    sync.Mutex
	repos []map[string]any
}

func (g *pagedGitHub) set(repos []map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repos = repos
}

func (g *pagedGitHub) serve(t *testing.T, inst int64) *httptest.Server {
	t.Helper()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/"+strconv.FormatInt(inst, 10)+"/access_tokens":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "inst-tok", "expires_at": time.Now().Add(time.Hour)})
		case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories" && r.Header.Get("Authorization") == "Bearer inst-tok":
			per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if per <= 0 || per > 100 {
				per = 30
			}
			if page <= 0 {
				page = 1
			}
			g.mu.Lock()
			from, to := min((page-1)*per, len(g.repos)), min(page*per, len(g.repos))
			out := map[string]any{"total_count": len(g.repos), "repository_selection": "all", "repositories": g.repos[from:to]}
			g.mu.Unlock()
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(gh.Close)
	return gh
}

func ghRepos(owner string, from, to int) []map[string]any {
	var out []map[string]any
	for i := from; i < to; i++ {
		out = append(out, map[string]any{"id": 700000 + i, "full_name": fmt.Sprintf("%s/repo-%03d", owner, i), "default_branch": "main"})
	}
	return out
}

// TestWebhookRecordsAllInstallationRepositories: an installation on "All repositories" whose
// webhook names only a few repositories (as GitHub's do) still gets every repository GitHub
// lists for it, across pages; repositories it stops reaching are released, and a pull request
// in a repository no installation event named records it.
func TestWebhookRecordsAllInstallationRepositories(t *testing.T) {
	inst := time.Now().UnixNano()%1e9 + 1
	owner := "acme" + uuid.NewString()[:8]
	fake := &pagedGitHub{}
	fake.set(ghRepos(owner, 0, 164))
	gh := fake.serve(t, inst)
	app := newTestApp(t, gh.URL)
	app.ClientID, app.ClientSecret = "", "" // a self-hosted App: the webhook links installations
	e := setup(t, func(o *api.Options) { o.GitHub = app })
	ctx := context.Background()

	send := func(event string, payload map[string]any) {
		t.Helper()
		payload["installation"] = map[string]any{"id": inst, "account": map[string]string{"login": owner}}
		body, _ := json.Marshal(payload)
		m := hmac.New(sha256.New, []byte("hook-secret"))
		m.Write(body)
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/github/webhook", bytes.NewReader(body))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
		res, err := e.http("a.test", "").Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("%s webhook = %d", event, res.StatusCode)
		}
	}
	count := func() int {
		t.Helper()
		list, err := e.st.ListInstallations(ctx, e.orgA) // what Settings > GitHub shows
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range list {
			if in.ID == inst {
				return in.RepositoryCount
			}
		}
		t.Fatalf("installation %d not listed: %+v", inst, list)
		return 0
	}

	// The installation webhook names 2 of the 164 repositories.
	send("installation", map[string]any{"action": "created", "repository_selection": "all", "repositories": ghRepos(owner, 0, 2)})
	if n := count(); n != 164 {
		t.Fatalf("repositories after install = %d, want 164", n)
	}

	// Switching selection: repositories_added names none; two repositories went away.
	fake.set(ghRepos(owner, 2, 164))
	send("installation_repositories", map[string]any{"action": "removed", "repository_selection": "selected",
		"repositories_added": []any{}, "repositories_removed": ghRepos(owner, 0, 2)})
	if n := count(); n != 162 {
		t.Fatalf("repositories after removal = %d, want 162", n)
	}
	if r, err := e.st.FindRepository(ctx, e.orgA, owner, "repo-000"); err != nil || r.InstallationID != 0 {
		t.Fatalf("removed repository = %+v, %v; want no installation", r, err)
	}

	// A repository created later, seen first through a pull request.
	send("pull_request", map[string]any{"action": "closed", "number": 1,
		"repository":   map[string]any{"id": 799999, "full_name": owner + "/brand-new", "default_branch": "main"},
		"pull_request": map[string]any{"number": 1, "state": "closed", "head": map[string]string{"sha": strings.Repeat("a", 40)}}})
	if n := count(); n != 163 {
		t.Fatalf("repositories after pull request = %d, want 163", n)
	}

	// Settings > GitHub shows where GitHub calls this server and that its events get through
	// (ADR 0048). The row is shared by the database's tests and written at most once a minute.
	gha, err := provav1connect.NewRepositoryServiceClient(e.asPerson("a.test", e.join(t, e.orgA, store.RoleMember)), e.srv.URL+"/api").
		GetGitHubApp(ctx, connect.NewRequest(&provav1.GetGitHubAppRequest{}))
	if err != nil || gha.Msg.GetWebhookUrl() != "http://a.test/github/webhook" || gha.Msg.GetLastWebhookTime() == nil ||
		time.Since(gha.Msg.GetLastWebhookTime().AsTime()) > 2*time.Minute {
		t.Fatalf("github app = %v, %v", gha, err)
	}
}

// TestWebhookWithBadSignatureIsNotRecorded: only a delivery signed with the App's secret
// counts as GitHub getting through.
func TestWebhookWithBadSignatureIsNotRecorded(t *testing.T) {
	e := setup(t, func(o *api.Options) { o.GitHub = newTestApp(t, "http://127.0.0.1:1") })
	ctx := context.Background()
	if _, err := e.st.PG.Exec(ctx, `DELETE FROM github_webhook_status`); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/github/webhook", strings.NewReader(`{"zen":"hi"}`))
	req.Header.Set("X-GitHub-Event", "ping")
	req.Header.Set("X-Hub-Signature-256", "sha256="+strings.Repeat("0", 64))
	res, err := e.http("a.test", "").Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad signature = %d", res.StatusCode)
	}
	if last, err := e.st.LastGitHubWebhook(ctx); err != nil || !last.IsZero() {
		t.Fatalf("last webhook = %v, %v; want none", last, err)
	}
}

// TestLateWebhookDoesNotOverwritePullRequest: an event delivered again long after it
// happened (ADR 0060) has the pull request read from GitHub instead of taking its old state.
func TestLateWebhookDoesNotOverwritePullRequest(t *testing.T) {
	inst := time.Now().UnixNano()%1e9 + 1
	owner := "acme" + uuid.NewString()[:8]
	e := setup(t, func(o *api.Options) { o.GitHub = newTestApp(t, "http://127.0.0.1:1") })
	ctx := context.Background()
	if err := e.st.SaveInstallation(ctx, e.orgA, inst, owner); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetRepositoryInstallation(ctx, e.orgA, owner, "shop", 700001, inst, "main"); err != nil {
		t.Fatal(err)
	}
	repo, err := e.st.FindRepository(ctx, e.orgA, owner, "shop")
	if err != nil {
		t.Fatal(err)
	}
	prID, err := e.st.EnsurePullRequest(ctx, e.orgA, repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	send := func(action, state, sha string, merged bool, at time.Time) {
		t.Helper()
		pr := map[string]any{"number": 7, "title": "Shop", "state": state, "updated_at": at.UTC().Format(time.RFC3339), "head": map[string]string{"sha": sha}}
		if merged {
			pr["merged_at"] = at.UTC().Format(time.RFC3339)
		}
		body, _ := json.Marshal(map[string]any{"action": action, "installation": map[string]any{"id": inst},
			"repository": map[string]any{"id": 700001, "full_name": owner + "/shop", "default_branch": "main"}, "pull_request": pr})
		m := hmac.New(sha256.New, []byte("hook-secret"))
		m.Write(body)
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/github/webhook", bytes.NewReader(body))
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
		res, err := e.http("a.test", "").Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("webhook = %d", res.StatusCode)
		}
	}
	jobs := func(kind, key string) (n int, payload string) {
		t.Helper()
		if err := e.st.PG.QueryRow(ctx, `SELECT count(*), COALESCE(max(payload::text), '') FROM jobs WHERE kind = $1 AND key = $2`, kind, key).Scan(&n, &payload); err != nil {
			t.Fatal(err)
		}
		return n, payload
	}
	state := func() string {
		t.Helper()
		pr, err := e.st.GetPullRequest(ctx, e.orgA, owner, "shop", 7)
		if err != nil {
			t.Fatal(err)
		}
		return pr.State + " " + pr.HeadSHA
	}

	send("closed", "closed", "new", true, time.Now())
	if got := state(); got != "merged new" {
		t.Fatalf("after merge: %s", got)
	}
	if n, _ := jobs(store.JobSyncPR, prID.String()); n != 0 {
		t.Fatal("a current event asked GitHub for the pull request")
	}

	// The push from before the merge arrives now.
	send("synchronize", "open", "old", false, time.Now().Add(-time.Hour))
	if got := state(); got != "merged new" {
		t.Fatalf("after the late push: %s, want it unchanged", got)
	}
	if n, _ := jobs(store.JobSyncPR, prID.String()); n != 1 {
		t.Fatalf("%d syncs queued, want 1", n)
	}
	n, payload := jobs(store.JobPRCheck, owner+"/shop#7")
	if n != 1 || strings.Contains(payload, `"old"`) {
		t.Fatalf("proof check = %d %s; want one that looks up the head", n, payload)
	}
}
