package api

import (
	"context"
	"errors"
	"math"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Review comments (ADR 0023, 0037). Whoever can read a proof can comment on it, reply and
// resolve; authors edit their own comments, and people delete any, so a viewer of a restricted app takes part in review; agents act with their
// sponsor's access (ADR 0018). Repository-limited credentials comment only on proofs of
// their repositories, as for every other change.

const maxCommentBytes = 10000

// Severity and category of review threads (ADR 0043).
var severityNames = map[provav1.CommentSeverity]string{
	provav1.CommentSeverity_COMMENT_SEVERITY_BLOCKER: store.SeverityBlocker,
	provav1.CommentSeverity_COMMENT_SEVERITY_MAJOR:   store.SeverityMajor,
	provav1.CommentSeverity_COMMENT_SEVERITY_MINOR:   store.SeverityMinor,
}

var categoryNames = map[provav1.CommentCategory]string{
	provav1.CommentCategory_COMMENT_CATEGORY_FLOW:          "flow",
	provav1.CommentCategory_COMMENT_CATEGORY_VISUAL:        "visual",
	provav1.CommentCategory_COMMENT_CATEGORY_COPY:          "copy",
	provav1.CommentCategory_COMMENT_CATEGORY_ACCESSIBILITY: "accessibility",
	provav1.CommentCategory_COMMENT_CATEGORY_OTHER:         "other",
}

// ListComments implements CommentService.
func (s *Server) ListComments(ctx context.Context, req *connect.Request[provav1.ListCommentsRequest]) (*connect.Response[provav1.ListCommentsResponse], error) {
	p := principal(ctx)
	id, err := parseID("proof_id", req.Msg.GetProofId())
	if err != nil {
		return nil, err
	}
	pr, err := s.st.GetProof(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	if err := s.checkProofAccess(ctx, pr, false); err != nil {
		return nil, err
	}
	all, err := s.st.ListComments(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	threads := s.toThreads(p, all)
	out := &provav1.ListCommentsResponse{Comments: []*provav1.Comment{}}
	for _, t := range threads {
		if !t.GetResolved() {
			out.OpenCount++
		}
		if req.Msg.GetOpenOnly() && t.GetResolved() {
			continue
		}
		out.Comments = append(out.Comments, t)
	}
	return connect.NewResponse(out), nil
}

// AddComment implements CommentService.
func (s *Server) AddComment(ctx context.Context, req *connect.Request[provav1.AddCommentRequest]) (*connect.Response[provav1.AddCommentResponse], error) {
	p, m := principal(ctx), req.Msg
	body := strings.TrimSpace(m.GetBody())
	if body == "" {
		return nil, invalid("body is required")
	}
	if err := validateText("body", body, maxCommentBytes); err != nil {
		return nil, err
	}
	c := store.Comment{OrgID: p.OrgID, Body: body, AuthorKind: p.AuthorKind(), AuthorID: p.ID, AuthorName: p.Name}
	if m.GetParentId() != "" {
		parent, err := s.commentThread(ctx, m.GetParentId(), "parent_id")
		if err != nil {
			return nil, err
		}
		if m.GetEvidenceId() != "" || m.GetPin() != nil || m.GetTimeRange() != nil {
			return nil, invalid("a reply takes no evidence_id, pin or time_range; they belong to the thread")
		}
		if m.GetSeverity() != provav1.CommentSeverity_COMMENT_SEVERITY_UNSPECIFIED || m.GetCategory() != provav1.CommentCategory_COMMENT_CATEGORY_UNSPECIFIED ||
			m.GetLaneId() != "" || m.GetCriterion() != "" {
			return nil, invalid("a reply takes no severity, category, lane_id or criterion; they belong to the thread")
		}
		if m.GetProofId() != "" && m.GetProofId() != parent.ProofID.String() {
			return nil, invalid("parent_id is a comment on another proof")
		}
		if m.GetResolve() && !mayResolve(p, parent.AuthorKind, parent.AuthorID) {
			return nil, errResolve()
		}
		c.ProofID, c.ParentID = parent.ProofID, parent.ID
	} else {
		if m.GetResolve() {
			return nil, invalid("resolve needs parent_id: only a reply can resolve its thread")
		}
		id, err := parseID("proof_id", m.GetProofId())
		if err != nil {
			return nil, err
		}
		c.ProofID = id
		c.Severity, c.Category = severityNames[m.GetSeverity()], categoryNames[m.GetCategory()]
		if m.GetEvidenceId() != "" {
			if c.EvidenceID, err = parseID("evidence_id", m.GetEvidenceId()); err != nil {
				return nil, err
			}
		}
		if pin := m.GetPin(); pin != nil {
			if c.EvidenceID == uuid.Nil {
				return nil, invalid("a pin needs evidence_id: the screenshot or video it points at")
			}
			if !unit(pin.GetX()) || !unit(pin.GetY()) {
				return nil, invalid("pin.x and pin.y are fractions of the image size, from 0 to 1")
			}
			c.Pinned, c.PinX, c.PinY = true, pin.GetX(), pin.GetY()
		}
		if r := m.GetTimeRange(); r != nil {
			if c.EvidenceID == uuid.Nil {
				return nil, invalid("a time_range needs evidence_id: the video it is about")
			}
			if r.GetStartMs() < 0 || r.GetEndMs() < r.GetStartMs() || r.GetEndMs() > maxVideoMS {
				return nil, invalid("time_range is milliseconds from the start of the video, with end_ms not before start_ms")
			}
			c.Timed, c.StartMS, c.EndMS = true, r.GetStartMs(), r.GetEndMs()
		}
	}
	pr, err := s.loadWritable(ctx, c.ProofID.String())
	if err != nil {
		return nil, err
	}
	if m.GetLaneId() != "" || m.GetCriterion() != "" {
		lane, err := s.proofLane(ctx, pr, m.GetLaneId())
		if err != nil {
			return nil, err
		}
		if m.GetCriterion() != "" && !lane.HasCriterion(m.GetCriterion()) {
			return nil, invalid("criterion %q is not one of lane %q's criteria", m.GetCriterion(), lane.Name)
		}
		c.LaneID, c.Criterion = lane.ID, m.GetCriterion()
	}
	if c.EvidenceID != uuid.Nil {
		e, err := s.st.GetEvidence(ctx, p.OrgID, c.EvidenceID)
		if err != nil || e.ProofID != c.ProofID {
			return nil, storeErr(store.ErrNotFound, "evidence")
		}
		switch {
		case c.Timed && e.Kind != "video":
			return nil, invalid("time_range is for videos; leave it out to comment on a %s", e.Kind)
		case c.Pinned && e.Kind == "video" && !c.Timed:
			return nil, invalid("a pin on a video needs time_range: the stretch of the video it points at")
		case c.Pinned && e.Kind != "screenshot" && e.Kind != "video":
			return nil, invalid("pins go on screenshots and videos; leave out pin to comment on a %s", e.Kind)
		}
	}
	saved, err := s.st.CreateComment(ctx, c)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	if m.GetResolve() {
		if err := s.st.ResolveComment(ctx, p.OrgID, c.ParentID, true, p.AuthorKind(), p.ID, p.Name); err != nil {
			return nil, storeErr(err, "comment")
		}
	}
	s.announce(ctx, store.SlackEventComment, saved.ID, 0)
	return connect.NewResponse(&provav1.AddCommentResponse{Comment: s.toComment(p, saved)}), nil
}

// ResolveComment implements CommentService.
func (s *Server) ResolveComment(ctx context.Context, req *connect.Request[provav1.ResolveCommentRequest]) (*connect.Response[provav1.ResolveCommentResponse], error) {
	p := principal(ctx)
	t, err := s.commentThread(ctx, req.Msg.GetId(), "id")
	if err != nil {
		return nil, err
	}
	if _, err := s.loadWritable(ctx, t.ProofID.String()); err != nil {
		return nil, err
	}
	if !mayResolve(p, t.AuthorKind, t.AuthorID) {
		return nil, errResolve()
	}
	if err := s.st.ResolveComment(ctx, p.OrgID, t.ID, req.Msg.GetResolved(), p.AuthorKind(), p.ID, p.Name); err != nil {
		return nil, storeErr(err, "comment")
	}
	all, err := s.st.ListComments(ctx, p.OrgID, t.ProofID)
	if err != nil {
		return nil, storeErr(err, "comment")
	}
	for _, th := range s.toThreads(p, all) {
		if th.GetId() == t.ID.String() {
			return connect.NewResponse(&provav1.ResolveCommentResponse{Comment: th}), nil
		}
	}
	return nil, storeErr(store.ErrNotFound, "comment")
}

// EditComment implements CommentService. Only the comment's author changes its text: not
// the person whose agent wrote it, nor team admins (ADR 0037).
func (s *Server) EditComment(ctx context.Context, req *connect.Request[provav1.EditCommentRequest]) (*connect.Response[provav1.EditCommentResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(req.Msg.GetBody())
	if body == "" {
		return nil, invalid("body is required; delete the comment to remove it")
	}
	if err := validateText("body", body, maxCommentBytes); err != nil {
		return nil, err
	}
	c, err := s.st.GetComment(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "comment")
	}
	if _, err := s.loadWritable(ctx, c.ProofID.String()); err != nil {
		return nil, err
	}
	if !mayEdit(p, c.AuthorKind, c.AuthorID) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the comment's author can edit it"))
	}
	saved, err := s.st.EditComment(ctx, p.OrgID, id, body)
	if err != nil {
		return nil, storeErr(err, "comment")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "comment.edit", id.String(), nil)
	return connect.NewResponse(&provav1.EditCommentResponse{Comment: s.toComment(p, saved)}), nil
}

// DeleteComment implements CommentService.
func (s *Server) DeleteComment(ctx context.Context, req *connect.Request[provav1.DeleteCommentRequest]) (*connect.Response[provav1.DeleteCommentResponse], error) {
	p := principal(ctx)
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	c, err := s.st.GetComment(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "comment")
	}
	if _, err := s.loadWritable(ctx, c.ProofID.String()); err != nil {
		return nil, err
	}
	if !mayDelete(p, c.AuthorKind, c.AuthorID) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("you can delete only your own comments; resolve the thread instead"))
	}
	if err := s.st.DeleteComment(ctx, p.OrgID, id); err != nil {
		return nil, storeErr(err, "comment")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "comment.delete", id.String(), nil)
	return connect.NewResponse(&provav1.DeleteCommentResponse{}), nil
}

