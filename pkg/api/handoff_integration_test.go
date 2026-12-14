package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// handoffGitHub records the comments posted on pull requests.
type handoffGitHub struct {
	mu       sync.Mutex
	comments []string // "owner/name#n: body"
}

func (f *handoffGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/access_tokens"):
		_, _ = w.Write([]byte(`{"token":"ghs_test","expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments"):
		var in struct{ Body string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		// /repos/{owner}/{name}/issues/{n}/comments
		parts := strings.Split(r.URL.Path, "/")
		f.comments = append(f.comments, parts[2]+"/"+parts[3]+"#"+parts[5]+": "+in.Body)
		_, _ = w.Write([]byte(`{"id":99,"html_url":"https://github.com/` + parts[2] + "/" + parts[3] + "/pull/" + parts[5] + `#issuecomment-99"}`))
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}
}

func (f *handoffGitHub) posted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.comments...)
}

// TestPostHandoff: a person who sent a proof back posts the hand-off on its open pull
// requests in a repository with the GitHub App; agents cannot, other teams get not_found.
// With the app's pr_handoff automation the worker posts it on its own, once per review,
// approvals included.
func TestPostHandoff(t *testing.T) {
	gh := &handoffGitHub{}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	app := newTestApp(t, srv.URL)
	e := setup(t, func(o *api.Options) { o.GitHub = app })
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleOwner)
	name := "handoff" + e.suffix
	repo := "acme/" + name
	agent, people := e.proofs("a.test", alice.agent), e.personProofs("a.test", alice)
	create, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Calls are new until opened", App: "ios" + e.suffix, Steps: []*provav1.ProofStep{{Action: "Open a call"}},
		Links: []*provav1.PullRequestRef{{Repository: repo, Number: 7}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	id := create.Msg.GetProof().GetId()
	get := func() *provav1.Proof {
		t.Helper()
		got, err := people.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		return got.Msg.GetProof()
	}
	review := func(v provav1.ReviewVerdict) {
		t.Helper()
		if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, Verdict: v, Note: "The badge is too small"})); err != nil {
			t.Fatal(err)
		}
	}
	post := func(c interface {
		PostHandoff(context.Context, *connect.Request[provav1.PostHandoffRequest]) (*connect.Response[provav1.PostHandoffResponse], error)
	}) (*provav1.Proof, error) {
		res, err := c.PostHandoff(ctx, connect.NewRequest(&provav1.PostHandoffRequest{Id: id}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetProof(), nil
	}

	// Not reviewed: no hand-off.
	if get().GetHandoff() != nil {
		t.Fatal("hand-off on a proof that was not sent back")
	}
	if _, err := post(people); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("posting before review: %v", err)
	}

	// Sent back, but the repository has no GitHub App yet.
	review(provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED)
	if h := get().GetHandoff(); h == nil || h.GetAvailable() || len(h.GetPosted()) != 0 {
		t.Fatalf("hand-off without the App: %v", h)
	}
	if _, err := post(people); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("posting without the App: %v", err)
	}
	if err := e.st.SetRepositoryInstallation(ctx, e.orgA, "acme", name, time.Now().UnixNano()%1e9, time.Now().UnixNano()%1e12, "main"); err != nil {
		t.Fatal(err)
	}
	if h := get().GetHandoff(); !h.GetAvailable() || h.GetAutomatic() || !strings.Contains(h.GetComment(), "proof `"+id+"`") {
		t.Fatalf("hand-off with the App: %v", h)
	}

	// The worker does nothing while the app does not ask for it.
	blobs, _ := blob.NewLocal(t.TempDir())
	w := worker.New(worker.Options{Store: e.st, Blob: blobs, GitHub: app, PublicURL: "https://prova.example.com"})
	job, _ := json.Marshal(worker.HandoffPayload{OrgID: e.orgA, ProofID: mustUUID(t, id)})
	runJob := func() {
		t.Helper()
		if err := w.Handle(ctx, store.Job{Kind: store.JobPRHandoff, Payload: job}); err != nil {
			t.Fatal(err)
		}
	}
	runJob()
	if n := len(gh.posted()); n != 0 {
		t.Fatalf("posted on its own while off: %v", gh.posted())
	}

	// Agents never post; other teams do not see the proof.
	if _, err := post(agent); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent posting: %v", err)
	}
	bob := e.join(t, e.orgB, store.RoleOwner)
	if _, err := post(e.personProofs("b.test", bob)); code(err) != connect.CodeNotFound {
		t.Fatalf("other team posting: %v", err)
	}

	// A person posts it: one comment with the prompt, never the note.
	p, err := post(people)
	if err != nil {
		t.Fatal(err)
	}
	c := gh.posted()
	if len(c) != 1 || !strings.HasPrefix(c[0], repo+"#7: "+github.HandoffMarker) {
		t.Fatalf("comments: %v", c)
	}
	for _, want := range []string{"requested changes", "http://a.test/proofs/" + id, "`get_proof` for proof `" + id + "`"} {
		if !strings.Contains(c[0], want) {
			t.Errorf("comment lacks %q:\n%s", want, c[0])
		}
	}
	if strings.Contains(c[0], "The badge is too small") {
		t.Error("the review note must stay in Prova")
	}
	h := p.GetHandoff()
	if len(h.GetPosted()) != 1 || h.GetPosted()[0].GetPullRequestNumber() != 7 || h.GetPosted()[0].GetRepository() != repo ||
		!strings.Contains(h.GetPosted()[0].GetCommentUrl(), "issuecomment-99") || h.GetPosted()[0].GetPoster().GetId() != alice.id.String() {
		t.Fatalf("posted: %v", h)
	}

	// The app posts it on its own: after the next send-back, once.
	apps := e.personApps("a.test", alice)
	list, err := apps.ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list.Msg.GetApplications() {
		if a.GetName() == "ios"+e.suffix {
			au := a.GetAutomation()
			au.PrHandoff = true
			if _, err := apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: a.GetId(), Automation: au})); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !get().GetHandoff().GetAutomatic() {
		t.Fatal("automatic not reported")
	}
	runJob() // this review already has its comment
	if n := len(gh.posted()); n != 1 {
		t.Fatalf("posted twice for one review: %v", gh.posted())
	}
	review(provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED)
	runJob() // undone while the job waited
	review(provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED)
	runJob()
	runJob()
	c = gh.posted()
	if len(c) != 2 || !strings.Contains(c[1], "proof rejected") {
		t.Fatalf("automatic comments: %v", c)
	}
	if h := get().GetHandoff(); len(h.GetPosted()) != 1 || h.GetPosted()[0].GetPoster() != nil {
		t.Fatalf("automatic hand-off: %v", h)
	}

	// An approval is posted too: it says there is nothing to change.
	review(provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
	if h := get().GetHandoff(); !h.GetAvailable() || !strings.Contains(h.GetComment(), "proof approved") {
		t.Fatalf("hand-off of an approval: %v", h)
	}
	runJob()
	c = gh.posted()
	if len(c) != 3 || !strings.Contains(c[2], "proof approved") || !strings.Contains(c[2], "nothing to change") || strings.Contains(c[2], "The badge is too small") {
		t.Fatalf("approval comment: %v", c)
	}

	// Merged pull requests have nothing to post.
	pr, err := e.st.GetPullRequest(ctx, e.orgA, "acme", name, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdatePullRequestMeta(ctx, pr.ID, store.PullRequestMeta{State: "merged"}); err != nil {
		t.Fatal(err)
	}
	if h := get().GetHandoff(); h.GetAvailable() {
		t.Fatalf("merged pull request: %v", h)
	}
	if _, err := post(people); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("posting on a merged pull request: %v", err)
	}
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
