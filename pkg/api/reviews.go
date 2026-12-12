package api

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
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
