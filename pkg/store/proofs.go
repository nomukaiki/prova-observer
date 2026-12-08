package store

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Step is one step of a proof.
type Step struct {
	Action, Expected, Actual, Status string
}

// Link is a proof's link to a repository and optional pull request.
type Link struct {
	Repository string // owner/name
	PRNumber   int
	PRTitle    string
	PRURL      string
	CommitSHA  string
}

// Proof is a test scenario.
type Proof struct {
	ID               uuid.UUID
	OrgID            uuid.UUID
	Title            string
	Summary          string
	Preconditions    string
	ExpectedResult   string
	ActualResult     string
	Status           string
	EnvironmentKind  string
	EnvironmentURL   string
	EnvironmentLabel string
	CommitSHA        string
	// App is the application or component tested ("web", "api"); empty when not set.
	App        string
	AuthorKind string
	AuthorID   string
	AuthorName string
	// AuthorSponsorID is the person who sponsors the authoring agent (agents only).
	AuthorSponsorID uuid.UUID
	CreatedAt       time.Time
	UpdatedAt       time.Time
	// Sensitivity is non_production when every evidence item is synthetic.
	Sensitivity   string
	EvidenceCount int
	Steps         []Step
	Links         []Link
	Evidence      []Evidence
	// Previews are up to three ready screenshots, set by ListProofs.
	Previews []Evidence
}

const proofCols = `p.id, p.org_id, p.title, p.summary, p.preconditions, p.expected_result, p.actual_result, p.status, p.environment_kind,
	p.environment_url, p.environment_label, p.commit_sha, p.app, p.author_kind, p.author_id, p.author_name, p.created_at, p.updated_at,
	(SELECT count(*) FROM evidence e WHERE e.proof_id = p.id),
	CASE WHEN ` + nonProduction + ` THEN 'non_production' ELSE 'possibly_sensitive' END,
	COALESCE((SELECT a.sponsor_user_id FROM agents a WHERE p.author_kind = 'agent' AND a.org_id = p.org_id AND a.id::text = p.author_id), '00000000-0000-0000-0000-000000000000'::uuid)`

// nonProduction is true when a proof has evidence and all of it is flagged synthetic.
const nonProduction = `(EXISTS (SELECT 1 FROM evidence e WHERE e.proof_id = p.id)
	AND NOT EXISTS (SELECT 1 FROM evidence e WHERE e.proof_id = p.id AND e.data_source <> 'synthetic'))`

func scanProof(row pgx.Row) (Proof, error) {
	var p Proof
	err := row.Scan(&p.ID, &p.OrgID, &p.Title, &p.Summary, &p.Preconditions, &p.ExpectedResult, &p.ActualResult, &p.Status, &p.EnvironmentKind,
		&p.EnvironmentURL, &p.EnvironmentLabel, &p.CommitSHA, &p.App, &p.AuthorKind, &p.AuthorID, &p.AuthorName, &p.CreatedAt, &p.UpdatedAt,
		&p.EvidenceCount, &p.Sensitivity, &p.AuthorSponsorID)
	return p, notFound(err)
}

// CreateProof inserts a proof with its steps.
func (s *Store) CreateProof(ctx context.Context, p Proof) (uuid.UUID, error) {
	p.ID = newID()
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if p.Status == "" {
		p.Status = "draft"
	}
	if p.EnvironmentKind == "" {
		p.EnvironmentKind = "local"
	}
	_, err = tx.Exec(ctx, `INSERT INTO proofs (id, org_id, title, summary, preconditions, expected_result, actual_result, status,
		environment_kind, environment_url, environment_label, commit_sha, author_kind, author_id, author_name, app)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
		p.ID, p.OrgID, p.Title, p.Summary, p.Preconditions, p.ExpectedResult, p.ActualResult, p.Status,
		p.EnvironmentKind, p.EnvironmentURL, p.EnvironmentLabel, p.CommitSHA, p.AuthorKind, p.AuthorID, p.AuthorName, p.App)
	if err != nil {
		return uuid.Nil, err
	}
	if err := insertSteps(ctx, tx, p.ID, p.Steps); err != nil {
		return uuid.Nil, err
	}
	return p.ID, tx.Commit(ctx)
}

func insertSteps(ctx context.Context, tx pgx.Tx, id uuid.UUID, steps []Step) error {
	for i, st := range steps {
		if _, err := tx.Exec(ctx, `INSERT INTO proof_steps (proof_id, position, action, expected, actual, status) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, i+1, st.Action, st.Expected, st.Actual, st.Status); err != nil {
			return err
		}
	}
	return nil
}

