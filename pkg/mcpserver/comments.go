package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/types/known/timestamppb"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Review comments (ADR 0023): reviewers pin comments to points on a proof's screenshots;
// agents read them all with list_comments, make the changes, then reply and resolve.

type ListCommentsIn struct {
	ProofID         string `json:"proof_id" jsonschema:"proof id, as the user gives it or as in the proof url"`
	IncludeResolved bool   `json:"include_resolved,omitempty" jsonschema:"also return resolved threads (default: open threads only)"`
}

type ReplyIn struct {
	CommentID string `json:"comment_id" jsonschema:"id of the thread (or of any reply in it) from list_comments"`
	Body      string `json:"body" jsonschema:"your reply in Markdown: what you changed, or why you did not"`
	Resolve   bool   `json:"resolve,omitempty" jsonschema:"also resolve the thread, when the change it asks for is done"`
}

type ResolveIn struct {
	CommentID string `json:"comment_id" jsonschema:"id of the thread from list_comments"`
	Reopen    bool   `json:"reopen,omitempty" jsonschema:"reopen a resolved thread instead of resolving it"`
}

type AddCommentIn struct {
	ProofID     string   `json:"proof_id"`
	Body        string   `json:"body" jsonschema:"Markdown"`
	EvidenceID  string   `json:"evidence_id,omitempty" jsonschema:"a screenshot of the proof the comment is about (from get_proof)"`
	X           *float64 `json:"x,omitempty" jsonschema:"with evidence_id: point on the screenshot or video frame, as a fraction of its width from the left (0 to 1)"`
	Y           *float64 `json:"y,omitempty" jsonschema:"with evidence_id: point on the screenshot or video frame, as a fraction of its height from the top (0 to 1)"`
	FromSeconds *float64 `json:"from_seconds,omitempty" jsonschema:"with a video in evidence_id: where the stretch of video the comment is about starts, in seconds"`
	ToSeconds   *float64 `json:"to_seconds,omitempty" jsonschema:"with from_seconds: where it ends, in seconds (default: from_seconds)"`
	Severity    string   `json:"severity,omitempty" jsonschema:"for a review item: blocker, major or minor"`
	Category    string   `json:"category,omitempty" jsonschema:"for a review item: flow, visual, copy, accessibility or other"`
	Lane        string   `json:"lane,omitempty" jsonschema:"for a review item: the review lane it comes from (id or name, from list_review_lanes)"`
	Criterion   string   `json:"criterion,omitempty" jsonschema:"with lane: the id of the lane's criterion it is about"`
}

type pinView struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Where, in words, so agents need no arithmetic.
	Description string `json:"description"`
}

type imageView struct {
	EvidenceID string `json:"evidence_id"`
	Title      string `json:"title,omitempty"`
	Step       int    `json:"step,omitempty"`
	StepAction string `json:"step_action,omitempty"`
	// URL downloads the screenshot for 15 minutes.
	URL string `json:"url,omitempty"`
}

// videoView is the stretch of a video a comment is about.
type videoView struct {
	EvidenceID string `json:"evidence_id"`
	Title      string `json:"title,omitempty"`
	Step       int    `json:"step,omitempty"`
	StepAction string `json:"step_action,omitempty"`
	// URL downloads the video for 15 minutes.
	URL         string  `json:"url,omitempty"`
	From        string  `json:"from,omitempty"`
	To          string  `json:"to,omitempty"`
	FromSeconds float64 `json:"from_seconds"`
	ToSeconds   float64 `json:"to_seconds"`
	// Markers are the video's step markers that the stretch overlaps, e.g. "0:12.0 Click Save".
	Markers []string `json:"markers,omitempty"`
}

type replyView struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at,omitempty"`
	// EditedAt is set when the author changed the text after writing it.
	EditedAt string `json:"edited_at,omitempty"`
}

type commentView struct {
	ID         string      `json:"id"`
	Number     int         `json:"number"`
	Author     string      `json:"author"`
	Body       string      `json:"body"`
	Resolved   bool        `json:"resolved"`
	Severity   string      `json:"severity,omitempty"`
	Category   string      `json:"category,omitempty"`
	Lane       string      `json:"lane,omitempty"`
	LaneID     string      `json:"lane_id,omitempty"`
	Criterion  string      `json:"criterion,omitempty"`
	ResolvedBy string      `json:"resolved_by,omitempty"`
	Image      *imageView  `json:"image,omitempty"`
	Video      *videoView  `json:"video,omitempty"`
	Pin        *pinView    `json:"pin,omitempty"`
	Replies    []replyView `json:"replies,omitempty"`
	CreatedAt  string      `json:"created_at,omitempty"`
	EditedAt   string      `json:"edited_at,omitempty"`
}

