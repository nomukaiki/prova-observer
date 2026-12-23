package api_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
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
	// Moving to the trash keeps the evidence; deleting for good removes it.
	if _, err := e.proofs("a.test", e.agentA).DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p.GetId()})); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if _, err := e.blobs.Stat(ctx, k); err != nil {
			t.Fatalf("evidence object %s gone while the proof is in the trash: %v", k, err)
		}
	}
	if _, err := e.proofs("a.test", e.agentA).DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p.GetId(), Permanent: true})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.proofs("a.test", e.agentA).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("get after deleting for good: %v", err)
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

// TestFoldersAndViews: proofs sit in the inbox until every pull request is merged or
// closed; each person has their own viewed state, which agents cannot set and other teams
// cannot touch.
func TestFoldersAndViews(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/fold" + e.suffix
	alice, bob := e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	create := func(links ...*provav1.PullRequestRef) string {
		res, err := e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
			Title: "Folders", Links: links, App: "fold" + e.suffix,
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetProof().GetId()
	}
	ref := func(n int32) *provav1.PullRequestRef { return &provav1.PullRequestRef{Repository: repo, Number: n} }
	open, merged, closed, mixed, none := create(ref(1)), create(ref(2)), create(ref(3)), create(ref(2), ref(3)), create()
	owner, name, _ := strings.Cut(repo, "/")
	setState := func(n int, state string) {
		pr, err := e.st.GetPullRequest(ctx, e.orgA, owner, name, n)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.UpdatePullRequestMeta(ctx, pr.ID, store.PullRequestMeta{State: state}); err != nil {
			t.Fatal(err)
		}
	}
	setState(1, "draft")
	setState(2, "merged")
	setState(3, "closed")

	list := func(p *person, folder provav1.ProofFolder, unviewed bool) (map[string]*provav1.Proof, *provav1.ProofCounts) {
		t.Helper()
		res, err := e.personProofs("a.test", p).ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{App: "fold" + e.suffix, Folder: folder, UnviewedOnly: unviewed}))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*provav1.Proof{}
		for _, pr := range res.Msg.GetProofs() {
			out[pr.GetId()] = pr
		}
		return out, res.Msg.GetCounts()
	}
	inbox, counts := list(alice, provav1.ProofFolder_PROOF_FOLDER_INBOX, false)
	if len(inbox) != 2 || inbox[open] == nil || inbox[none] == nil {
		t.Fatalf("inbox: %v", inbox)
	}
	if inbox[open].GetLinks()[0].GetPullRequestState() != "draft" || inbox[open].GetFolder() != provav1.ProofFolder_PROOF_FOLDER_INBOX {
		t.Fatalf("open proof: %v", inbox[open])
	}
	if counts.GetInbox() != 2 || counts.GetInboxUnviewed() != 2 || counts.GetMerged() != 2 || counts.GetClosed() != 1 {
		t.Fatalf("counts: %v", counts)
	}
	if m, _ := list(alice, provav1.ProofFolder_PROOF_FOLDER_MERGED, false); len(m) != 2 || m[merged] == nil || m[mixed] == nil {
		t.Fatalf("merged: %v", m)
	}
	if c, _ := list(alice, provav1.ProofFolder_PROOF_FOLDER_CLOSED, false); len(c) != 1 || c[closed] == nil {
		t.Fatalf("closed: %v", c)
	}

	// Alice opens one: viewed for her, still new for Bob.
	view := func(c interface {
		SetProofsViewed(context.Context, *connect.Request[provav1.SetProofsViewedRequest]) (*connect.Response[provav1.SetProofsViewedResponse], error)
	}, viewed bool, ids ...string) error {
		_, err := c.SetProofsViewed(ctx, connect.NewRequest(&provav1.SetProofsViewedRequest{Ids: ids, Viewed: viewed}))
		return err
	}
	if err := view(e.personProofs("a.test", alice), true, open); err != nil {
		t.Fatal(err)
	}
	inbox, counts = list(alice, provav1.ProofFolder_PROOF_FOLDER_INBOX, false)
	if !inbox[open].GetViewed() || inbox[open].GetViewTime() == nil || inbox[none].GetViewed() || counts.GetInboxUnviewed() != 1 {
		t.Fatalf("after viewing: %v %v", inbox, counts)
	}
	if u, _ := list(alice, provav1.ProofFolder_PROOF_FOLDER_INBOX, true); len(u) != 1 || u[none] == nil {
		t.Fatalf("unviewed only: %v", u)
	}
	if b, _ := list(bob, provav1.ProofFolder_PROOF_FOLDER_INBOX, false); b[open].GetViewed() {
		t.Fatal("bob sees alice's viewed state")
	}
	got, err := e.personProofs("a.test", alice).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: open}))
	if err != nil || !got.Msg.GetProof().GetViewed() {
		t.Fatalf("get proof viewed: %v %v", got, err)
	}
	if err := view(e.personProofs("a.test", alice), false, open); err != nil {
		t.Fatal(err)
	}
	if inbox, _ = list(alice, provav1.ProofFolder_PROOF_FOLDER_INBOX, false); inbox[open].GetViewed() {
		t.Fatal("mark as not viewed did not stick")
	}

	// Agents have no viewed state; other teams get not_found.
	if err := view(e.proofs("a.test", alice.agent), true, open); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("agent marking viewed: %v", err)
	}
	other := e.join(t, e.orgB, store.RoleOwner)
	if err := view(e.personProofs("b.test", other), true, open); code(err) != connect.CodeNotFound {
		t.Fatalf("team B marking team A's proof: %v", err)
	}
	var n int
	if err := e.st.PG.QueryRow(ctx, `SELECT count(*) FROM proof_views WHERE proof_id = $1`, uuid.MustParse(open)).Scan(&n); err != nil || n != 0 {
		t.Fatalf("views of the proof after team B's attempt: %d %v", n, err)
	}
}

