package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// People in reviews (ADR 0056): owners and reviewers of an application, people asked by name
// to review one proof, and the verdicts each reviewer gave before the proof is settled.

// How many of an application's reviewers must approve a proof (App.ReviewRule).
const (
	ReviewRuleOne = "one"
	ReviewRuleAll = "all"
)

// Why someone is asked to review a proof (ProofReviewer.Source).
const (
	SourceAsked       = "asked"
	SourceApplication = "application"
)

// personName is how u is shown: their name, or else their address without its domain, so
// agents and Slack never see an address.
const personName = `split_part(COALESCE(NULLIF(u.name, ''), u.email), '@', 1)`

// mayReviewExpr is true when team member m may review the proofs of app a (which may be
// NULL): a team role above viewer and, on a restricted app, a team admin or an editor.
const mayReviewExpr = `(m.role IN ('reviewer', 'member', 'owner') AND (a.id IS NULL OR NOT a.restricted OR m.role = 'owner'
	OR EXISTS (SELECT 1 FROM app_members em WHERE em.app_id = a.id AND em.user_id = m.user_id AND em.role = 'editor')))`

// forAppExpr is true when team member m reviews every proof of app a: a reviewer of it, or an
// owner when it has none.
const forAppExpr = `EXISTS (SELECT 1 FROM app_people ap WHERE ap.app_id = a.id AND ap.user_id = m.user_id
	AND (ap.reviewer OR NOT EXISTS (SELECT 1 FROM app_people ar WHERE ar.app_id = a.id AND ar.reviewer)))`

// askedSet is the people whose review proof p asks for (user_id, source, for_app, rule):
// those asked by name, and the app's reviewers (its owners when it has none) nobody took off the proof.
// People who may not review are left out, so a proof never waits for them. for_app marks the
// app's reviewers, also when they were asked by name.
const askedSet = `(SELECT m.user_id, CASE WHEN pr.state = 'asked' THEN 'asked' ELSE 'application' END AS source, ` + forAppExpr + ` AS for_app, COALESCE(a.review_rule, 'one') AS rule,
		pr.by_kind, pr.by_id, pr.by_name, pr.created_at AS asked_at
	FROM memberships m
	LEFT JOIN apps a ON a.org_id = p.org_id AND p.app <> '' AND lower(a.name) = lower(p.app)
	LEFT JOIN proof_reviewers pr ON pr.proof_id = p.id AND pr.user_id = m.user_id
	WHERE m.org_id = p.org_id AND ` + mayReviewExpr + `
		AND (pr.state = 'asked' OR (pr.state IS NULL AND ` + forAppExpr + `)))`

// openExpr is true for a proof reviewers should look at: finished, in the inbox, not settled
// and not replaced.
const openExpr = `(p.review = '' AND p.status <> 'draft' AND p.deleted_at IS NULL
	AND NOT EXISTS (SELECT 1 FROM proofs nw WHERE nw.supersedes_id = p.id AND nw.deleted_at IS NULL)
	AND ` + folderExpr + ` = 'inbox')`

// waitingExpr is true when proof p waits for the review of the person bound at param. It
// agrees with Reviewers, which works it out for everyone on a proof.
func waitingExpr(param string) string {
	return `(EXISTS (SELECT 1 FROM ` + askedSet + ` s WHERE s.user_id = ` + param + `
		AND NOT EXISTS (SELECT 1 FROM proof_votes v WHERE v.proof_id = p.id AND v.reviewer_kind = 'user' AND v.reviewer_id = s.user_id::text)
		AND (s.source = 'asked' OR s.rule = 'all' OR NOT EXISTS (SELECT 1 FROM ` + askedSet + ` o
			WHERE o.for_app AND (o.source = 'asked' OR EXISTS (SELECT 1 FROM proof_votes v
				WHERE v.proof_id = p.id AND v.reviewer_kind = 'user' AND v.reviewer_id = o.user_id::text AND v.verdict = 'approved'))))) AND ` + openExpr + `)`
}

// AppPerson is someone in the team, with what they are to an application.
type AppPerson struct {
	UserID          uuid.UUID
	Name, Email     string
	Owner, Reviewer bool
	CanReview       bool
	// Reason says why not when CanReview is false.
	Reason string
	// AnyOf: one of the waiting people with AnyOf is enough (WaitingPeople only).
	AnyOf bool
}

