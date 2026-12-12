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