type CommentsOut struct {
	ProofID    string        `json:"proof_id"`
	ProofTitle string        `json:"proof_title"`
	ProofURL   string        `json:"proof_url"`
	OpenCount  int           `json:"open_count"`
	Comments   []commentView `json:"comments"`
	NextStep   string        `json:"next_step"`
}

type ReplyOut struct {
	ReplyID  string `json:"reply_id"`
	ThreadID string `json:"thread_id"`
	Resolved bool   `json:"resolved"`
}

type CommentOut struct {
	Comment  commentView `json:"comment"`
	NextStep string      `json:"next_step,omitempty"`
}

const commentsHowTo = "Each comment is a reviewer's request; severity (blocker, major, minor) says how much it matters: fix blockers first. A comment with image and pin points at a spot on that screenshot (open image.url to see it); with image but no pin it is about the whole screenshot. A comment with video is about the stretch of that video from video.from to video.to (video.markers name the steps it overlaps); with a pin it points at a spot on the frame during that stretch. Without image or video, it is about the whole proof. Read the replies too: other reviewers may add to or change the request. edited_at means the author changed the text after writing it: follow the text as it is now. Make the changes, then resolve each thread you addressed with resolve_comment. Reply with reply_to_comment only when you disagree, cannot do what it asks, or need to ask something. Update the proof's evidence if the screenshots changed."

func pinWords(x, y float64) string {
	horiz := "center"
	switch {
	case x < 1.0/3:
		horiz = "left"
	case x > 2.0/3:
		horiz = "right"
	}
	vert := "middle"
	switch {
	case y < 1.0/3:
		vert = "top"
	case y > 2.0/3:
		vert = "bottom"
	}
	area := vert + " " + horiz
	if area == "middle center" {
		area = "center"
	}
	return fmt.Sprintf("%d%% from the left, %d%% from the top (%s of the image)", int(math.Round(x*100)), int(math.Round(y*100)), area)
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func stamp(c *provav1.Comment) string { return rfc3339(c.GetCreateTime()) }

func edited(c *provav1.Comment) string { return rfc3339(c.GetEditTime()) }

func rfc3339(t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	return t.AsTime().UTC().Format("2006-01-02T15:04:05Z")
}

func viewComment(c *provav1.Comment, p *provav1.Proof) commentView {
	v := commentView{ID: c.GetId(), Number: int(c.GetNumber()), Author: c.GetAuthor().GetDisplayName(), Body: c.GetBody(),
		Resolved: c.GetResolved(), ResolvedBy: c.GetResolvedBy().GetDisplayName(), CreatedAt: stamp(c), EditedAt: edited(c),
		Severity: enumName(c.GetSeverity().String(), "COMMENT_SEVERITY_"), Category: enumName(c.GetCategory().String(), "COMMENT_CATEGORY_"),
		LaneID: c.GetLaneId(), Criterion: c.GetCriterion()}
	for _, l := range p.GetLanes() {
		if l.GetLaneId() == v.LaneID && v.LaneID != "" {
			v.Lane = l.GetName()
		}
	}
	if id := c.GetEvidenceId(); id != "" {
		var ev *provav1.Evidence
		for _, e := range p.GetEvidence() {
			if e.GetId() == id {
				ev = e
			}
		}
		action := ""
		if s := int(ev.GetStep()); s >= 1 && s <= len(p.GetSteps()) {
			action = p.GetSteps()[s-1].GetAction()
		}
		if r := c.GetTimeRange(); r != nil || ev.GetKind() == provav1.EvidenceKind_EVIDENCE_KIND_VIDEO {
			v.Video = &videoView{EvidenceID: id, Title: ev.GetTitle(), Step: int(ev.GetStep()), StepAction: action, URL: ev.GetUrl()}
			if r != nil {
				v.Video.From, v.Video.To = clock(r.GetStartMs()), clock(r.GetEndMs())
				v.Video.FromSeconds, v.Video.ToSeconds = seconds(r.GetStartMs()), seconds(r.GetEndMs())
				v.Video.Markers = markersDuring(ev.GetMarkers(), r.GetStartMs(), r.GetEndMs())
			}
		} else {
			v.Image = &imageView{EvidenceID: id, Title: ev.GetTitle(), Step: int(ev.GetStep()), StepAction: action, URL: ev.GetUrl()}
		}
	}
	if pin := c.GetPin(); pin != nil {
		v.Pin = &pinView{X: round4(pin.GetX()), Y: round4(pin.GetY()), Description: pinWords(pin.GetX(), pin.GetY())}
	}
	for _, r := range c.GetReplies() {
		v.Replies = append(v.Replies, replyView{ID: r.GetId(), Author: r.GetAuthor().GetDisplayName(), Body: r.GetBody(), CreatedAt: stamp(r), EditedAt: edited(r)})
	}
	return v
}

// markersDuring names the markers whose part of the video overlaps [from, to]: the one
// playing at from, and every one that starts before to.
func markersDuring(ms []*provav1.VideoMarker, from, to int64) []string {
	var out []string
	for i, m := range ms {
		end := int64(math.MaxInt64)
		if i+1 < len(ms) {
			end = ms[i+1].GetStartMs()
		}
		if m.GetStartMs() <= to && end > from {
			out = append(out, clock(m.GetStartMs())+" "+m.GetTitle())
		}
	}
	return out
}

// proofOf reads the proof for its evidence; a failure leaves images without titles.
func proofOf(ctx context.Context, c *apiClient, id string) *provav1.Proof {
	res, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: id}))
	if err != nil {
		return &provav1.Proof{Id: id}
	}
	return res.Msg.GetProof()
}