// AppPeople returns everyone in the team with what they are to app (uuid.Nil: no app), those
// who may review first, then by name.
func (s *Store) AppPeople(ctx context.Context, org, app uuid.UUID) ([]AppPerson, error) {
	rows, err := s.PG.Query(ctx, `SELECT u.id, `+personName+`, u.email, COALESCE(ap.owner, false), COALESCE(ap.reviewer, false), `+mayReviewExpr+` AS ok,
			CASE WHEN `+mayReviewExpr+` THEN ''
				WHEN m.role NOT IN ('reviewer', 'member', 'owner') THEN 'is a viewer in this team'
				WHEN EXISTS (SELECT 1 FROM app_members vm WHERE vm.app_id = a.id AND vm.user_id = m.user_id) THEN 'can only view this application'
				ELSE 'has no access to this application' END
		FROM memberships m JOIN users u ON u.id = m.user_id
		LEFT JOIN apps a ON a.org_id = m.org_id AND a.id = $2
		LEFT JOIN app_people ap ON ap.app_id = a.id AND ap.user_id = m.user_id
		WHERE m.org_id = $1 ORDER BY ok DESC, lower(`+personName+`), u.email`, org, app)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppPerson, error) {
		var p AppPerson
		return p, r.Scan(&p.UserID, &p.Name, &p.Email, &p.Owner, &p.Reviewer, &p.CanReview, &p.Reason)
	})
}

// NamedPeople returns the owners and reviewers of the team's apps, by app and name.
func (s *Store) NamedPeople(ctx context.Context, org uuid.UUID) (map[uuid.UUID][]AppPerson, error) {
	rows, err := s.PG.Query(ctx, `SELECT a.id, u.id, `+personName+`, u.email, ap.owner, ap.reviewer, `+mayReviewExpr+`
		FROM app_people ap JOIN apps a ON a.id = ap.app_id JOIN memberships m ON m.org_id = a.org_id AND m.user_id = ap.user_id JOIN users u ON u.id = m.user_id
		WHERE a.org_id = $1 ORDER BY lower(`+personName+`), u.email`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]AppPerson{}
	for rows.Next() {
		var app uuid.UUID
		var p AppPerson
		if err := rows.Scan(&app, &p.UserID, &p.Name, &p.Email, &p.Owner, &p.Reviewer, &p.CanReview); err != nil {
			return nil, err
		}
		out[app] = append(out[app], p)
	}
	return out, rows.Err()
}

// SetAppPeople replaces the owners and reviewers of an app; rule "" leaves the rule as it is.
// Everyone named must be in the team (ErrNotFound).
func (s *Store) SetAppPeople(ctx context.Context, org, app uuid.UUID, people []AppPerson, rule string) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE apps SET review_rule = COALESCE(NULLIF($3, ''), review_rule), updated_at = now() WHERE org_id = $1 AND id = $2`, org, app, rule)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM app_people WHERE app_id = $1`, app); err != nil {
		return err
	}
	for _, p := range people {
		tag, err := tx.Exec(ctx, `INSERT INTO app_people (app_id, user_id, owner, reviewer)
			SELECT $1, $2, $3, $4 WHERE EXISTS (SELECT 1 FROM memberships WHERE org_id = $5 AND user_id = $2)`, app, p.UserID, p.Owner, p.Reviewer, org)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
	}
	return tx.Commit(ctx)
}

// ProofReviewer is someone asked to review a proof, or who gave a verdict on it.
type ProofReviewer struct {
	Reviewer Actor
	// Source is SourceAsked, SourceApplication, or "" for a verdict nobody asked for.
	Source  string
	AskedBy Actor
	AskedAt *time.Time
	// Vote is their verdict; nil while they have given none.
	Vote *Vote
	// Waiting: the proof still needs them.
	Waiting bool
	// AnyOf: one of the waiting reviewers with AnyOf is enough.
	AnyOf bool
}

// Vote is one reviewer's verdict on the whole proof.
type Vote struct {
	Reviewer      Actor
	Verdict, Note string
	At            time.Time
}

// Reviewers is a proof's reviewers and what an approval still needs.
type Reviewers struct {
	List []ProofReviewer
	// Asked: a person is asked, so an approval nobody asked for does not settle the proof.
	Asked bool
	// Needed: someone asked has not approved yet and must.
	Needed bool
	// Approved is the latest approval; nil when there is none.
	Approved *Vote
}

// Waiting names who the proof waits for, one entry for each review it needs: "Ana", or
// "Bob or Carla" when either is enough.
func (r Reviewers) Waiting() []string {
	var all, one []string
	for _, x := range r.List {
		switch {
		case x.Waiting && x.AnyOf:
			one = append(one, x.Reviewer.Name)
		case x.Waiting:
			all = append(all, x.Reviewer.Name)
		}
	}
	return EachReview(all, one)
}

// EachReview lists the reviews needed: one from each of all, and one from any of one.
func EachReview(all, one []string) []string {
	if len(one) == 0 {
		return all
	}
	return append(slices.Clone(all), strings.Join(one, " or "))
}

