package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// fakeVariables is GitHub's Actions variables API for one installation's repositories;
// with forbidden set it answers like an App without the Variables permission.
type fakeVariables struct {
	mu        sync.Mutex
	inst      string
	vars      map[string]string // repository -> PR_WORKFLOW
	writes    int
	forbidden bool
}

func (f *fakeVariables) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPost && r.URL.Path == "/app/installations/"+f.inst+"/access_tokens" {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "inst-tok", "expires_at": time.Now().Add(time.Hour)})
		return
	}
	repo, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/repos/"), "/actions/variables")
	if !strings.HasPrefix(r.URL.Path, "/repos/") || r.Header.Get("Authorization") != "Bearer inst-tok" {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	f.writes++
	if f.forbidden {
		http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
		return
	}
	var body struct{ Name, Value string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	_, exists := f.vars[repo]
	switch {
	case r.Method == http.MethodPatch && rest == "/PR_WORKFLOW" && exists:
		f.vars[repo] = body.Value
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && rest == "" && body.Name == "PR_WORKFLOW" && !exists:
		f.vars[repo] = body.Value
		w.WriteHeader(http.StatusCreated)
	default:
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}
}

func (f *fakeVariables) get(repo string) (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.vars[repo], f.writes
}

// TestPullRequestWorkflow: an app's PR workflow, overridable per repository, is what
// agents read and what Prova writes to PR_WORKFLOW through the GitHub App; missing App
// coverage and a missing Variables permission are recorded per repository (ADR 0038).
func TestPullRequestWorkflow(t *testing.T) {
	inst := time.Now().UnixNano() % 1e12
	fake := &fakeVariables{inst: strconv.FormatInt(inst, 10), vars: map[string]string{}}
	gh := httptest.NewServer(fake)
	t.Cleanup(gh.Close)
	e := setup(t, func(o *api.Options) { o.GitHub = newTestApp(t, gh.URL) })
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	apps := e.personApps("a.test", alice)
	repos := provav1connect.NewRepositoryServiceClient(e.http("a.test", alice.agent), e.srv.URL+"/api")
	web, apiRepo := "acme/web"+e.suffix, "acme/api"+e.suffix
	if err := e.st.SetRepositoryInstallation(ctx, e.orgA, "acme", "web"+e.suffix, 1, inst, "main"); err != nil {
		t.Fatal(err)
	}

	created, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Shop" + e.suffix, Repositories: []string{web, apiRepo}}))
	if err != nil {
		t.Fatal(err)
	}
	app := created.Msg.GetApplication()
	if app.GetPrWorkflow() != "ready" {
		t.Fatalf("new app workflow %q", app.GetPrWorkflow())
	}
	// Nobody chose a workflow: nothing is written.
	if _, n := fake.get(web); n != 0 {
		t.Fatalf("%d writes before any workflow was chosen", n)
	}
	workflow := func(c provav1connect.RepositoryServiceClient, repo string) *provav1.GetPullRequestWorkflowResponse {
		t.Helper()
		res, err := c.GetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.GetPullRequestWorkflowRequest{Repository: repo}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if w := workflow(repos, web); w.GetMode() != "ready" || w.GetSource() != "application" || w.GetApplication() != "Shop"+e.suffix {
		t.Fatalf("workflow before: %v", w)
	}

	set := func(mode string, own ...*provav1.RepositoryWorkflow) map[string]*provav1.Repository {
		t.Helper()
		res, err := apps.SetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.SetPullRequestWorkflowRequest{ApplicationId: app.GetId(), Mode: mode, Repositories: own}))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*provav1.Repository{}
		for _, r := range res.Msg.GetApplication().GetRepositories() {
			out[r.GetFullName()] = r
		}
		return out
	}
	got := set("draft")
	if v, _ := fake.get(web); v != "draft" || got[web].GetPrWorkflowVariable() != "draft" || got[web].GetPrWorkflowError() != "" {
		t.Fatalf("web after draft: variable %q, repo %v", v, got[web])
	}
	if got[apiRepo].GetPrWorkflowError() != "no_app" || got[apiRepo].GetPrWorkflow() != "draft" {
		t.Fatalf("repository without the App: %v", got[apiRepo])
	}
	if w := workflow(repos, web); w.GetMode() != "draft" || w.GetSource() != "application" {
		t.Fatalf("workflow after: %v", w)
	}

	// A repository's own mode wins over the app's.
	got = set("draft", &provav1.RepositoryWorkflow{Repository: web, Mode: "draft-automerge"})
	if v, _ := fake.get(web); v != "draft-automerge" || got[web].GetPrWorkflowOverride() != "draft-automerge" {
		t.Fatalf("override: variable %q, repo %v", v, got[web])
	}
	if w := workflow(repos, web); w.GetMode() != "draft-automerge" || w.GetSource() != "repository" {
		t.Fatalf("workflow with override: %v", w)
	}

	// Without the Variables permission the write fails and says so; the setting stands.
	fake.mu.Lock()
	fake.forbidden = true
	fake.mu.Unlock()
	got = set("ready", &provav1.RepositoryWorkflow{Repository: web, Mode: ""})
	if got[web].GetPrWorkflowError() != "no_permission" || got[web].GetPrWorkflowVariable() != "draft-automerge" || got[web].GetPrWorkflow() != "ready" {
		t.Fatalf("no permission: %v", got[web])
	}
	fake.mu.Lock()
	fake.forbidden = false
	fake.mu.Unlock()

	// A repository that leaves the app gets the default written again.
	set("draft")
	if _, err := apps.SetRepositoryApplication(ctx, connect.NewRequest(&provav1.SetRepositoryApplicationRequest{Repository: web})); err != nil {
		t.Fatal(err)
	}
	if v, _ := fake.get(web); v != "ready" {
		t.Fatalf("after leaving the app PR_WORKFLOW = %q", v)
	}
	if w := workflow(repos, web); w.GetMode() != "ready" || w.GetSource() != "default" {
		t.Fatalf("workflow after leaving: %v", w)
	}
	// ...and the app's mode when it joins back.
	if _, err := apps.SetRepositoryApplication(ctx, connect.NewRequest(&provav1.SetRepositoryApplicationRequest{Repository: web, ApplicationId: app.GetId()})); err != nil {
		t.Fatal(err)
	}
	if v, _ := fake.get(web); v != "draft" {
		t.Fatalf("after joining PR_WORKFLOW = %q", v)
	}

	// Validation; agents only read; other teams see nothing.
	if _, err := apps.SetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.SetPullRequestWorkflowRequest{ApplicationId: app.GetId(), Mode: "later"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad mode: %v", err)
	}
	if _, err := apps.SetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.SetPullRequestWorkflowRequest{ApplicationId: app.GetId(), Mode: "draft",
		Repositories: []*provav1.RepositoryWorkflow{{Repository: "acme/elsewhere" + e.suffix, Mode: "ready"}}})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("repository of no app: %v", err)
	}
	if _, err := e.agentApps("a.test", alice.agent).SetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.SetPullRequestWorkflowRequest{ApplicationId: app.GetId(), Mode: "ready"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent setting the workflow: %v", err)
	}
	if _, err := e.personApps("b.test", e.join(t, e.orgB, store.RoleOwner)).SetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.SetPullRequestWorkflowRequest{ApplicationId: app.GetId(), Mode: "ready"})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team: %v", err)
	}
	other := provav1connect.NewRepositoryServiceClient(e.http("b.test", e.agentB), e.srv.URL+"/api")
	if w := workflow(other, web); w.GetMode() != "ready" || w.GetSource() != "default" || w.GetApplication() != "" {
		t.Fatalf("other team reads: %v", w)
	}
}
