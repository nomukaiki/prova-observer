package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Events agents subscribe to (ADR 0051). Triggers (migration 0026) record them, numbered per
// team, while the team has events on.
const (
	EventProofReviewed  = "proof.reviewed"
	EventProofReady     = "proof.ready_for_review"
	EventCommentCreated = "comment.created"
)

// EventRetention is how long events are kept for replay.
const EventRetention = 7 * 24 * time.Hour

// EventFilter narrows a subscription; every field given must match. Its JSON form is what
// identifies the subscription, so its fields and their order must not change.
type EventFilter struct {
	App         string `json:"app,omitempty"`
	Repository  string `json:"repository,omitempty"`
	PullRequest int    `json:"pull_request_number,omitempty"`
	ProofID     string `json:"proof_id,omitempty"`
	CreatedByMe *bool  `json:"created_by_me,omitempty"`
}

// mine reports whether only events about the agent's own proofs match.
func (f EventFilter) mine(name string) bool {
	if f.CreatedByMe != nil {
		return *f.CreatedByMe
	}
	return name != EventProofReady
}

// ProofEvent is one event with what subscribers are told about its proof.
type ProofEvent struct {
	Seq         int64
	ID          uuid.UUID
	Name        string
	CreatedAt   time.Time
	Verdict     string // proof.reviewed
	ActorKind   string
	ProofID     uuid.UUID
	ProofStatus string
	App         string
	CommentID   uuid.UUID // comment.created
	ThreadID    uuid.UUID
	Severity    string
	Links       []Link
}

// EventSettings is a team's switch for events.
type EventSettings struct {
	Enabled       bool
	Subscriptions int
	UpdatedBy     string
	UpdatedAt     *time.Time
}

// GetEventSettings returns the team's events switch; off when it was never set.
func (s *Store) GetEventSettings(ctx context.Context, org uuid.UUID) (EventSettings, error) {
	var e EventSettings
	err := s.PG.QueryRow(ctx, `SELECT t.enabled, COALESCE(NULLIF(u.name, ''), u.email, ''), t.updated_at,
		(SELECT count(*) FROM event_subscriptions s WHERE s.org_id = t.org_id AND s.expires_at > now())
		FROM team_events t LEFT JOIN users u ON u.id = t.updated_by WHERE t.org_id = $1`, org).
		Scan(&e.Enabled, &e.UpdatedBy, &e.UpdatedAt, &e.Subscriptions)
	if errors.Is(err, pgx.ErrNoRows) {
		return EventSettings{}, nil
	}
	return e, err
}

