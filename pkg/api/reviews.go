package api

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/github"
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
	// People review; agents, CI and tokens act for someone and never approve their own work.
	if !isPerson(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people review proofs"))
	}
	verdict, ok := verdictNames[m.GetVerdict()]
	if !ok && m.GetVerdict() != provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED {
		return nil, invalid("verdict must be approved, changes requested, rejected or unspecified (clears the review)")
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
	note := m.GetNote()
	if verdict == "" {
		note = ""
	}
	if err := s.st.ReviewProof(ctx, p.OrgID, pr.ID, verdict, p.AuthorKind(), p.ID, p.Name, note); err != nil {
		return nil, storeErr(err, "proof")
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
	if (verdict == "changes_requested" || verdict == "rejected") && s.o.GitHub != nil {
		// Posted on its own only where the app asks for it; the worker checks the review
		// is still a send-back when the wait is over (ADR 0031).
		if err := s.st.Enqueue(ctx, store.JobPRHandoff, pr.ID.String(), worker.HandoffPayload{OrgID: p.OrgID, ProofID: pr.ID}, 15*time.Second); err != nil {
			s.log.Warn("queue hand-off", "err", err)
		}
	}
	if s.o.GitHub != nil && (verdict == store.ReviewApproved || pr.Review == store.ReviewApproved) {
		// Approves the pull requests on its own where the app asks for it, and dismisses
		// Prova's approvals once the proof's approval is undone or changed (ADR 0037).
		if err := s.st.Enqueue(ctx, store.JobPRApprove, pr.ID.String(), worker.HandoffPayload{OrgID: p.OrgID, ProofID: pr.ID}, 15*time.Second); err != nil {
			s.log.Warn("queue pull request approval", "err", err)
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

// PostHandoff implements ProofService: a person posts the hand-off for the coding agent on
// the open pull requests of a proof they sent back (ADR 0031).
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
	if !worker.SentBack(pr) || pr.DeletedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only a proof sent back (changes requested or rejected) has a hand-off to post"))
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

// toHandoff says whether the hand-off for a proof sent back can be posted on its pull
// requests, whether its app posts it on its own, and where it was posted (ADR 0031).
func (s *Server) toHandoff(ctx context.Context, pr store.Proof) (*provav1.ProofHandoff, error) {
	if !worker.SentBack(pr) {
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

// ApprovePullRequests implements ProofService: a person who approved a proof approves its
// open pull requests on GitHub, as the GitHub App (ADR 0037).
func (s *Server) ApprovePullRequests(ctx context.Context, req *connect.Request[provav1.ApprovePullRequestsRequest]) (*connect.Response[provav1.ApprovePullRequestsResponse], error) {
	p := principal(ctx)
	if !isPerson(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people approve pull requests"))
	}
	pr, err := s.loadWritable(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.checkProofAccess(ctx, pr, true); err != nil {
		return nil, err
	}
	if !worker.Approved(pr) || pr.DeletedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("approve the proof before approving its pull requests"))
	}
	if s.o.GitHub == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this server has no GitHub App, so Prova cannot approve pull requests"))
	}
	targets, err := worker.HandoffTargets(ctx, s.st, pr.ID)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	// Each pull request once per approval of the proof.
	done, err := s.st.PRApprovals(ctx, pr.ID, *pr.ReviewedAt)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	seen := map[uuid.UUID]bool{}
	for _, d := range done {
		seen[d.PullRequestID] = true
	}
	var todo []worker.HandoffTarget
	for _, t := range targets {
		if !seen[t.PR.ID] {
			todo = append(todo, t)
		}
	}
	if len(todo) == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the proof has no open pull request left to approve in a repository with the GitHub App"))
	}
	approved, err := worker.ApprovePullRequests(ctx, s.st, s.o.GitHub, s.publicURL(ctx), pr, todo, store.Actor{Kind: p.AuthorKind(), ID: p.ID, Name: p.Name})
	if len(approved) > 0 {
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.approve_pull_requests", pr.ID.String(), map[string]any{"pull_requests": len(approved)})
	}
	if err != nil {
		s.log.Warn("approve pull requests", "proof", pr.ID, "err", err)
		if len(approved) == 0 {
			if errors.Is(err, github.ErrOwnPullRequest) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("GitHub does not let the Prova GitHub App approve a pull request it opened"))
			}
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("GitHub did not take the approval; try again in a moment"))
		}
	}
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.ApprovePullRequestsResponse{Proof: out}), nil
}

// toPullRequestApproval says whether an approved proof's pull requests can be approved on
// GitHub, whether its app does it on its own, and where Prova approved them (ADR 0037).
func (s *Server) toPullRequestApproval(ctx context.Context, pr store.Proof) (*provav1.ProofPullRequestApproval, error) {
	if !worker.Approved(pr) {
		return nil, nil
	}
	out := &provav1.ProofPullRequestApproval{}
	done, err := s.st.PRApprovals(ctx, pr.ID, *pr.ReviewedAt)
	if err != nil {
		return nil, err
	}
	seen := map[uuid.UUID]bool{}
	for _, a := range done {
		seen[a.PullRequestID] = true
		pa := &provav1.PullRequestApproval{Repository: a.Repository, PullRequestNumber: int32(a.Number), ReviewUrl: a.ReviewURL, ApproveTime: tsp(&a.CreatedAt)}
		if a.Approver.Kind != "" {
			pa.Approver = &provav1.Author{Kind: reverse(authorNames, a.Approver.Kind), Id: a.Approver.ID, DisplayName: a.Approver.Name}
		}
		out.Approved = append(out.Approved, pa)
	}
	if s.o.GitHub != nil {
		targets, err := worker.HandoffTargets(ctx, s.st, pr.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range targets {
			out.Automatic = out.Automatic || t.AutoApprove
			if !seen[t.PR.ID] {
				out.Available = true
				out.Outdated = out.Outdated || worker.Outdated(pr, t.PR)
			}
		}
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
