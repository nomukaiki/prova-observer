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
	// PRState is "open", "draft", "merged" or "closed"; empty until synced.
	PRState string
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
	// Version names what was tested when there is no commit, such as "v3".
	Version string
	// WithoutRepository: the proof's app has no repository and the proof links to none
	// (ADR 0055), so its review finishes it.
	WithoutRepository bool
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
	// Folder is "inbox", "merged" or "closed", from the state of the linked pull requests.
	Folder string
	// ViewedAt is when the viewer last opened the proof (ListProofs with a viewer); nil
	// when not viewed.
	ViewedAt *time.Time
	// DeletedAt is when the proof went to the trash; nil when it is not deleted.
	DeletedAt *time.Time
	// OpenComments counts the review threads that are not resolved (ADR 0023).
	OpenComments int
	// Review is "approved", "rejected" or empty (ADR 0024); the reviewer fields say who.
	Review       string
	ReviewedAt   *time.Time
	ReviewerKind string
	ReviewerID   string
	ReviewerName string
	ReviewNote   string
	// SupersedesID is the earlier proof this one replaces; uuid.Nil when none.
	SupersedesID uuid.UUID
	// Supersedes and SupersededBy are set by GetProof and ListProofs (see ProofRefs).
	Supersedes   *ProofRef
	SupersededBy []ProofRef
	// ClosedAt is when a person closed the proof; nil when open. Closer* say who.
	ClosedAt   *time.Time
	CloserKind string
	CloserID   string
	CloserName string
	// Deleter* say who moved the proof to the trash; empty when it is not deleted.
	DeleterKind string
	DeleterID   string
	DeleterName string
	// Round is which round of review the proof is: 1, or one more than the proof it
	// supersedes (ADR 0043).
	Round int
	// OpenBlockers counts open threads marked blocker (ADR 0043).
	OpenBlockers int
}

// Actor is who did something to a proof: an author kind ("user", "agent", ...), an id and a
// display name.
type Actor struct {
	Kind, ID, Name string
}

// ProofRef is a short reference to another proof.
type ProofRef struct {
	ID        uuid.UUID
	Title     string
	Status    string
	Review    string
	Folder    string
	CreatedAt time.Time
	// SupersedesID is the proof the referenced proof replaces.
	SupersedesID uuid.UUID
}

// Review verdicts (ADR 0024).
const (
	ReviewApproved = "approved"
	ReviewRejected = "rejected"
	// ReviewChangesRequested asks the agent to change the code and prove it again.
	ReviewChangesRequested = "changes_requested"
	// ReviewNone is a list filter: proofs nobody has reviewed.
	ReviewNone = "none"
)

// Proof folders (ADR 0015).
const (
	FolderInbox  = "inbox"
	FolderMerged = "merged"
	FolderClosed = "closed"
	// FolderDeleted is the trash (ADR 0022); other lists leave its proofs out.
	FolderDeleted = "deleted"
	// FolderArchived is a list filter: merged or closed.
	FolderArchived = "archived"
)

// TrashRetention is how long deleted proofs stay in the trash.
const TrashRetention = 30 * 24 * time.Hour

// live keeps proofs that are not in the trash.
const live = "p.deleted_at IS NULL"

