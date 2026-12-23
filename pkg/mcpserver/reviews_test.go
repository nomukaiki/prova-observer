package mcpserver

import (
	"fmt"
	"strings"
	"testing"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Agents see the review, its note and the links to earlier and later proofs; the PR section
// says who approved or rejected a proof and which proof replaced it.
func TestViewReview(t *testing.T) {
	p := &provav1.Proof{Id: "p1", Title: "Save works", Status: provav1.ProofStatus_PROOF_STATUS_PASSED, Url: "https://x/proofs/p1",
		Review:       &provav1.ProofReview{Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED, Reviewer: &provav1.Author{DisplayName: "Ana"}, Note: "Toast hides Save"},
		Supersedes:   &provav1.ProofRef{Id: "p0", Title: "First try", Url: "https://x/proofs/p0", Folder: provav1.ProofFolder_PROOF_FOLDER_DELETED},
		SupersededBy: []*provav1.ProofRef{{Id: "p2", Title: "Save works (v3)", Url: "https://x/proofs/p2", Review: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED}},
	}
	v := viewProof(p)
	if v.Review == nil || v.Review.Verdict != "rejected" || v.Review.Reviewer != "Ana" || v.Review.Note != "Toast hides Save" {
		t.Fatalf("review: %+v", v.Review)
	}
	if v.Supersedes == nil || v.Supersedes.ID != "p0" || !v.Supersedes.Deleted || len(v.SupersededBy) != 1 || v.SupersededBy[0].Review != "approved" {
		t.Fatalf("links: %+v %+v", v.Supersedes, v.SupersededBy)
	}
	md := renderSection([]proofView{v})
	if !strings.Contains(md, "rejected by Ana") || !strings.Contains(md, "replaced by [Save works (v3)](https://x/proofs/p2)") {
		t.Fatalf("section:\n%s", md)
	}
}

func TestAddressRejectionPrompt(t *testing.T) {
	got := fmt.Sprintf(addressRejection, "abc")
	if !strings.Contains(got, "Proof abc was reviewed") || !strings.Contains(got, `supersedes set to "abc"`) || strings.Contains(got, "%!") {
		t.Fatal(got)
	}
}

// A proof sent back tells the agent what to do next, so a hand-off that only names the
// proof is enough; approved proofs and proofs already replaced say nothing.
func TestSentBackNextStep(t *testing.T) {
	p := &provav1.Proof{Id: "p1", OpenCommentCount: 2, Review: &provav1.ProofReview{Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED}}
	got := viewProof(p).NextStep
	for _, want := range []string{"changes were requested", "2 open review comments", "list_comments", `supersedes "p1"`, "resolve_comment", "get_pull_request_section"} {
		if !strings.Contains(got, want) {
			t.Errorf("next_step lacks %q: %s", want, got)
		}
	}
	p.Review.Verdict = provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED
	p.OpenCommentCount = 0
	if got := viewProof(p).NextStep; !strings.Contains(got, "rejected") || strings.Contains(got, "list_comments") {
		t.Errorf("rejected, no comments: %s", got)
	}
	p.SupersededBy = []*provav1.ProofRef{{Id: "p2"}}
	if viewProof(p).NextStep != "" {
		t.Error("a replaced proof has no next step")
	}
	p.SupersededBy, p.Review.Verdict = nil, provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED
	if viewProof(p).NextStep != "" {
		t.Error("an approved proof has no next step")
	}
}

// Without a repository there is no pull request to refresh or workflow to follow (ADR 0055).
func TestNextStepWithoutRepository(t *testing.T) {
	p := &provav1.Proof{Id: "p1", WithoutRepository: true, Review: &provav1.ProofReview{Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED}}
	if got := viewProof(p).NextStep; !strings.Contains(got, `supersedes "p1"`) || !strings.Contains(got, "new version") || strings.Contains(got, "pull request") {
		t.Errorf("sent back: %s", got)
	}
	p.Review.Verdict = provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED
	if got := reviewedNextStep(p); !strings.Contains(got, "finished") || strings.Contains(got, "get_workflow") {
		t.Errorf("approved: %s", got)
	}
}