func addCommentTools(srv *mcp.Server, c *apiClient) {
	mcp.AddTool(srv, &mcp.Tool{Name: "list_comments", Title: "List review comments",
		Description: "Read the review comments on a proof: each thread with its author, text, replies, and, for comments pinned to a screenshot, the screenshot (title, step, download url) and the point on it; for comments on a video, the stretch of it (from, to, the step markers it overlaps) and the point on the frame. Use it when the user asks you to address the comments on a proof, then resolve each one you addressed with resolve_comment.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListCommentsIn) (*mcp.CallToolResult, CommentsOut, error) {
		res, err := c.comments.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: in.ProofID, OpenOnly: !in.IncludeResolved}))
		if err != nil {
			return nil, CommentsOut{}, apiErr(err)
		}
		p := proofOf(ctx, c, in.ProofID)
		out := CommentsOut{ProofID: in.ProofID, ProofTitle: p.GetTitle(), ProofURL: p.GetUrl(), OpenCount: int(res.Msg.GetOpenCount()), Comments: []commentView{}, NextStep: commentsHowTo}
		for _, cm := range res.Msg.GetComments() {
			out.Comments = append(out.Comments, viewComment(cm, p))
		}
		if len(out.Comments) == 0 {
			out.NextStep = "There are no open comments on this proof."
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "reply_to_comment", Title: "Reply to review comment",
		Description: "Reply to a review comment thread on a proof. Reply only when needed: you disagree, cannot do what it asks, or need to ask something. For a comment you simply addressed, use resolve_comment instead. Set resolve to true to resolve the thread with your reply.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ReplyIn) (*mcp.CallToolResult, ReplyOut, error) {
		res, err := c.comments.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: in.CommentID, Body: in.Body, Resolve: in.Resolve}))
		if err != nil {
			return nil, ReplyOut{}, apiErr(err)
		}
		r := res.Msg.GetComment()
		return nil, ReplyOut{ReplyID: r.GetId(), ThreadID: r.GetParentId(), Resolved: in.Resolve}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "resolve_comment", Title: "Resolve review comment",
		Description: "Resolve a review comment thread on a proof (or reopen it with reopen: true). Use it for each comment you addressed; reply only when you disagree or cannot do what it asks.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ResolveIn) (*mcp.CallToolResult, CommentOut, error) {
		res, err := c.comments.ResolveComment(ctx, connect.NewRequest(&provav1.ResolveCommentRequest{Id: in.CommentID, Resolved: !in.Reopen}))
		if err != nil {
			return nil, CommentOut{}, apiErr(err)
		}
		return nil, CommentOut{Comment: viewComment(res.Msg.GetComment(), nil)}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "add_comment", Title: "Add review comment",
		Description: "Start a comment thread on a proof, optionally pinned to a point on one of its screenshots (evidence_id with x and y as fractions of the image size) or on a stretch of one of its videos (evidence_id with from_seconds and to_seconds, and x and y on the frame), for example to point the reviewer at something you could not change. Reviewers mark review items with severity and category; to give a verdict use review_proof.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in AddCommentIn) (*mcp.CallToolResult, CommentOut, error) {
		req := &provav1.AddCommentRequest{ProofId: in.ProofID, Body: in.Body, EvidenceId: in.EvidenceID}
		var err error
		if req.Pin, req.TimeRange, err = placement(in.X, in.Y, in.FromSeconds, in.ToSeconds); err != nil {
			return nil, CommentOut{}, err
		}
		if in.Severity != "" {
			sev, ok := severities[strings.ToLower(in.Severity)]
			if !ok {
				return nil, CommentOut{}, errors.New("severity must be blocker, major or minor")
			}
			req.Severity = sev
		}
		if in.Category != "" {
			cat, ok := categories[strings.ToLower(in.Category)]
			if !ok {
				return nil, CommentOut{}, errors.New("category must be flow, visual, copy, accessibility or other")
			}
			req.Category = cat
		}
		if in.Criterion != "" && in.Lane == "" {
			return nil, CommentOut{}, errors.New("a criterion needs its lane")
		}
		if req.LaneId, err = resolveLane(ctx, c, in.ProofID, in.Lane); err != nil {
			return nil, CommentOut{}, err
		}
		req.Criterion = in.Criterion
		res, err := c.comments.AddComment(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, CommentOut{}, apiErr(err)
		}
		return nil, CommentOut{Comment: viewComment(res.Msg.GetComment(), proofOf(ctx, c, in.ProofID))}, nil
	})
}

