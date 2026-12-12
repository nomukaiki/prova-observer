package api_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

func (e *env) personUsage(host string, p *person) provav1connect.UsageServiceClient {
	return provav1connect.NewUsageServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

// TestUsage: storage, history and activity count only the applications the caller sees
// (ADR 0018), other teams see nothing of it, and the quota covers the whole team.
func TestUsage(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	admin := e.join(t, e.orgA, store.RoleOwner)
	alice := e.join(t, e.orgA, store.RoleMember)
	bob := e.join(t, e.orgA, store.RoleMember)
	secret, open := "Secret"+e.suffix, "Open"+e.suffix
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 1000)...)

	publish := func(app, repo string, size int) string {
		t.Helper()
		pr, err := e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
			Title: "Proof " + app, App: app, Status: provav1.ProofStatus_PROOF_STATUS_PASSED,
			Links: []*provav1.PullRequestRef{{Repository: repo, Number: 1}},
		}))
		if err != nil {
			t.Fatal(err)
		}
		id := pr.Msg.GetProof().GetId()
		if _, err := e.evidence("a.test", alice.agent).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
			ProofId: id, Kind: provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, Content: png[:size], ContentType: "image/png",
		})); err != nil {
			t.Fatal(err)
		}
		return id
	}
	publish(secret, "acme/secret"+e.suffix, 1000)
	publish(open, "acme/open"+e.suffix, 400)

	apps := e.personApps("a.test", alice)
	list, err := apps.ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, a := range list.Msg.GetApplications() {
		ids[a.GetName()] = a.GetId()
	}
	if _, err := apps.SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: ids[secret], Restricted: true})); err != nil {
		t.Fatal(err)
	}
	// Yesterday's snapshot, as the worker would have written it.
	if err := e.st.SnapshotUsage(ctx, time.Now().AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}

	other := e.join(t, e.orgB, store.RoleOwner)
	usage := func(p *person, app string) *provav1.GetUsageResponse {
		t.Helper()
		host := "a.test"
		if p == other {
			host = "b.test"
		}
		res, err := e.personUsage(host, p).GetUsage(ctx, connect.NewRequest(&provav1.GetUsageRequest{ApplicationId: app, Days: 7}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	check := func(who string, u *provav1.GetUsageResponse, bytes int64, apps int) {
		t.Helper()
		if u.GetStorage().GetBytes() != bytes || u.GetProofs() != int64(apps) || len(u.GetByApplication()) != apps || len(u.GetActivityByApplication()) != apps {
			t.Fatalf("%s: storage %v proofs %d apps %v activity %v", who, u.GetStorage(), u.GetProofs(), u.GetByApplication(), u.GetActivityByApplication())
		}
		h := u.GetHistory()
		if len(h) != 7 || h[len(h)-1].GetStorage().GetBytes() != bytes || h[len(h)-2].GetStorage().GetBytes() != bytes || h[0].GetStorage().GetBytes() != 0 {
			t.Fatalf("%s history: %v", who, h)
		}
		var proofs int64
		for _, d := range u.GetActivity() {
			proofs += d.GetProofs()
		}
		if len(u.GetActivity()) != 7 || proofs != int64(apps) {
			t.Fatalf("%s activity: %v", who, u.GetActivity())
		}
		if len(u.GetByAuthor()) != 1 || u.GetByAuthor()[0].GetSponsorName() != alice.email || u.GetByAuthor()[0].GetProofs() != int64(apps) {
			t.Fatalf("%s authors: %v", who, u.GetByAuthor())
		}
		if len(u.GetByKind()) != 1 || u.GetByKind()[0].GetKind() != "screenshot" || u.GetByAge()[0].GetStorage().GetBytes() != bytes {
			t.Fatalf("%s kinds %v ages %v", who, u.GetByKind(), u.GetByAge())
		}
		// The quota counts the whole team, whatever the caller sees.
		if q := u.GetQuota(); q.GetLimitBytes() != 5<<30 || q.GetTeamBytes() != 1400 || q.GetLabel() != "Test plan" ||
			q.GetUsedBytes() != 2400 || q.GetDetail() != "Shared by 2 teams" {
			t.Fatalf("%s quota: %v", who, q)
		}
	}
	check("alice", usage(alice, ""), 1400, 2)
	check("admin", usage(admin, ""), 1400, 2)
	check("bob", usage(bob, ""), 400, 1)
	check("alice on the secret app", usage(alice, ids[secret]), 1000, 1)

	// Bob cannot ask for the restricted app; another team cannot ask for either.
	if _, err := e.personUsage("a.test", bob).GetUsage(ctx, connect.NewRequest(&provav1.GetUsageRequest{ApplicationId: ids[secret]})); code(err) != connect.CodeNotFound {
		t.Fatalf("bob on the restricted app: %v", err)
	}
	if _, err := e.personUsage("b.test", other).GetUsage(ctx, connect.NewRequest(&provav1.GetUsageRequest{ApplicationId: ids[open]})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team on an app: %v", err)
	}
	theirs := usage(other, "")
	if theirs.GetStorage().GetBytes() != 0 || len(theirs.GetByApplication()) != 0 || theirs.GetQuota() != nil {
		t.Fatalf("other team: %v", theirs)
	}
	if _, err := e.personUsage("a.test", bob).GetUsage(ctx, connect.NewRequest(&provav1.GetUsageRequest{Days: 1000})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("days out of range: %v", err)
	}
}