// Reviewers returns the reviewers of the team's proofs.
func (s *Store) Reviewers(ctx context.Context, org uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Reviewers, error) {
	out := map[uuid.UUID]Reviewers{}
	if len(ids) == 0 {
		return out, nil
	}
	votes := map[uuid.UUID][]Vote{}
	rows, err := s.PG.Query(ctx, `SELECT v.proof_id, v.reviewer_kind, v.reviewer_id, v.reviewer_name, v.verdict, v.note, v.reviewed_at
		FROM proof_votes v JOIN proofs p ON p.id = v.proof_id WHERE p.org_id = $1 AND p.id = ANY($2) ORDER BY v.reviewed_at`, org, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var v Vote
		if err := rows.Scan(&id, &v.Reviewer.Kind, &v.Reviewer.ID, &v.Reviewer.Name, &v.Verdict, &v.Note, &v.At); err != nil {
			return nil, err
		}
		votes[id] = append(votes[id], v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type asked struct {
		ProofReviewer
		forApp, all bool
	}
	people, open, settled := map[uuid.UUID][]asked{}, map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	rows, err = s.PG.Query(ctx, `SELECT p.id, s.user_id, `+personName+`, s.source, s.for_app, s.rule = 'all', COALESCE(s.by_kind, ''), COALESCE(s.by_id, ''), COALESCE(s.by_name, ''),
			s.asked_at, `+openExpr+`, p.review <> ''
		FROM proofs p CROSS JOIN LATERAL `+askedSet+` s JOIN users u ON u.id = s.user_id
		WHERE p.org_id = $1 AND p.id = ANY($2) ORDER BY s.source = 'asked' DESC, s.asked_at, lower(`+personName+`), u.email`, org, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, user uuid.UUID
		var a asked
		var isOpen, isSettled bool
		if err := rows.Scan(&id, &user, &a.Reviewer.Name, &a.Source, &a.forApp, &a.all, &a.AskedBy.Kind, &a.AskedBy.ID, &a.AskedBy.Name, &a.AskedAt, &isOpen, &isSettled); err != nil {
			return nil, err
		}
		a.Reviewer.Kind, a.Reviewer.ID = "user", user.String()
		open[id], settled[id] = isOpen, isSettled
		people[id] = append(people[id], a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, id := range ids {
		var r Reviewers
		vs := votes[id]
		took := make([]bool, len(vs))
		// One of the app's reviewers has approved, or was asked by name and so must: the others
		// are not needed when one is enough.
		covered := false
		for i := range people[id] {
			a := &people[id][i]
			for j := range vs {
				if vs[j].Reviewer.Kind == a.Reviewer.Kind && vs[j].Reviewer.ID == a.Reviewer.ID {
					a.Vote, took[j] = &vs[j], true
				}
			}
			if a.forApp && (a.Source == SourceAsked || a.Vote != nil && a.Vote.Verdict == ReviewApproved) {
				covered = true
			}
		}
		appWaiting := 0
		for _, a := range people[id] {
			r.Asked = true
			if (a.Vote == nil || a.Vote.Verdict != ReviewApproved) && (a.Source == SourceAsked || a.all || !covered) {
				r.Needed = true
				a.Waiting = open[id] && a.Vote == nil
				if a.AnyOf = a.Waiting && a.Source == SourceApplication && !a.all; a.AnyOf {
					appWaiting++
				}
			}
			// A settled proof keeps who reviewed it and who was asked by name; the
			// application's reviewers may have changed since. An open proof leaves out those it
			// does not need.
			if a.Source == SourceApplication && a.Vote == nil && (settled[id] || !a.all && covered) {
				continue
			}
			r.List = append(r.List, a.ProofReviewer)
		}
		for j := range vs {
			if !took[j] {
				r.List = append(r.List, ProofReviewer{Reviewer: vs[j].Reviewer, Vote: &vs[j]})
			}
			if vs[j].Verdict == ReviewApproved {
				r.Approved = &vs[j]
			}
		}
		if appWaiting == 1 { // nobody to choose from
			for i := range r.List {
				r.List[i].AnyOf = false
			}
		}
		if len(r.List) > 0 || r.Asked {
			out[id] = r
		}
	}
	return out, nil
}

// AskReviewers asks people by name to review a proof (state "asked"), or takes them off it.
func (s *Store) AskReviewers(ctx context.Context, org, proof uuid.UUID, add, remove []uuid.UUID, by Actor) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for state, users := range map[string][]uuid.UUID{"asked": add, "excused": remove} {
		// Someone asked again keeps who asked first.
		if _, err := tx.Exec(ctx, `INSERT INTO proof_reviewers (proof_id, user_id, state, by_kind, by_id, by_name)
			SELECT p.id, m.user_id, $4, $5, $6, $7 FROM proofs p JOIN memberships m ON m.org_id = p.org_id
			WHERE p.org_id = $1 AND p.id = $2 AND m.user_id = ANY($3)
			ON CONFLICT (proof_id, user_id) DO UPDATE SET state = EXCLUDED.state, by_kind = EXCLUDED.by_kind, by_id = EXCLUDED.by_id,
				by_name = EXCLUDED.by_name, created_at = now() WHERE proof_reviewers.state <> EXCLUDED.state`,
			org, proof, users, state, by.Kind, by.ID, by.Name); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CopyReviewers gives a new proof the people asked for, and taken off, the one it supersedes.
func (s *Store) CopyReviewers(ctx context.Context, org, from, to uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO proof_reviewers (proof_id, user_id, state, by_kind, by_id, by_name)
		SELECT n.id, r.user_id, r.state, r.by_kind, r.by_id, r.by_name FROM proof_reviewers r JOIN proofs o ON o.id = r.proof_id JOIN proofs n ON n.org_id = o.org_id
		WHERE o.org_id = $1 AND o.id = $2 AND n.id = $3 ON CONFLICT DO NOTHING`, org, from, to)
	return err
}

// SetVote records a reviewer's verdict on the whole proof, replacing their earlier one.
func (s *Store) SetVote(ctx context.Context, org, proof uuid.UUID, v Vote) error {
	tag, err := s.PG.Exec(ctx, `INSERT INTO proof_votes (proof_id, reviewer_kind, reviewer_id, reviewer_name, verdict, note)
		SELECT id, $3, $4, $5, $6, $7 FROM proofs WHERE org_id = $1 AND id = $2
		ON CONFLICT (proof_id, reviewer_kind, reviewer_id) DO UPDATE SET reviewer_name = EXCLUDED.reviewer_name, verdict = EXCLUDED.verdict,
			note = EXCLUDED.note, reviewed_at = now()`, org, proof, v.Reviewer.Kind, v.Reviewer.ID, v.Reviewer.Name, v.Verdict, v.Note)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ClearVote removes the verdict of a reviewer.
func (s *Store) ClearVote(ctx context.Context, org, proof uuid.UUID, kind, id string) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM proof_votes v USING proofs p WHERE p.id = v.proof_id AND p.org_id = $1 AND p.id = $2
		AND v.reviewer_kind = $3 AND v.reviewer_id = $4`, org, proof, kind, id)
	return err
}

// ClearSentBack removes the verdicts that sent a proof back, once a later one replaced them.
func (s *Store) ClearSentBack(ctx context.Context, org, proof uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM proof_votes v USING proofs p WHERE p.id = v.proof_id AND p.org_id = $1 AND p.id = $2 AND v.verdict <> 'approved'`, org, proof)
	return err
}

// HeldProofs returns the team's proofs that somebody already reviewed and that people are
// still asked to review. Changing who is asked can settle them.
func (s *Store) HeldProofs(ctx context.Context, org uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.PG.Query(ctx, `SELECT p.id FROM proofs p WHERE p.org_id = $1 AND p.review = ''
		AND (EXISTS (SELECT 1 FROM proof_votes v WHERE v.proof_id = p.id) OR EXISTS (SELECT 1 FROM proof_lane_reviews l WHERE l.proof_id = p.id))
		AND `+openExpr+` AND EXISTS (SELECT 1 FROM `+askedSet+` s)`, org)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// WaitingCounts returns how many proofs wait for the person's review, by lower-case app name
// ("" for proofs without an app).
func (s *Store) WaitingCounts(ctx context.Context, org, user uuid.UUID) (map[string]int, error) {
	rows, err := s.PG.Query(ctx, fmt.Sprintf(`SELECT lower(p.app), count(*) FROM proofs p WHERE p.org_id = $1 AND %s GROUP BY 1`, waitingExpr("$2")), org, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var app string
		var n int
		if err := rows.Scan(&app, &n); err != nil {
			return nil, err
		}
		out[app] = n
	}
	return out, rows.Err()
}

// WaitingPeople returns the names and addresses of the people a proof waits for, to notify
// them.
func (s *Store) WaitingPeople(ctx context.Context, org, proof uuid.UUID) ([]AppPerson, error) {
	rv, err := s.Reviewers(ctx, org, []uuid.UUID{proof})
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	anyOf := map[uuid.UUID]bool{}
	for _, r := range rv[proof].List {
		if r.Waiting {
			id, err := uuid.Parse(r.Reviewer.ID)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
			anyOf[id] = r.AnyOf
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.PG.Query(ctx, `SELECT u.id, `+personName+`, u.email FROM users u WHERE u.id = ANY($1) ORDER BY array_position($1, u.id)`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppPerson, error) {
		var p AppPerson
		err := r.Scan(&p.UserID, &p.Name, &p.Email)
		p.AnyOf = anyOf[p.UserID]
		return p, err
	})
}