// commentThread loads a comment the caller may see and returns its thread.
func (s *Server) commentThread(ctx context.Context, idStr, field string) (store.Comment, error) {
	p := principal(ctx)
	id, err := parseID(field, idStr)
	if err != nil {
		return store.Comment{}, err
	}
	c, err := s.st.GetComment(ctx, p.OrgID, id)
	if err != nil {
		return c, storeErr(err, "comment")
	}
	if c.ParentID != uuid.Nil {
		if c, err = s.st.GetComment(ctx, p.OrgID, c.ParentID); err != nil {
			return c, storeErr(err, "comment")
		}
	}
	pr, err := s.st.GetProof(ctx, p.OrgID, c.ProofID)
	if err != nil {
		return c, storeErr(err, "comment")
	}
	// A comment on a proof the caller cannot see is not found (ADR 0018).
	if err := s.checkProofAccess(ctx, pr, false); err != nil {
		return c, storeErr(store.ErrNotFound, "comment")
	}
	return c, nil
}

func unit(v float64) bool { return !math.IsNaN(v) && v >= 0 && v <= 1 }

// mayDelete: any person who reviews (and the operator) deletes any comment, so a review can
// be tidied by whoever runs it; agents and API tokens delete only their own, so they resolve
// a reviewer's comment instead of removing it (ADR 0037), and so do viewers (ADR 0052).
func mayDelete(p *auth.Principal, kind, id string) bool {
	if p == nil || !p.Can(auth.ScopeProofsWrite) {
		return false
	}
	if p.Kind == auth.KindOperator || (p.Kind == auth.KindUser && p.Has(auth.PermReview)) {
		return true
	}
	return mayEdit(p, kind, id)
}

