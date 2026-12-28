package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/setup"
)

// Builder and reviewer agents (ADR 0043). One MCP server serves both: each MCP client has
// roles, tools/list shows only the tools of its roles, and the API refuses the rest. A
// client never reviews a proof it created.

const (
	roleBuilder  = "builder"
	roleReviewer = "reviewer"
)

// Tools and prompts only one role sees; the rest are for both.
var (
	builderTools = []string{"create_proof", "update_proof", "set_proof_status", "add_evidence", "start_upload", "set_video_markers", "set_video_captions",
		"get_upload_status", "link_pull_request", "connect_repository", "wait_for_review", "record_regression"}
	builderPrompts = []string{"prove_change", "address_rejection", "address_comments"}
	reviewerTools  = []string{"review_proof", "list_review_queue"}
	reviewerPrompt = []string{"review_proof"}
)

// hasRole reports whether roles allow role; nil roles (an API that does not say) allow all,
// and the API still refuses what the client may not do.
func hasRole(roles []string, role string) bool { return roles == nil || slices.Contains(roles, role) }

// limitToRoles removes the tools and prompts of roles the client does not have.
func limitToRoles(srv *mcp.Server, roles []string) {
	if !hasRole(roles, roleBuilder) {
		srv.RemoveTools(builderTools...)
		srv.RemovePrompts(builderPrompts...)
	}
	if !hasRole(roles, roleReviewer) {
		srv.RemoveTools(reviewerTools...)
		srv.RemovePrompts(reviewerPrompt...)
	}
}

const reviewerInstructions = `You review proofs other agents built: you are the quality gate for the change's behaviour, user experience and design. You never review a proof your own MCP client created.
Review loop: list_review_queue (or list_proofs with review "none" and the repository, pull request or app you were given) -> get_proof (steps, expected and actual results, evidence) -> view_evidence on each screenshot to look at it yourself, zooming into a region where detail matters -> review_proof.
Judge what the evidence shows, not what the proof says: does every step do what it claims, is the flow complete, is the copy clear, is the layout aligned and consistent, is it accessible? Name each problem as an item with a severity (blocker: must be fixed before approval; major: should be fixed in this change; minor: worth fixing) and a category (flow, visual, copy, accessibility, other), pinned to the screenshot spot (x, y) or video stretch (from_seconds, to_seconds) it is about.
Verdicts: approved only when nothing blocks the change (an approval is refused while blocker threads are open); changes_requested when the code must change; rejected when the proof does not show the change works. round tells you how many times this change has been proven: past round 3, prefer listing what is left and letting a person decide over another round of minor items.
Review lanes: when the proof's app has lanes (proof.lanes, list_review_lanes), you review in a lane: read its brief with get_review_lane and follow it, judge only that lane's criteria, and pass lane to review_proof (and criterion on each item). The proof gets its verdict once every required lane is settled; a lane with sign_off "person" also waits for a person to confirm your verdict.`

const builderReviewInstructions = `When the app has review lanes (list_review_lanes), read their criteria before you prove the change and cover them in the evidence. When another agent reviews your proofs, call wait_for_review after set_proof_status to learn the verdict. Fix blocker items first, then major, then minor; resolve each thread you addressed and answer with a new proof that supersedes the reviewed one.`

func instructionsFor(roles []string) string {
	var b strings.Builder
	if hasRole(roles, roleBuilder) {
		b.WriteString(instructions)
		b.WriteString("\n")
		b.WriteString(builderReviewInstructions)
	} else {
		b.WriteString("Prova stores proofs that a change works: a test scenario (steps, expected and actual result, pass/fail) with evidence such as screenshots, videos, HTTP exchanges and logs, linked to the pull request it verifies.")
	}
	if hasRole(roles, roleReviewer) {
		b.WriteString("\n")
		b.WriteString(reviewerInstructions)
	}
	return b.String()
}

// --- review_proof ---

