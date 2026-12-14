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

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// approveGitHub records the reviews submitted and dismissed on pull requests.
type approveGitHub struct {
	mu        sync.Mutex
	reviews   []string // "owner/name#n EVENT: body"
	dismissed []string // "owner/name#n/review"
}

func (f *approveGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(r.URL.Path, "/") // /repos/{owner}/{name}/pulls/{n}/reviews[/{id}/dismissals]
	switch {
	case strings.HasSuffix(r.URL.Path, "/access_tokens"):
		_, _ = w.Write([]byte(`{"token":"ghs_test","expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reviews"):
		var in struct{ Event, Body string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.reviews = append(f.reviews, parts[2]+"/"+parts[3]+"#"+parts[5]+" "+in.Event+": "+in.Body)
		_, _ = w.Write([]byte(`{"id":77,"html_url":"https://github.com/` + parts[2] + "/" + parts[3] + "/pull/" + parts[5] + `#pullrequestreview-77"}`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/dismissals"):
		f.dismissed = append(f.dismissed, parts[2]+"/"+parts[3]+"#"+parts[5]+"/"+parts[7])
		_, _ = w.Write([]byte(`{}`))
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}
}

func (f *approveGitHub) state() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reviews...), append([]string(nil), f.dismissed...)
}

// TestApprovePullRequests: a person who approved a proof approves its open pull requests on
// GitHub as the App, once per approval; agents cannot, other teams get not_found, proofs
// not approved cannot. Undoing the approval dismisses it. With the app's pr_approve
// automation the worker approves on its own, except pull requests that changed after the
// proof.
func TestApprovePullRequests(t *testing.T) {
	gh := &approveGitHub{}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	app := newTestApp(t, srv.URL)
	e := setup(t, func(o *api.Options) { o.GitHub = app })
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleOwner)
	name := "approve" + e.suffix
	repo := "acme/" + name
	agent, people := e.proofs("a.test", alice.agent), e.personProofs("a.test", alice)
	create, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Calls are new until opened", App: "ios" + e.suffix, Steps: []*provav1.ProofStep{{Action: "Open a call"}},
		Links: []*provav1.PullRequestRef{{Repository: repo, Number: 8}}, CommitSha: "abc1234",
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
		if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, Verdict: v, Note: "Looks right"})); err != nil {
			t.Fatal(err)
		}
	}
	approve := func(c interface {
		ApprovePullRequests(context.Context, *connect.Request[provav1.ApprovePullRequestsRequest]) (*connect.Response[provav1.ApprovePullRequestsResponse], error)
	}) (*provav1.Proof, error) {
		res, err := c.ApprovePullRequests(ctx, connect.NewRequest(&provav1.ApprovePullRequestsRequest{Id: id}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetProof(), nil
	}
	blobs, _ := blob.NewLocal(t.TempDir())
	w := worker.New(worker.Options{Store: e.st, Blob: blobs, GitHub: app, PublicURL: "https://prova.example.com"})
	job, _ := json.Marshal(worker.HandoffPayload{OrgID: e.orgA, ProofID: mustUUID(t, id)})
	runJob := func() {
		t.Helper()
		if err := w.Handle(ctx, store.Job{Kind: store.JobPRApprove, Payload: job}); err != nil {
			t.Fatal(err)
		}
	}

	// Not approved: nothing to approve.
	if get().GetPullRequestApproval() != nil {
		t.Fatal("approval on a proof that was not approved")
	}
	if _, err := approve(people); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approving before review: %v", err)
	}
	review(provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED)
	if get().GetPullRequestApproval() != nil {
		t.Fatal("approval on a proof sent back")
	}

	// Approved, but the repository has no GitHub App yet.
	review(provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
	if a := get().GetPullRequestApproval(); a == nil || a.GetAvailable() {
		t.Fatalf("approval without the App: %v", a)
	}
	if _, err := approve(people); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approving without the App: %v", err)
	}
	if err := e.st.SetRepositoryInstallation(ctx, e.orgA, "acme", name, time.Now().UnixNano()%1e9, time.Now().UnixNano()%1e12, "main"); err != nil {
		t.Fatal(err)
	}
	if a := get().GetPullRequestApproval(); !a.GetAvailable() || a.GetAutomatic() || a.GetOutdated() {
		t.Fatalf("approval with the App: %v", a)
	}
	runJob() // the app does not ask for it
	if r, _ := gh.state(); len(r) != 0 {
		t.Fatalf("approved on its own while off: %v", r)
	}

	// Agents never approve; other teams do not see the proof.
	if _, err := approve(agent); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent approving: %v", err)
	}
	bob := e.join(t, e.orgB, store.RoleOwner)
	if _, err := approve(e.personProofs("b.test", bob)); code(err) != connect.CodeNotFound {
		t.Fatalf("other team approving: %v", err)
	}

	// A person approves: one APPROVE review citing the proof, never the note; once.
	p, err := approve(people)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := gh.state()
	if len(r) != 1 || !strings.HasPrefix(r[0], repo+"#8 APPROVE: "+github.ApprovalMarker) {
		t.Fatalf("reviews: %v", r)
	}
	for _, want := range []string{"approved the proof", "http://a.test/proofs/" + id, "commit `abc1234`"} {
		if !strings.Contains(r[0], want) {
			t.Errorf("review lacks %q:\n%s", want, r[0])
		}
	}
	if strings.Contains(r[0], "Looks right") {
		t.Error("the review note must stay in Prova")
	}
	a := p.GetPullRequestApproval()
	if a.GetAvailable() || len(a.GetApproved()) != 1 || a.GetApproved()[0].GetPullRequestNumber() != 8 ||
		!strings.Contains(a.GetApproved()[0].GetReviewUrl(), "pullrequestreview-77") || a.GetApproved()[0].GetApprover().GetId() != alice.id.String() {
		t.Fatalf("approved: %v", a)
	}
	if _, err := approve(people); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approving twice: %v", err)
	}

	// Undo dismisses it on GitHub.
	review(provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED)
	runJob()
	if _, d := gh.state(); len(d) != 1 || d[0] != repo+"#8/77" {
		t.Fatalf("dismissed: %v", d)
	}
	runJob()
	if _, d := gh.state(); len(d) != 1 {
		t.Fatalf("dismissed twice: %v", d)
	}

	// The app approves on its own after the next approval, once.
	apps := e.personApps("a.test", alice)
	list, err := apps.ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list.Msg.GetApplications() {
		if x.GetName() == "ios"+e.suffix {
			au := x.GetAutomation()
			au.PrApprove = true
			if _, err := apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: x.GetId(), Automation: au})); err != nil {
				t.Fatal(err)
			}
		}
	}
	review(provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
	if !get().GetPullRequestApproval().GetAutomatic() {
		t.Fatal("automatic not reported")
	}
	runJob()
	runJob()
	if r, _ := gh.state(); len(r) != 2 {
		t.Fatalf("automatic reviews: %v", r)
	}
	if a := get().GetPullRequestApproval(); len(a.GetApproved()) != 1 || a.GetApproved()[0].GetApprover() != nil {
		t.Fatalf("automatic approval: %v", a)
	}

	// A pull request that changed after the proof is flagged and never approved on its own.
	pr, err := e.st.GetPullRequest(ctx, e.orgA, "acme", name, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdatePullRequestMeta(ctx, pr.ID, store.PullRequestMeta{State: "open", HeadSHA: "def5678"}); err != nil {
		t.Fatal(err)
	}
	review(provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED)
	review(provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
	runJob()
	if r, d := gh.state(); len(r) != 2 || len(d) != 2 {
		t.Fatalf("outdated pull request: reviews %v, dismissed %v", r, d)
	}
	if a := get().GetPullRequestApproval(); !a.GetAvailable() || !a.GetOutdated() {
		t.Fatalf("outdated not reported: %v", a)
	}
}