// mayEdit: only the comment's author.
func mayEdit(p *auth.Principal, kind, id string) bool {
	return p != nil && p.Can(auth.ScopeProofsWrite) && p.Has(auth.PermComment) && kind == p.AuthorKind() && id == p.ID
}

// mayResolve: whoever reviews or changes proofs settles any thread; viewers only their own,
// since open blockers hold an approval back (ADR 0052).
func mayResolve(p *auth.Principal, kind, id string) bool {
	if p == nil || !p.Can(auth.ScopeProofsWrite) {
		return false
	}
	return p.Has(auth.PermReview) || p.Has(auth.PermPublish) || mayEdit(p, kind, id)
}

func errResolve() error {
	return connect.NewError(connect.CodePermissionDenied, errors.New("your role in this team resolves only the threads you started"))
}

func (s *Server) toComment(p *auth.Principal, c store.Comment) *provav1.Comment {
	out := &provav1.Comment{
		Id: c.ID.String(), ProofId: c.ProofID.String(), Body: c.Body,
		Author:     &provav1.Author{Kind: reverse(authorNames, c.AuthorKind), Id: c.AuthorID, DisplayName: c.AuthorName},
		CreateTime: ts(c.CreatedAt), EditTime: tsp(c.EditedAt),
		CanDelete: mayDelete(p, c.AuthorKind, c.AuthorID), CanEdit: mayEdit(p, c.AuthorKind, c.AuthorID),
	}
	if c.ParentID != uuid.Nil {
		out.ParentId = c.ParentID.String()
		return out
	}
	out.CanResolve = mayResolve(p, c.AuthorKind, c.AuthorID)
	if c.EvidenceID != uuid.Nil {
		out.EvidenceId = c.EvidenceID.String()
		if c.Pinned {
			out.Pin = &provav1.Pin{X: c.PinX, Y: c.PinY}
		}
		if c.Timed {
			out.TimeRange = &provav1.TimeRange{StartMs: c.StartMS, EndMs: c.EndMS}
		}
	}
	out.Severity, out.Category = reverse(severityNames, c.Severity), reverse(categoryNames, c.Category)
	if c.LaneID != uuid.Nil {
		out.LaneId, out.Criterion = c.LaneID.String(), c.Criterion
	}
	if c.ResolvedAt != nil {
		out.Resolved, out.ResolveTime = true, tsp(c.ResolvedAt)
		out.ResolvedBy = &provav1.Author{Kind: reverse(authorNames, c.ResolvedByKind), Id: c.ResolvedByID, DisplayName: c.ResolvedByName}
	}
	return out
}

// toThreads nests replies under their threads and numbers the threads in order.
func (s *Server) toThreads(p *auth.Principal, all []store.Comment) []*provav1.Comment {
	var threads []*provav1.Comment
	byID := map[uuid.UUID]*provav1.Comment{}
	for _, c := range all {
		if c.ParentID != uuid.Nil {
			continue
		}
		t := s.toComment(p, c)
		t.Number = int32(len(threads) + 1)
		threads = append(threads, t)
		byID[c.ID] = t
	}
	for _, c := range all {
		if t := byID[c.ParentID]; c.ParentID != uuid.Nil && t != nil {
			t.Replies = append(t.Replies, s.toComment(p, c))
		}
	}
	return threads
}
