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
	cur, exists := f.vars[repo]
	switch {
	case r.Method == http.MethodGet && rest == "/PR_WORKFLOW" && exists:
		f.writes-- // reads are not writes
		_ = json.NewEncoder(w).Encode(map[string]string{"name": "PR_WORKFLOW", "value": cur})
	case r.Method == http.MethodGet:
		f.writes--
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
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
// agents read; when the app allows it, Prova writes it to PR_WORKFLOW through the GitHub
// App, never over a value someone else set unless asked; missing App coverage and a missing
// Variables permission are recorded per repository (ADR 0038).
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
	web, apiRepo, legacy := "acme/web"+e.suffix, "acme/api"+e.suffix, "acme/legacy"+e.suffix
	for i, name := range []string{"web" + e.suffix, "legacy" + e.suffix} {
		if err := e.st.SetRepositoryInstallation(ctx, e.orgA, "acme", name, int64(i+1), inst, "main"); err != nil {
			t.Fatal(err)
		}
	}
	fake.vars[legacy] = "draft-automerge" // set by hand before Prova

	created, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Shop" + e.suffix, Repositories: []string{web, apiRepo}}))
	if err != nil {
		t.Fatal(err)
	}
	app := created.Msg.GetApplication()
	if app.GetPrWorkflow() != "ready" || app.GetSetPrWorkflowVariable() {
		t.Fatalf("new app: workflow %q, set variable %v", app.GetPrWorkflow(), app.GetSetPrWorkflowVariable())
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
	type opts struct {
		setVariable *bool
		replace     []string
		own         []*provav1.RepositoryWorkflow
	}
	set := func(mode string, o opts) map[string]*provav1.Repository {
		t.Helper()
		res, err := apps.SetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.SetPullRequestWorkflowRequest{ApplicationId: app.GetId(), Mode: mode,
			Repositories: o.own, SetVariable: o.setVariable, ReplaceVariable: o.replace}))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*provav1.Repository{}
		for _, r := range res.Msg.GetApplication().GetRepositories() {
			out[r.GetFullName()] = r
		}
		return out
	}
	on, off := true, false

	// Without the app's permission to write, Prova changes nothing on GitHub; agents still
	// get the mode.
	got := set("draft", opts{})
	if v, n := fake.get(web); v != "" || n != 0 || got[web].GetPrWorkflowError() != "" {
		t.Fatalf("written while off: %q, %d writes, %v", v, n, got[web])
	}
	if w := workflow(repos, web); w.GetMode() != "draft" || w.GetSource() != "application" {
		t.Fatalf("workflow after: %v", w)
	}

	got = set("draft", opts{setVariable: &on})
	if v, _ := fake.get(web); v != "draft" || got[web].GetPrWorkflowVariable() != "draft" || got[web].GetPrWorkflowError() != "" {
		t.Fatalf("web after draft: variable %q, repo %v", v, got[web])
	}
	if got[apiRepo].GetPrWorkflowError() != "no_app" || got[apiRepo].GetPrWorkflow() != "draft" {
		t.Fatalf("repository without the App: %v", got[apiRepo])
	}

	// A repository's own mode wins over the app's; Prova replaces the value it wrote.
	got = set("draft", opts{own: []*provav1.RepositoryWorkflow{{Repository: web, Mode: "draft-automerge"}}})
	if v, _ := fake.get(web); v != "draft-automerge" || got[web].GetPrWorkflowOverride() != "draft-automerge" {
		t.Fatalf("override: variable %q, repo %v", v, got[web])
	}
	if w := workflow(repos, web); w.GetMode() != "draft-automerge" || w.GetSource() != "repository" {
		t.Fatalf("workflow with override: %v", w)
	}

	// A PR_WORKFLOW someone else set stays until a person asks to replace it.
	if _, err := apps.SetRepositoryApplication(ctx, connect.NewRequest(&provav1.SetRepositoryApplicationRequest{Repository: legacy, ApplicationId: app.GetId()})); err != nil {
		t.Fatal(err)
	}
	got = set("draft", opts{})
	if v, _ := fake.get(legacy); v != "draft-automerge" || got[legacy].GetPrWorkflowError() != "kept" || got[legacy].GetPrWorkflowFound() != "draft-automerge" {
		t.Fatalf("someone else's value: variable %q, repo %v", v, got[legacy])
	}
	// Someone changes the value Prova wrote: it is theirs now.
	fake.mu.Lock()
	fake.vars[web] = "ready"
	fake.mu.Unlock()
	got = set("draft", opts{})
	if v, _ := fake.get(web); v != "ready" || got[web].GetPrWorkflowError() != "kept" {
		t.Fatalf("changed on GitHub: variable %q, repo %v", v, got[web])
	}
	got = set("draft", opts{replace: []string{legacy}})
	if v, _ := fake.get(legacy); v != "draft" || got[legacy].GetPrWorkflowError() != "" || got[legacy].GetPrWorkflowVariable() != "draft" {
		t.Fatalf("replaced: variable %q, repo %v", v, got[legacy])
	}

	// Without the Variables permission the write fails and says so; the setting stands.
	fake.mu.Lock()
	fake.forbidden = true
	fake.mu.Unlock()
	got = set("ready", opts{})
	if got[legacy].GetPrWorkflowError() != "no_permission" || got[legacy].GetPrWorkflowVariable() != "draft" || got[legacy].GetPrWorkflow() != "ready" {
		t.Fatalf("no permission: %v", got[legacy])
	}
	fake.mu.Lock()
	fake.forbidden = false
	fake.mu.Unlock()

	// A repository that leaves the app is left as it is; one that joins gets the app's mode.
	set("draft", opts{})
	if _, err := apps.SetRepositoryApplication(ctx, connect.NewRequest(&provav1.SetRepositoryApplicationRequest{Repository: legacy})); err != nil {
		t.Fatal(err)
	}
	if v, _ := fake.get(legacy); v != "draft" {
		t.Fatalf("after leaving the app PR_WORKFLOW = %q", v)
	}
	if w := workflow(repos, legacy); w.GetMode() != "ready" || w.GetSource() != "default" {
		t.Fatalf("workflow after leaving: %v", w)
	}
	set("draft-automerge", opts{})
	if _, err := apps.SetRepositoryApplication(ctx, connect.NewRequest(&provav1.SetRepositoryApplicationRequest{Repository: legacy, ApplicationId: app.GetId()})); err != nil {
		t.Fatal(err)
	}
	if v, _ := fake.get(legacy); v != "draft-automerge" {
		t.Fatalf("after joining PR_WORKFLOW = %q", v)
	}

	// Turned off, Prova writes nothing more.
	_, before := fake.get(legacy)
	set("ready", opts{setVariable: &off})
	if v, n := fake.get(legacy); v != "draft-automerge" || n != before {
		t.Fatalf("written after turning off: %q (%d writes, was %d)", v, n, before)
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
