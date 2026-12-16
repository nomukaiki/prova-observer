package api_test

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestReviews: people approve and reject proofs, agents cannot; a reviewed proof no longer
// changes; the agent answers a rejection with a proof that supersedes it, which inherits
// the app and pull request and links both ways; lists filter by review; other teams get
// not_found.
func TestReviews(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	repo := "acme/reviews" + e.suffix
	agent, people := e.proofs("a.test", alice.agent), e.personProofs("a.test", alice)
	create, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Save shows a confirmation", App: "web" + e.suffix, Steps: []*provav1.ProofStep{{Action: "Click Save"}},
		Links: []*provav1.PullRequestRef{{Repository: repo, Number: 7}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	old := create.Msg.GetProof()

	// Builder agents (every existing client) never review, not even their own work.
	if _, err := agent.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: old.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent approving: %v", err)
	}
	if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: old.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED, Note: strings.Repeat("x", 4001)})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("long note: %v", err)
	}
	rej, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: old.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED, Note: "The toast hides the Save button"}))
	if err != nil {
		t.Fatal(err)
	}
	r := rej.Msg.GetProof().GetReview()
	if r.GetVerdict() != provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED || r.GetNote() != "The toast hides the Save button" ||
		r.GetReviewer().GetKind() != provav1.AuthorKind_AUTHOR_KIND_USER || r.GetReviewer().GetId() != alice.id.String() || r.GetReviewTime() == nil {
		t.Fatalf("review: %v", r)
	}

	// The rejected proof no longer changes, and the error tells the agent what to do.
	_, err = agent.UpdateProof(ctx, connect.NewRequest(&provav1.UpdateProofRequest{Id: old.GetId(), Title: "Changed"}))
	if code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "supersedes") {
		t.Fatalf("updating a rejected proof: %v", err)
	}
	if _, err := agent.SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: old.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_PASSED})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("status of a rejected proof: %v", err)
	}
	if _, err := e.evidence("a.test", alice.agent).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{ProofId: old.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_NOTE, Text: "x"})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("evidence on a rejected proof: %v", err)
	}

	// The agent answers with a new proof: same app and pull request, linked both ways.
	next, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Save shows a confirmation (v2)", Supersedes: old.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	n := next.Msg.GetProof()
	if n.GetApp() != old.GetApp() || len(n.GetLinks()) != 1 || n.GetLinks()[0].GetPullRequestNumber() != 7 || n.GetSupersedes().GetId() != old.GetId() ||
		n.GetSupersedes().GetReview() != provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED || n.GetReview() != nil {
		t.Fatalf("superseding proof: %v", n)
	}
	got, err := people.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: old.GetId()}))
	if err != nil || len(got.Msg.GetProof().GetSupersededBy()) != 1 || got.Msg.GetProof().GetSupersededBy()[0].GetId() != n.GetId() {
		t.Fatalf("superseded_by: %v %v", got, err)
	}
	if _, err := agent.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", Supersedes: "not-an-id"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad supersedes: %v", err)
	}

	// Approve the new one; lists carry the review and filter by it.
	if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: n.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED})); err != nil {
		t.Fatal(err)
	}
	ids := func(f provav1.ReviewFilter) []string {
		res, err := agent.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, Review: f}))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range res.Msg.GetProofs() {
			out = append(out, p.GetId())
			if p.GetId() == old.GetId() && len(p.GetSupersededBy()) != 1 {
				t.Errorf("list misses superseded_by: %v", p)
			}
		}
		return out
	}
	if got := ids(provav1.ReviewFilter_REVIEW_FILTER_APPROVED); len(got) != 1 || got[0] != n.GetId() {
		t.Fatalf("approved: %v", got)
	}
	if got := ids(provav1.ReviewFilter_REVIEW_FILTER_REJECTED); len(got) != 1 || got[0] != old.GetId() {
		t.Fatalf("rejected: %v", got)
	}
	if got := ids(provav1.ReviewFilter_REVIEW_FILTER_NOT_REVIEWED); len(got) != 0 {
		t.Fatalf("not reviewed: %v", got)
	}
	if got := ids(provav1.ReviewFilter_REVIEW_FILTER_UNSPECIFIED); len(got) != 2 {
		t.Fatalf("all: %v", got)
	}

	// Clearing the review lets the proof change again.
	if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: old.GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.UpdateProof(ctx, connect.NewRequest(&provav1.UpdateProofRequest{Id: old.GetId(), Title: "Changed"})); err != nil {
		t.Fatalf("update after clearing: %v", err)
	}

	// Request changes locks the proof too, with its own filter.
	if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: old.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED, Note: "Also handle SAVE-10"})); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.UpdateProof(ctx, connect.NewRequest(&provav1.UpdateProofRequest{Id: old.GetId(), Title: "Again"})); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "changes requested") {
		t.Fatalf("updating after changes requested: %v", err)
	}
	if got := ids(provav1.ReviewFilter_REVIEW_FILTER_CHANGES_REQUESTED); len(got) != 1 || got[0] != old.GetId() {
		t.Fatalf("changes requested: %v", got)
	}

	// Closing is separate from review: people close a proof into Closed and reopen it.
	if _, err := agent.CloseProof(ctx, connect.NewRequest(&provav1.CloseProofRequest{Id: n.GetId()})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent closing: %v", err)
	}
	closed, err := people.CloseProof(ctx, connect.NewRequest(&provav1.CloseProofRequest{Id: n.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	c := closed.Msg.GetProof()
	if c.GetFolder() != provav1.ProofFolder_PROOF_FOLDER_CLOSED || c.GetCloseTime() == nil || c.GetClosedBy().GetId() != alice.id.String() || c.GetReview().GetVerdict() != provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED {
		t.Fatalf("closed proof: %v", c)
	}
	archived, err := agent.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, Folder: provav1.ProofFolder_PROOF_FOLDER_ARCHIVED}))
	if err != nil || len(archived.Msg.GetProofs()) != 1 || archived.Msg.GetProofs()[0].GetId() != n.GetId() {
		t.Fatalf("archived: %v %v", archived, err)
	}
	reopened, err := people.CloseProof(ctx, connect.NewRequest(&provav1.CloseProofRequest{Id: n.GetId(), Reopen: true}))
	if err != nil || reopened.Msg.GetProof().GetFolder() != provav1.ProofFolder_PROOF_FOLDER_INBOX || reopened.Msg.GetProof().GetCloseTime() != nil {
		t.Fatalf("reopened: %v %v", reopened, err)
	}

	// Trashed proofs are not reviewed; other teams get not_found, also as supersedes.
	if _, err := people.DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: old.GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, err := people.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: old.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("reviewing a trashed proof: %v", err)
	}
	other := e.join(t, e.orgB, store.RoleOwner)
	if _, err := e.personProofs("b.test", other).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: n.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team reviewing: %v", err)
	}
	if _, err := e.proofs("b.test", e.agentB).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", Supersedes: n.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team superseding: %v", err)
	}
}
