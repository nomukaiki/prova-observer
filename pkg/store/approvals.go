package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// JobPRApprove approves an approved proof's pull requests on GitHub, or dismisses those
// approvals once the proof's approval is undone or changed (ADR 0037).
const JobPRApprove = "pr_approve"

// PRApproval is an approving review the GitHub App submitted on a pull request after a
// person approved a proof (ADR 0037).
type PRApproval struct {
	ID            uuid.UUID
	ProofID       uuid.UUID
	PullRequestID uuid.UUID
	Repository    string // owner/name
	Number        int
	// ReviewedAt is the proof review it follows (proofs.reviewed_at when submitted).
	ReviewedAt time.Time
	ReviewID   int64
	ReviewURL  string
	// Approver is who asked for it; the zero Actor when Prova approved on its own.
	Approver    Actor
	CreatedAt   time.Time
	DismissedAt *time.Time
}

const prApprovalCols = `a.id, a.proof_id, a.pull_request_id, r.owner || '/' || r.name, p.number, a.reviewed_at, a.review_id, a.review_url,
	a.approver_kind, a.approver_id, a.approver_name, a.created_at, a.dismissed_at
	FROM proof_pr_approvals a JOIN pull_requests p ON p.id = a.pull_request_id JOIN repositories r ON r.id = p.repository_id`

func (s *Store) prApprovals(ctx context.Context, where string, args ...any) ([]PRApproval, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+prApprovalCols+` WHERE `+where+` ORDER BY a.created_at, a.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PRApproval
	for rows.Next() {
		var a PRApproval
		if err := rows.Scan(&a.ID, &a.ProofID, &a.PullRequestID, &a.Repository, &a.Number, &a.ReviewedAt, &a.ReviewID, &a.ReviewURL,
			&a.Approver.Kind, &a.Approver.ID, &a.Approver.Name, &a.CreatedAt, &a.DismissedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PRApprovals lists the approvals submitted for a proof's review at reviewedAt that were not
// dismissed, oldest first.
func (s *Store) PRApprovals(ctx context.Context, proofID uuid.UUID, reviewedAt time.Time) ([]PRApproval, error) {
	return s.prApprovals(ctx, `a.proof_id = $1 AND a.reviewed_at = $2 AND a.dismissed_at IS NULL`, proofID, reviewedAt)
}

// StalePRApprovals lists a proof's approvals that are not dismissed and do not follow its
// current approval: reviewedAt is the current approval's time, or nil when the proof is not
// approved now.
func (s *Store) StalePRApprovals(ctx context.Context, proofID uuid.UUID, reviewedAt *time.Time) ([]PRApproval, error) {
	if reviewedAt == nil {
		return s.prApprovals(ctx, `a.proof_id = $1 AND a.dismissed_at IS NULL`, proofID)
	}
	return s.prApprovals(ctx, `a.proof_id = $1 AND a.dismissed_at IS NULL AND a.reviewed_at <> $2`, proofID, *reviewedAt)
}

// SavePRApproval records an approving review.
func (s *Store) SavePRApproval(ctx context.Context, a PRApproval) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO proof_pr_approvals (id, proof_id, pull_request_id, reviewed_at, review_id, review_url, approver_kind, approver_id, approver_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, newID(), a.ProofID, a.PullRequestID, a.ReviewedAt, a.ReviewID, a.ReviewURL, a.Approver.Kind, a.Approver.ID, a.Approver.Name)
	return err
}

// DismissPRApproval marks an approval as dismissed.
func (s *Store) DismissPRApproval(ctx context.Context, id uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `UPDATE proof_pr_approvals SET dismissed_at = now() WHERE id = $1 AND dismissed_at IS NULL`, id)
	return err
}