// folderExpr puts a proof in a folder: inbox without pull requests or while any of them is
// open, a draft or not yet synced; merged when all are merged or closed and one is merged;
// closed when all are closed without merging. A proof whose app turned off archiving on
// merge (or close) stays in the inbox (ADR 0017). In an app without a repository, a proof
// without a pull request is finished by its review: merged once approved, closed once a
// newer proof replaces it (ADR 0055).
const folderExpr = `(SELECT CASE
	WHEN p.deleted_at IS NOT NULL THEN 'deleted'
	WHEN p.closed_at IS NOT NULL THEN 'closed'
	WHEN f.v = 'merged' AND EXISTS (SELECT 1 FROM apps fa WHERE fa.org_id = p.org_id AND p.app <> '' AND lower(fa.name) = lower(p.app) AND NOT fa.archive_on_merge) THEN 'inbox'
	WHEN f.v = 'closed' AND EXISTS (SELECT 1 FROM apps fa WHERE fa.org_id = p.org_id AND p.app <> '' AND lower(fa.name) = lower(p.app) AND NOT fa.archive_on_close) THEN 'inbox'
	WHEN f.v = 'inbox' AND (p.review = 'approved' OR EXISTS (SELECT 1 FROM proofs nw WHERE nw.supersedes_id = p.id AND nw.deleted_at IS NULL))
		AND NOT EXISTS (SELECT 1 FROM proof_links fl WHERE fl.proof_id = p.id AND fl.pull_request_id IS NOT NULL)
		AND EXISTS (SELECT 1 FROM apps fa WHERE fa.org_id = p.org_id AND p.app <> '' AND lower(fa.name) = lower(p.app) AND fa.without_repository)
		THEN CASE WHEN p.review = 'approved' THEN 'merged' ELSE 'closed' END
	ELSE f.v END FROM (SELECT ` + prFolderExpr + ` AS v) f)`

// prFolderExpr is the folder from the pull request states alone.
const prFolderExpr = `(CASE
	WHEN NOT EXISTS (SELECT 1 FROM proof_links fl WHERE fl.proof_id = p.id AND fl.pull_request_id IS NOT NULL) THEN 'inbox'
	WHEN EXISTS (SELECT 1 FROM proof_links fl JOIN pull_requests fq ON fq.id = fl.pull_request_id WHERE fl.proof_id = p.id AND fq.state NOT IN ('merged', 'closed')) THEN 'inbox'
	WHEN EXISTS (SELECT 1 FROM proof_links fl JOIN pull_requests fq ON fq.id = fl.pull_request_id WHERE fl.proof_id = p.id AND fq.state = 'merged') THEN 'merged'
	ELSE 'closed' END)`

// standaloneExpr is true for a proof reviewed in Prova alone: its app has no repository and
// the proof links to none (ADR 0055).
const standaloneExpr = `(NOT EXISTS (SELECT 1 FROM proof_links fl WHERE fl.proof_id = p.id)
	AND EXISTS (SELECT 1 FROM apps fa WHERE fa.org_id = p.org_id AND p.app <> '' AND lower(fa.name) = lower(p.app) AND fa.without_repository
		AND NOT EXISTS (SELECT 1 FROM repositories fr WHERE fr.app_id = fa.id)))`

const proofCols = `p.id, p.org_id, p.title, p.summary, p.preconditions, p.expected_result, p.actual_result, p.status, p.environment_kind,
	p.environment_url, p.environment_label, p.commit_sha, p.app, p.author_kind, p.author_id, p.author_name, p.created_at, p.updated_at,
	(SELECT count(*) FROM evidence e WHERE e.proof_id = p.id),
	CASE WHEN ` + nonProduction + ` THEN 'non_production' ELSE 'possibly_sensitive' END,
	COALESCE((SELECT a.sponsor_user_id FROM agents a WHERE p.author_kind = 'agent' AND a.org_id = p.org_id AND a.id::text = p.author_id), '00000000-0000-0000-0000-000000000000'::uuid),
	` + folderExpr + `, p.deleted_at,
	(SELECT count(*) FROM proof_comments c WHERE c.proof_id = p.id AND c.parent_id IS NULL AND c.resolved_at IS NULL),
	p.review, p.reviewed_at, p.reviewer_kind, p.reviewer_id, p.reviewer_name, p.review_note,
	COALESCE(p.supersedes_id, '00000000-0000-0000-0000-000000000000'::uuid),
	p.closed_at, p.closer_kind, p.closer_id, p.closer_name,
	p.deleter_kind, p.deleter_id, p.deleter_name, p.round,
	(SELECT count(*) FROM proof_comments c WHERE c.proof_id = p.id AND c.parent_id IS NULL AND c.resolved_at IS NULL AND c.severity = 'blocker'),
	p.version, ` + standaloneExpr