type ReviewItemIn struct {
	Body        string   `json:"body" jsonschema:"what is wrong and what good looks like, in Markdown"`
	Severity    string   `json:"severity" jsonschema:"blocker (must be fixed before approval), major (should be fixed in this change) or minor (worth fixing)"`
	Category    string   `json:"category" jsonschema:"flow, visual, copy, accessibility or other"`
	EvidenceID  string   `json:"evidence_id,omitempty" jsonschema:"the screenshot or video the item is about (from get_proof)"`
	X           *float64 `json:"x,omitempty" jsonschema:"with evidence_id: the spot, as a fraction of the image width from the left (0 to 1)"`
	Y           *float64 `json:"y,omitempty" jsonschema:"with evidence_id: the spot, as a fraction of the image height from the top (0 to 1)"`
	FromSeconds *float64 `json:"from_seconds,omitempty" jsonschema:"with a video: where the stretch the item is about starts, in seconds"`
	ToSeconds   *float64 `json:"to_seconds,omitempty" jsonschema:"with from_seconds: where it ends, in seconds"`
	Criterion   string   `json:"criterion,omitempty" jsonschema:"with a lane: the id of the lane's criterion the item is about (from get_review_lane)"`
}

type ReviewProofIn struct {
	ProofID string         `json:"proof_id" jsonschema:"the proof to review"`
	Verdict string         `json:"verdict" jsonschema:"approved, changes_requested (the code must change) or rejected (the proof does not show the change works)"`
	Note    string         `json:"note,omitempty" jsonschema:"the overall verdict in a sentence or two, for the builder and for people"`
	Items   []ReviewItemIn `json:"items,omitempty" jsonschema:"each problem found, as a comment thread with severity and category; required for changes_requested and rejected unless note says it all"`
	Lane    string         `json:"lane,omitempty" jsonschema:"the review lane you review in (its id or name, from list_review_lanes); required when the proof's app has lanes"`
}

type ReviewProofOut struct {
	Proof    proofView `json:"proof"`
	Items    []string  `json:"item_ids,omitempty"`
	NextStep string    `json:"next_step"`
}

var severities = map[string]provav1.CommentSeverity{
	"blocker": provav1.CommentSeverity_COMMENT_SEVERITY_BLOCKER, "major": provav1.CommentSeverity_COMMENT_SEVERITY_MAJOR,
	"minor": provav1.CommentSeverity_COMMENT_SEVERITY_MINOR,
}

var categories = map[string]provav1.CommentCategory{
	"flow": provav1.CommentCategory_COMMENT_CATEGORY_FLOW, "visual": provav1.CommentCategory_COMMENT_CATEGORY_VISUAL,
	"copy": provav1.CommentCategory_COMMENT_CATEGORY_COPY, "accessibility": provav1.CommentCategory_COMMENT_CATEGORY_ACCESSIBILITY,
	"other": provav1.CommentCategory_COMMENT_CATEGORY_OTHER,
}

var verdicts = map[string]provav1.ReviewVerdict{
	"approved": provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED, "changes_requested": provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED,
	"rejected": provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED,
}

// commentRequest builds the comment for a review item.
func (it ReviewItemIn) commentRequest(proofID string) (*provav1.AddCommentRequest, error) {
	sev, ok := severities[strings.ToLower(it.Severity)]
	if !ok {
		return nil, errors.New("severity must be blocker, major or minor")
	}
	cat, ok := categories[strings.ToLower(it.Category)]
	if !ok {
		return nil, errors.New("category must be flow, visual, copy, accessibility or other")
	}
	if strings.TrimSpace(it.Body) == "" {
		return nil, errors.New("body is required")
	}
	req := &provav1.AddCommentRequest{ProofId: proofID, Body: it.Body, EvidenceId: it.EvidenceID, Severity: sev, Category: cat, Criterion: it.Criterion}
	pin, tr, err := placement(it.X, it.Y, it.FromSeconds, it.ToSeconds)
	if err != nil {
		return nil, err
	}
	req.Pin, req.TimeRange = pin, tr
	return req, nil
}

// placement turns x, y and from/to seconds into a pin and a time range.
func placement(x, y, from, to *float64) (*provav1.Pin, *provav1.TimeRange, error) {
	var pin *provav1.Pin
	switch {
	case x != nil && y != nil:
		pin = &provav1.Pin{X: *x, Y: *y}
	case x != nil || y != nil:
		return nil, nil, errors.New("give both x and y, or neither")
	}
	var tr *provav1.TimeRange
	if from != nil {
		end := *from
		if to != nil {
			end = *to
		}
		tr = &provav1.TimeRange{StartMs: int64(*from*1000 + 0.5), EndMs: int64(end*1000 + 0.5)}
	} else if to != nil {
		return nil, nil, errors.New("to_seconds needs from_seconds")
	}
	return pin, tr, nil
}