// EventsEnabled reports whether the team has events on.
func (s *Store) EventsEnabled(ctx context.Context, org uuid.UUID) (bool, error) {
	var on bool
	err := s.PG.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_events WHERE org_id = $1 AND enabled)`, org).Scan(&on)
	return on, err
}

// SetEventsEnabled turns the team's events on or off. The dispatcher tells subscribers that
// their subscriptions ended and removes them (EndedEventSubscriptions).
func (s *Store) SetEventsEnabled(ctx context.Context, org, by uuid.UUID, enabled bool) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO team_events (org_id, enabled, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (org_id) DO UPDATE SET enabled = EXCLUDED.enabled, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		org, enabled, nullID(by))
	return err
}

// EventPosition resolves where reading starts: after cursor (nil: now), but no further back
// than maxAge (0: no limit) or what is kept. truncated says events after cursor are skipped;
// last is the team's newest event.
func (s *Store) EventPosition(ctx context.Context, org uuid.UUID, cursor *int64, maxAge time.Duration) (pos, last int64, truncated bool, err error) {
	var pruned, floor int64
	err = s.PG.QueryRow(ctx, `SELECT last_seq, pruned_seq,
		CASE WHEN $2::float8 > 0 THEN COALESCE((SELECT max(seq) FROM proof_events WHERE org_id = $1 AND created_at < now() - make_interval(secs => $2)), 0) ELSE 0 END
		FROM team_events WHERE org_id = $1`, org, maxAge.Seconds()).Scan(&last, &pruned, &floor)
	if err != nil {
		return 0, 0, false, notFound(err)
	}
	switch {
	case cursor == nil:
		return last, last, false, nil
	case *cursor > last: // not from this team's numbering, e.g. a restored database
		return last, last, true, nil
	}
	pos = max(*cursor, pruned, floor)
	return pos, last, pos > *cursor, nil
}

// EventQuery selects the events an agent gets.
type EventQuery struct {
	Org, Agent uuid.UUID
	Reader     Reader
	Name       string
	Filter     EventFilter
	After, To  int64 // After < seq <= To
	Limit      int
}

// ListEvents returns the matching events in order: about proofs the reader may see that are
// not in the trash, never ones the agent caused itself.
func (s *Store) ListEvents(ctx context.Context, q EventQuery) ([]ProofEvent, error) {
	var proof *uuid.UUID
	if q.Filter.ProofID != "" {
		id, err := uuid.Parse(q.Filter.ProofID)
		if err != nil {
			return nil, err
		}
		proof = &id
	}
	rows, err := s.PG.Query(ctx, `SELECT e.seq, e.id, e.name, e.created_at, e.verdict, e.actor_kind, p.id, p.status, p.app,
			COALESCE(c.id, '00000000-0000-0000-0000-000000000000'), COALESCE(c.parent_id, c.id, '00000000-0000-0000-0000-000000000000'), COALESCE(c.severity, '')
		FROM proof_events e JOIN proofs p ON p.id = e.proof_id AND p.org_id = e.org_id LEFT JOIN proof_comments c ON c.id = e.comment_id
		WHERE e.org_id = $1 AND e.name = $2 AND e.seq > $3 AND e.seq <= $4 AND p.deleted_at IS NULL
		AND NOT (e.actor_kind = 'agent' AND e.actor_id = $5)
		AND (NOT $6 OR (p.author_kind = 'agent' AND p.author_id = $5))
		AND ($7::uuid IS NULL OR `+visibleExpr("$7")+`)
		AND ($8::uuid IS NULL OR p.id = $8)
		AND ($9 = '' OR lower(p.app) = lower($9) OR EXISTS (SELECT 1 FROM apps a WHERE a.org_id = p.org_id AND a.id::text = lower($9) AND lower(a.name) = lower(p.app)))
		AND ($10 = '' OR EXISTS (SELECT 1 FROM proof_links l JOIN repositories r ON r.id = l.repository_id LEFT JOIN pull_requests pr ON pr.id = l.pull_request_id
			WHERE l.proof_id = p.id AND lower(r.owner || '/' || r.name) = lower($10) AND ($11 = 0 OR pr.number = $11)))
		ORDER BY e.seq LIMIT $12`,
		q.Org, q.Name, q.After, q.To, q.Agent.String(), q.Filter.mine(q.Name), q.Reader.param(), proof, q.Filter.App, q.Filter.Repository, q.Filter.PullRequest, q.Limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProofEvent, error) {
		var e ProofEvent
		return e, r.Scan(&e.Seq, &e.ID, &e.Name, &e.CreatedAt, &e.Verdict, &e.ActorKind, &e.ProofID, &e.ProofStatus, &e.App, &e.CommentID, &e.ThreadID, &e.Severity)
	})
	if err != nil || len(out) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(out))
	for i, e := range out {
		ids[i] = e.ProofID
	}
	links, err := s.linksOf(ctx, ids)
	for i := range out {
		out[i].Links = links[out[i].ProofID]
	}
	return out, err
}

// EventSubscription is an agent's webhook subscription.
type EventSubscription struct {
	ID              string
	OrgID           uuid.UUID
	AgentID         uuid.UUID
	Name            string
	Filter          EventFilter
	URL             string
	SecretSealed    []byte
	OldSecretSealed []byte // also signs until OldSecretUntil
	OldSecretUntil  *time.Time
	Position        int64
	VerifiedAt      time.Time
	ExpiresAt       time.Time
	Active          bool
	LastDeliveryAt  *time.Time
	LastError       string
	FailedSince     *time.Time
	Failures        int
	// Reader is what the agent may read now, set by ClaimEventSubscriptions and
	// QueueEventDeliveries.
	Reader Reader
}

const eventSubCols = `s.id, s.org_id, s.agent_id, s.name, s.filter, s.url, s.secret_sealed, s.old_secret_sealed, s.old_secret_until, s.position,
	s.verified_at, s.expires_at, s.active, s.last_delivery_at, s.last_error, s.failed_since, s.failures`

func scanEventSub(row pgx.Row, extra ...any) (EventSubscription, error) {
	var e EventSubscription
	var filter []byte
	err := row.Scan(append([]any{&e.ID, &e.OrgID, &e.AgentID, &e.Name, &filter, &e.URL, &e.SecretSealed, &e.OldSecretSealed, &e.OldSecretUntil, &e.Position,
		&e.VerifiedAt, &e.ExpiresAt, &e.Active, &e.LastDeliveryAt, &e.LastError, &e.FailedSince, &e.Failures}, extra...)...)
	if err != nil {
		return e, notFound(err)
	}
	return e, json.Unmarshal(filter, &e.Filter)
}

// eventSubAllowed is true while subscription s (of agent a) may receive events: the team has
// events on, the agent is not revoked, its sponsor is in the team, and the credential it
// subscribed with still works: the same agent token, or an OAuth connection that was not
// revoked.
const eventSubAllowed = `(EXISTS (SELECT 1 FROM team_events t WHERE t.org_id = s.org_id AND t.enabled)
	AND a.revoked_at IS NULL
	AND (a.sponsor_user_id IS NULL OR EXISTS (SELECT 1 FROM memberships m WHERE m.org_id = a.org_id AND m.user_id = a.sponsor_user_id))
	AND CASE a.source WHEN 'token' THEN a.token_public_id IS NOT DISTINCT FROM s.credential
		ELSE EXISTS (SELECT 1 FROM oauth_tokens o WHERE o.agent_id = a.id AND o.client_id = a.client_id AND o.revoked_at IS NULL) END)`

// eventSubFresh is true while the sponsor of agent a is not paused; the arg placeholder takes
// Store.RolesMaxAge. A pause only holds events back (ADR 0053), so it is not part of
// eventSubAllowed, which ends subscriptions.
func eventSubFresh(arg string) string {
	return `(a.sponsor_user_id IS NULL OR EXISTS (SELECT 1 FROM memberships m WHERE m.org_id = a.org_id AND m.user_id = a.sponsor_user_id AND ` + rolesFresh(arg) + `))`
}

// eventSubReader is the person whose app access limits subscription s, or NULL when its agent
// sees every app: it has no sponsor, or the sponsor is a team admin.
const eventSubReader = `(SELECT m.user_id FROM memberships m WHERE m.org_id = a.org_id AND m.user_id = a.sponsor_user_id AND m.role <> 'owner')`

func readerOf(user *uuid.UUID) Reader {
	if user == nil {
		return Reader{All: true}
	}
	return Reader{UserID: *user}
}

// GetEventSubscription returns a live (unexpired) subscription.
func (s *Store) GetEventSubscription(ctx context.Context, id string) (EventSubscription, error) {
	return scanEventSub(s.PG.QueryRow(ctx, `SELECT `+eventSubCols+` FROM event_subscriptions s WHERE s.id = $1 AND s.expires_at > now()`, id))
}

// EventCallbackVerified reports when the agent last proved that url accepts events, among
// its live subscriptions.
func (s *Store) EventCallbackVerified(ctx context.Context, agent uuid.UUID, url string) (time.Time, error) {
	var t *time.Time
	err := s.PG.QueryRow(ctx, `SELECT max(verified_at) FROM event_subscriptions WHERE agent_id = $1 AND url = $2 AND expires_at > now()`, agent, url).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// CountEventSubscriptions counts the live subscriptions of an agent and of its team.
func (s *Store) CountEventSubscriptions(ctx context.Context, org, agent uuid.UUID) (ofAgent, ofTeam int, err error) {
	err = s.PG.QueryRow(ctx, `SELECT count(*) FILTER (WHERE agent_id = $2), count(*) FROM event_subscriptions WHERE org_id = $1 AND expires_at > now()`, org, agent).Scan(&ofAgent, &ofTeam)
	return ofAgent, ofTeam, err
}

// SaveEventSubscription creates the subscription or refreshes it. A live one keeps its
// position, whatever e.Position says; a lapsed one starts again from e.Position.
func (s *Store) SaveEventSubscription(ctx context.Context, e EventSubscription) error {
	filter, err := json.Marshal(e.Filter)
	if err != nil {
		return err
	}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM event_subscriptions WHERE id = $1 AND expires_at <= now()`, e.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO event_subscriptions AS s (id, org_id, agent_id, credential, name, filter, url, secret_sealed, position, verified_at, expires_at)
		VALUES ($1, $2, $3, COALESCE((SELECT token_public_id FROM agents WHERE id = $3), ''), $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET credential = EXCLUDED.credential, secret_sealed = EXCLUDED.secret_sealed, old_secret_sealed = $11, old_secret_until = $12,
			verified_at = EXCLUDED.verified_at, expires_at = EXCLUDED.expires_at, active = true, failures = 0, failed_since = NULL`,
		e.ID, e.OrgID, e.AgentID, e.Name, filter, e.URL, e.SecretSealed, e.Position, e.VerifiedAt, e.ExpiresAt, e.OldSecretSealed, e.OldSecretUntil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EventWatermark returns the last event number at or before which a subscription has nothing
// left to deliver, apart from the event being delivered now (0: none).
func (s *Store) EventWatermark(ctx context.Context, id string, delivering int64) (int64, error) {
	var n int64
	err := s.PG.QueryRow(ctx, `SELECT COALESCE((SELECT min(d.seq) - 1 FROM event_deliveries d WHERE d.subscription_id = s.id AND d.seq <> $2), s.position)
		FROM event_subscriptions s WHERE s.id = $1`, id, delivering).Scan(&n)
	return n, notFound(err)
}

// DeleteEventSubscription ends a subscription and drops what it has not delivered.
func (s *Store) DeleteEventSubscription(ctx context.Context, id string) (bool, error) {
	tag, err := s.PG.Exec(ctx, `DELETE FROM event_subscriptions WHERE id = $1`, id)
	return tag.RowsAffected() > 0, err
}

// QueueEventDeliveries queues new events for the subscriptions they match, for up to limit
// subscriptions, and returns how many subscriptions it moved forward.
func (s *Store) QueueEventDeliveries(ctx context.Context, limit int) (int, error) {
	rows, err := s.PG.Query(ctx, `SELECT s.id FROM event_subscriptions s JOIN team_events t ON t.org_id = s.org_id JOIN agents a ON a.id = s.agent_id
		WHERE t.enabled AND s.active AND s.expires_at > now() AND s.position < t.last_seq AND `+eventSubFresh("$2")+` LIMIT $1`, limit, s.RolesMaxAge)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	for i, id := range ids {
		if err := s.queueEvents(ctx, id); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

const queueBatch = 100

func (s *Store) queueEvents(ctx context.Context, id string) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var last int64
	var user *uuid.UUID
	sub, err := scanEventSub(tx.QueryRow(ctx, `SELECT `+eventSubCols+`, (SELECT last_seq FROM team_events t WHERE t.org_id = s.org_id), `+eventSubReader+`
		FROM event_subscriptions s JOIN agents a ON a.id = s.agent_id WHERE s.id = $1 AND `+eventSubAllowed+` AND `+eventSubFresh("$2")+` FOR UPDATE OF s SKIP LOCKED`, id, s.RolesMaxAge), &last, &user)
	if errors.Is(err, ErrNotFound) {
		return nil // another process has it, it ended or it is paused
	}
	if err != nil {
		return err
	}
	events, err := s.ListEvents(ctx, EventQuery{Org: sub.OrgID, Agent: sub.AgentID, Reader: readerOf(user), Name: sub.Name, Filter: sub.Filter, After: sub.Position, To: last, Limit: queueBatch})
	if err != nil {
		return err
	}
	pos := last
	if len(events) == queueBatch {
		pos = events[len(events)-1].Seq
	}
	seqs := make([]int64, len(events))
	for i, e := range events {
		seqs[i] = e.Seq
	}
	if _, err := tx.Exec(ctx, `INSERT INTO event_deliveries (subscription_id, seq) SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING`, id, seqs); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE event_subscriptions SET position = $2 WHERE id = $1`, id, pos); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DueEventSubscriptions lists subscriptions with deliveries due that nobody is working on,
