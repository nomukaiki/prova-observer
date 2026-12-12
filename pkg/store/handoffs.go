package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// JobPRHandoff posts the hand-off for a proof sent back on its pull requests (ADR 0031).
const JobPRHandoff = "pr_handoff"

// Handoff is the hand-off for the coding agent posted as a comment on a pull request when a
// person sent a proof back (ADR 0031).
type Handoff struct {
	ProofID       uuid.UUID
	PullRequestID uuid.UUID
	Repository    string // owner/name
	Number        int
	// ReviewedAt is the review it answers (proofs.reviewed_at when posted).
	ReviewedAt time.Time
	CommentID  int64
	CommentURL string
	// Poster is who posted it; the zero Actor when Prova posted it on its own.
	Poster    Actor
	CreatedAt time.Time
}

// Handoffs lists the hand-offs posted for a proof's review at reviewedAt, oldest first.
func (s *Store) Handoffs(ctx context.Context, proofID uuid.UUID, reviewedAt time.Time) ([]Handoff, error) {
	rows, err := s.PG.Query(ctx, `SELECT h.proof_id, h.pull_request_id, r.owner || '/' || r.name, p.number, h.reviewed_at, h.comment_id, h.comment_url,
		h.poster_kind, h.poster_id, h.poster_name, h.created_at
		FROM proof_handoffs h JOIN pull_requests p ON p.id = h.pull_request_id JOIN repositories r ON r.id = p.repository_id
		WHERE h.proof_id = $1 AND h.reviewed_at = $2 ORDER BY h.created_at, h.id`, proofID, reviewedAt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Handoff
	for rows.Next() {
		var h Handoff
		if err := rows.Scan(&h.ProofID, &h.PullRequestID, &h.Repository, &h.Number, &h.ReviewedAt, &h.CommentID, &h.CommentURL,
			&h.Poster.Kind, &h.Poster.ID, &h.Poster.Name, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SaveHandoff records a hand-off comment.
func (s *Store) SaveHandoff(ctx context.Context, h Handoff) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO proof_handoffs (id, proof_id, pull_request_id, reviewed_at, comment_id, comment_url, poster_kind, poster_id, poster_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, newID(), h.ProofID, h.PullRequestID, h.ReviewedAt, h.CommentID, h.CommentURL, h.Poster.Kind, h.Poster.ID, h.Poster.Name)
	return err
}
