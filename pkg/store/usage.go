package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Usage (ADR 0019): what a team stores, how it grew and who publishes proofs. Every query
// takes a UsageFilter, so a person sees only the applications they may see (ADR 0018).

// UsageFilter limits usage numbers.
type UsageFilter struct {
	Reader Reader
	// AppID limits to one application (uuid.Nil: every visible one); AppName is its name.
	AppID   uuid.UUID
	AppName string
}

// Amount is stored evidence: bytes and items.
type Amount struct {
	Bytes, Items int64
}

// AppUsage is the storage of one app; ID uuid.Nil is proofs without an app.
type AppUsage struct {
	ID      uuid.UUID
	Name    string
	Storage Amount
	Proofs  int64
}

// NamedUsage is the storage of a kind or a repository.
type NamedUsage struct {
	Name    string
	Storage Amount
}

// AgeUsage is the storage of evidence added from MinDays to MaxDays ago (MaxDays 0: no end).
type AgeUsage struct {
	MinDays, MaxDays int
	Storage          Amount
}

// ProofUsage is one of the proofs that store the most.
type ProofUsage struct {
	ID         uuid.UUID
	Title, App string
	Storage    Amount
}

// StorageUsage is what is stored now.
type StorageUsage struct {
	ByApp        []AppUsage
	ByKind       []NamedUsage
	ByRepository []NamedUsage
	ByAge        []AgeUsage
	Largest      []ProofUsage
}

// Total is the storage and proof count over every app.
func (u StorageUsage) Total() (Amount, int64) {
	var t Amount
	var proofs int64
	for _, a := range u.ByApp {
		t.Bytes += a.Storage.Bytes
		t.Items += a.Storage.Items
		proofs += a.Proofs
	}
	return t, proofs
}

// StorageDay is the storage at the end of a day (UTC).
type StorageDay struct {
	Day     time.Time
	Storage Amount
}

// Activity is proofs published and the evidence they store.
type Activity struct {
	Proofs, Passed, Failed, Bytes int64
}

// ActivityDay is the activity of a day (UTC).
type ActivityDay struct {
	Day time.Time
	Activity
}

// AuthorActivity is the activity of one author.
type AuthorActivity struct {
	Kind, ID, Name string
	// SponsorName is the person an agent acts for.
	SponsorName string
	Activity
}

// AppActivity is the activity of one app; ID uuid.Nil is proofs without an app.
type AppActivity struct {
	ID   uuid.UUID
	Name string
	Activity
}

// AgeBuckets are the age ranges of AgeUsage, in days.
var AgeBuckets = [][2]int{{0, 7}, {7, 30}, {30, 90}, {90, 365}, {365, 0}}

// evidenceBytes is what an evidence item e stores: its blob and its inline body.
const evidenceBytes = `(e.size_bytes + octet_length(e.body_text) + COALESCE(octet_length(e.body_json::text), 0))`

// proofBytes is what proof p's ready evidence stores.
const proofBytes = `(SELECT COALESCE(sum` + evidenceBytes + `, 0) FROM evidence e WHERE e.proof_id = p.id AND e.state = 'ready')`

// appJoin joins proof p's app as a (none for proofs without an app).
const appJoin = ` LEFT JOIN apps a ON a.org_id = p.org_id AND p.app <> '' AND lower(a.name) = lower(p.app)`

// proofFilter returns the conditions on proof p for f, binding values after args.
func (f UsageFilter) proofFilter(args *[]any) string {
	q := ""
	if f.Reader.Limited() {
		*args = append(*args, f.Reader.UserID)
		q += ` AND ` + visibleExpr(fmt.Sprintf("$%d", len(*args)))
	}
	if f.AppName != "" {
		*args = append(*args, f.AppName)
		q += fmt.Sprintf(` AND lower(p.app) = lower($%d)`, len(*args))
	}
	return q
}

