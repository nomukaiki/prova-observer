package api_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

func (e *env) personComments(host string, p *person) provav1connect.CommentServiceClient {
	return provav1connect.NewCommentServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

func (e *env) agentComments(host, token string) provav1connect.CommentServiceClient {
	return provav1connect.NewCommentServiceClient(e.http(host, token), e.srv.URL+"/api")
}

// TestComments: people pin comments to points on screenshots; agents read every thread
// with its pin and screenshot, reply and resolve; open counts reach the proof; only authors
// edit; people delete any comment, agents only their own; other teams get not_found.
func TestComments(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice, bob := e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	proof := e.createProof(t, "a.test", alice.agent, "acme/comments"+e.suffix)
	shot := e.addScreenshot(t, alice.agent, proof.GetId(), 0)
	people, agent := e.personComments("a.test", bob), e.agentComments("a.test", alice.agent)

	pinned, err := people.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{
		ProofId: proof.GetId(), EvidenceId: shot.GetId(), Pin: &provav1.Pin{X: 0.25, Y: 0.75}, Body: "The button overlaps the label",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := people.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: proof.GetId(), Body: "Looks good overall"})); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]*provav1.AddCommentRequest{
		"empty body":        {ProofId: proof.GetId(), Body: "  "},
		"pin outside image": {ProofId: proof.GetId(), EvidenceId: shot.GetId(), Pin: &provav1.Pin{X: 1.5, Y: 0}, Body: "x"},
		"pin without image": {ProofId: proof.GetId(), Pin: &provav1.Pin{X: 0.5, Y: 0.5}, Body: "x"},
		"resolve on thread": {ProofId: proof.GetId(), Body: "x", Resolve: true},
	} {
		if _, err := people.AddComment(ctx, connect.NewRequest(bad)); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The agent reads both threads, with the pin and screenshot, and fixes the first.
	list, err := agent.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId(), OpenOnly: true}))
	if err != nil {
		t.Fatal(err)
	}
	c := list.Msg.GetComments()
	if len(c) != 2 || list.Msg.GetOpenCount() != 2 || c[0].GetNumber() != 1 || c[0].GetEvidenceId() != shot.GetId() || c[0].GetPin().GetX() != 0.25 || c[0].GetPin().GetY() != 0.75 || c[1].GetPin() != nil {
		t.Fatalf("threads: %v", c)
	}
	if c[0].GetCanDelete() || c[0].GetCanEdit() {
		t.Fatal("agent may delete or edit bob's comment")
	}
	reply, err := agent.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: pinned.Msg.GetComment().GetId(), Body: "Moved the button", Resolve: true}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.proofs("a.test", alice.agent).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: proof.GetId()}))
	if err != nil || got.Msg.GetProof().GetOpenCommentCount() != 1 {
		t.Fatalf("open count after resolving: %v %v", got, err)
	}
	list, err = people.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	first := list.Msg.GetComments()[0]
	if !first.GetResolved() || first.GetResolvedBy().GetKind() != provav1.AuthorKind_AUTHOR_KIND_AGENT || len(first.GetReplies()) != 1 || first.GetReplies()[0].GetBody() != "Moved the button" {
		t.Fatalf("resolved thread: %v", first)
	}
	if open, _ := agent.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId(), OpenOnly: true})); len(open.Msg.GetComments()) != 1 {
		t.Fatalf("open only: %v", open.Msg.GetComments())
	}
	// Reopening from a reply's id reopens its thread.
	if r, err := people.ResolveComment(ctx, connect.NewRequest(&provav1.ResolveCommentRequest{Id: reply.Msg.GetComment().GetId()})); err != nil || r.Msg.GetComment().GetResolved() {
		t.Fatalf("reopen: %v %v", r, err)
	}

	// Only the author edits: bob his thread, the agent its reply; not alice, who sponsors
	// the agent, nor the agent on bob's thread.
	alices := e.personComments("a.test", alice)
	threadID, replyID := pinned.Msg.GetComment().GetId(), reply.Msg.GetComment().GetId()
	if !pinned.Msg.GetComment().GetCanEdit() || pinned.Msg.GetComment().GetEditTime() != nil {
		t.Fatalf("new comment: %v", pinned.Msg.GetComment())
	}
	edited, err := people.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: threadID, Body: " The button overlaps the title "}))
	if err != nil || edited.Msg.GetComment().GetBody() != "The button overlaps the title" || edited.Msg.GetComment().GetEditTime() == nil {
		t.Fatalf("author editing: %v %v", edited, err)
	}
	if _, err := agent.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: replyID, Body: "Moved the button left"})); err != nil {
		t.Fatalf("agent editing its reply: %v", err)
	}
	for name, try := range map[string]func() error{
		"alice editing bob's thread": func() error {
			_, err := alices.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: threadID, Body: "x"}))
			return err
		},
		"alice editing her agent's reply": func() error {
			_, err := alices.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: replyID, Body: "x"}))
			return err
		},
		"agent editing bob's thread": func() error {
			_, err := agent.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: threadID, Body: "x"}))
			return err
		},
		"agent deleting bob's thread": func() error {
			_, err := agent.DeleteComment(ctx, connect.NewRequest(&provav1.DeleteCommentRequest{Id: threadID}))
			return err
		},
	} {
		if err := try(); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := people.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: threadID, Body: "  "})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("editing to empty: %v", err)
	}
	list, _ = alices.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId()}))
	if th := list.Msg.GetComments()[0]; th.GetBody() != "The button overlaps the title" || th.GetEditTime() == nil || th.GetCanEdit() || !th.GetCanDelete() ||
		th.GetReplies()[0].GetBody() != "Moved the button left" || th.GetReplies()[0].GetEditTime() == nil || th.GetReplies()[0].GetCanEdit() {
		t.Fatalf("edited thread as alice sees it: %v", th)
	}

	// Any person deletes any comment: bob deletes alice's agent's reply.
	if _, err := people.DeleteComment(ctx, connect.NewRequest(&provav1.DeleteCommentRequest{Id: replyID})); err != nil {
		t.Fatalf("bob deleting the agent's reply: %v", err)
	}

	// Deleting the screenshot keeps the thread as a comment on the whole proof.
	if _, err := e.evidence("a.test", alice.agent).DeleteEvidence(ctx, connect.NewRequest(&provav1.DeleteEvidenceRequest{Id: shot.GetId()})); err != nil {
		t.Fatal(err)
	}
	list, _ = people.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId()}))
	if th := list.Msg.GetComments()[0]; th.GetEvidenceId() != "" || th.GetPin() != nil {
		t.Fatalf("thread after deleting its screenshot: %v", th)
	}

	// Other teams see nothing.
	other := e.join(t, e.orgB, store.RoleOwner)
	oc := e.personComments("b.test", other)
	if _, err := oc.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team listing: %v", err)
	}
	if _, err := oc.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: first.GetId(), Body: "x"})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team replying: %v", err)
	}
	if _, err := oc.ResolveComment(ctx, connect.NewRequest(&provav1.ResolveCommentRequest{Id: first.GetId(), Resolved: true})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team resolving: %v", err)
	}
	if _, err := oc.EditComment(ctx, connect.NewRequest(&provav1.EditCommentRequest{Id: first.GetId(), Body: "x"})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team editing: %v", err)
	}
	if _, err := oc.DeleteComment(ctx, connect.NewRequest(&provav1.DeleteCommentRequest{Id: first.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team deleting: %v", err)
	}
}

// TestCommentsFollowAppAccess: comments on a restricted app's proofs are not_found to
// people outside it and to their agents; viewers comment (ADR 0018, 0023).
func TestCommentsFollowAppAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice, bob := e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	secret := "Secret" + e.suffix
	created, err := e.personApps("a.test", alice).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: secret}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Hidden", App: secret}))
	if err != nil {
		t.Fatal(err)
	}
	id := res.Msg.GetProof().GetId()
	thread, err := e.personComments("a.test", alice).AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: id, Body: "Check spacing"}))
	if err != nil {
		t.Fatal(err)
	}
	app := created.Msg.GetApplication()
	if _, err := e.personApps("a.test", alice).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true})); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]provav1connect.CommentServiceClient{"bob": e.personComments("a.test", bob), "bob's agent": e.agentComments("a.test", bob.agent)} {
		if _, err := c.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: id})); code(err) != connect.CodeNotFound {
			t.Errorf("%s listing: %v", name, err)
		}
		if _, err := c.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: thread.Msg.GetComment().GetId(), Body: "x"})); code(err) != connect.CodeNotFound {
			t.Errorf("%s replying: %v", name, err)
		}
	}
	if _, err := e.personApps("a.test", alice).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true,
		Members: []*provav1.ApplicationMember{{UserId: alice.id.String(), Role: "editor"}, {UserId: bob.id.String(), Role: "viewer"}}})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.agentComments("a.test", bob.agent).AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: thread.Msg.GetComment().GetId(), Body: "Fixed", Resolve: true})); err != nil {
		t.Fatalf("viewer's agent replying: %v", err)
	}
}
