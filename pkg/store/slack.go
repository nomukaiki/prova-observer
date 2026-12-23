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

// Slack notifications (ADR 0026).

// JobSlackEvent fans a new proof or a new application out to its subscriptions;
// JobSlackPost sends one message.
const (
	JobSlackEvent = "slack_event"
	JobSlackPost  = "slack_post"
)

// SlackEvent is the payload of JobSlackEvent.
type SlackEvent struct {
	Org uuid.UUID `json:"org"`
	// Kind is SlackEventProof or SlackEventApp.
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
	// Fresh is set on a request for a proof whose own message has not gone out yet and will
	// name the people: channels that get new proofs are left out.
	Fresh bool `json:"fresh,omitempty"`
}

// Kinds of SlackEvent. ID is the proof (proof, review, request), the comment (comment) or the app.
const (
	SlackEventProof   = "proof"
	SlackEventApp     = "app"
	SlackEventReview  = "review"
	SlackEventComment = "comment"
	SlackEventRequest = "request"
)

// Notifications a subscription gets (SlackSubscription.Events).
const (
	SlackNotifyProofs   = "proofs"
	SlackNotifyReviews  = "reviews"
	SlackNotifyComments = "comments"
	SlackNotifyApps     = "apps"
)

// SlackPost is the payload of JobSlackPost: one message to a channel or a person (Slack
// user id), with the subscription it is for.
type SlackPost struct {
	Org          uuid.UUID       `json:"org"`
	Subscription uuid.UUID       `json:"subscription"`
	Channel      string          `json:"channel"`
	Text         string          `json:"text"`
	Blocks       json.RawMessage `json:"blocks,omitempty"`
}

// SlackWorkspace is the Slack workspace a team is connected to. BotToken is sealed.
type SlackWorkspace struct {
	OrgID       uuid.UUID
	TeamID      string
	TeamName    string
	TeamURL     string
	BotUserID   string
	BotToken    []byte
	ConnectedBy uuid.UUID
	// ConnectedByName is the name, or else the e-mail address, of ConnectedBy.
	ConnectedByName string
	CreatedAt       time.Time
}

