package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Regression checks (ADR 0058): the approved proofs of an application that later changes must
// not break, and what happened to them when they were gone through again for a later proof.

// Results of going through a check again.
const (
	RegressionHolds   = "holds"
	RegressionBroken  = "broken"
	RegressionChanged = "changed"
)

// Whether a proof is a check (RegressionCheckState).
const (
	CheckActive   = "active"
	CheckExcluded = "excluded"
)

// RegressionResult is what happened to one check for a later proof.
type RegressionResult struct {
	CheckID     uuid.UUID
	Result      string
	Note        string
	EvidenceIDs []uuid.UUID
	// Check and Previews (the approved screenshots) are set by RegressionResults.
	Check    ProofRef
	Previews []Evidence
}

// acceptedExpr is true for a proof (alias a) whose behaviour is approved and shipped: it
// passed, was approved, is neither deleted nor closed by a person, and one of its pull
// requests is merged or it has none.
func acceptedExpr(a string) string {
	return `(` + a + `.review = 'approved' AND ` + a + `.status = 'passed' AND ` + a + `.deleted_at IS NULL AND ` + a + `.closed_at IS NULL
	AND (NOT EXISTS (SELECT 1 FROM proof_links sl WHERE sl.proof_id = ` + a + `.id AND sl.pull_request_id IS NOT NULL)
		OR EXISTS (SELECT 1 FROM proof_links sl JOIN pull_requests sq ON sq.id = sl.pull_request_id WHERE sl.proof_id = ` + a + `.id AND sq.state = 'merged')))`
}

// checkExpr is true when proof p is a regression check unless a person took it out: it is
// accepted, and no accepted proof replaces it, whether by superseding it (directly or through
// proofs that were sent back) or by changing its behaviour on purpose. A replacement that is
// not accepted yet leaves the check in place.
var checkExpr = `(` + acceptedExpr("p") + `
	AND NOT EXISTS (WITH RECURSIVE later AS (
			SELECT s.id FROM proofs s WHERE s.supersedes_id = p.id
			UNION SELECT s.id FROM proofs s JOIN later l ON s.supersedes_id = l.id)
		SELECT 1 FROM later l JOIN proofs n ON n.id = l.id WHERE ` + acceptedExpr("n") + `)
	AND NOT EXISTS (SELECT 1 FROM proof_regressions g JOIN proofs n ON n.id = g.proof_id
		WHERE g.check_id = p.id AND g.result = 'changed' AND ` + acceptedExpr("n") + `))`

// RegressionChecks returns the checks of the app called app, latest approval first, with
// steps, links and previews.
func (s *Store) RegressionChecks(ctx context.Context, org uuid.UUID, app string) ([]Proof, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+proofCols+` FROM proofs p WHERE p.org_id = $1 AND p.app <> '' AND lower(p.app) = lower($2)
		AND NOT p.regression_excluded AND `+checkExpr+` ORDER BY p.reviewed_at DESC, p.id DESC`, org, app)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Proof, error) { return scanProof(r) })
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(out))
	at := map[uuid.UUID]int{}
	for i, p := range out {
		ids[i], at[p.ID] = p.ID, i
	}
	steps, err := s.PG.Query(ctx, `SELECT proof_id, action, expected, actual, status FROM proof_steps WHERE proof_id = ANY($1) ORDER BY proof_id, position`, ids)
	if err != nil {
		return nil, err
	}
	defer steps.Close()
	for steps.Next() {
		var id uuid.UUID
		var st Step
		if err := steps.Scan(&id, &st.Action, &st.Expected, &st.Actual, &st.Status); err != nil {
			return nil, err
		}
		out[at[id]].Steps = append(out[at[id]].Steps, st)
	}
	if err := steps.Err(); err != nil {
		return nil, err
	}
	links, err := s.linksOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	previews, err := s.previewsOf(ctx, org, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Links, out[i].Previews = links[out[i].ID], previews[out[i].ID]
	}
	return out, nil
}

// CheckState says whether a proof is a check: CheckActive, CheckExcluded, or "" when it is
// not one.
func (s *Store) CheckState(ctx context.Context, org, id uuid.UUID) (string, error) {
	var is, excluded bool
	err := s.PG.QueryRow(ctx, `SELECT p.app <> '' AND `+checkExpr+`, p.regression_excluded FROM proofs p WHERE p.org_id = $1 AND p.id = $2`, org, id).Scan(&is, &excluded)
	switch {
	case err != nil:
		return "", notFound(err)
	case !is:
		return "", nil
	case excluded:
		return CheckExcluded, nil
	}
	return CheckActive, nil
}

