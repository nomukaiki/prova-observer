package api_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// mintAgent adds an agent token with roles, sponsored by sponsor.
func (e *env) mintAgent(t *testing.T, org, sponsor uuid.UUID, name string, roles ...string) (string, store.Agent) {
	t.Helper()
	tok, _ := tokens.New(tokens.Agent)
	a, err := e.st.CreateTokenAgent(context.Background(), org, sponsor, name, tok.PublicID, tok.SecretHash, roles)
	if err != nil {
		t.Fatal(err)
	}
	return tok.String(), a
}

// TestAgentRoles (ADR 0042): builders build and never review; reviewers review other
// clients' proofs and never build; a client with both roles never reviews its own proof;
// approvals wait for blocker threads; rounds count superseding proofs; people change roles.
func TestAgentRoles(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	bob := e.join(t, e.orgA, store.RoleMember)
	repo := "acme/roles" + e.suffix
	builder := e.proofs("a.test", alice.agent) // join's agent: builder only, as existing clients
	revTok, revAgent := e.mintAgent(t, e.orgA, alice.id, "Codex", "reviewer")
	reviewer := e.proofs("a.test", revTok)
	bothTok, _ := e.mintAgent(t, e.orgA, alice.id, "Cursor", "builder", "reviewer")
	both := e.proofs("a.test", bothTok)

	create := func(c interface {
		CreateProof(context.Context, *connect.Request[provav1.CreateProofRequest]) (*connect.Response[provav1.CreateProofResponse], error)
	}, supersedes string) *provav1.Proof {
		t.Helper()
		res, err := c.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Checkout", Status: provav1.ProofStatus_PROOF_STATUS_PASSED,
			Links: []*provav1.PullRequestRef{{Repository: repo, Number: 3}}, Supersedes: supersedes}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetProof()
	}
	review := func(c interface {
		ReviewProof(context.Context, *connect.Request[provav1.ReviewProofRequest]) (*connect.Response[provav1.ReviewProofResponse], error)
	}, id string, v provav1.ReviewVerdict) error {
		_, err := c.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, Verdict: v, Note: "n"}))
		return err
	}
	const approve, changes = provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED, provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED

	p1 := create(builder, "")
	if p1.GetRound() != 1 {
		t.Fatalf("round %d, want 1", p1.GetRound())
	}
	// A builder does not review; a reviewer does not build or add evidence.
	if err := review(builder, p1.GetId(), approve); code(err) != connect.CodePermissionDenied {
		t.Fatalf("builder reviewing: %v", err)
	}
	if _, err := reviewer.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("reviewer creating: %v", err)
	}
	if _, err := e.evidence("a.test", revTok).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{ProofId: p1.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_NOTE, Text: "x"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("reviewer adding evidence: %v", err)
	}

	// A blocker thread holds an approval up until it is resolved.
	rc := e.agentComments("a.test", revTok)
	blocker, err := rc.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: p1.GetId(), Body: "Total is cut off",
		Severity: provav1.CommentSeverity_COMMENT_SEVERITY_BLOCKER, Category: provav1.CommentCategory_COMMENT_CATEGORY_VISUAL}))
	if err != nil {
		t.Fatal(err)
	}
	if c := blocker.Msg.GetComment(); c.GetSeverity() != provav1.CommentSeverity_COMMENT_SEVERITY_BLOCKER || c.GetCategory() != provav1.CommentCategory_COMMENT_CATEGORY_VISUAL {
		t.Fatalf("item: %v", c)
	}
	if _, err := rc.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: blocker.Msg.GetComment().GetId(), Body: "x",
		Severity: provav1.CommentSeverity_COMMENT_SEVERITY_MINOR})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("severity on a reply: %v", err)
	}
	got, _ := builder.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p1.GetId()}))
	if got.Msg.GetProof().GetOpenBlockerCount() != 1 {
		t.Fatalf("open blockers %d", got.Msg.GetProof().GetOpenBlockerCount())
	}
	if err := review(reviewer, p1.GetId(), approve); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approving with a blocker: %v", err)
	}
	// Reviewer agents never clear a review.
	if err := review(reviewer, p1.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent clearing: %v", err)
	}
	if err := review(reviewer, p1.GetId(), changes); err != nil {
		t.Fatal(err)
	}
	got, _ = builder.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p1.GetId()}))
	if r := got.Msg.GetProof().GetReview(); r.GetReviewer().GetKind() != provav1.AuthorKind_AUTHOR_KIND_AGENT || r.GetReviewer().GetId() != revAgent.ID.String() {
		t.Fatalf("review by %v", r.GetReviewer())
	}
	// Another reviewer agent does not overrule it.
	if err := review(both, p1.GetId(), approve); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second agent review: %v", err)
	}

	// Round 2; a client with both roles never reviews its own proof.
	p2 := create(both, p1.GetId())
	if p2.GetRound() != 2 {
		t.Fatalf("round %d, want 2", p2.GetRound())
	}
	if err := review(both, p2.GetId(), approve); code(err) != connect.CodePermissionDenied {
		t.Fatalf("self review: %v", err)
	}
	if err := review(reviewer, p2.GetId(), approve); err != nil {
		t.Fatal(err)
	}

	// Roles: the sponsor or a team owner changes them, at least one, known names only.
	ac := e.personAccess("a.test", alice)
	if _, err := ac.SetAgentRoles(ctx, connect.NewRequest(&provav1.SetAgentRolesRequest{Id: revAgent.ID.String()})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("no roles: %v", err)
	}
	if _, err := ac.SetAgentRoles(ctx, connect.NewRequest(&provav1.SetAgentRolesRequest{Id: revAgent.ID.String(), Roles: []string{"admin"}})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown role: %v", err)
	}
	if _, err := e.personAccess("a.test", bob).SetAgentRoles(ctx, connect.NewRequest(&provav1.SetAgentRolesRequest{Id: revAgent.ID.String(), Roles: []string{"builder"}})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("another member changing roles: %v", err)
	}
	set, err := ac.SetAgentRoles(ctx, connect.NewRequest(&provav1.SetAgentRolesRequest{Id: revAgent.ID.String(), Roles: []string{"reviewer", "builder"}}))
	if err != nil || len(set.Msg.GetAgent().GetRoles()) != 2 || set.Msg.GetAgent().GetRoles()[0] != "builder" {
		t.Fatalf("set roles: %v %v", set, err)
	}
	// It takes effect at once: the former reviewer-only client now builds.
	create(reviewer, "")
	list, err := ac.ListAgents(ctx, connect.NewRequest(&provav1.ListAgentsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list.Msg.GetAgents() {
		if a.GetId() == revAgent.ID.String() && !a.GetCanEdit() {
			t.Error("sponsor cannot edit their agent")
		}
	}
	// Another team's agent is not found.
	if _, err := e.personAccess("b.test", e.join(t, e.orgB, store.RoleOwner)).SetAgentRoles(ctx, connect.NewRequest(&provav1.SetAgentRolesRequest{Id: revAgent.ID.String(), Roles: []string{"builder"}})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team: %v", err)
	}
}
