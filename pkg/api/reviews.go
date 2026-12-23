package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// Proof reviews (ADR 0024): people approve or reject proofs; agents read the verdict and
// answer a rejection with a new proof that supersedes the old one.

var verdictNames = map[provav1.ReviewVerdict]string{
	provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED:          store.ReviewApproved,
	provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED:          store.ReviewRejected,
	provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED: store.ReviewChangesRequested,
}

var reviewFilters = map[provav1.ReviewFilter]string{
	provav1.ReviewFilter_REVIEW_FILTER_NOT_REVIEWED:      store.ReviewNone,
	provav1.ReviewFilter_REVIEW_FILTER_APPROVED:          store.ReviewApproved,
	provav1.ReviewFilter_REVIEW_FILTER_REJECTED:          store.ReviewRejected,
	provav1.ReviewFilter_REVIEW_FILTER_CHANGES_REQUESTED: store.ReviewChangesRequested,
}

// reviewWords says what a verdict did, for messages: "approved", "rejected" or "sent back
// with changes requested".
func reviewWords(v string) string {
	if v == store.ReviewChangesRequested {
		return "sent back with changes requested"
	}
	return v
}

// isPerson reports whether p is a person (or the operator) rather than an agent, CI or token.
func isPerson(p *auth.Principal) bool {
	return p.Kind == auth.KindOperator || (p.Kind == auth.KindUser && p.UserID != uuid.Nil)
}

// maxReviewNote is the longest review note, in bytes.
const maxReviewNote = 4000

// ReviewProof implements ProofService.
func (s *Server) ReviewProof(ctx context.Context, req *connect.Request[provav1.ReviewProofRequest]) (*connect.Response[provav1.ReviewProofResponse], error) {
	p, m := principal(ctx), req.Msg
	// People review, and so do MCP clients with the reviewer role (checked by the
	// interceptor, ADR 0043). CI and API tokens act for a pipeline and never review.
	agent := p.Kind == auth.KindAgent
	if !isPerson(p) && !agent {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people and reviewer MCP clients review proofs"))
	}
	verdict, ok := verdictNames[m.GetVerdict()]
	if !ok && m.GetVerdict() != provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED {
		return nil, invalid("verdict must be approved, changes requested, rejected or unspecified (clears the review)")
	}
	if agent && verdict == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people clear a review"))
	}
	if err := validateText("note", m.GetNote(), maxReviewNote); err != nil {
		return nil, err
	}
	pr, err := s.loadWritable(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	// Viewers of a restricted app read and comment; its editors review.
	if err := s.checkProofAccess(ctx, pr, true); err != nil {
		return nil, err
	}
	if pr.DeletedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("restore the proof before reviewing it"))
	}
	if agent {
		// A client never reviews its own work, whatever its roles (ADR 0043).
		if pr.AuthorKind == "agent" && pr.AuthorID == p.ID {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("an MCP client never reviews a proof it created; another reviewer must"))
		}
		if pr.Status == "draft" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("proof %s is still a draft: its builder has not finished it", pr.ID))
		}
	}
	// Once the proof has its verdict, only a person changes it; lanes are settled too.
	if pr.Review != "" && (agent || m.GetLaneId() != "") {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("proof %s was already %s by %s", pr.ID, reviewWords(pr.Review), pr.ReviewerName))
	}
	views, err := s.proofLanes(ctx, pr)
	if err != nil {
		return nil, storeErr(err, "lanes")
	}
	if m.GetLaneId() != "" {
		return s.reviewLane(ctx, p, pr, views, verdict, note(m.GetNote(), verdict), m.GetLaneId())
	}
	if agent {
		rv, err := s.reviewersOf(ctx, pr.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range rv.List {
			if r.Vote != nil && r.Reviewer == actor(p) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("you already %s proof %s; it waits for %s", r.Vote.Verdict, pr.ID, strings.Join(rv.Waiting(), " and ")))
			}
		}
	}
	if agent && len(views) > 0 {
		names := make([]string, 0, len(views))
		for _, v := range views {
			names = append(names, fmt.Sprintf("%s (%s)", v.lane.Name, v.lane.ID))
		}
		return nil, invalid("the proof's app reviews in lanes: name the lane you review in, one of %s", strings.Join(names, ", "))
	}
	if verdict == store.ReviewApproved && pr.OpenBlockers > 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"proof %s has %d open blocker thread(s): resolve them, or request changes instead of approving", pr.ID, pr.OpenBlockers))
	}
	if err := s.vote(ctx, p, pr, verdict, note(m.GetNote(), verdict)); err != nil {
		return nil, err
	}
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.ReviewProofResponse{Proof: out}), nil
}

