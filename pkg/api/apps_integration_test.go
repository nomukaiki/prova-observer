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

// TestApplicationAccess: a restricted app and its proofs are visible only to team admins,
// its members and their agents; viewers read, editors change; credentials without a person
// see everything.
func TestApplicationAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner := e.join(t, e.orgA, store.RoleOwner)
	alice, bob := e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	secret, repo := "Secret"+e.suffix, "acme/secret"+e.suffix
	created, err := e.personApps("a.test", alice).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: secret}))
	if err != nil {
		t.Fatal(err)
	}
	app := created.Msg.GetApplication()
	res, err := e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Hidden", App: secret, Links: []*provav1.PullRequestRef{{Repository: repo, Number: 1}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	proofID := res.Msg.GetProof().GetId()

	// Bob cannot restrict what he cannot edit once it is restricted; Alice restricts it and
	// stays an editor without listing herself.
	set, err := e.personApps("a.test", alice).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true}))
	if err != nil {
		t.Fatal(err)
	}
	if m := set.Msg.GetApplication().GetMembers(); len(m) != 1 || m[0].GetUserId() != alice.id.String() || m[0].GetRole() != "editor" {
		t.Fatalf("members after restricting: %v", m)
	}

	sees := func(c provav1connect.ProofServiceClient) bool {
		t.Helper()
		_, getErr := c.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: proofID}))
		if getErr != nil && code(getErr) != connect.CodeNotFound {
			t.Fatal(getErr)
		}
		ids, err := listIDs(t, c)
		if err != nil {
			t.Fatal(err)
		}
		if ids[proofID] != (getErr == nil) {
			t.Fatalf("list (%v) and get (%v) disagree", ids[proofID], getErr)
		}
		return ids[proofID]
	}
	for name, c := range map[string]provav1connect.ProofServiceClient{
		"alice": e.personProofs("a.test", alice), "alice's agent": e.proofs("a.test", alice.agent),
		"owner": e.personProofs("a.test", owner), "unsponsored agent": e.proofs("a.test", e.agentA), "alice's API token": e.proofs("a.test", alice.apiTok),
	} {
		if !sees(c) {
			t.Errorf("%s does not see the restricted proof", name)
		}
	}
	for name, c := range map[string]provav1connect.ProofServiceClient{"bob": e.personProofs("a.test", bob), "bob's agent": e.proofs("a.test", bob.agent), "bob's API token": e.proofs("a.test", bob.apiTok)} {
		if sees(c) {
			t.Errorf("%s sees the restricted proof", name)
		}
	}
	bobApps := e.personApps("a.test", bob)
	if _, err := bobApps.GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: app.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("bob get app: %v", err)
	}
	if list, err := bobApps.ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{})); err != nil || len(list.Msg.GetApplications()) != 0 {
		t.Fatalf("bob list apps: %v %v", list, err)
	}
	if _, err := e.proofs("a.test", bob.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", App: secret})); code(err) != connect.CodeNotFound {
		t.Fatalf("bob's agent naming the app: %v", err)
	}
	if prs, err := provav1connect.NewRepositoryServiceClient(e.asPerson("a.test", bob), e.srv.URL+"/api").ListPullRequests(ctx, connect.NewRequest(&provav1.ListPullRequestsRequest{Repository: repo})); err != nil || len(prs.Msg.GetPullRequests()) != 0 {
		t.Fatalf("bob lists the pull request: %v %v", prs, err)
	}
	if _, err := bobApps.SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("bob opening the app: %v", err)
	}

	// As a viewer Bob reads but does not change the app or move its proofs.
	if _, err := e.personApps("a.test", alice).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true,
		Members: []*provav1.ApplicationMember{{UserId: alice.id.String(), Role: "editor"}, {UserId: bob.id.String(), Role: "viewer"}}})); err != nil {
		t.Fatal(err)
	}
	if !sees(e.personProofs("a.test", bob)) {
		t.Fatal("viewer does not see the proof")
	}
	got, err := bobApps.GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: app.GetId()}))
	if err != nil || got.Msg.GetApplication().GetMyRole() != "viewer" {
		t.Fatalf("viewer get app: %v %v", got, err)
	}
	desc := "changed"
	if _, err := bobApps.UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: app.GetId(), Description: &desc})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("viewer updating: %v", err)
	}
	if _, err := e.personProofs("a.test", bob).MoveProofs(ctx, connect.NewRequest(&provav1.MoveProofsRequest{Ids: []string{proofID}})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("viewer moving: %v", err)
	}
	// Someone outside the team cannot be a member.
	other := e.join(t, e.orgB, store.RoleOwner)
	if _, err := e.personApps("a.test", alice).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true,
		Members: []*provav1.ApplicationMember{{UserId: other.id.String(), Role: "viewer"}}})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("outsider as member: %v", err)
	}
}