// TestListOrder: lists run newest first across apps and pages, the trash last deleted first.
func TestListOrder(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/order" + e.suffix
	alice := e.join(t, e.orgA, store.RoleMember)
	c := e.personProofs("a.test", alice)
	var ids []string
	for i := range 4 {
		p := e.createProof(t, "a.test", alice.agent, repo)
		if _, err := e.st.PG.Exec(ctx, `UPDATE proofs SET app = $2 WHERE id = $1`, p.GetId(), []string{"zeta", "alpha"}[i%2]+e.suffix); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.GetId())
	}
	check := func(folder provav1.ProofFolder, want ...string) {
		t.Helper()
		var got []string
		token := ""
		for range want {
			res, err := c.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, Folder: folder, PageSize: 1, PageToken: token}))
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range res.Msg.GetProofs() {
				got = append(got, p.GetId())
			}
			if token = res.Msg.GetNextPageToken(); token == "" {
				break
			}
		}
		if token != "" || !slices.Equal(got, want) {
			t.Fatalf("folder %v = %v (next %q), want %v", folder, got, token, want)
		}
	}
	check(provav1.ProofFolder_PROOF_FOLDER_INBOX, ids[3], ids[2], ids[1], ids[0])
	for _, i := range []int{2, 0, 3} {
		if _, err := c.DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: ids[i]})); err != nil {
			t.Fatal(err)
		}
	}
	check(provav1.ProofFolder_PROOF_FOLDER_DELETED, ids[3], ids[0], ids[2])
	check(provav1.ProofFolder_PROOF_FOLDER_INBOX, ids[1])
}

// TestWithoutApp: without_app lists and counts only proofs that have no app.
func TestWithoutApp(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/noapp" + e.suffix
	alice := e.join(t, e.orgA, store.RoleMember)
	c := e.personProofs("a.test", alice)
	with, without := e.createProof(t, "a.test", alice.agent, repo), e.createProof(t, "a.test", alice.agent, repo)
	for id, app := range map[string]string{with.GetId(): "web" + e.suffix, without.GetId(): ""} {
		if _, err := e.st.PG.Exec(ctx, `UPDATE proofs SET app = $2 WHERE id = $1`, id, app); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, WithoutApp: true}))
	if err != nil {
		t.Fatal(err)
	}
	if ps := res.Msg.GetProofs(); len(ps) != 1 || ps[0].GetId() != without.GetId() || res.Msg.GetCounts().GetInbox() != 1 {
		t.Fatalf("without_app = %+v, counts %+v, want only the proof without an app", ps, res.Msg.GetCounts())
	}
	if _, err := c.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{App: "web", WithoutApp: true})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("app with without_app: %v", err)
	}
	apps, err := c.ListApps(ctx, connect.NewRequest(&provav1.ListAppsRequest{Repository: repo}))
	if err != nil {
		t.Fatal(err)
	}
	if as := apps.Msg.GetApps(); len(as) != 1 || as[0].GetName() != "web"+e.suffix || apps.Msg.GetWithoutAppCount() != 1 {
		t.Fatalf("apps = %+v, without an app %d", as, apps.Msg.GetWithoutAppCount())
	}
}