func note(n, verdict string) string {
	if verdict == "" {
		return ""
	}
	return n
}

// settle gives the proof its verdict (or clears it) and tells everyone who waits for it:
// Slack, the pull request hand-off, open pages.
func (s *Server) settle(ctx context.Context, p *auth.Principal, pr store.Proof, verdict string, by store.Actor, note string) error {
	if err := s.st.ReviewProof(ctx, p.OrgID, pr.ID, verdict, by.Kind, by.ID, by.Name, note); err != nil {
		return storeErr(err, "proof")
	}
	action := "proof.review"
	if verdict == "" {
		action = "proof.review.clear"
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, action, pr.ID.String(), map[string]any{"verdict": verdict})
	if verdict != "" {
		// A short wait: a verdict changed straight back is announced once, as it ends up.
		s.announce(ctx, store.SlackEventReview, pr.ID, 15*time.Second)
	}
	if verdict != "" && s.o.GitHub != nil {
		// Posted on its own only where the app asks for it; the worker checks the proof is
		// still reviewed when the wait is over (ADR 0031).
		if err := s.st.Enqueue(ctx, store.JobPRHandoff, pr.ID.String(), worker.HandoffPayload{OrgID: p.OrgID, ProofID: pr.ID}, 15*time.Second); err != nil {
			s.log.Warn("queue hand-off", "err", err)
		}
	}
	return nil
}

// reviewLane records a verdict in one lane of the proof's app, then gives the proof its
// verdict once the required lanes settle it (ADR 0044).
func (s *Server) reviewLane(ctx context.Context, p *auth.Principal, pr store.Proof, views []laneView, verdict, note, laneID string) (*connect.Response[provav1.ReviewProofResponse], error) {
	id, err := parseID("lane_id", laneID)
	if err != nil {
		return nil, err
	}
	var v *laneView
	for i := range views {
		if views[i].lane.ID == id {
			v = &views[i]
		}
	}
	if v == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("lane %s is not a review lane of the proof's app", id))
	}
	agent := p.Kind == auth.KindAgent
	if agent {
		aid, _ := uuid.Parse(p.ID)
		if !v.lane.Allows(aid) {
			return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("%s is not one of lane %q's reviewers", p.Name, v.lane.Name))
		}
		if v.agent != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("lane %q was already %s by %s", v.lane.Name, reviewWords(v.agent.Verdict), v.agent.Reviewer.Name))
		}
	}
	if verdict == store.ReviewApproved && v.blockers > 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"lane %q has %d open blocker thread(s) on proof %s: resolve them, or request changes instead of approving", v.lane.Name, v.blockers, pr.ID))
	}
	r := store.LaneReview{ProofID: pr.ID, LaneID: id, ByPerson: !agent, Verdict: verdict, Reviewer: store.Actor{Kind: p.AuthorKind(), ID: p.ID, Name: p.Name}, Note: note}
	if err := s.st.ReviewLane(ctx, p.OrgID, r); err != nil {
		if errors.Is(err, store.ErrLaneReviewed) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("lane %q already has an agent's verdict", v.lane.Name))
		}
		return nil, storeErr(err, "lane")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.review.lane", pr.ID.String(), map[string]any{"lane": id.String(), "verdict": verdict})
	views, err = s.proofLanes(ctx, pr)
	if err != nil {
		return nil, storeErr(err, "lanes")
	}
	overall, summary := lanesVerdict(views)
	if !agent {
		// A person who approves in a lane has reviewed the proof (ADR 0056).
		if err := s.laneVote(ctx, p, pr, verdict, note, sentBack(overall)); err != nil {
			return nil, err
		}
	}
	if overall != "" {
		held := false
		if overall == store.ReviewApproved {
			rv, err := s.reviewersOf(ctx, pr.ID)
			if err != nil {
				return nil, err
			}
			held = rv.Needed
		}
		switch {
		case held:
			// The lanes stay approved while the proof waits for the people asked.
		case overall == store.ReviewApproved && pr.OpenBlockers > 0:
			// Blockers outside any lane still hold the proof back; the lanes stay approved.
			s.log.Info("lanes approved with open blockers", "proof", pr.ID)
		default:
			if err := s.settle(ctx, p, pr, overall, r.Reviewer, summary); err != nil {
				return nil, err
			}
		}
	}
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.ReviewProofResponse{Proof: out}), nil
}

