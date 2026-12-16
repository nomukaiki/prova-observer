package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Review lanes (ADR 0044): an application's own kinds of review, each with criteria and
// instructions for its reviewers.

// Lane sign-off: who settles a lane.
const (
	SignOffAny    = "any"    // an agent's or a person's verdict
	SignOffPerson = "person" // a person confirms (an agent may give a first verdict)
)

// ErrLaneExists: the application already has a lane with that name.
var ErrLaneExists = errors.New("a lane with that name exists")

// Criterion is one thing a lane checks.
type Criterion struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Category    string `json:"category,omitempty"`
}

// LaneSource is the review expert package a lane was installed from.
type LaneSource struct {
	Location string `json:"location"`
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Digest   string `json:"digest"`
	License  string `json:"license,omitempty"`
	Homepage string `json:"homepage,omitempty"`
	// Modified is set once the team changes the lane after installing it.
	Modified bool `json:"modified,omitempty"`
}

// Lane is a review lane of an application.
type Lane struct {
	ID           uuid.UUID
	OrgID        uuid.UUID
	AppID        uuid.UUID
	Name         string
	Description  string
	Instructions string
	Criteria     []Criterion
	Required     bool
	SignOff      string
	ReviewerIDs  []uuid.UUID
	Source       *LaneSource
	Position     int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Allows reports whether the reviewer client agent may review in the lane.
func (l Lane) Allows(agent uuid.UUID) bool {
	if len(l.ReviewerIDs) == 0 {
		return true
	}
	for _, id := range l.ReviewerIDs {
		if id == agent {
			return true
		}
	}
	return false
}

// HasCriterion reports whether id names one of the lane's criteria.
func (l Lane) HasCriterion(id string) bool {
	for _, c := range l.Criteria {
		if c.ID == id {
			return true
		}
	}
	return false
}

const laneCols = `l.id, l.org_id, l.app_id, l.name, l.description, l.instructions, l.criteria, l.required, l.sign_off,
	l.reviewer_ids, l.source, l.position, l.created_at, l.updated_at`

func scanLane(row pgx.Row) (Lane, error) {
	var l Lane
	var crit, src []byte
	err := row.Scan(&l.ID, &l.OrgID, &l.AppID, &l.Name, &l.Description, &l.Instructions, &crit, &l.Required, &l.SignOff,
		&l.ReviewerIDs, &src, &l.Position, &l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		return l, notFound(err)
	}
	if err := json.Unmarshal(crit, &l.Criteria); err != nil {
		return l, err
	}
	if len(src) > 0 {
		l.Source = &LaneSource{}
		if err := json.Unmarshal(src, l.Source); err != nil {
			return l, err
		}
	}
	return l, nil
}

func collectLanes(rows pgx.Rows, err error) ([]Lane, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Lane
	for rows.Next() {
		l, err := scanLane(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListLanes returns an application's lanes in order.
func (s *Store) ListLanes(ctx context.Context, org, app uuid.UUID) ([]Lane, error) {
	return collectLanes(s.PG.Query(ctx, `SELECT `+laneCols+` FROM review_lanes l WHERE l.org_id = $1 AND l.app_id = $2
		ORDER BY l.position, l.created_at`, org, app))
}

// LanesOfApp returns the lanes of the application named app (proofs name their app), in
// order; none when the name matches no application.
func (s *Store) LanesOfApp(ctx context.Context, org uuid.UUID, app string) ([]Lane, error) {
	if app == "" {
		return nil, nil
	}
	return collectLanes(s.PG.Query(ctx, `SELECT `+laneCols+` FROM review_lanes l JOIN apps a ON a.id = l.app_id
		WHERE l.org_id = $1 AND a.org_id = $1 AND lower(a.name) = lower($2) ORDER BY l.position, l.created_at`, org, app))
}

// GetLane returns one lane of the team.
func (s *Store) GetLane(ctx context.Context, org, id uuid.UUID) (Lane, error) {
	return scanLane(s.PG.QueryRow(ctx, `SELECT `+laneCols+` FROM review_lanes l WHERE l.org_id = $1 AND l.id = $2`, org, id))
}

// SaveLane creates a lane (ID uuid.Nil, placed last) or changes one of the same application.
func (s *Store) SaveLane(ctx context.Context, l Lane) (Lane, error) {
	crit, err := json.Marshal(nonNil(l.Criteria))
	if err != nil {
		return l, err
	}
	var src []byte
	if l.Source != nil {
		if src, err = json.Marshal(l.Source); err != nil {
			return l, err
		}
	}
	if l.ReviewerIDs == nil {
		l.ReviewerIDs = []uuid.UUID{}
	}
	var tag pgconn.CommandTag
	if l.ID == uuid.Nil {
		l.ID = newID()
		tag, err = s.PG.Exec(ctx, `INSERT INTO review_lanes (id, org_id, app_id, name, description, instructions, criteria, required, sign_off, reviewer_ids, source, position)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, COALESCE((SELECT max(position) + 1 FROM review_lanes WHERE app_id = $3), 0)
			WHERE EXISTS (SELECT 1 FROM apps WHERE org_id = $2 AND id = $3)`,
			l.ID, l.OrgID, l.AppID, l.Name, l.Description, l.Instructions, crit, l.Required, l.SignOff, l.ReviewerIDs, src)
	} else {
		tag, err = s.PG.Exec(ctx, `UPDATE review_lanes SET name = $4, description = $5, instructions = $6, criteria = $7, required = $8,
			sign_off = $9, reviewer_ids = $10, source = $11, updated_at = now() WHERE org_id = $2 AND app_id = $3 AND id = $1`,
			l.ID, l.OrgID, l.AppID, l.Name, l.Description, l.Instructions, crit, l.Required, l.SignOff, l.ReviewerIDs, src)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return l, ErrLaneExists
	}
	if err != nil {
		return l, err
	}
	if tag.RowsAffected() == 0 {
		return l, ErrNotFound
	}
	return s.GetLane(ctx, l.OrgID, l.ID)
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// DeleteLane removes a lane and its verdicts; proofs keep the verdicts they already have.
func (s *Store) DeleteLane(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `DELETE FROM review_lanes WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// LaneReview is a verdict in one lane of a proof.
type LaneReview struct {
	ProofID    uuid.UUID
	LaneID     uuid.UUID
	ByPerson   bool
	Verdict    string
	Reviewer   Actor
	Note       string
	ReviewedAt time.Time
}

// LaneReviews returns the lane verdicts of a proof.
func (s *Store) LaneReviews(ctx context.Context, org, proof uuid.UUID) ([]LaneReview, error) {
	rows, err := s.PG.Query(ctx, `SELECT proof_id, lane_id, by_person, verdict, reviewer_kind, reviewer_id, reviewer_name, note, reviewed_at
		FROM proof_lane_reviews WHERE org_id = $1 AND proof_id = $2`, org, proof)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LaneReview
	for rows.Next() {
		var r LaneReview
		if err := rows.Scan(&r.ProofID, &r.LaneID, &r.ByPerson, &r.Verdict, &r.Reviewer.Kind, &r.Reviewer.ID, &r.Reviewer.Name, &r.Note, &r.ReviewedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ErrLaneReviewed: an agent already gave its verdict in the lane.
var ErrLaneReviewed = errors.New("lane already reviewed")

// ReviewLane stores a verdict in a lane. A person's verdict replaces their lane's earlier
// person verdict (an empty verdict clears it); an agent's never replaces one
// (ErrLaneReviewed).
func (s *Store) ReviewLane(ctx context.Context, org uuid.UUID, r LaneReview) error {
	if r.Verdict == "" {
		_, err := s.PG.Exec(ctx, `DELETE FROM proof_lane_reviews WHERE org_id = $1 AND proof_id = $2 AND lane_id = $3 AND by_person = $4`,
			org, r.ProofID, r.LaneID, r.ByPerson)
		return err
	}
	conflict := `DO NOTHING`
	if r.ByPerson {
		conflict = `DO UPDATE SET verdict = EXCLUDED.verdict, reviewer_kind = EXCLUDED.reviewer_kind, reviewer_id = EXCLUDED.reviewer_id,
			reviewer_name = EXCLUDED.reviewer_name, note = EXCLUDED.note, reviewed_at = now()`
	}
	tag, err := s.PG.Exec(ctx, `INSERT INTO proof_lane_reviews (proof_id, lane_id, by_person, org_id, verdict, reviewer_kind, reviewer_id, reviewer_name, note)
		SELECT $2, $3, $4, $1, $5, $6, $7, $8, $9
		WHERE EXISTS (SELECT 1 FROM proofs WHERE org_id = $1 AND id = $2) AND EXISTS (SELECT 1 FROM review_lanes WHERE org_id = $1 AND id = $3)
		ON CONFLICT (proof_id, lane_id, by_person) `+conflict,
		org, r.ProofID, r.LaneID, r.ByPerson, r.Verdict, r.Reviewer.Kind, r.Reviewer.ID, r.Reviewer.Name, r.Note)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if !r.ByPerson {
			return ErrLaneReviewed
		}
		return ErrNotFound
	}
	return nil
}

// OpenLaneBlockers counts a proof's open blocker threads per lane.
func (s *Store) OpenLaneBlockers(ctx context.Context, org, proof uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := s.PG.Query(ctx, `SELECT lane_id, count(*) FROM proof_comments WHERE org_id = $1 AND proof_id = $2 AND lane_id IS NOT NULL
		AND parent_id IS NULL AND resolved_at IS NULL AND severity = 'blocker' GROUP BY lane_id`, org, proof)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
