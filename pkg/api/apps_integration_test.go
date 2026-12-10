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

func (e *env) personApps(host string, p *person) provav1connect.ApplicationServiceClient {
	return provav1connect.NewApplicationServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

func (e *env) agentApps(host, token string) provav1connect.ApplicationServiceClient {
	return provav1connect.NewApplicationServiceClient(e.http(host, token), e.srv.URL+"/api")
}

// TestApplications: naming an app on a proof registers it; people create, rename, merge
// and configure apps and assign repositories; proofs inherit their repository's app;
// automation keeps merged proofs in the inbox; other teams get not_found.
func TestApplications(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	apps := e.personApps("a.test", alice)
	agent := e.proofs("a.test", alice.agent)
	shop, admin := "Shop"+e.suffix, "Admin"+e.suffix
	shopRepo, adminRepo := "acme/shop"+e.suffix, "acme/admin"+e.suffix

	// An agent naming a new app registers it, spelled as first used; later spellings reuse it.
	first, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Checkout", App: shop, Links: []*provav1.PullRequestRef{{Repository: shopRepo, Number: 1}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	again, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Cart", App: strings.ToLower(shop)}))
	if err != nil {
		t.Fatal(err)
	}
	if again.Msg.GetProof().GetApp() != shop {
		t.Fatalf("second spelling: %q", again.Msg.GetProof().GetApp())
	}
	got, err := e.agentApps("a.test", alice.agent).GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: strings.ToUpper(shop)}))
	if err != nil {
		t.Fatal(err)
	}
	shopApp := got.Msg.GetApplication()
	if shopApp.GetProofCount() != 2 || !shopApp.GetAutomation().GetArchiveOnMerge() || !strings.Contains(got.Msg.GetSetup().GetAgentRule(), "<!-- prova:rule -->") {
		t.Fatalf("app: %v setup: %v", shopApp, got.Msg.GetSetup())
	}

	// Agents cannot set apps up; people can, with repositories.
	if _, err := e.agentApps("a.test", alice.agent).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "x"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent creating an app: %v", err)
	}
	created, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: admin, Repositories: []string{adminRepo}}))
	if err != nil {
		t.Fatal(err)
	}
	adminApp := created.Msg.GetApplication()
	if len(adminApp.GetRepositories()) != 1 || adminApp.GetRepositories()[0].GetConnection() != "unknown" {
		t.Fatalf("created: %v", adminApp)
	}
	if _, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: strings.ToLower(admin)})); code(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate name: %v", err)
	}

	// A proof without an app takes its repository's app.
	inherit, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Members tab", Links: []*provav1.PullRequestRef{{Repository: adminRepo, Number: 7}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if inherit.Msg.GetProof().GetApp() != admin {
		t.Fatalf("inherited app: %q", inherit.Msg.GetProof().GetApp())
	}

	// Renaming renames the app on its proofs.
	renamed := "Storefront" + e.suffix
	if _, err := apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: shopApp.GetId(), Name: &renamed})); err != nil {
		t.Fatal(err)
	}
	p, err := agent.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: first.Msg.GetProof().GetId()}))
	if err != nil || p.Msg.GetProof().GetApp() != renamed {
		t.Fatalf("after rename: %v %v", p, err)
	}

	// A merged pull request archives the proof unless the app keeps it in the inbox.
	owner, name, _ := strings.Cut(shopRepo, "/")
	pr, err := e.st.GetPullRequest(ctx, e.orgA, owner, name, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdatePullRequestMeta(ctx, pr.ID, store.PullRequestMeta{State: "merged"}); err != nil {
		t.Fatal(err)
	}
	folder := func() provav1.ProofFolder {
		t.Helper()
		res, err := agent.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: first.Msg.GetProof().GetId()}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetProof().GetFolder()
	}
	if f := folder(); f != provav1.ProofFolder_PROOF_FOLDER_MERGED {
		t.Fatalf("folder with archiving on: %v", f)
	}
	if _, err := apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: shopApp.GetId(),
		Automation: &provav1.ApplicationAutomation{ArchiveOnMerge: false, ArchiveOnClose: true, PrComment: true, ProofCheck: "block"}})); err != nil {
		t.Fatal(err)
	}
	if f := folder(); f != provav1.ProofFolder_PROOF_FOLDER_INBOX {
		t.Fatalf("folder with archiving off: %v", f)
	}
	if _, err := apps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: shopApp.GetId(),
		Automation: &provav1.ApplicationAutomation{ProofCheck: "sometimes"}})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad proof check: %v", err)
	}

	// Merging moves proofs and repositories and deletes the merged app.
	merged, err := apps.MergeApplication(ctx, connect.NewRequest(&provav1.MergeApplicationRequest{Id: adminApp.GetId(), IntoId: shopApp.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if m := merged.Msg.GetApplication(); m.GetProofCount() != 3 || len(m.GetRepositories()) != 2 {
		t.Fatalf("after merge: %v", m)
	}
	if _, err := apps.GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: adminApp.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("merged app still there: %v", err)
	}

	// Other teams see nothing and change nothing.
	other := e.join(t, e.orgB, store.RoleOwner)
	b := e.personApps("b.test", other)
	if _, err := b.GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: shopApp.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("team B get: %v", err)
	}
	if _, err := b.DeleteApplication(ctx, connect.NewRequest(&provav1.DeleteApplicationRequest{Id: shopApp.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("team B delete: %v", err)
	}
	if list, err := b.ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{})); err != nil || len(list.Msg.GetApplications()) != 0 {
		t.Fatalf("team B list: %v %v", list, err)
	}

	// Deleting keeps the proofs, without an app.
	if _, err := apps.DeleteApplication(ctx, connect.NewRequest(&provav1.DeleteApplicationRequest{Id: shopApp.GetId()})); err != nil {
		t.Fatal(err)
	}
	if p, err := agent.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: inherit.Msg.GetProof().GetId()})); err != nil || p.Msg.GetProof().GetApp() != "" {
		t.Fatalf("after delete: %v %v", p, err)
	}
}