// longest waiting first, with their teams.
func (s *Store) DueEventSubscriptions(ctx context.Context, limit int) (ids []string, orgs []uuid.UUID, err error) {
	rows, err := s.PG.Query(ctx, `SELECT s.id, s.org_id FROM event_subscriptions s JOIN event_deliveries d ON d.subscription_id = s.id JOIN agents a ON a.id = s.agent_id
		WHERE d.run_at <= now() AND s.active AND s.expires_at > now() AND s.leased_until <= now() AND `+eventSubFresh("$2")+`
		GROUP BY s.id ORDER BY min(d.run_at) LIMIT $1`, limit, s.RolesMaxAge)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var org uuid.UUID
		if err := rows.Scan(&id, &org); err != nil {
			return nil, nil, err
		}
		ids, orgs = append(ids, id), append(orgs, org)
	}
	return ids, orgs, rows.Err()
}

// ClaimEventSubscription gives the caller a subscription to deliver for until the lease ends.
// ErrNotFound: someone else has it, or it may not receive events now.
func (s *Store) ClaimEventSubscription(ctx context.Context, id string, lease time.Duration) (EventSubscription, error) {
	var user *uuid.UUID
	sub, err := scanEventSub(s.PG.QueryRow(ctx, `UPDATE event_subscriptions s SET leased_until = now() + make_interval(secs => $2) FROM agents a
		WHERE s.id = $1 AND a.id = s.agent_id AND s.leased_until <= now() AND s.active AND s.expires_at > now() AND `+eventSubAllowed+` AND `+eventSubFresh("$3")+`
		RETURNING `+eventSubCols+`, `+eventSubReader, id, lease.Seconds(), s.RolesMaxAge), &user)
	sub.Reader = readerOf(user)
	return sub, err
}