// SetCheckExcluded takes a proof out of the checks, or puts it back.
func (s *Store) SetCheckExcluded(ctx context.Context, org, id uuid.UUID, excluded bool) error {
	tag, err := s.PG.Exec(ctx, `UPDATE proofs SET regression_excluded = $3 WHERE org_id = $1 AND id = $2`, org, id, excluded)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveRegressionResults adds or replaces results on a proof; an empty Result removes one. It
// saves all of them or none.
func (s *Store) SaveRegressionResults(ctx context.Context, proof uuid.UUID, results []RegressionResult) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, r := range results {
		if r.Result == "" {
			_, err = tx.Exec(ctx, `DELETE FROM proof_regressions WHERE proof_id = $1 AND check_id = $2`, proof, r.CheckID)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO proof_regressions (proof_id, check_id, result, note, evidence_ids) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (proof_id, check_id) DO UPDATE SET result = EXCLUDED.result, note = EXCLUDED.note, evidence_ids = EXCLUDED.evidence_ids, created_at = now()`,
				proof, r.CheckID, r.Result, r.Note, nonNil(r.EvidenceIDs))
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

const refCols = `p.id, p.title, p.status, p.review, CASE WHEN p.deleted_at IS NULL THEN '' ELSE 'deleted' END, p.created_at`

// RegressionResults returns the results recorded on a proof, broken first, then changed, then
// those that hold, leaving out checks of apps rd may not see.
func (s *Store) RegressionResults(ctx context.Context, org, proof uuid.UUID, rd Reader) ([]RegressionResult, error) {
	q := `SELECT g.result, g.note, g.evidence_ids, ` + refCols + ` FROM proof_regressions g JOIN proofs p ON p.id = g.check_id
		WHERE p.org_id = $1 AND g.proof_id = $2`
	args := []any{org, proof}
	if rd.Limited() {
		args = append(args, rd.UserID)
		q += ` AND ` + visibleExpr("$3")
	}
	rows, err := s.PG.Query(ctx, q+` ORDER BY CASE g.result WHEN 'broken' THEN 0 WHEN 'changed' THEN 1 ELSE 2 END, p.reviewed_at DESC, p.id`, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (RegressionResult, error) {
		var x RegressionResult
		c := &x.Check
		err := r.Scan(&x.Result, &x.Note, &x.EvidenceIDs, &c.ID, &c.Title, &c.Status, &c.Review, &c.Folder, &c.CreatedAt)
		x.CheckID = c.ID
		return x, err
	})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(out))
	for i, r := range out {
		ids[i] = r.CheckID
	}
	previews, err := s.previewsOf(ctx, org, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Previews = previews[out[i].CheckID]
	}
	return out, nil
}

// UncheckedChecks returns the checks of p's app that were there when p was created and have no
// result on it, except those p itself replaces.
func (s *Store) UncheckedChecks(ctx context.Context, p Proof) ([]ProofRef, error) {
	if p.App == "" {
		return nil, nil
	}
	rows, err := s.PG.Query(ctx, `WITH RECURSIVE earlier AS (
			SELECT supersedes_id AS id FROM proofs WHERE id = $3
			UNION SELECT o.supersedes_id FROM proofs o JOIN earlier e ON o.id = e.id)
		SELECT `+refCols+` FROM proofs p WHERE p.org_id = $1 AND lower(p.app) = lower($2) AND p.id <> $3 AND NOT p.regression_excluded
			AND p.reviewed_at < $4 AND `+checkExpr+`
			AND (NOT EXISTS (SELECT 1 FROM proof_links ml WHERE ml.proof_id = p.id AND ml.pull_request_id IS NOT NULL)
				OR EXISTS (SELECT 1 FROM proof_links ml JOIN pull_requests mq ON mq.id = ml.pull_request_id
					WHERE ml.proof_id = p.id AND mq.state = 'merged' AND COALESCE(mq.merged_at, p.reviewed_at) < $4))
			AND NOT EXISTS (SELECT 1 FROM earlier e WHERE e.id = p.id)
			AND NOT EXISTS (SELECT 1 FROM proof_regressions g WHERE g.proof_id = $3 AND g.check_id = p.id)
		ORDER BY p.reviewed_at DESC, p.id`, p.OrgID, p.App, p.ID, p.CreatedAt)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProofRef, error) {
		var c ProofRef
		return c, r.Scan(&c.ID, &c.Title, &c.Status, &c.Review, &c.Folder, &c.CreatedAt)
	})
}