// TestConnectRepository: agents connect the repository they work in to an app at setup,
// never taking it from another app; proofs that name an app by id go to it from any
// repository (ADR 0020).
func TestConnectRepository(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	apps := e.personApps("a.test", alice)
	agentApps := e.agentApps("a.test", alice.agent)
	agent := e.proofs("a.test", alice.agent)
	webRepo, otherRepo := "acme/web"+e.suffix, "acme/other"+e.suffix

	web, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Web" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Other" + e.suffix, Repositories: []string{otherRepo}})); err != nil {
		t.Fatal(err)
	}
	webID := web.Msg.GetApplication().GetId()

	got, err := agentApps.GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: webID}))
	if err != nil {
		t.Fatal(err)
	}
	if p := got.Msg.GetSetup().GetAgentPrompt(); !strings.Contains(p, webID) || !strings.Contains(p, "connect_repository") {
		t.Fatalf("prompt lacks the app id or connect_repository:\n%s", p)
	}

	for range 2 { // connecting again changes nothing
		res, err := agentApps.ConnectRepository(ctx, connect.NewRequest(&provav1.ConnectRepositoryRequest{Repository: webRepo, Application: webID}))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Msg.GetConnected() || res.Msg.GetRepository().GetFullName() != webRepo || len(res.Msg.GetApplication().GetRepositories()) != 1 {
			t.Fatalf("connect: %v", res.Msg)
		}
	}

	// A repository of another app stays there.
	res, err := agentApps.ConnectRepository(ctx, connect.NewRequest(&provav1.ConnectRepositoryRequest{Repository: otherRepo, Application: webID}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetConnected() || res.Msg.GetOtherApplication() != "Other"+e.suffix {
		t.Fatalf("connect to another app's repository: %v", res.Msg)
	}

	// Naming the app by id files the proof under it, even on the other app's repository.
	pr, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Header", App: webID, Links: []*provav1.PullRequestRef{{Repository: otherRepo, Number: 3}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if pr.Msg.GetProof().GetApp() != "Web"+e.suffix {
		t.Fatalf("proof app: %q", pr.Msg.GetProof().GetApp())
	}

	// Unknown ids are not found and never create apps; other teams' apps are not found.
	unknown := "01a26465-0000-7000-8000-000000000000"
	if _, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", App: unknown})); code(err) != connect.CodeNotFound {
		t.Fatalf("unknown app id: %v", err)
	}
	if _, err := agentApps.ConnectRepository(ctx, connect.NewRequest(&provav1.ConnectRepositoryRequest{Repository: webRepo, Application: unknown})); code(err) != connect.CodeNotFound {
		t.Fatalf("connect to unknown app: %v", err)
	}
	if _, err := e.agentApps("b.test", e.agentB).ConnectRepository(ctx, connect.NewRequest(&provav1.ConnectRepositoryRequest{Repository: webRepo, Application: webID})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team: %v", err)
	}
}
