package api_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/experts"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

func (e *env) personLanes(host string, p *person) provav1connect.ReviewLaneServiceClient {
	return provav1connect.NewReviewLaneServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

func (e *env) agentLanes(host, token string) provav1connect.ReviewLaneServiceClient {
	return provav1connect.NewReviewLaneServiceClient(e.http(host, token), e.srv.URL+"/api")
}

// localExperts installs packages from this repository's experts/ directory instead of GitHub.
func localExperts(o *api.Options) {
	o.FetchExpert = func(_ context.Context, l experts.Location) (experts.Fetched, error) {
		pkg, err := experts.Load(os.DirFS("../../experts/" + strings.TrimPrefix(l.Dir, "experts/")))
		return experts.Fetched{Package: pkg, Location: l, Commit: "abc123"}, err
	}
}

// TestReviewLanes (ADR 0044): people define lanes and install experts; agents read them;
// a proof gets one verdict per lane and its own once the required lanes settle; person
// sign-off, reviewer lists, lane blockers and lane comments.
func TestReviewLanes(t *testing.T) {
	e := setup(t, localExperts)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	app := "Shop" + e.suffix
	if _, err := e.personApps("a.test", alice).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: app})); err != nil {
		t.Fatal(err)
	}
	lanes := e.personLanes("a.test", alice)
	revTok, revAgent := e.mintAgent(t, e.orgA, alice.id, "Codex", "reviewer")
	rev2Tok, _ := e.mintAgent(t, e.orgA, alice.id, "Gemini", "reviewer")
	builderTok, builderAgent := e.mintAgent(t, e.orgA, alice.id, "Claude Code", "builder")

	// A lane typed in by a person: checked, then saved.
	design := &provav1.ReviewLane{ApplicationId: app, Name: "Design", Required: true, Instructions: "Follow the design system.",
		Criteria:    []*provav1.ReviewCriterion{{Id: "spacing", Title: "Spacing on the 8 px grid", Severity: provav1.CommentSeverity_COMMENT_SEVERITY_MINOR}},
		ReviewerIds: []string{revAgent.ID.String()}}
	bad := &provav1.ReviewLane{ApplicationId: app, Name: "X", Criteria: []*provav1.ReviewCriterion{{Id: "a b", Title: "t"}}}
	if _, err := lanes.SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: bad})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad criterion: %v", err)
	}
	notReviewer := &provav1.ReviewLane{ApplicationId: app, Name: "Y", ReviewerIds: []string{builderAgent.ID.String()}}
	if _, err := lanes.SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: notReviewer})); code(err) != connect.CodeInvalidArgument {
		t.Fatal("a builder became a lane reviewer")
	}
	saved, err := lanes.SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: design}))
	if err != nil {
		t.Fatal(err)
	}
	designID := saved.Msg.GetLane().GetId()
	if _, err := lanes.SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: design})); code(err) != connect.CodeAlreadyExists {
		t.Fatalf("same name: %v", err)
	}
	// Agents read lanes but never change them.
	if _, err := e.agentLanes("a.test", revTok).SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: design})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent saving: %v", err)
	}

	// An expert from a package: preview, install (privacy: required, a person confirms).
	pv, err := lanes.PreviewExpert(ctx, connect.NewRequest(&provav1.PreviewExpertRequest{Location: "github.com/nomukaiki/prova-observer/experts/privacy@main"}))
	if err != nil || pv.Msg.GetLane().GetSignOff() != "person" || len(pv.Msg.GetEvidence()) != 4 {
		t.Fatalf("preview: %v %v", pv, err)
	}
	if _, err := lanes.PreviewExpert(ctx, connect.NewRequest(&provav1.PreviewExpertRequest{Location: "https://example.com/x"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("non-GitHub location: %v", err)
	}
	inst, err := lanes.InstallExpert(ctx, connect.NewRequest(&provav1.InstallExpertRequest{Application: app, Location: "github.com/nomukaiki/prova-observer/experts/privacy@main"}))
	if err != nil {
		t.Fatal(err)
	}
	privacy := inst.Msg.GetLane()
	if src := privacy.GetSource(); src.GetName() != "privacy" || src.GetRef() != "abc123" || !strings.HasPrefix(src.GetDigest(), "sha256:") || privacy.GetName() != "Privacy" {
		t.Fatalf("installed: %v", privacy)
	}
	// ux-copy is optional: it never holds the proof up.
	if _, err := lanes.InstallExpert(ctx, connect.NewRequest(&provav1.InstallExpertRequest{Application: app, Location: "github.com/nomukaiki/prova-observer/experts/ux-copy"})); err != nil {
		t.Fatal(err)
	}
	// Editing an installed lane marks it changed from the package.
	privacy.Instructions += "\nOur DPO is on #privacy."
	ed, err := lanes.SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: privacy}))
	if err != nil || !ed.Msg.GetLane().GetSource().GetModified() {
		t.Fatalf("edit installed: %v %v", ed, err)
	}
	list, err := e.agentLanes("a.test", revTok).ListReviewLanes(ctx, connect.NewRequest(&provav1.ListReviewLanesRequest{Application: app}))
	if err != nil || len(list.Msg.GetLanes()) != 3 || list.Msg.GetLanes()[0].GetName() != "Design" {
		t.Fatalf("list: %v %v", list, err)
	}

	// A proof of the app.
	pc, err := e.proofs("a.test", builderTok).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Checkout", App: app, Status: provav1.ProofStatus_PROOF_STATUS_PASSED}))
	if err != nil {
		t.Fatal(err)
	}
	id := pc.Msg.GetProof().GetId()
	review := func(token string, lane string, v provav1.ReviewVerdict) error {
		_, err := e.proofs("a.test", token).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, LaneId: lane, Verdict: v, Note: "n"}))
		return err
	}
	personReview := func(lane string, v provav1.ReviewVerdict) error {
		_, err := e.personProofs("a.test", alice).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, LaneId: lane, Verdict: v}))
		return err
	}
	get := func() *provav1.Proof {
		g, err := e.proofs("a.test", builderTok).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		return g.Msg.GetProof()
	}
	const approve, changes = provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED, provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED

	// Agents must name a lane; only the lane's listed reviewers review in it.
	if err := review(revTok, "", approve); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("agent without lane: %v", err)
	}
	if err := review(rev2Tok, designID, approve); code(err) != connect.CodePermissionDenied {
		t.Fatalf("unlisted reviewer: %v", err)
	}
	// A blocker from the Design lane holds that lane's approval up.
	cm, err := e.agentComments("a.test", revTok).AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: id, Body: "Off grid",
		Severity: provav1.CommentSeverity_COMMENT_SEVERITY_BLOCKER, LaneId: designID, Criterion: "spacing"}))
	if err != nil || cm.Msg.GetComment().GetLaneId() != designID || cm.Msg.GetComment().GetCriterion() != "spacing" {
		t.Fatalf("lane comment: %v %v", cm, err)
	}
	if _, err := e.agentComments("a.test", revTok).AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: id, Body: "x", LaneId: designID, Criterion: "nope"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown criterion: %v", err)
	}
	if err := review(revTok, designID, approve); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approve with lane blocker: %v", err)
	}
	if _, err := e.agentComments("a.test", revTok).ResolveComment(ctx, connect.NewRequest(&provav1.ResolveCommentRequest{Id: cm.Msg.GetComment().GetId(), Resolved: true})); err != nil {
		t.Fatal(err)
	}
	if err := review(revTok, designID, approve); err != nil {
		t.Fatal(err)
	}
	if err := review(revTok, designID, changes); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second agent verdict in a lane: %v", err)
	}
	// Privacy needs a person: the agent's approval waits for sign-off.
	if err := review(rev2Tok, privacy.GetId(), approve); err != nil {
		t.Fatal(err)
	}
	p := get()
	if p.GetReview() != nil {
		t.Fatalf("proof reviewed before sign-off: %v", p.GetReview())
	}
	states := map[string]string{}
	for _, l := range p.GetLanes() {
		states[l.GetName()] = l.GetState()
	}
	if states["Design"] != "approved" || states["Privacy"] != "awaiting_sign_off" || states["UX copy"] != "waiting" {
		t.Fatalf("lane states %v", states)
	}
	// The person confirms; every required lane approved, so the proof is approved (UX copy
	// is optional and still waiting).
	if err := personReview(privacy.GetId(), approve); err != nil {
		t.Fatal(err)
	}
	p = get()
	if p.GetReview().GetVerdict() != approve || !strings.Contains(p.GetReview().GetNote(), "Privacy: approved by") {
		t.Fatalf("proof verdict: %v", p.GetReview())
	}
	// The proof is settled: lanes no longer change.
	if err := review(rev2Tok, list.Msg.GetLanes()[2].GetId(), approve); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("lane review after the verdict: %v", err)
	}

	// Round 2 (a new proof): a required lane sending it back settles it at once.
	pc2, err := e.proofs("a.test", builderTok).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Checkout 2", App: app, Status: provav1.ProofStatus_PROOF_STATUS_PASSED}))
	if err != nil {
		t.Fatal(err)
	}
	id = pc2.Msg.GetProof().GetId()
	if err := review(revTok, designID, changes); err != nil {
		t.Fatal(err)
	}
	if got := get().GetReview().GetVerdict(); got != changes {
		t.Fatalf("round 2 verdict %v", got)
	}

	// Deleting a lane; another team never sees it.
	if _, err := e.personLanes("b.test", e.join(t, e.orgB, store.RoleOwner)).GetReviewLane(ctx, connect.NewRequest(&provav1.GetReviewLaneRequest{Id: designID})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team: %v", err)
	}
	if _, err := lanes.DeleteReviewLane(ctx, connect.NewRequest(&provav1.DeleteReviewLaneRequest{Id: designID})); err != nil {
		t.Fatal(err)
	}
}