// nonProduction is true when a proof has evidence and all of it is flagged synthetic.
const nonProduction = `(EXISTS (SELECT 1 FROM evidence e WHERE e.proof_id = p.id)
	AND NOT EXISTS (SELECT 1 FROM evidence e WHERE e.proof_id = p.id AND e.data_source <> 'synthetic'))`

func scanProof(row pgx.Row) (Proof, error) {
	var p Proof
	err := row.Scan(&p.ID, &p.OrgID, &p.Title, &p.Summary, &p.Preconditions, &p.ExpectedResult, &p.ActualResult, &p.Status, &p.EnvironmentKind,
		&p.EnvironmentURL, &p.EnvironmentLabel, &p.CommitSHA, &p.App, &p.AuthorKind, &p.AuthorID, &p.AuthorName, &p.CreatedAt, &p.UpdatedAt,
		&p.EvidenceCount, &p.Sensitivity, &p.AuthorSponsorID, &p.Folder, &p.DeletedAt, &p.OpenComments,
		&p.Review, &p.ReviewedAt, &p.ReviewerKind, &p.ReviewerID, &p.ReviewerName, &p.ReviewNote, &p.SupersedesID,
		&p.ClosedAt, &p.CloserKind, &p.CloserID, &p.CloserName,
		&p.DeleterKind, &p.DeleterID, &p.DeleterName, &p.Round, &p.OpenBlockers,
		&p.Version, &p.WithoutRepository)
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
	var supersedes *uuid.UUID
	if p.SupersedesID != uuid.Nil {
		supersedes = &p.SupersedesID
	}
	_, err = tx.Exec(ctx, `INSERT INTO proofs (id, org_id, title, summary, preconditions, expected_result, actual_result, status,
		environment_kind, environment_url, environment_label, commit_sha, author_kind, author_id, author_name, app, supersedes_id, version, round)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18,
			COALESCE((SELECT o.round + 1 FROM proofs o WHERE o.id = $17 AND o.org_id = $2), 1))`,
		p.ID, p.OrgID, p.Title, p.Summary, p.Preconditions, p.ExpectedResult, p.ActualResult, p.Status,
		p.EnvironmentKind, p.EnvironmentURL, p.EnvironmentLabel, p.CommitSHA, p.AuthorKind, p.AuthorID, p.AuthorName, p.App, supersedes, p.Version)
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
	CommitSHA, Version                                          *string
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
	add("version", u.Version)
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
	rows, err := s.PG.Query(ctx, `SELECT l.proof_id, r.owner || '/' || r.name, COALESCE(pr.number, 0), COALESCE(pr.title, ''), COALESCE(pr.url, ''), l.commit_sha, COALESCE(pr.state, '')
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
		if err := rows.Scan(&id, &l.Repository, &l.PRNumber, &l.PRTitle, &l.PRURL, &l.CommitSHA, &l.PRState); err != nil {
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
	// WithoutApp keeps proofs that have no app.
	WithoutApp bool
	// Folder is FolderInbox, FolderMerged or FolderClosed; empty for all.
	Folder string
	// Viewer is whose viewed state to return ("user:<id>" or "operator"); empty for none.
	Viewer string
	// UnviewedOnly keeps proofs Viewer has not opened (needs Viewer).
	UnviewedOnly bool
	// Review is ReviewApproved, ReviewRejected or ReviewNone; empty for all.
	Review string
	// Reader hides proofs of restricted apps the person is not a member of (ADR 0018).
	Reader Reader
	// WaitingFor keeps proofs that wait for this person's review (ADR 0056).
	WaitingFor uuid.UUID
	PageSize   int32
	PageToken  string
}

// filterWhere returns the conditions shared by ListProofs and CountProofs: everything
// but folder, viewed state and paging.
func filterWhere(org uuid.UUID, f ProofFilter) ([]string, func(any) string, *[]any) {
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
	if f.WithoutApp {
		where = append(where, "p.app = ''")
	}
	if f.Reader.Limited() {
		where = append(where, visibleExpr(arg(f.Reader.UserID)))
	}
	switch f.Review {
	case ReviewNone:
		where = append(where, "p.review = ''")
	case ReviewApproved, ReviewRejected, ReviewChangesRequested:
		where = append(where, "p.review = "+arg(f.Review))
	}
	switch f.Sensitivity {
	case "non_production":
		where = append(where, nonProduction)
	case "possibly_sensitive":
		where = append(where, "NOT ("+nonProduction+")")
	}
	return where, arg, &args
}

// viewedExpr is true when the viewer bound at param has opened the proof.
func viewedExpr(param string) string {
	return `EXISTS (SELECT 1 FROM proof_views v WHERE v.proof_id = p.id AND v.viewer = ` + param + `)`
}

// ListProofs lists the team's proofs, newest first (the trash: last deleted first), with links but without evidence.
func (s *Store) ListProofs(ctx context.Context, org uuid.UUID, f ProofFilter) ([]Proof, string, error) {
	where, arg, args := filterWhere(org, f)
	sortCol := "p.created_at"
	switch f.Folder {
	case "":
		where = append(where, live)
	case FolderDeleted:
		sortCol = "p.deleted_at"
		where = append(where, "p.deleted_at IS NOT NULL")
	case FolderArchived:
		where = append(where, live, folderExpr+" IN ('merged', 'closed')")
	default:
		where = append(where, live, folderExpr+" = "+arg(f.Folder))
	}
	if f.UnviewedOnly && f.Viewer != "" {
		where = append(where, "NOT "+viewedExpr(arg(f.Viewer)))
	}
	if f.WaitingFor != uuid.Nil {
		where = append(where, waitingExpr(arg(f.WaitingFor)))
	}
	if f.PageToken != "" {
		ts, id, err := decodeCursor(f.PageToken)
		if err != nil {
			return nil, "", err
		}
		where = append(where, fmt.Sprintf("(%s, p.id) < (%s, %s)", sortCol, arg(ts), arg(id)))
	}
	limit := clampPage(f.PageSize)
	q := `SELECT ` + proofCols + ` FROM proofs p WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + sortCol + ` DESC, p.id DESC LIMIT ` + itoa(limit+1)
	rows, err := s.PG.Query(ctx, q, *args...)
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
		at := last.CreatedAt
		if f.Folder == FolderDeleted {
			at = *last.DeletedAt
		}
		next = encodeCursor(at, last.ID)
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
	views, err := s.viewsOf(ctx, f.Viewer, ids)
	if err != nil {
		return nil, "", err
	}
	for i := range out {
		out[i].Links = links[out[i].ID]
		out[i].Previews = previews[out[i].ID]
		if t, ok := views[out[i].ID]; ok {
			out[i].ViewedAt = &t
		}
	}
	return out, next, nil
}

// ProofCounts is how many proofs each folder holds.
type ProofCounts struct {
	Inbox, InboxUnviewed, Merged, Closed, Deleted int
	// Waiting counts the proofs that wait for the review of the person CountProofs is given.
	Waiting int
}

// CountProofs counts the proofs that match f's filters, by folder. InboxUnviewed counts
// inbox proofs f.Viewer has not opened (all inbox proofs when Viewer is empty). me is whose
// waiting reviews to count; uuid.Nil for none.
func (s *Store) CountProofs(ctx context.Context, org uuid.UUID, f ProofFilter, me uuid.UUID) (ProofCounts, error) {
	where, arg, args := filterWhere(org, f)
	viewed := "false"
	if f.Viewer != "" {
		viewed = viewedExpr(arg(f.Viewer))
	}
	waiting := "false"
	if me != uuid.Nil {
		waiting = waitingExpr(arg(me))
	}
	var c ProofCounts
	err := s.PG.QueryRow(ctx, `SELECT count(*) FILTER (WHERE folder = 'inbox'), count(*) FILTER (WHERE folder = 'inbox' AND NOT viewed),
			count(*) FILTER (WHERE folder = 'merged'), count(*) FILTER (WHERE folder = 'closed'), count(*) FILTER (WHERE folder = 'deleted'),
			count(*) FILTER (WHERE waiting)
		FROM (SELECT `+folderExpr+` AS folder, `+viewed+` AS viewed, `+waiting+` AS waiting FROM proofs p WHERE `+strings.Join(where, " AND ")+`) x`, *args...).
		Scan(&c.Inbox, &c.InboxUnviewed, &c.Merged, &c.Closed, &c.Deleted, &c.Waiting)
	return c, err
}

// viewsOf returns when viewer last opened each of the proofs.
func (s *Store) viewsOf(ctx context.Context, viewer string, ids []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	out := map[uuid.UUID]time.Time{}
	if viewer == "" || len(ids) == 0 {
		return out, nil
	}
	rows, err := s.PG.Query(ctx, `SELECT proof_id, viewed_at FROM proof_views WHERE viewer = $1 AND proof_id = ANY($2)`, viewer, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var t time.Time
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// ProofViewedAt returns when viewer last opened a proof; nil when never (or no viewer).
func (s *Store) ProofViewedAt(ctx context.Context, viewer string, id uuid.UUID) (*time.Time, error) {
	v, err := s.viewsOf(ctx, viewer, []uuid.UUID{id})
	if t, ok := v[id]; ok {
		return &t, err
	}
	return nil, err
}

// SetProofsViewed marks the team's proofs viewed now by viewer, or removes the mark. Ids of
// other teams' proofs are ignored; it returns how many of the team's proofs changed.
func (s *Store) SetProofsViewed(ctx context.Context, org uuid.UUID, viewer string, ids []uuid.UUID, viewed bool) (int, error) {
	var n int
	var err error
	if viewed {
		err = s.PG.QueryRow(ctx, `WITH up AS (INSERT INTO proof_views (proof_id, viewer)
				SELECT id, $2 FROM proofs WHERE org_id = $1 AND id = ANY($3)
				ON CONFLICT (proof_id, viewer) DO UPDATE SET viewed_at = now() RETURNING 1)
			SELECT count(*) FROM up`, org, viewer, ids).Scan(&n)
	} else {
		err = s.PG.QueryRow(ctx, `WITH del AS (DELETE FROM proof_views WHERE viewer = $2 AND proof_id = ANY($3)
				AND proof_id IN (SELECT id FROM proofs WHERE org_id = $1) RETURNING 1)
			SELECT count(*) FROM del`, org, viewer, ids).Scan(&n)
	}
	return n, err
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

// DeleteProof deletes a proof of the team for good and returns the storage keys of its
// evidence. It leaves a DeletedProof behind (ADR 0028); by is who deleted it, or the zero
// Actor when the trash emptied itself.
func (s *Store) DeleteProof(ctx context.Context, org, id uuid.UUID, by Actor) ([]string, error) {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT storage_key FROM evidence WHERE org_id = $1 AND proof_id = $2 AND storage_key <> ''`, org, id)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	// A proof deleted for good at once was never in the trash: the purger deleted it.
	tag, err := tx.Exec(ctx, `INSERT INTO deleted_proofs (id, org_id, title, app, created_at, deleted_at, deleter_kind, deleter_id, deleter_name,
			purger_kind, purger_id, purger_name, links)
		SELECT p.id, p.org_id, p.title, p.app, p.created_at, COALESCE(p.deleted_at, now()),
			CASE WHEN p.deleted_at IS NULL THEN $3 ELSE p.deleter_kind END,
			CASE WHEN p.deleted_at IS NULL THEN $4 ELSE p.deleter_id END,
			CASE WHEN p.deleted_at IS NULL THEN $5 ELSE p.deleter_name END,
			$3, $4, $5,
			COALESCE((SELECT jsonb_agg(jsonb_build_object('repository', r.owner || '/' || r.name, 'number', COALESCE(q.number, 0),
					'title', COALESCE(q.title, ''), 'url', COALESCE(q.url, '')) ORDER BY l.created_at)
				FROM proof_links l JOIN repositories r ON r.id = l.repository_id LEFT JOIN pull_requests q ON q.id = l.pull_request_id
				WHERE l.proof_id = p.id), '[]')
		FROM proofs p WHERE p.org_id = $1 AND p.id = $2
		ON CONFLICT (id) DO NOTHING`, org, id, by.Kind, by.ID, by.Name)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM proofs WHERE org_id = $1 AND id = $2`, org, id); err != nil {
		return nil, err
	}
	return keys, tx.Commit(ctx)
}

// TrashProof moves a proof of the team to the trash (deleted = true), recording who did
// it, or takes it out (deleted = false). Proofs already in the trash keep their deleter.
func (s *Store) TrashProof(ctx context.Context, org, id uuid.UUID, deleted bool, by Actor) error {
	q := `UPDATE proofs SET deleted_at = NULL, deleter_kind = '', deleter_id = '', deleter_name = '' WHERE org_id = $1 AND id = $2`
	args := []any{org, id}
	if deleted {
		q = `UPDATE proofs SET deleted_at = COALESCE(deleted_at, now()),
			deleter_kind = CASE WHEN deleted_at IS NULL THEN $3 ELSE deleter_kind END,
			deleter_id = CASE WHEN deleted_at IS NULL THEN $4 ELSE deleter_id END,
			deleter_name = CASE WHEN deleted_at IS NULL THEN $5 ELSE deleter_name END
			WHERE org_id = $1 AND id = $2`
		args = append(args, by.Kind, by.ID, by.Name)
	}
	tag, err := s.PG.Exec(ctx, q, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeletedProof is what is left of a proof deleted for good (ADR 0028): enough for an old
// link to say what it was, who deleted it and when.
type DeletedProof struct {
	ID        uuid.UUID
	Title     string
	App       string
	CreatedAt time.Time
	DeletedAt time.Time
	Deleter   Actor
	PurgedAt  time.Time
	// Purger is empty when the trash emptied itself after TrashRetention.
	Purger Actor
	Links  []DeletedProofLink
}

// DeletedProofLink is a repository and pull request a deleted proof was linked to.
type DeletedProofLink struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
}

// GetDeletedProof returns the record of a proof of the team deleted for good.
func (s *Store) GetDeletedProof(ctx context.Context, org, id uuid.UUID) (DeletedProof, error) {
	var d DeletedProof
	err := s.PG.QueryRow(ctx, `SELECT id, title, app, created_at, deleted_at, deleter_kind, deleter_id, deleter_name,
		purged_at, purger_kind, purger_id, purger_name, links FROM deleted_proofs WHERE org_id = $1 AND id = $2`, org, id).
		Scan(&d.ID, &d.Title, &d.App, &d.CreatedAt, &d.DeletedAt, &d.Deleter.Kind, &d.Deleter.ID, &d.Deleter.Name,
			&d.PurgedAt, &d.Purger.Kind, &d.Purger.ID, &d.Purger.Name, &d.Links)
	return d, notFound(err)
}

// TrashedProof is a proof whose time in the trash is over.
type TrashedProof struct {
	OrgID, ID uuid.UUID
}

// ExpiredTrash returns up to limit proofs that went to the trash before before.
func (s *Store) ExpiredTrash(ctx context.Context, before time.Time, limit int) ([]TrashedProof, error) {
	rows, err := s.PG.Query(ctx, `SELECT org_id, id FROM proofs WHERE deleted_at < $1 ORDER BY deleted_at LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TrashedProof, error) {
		var t TrashedProof
		return t, r.Scan(&t.OrgID, &t.ID)
	})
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
	rows, err := s.PG.Query(ctx, `SELECT `+proofCols+` FROM proofs p WHERE p.id IN (SELECT proof_id FROM proof_links WHERE pull_request_id = $1) AND `+live+` ORDER BY p.created_at`, prID)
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

// ListAppLabels returns the app names set on the team's proofs, sorted by name; proofs
// without an app are counted under the empty name, which sorts first. With owner
// and name set, only proofs linked to that repository count.
func (s *Store) ListAppLabels(ctx context.Context, org uuid.UUID, owner, name string, rd Reader) ([]AppCount, error) {
	q := `SELECT min(p.app), count(*) FROM proofs p WHERE p.org_id = $1 AND ` + live
	args := []any{org}
	if rd.Limited() {
		args = append(args, rd.UserID)
		q += ` AND ` + visibleExpr(fmt.Sprintf("$%d", len(args)))
	}
	if owner != "" {
		q += ` AND EXISTS (SELECT 1 FROM proof_links l JOIN repositories r ON r.id = l.repository_id
			WHERE l.proof_id = p.id AND lower(r.owner) = lower($` + itoa(len(args)+1) + `) AND lower(r.name) = lower($` + itoa(len(args)+2) + `))`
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

// ReviewProof sets or clears (verdict "") the review of a proof of the team.
func (s *Store) ReviewProof(ctx context.Context, org, id uuid.UUID, verdict, kind, reviewerID, name, note string) error {
	var tag interface{ RowsAffected() int64 }
	var err error
	if verdict == "" {
		tag, err = s.PG.Exec(ctx, `UPDATE proofs SET review = '', reviewed_at = NULL, reviewer_kind = '', reviewer_id = '', reviewer_name = '', review_note = ''
			WHERE org_id = $1 AND id = $2`, org, id)
	} else {
		tag, err = s.PG.Exec(ctx, `UPDATE proofs SET review = $3, reviewed_at = now(), reviewer_kind = $4, reviewer_id = $5, reviewer_name = $6, review_note = $7
			WHERE org_id = $1 AND id = $2`, org, id, verdict, kind, reviewerID, name, note)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ProofRefs fills Supersedes and SupersededBy on proofs: the proofs they replace and the
// later proofs that replace them, leaving out proofs of apps rd may not see.
func (s *Store) ProofRefs(ctx context.Context, org uuid.UUID, proofs []Proof, rd Reader) error {
	if len(proofs) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(proofs))
	older := make([]uuid.UUID, 0)
	for _, p := range proofs {
		ids = append(ids, p.ID)
		if p.SupersedesID != uuid.Nil {
			older = append(older, p.SupersedesID)
		}
	}
	q := `SELECT p.id, p.title, p.status, p.review, CASE WHEN p.deleted_at IS NULL THEN '' ELSE 'deleted' END, p.created_at,
			COALESCE(p.supersedes_id, '00000000-0000-0000-0000-000000000000'::uuid)
		FROM proofs p WHERE p.org_id = $1 AND (p.id = ANY($2) OR p.supersedes_id = ANY($3))`
	args := []any{org, older, ids}
	if rd.Limited() {
		args = append(args, rd.UserID)
		q += ` AND ` + visibleExpr("$4")
	}
	rows, err := s.PG.Query(ctx, q+` ORDER BY p.created_at, p.id`, args...)
	if err != nil {
		return err
	}
	refs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProofRef, error) {
		var x ProofRef
		return x, r.Scan(&x.ID, &x.Title, &x.Status, &x.Review, &x.Folder, &x.CreatedAt, &x.SupersedesID)
	})
	if err != nil {
		return err
	}
	byID := map[uuid.UUID]ProofRef{}
	later := map[uuid.UUID][]ProofRef{}
	for _, x := range refs {
		byID[x.ID] = x
		if x.SupersedesID != uuid.Nil {
			later[x.SupersedesID] = append(later[x.SupersedesID], x)
		}
	}
	for i := range proofs {
		p := &proofs[i]
		if x, ok := byID[p.SupersedesID]; ok && p.SupersedesID != uuid.Nil {
			p.Supersedes = &x
		}
		p.SupersededBy = later[p.ID]
	}
	return nil
}

// CloseProof closes a proof of the team (closed = true, recording who) or reopens it.
func (s *Store) CloseProof(ctx context.Context, org, id uuid.UUID, closed bool, kind, closerID, name string) error {
	q := `UPDATE proofs SET closed_at = NULL, closer_kind = '', closer_id = '', closer_name = '' WHERE org_id = $1 AND id = $2`
	args := []any{org, id}
	if closed {
		q = `UPDATE proofs SET closed_at = COALESCE(closed_at, now()), closer_kind = $3, closer_id = $4, closer_name = $5 WHERE org_id = $1 AND id = $2`
		args = append(args, kind, closerID, name)
	}
	tag, err := s.PG.Exec(ctx, q, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
