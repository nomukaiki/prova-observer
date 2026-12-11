package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Proof reviews (ADR 0024): people approve or reject proofs; agents read the verdict and
// answer a rejection with a new proof that supersedes the old one.

var verdictNames = map[provav1.ReviewVerdict]string{
	provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED: store.ReviewApproved,
	provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED: store.ReviewRejected,
}

var reviewFilters = map[provav1.ReviewFilter]string{
	provav1.ReviewFilter_REVIEW_FILTER_NOT_REVIEWED: store.ReviewNone,
	provav1.ReviewFilter_REVIEW_FILTER_APPROVED:     store.ReviewApproved,
	provav1.ReviewFilter_REVIEW_FILTER_REJECTED:     store.ReviewRejected,
}

// maxReviewNote is the longest review note, in bytes.
const maxReviewNote = 4000

// ReviewProof implements ProofService.
func (s *Server) ReviewProof(ctx context.Context, req *connect.Request[provav1.ReviewProofRequest]) (*connect.Response[provav1.ReviewProofResponse], error) {
	p, m := principal(ctx), req.Msg
	// People review; agents, CI and tokens act for someone and never approve their own work.
	if p.Kind != auth.KindOperator && (p.Kind != auth.KindUser || p.UserID == uuid.Nil) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people approve or reject proofs"))
	}
	verdict, ok := verdictNames[m.GetVerdict()]
	if !ok && m.GetVerdict() != provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED {
		return nil, invalid("verdict must be approved, rejected or unspecified (clears the review)")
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
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.ReviewProofResponse{Proof: out}), nil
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