// TestTrash: deleting moves a proof to the Deleted folder, which other lists and counts
// leave out; restoring puts it back. Only those who may delete may restore.
func TestTrash(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/web" + e.suffix
	alice, bob := e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	p := e.createProof(t, "a.test", alice.agent, repo)
	c := e.personProofs("a.test", alice)
	list := func(f provav1.ProofFolder) *provav1.ListProofsResponse {
		res, err := c.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, Folder: f}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if _, err := c.DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p.GetId()})); err != nil {
		t.Fatal(err)
	}
	for _, f := range []provav1.ProofFolder{provav1.ProofFolder_PROOF_FOLDER_UNSPECIFIED, provav1.ProofFolder_PROOF_FOLDER_INBOX} {
		if n := len(list(f).GetProofs()); n != 0 {
			t.Fatalf("folder %v lists %d proofs after delete, want 0", f, n)
		}
	}
	trash := list(provav1.ProofFolder_PROOF_FOLDER_DELETED)
	if len(trash.GetProofs()) != 1 || trash.GetProofs()[0].GetFolder() != provav1.ProofFolder_PROOF_FOLDER_DELETED || trash.GetProofs()[0].GetDeleteTime() == nil {
		t.Fatalf("trash = %+v, want the proof with a delete time", trash.GetProofs())
	}
	if got := trash.GetCounts(); got.GetDeleted() != 1 || got.GetInbox() != 0 {
		t.Fatalf("counts = %+v, want deleted 1 and inbox 0", got)
	}
	got, err := c.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
	if err != nil || got.Msg.GetProof().GetFolder() != provav1.ProofFolder_PROOF_FOLDER_DELETED {
		t.Fatalf("get trashed proof: %v %v", got, err)
	}
	if by := got.Msg.GetProof().GetDeletedBy(); by.GetId() != alice.id.String() || by.GetKind() != provav1.AuthorKind_AUTHOR_KIND_USER {
		t.Fatalf("deleted_by = %+v, want alice", by)
	}
	// A proof in the trash has no deleted-proof record yet (ADR 0028).
	if _, err := c.GetDeletedProof(ctx, connect.NewRequest(&provav1.GetDeletedProofRequest{Id: p.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("deleted proof while in the trash: %v", err)
	}
	if _, err := e.personProofs("a.test", bob).RestoreProof(ctx, connect.NewRequest(&provav1.RestoreProofRequest{Id: p.GetId()})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("bob restoring alice's proof: %v", err)
	}
	if _, err := c.RestoreProof(ctx, connect.NewRequest(&provav1.RestoreProofRequest{Id: p.GetId()})); err != nil {
		t.Fatal(err)
	}
	if n := len(list(provav1.ProofFolder_PROOF_FOLDER_INBOX).GetProofs()); n != 1 {
		t.Fatalf("inbox lists %d proofs after restore, want 1", n)
	}

	// After 30 days in the trash the worker deletes the proof for good.
	if _, err := c.DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p.GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PG.Exec(ctx, `UPDATE proofs SET deleted_at = now() - interval '31 days' WHERE id = $1`, p.GetId()); err != nil {
		t.Fatal(err)
	}
	expired, err := e.st.ExpiredTrash(ctx, time.Now().Add(-store.TrashRetention), 1000)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range expired {
		if x.ID.String() == p.GetId() {
			found = true
			if err := worker.PurgeProof(ctx, e.st, e.blobs, x.OrgID, x.ID, store.Actor{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatal("proof 31 days in the trash is not expired")
	}
	if _, err := c.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("get after the trash expired: %v", err)
	}

	// What is left (ADR 0028): who deleted it, that the trash emptied itself, its links.
	gone, err := c.GetDeletedProof(ctx, connect.NewRequest(&provav1.GetDeletedProofRequest{Id: p.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	d := gone.Msg.GetDeletedProof()
	if d.GetTitle() != p.GetTitle() || d.GetDeletedBy().GetId() != alice.id.String() || d.GetPurgedBy() != nil || d.GetPurgeTime() == nil ||
		len(d.GetLinks()) == 0 || d.GetLinks()[0].GetRepository() != repo {
		t.Fatalf("deleted proof = %+v", d)
	}
	// Other teams, and ids the team never had, get not_found.
	if _, err := e.proofs("b.test", e.agentB).GetDeletedProof(ctx, connect.NewRequest(&provav1.GetDeletedProofRequest{Id: p.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("team B reading team A's deleted proof: %v", err)
	}
	if _, err := c.GetDeletedProof(ctx, connect.NewRequest(&provav1.GetDeletedProofRequest{Id: uuid.NewString()})); code(err) != connect.CodeNotFound {
		t.Fatalf("deleted proof that never existed: %v", err)
	}

	// Deleted for good at once: the same person deleted and purged it.
	q := e.createProof(t, "a.test", alice.agent, repo)
	if _, err := c.DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: q.GetId(), Permanent: true})); err != nil {
		t.Fatal(err)
	}
	gone, err = c.GetDeletedProof(ctx, connect.NewRequest(&provav1.GetDeletedProofRequest{Id: q.GetId()}))
	if err != nil || gone.Msg.GetDeletedProof().GetPurgedBy().GetId() != alice.id.String() || gone.Msg.GetDeletedProof().GetDeletedBy().GetId() != alice.id.String() {
		t.Fatalf("deleted for good at once: %+v %v", gone, err)
	}
}
