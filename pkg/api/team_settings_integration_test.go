package api_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// TestTeamSettingsElsewhere: with TeamSettingsURL, GetMe points at the distribution's team
// settings and UpdateTeam is refused, even for admins.
func TestTeamSettingsElsewhere(t *testing.T) {
	e := setup(t, func(o *api.Options) {
		o.TeamSettingsURL = func(org store.Org) string { return "https://account.test/teams/" + org.Slug + "/manage" }
		o.TeamIconURL = func(_ context.Context, org store.Org) string { return "/team-icon?v=1" }
	})
	ctx := context.Background()
	o := e.personAccess("a.test", e.join(t, e.orgA, store.RoleOwner))
	org, _ := e.st.GetOrg(ctx, e.orgA)
	me, err := o.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || me.Msg.GetTeamSettingsUrl() != "https://account.test/teams/"+org.Slug+"/manage" || me.Msg.GetTeamIconUrl() != "/team-icon?v=1" {
		t.Fatalf("GetMe: %+v %v", me.Msg, err)
	}
	if _, err := o.UpdateTeam(ctx, connect.NewRequest(&provav1.UpdateTeamRequest{Name: "Elsewhere"})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("UpdateTeam with TeamSettingsURL: %v", err)
	}
	if got, _ := e.st.GetOrg(ctx, e.orgA); got.Name != org.Name {
		t.Fatalf("renamed to %q", got.Name)
	}
}

// TestDeleteOrg: deleting a team removes its rows at once and queues a job that removes its
// stored objects, and only those (ADR 0036).
func TestDeleteOrg(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.join(t, e.orgA, store.RoleOwner)
	ownerB := e.join(t, e.orgB, store.RoleOwner)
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
	key := func(id string) string {
		u, _ := uuid.Parse(id)
		ev, err := e.st.GetEvidenceByID(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return ev.StorageKey
	}
	keyA, keyB := key(evA.GetId()), key(resB.Msg.GetEvidence().GetId())

	c, err := e.st.TeamContents(ctx, e.orgA)
	if err != nil || c.Proofs != 1 || c.People != 1 || c.EvidenceBytes == 0 || c.MCPClients < 1 {
		t.Fatalf("contents: %+v %v", c, err)
	}
	if err := e.st.DeleteOrg(ctx, e.orgA); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteOrg(ctx, e.orgA); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	var left int
	if err := e.st.PG.QueryRow(ctx, `SELECT (SELECT count(*) FROM proofs WHERE org_id = $1) + (SELECT count(*) FROM memberships WHERE org_id = $1)
		+ (SELECT count(*) FROM agents WHERE org_id = $1) + (SELECT count(*) FROM sessions WHERE org_id = $1)`, e.orgA).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows left: %d %v", left, err)
	}
	var job store.Job
	if err := e.st.PG.QueryRow(ctx, `SELECT id, kind, key, payload FROM jobs WHERE kind = $1 AND key = $2`, store.JobPurgeTeamObjects, e.orgA.String()).
		Scan(&job.ID, &job.Kind, &job.Key, &job.Payload); err != nil {
		t.Fatalf("purge job: %v", err)
	}
	if err := worker.New(worker.Options{Store: e.st, Blob: e.blobs}).Handle(ctx, job); err != nil {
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
