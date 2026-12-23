package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Review lanes (ADR 0044): an app's own kinds of review. Everyone reads them, so builders
// know what will be checked and reviewers fetch their brief; reviewers give a verdict per
// lane with review_proof.

type criterionView struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Category    string `json:"category,omitempty"`
}

type laneView struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Required    bool            `json:"required"`
	SignOff     string          `json:"sign_off"`
	Criteria    []criterionView `json:"criteria,omitempty"`
	// Reviewers lists the reviewer clients that may review in the lane; empty means any.
	Reviewers []string `json:"reviewer_ids,omitempty"`
	// Expert is the review expert package it was installed from, as name@version.
	Expert       string `json:"expert,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

func viewLane(l *provav1.ReviewLane, full bool) laneView {
	v := laneView{ID: l.GetId(), Name: l.GetName(), Description: l.GetDescription(), Required: l.GetRequired(), SignOff: l.GetSignOff(),
		Reviewers: l.GetReviewerIds()}
	for _, c := range l.GetCriteria() {
		v.Criteria = append(v.Criteria, criterionView{ID: c.GetId(), Title: c.GetTitle(), Description: c.GetDescription(),
			Severity: enumName(c.GetSeverity().String(), "COMMENT_SEVERITY_"), Category: enumName(c.GetCategory().String(), "COMMENT_CATEGORY_")})
	}
	if src := l.GetSource(); src != nil {
		v.Expert = src.GetName() + "@" + src.GetVersion()
	}
	if full {
		v.Instructions = l.GetInstructions()
	}
	return v
}

// resolveLane turns a lane id or name into the id of a lane of the proof's app; "" stays "".
func resolveLane(ctx context.Context, c *apiClient, proofID, lane string) (string, error) {
	lane = strings.TrimSpace(lane)
	if lane == "" {
		return "", nil
	}
	if _, err := uuid.Parse(lane); err == nil {
		return lane, nil
	}
	res, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: proofID}))
	if err != nil {
		return "", apiErr(err)
	}
	var names []string
	for _, l := range res.Msg.GetProof().GetLanes() {
		if strings.EqualFold(l.GetName(), lane) {
			return l.GetLaneId(), nil
		}
		names = append(names, l.GetName())
	}
	if len(names) == 0 {
		return "", fmt.Errorf("the proof's app has no review lanes: leave lane out")
	}
	return "", fmt.Errorf("no lane %q on the proof's app; its lanes are %s", lane, strings.Join(names, ", "))
}

type ListLanesIn struct {
	App     string `json:"app,omitempty" jsonschema:"the app's name or id"`
	ProofID string `json:"proof_id,omitempty" jsonschema:"or a proof: lists the lanes of its app"`
}

type ListLanesOut struct {
	App   string     `json:"app"`
	Lanes []laneView `json:"lanes"`
}

type GetLaneIn struct {
	LaneID string `json:"lane_id" jsonschema:"the lane's id, from list_review_lanes or a proof's lanes"`
}

type QueueIn struct {
	App   string `json:"app,omitempty" jsonschema:"only proofs of this app"`
	Lane  string `json:"lane,omitempty" jsonschema:"only this lane (its name), when you review in one"`
	Limit int    `json:"limit,omitempty" jsonschema:"at most this many proofs (default 10, at most 25)"`
}

type queueItem struct {
	ProofID string   `json:"proof_id"`
	Title   string   `json:"title"`
	App     string   `json:"app,omitempty"`
	URL     string   `json:"url"`
	Round   int      `json:"round,omitempty"`
	Lanes   []string `json:"lanes,omitempty"`
	LaneIDs []string `json:"lane_ids,omitempty"`
}

type QueueOut struct {
	Proofs   []queueItem `json:"proofs"`
	NextStep string      `json:"next_step"`
}

func addLaneTools(srv *mcp.Server, c *apiClient) {
	mcp.AddTool(srv, &mcp.Tool{Name: "list_review_lanes", Title: "List review lanes",
		Description: "List an app's review lanes: the kinds of review its proofs go through (for example design, accessibility, legal), each with its criteria, whether it is required and who settles it (sign_off any: an agent or a person; person: a person confirms). Builders read them to know what will be checked; reviewers get a lane's full instructions with get_review_lane.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListLanesIn) (*mcp.CallToolResult, ListLanesOut, error) {
		app := in.App
		if app == "" && in.ProofID != "" {
			res, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: in.ProofID}))
			if err != nil {
				return nil, ListLanesOut{}, apiErr(err)
			}
			app = res.Msg.GetProof().GetApp()
		}
		if app == "" {
			return nil, ListLanesOut{}, errors.New("give app, or a proof_id whose proof has an app")
		}
		res, err := c.lanes.ListReviewLanes(ctx, connect.NewRequest(&provav1.ListReviewLanesRequest{Application: app}))
		if err != nil {
			return nil, ListLanesOut{}, apiErr(err)
		}
		out := ListLanesOut{App: app, Lanes: []laneView{}}
		for _, l := range res.Msg.GetLanes() {
			out.Lanes = append(out.Lanes, viewLane(l, false))
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_review_lane", Title: "Get review lane",
		Description: "Get one review lane with its full instructions: the expertise and the team's context for judging proofs in that lane, and its criteria. Reviewers read it before reviewing in the lane and follow it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GetLaneIn) (*mcp.CallToolResult, laneView, error) {
		res, err := c.lanes.GetReviewLane(ctx, connect.NewRequest(&provav1.GetReviewLaneRequest{Id: in.LaneID}))
		if err != nil {
			return nil, laneView{}, apiErr(err)
		}
		return nil, viewLane(res.Msg.GetLane(), true), nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_review_queue", Title: "List review queue",
		Description: "List proofs waiting for your review, newest first: finished proofs (not drafts) with no verdict yet that another client built, with the lanes you may still review in. Use it to find work when you review continuously.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in QueueIn) (*mcp.CallToolResult, QueueOut, error) {
		out, err := reviewQueue(ctx, c, in)
		return nil, out, err
	})
}

func reviewQueue(ctx context.Context, c *apiClient, in QueueIn) (QueueOut, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, 25)
	me, err := c.access.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil {
		return QueueOut{}, apiErr(err)
	}
	list, err := c.proofs.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{App: in.App, PageSize: 50,
		Review: provav1.ReviewFilter_REVIEW_FILTER_NOT_REVIEWED}))
	if err != nil {
		return QueueOut{}, apiErr(err)
	}
	lanesOf := map[string][]*provav1.ReviewLane{}
	out := QueueOut{Proofs: []queueItem{}}
	for _, p := range list.Msg.GetProofs() {
		if len(out.Proofs) >= limit {
			break
		}
		if p.GetStatus() == provav1.ProofStatus_PROOF_STATUS_DRAFT || len(p.GetSupersededBy()) > 0 ||
			(p.GetAuthor().GetKind() == provav1.AuthorKind_AUTHOR_KIND_AGENT && p.GetAuthor().GetId() == me.Msg.GetId()) || reviewedBy(p, me.Msg.GetId()) {
			continue
		}
		item := queueItem{ProofID: p.GetId(), Title: p.GetTitle(), App: p.GetApp(), URL: p.GetUrl(), Round: int(p.GetRound())}
		lanes, ok := lanesOf[p.GetApp()]
		if !ok && p.GetApp() != "" {
			res, err := c.lanes.ListReviewLanes(ctx, connect.NewRequest(&provav1.ListReviewLanesRequest{Application: p.GetApp()}))
			if err == nil {
				lanes = res.Msg.GetLanes()
			}
			lanesOf[p.GetApp()] = lanes
		}
		if len(lanes) > 0 {
			full, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
			if err != nil {
				continue
			}
			for _, l := range lanes {
				if in.Lane != "" && !strings.EqualFold(in.Lane, l.GetName()) {
					continue
				}
				if len(l.GetReviewerIds()) > 0 && !slices.Contains(l.GetReviewerIds(), me.Msg.GetId()) {
					continue
				}
				for _, st := range full.Msg.GetProof().GetLanes() {
					if st.GetLaneId() == l.GetId() && st.GetAgentReview() == nil && st.GetPersonReview() == nil {
						item.Lanes, item.LaneIDs = append(item.Lanes, l.GetName()), append(item.LaneIDs, l.GetId())
					}
				}
			}
			if len(item.Lanes) == 0 {
				continue
			}
		} else if in.Lane != "" {
			continue
		}
		out.Proofs = append(out.Proofs, item)
	}
	out.NextStep = "For each proof: get_proof, get_review_lane for each lane listed, view_evidence, then review_proof with that lane."
	if len(out.Proofs) == 0 {
		out.NextStep = "Nothing waits for your review. Check again later."
	}
	return out, nil
}
