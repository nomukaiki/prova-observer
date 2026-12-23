package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Asking people to review (ADR 0056). Agents name people for the user they act for; they never
// take anyone off a proof and never see an e-mail address.

type RequestReviewIn struct {
	ProofID   string   `json:"proof_id" jsonschema:"the proof to review"`
	Reviewers []string `json:"reviewers" jsonschema:"who to ask: a name, e-mail address or id from list_reviewers, or 'me' for the user you act for"`
}

type RequestReviewOut struct {
	Proof    proofView `json:"proof"`
	NextStep string    `json:"next_step"`
}

type ListReviewersIn struct {
	App string `json:"app,omitempty" jsonschema:"the application (id or name); leave empty for proofs without one"`
}

type personView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Reviewer is asked on every proof of the application; Owner is when it has no reviewers.
	Reviewer bool `json:"reviewer,omitempty"`
	Owner    bool `json:"owner,omitempty"`
}

type ListReviewersOut struct {
	People []personView `json:"people"`
}

// waitingFor names who a proof still needs a review from, one entry for each review: "Ana",
// or "Bob or Carla" when either is enough.
func waitingFor(p *provav1.Proof) []string {
	var out, one []string
	for _, r := range p.GetReviewers() {
		switch name := r.GetReviewer().GetDisplayName(); {
		case r.GetWaiting() && r.GetAnyOf():
			one = append(one, name)
		case r.GetWaiting():
			out = append(out, name)
		}
	}
	if len(one) > 0 {
		out = append(out, strings.Join(one, " or "))
	}
	return out
}

// reviewedBy reports whether the caller already gave a verdict on the whole proof.
func reviewedBy(p *provav1.Proof, id string) bool {
	return slices.ContainsFunc(p.GetReviewers(), func(r *provav1.ProofReviewer) bool {
		return r.GetReview() != nil && r.GetReviewer().GetId() == id
	})
}

func addPeopleTools(srv *mcp.Server, c *apiClient) {
	mcp.AddTool(srv, &mcp.Tool{Name: "request_review", Title: "Request review",
		Description: "Ask people in the team to review a proof, when the user asks for someone in particular. Each person asked by name must approve before the proof is approved. They see it under \"Waiting for you\" in Prova, and in the application's Slack channels where those are set up. Reviewers of the application are asked on every proof without this. Only a person can take someone off a proof.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RequestReviewIn) (*mcp.CallToolResult, RequestReviewOut, error) {
		if len(in.Reviewers) == 0 {
			return nil, RequestReviewOut{}, errors.New("reviewers is required: who to ask")
		}
		res, err := c.proofs.RequestReview(ctx, connect.NewRequest(&provav1.RequestReviewRequest{Id: in.ProofID, Reviewers: in.Reviewers}))
		if err != nil {
			return nil, RequestReviewOut{}, apiErr(err)
		}
		p := res.Msg.GetProof()
		out := RequestReviewOut{Proof: viewProof(p)}
		switch w := waitingFor(p); {
		case p.GetStatus() == provav1.ProofStatus_PROOF_STATUS_DRAFT:
			out.NextStep = "They are asked once the proof is finished: set its status with set_proof_status."
		case len(w) > 0:
			out.NextStep = "The proof waits for " + strings.Join(w, " and ") + ". Give the user the proof's url to pass on."
		default:
			out.NextStep = "Everyone asked has already reviewed it."
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_reviewers", Title: "List reviewers",
		Description: "List the people who can review an application's proofs, with their ids for request_review and create_proof's reviewers. reviewer marks who is asked on every proof of the application, owner who looks after it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListReviewersIn) (*mcp.CallToolResult, ListReviewersOut, error) {
		res, err := c.apps.ListReviewers(ctx, connect.NewRequest(&provav1.ListReviewersRequest{Application: in.App}))
		if err != nil {
			return nil, ListReviewersOut{}, apiErr(err)
		}
		out := ListReviewersOut{People: []personView{}}
		for _, p := range res.Msg.GetPeople() {
			if p.GetCanReview() {
				out.People = append(out.People, personView{ID: p.GetUserId(), Name: p.GetName(), Reviewer: p.GetReviewer(), Owner: p.GetOwner()})
			}
		}
		return nil, out, nil
	})
}
