package api_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// pngBytes is a 1x1 PNG.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\xa7\x35\x81\x84\x00\x00\x00\x00IEND\xaeB`\x82")

func (e *env) addScreenshot(t *testing.T, token, proofID string, step int32) *provav1.Evidence {
	t.Helper()
	res, err := e.evidence("a.test", token).AddEvidence(context.Background(), connect.NewRequest(&provav1.AddEvidenceRequest{
		ProofId: proofID, Step: step, Kind: provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, Title: "shot",
		DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC, Content: pngBytes, ContentType: "image/png",
	}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetEvidence()
}

func findProof(t *testing.T, c interface {
	ListProofs(context.Context, *connect.Request[provav1.ListProofsRequest]) (*connect.Response[provav1.ListProofsResponse], error)
}, id string) *provav1.Proof {
	t.Helper()
	res, err := c.ListProofs(context.Background(), connect.NewRequest(&provav1.ListProofsRequest{PageSize: 200}))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Msg.GetProofs() {
		if p.GetId() == id {
			return p
		}
	}
	t.Fatalf("proof %s not listed", id)
	return nil
}

// TestWhoMayDeleteProofs: a proof can be deleted by its author, by the person whose agent
// created it, and by a team admin; other members and agents get permission_denied.
// Lists say so in can_delete.
func TestWhoMayDeleteProofs(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/web" + e.suffix
	admin, alice, bob := e.join(t, e.orgA, store.RoleOwner), e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	del := func(c interface {
		DeleteProof(context.Context, *connect.Request[provav1.DeleteProofRequest]) (*connect.Response[provav1.DeleteProofResponse], error)
	}, id string) error {
		_, err := c.DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: id}))
		return err
	}

	// Alice's agent created it: Bob and Bob's agent may not delete it, Alice may.
	p1 := e.createProof(t, "a.test", alice.agent, repo)
	if findProof(t, e.personProofs("a.test", bob), p1.GetId()).GetCanDelete() {
		t.Fatal("bob's list says he can delete alice's proof")
	}
	if !findProof(t, e.personProofs("a.test", alice), p1.GetId()).GetCanDelete() {
		t.Fatal("alice's list says she cannot delete her agent's proof")
	}
	if !findProof(t, e.personProofs("a.test", admin), p1.GetId()).GetCanDelete() {
		t.Fatal("admin's list says they cannot delete")
	}
	for name, c := range map[string]interface {
		DeleteProof(context.Context, *connect.Request[provav1.DeleteProofRequest]) (*connect.Response[provav1.DeleteProofResponse], error)
	}{"bob": e.personProofs("a.test", bob), "bob's agent": e.proofs("a.test", bob.agent), "another agent": e.proofs("a.test", e.agentA)} {
		if err := del(c, p1.GetId()); code(err) != connect.CodePermissionDenied {
			t.Fatalf("%s deleting alice's proof: %v", name, err)
		}
	}
	if err := del(e.personProofs("a.test", alice), p1.GetId()); err != nil {
		t.Fatalf("alice deleting her agent's proof: %v", err)
	}

	// Admins may delete anyone's proof.
	p2 := e.createProof(t, "a.test", bob.agent, repo)
	if err := del(e.personProofs("a.test", admin), p2.GetId()); err != nil {
		t.Fatalf("admin deleting: %v", err)
	}

	// An agent may delete its own proofs.
	p3 := e.createProof(t, "a.test", e.agentA, repo)
	if err := del(e.proofs("a.test", e.agentA), p3.GetId()); err != nil {
		t.Fatalf("agent deleting its own proof: %v", err)
	}

	// Another team's admin gets not_found.
	p4 := e.createProof(t, "a.test", alice.agent, repo)
	other := e.join(t, e.orgB, store.RoleOwner)
	if err := del(e.personProofs("b.test", other), p4.GetId()); code(err) != connect.CodeNotFound {
		t.Fatalf("team B admin deleting team A's proof: %v", err)
	}
}

// TestDeleteProofRemovesEvidence: deleting a proof removes its evidence objects from storage.
// Lists carry up to three screenshot previews with signed links.
func TestDeleteProofRemovesEvidence(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	var keys []string
	for _, step := range []int32{0, 1, 1, 1} {
		ev := e.addScreenshot(t, e.agentA, p.GetId(), step)
		id, _ := uuid.Parse(ev.GetId())
		stored, err := e.st.GetEvidenceByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, stored.StorageKey)
	}
	listed := findProof(t, e.proofs("a.test", e.agentA), p.GetId())
	if n := len(listed.GetPreviews()); n != 3 {
		t.Fatalf("previews = %d, want 3", n)
	}
	for _, pv := range listed.GetPreviews() {
		if pv.GetUrl() == "" || pv.GetStep() != 1 {
			t.Fatalf("preview %+v: want step 1 screenshots with urls first", pv)
		}
	}
	if _, err := e.proofs("a.test", e.agentA).DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p.GetId()})); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if _, err := e.blobs.Stat(ctx, k); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("evidence object %s still stored: %v", k, err)
		}
	}
}

// TestMoveProofs: proofs move to another app together, an empty app removes the label,
// and a proof of another team makes the whole call fail without moving anything.
func TestMoveProofs(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/mono" + e.suffix
	a := e.proofs("a.test", e.agentA)
	p1, p2 := e.createProof(t, "a.test", e.agentA, repo), e.createProof(t, "a.test", e.agentA, repo)
	res, err := a.MoveProofs(ctx, connect.NewRequest(&provav1.MoveProofsRequest{Ids: []string{p1.GetId(), p2.GetId(), p1.GetId()}, App: " checkout "}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetMoved() != 2 {
		t.Fatalf("moved = %d", res.Msg.GetMoved())
	}
	list, err := a.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, App: "checkout"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Msg.GetProofs()) != 2 {
		t.Fatalf("checkout has %d proofs", len(list.Msg.GetProofs()))
	}

	theirs := e.createProof(t, "b.test", e.agentB, repo)
	if _, err := a.MoveProofs(ctx, connect.NewRequest(&provav1.MoveProofsRequest{Ids: []string{p1.GetId(), theirs.GetId()}, App: "web"})); code(err) != connect.CodeNotFound {
		t.Fatalf("moving another team's proof: %v", err)
	}
	if got := findProof(t, a, p1.GetId()).GetApp(); got != "checkout" {
		t.Fatalf("a failed move changed p1 to %q", got)
	}
	if _, err := e.proofs("b.test", e.agentB).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: theirs.GetId()})); err != nil {
		t.Fatal(err)
	}

	if _, err := a.MoveProofs(ctx, connect.NewRequest(&provav1.MoveProofsRequest{Ids: []string{p1.GetId()}})); err != nil {
		t.Fatal(err)
	}
	if got := findProof(t, a, p1.GetId()).GetApp(); got != "" {
		t.Fatalf("app after removing the label = %q", got)
	}
	if _, err := a.MoveProofs(ctx, connect.NewRequest(&provav1.MoveProofsRequest{Ids: []string{p1.GetId()}, App: "a\nb"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("multi-line app: %v", err)
	}
}