// --- wait_for_review ---

type WaitIn struct {
	ProofID        string `json:"proof_id" jsonschema:"the proof you built and set the status of"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"how long to wait for a verdict, 5 to 50 seconds (default 45); call again to keep waiting"`
}

type WaitOut struct {
	// State is "reviewed", "superseded" (a newer proof replaces it) or "waiting".
	State    string    `json:"state"`
	Proof    proofView `json:"proof"`
	Waited   int       `json:"waited_seconds"`
	NextStep string    `json:"next_step"`
}

// pollEvery is how often wait_for_review reads the proof.
var pollEvery = 3 * time.Second

func waitForReview(ctx context.Context, c *apiClient, in WaitIn) (WaitOut, error) {
	timeout := in.TimeoutSeconds
	switch {
	case timeout == 0:
		timeout = 45
	case timeout < 5:
		timeout = 5
	case timeout > 50:
		timeout = 50
	}
	start := time.Now()
	deadline := start.Add(time.Duration(timeout) * time.Second)
	for {
		res, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: in.ProofID}))
		if err != nil {
			return WaitOut{}, apiErr(err)
		}
		p := res.Msg.GetProof()
		out := WaitOut{Proof: viewProof(p), Waited: int(time.Since(start).Seconds())}
		switch {
		case len(p.GetSupersededBy()) > 0:
			out.State = "superseded"
			out.NextStep = fmt.Sprintf("A newer proof replaces this one: wait for %s instead.", p.GetSupersededBy()[len(p.GetSupersededBy())-1].GetId())
			return out, nil
		case p.GetReview() != nil:
			out.State = "reviewed"
			out.NextStep = reviewedNextStep(p)
			return out, nil
		}
		if !time.Now().Add(pollEvery).Before(deadline) {
			out.State = "waiting"
			who := ""
			if w := waitingFor(p); len(w) > 0 {
				who = " The proof waits for " + strings.Join(w, " and ") + "."
			}
			out.NextStep = "No verdict yet." + who + " Call wait_for_review again to keep waiting, or carry on with other work and check later with get_proof."
			if p.GetStatus() == provav1.ProofStatus_PROOF_STATUS_DRAFT {
				out.NextStep = "The proof is still a draft, so reviewers skip it: set its status with set_proof_status first, then wait."
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return WaitOut{}, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

func reviewedNextStep(p *provav1.Proof) string {
	if s := sentBackNextStep(p); s != "" {
		return s
	}
	if p.GetReview().GetVerdict() == provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED {
		if p.GetWithoutRepository() {
			return "Approved: this change is finished. Tell the user, and address any open minor items if they are quick."
		}
		return "Approved. Follow the pull request workflow (get_workflow) for what happens next, and address any open minor items if they are quick."
	}
	return "Reviewed; read review.note."
}

func addReviewTools(srv *mcp.Server, c *apiClient, o fetchOptions) {
	mcp.AddTool(srv, &mcp.Tool{Name: "review_proof", Title: "Review proof",
		Description: "Give your verdict on a proof another agent built: approved, changes_requested or rejected, with a short note and one item per problem found (severity blocker, major or minor; category flow, visual, copy, accessibility or other; pinned to a screenshot spot or video stretch when it is about one). When the proof's app has review lanes, give lane (and a criterion per item): your verdict counts in that lane, and the proof gets its own once every required lane is settled. Look at the evidence with view_evidence first. Approval is refused while blocker items are open; you never review a proof your own MCP client created, and a reviewed proof is final until a person clears it. When people are asked to review the proof, your approval is recorded but the proof still waits for them (waiting_for).",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ReviewProofIn) (*mcp.CallToolResult, ReviewProofOut, error) {
		v, ok := verdicts[strings.ToLower(in.Verdict)]
		if !ok {
			return nil, ReviewProofOut{}, errors.New("verdict must be approved, changes_requested or rejected")
		}
		laneID, err := resolveLane(ctx, c, in.ProofID, in.Lane)
		if err != nil {
			return nil, ReviewProofOut{}, err
		}
		reqs := make([]*provav1.AddCommentRequest, 0, len(in.Items))
		for i, it := range in.Items {
			r, err := it.commentRequest(in.ProofID)
			if err != nil {
				return nil, ReviewProofOut{}, fmt.Errorf("items[%d]: %w", i, err)
			}
			if r.Criterion != "" && laneID == "" {
				return nil, ReviewProofOut{}, fmt.Errorf("items[%d] names a criterion: give the lane too", i)
			}
			r.LaneId = laneID
			if v == provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED && r.GetSeverity() == provav1.CommentSeverity_COMMENT_SEVERITY_BLOCKER {
				return nil, ReviewProofOut{}, fmt.Errorf("items[%d] is a blocker: request changes instead of approving", i)
			}
			reqs = append(reqs, r)
		}
		if v != provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED && len(reqs) == 0 && strings.TrimSpace(in.Note) == "" {
			return nil, ReviewProofOut{}, errors.New("say what is wrong: add items (or at least a note) when requesting changes or rejecting")
		}
		out := ReviewProofOut{}
		for i, r := range reqs {
			res, err := c.comments.AddComment(ctx, connect.NewRequest(r))
			if err != nil {
				if i == 0 {
					return nil, ReviewProofOut{}, apiErr(err)
				}
				return nil, ReviewProofOut{}, fmt.Errorf("items[%d]: %w (items before it were added as comments; the proof is not reviewed yet)", i, apiErr(err))
			}
			out.Items = append(out.Items, res.Msg.GetComment().GetId())
		}
		res, err := c.proofs.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: in.ProofID, Verdict: v, Note: in.Note, LaneId: laneID}))
		if err != nil {
			if len(out.Items) > 0 {
				return nil, ReviewProofOut{}, fmt.Errorf("%w (the %d items were added as comments; the proof is not reviewed yet)", apiErr(err), len(out.Items))
			}
			return nil, ReviewProofOut{}, apiErr(err)
		}
		out.Proof = viewProof(res.Msg.GetProof())
		waits := waitingFor(res.Msg.GetProof())
		switch {
		case res.Msg.GetProof().GetReview() == nil && len(waits) > 0:
			out.NextStep = "Your verdict is recorded. The proof is approved once " + strings.Join(waits, " and ") + " approved it too."
		case laneID != "" && res.Msg.GetProof().GetReview() == nil:
			out.NextStep = "Your verdict is recorded in the lane. The proof gets its own verdict once every required lane is settled (see lanes)."
		case v == provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED:
			out.NextStep = "Approved. The builder and the people on the pull request see your verdict."
		default:
			out.NextStep = "Sent back. The builder answers with a new proof that supersedes this one: find it with list_proofs (review none) and review it the same way, checking first that your items were addressed (list_comments with include_resolved)."
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "wait_for_review", Title: "Wait for review",
		Description: "Wait up to 50 seconds for a reviewer's verdict on a proof you built (after set_proof_status). Returns state reviewed (with the review, the open items and what to do next), superseded, or waiting (call again to keep waiting).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in WaitIn) (*mcp.CallToolResult, WaitOut, error) {
		out, err := waitForReview(ctx, c, in)
		return nil, out, err
	})

	addLaneTools(srv, c)
	addPeopleTools(srv, c)
	addViewEvidence(srv, c, o)
	srv.AddPrompt(&mcp.Prompt{Name: "review_proof", Title: "Review a proof",
		Description: "Review a Prova proof another agent built, as the quality gate for behaviour, user experience and design.",
		Arguments: []*mcp.PromptArgument{{Name: "target", Description: "a proof id or url, a pull request url, or an app name; empty reviews every proof waiting", Required: false},
			{Name: "lane", Description: "the review lane to review in, by name, when the app has lanes", Required: false}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Description: "Review a Prova proof", Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: setup.ReviewPrompt(req.Params.Arguments["target"], req.Params.Arguments["lane"])}},
		}}, nil
	})
}
