package api_test

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestWithoutRepository: in an app without a repository an approval or a newer proof archives
// a proof, undoing it brings the proof back, and the app can gain a repository without its
// finished proofs coming back. Apps with repositories keep working as they did (ADR 0055).
func TestWithoutRepository(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	apps := e.personApps("a.test", alice)
	person := provav1connect.NewProofServiceClient(e.asPerson("a.test", alice), e.srv.URL+"/api")
	agent := e.proofs("a.test", alice.agent)
	repo := "acme/site" + e.suffix

	if _, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Both" + e.suffix, WithoutRepository: true, Repositories: []string{repo}})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("repositories and none: %v", err)
	}
	created, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Site" + e.suffix, WithoutRepository: true}))
	if err != nil {
		t.Fatal(err)
	}
	site := created.Msg.GetApplication()
	if !site.GetWithoutRepository() {
		t.Fatalf("created: %v", site)
	}

	prove := func(app, title, supersedes string, links ...*provav1.PullRequestRef) *provav1.Proof {
		t.Helper()
		res, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: title, App: app, Version: " v1 ", Supersedes: supersedes, Links: links}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetProof()
	}
	review := func(id string, v provav1.ReviewVerdict) {
		t.Helper()
		if _, err := person.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, Verdict: v})); err != nil {
			t.Fatal(err)
		}
	}
	folder := func(id string, want provav1.ProofFolder) {
		t.Helper()
		res, err := person.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Msg.GetProof().GetFolder(); got != want {
			t.Errorf("%s is in %s, want %s", res.Msg.GetProof().GetTitle(), got, want)
		}
	}
	const (
		inbox, merged, closed = provav1.ProofFolder_PROOF_FOLDER_INBOX, provav1.ProofFolder_PROOF_FOLDER_MERGED, provav1.ProofFolder_PROOF_FOLDER_CLOSED
		none, approved, back  = provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED, provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED, provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED
	)

	first := prove(site.GetId(), "Home page", "")
	if !first.GetWithoutRepository() || first.GetVersion() != "v1" {
		t.Fatalf("proof: %v", first)
	}
	// Nothing nags about a pull request that cannot exist.
	st, err := agent.SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: first.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_PASSED}))
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(st.Msg.GetWarnings(), " "); strings.Contains(w, "pull request") || !strings.Contains(w, "no evidence") {
		t.Errorf("warnings: %s", w)
	}
	folder(first.GetId(), inbox)
	review(first.GetId(), back)
	folder(first.GetId(), inbox)
	second := prove("", "Home page again", first.GetId())
	if second.GetApp() != site.GetName() || second.GetRound() != 2 {
		t.Fatalf("second round: %v", second)
	}
	folder(first.GetId(), closed)
	folder(second.GetId(), inbox)
	review(second.GetId(), approved)
	folder(second.GetId(), merged)
	review(second.GetId(), none)
	folder(second.GetId(), inbox)
	review(second.GetId(), approved)

	list, err := person.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{App: site.GetName(), Folder: provav1.ProofFolder_PROOF_FOLDER_ARCHIVED}))
	if err != nil || len(list.Msg.GetProofs()) != 2 || list.Msg.GetCounts().GetInbox() != 0 {
		t.Fatalf("archived: %v %v", list, err)
	}

	// Versions are one short line.
	for _, v := range []string{"a\nb", strings.Repeat("x", 81)} {
		if _, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", Version: v})); code(err) != connect.CodeInvalidArgument {
			t.Errorf("version %q: %v", v, err)
		}
	}

	// The app gains a repository: finished proofs stay archived, and a proof with a pull
	// request follows that instead of its review.
	if _, err := e.agentApps("a.test", alice.agent).ConnectRepository(ctx, connect.NewRequest(&provav1.ConnectRepositoryRequest{Repository: repo, Application: site.GetId()})); err != nil {
		t.Fatal(err)
	}
	folder(second.GetId(), merged)
	pr := prove(site.GetId(), "Contact form", "", &provav1.PullRequestRef{Repository: repo, Number: 1})
	if pr.GetWithoutRepository() {
		t.Error("a proof with a pull request has a repository")
	}
	review(pr.GetId(), approved)
	folder(pr.GetId(), inbox)
	if p := prove(site.GetId(), "Before its pull request", ""); p.GetWithoutRepository() {
		t.Error("the app has a repository now")
	}

	// Other apps: an approved proof without a pull request stays in the inbox, until a person
	// says the app has no repository.
	shop, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Shop" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	other := prove(shop.Msg.GetApplication().GetId(), "Cart", "")
	review(other.GetId(), approved)
	folder(other.GetId(), inbox)
	yes := true
	up, err := apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: shop.Msg.GetApplication().GetId(), WithoutRepository: &yes}))
	if err != nil || !up.Msg.GetApplication().GetWithoutRepository() {
		t.Fatalf("update: %v %v", up, err)
	}
	folder(other.GetId(), merged)
	// Leaving the field out keeps it.
	name := "Shop2" + e.suffix
	if up, err = apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: shop.Msg.GetApplication().GetId(), Name: &name})); err != nil || !up.Msg.GetApplication().GetWithoutRepository() {
		t.Fatalf("rename: %v %v", up, err)
	}
}
