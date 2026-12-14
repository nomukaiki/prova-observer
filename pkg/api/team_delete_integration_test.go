package api_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// TestDeleteTeam: only a team admin (a person) deletes the team, only after typing its
// address; the team's rows go at once, its evidence objects with a queued job, and the
// other team keeps everything.
func TestDeleteTeam(t *testing.T) {
	var before, after []uuid.UUID
	e := setup(t, func(o *api.Options) {
		o.TeamAddress = &api.TeamAddress{Prefix: "https://", Suffix: ".prova.test",
			Change: func(context.Context, uuid.UUID, string) error { return nil }}
		o.TeamDeletion = &api.TeamDeletion{AddressHoldDays: 90, RedirectURL: "https://account.test/?notice=team-deleted",
			Before: func(_ context.Context, org store.Org, by uuid.UUID) error {
				if by == uuid.Nil {
					return errors.New("no person")
				}
				before = append(before, org.ID)
				return nil
			},
			After: func(_ context.Context, org store.Org) { after = append(after, org.ID) },
		}
	})
	ctx := context.Background()
	owner := e.join(t, e.orgA, store.RoleOwner)
	member := e.join(t, e.orgA, store.RoleMember)
	ownerB := e.join(t, e.orgB, store.RoleOwner)
	orgA, err := e.st.GetOrg(ctx, e.orgA)
	if err != nil {
		t.Fatal(err)
	}

	pa := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	evA := e.addScreenshot(t, e.agentA, pa.GetId(), 0)
	pb := e.createProof(t, "b.test", e.agentB, "acme/web"+e.suffix)
	resB, err := e.evidence("b.test", e.agentB).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
		ProofId: pb.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, Title: "shot",
		DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC, Content: pngBytes, ContentType: "image/png",
	}))
	if err != nil {
		t.Fatal(err)
	}
	evB := resB.Msg.GetEvidence()
	key := func(id string) string {
		u, _ := uuid.Parse(id)
		ev, err := e.st.GetEvidenceByID(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return ev.StorageKey
	}
	keyA, keyB := key(evA.GetId()), key(evB.GetId())

	// GetMe offers deletion to admins only.
	if me, _ := e.personAccess("a.test", member).GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{})); me.Msg.GetTeamDeletion() != nil {
		t.Fatal("member is offered team deletion")
	}
	o := e.personAccess("a.test", owner)
	me, err := o.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || me.Msg.GetTeamDeletion().GetAddressHoldDays() != 90 {
		t.Fatalf("GetMe for admin: %+v %v", me.Msg, err)
	}

	// Members, agents and API tokens cannot delete the team or preview it.
	if _, err := e.personAccess("a.test", member).DeleteTeam(ctx, connect.NewRequest(&provav1.DeleteTeamRequest{Confirm: orgA.Slug})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member deleting: %v", err)
	}
	for name, tok := range map[string]string{"agent": member.agent, "API token": member.apiTok} {
		acc := provav1connect.NewAccessServiceClient(e.http("a.test", tok), e.srv.URL+"/api")
		if _, err := acc.DeleteTeam(ctx, connect.NewRequest(&provav1.DeleteTeamRequest{Confirm: orgA.Slug})); code(err) != connect.CodePermissionDenied {
			t.Fatalf("%s deleting: %v", name, err)
		}
		if _, err := acc.PreviewTeamDeletion(ctx, connect.NewRequest(&provav1.PreviewTeamDeletionRequest{})); code(err) != connect.CodePermissionDenied {
			t.Fatalf("%s previewing: %v", name, err)
		}
	}

	pv, err := o.PreviewTeamDeletion(ctx, connect.NewRequest(&provav1.PreviewTeamDeletionRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if m := pv.Msg; m.GetConfirmText() != orgA.Slug || m.GetProofs() != 1 || m.GetPeople() != 2 || m.GetEvidenceBytes() == 0 || m.GetMcpClients() < 1 {
		t.Fatalf("preview: %+v", m)
	}

	// The wrong confirmation (or none, or the other team's address) deletes nothing.
	orgB, _ := e.st.GetOrg(ctx, e.orgB)
	for _, c := range []string{"", "nope", orgB.Slug} {
		if _, err := o.DeleteTeam(ctx, connect.NewRequest(&provav1.DeleteTeamRequest{Confirm: c})); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("confirm %q: %v", c, err)
		}
	}
	if len(before) != 0 {
		t.Fatal("Before ran without a confirmation")
	}

	res, err := o.DeleteTeam(ctx, connect.NewRequest(&provav1.DeleteTeamRequest{Confirm: " " + orgA.Slug + " "}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetRedirectUrl() != "https://account.test/?notice=team-deleted" {
		t.Fatalf("redirect: %q", res.Msg.GetRedirectUrl())
	}
	if len(before) != 1 || before[0] != e.orgA || len(after) != 1 || after[0] != e.orgA {
		t.Fatalf("hooks: before %v after %v", before, after)
	}
	if _, err := e.st.GetOrg(ctx, e.orgA); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("team still there: %v", err)
	}
	var left int
	if err := e.st.PG.QueryRow(ctx, `SELECT (SELECT count(*) FROM proofs WHERE org_id = $1) + (SELECT count(*) FROM memberships WHERE org_id = $1)
		+ (SELECT count(*) FROM agents WHERE org_id = $1) + (SELECT count(*) FROM sessions WHERE org_id = $1)`, e.orgA).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows left: %d %v", left, err)
	}
	// The admin's session went with the team.
	if _, err := o.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{})); code(err) != connect.CodeUnauthenticated {
		t.Fatalf("GetMe after deletion: %v", err)
	}

	// The queued job removes the team's objects and only those.
	w := worker.New(worker.Options{Store: e.st, Blob: e.blobs})
	var job store.Job
	if err := e.st.PG.QueryRow(ctx, `SELECT id, kind, key, payload FROM jobs WHERE kind = $1 AND key = $2`, store.JobPurgeTeamObjects, e.orgA.String()).
		Scan(&job.ID, &job.Kind, &job.Key, &job.Payload); err != nil {
		t.Fatalf("purge job: %v", err)
	}
	if err := w.Handle(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err := e.blobs.Stat(ctx, keyA); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("deleted team's evidence still stored: %v", err)
	}
	if _, err := e.blobs.Stat(ctx, keyB); err != nil {
		t.Fatalf("other team's evidence: %v", err)
	}
	if _, err := e.personAccess("b.test", ownerB).GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{})); err != nil {
		t.Fatalf("other team: %v", err)
	}
}

// TestDeleteTeamOff: without TeamDeletion (a single-team deployment) nobody deletes the team.
func TestDeleteTeamOff(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	o := e.personAccess("a.test", e.join(t, e.orgA, store.RoleOwner))
	org, _ := e.st.GetOrg(ctx, e.orgA)
	if _, err := o.DeleteTeam(ctx, connect.NewRequest(&provav1.DeleteTeamRequest{Confirm: org.Name})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete without TeamDeletion: %v", err)
	}
	if me, _ := o.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{})); me.Msg.GetTeamDeletion() != nil {
		t.Fatal("GetMe offers deletion")
	}
}