// ProofUpdate holds the fields to change; nil pointers stay unchanged.
type ProofUpdate struct {
	Title, Summary, Preconditions, ExpectedResult, ActualResult *string
	Status                                                      *string
	EnvironmentKind, EnvironmentURL, EnvironmentLabel           *string
	CommitSHA                                                   *string
	App                                                         *string
	Steps                                                       *[]Step
}

// UpdateProof changes a proof of the team.
func (s *Store) UpdateProof(ctx context.Context, org, id uuid.UUID, u ProofUpdate) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	sets := []string{"updated_at = now()"}
	args := []any{org, id}
	add := func(col string, v *string) {
		if v != nil {
			args = append(args, *v)
			sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
		}
	}
	add("title", u.Title)
	add("summary", u.Summary)
	add("preconditions", u.Preconditions)
	add("expected_result", u.ExpectedResult)
	add("actual_result", u.ActualResult)
	add("status", u.Status)
	add("environment_kind", u.EnvironmentKind)
	add("environment_url", u.EnvironmentURL)
	add("environment_label", u.EnvironmentLabel)
	add("commit_sha", u.CommitSHA)
	add("app", u.App)
	tag, err := tx.Exec(ctx, `UPDATE proofs SET `+strings.Join(sets, ", ")+` WHERE org_id = $1 AND id = $2`, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if u.Steps != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM proof_steps WHERE proof_id = $1`, id); err != nil {
			return err
		}
		if err := insertSteps(ctx, tx, id, *u.Steps); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// GetProof returns a proof of the team with steps, links and evidence.
func (s *Store) GetProof(ctx context.Context, org, id uuid.UUID) (Proof, error) {
	p, err := scanProof(s.PG.QueryRow(ctx, `SELECT `+proofCols+` FROM proofs p WHERE p.org_id = $1 AND p.id = $2`, org, id))
	if err != nil {
		return p, err
	}
	rows, err := s.PG.Query(ctx, `SELECT action, expected, actual, status FROM proof_steps WHERE proof_id = $1 ORDER BY position`, id)
	if err != nil {
		return p, err
	}
	p.Steps, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Step, error) {
		var st Step
		return st, r.Scan(&st.Action, &st.Expected, &st.Actual, &st.Status)
	})
	if err != nil {
		return p, err
	}
	links, err := s.linksOf(ctx, []uuid.UUID{id})
	if err != nil {
		return p, err
	}
	p.Links = links[id]
	p.Evidence, err = s.ListEvidence(ctx, org, id)
	return p, err
}

func (s *Store) linksOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]Link, error) {
	rows, err := s.PG.Query(ctx, `SELECT l.proof_id, r.owner || '/' || r.name, COALESCE(pr.number, 0), COALESCE(pr.title, ''), COALESCE(pr.url, ''), l.commit_sha
		FROM proof_links l JOIN repositories r ON r.id = l.repository_id LEFT JOIN pull_requests pr ON pr.id = l.pull_request_id
		WHERE l.proof_id = ANY($1) ORDER BY l.created_at`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]Link{}
	for rows.Next() {
		var id uuid.UUID
		var l Link
		if err := rows.Scan(&id, &l.Repository, &l.PRNumber, &l.PRTitle, &l.PRURL, &l.CommitSHA); err != nil {
			return nil, err
		}
		out[id] = append(out[id], l)
	}
	return out, rows.Err()
}

// ProofFilter selects proofs in ListProofs.
type ProofFilter struct {
	Owner, Name string
	PRNumber    int
	Status      string
	AuthorKind  string
	Sensitivity string
	App         string
	PageSize    int32
	PageToken   string
}

// ListProofs lists the team's proofs, newest first, with links but without evidence.
func (s *Store) ListProofs(ctx context.Context, org uuid.UUID, f ProofFilter) ([]Proof, string, error) {
	where := []string{"p.org_id = $1"}
	args := []any{org}
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	if f.Owner != "" {
		cond := `EXISTS (SELECT 1 FROM proof_links l JOIN repositories r ON r.id = l.repository_id LEFT JOIN pull_requests pr ON pr.id = l.pull_request_id
			WHERE l.proof_id = p.id AND lower(r.owner) = lower(` + arg(f.Owner) + `) AND lower(r.name) = lower(` + arg(f.Name) + `)`
		if f.PRNumber > 0 {
			cond += ` AND pr.number = ` + arg(f.PRNumber)
		}
		where = append(where, cond+")")
	}
	if f.Status != "" {
		where = append(where, "p.status = "+arg(f.Status))
	}
	if f.AuthorKind != "" {
		where = append(where, "p.author_kind = "+arg(f.AuthorKind))
	}
	if f.App != "" {
		where = append(where, "lower(p.app) = lower("+arg(f.App)+")")
	}
	switch f.Sensitivity {
	case "non_production":
		where = append(where, nonProduction)
	case "possibly_sensitive":
		where = append(where, "NOT ("+nonProduction+")")
	}
	if f.PageToken != "" {
		ts, id, err := decodeCursor(f.PageToken)
		if err != nil {
			return nil, "", err
		}
		where = append(where, fmt.Sprintf("(p.created_at, p.id) < (%s, %s)", arg(ts), arg(id)))
	}
	limit := clampPage(f.PageSize)
	q := `SELECT ` + proofCols + ` FROM proofs p WHERE ` + strings.Join(where, " AND ") + ` ORDER BY p.created_at DESC, p.id DESC LIMIT ` + itoa(limit+1)
	rows, err := s.PG.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []Proof
	for rows.Next() {
		p, err := scanProof(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	ids := make([]uuid.UUID, len(out))
	for i, p := range out {
		ids[i] = p.ID
	}
	links, err := s.linksOf(ctx, ids)
	if err != nil {
		return nil, "", err
	}
	previews, err := s.previewsOf(ctx, org, ids)
	if err != nil {
		return nil, "", err
	}
	for i := range out {
		out[i].Links = links[out[i].ID]
		out[i].Previews = previews[out[i].ID]
	}
	return out, next, nil
}

func encodeCursor(t time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeCursor(c string) (time.Time, uuid.UUID, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("invalid page token")
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok {
		return time.Time{}, uuid.Nil, fmt.Errorf("invalid page token")
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("invalid page token")
	}
	u, err := uuid.Parse(id)
	return t, u, err
}

// DeleteProof deletes a proof of the team and returns the storage keys of its evidence.
func (s *Store) DeleteProof(ctx context.Context, org, id uuid.UUID) ([]string, error) {
	rows, err := s.PG.Query(ctx, `SELECT storage_key FROM evidence WHERE org_id = $1 AND proof_id = $2 AND storage_key <> ''`, org, id)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	tag, err := s.PG.Exec(ctx, `DELETE FROM proofs WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return keys, nil
}

// previewsOf returns up to three ready screenshots per proof, in step order.
func (s *Store) previewsOf(ctx context.Context, org uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]Evidence, error) {
	out := map[uuid.UUID][]Evidence{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.PG.Query(ctx, `SELECT `+evidenceCols+` FROM (
			SELECT *, row_number() OVER (PARTITION BY proof_id ORDER BY CASE WHEN step = 0 THEN 1 ELSE 0 END, step, created_at, id) AS n
			FROM evidence WHERE org_id = $1 AND proof_id = ANY($2) AND kind = 'screenshot' AND state = 'ready' AND storage_key <> ''
		) e WHERE n <= 3 ORDER BY proof_id, n`, org, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvidence(rows)
		if err != nil {
			return nil, err
		}
		out[e.ProofID] = append(out[e.ProofID], e)
	}
	return out, rows.Err()
}

// MoveProofs sets the app of the team's proofs ids. It changes all of them or none.
func (s *Store) MoveProofs(ctx context.Context, org uuid.UUID, ids []uuid.UUID, app string) error {
	_, err := s.PG.Exec(ctx, `UPDATE proofs SET app = $3, updated_at = now() WHERE org_id = $1 AND id = ANY($2) AND app <> $3`, org, ids, app)
	return err
}

// ProofsOfPullRequest returns the proofs linked to a pull request (for its comment).
func (s *Store) ProofsOfPullRequest(ctx context.Context, prID uuid.UUID) ([]Proof, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+proofCols+` FROM proofs p WHERE p.id IN (SELECT proof_id FROM proof_links WHERE pull_request_id = $1) ORDER BY p.created_at`, prID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Proof
	for rows.Next() {
		p, err := scanProof(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AppCount is an app name used on proofs and how many proofs carry it.
type AppCount struct {
	Name       string
	ProofCount int
}

// ListApps returns the app names set on the team's proofs, sorted by name. With owner and
// name set, only proofs linked to that repository count.
func (s *Store) ListApps(ctx context.Context, org uuid.UUID, owner, name string) ([]AppCount, error) {
	q := `SELECT min(p.app), count(*) FROM proofs p WHERE p.org_id = $1 AND p.app <> ''`
	args := []any{org}
	if owner != "" {
		q += ` AND EXISTS (SELECT 1 FROM proof_links l JOIN repositories r ON r.id = l.repository_id
			WHERE l.proof_id = p.id AND lower(r.owner) = lower($2) AND lower(r.name) = lower($3))`
		args = append(args, owner, name)
	}
	rows, err := s.PG.Query(ctx, q+` GROUP BY lower(p.app) ORDER BY lower(p.app)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppCount
	for rows.Next() {
		var a AppCount
		if err := rows.Scan(&a.Name, &a.ProofCount); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