// Storage returns what the team stores now, broken down.
func (s *Store) Storage(ctx context.Context, org uuid.UUID, f UsageFilter) (StorageUsage, error) {
	var u StorageUsage
	args := []any{org}
	where := ` WHERE p.org_id = $1` + f.proofFilter(&args)

	rows, err := s.PG.Query(ctx, `SELECT COALESCE(a.id, '00000000-0000-0000-0000-000000000000'::uuid), COALESCE(min(a.name), ''),
		COALESCE(sum(`+proofBytes+`), 0)::bigint, COALESCE(sum((SELECT count(*) FROM evidence e WHERE e.proof_id = p.id AND e.state = 'ready')), 0)::bigint, count(*)
		FROM proofs p`+appJoin+where+` GROUP BY 1 ORDER BY 3 DESC, 2`, args...)
	if err != nil {
		return u, err
	}
	if u.ByApp, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppUsage, error) {
		var a AppUsage
		return a, r.Scan(&a.ID, &a.Name, &a.Storage.Bytes, &a.Storage.Items, &a.Proofs)
	}); err != nil {
		return u, err
	}

	ev := ` FROM evidence e JOIN proofs p ON p.id = e.proof_id` + where + ` AND e.state = 'ready'`
	named := func(r pgx.CollectableRow) (NamedUsage, error) {
		var n NamedUsage
		return n, r.Scan(&n.Name, &n.Storage.Bytes, &n.Storage.Items)
	}
	rows, err = s.PG.Query(ctx, `SELECT e.kind, sum`+evidenceBytes+`::bigint, count(*)`+ev+` GROUP BY 1 ORDER BY 2 DESC, 1`, args...)
	if err != nil {
		return u, err
	}
	if u.ByKind, err = pgx.CollectRows(rows, named); err != nil {
		return u, err
	}

	// A proof's evidence counts for the first repository it links to.
	rows, err = s.PG.Query(ctx, `SELECT COALESCE(r.owner || '/' || r.name, ''), sum`+evidenceBytes+`::bigint, count(*)
		FROM evidence e JOIN proofs p ON p.id = e.proof_id
		LEFT JOIN repositories r ON r.id = (SELECT l.repository_id FROM proof_links l WHERE l.proof_id = p.id ORDER BY l.created_at, l.id LIMIT 1)`+
		where+` AND e.state = 'ready' GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 20`, args...)
	if err != nil {
		return u, err
	}
	if u.ByRepository, err = pgx.CollectRows(rows, named); err != nil {
		return u, err
	}

	bucket := `CASE`
	for i, b := range AgeBuckets {
		if b[1] == 0 {
			bucket += fmt.Sprintf(` ELSE %d`, i)
		} else {
			bucket += fmt.Sprintf(` WHEN e.created_at > now() - interval '%d days' THEN %d`, b[1], i)
		}
	}
	bucket += ` END`
	u.ByAge = make([]AgeUsage, len(AgeBuckets))
	for i, b := range AgeBuckets {
		u.ByAge[i] = AgeUsage{MinDays: b[0], MaxDays: b[1]}
	}
	rows, err = s.PG.Query(ctx, `SELECT `+bucket+`, sum`+evidenceBytes+`::bigint, count(*)`+ev+` GROUP BY 1`, args...)
	if err != nil {
		return u, err
	}
	var i int
	var a Amount
	if _, err = pgx.ForEachRow(rows, []any{&i, &a.Bytes, &a.Items}, func() error {
		u.ByAge[i].Storage = a
		return nil
	}); err != nil {
		return u, err
	}

	rows, err = s.PG.Query(ctx, `SELECT p.id, min(p.title), min(p.app), sum`+evidenceBytes+`::bigint, count(*)`+ev+`
		GROUP BY p.id ORDER BY 4 DESC, p.id LIMIT 8`, args...)
	if err != nil {
		return u, err
	}
	u.Largest, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProofUsage, error) {
		var p ProofUsage
		return p, r.Scan(&p.ID, &p.Title, &p.App, &p.Storage.Bytes, &p.Storage.Items)
	})
	return u, err
}

// TeamStorageBytes is what the whole team stores, for storage limits.
func (s *Store) TeamStorageBytes(ctx context.Context, org uuid.UUID) (int64, error) {
	var n int64
	err := s.PG.QueryRow(ctx, `SELECT COALESCE(sum`+evidenceBytes+`, 0)::bigint FROM evidence e WHERE e.org_id = $1 AND e.state = 'ready'`, org).Scan(&n)
	return n, err
}

// SnapshotUsage records what every team stores at the end of day (UTC), replacing that
// day's earlier snapshot. A team without evidence gets a zero row, so the day counts as
// recorded.
func (s *Store) SnapshotUsage(ctx context.Context, day time.Time) error {
	d := day.UTC().Format(time.DateOnly)
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM usage_daily WHERE day = $1::date`, d); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO usage_daily (org_id, day, app_id, kind, bytes, items)
		SELECT o.id, $1::date, COALESCE(a.id, '00000000-0000-0000-0000-000000000000'::uuid), COALESCE(e.kind, 'screenshot'),
			COALESCE(sum`+evidenceBytes+`, 0), count(e.id)
		FROM organizations o
		LEFT JOIN evidence e ON e.org_id = o.id AND e.state = 'ready'
		LEFT JOIN proofs p ON p.id = e.proof_id`+appJoin+`
		GROUP BY 1, 2, 3, 4`, d); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// StorageHistory returns the storage at the end of each day from from to to (UTC dates,
