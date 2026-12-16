package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Comment is a review comment on a proof (ADR 0023). A thread has no ParentID.
type Comment struct {
	ID         uuid.UUID
	OrgID      uuid.UUID
	ProofID    uuid.UUID
	ParentID   uuid.UUID // uuid.Nil for a thread
	EvidenceID uuid.UUID // uuid.Nil when not about a screenshot
	// Pinned reports whether PinX and PinY (0..1 of the image size) are set.
	Pinned         bool
	PinX, PinY     float64
	Body           string
	AuthorKind     string
	AuthorID       string
	AuthorName     string
	ResolvedAt     *time.Time
	ResolvedByKind string
	ResolvedByID   string
	ResolvedByName string
	CreatedAt      time.Time
	// EditedAt is when the author last changed Body; nil if never.
	EditedAt *time.Time
	// Timed reports whether StartMS and EndMS (milliseconds into a video) are set: the
	// stretch of the video the thread is about (ADR 0041).
	Timed          bool
	StartMS, EndMS int64
	// Severity ("blocker", "major", "minor") and Category ("flow", "visual", "copy",
	// "accessibility", "other") of a review thread; empty when not set (ADR 0043).
	Severity string
	Category string
	// LaneID and Criterion say which review lane, and which of its criteria, a thread comes
	// from (ADR 0044); uuid.Nil and "" when not set.
	LaneID    uuid.UUID
	Criterion string
}

// Comment severities (ADR 0043).
const (
	SeverityBlocker = "blocker"
	SeverityMajor   = "major"
	SeverityMinor   = "minor"
)

const commentCols = `c.id, c.org_id, c.proof_id, COALESCE(c.parent_id, '00000000-0000-0000-0000-000000000000'::uuid),
	COALESCE(c.evidence_id, '00000000-0000-0000-0000-000000000000'::uuid), c.pin_x IS NOT NULL, COALESCE(c.pin_x, 0), COALESCE(c.pin_y, 0),
	c.body, c.author_kind, c.author_id, c.author_name,
	c.resolved_at, c.resolved_by_kind, c.resolved_by_id, c.resolved_by_name, c.created_at, c.edited_at,
	c.time_start_ms IS NOT NULL, COALESCE(c.time_start_ms, 0), COALESCE(c.time_end_ms, 0), c.severity, c.category,
	COALESCE(c.lane_id, '00000000-0000-0000-0000-000000000000'::uuid), c.criterion`

func scanComment(row pgx.Row) (Comment, error) {
	var c Comment
	err := row.Scan(&c.ID, &c.OrgID, &c.ProofID, &c.ParentID, &c.EvidenceID, &c.Pinned, &c.PinX, &c.PinY,
		&c.Body, &c.AuthorKind, &c.AuthorID, &c.AuthorName,
		&c.ResolvedAt, &c.ResolvedByKind, &c.ResolvedByID, &c.ResolvedByName, &c.CreatedAt, &c.EditedAt,
		&c.Timed, &c.StartMS, &c.EndMS, &c.Severity, &c.Category, &c.LaneID, &c.Criterion)
	return c, notFound(err)
}

func nullID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// CreateComment stores a comment. A thread's evidence must belong to its proof; a reply
// must name a thread of the same proof (otherwise ErrNotFound).
func (s *Store) CreateComment(ctx context.Context, c Comment) (Comment, error) {
	c.ID = newID()
	var px, py *float64
	if c.Pinned {
		px, py = &c.PinX, &c.PinY
	}
	var t0, t1 *int64
	if c.Timed {
		t0, t1 = &c.StartMS, &c.EndMS
	}
	// The WHERE clause checks that the proof, the thread and the screenshot belong together.
	tag, err := s.PG.Exec(ctx, `INSERT INTO proof_comments (id, org_id, proof_id, parent_id, evidence_id, pin_x, pin_y, body, author_kind, author_id, author_name, time_start_ms, time_end_ms, severity, category, lane_id, criterion)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
		WHERE EXISTS (SELECT 1 FROM proofs WHERE org_id = $2 AND id = $3)
		  AND ($4::uuid IS NULL OR EXISTS (SELECT 1 FROM proof_comments WHERE org_id = $2 AND proof_id = $3 AND id = $4 AND parent_id IS NULL))
		  AND ($5::uuid IS NULL OR EXISTS (SELECT 1 FROM evidence WHERE org_id = $2 AND proof_id = $3 AND id = $5))
		  AND ($16::uuid IS NULL OR EXISTS (SELECT 1 FROM review_lanes WHERE org_id = $2 AND id = $16))`,
		c.ID, c.OrgID, c.ProofID, nullID(c.ParentID), nullID(c.EvidenceID), px, py, c.Body, c.AuthorKind, c.AuthorID, c.AuthorName, t0, t1, c.Severity, c.Category, nullID(c.LaneID), c.Criterion)
	if err != nil {
		return c, err
	}
	if tag.RowsAffected() == 0 {
		return c, ErrNotFound
	}
	return s.GetComment(ctx, c.OrgID, c.ID)
}

// GetComment returns one comment of the team.
func (s *Store) GetComment(ctx context.Context, org, id uuid.UUID) (Comment, error) {
	return scanComment(s.PG.QueryRow(ctx, `SELECT `+commentCols+` FROM proof_comments c WHERE c.org_id = $1 AND c.id = $2`, org, id))
}

// ListComments returns every comment of a proof (threads and replies), oldest first.
func (s *Store) ListComments(ctx context.Context, org, proofID uuid.UUID) ([]Comment, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+commentCols+` FROM proof_comments c WHERE c.org_id = $1 AND c.proof_id = $2 ORDER BY c.created_at, c.id`, org, proofID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolveComment resolves (by is who) or reopens (by is nil) a thread.
func (s *Store) ResolveComment(ctx context.Context, org, thread uuid.UUID, resolved bool, kind, id, name string) error {
	var tag interface{ RowsAffected() int64 }
	var err error
	if resolved {
		tag, err = s.PG.Exec(ctx, `UPDATE proof_comments SET resolved_at = COALESCE(resolved_at, now()), resolved_by_kind = $3, resolved_by_id = $4, resolved_by_name = $5
			WHERE org_id = $1 AND id = $2 AND parent_id IS NULL`, org, thread, kind, id, name)
	} else {
		tag, err = s.PG.Exec(ctx, `UPDATE proof_comments SET resolved_at = NULL, resolved_by_kind = '', resolved_by_id = '', resolved_by_name = ''
			WHERE org_id = $1 AND id = $2 AND parent_id IS NULL`, org, thread)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// EditComment replaces a comment's text and records when; the same text changes nothing.
func (s *Store) EditComment(ctx context.Context, org, id uuid.UUID, body string) (Comment, error) {
	if _, err := s.PG.Exec(ctx, `UPDATE proof_comments SET body = $3, edited_at = now()
		WHERE org_id = $1 AND id = $2 AND body IS DISTINCT FROM $3`, org, id, body); err != nil {
		return Comment{}, err
	}
	return s.GetComment(ctx, org, id)
}

// DeleteComment deletes a comment and, for a thread, its replies.
func (s *Store) DeleteComment(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `DELETE FROM proof_comments WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