// CloseProof implements ProofService: a person closes a proof (it moves to Closed) or
// reopens one a person closed. Closing is separate from review (ADR 0024).
func (s *Server) CloseProof(ctx context.Context, req *connect.Request[provav1.CloseProofRequest]) (*connect.Response[provav1.CloseProofResponse], error) {
	p, m := principal(ctx), req.Msg
	if !isPerson(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people close proofs"))
	}
	pr, err := s.loadWritable(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.checkProofAccess(ctx, pr, true); err != nil {
		return nil, err
	}
	if pr.DeletedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("restore the proof before closing or reopening it"))
	}
	if err := s.st.CloseProof(ctx, p.OrgID, pr.ID, !m.GetReopen(), p.AuthorKind(), p.ID, p.Name); err != nil {
		return nil, storeErr(err, "proof")
	}
	action := "proof.close"
	if m.GetReopen() {
		action = "proof.reopen"
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, action, pr.ID.String(), nil)
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.CloseProofResponse{Proof: out}), nil
}

// PostHandoff implements ProofService: a person posts the outcome of a proof's review for
// the coding agent on its open pull requests (ADR 0031): approved, changes requested or
// rejected.
func (s *Server) PostHandoff(ctx context.Context, req *connect.Request[provav1.PostHandoffRequest]) (*connect.Response[provav1.PostHandoffResponse], error) {
	p := principal(ctx)
	if !isPerson(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people post hand-offs"))
	}
	pr, err := s.loadWritable(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.checkProofAccess(ctx, pr, true); err != nil {
		return nil, err
	}
	if !worker.Reviewed(pr) || pr.DeletedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only a reviewed proof (approved, changes requested or rejected) has a hand-off to post"))
	}
	if s.o.GitHub == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this server has no GitHub App, so Prova cannot comment on pull requests"))
	}
	targets, err := worker.HandoffTargets(ctx, s.st, pr.ID)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	if len(targets) == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the proof has no open pull request in a repository with the GitHub App"))
	}
	posted, err := worker.PostHandoff(ctx, s.st, s.o.GitHub, s.publicURL(ctx), pr, targets, store.Actor{Kind: p.AuthorKind(), ID: p.ID, Name: p.Name})
	if len(posted) > 0 {
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.handoff", pr.ID.String(), map[string]any{"pull_requests": len(posted)})
	}
	if err != nil {
		s.log.Warn("post hand-off", "proof", pr.ID, "err", err)
		if len(posted) == 0 {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("GitHub did not take the comment; try again in a moment"))
		}
	}
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.PostHandoffResponse{Proof: out}), nil
}

// toHandoff says whether the hand-off for a reviewed proof can be posted on its pull
// requests, whether its app posts it on its own, and where it was posted (ADR 0031).
func (s *Server) toHandoff(ctx context.Context, pr store.Proof) (*provav1.ProofHandoff, error) {
	if !worker.Reviewed(pr) {
		return nil, nil
	}
	out := &provav1.ProofHandoff{}
	if s.o.GitHub != nil {
		targets, err := worker.HandoffTargets(ctx, s.st, pr.ID)
		if err != nil {
			return nil, err
		}
		out.Available = len(targets) > 0
		if out.Available {
			out.Comment = worker.HandoffComment(s.publicURL(ctx), pr)
		}
		for _, t := range targets {
			out.Automatic = out.Automatic || t.Automatic
		}
	}
	done, err := s.st.Handoffs(ctx, pr.ID, *pr.ReviewedAt)
	if err != nil {
		return nil, err
	}
	for _, h := range done {
		ph := &provav1.PostedHandoff{Repository: h.Repository, PullRequestNumber: int32(h.Number), CommentUrl: h.CommentURL, PostTime: tsp(&h.CreatedAt)}
		if h.Poster.Kind != "" {
			ph.Poster = &provav1.Author{Kind: reverse(authorNames, h.Poster.Kind), Id: h.Poster.ID, DisplayName: h.Poster.Name}
		}
		out.Posted = append(out.Posted, ph)
	}
	return out, nil
}

func (s *Server) toReview(p store.Proof) *provav1.ProofReview {
	if p.Review == "" {
		return nil
	}
	return &provav1.ProofReview{
		Verdict:    reverse(verdictNames, p.Review),
		Reviewer:   &provav1.Author{Kind: reverse(authorNames, p.ReviewerKind), Id: p.ReviewerID, DisplayName: p.ReviewerName},
		ReviewTime: tsp(p.ReviewedAt),
		Note:       p.ReviewNote,
	}
}

func (s *Server) toProofRef(origin string, x store.ProofRef) *provav1.ProofRef {
	return &provav1.ProofRef{
		Id: x.ID.String(), Title: x.Title, Status: reverse(statusNames, x.Status), Review: reverse(verdictNames, x.Review),
		Url: s.proofURL(origin, x.ID), CreateTime: ts(x.CreatedAt), Folder: reverse(folderNames, x.Folder),
	}
}