// both included), carrying a day's snapshot forward over days without one, and the first
// recorded day of the team (zero when none).
func (s *Store) StorageHistory(ctx context.Context, org uuid.UUID, f UsageFilter, from, to time.Time) ([]StorageDay, time.Time, error) {
	from, to = dayOf(from), dayOf(to)
	var first *time.Time
	if err := s.PG.QueryRow(ctx, `SELECT min(day) FROM usage_daily WHERE org_id = $1`, org).Scan(&first); err != nil {
		return nil, time.Time{}, err
	}
	args := []any{org, from.Format(time.DateOnly), to.Format(time.DateOnly)}
	cond := ""
	if f.Reader.Limited() {
		args = append(args, f.Reader.UserID)
		cond += fmt.Sprintf(` AND (u.app_id = '00000000-0000-0000-0000-000000000000'::uuid OR NOT EXISTS (SELECT 1 FROM apps va WHERE va.id = u.app_id AND va.restricted
			AND NOT EXISTS (SELECT 1 FROM app_members vm WHERE vm.app_id = va.id AND vm.user_id = $%d)))`, len(args))
	}
	if f.AppID != uuid.Nil {
		args = append(args, f.AppID)
		cond += fmt.Sprintf(` AND u.app_id = $%d`, len(args))
	}
	// Recorded days in the range, and the last one before it to carry forward.
	rows, err := s.PG.Query(ctx, `WITH d AS (
			SELECT DISTINCT day FROM usage_daily WHERE org_id = $1 AND day >= COALESCE(
				(SELECT max(day) FROM usage_daily WHERE org_id = $1 AND day <= $2::date), $2::date) AND day <= $3::date)
		SELECT d.day, COALESCE(sum(u.bytes), 0)::bigint, COALESCE(sum(u.items), 0)::bigint
		FROM d LEFT JOIN usage_daily u ON u.org_id = $1 AND u.day = d.day`+cond+`
		GROUP BY d.day ORDER BY d.day`, args...)
	if err != nil {
		return nil, time.Time{}, err
	}
	recorded, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (StorageDay, error) {
		var d StorageDay
		return d, r.Scan(&d.Day, &d.Storage.Bytes, &d.Storage.Items)
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	var out []StorageDay
	var cur Amount
	j := 0
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		for j < len(recorded) && !dayOf(recorded[j].Day).After(day) {
			cur = recorded[j].Storage
			j++
		}
		out = append(out, StorageDay{Day: day, Storage: cur})
	}
	var start time.Time
	if first != nil {
		start = dayOf(*first)
	}
	return out, start, nil
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

const activityCols = `count(*), count(*) FILTER (WHERE p.status = 'passed'), count(*) FILTER (WHERE p.status = 'failed'),
	COALESCE(sum(` + proofBytes + `), 0)::bigint`

// Activity returns the proofs published since since: per day (UTC, only days with
// proofs), per author and per app.
func (s *Store) Activity(ctx context.Context, org uuid.UUID, f UsageFilter, since time.Time) ([]ActivityDay, []AuthorActivity, []AppActivity, error) {
	args := []any{org, since}
	where := ` WHERE p.org_id = $1 AND p.created_at >= $2` + f.proofFilter(&args)

	rows, err := s.PG.Query(ctx, `SELECT (p.created_at AT TIME ZONE 'UTC')::date, `+activityCols+` FROM proofs p`+where+` GROUP BY 1 ORDER BY 1`, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	days, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ActivityDay, error) {
		var d ActivityDay
		return d, r.Scan(&d.Day, &d.Proofs, &d.Passed, &d.Failed, &d.Bytes)
	})
	if err != nil {
		return nil, nil, nil, err
	}

	rows, err = s.PG.Query(ctx, `SELECT p.author_kind, p.author_id, COALESCE(min(ag.name), max(p.author_name)),
		COALESCE(min(COALESCE(NULLIF(u.name, ''), u.email)), ''), `+activityCols+`
		FROM proofs p
		LEFT JOIN agents ag ON p.author_kind = 'agent' AND ag.org_id = p.org_id AND ag.id::text = p.author_id
		LEFT JOIN users u ON u.id = ag.sponsor_user_id`+where+`
		GROUP BY 1, 2 ORDER BY 5 DESC, 3 LIMIT 20`, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	authors, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuthorActivity, error) {
		var a AuthorActivity
		return a, r.Scan(&a.Kind, &a.ID, &a.Name, &a.SponsorName, &a.Proofs, &a.Passed, &a.Failed, &a.Bytes)
	})
	if err != nil {
		return nil, nil, nil, err
	}

	rows, err = s.PG.Query(ctx, `SELECT COALESCE(a.id, '00000000-0000-0000-0000-000000000000'::uuid), COALESCE(min(a.name), ''), `+activityCols+`
		FROM proofs p`+appJoin+where+` GROUP BY 1 ORDER BY 3 DESC, 2`, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	apps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppActivity, error) {
		var a AppActivity
		return a, r.Scan(&a.ID, &a.Name, &a.Proofs, &a.Passed, &a.Failed, &a.Bytes)
	})
	return days, authors, apps, err
}