const addressComments = `Use Prova to read the review comments on proof %s (list_comments), make the changes they ask for, and resolve each comment you addressed (resolve_comment).

- A comment with an image and a pin points at a spot on that screenshot: open the image url to see what the reviewer means.
- A comment with a video is about the stretch of it from video.from to video.to (the step markers it overlaps are listed); a pin points at a spot on the frame during that stretch.
- Reply (reply_to_comment) only when needed: you disagree, cannot do what it asks, or need to ask something.
- When the change affects what the proof shows, run the scenario again and update the proof's evidence.`

const addressRejection = `Proof %s was reviewed in Prova and sent back (changes requested or rejected). Use Prova to read why, fix it, and prove it again.

1. get_proof: read review.verdict and review.note (what the reviewer wants), the steps and the evidence. changes_requested means the code needs work; rejected means the proof does not show the change works (wrong scenario, missing or unconvincing evidence).
2. list_comments: read the open review comments; a comment with an image and a pin points at a spot on that screenshot, one with a video at a stretch of that video (from, to).
3. Make the changes the review asks for.
4. A reviewed proof never changes. Create a new proof with create_proof and supersedes set to %[1]q (it keeps the app and the pull requests), run the scenario again, attach fresh evidence and set its status.
5. Resolve each comment you addressed on the reviewed proof (resolve_comment). Reply (reply_to_comment) only when you disagree, cannot do what it asks, or need to ask something.
6. Update the "## Proof" section of the pull request description with the new proof, and reply with its url.`

func addCommentPrompt(srv *mcp.Server) {
	srv.AddPrompt(&mcp.Prompt{Name: "address_rejection", Title: "Address a rejected proof",
		Description: "Read why a Prova proof was sent back (changes requested or rejected: note and comments), fix it and publish a new proof that supersedes it.",
		Arguments:   []*mcp.PromptArgument{{Name: "proof_id", Description: "the reviewed proof's id", Required: true}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		id := req.Params.Arguments["proof_id"]
		if id == "" {
			return nil, errors.New("proof_id is required")
		}
		return &mcp.GetPromptResult{Description: "Address a rejected Prova proof", Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: fmt.Sprintf(addressRejection, id)}},
		}}, nil
	})

	srv.AddPrompt(&mcp.Prompt{Name: "address_comments", Title: "Address review comments",
		Description: "Read the review comments on a Prova proof, make the changes and resolve them.",
		Arguments:   []*mcp.PromptArgument{{Name: "proof_id", Description: "the proof id", Required: true}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		id := req.Params.Arguments["proof_id"]
		if id == "" {
			return nil, errors.New("proof_id is required")
		}
		return &mcp.GetPromptResult{Description: "Address the review comments on a Prova proof", Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: fmt.Sprintf(addressComments, id)}},
		}}, nil
	})
}