// SaveSlackWorkspace connects the team to a workspace, replacing the one it had. Switching
// to another workspace removes the old subscriptions: their channels and people belong to it.
func (s *Store) SaveSlackWorkspace(ctx context.Context, w SlackWorkspace) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var by *uuid.UUID
	if w.ConnectedBy != uuid.Nil {
		by = &w.ConnectedBy
	}
	if _, err := tx.Exec(ctx, `DELETE FROM slack_subscriptions s WHERE s.org_id = $1
		AND EXISTS (SELECT 1 FROM slack_workspaces w WHERE w.org_id = $1 AND w.team_id <> $2)`, w.OrgID, w.TeamID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO slack_workspaces (org_id, team_id, team_name, team_url, bot_user_id, bot_token, connected_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (org_id) DO UPDATE SET team_id = EXCLUDED.team_id, team_name = EXCLUDED.team_name, team_url = EXCLUDED.team_url,
			bot_user_id = EXCLUDED.bot_user_id, bot_token = EXCLUDED.bot_token, connected_by = EXCLUDED.connected_by, created_at = now()`,
		w.OrgID, w.TeamID, w.TeamName, w.TeamURL, w.BotUserID, w.BotToken, by); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GetSlackWorkspace returns the team's workspace, or ErrNotFound.
func (s *Store) GetSlackWorkspace(ctx context.Context, org uuid.UUID) (SlackWorkspace, error) {
	var w SlackWorkspace
	var by *uuid.UUID
	err := s.PG.QueryRow(ctx, `SELECT w.org_id, w.team_id, w.team_name, w.team_url, w.bot_user_id, w.bot_token, w.connected_by,
			coalesce(nullif(u.name, ''), u.email, ''), w.created_at
		FROM slack_workspaces w LEFT JOIN users u ON u.id = w.connected_by WHERE w.org_id = $1`, org).
		Scan(&w.OrgID, &w.TeamID, &w.TeamName, &w.TeamURL, &w.BotUserID, &w.BotToken, &by, &w.ConnectedByName, &w.CreatedAt)
	if by != nil {
		w.ConnectedBy = *by
	}
	return w, notFound(err)
}

// DeleteSlackWorkspace disconnects the team and removes its subscriptions.
func (s *Store) DeleteSlackWorkspace(ctx context.Context, org uuid.UUID) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM slack_subscriptions WHERE org_id = $1`, org); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM slack_workspaces WHERE org_id = $1`, org); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SlackSubscription is a channel or a person that hears about an app's new proofs (AppID)
// or the team's new applications (AppID uuid.Nil).
type SlackSubscription struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	AppID       uuid.UUID
	ChannelID   string
	ChannelName string
	UserID      uuid.UUID
	SlackUserID string
	// Events are the notifications it gets (SlackNotify*).
	Events    []string
	CreatedBy uuid.UUID
	CreatedAt time.Time
	// Set by ListSlackSubscriptions for people.
	UserName, UserEmail string
}

// ErrSubscriptionExists is returned when the channel or person already has the subscription.
var ErrSubscriptionExists = errors.New("already subscribed")

func nilable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// AddSlackSubscription stores sub and returns it with its id.
func (s *Store) AddSlackSubscription(ctx context.Context, sub SlackSubscription) (SlackSubscription, error) {
	sub.ID = newID()
	err := s.PG.QueryRow(ctx, `INSERT INTO slack_subscriptions (id, org_id, app_id, channel_id, channel_name, user_id, slack_user_id, events, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING created_at`,
		sub.ID, sub.OrgID, nilable(sub.AppID), sub.ChannelID, sub.ChannelName, nilable(sub.UserID), sub.SlackUserID, sub.Events, nilable(sub.CreatedBy)).Scan(&sub.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return sub, ErrSubscriptionExists
	}
	return sub, err
}

const slackSubCols = `s.id, s.org_id, coalesce(s.app_id, '00000000-0000-0000-0000-000000000000'::uuid), s.channel_id, s.channel_name,
	coalesce(s.user_id, '00000000-0000-0000-0000-000000000000'::uuid), s.slack_user_id, s.events,
	coalesce(s.created_by, '00000000-0000-0000-0000-000000000000'::uuid), s.created_at, coalesce(u.name, ''), coalesce(u.email, '')`

func scanSlackSub(row pgx.Row) (SlackSubscription, error) {
	var v SlackSubscription
	err := row.Scan(&v.ID, &v.OrgID, &v.AppID, &v.ChannelID, &v.ChannelName, &v.UserID, &v.SlackUserID, &v.Events, &v.CreatedBy, &v.CreatedAt, &v.UserName, &v.UserEmail)
	return v, notFound(err)
}

// ListSlackSubscriptions returns the subscriptions of an app (uuid.Nil: the team's list),
// channels first.
func (s *Store) ListSlackSubscriptions(ctx context.Context, org, app uuid.UUID) ([]SlackSubscription, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+slackSubCols+` FROM slack_subscriptions s LEFT JOIN users u ON u.id = s.user_id
		WHERE s.org_id = $1 AND s.app_id IS NOT DISTINCT FROM $2
		ORDER BY s.channel_id = '', lower(s.channel_name), lower(coalesce(nullif(u.name, ''), u.email))`, org, nilable(app))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SlackSubscription
	for rows.Next() {
		v, err := scanSlackSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetSlackSubscription returns one subscription of the team.
func (s *Store) GetSlackSubscription(ctx context.Context, org, id uuid.UUID) (SlackSubscription, error) {
	return scanSlackSub(s.PG.QueryRow(ctx, `SELECT `+slackSubCols+` FROM slack_subscriptions s LEFT JOIN users u ON u.id = s.user_id
		WHERE s.org_id = $1 AND s.id = $2`, org, id))
}

// SetSlackSubscriptionEvents changes which notifications a subscription gets.
func (s *Store) SetSlackSubscriptionEvents(ctx context.Context, org, id uuid.UUID, events []string) error {
	tag, err := s.PG.Exec(ctx, `UPDATE slack_subscriptions SET events = $3 WHERE org_id = $1 AND id = $2`, org, id, events)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteSlackSubscription removes one subscription of the team.
func (s *Store) DeleteSlackSubscription(ctx context.Context, org, id uuid.UUID) error {
	tag, err := s.PG.Exec(ctx, `DELETE FROM slack_subscriptions WHERE org_id = $1 AND id = $2`, org, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteSlackChannel removes a channel's subscriptions, e.g. after Slack archived it.
func (s *Store) DeleteSlackChannel(ctx context.Context, org uuid.UUID, channel string) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM slack_subscriptions WHERE org_id = $1 AND channel_id = $2`, org, channel)
	return err
}

// EnsureAppCreated is EnsureApp that also reports whether it created the app.
func (s *Store) EnsureAppCreated(ctx context.Context, org uuid.UUID, name string) (App, bool, error) {
	d := DefaultAutomation
	var id uuid.UUID
	err := s.PG.QueryRow(ctx, `INSERT INTO apps (id, org_id, name, archive_on_merge, archive_on_close, pr_comment) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (org_id, lower(name)) DO NOTHING RETURNING id`, newID(), org, name, d.ArchiveOnMerge, d.ArchiveOnClose, d.PRComment).Scan(&id)
	created := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return App{}, false, err
	}
	a, err := scanApp(s.PG.QueryRow(ctx, `SELECT `+appCols+` FROM apps a WHERE a.org_id = $1 AND lower(a.name) = lower($2)`, org, name))
	return a, created, err
}