// ReleaseEventSubscription ends a lease early.
func (s *Store) ReleaseEventSubscription(ctx context.Context, id string) error {
	_, err := s.PG.Exec(ctx, `UPDATE event_subscriptions SET leased_until = now() WHERE id = $1`, id)
	return err
}

// EventDelivery is an event queued for a subscription.
type EventDelivery struct {
	Seq      int64
	Attempts int
}

// NextEventDelivery returns the oldest delivery due, or ErrNotFound.
func (s *Store) NextEventDelivery(ctx context.Context, id string) (EventDelivery, error) {
	var d EventDelivery
	err := s.PG.QueryRow(ctx, `SELECT seq, attempts FROM event_deliveries WHERE subscription_id = $1 AND run_at <= now() ORDER BY seq LIMIT 1`, id).Scan(&d.Seq, &d.Attempts)
	return d, notFound(err)
}

// FinishEventDelivery removes a delivery that was accepted, given up on or no longer applies.
func (s *Store) FinishEventDelivery(ctx context.Context, id string, seq int64) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM event_deliveries WHERE subscription_id = $1 AND seq = $2`, id, seq)
	return err
}

// RetryEventDelivery schedules another attempt.
func (s *Store) RetryEventDelivery(ctx context.Context, id string, seq int64, after time.Duration) error {
	_, err := s.PG.Exec(ctx, `UPDATE event_deliveries SET attempts = attempts + 1, run_at = now() + make_interval(secs => $3) WHERE subscription_id = $1 AND seq = $2`, id, seq, after.Seconds())
	return err
}

// RecordEventAttempt keeps how delivery is going: failure "" is success. Delivery is
// suspended after at least minFailures failures in a row over at least failingFor.
func (s *Store) RecordEventAttempt(ctx context.Context, id, failure string, minFailures int, failingFor time.Duration) error {
	if failure == "" {
		_, err := s.PG.Exec(ctx, `UPDATE event_subscriptions SET last_delivery_at = now(), last_error = '', failed_since = NULL, failures = 0 WHERE id = $1`, id)
		return err
	}
	_, err := s.PG.Exec(ctx, `UPDATE event_subscriptions SET last_error = $2, failures = failures + 1, failed_since = COALESCE(failed_since, now()),
		active = NOT (failures + 1 >= $3 AND COALESCE(failed_since, now()) <= now() - make_interval(secs => $4)) WHERE id = $1`, id, failure, minFailures, failingFor.Seconds())
	return err
}

// EndedEventSubscriptions removes and returns live subscriptions that may no longer receive
// events, so their subscribers can be told.
func (s *Store) EndedEventSubscriptions(ctx context.Context, limit int) ([]EventSubscription, error) {
	rows, err := s.PG.Query(ctx, `DELETE FROM event_subscriptions s WHERE s.id IN (
		SELECT s.id FROM event_subscriptions s JOIN agents a ON a.id = s.agent_id WHERE s.expires_at > now() AND NOT `+eventSubAllowed+`
		LIMIT $1 FOR UPDATE OF s SKIP LOCKED) RETURNING `+eventSubCols, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventSubscription
	for rows.Next() {
		e, err := scanEventSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CleanupEvents deletes expired subscriptions, events past EventRetention and the events of
// teams that turned them off.
func (s *Store) CleanupEvents(ctx context.Context) error {
	if _, err := s.PG.Exec(ctx, `DELETE FROM event_subscriptions WHERE expires_at <= now()`); err != nil {
		return err
	}
	_, err := s.PG.Exec(ctx, `WITH gone AS (
			DELETE FROM proof_events e USING team_events t WHERE t.org_id = e.org_id AND (NOT t.enabled OR e.created_at < now() - make_interval(secs => $1))
			RETURNING e.org_id, e.seq)
		UPDATE team_events t SET pruned_seq = GREATEST(t.pruned_seq, g.seq) FROM (SELECT org_id, max(seq) AS seq FROM gone GROUP BY org_id) g WHERE t.org_id = g.org_id`,
		EventRetention.Seconds())
	return err
}
