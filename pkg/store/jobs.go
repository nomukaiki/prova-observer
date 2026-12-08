package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Job kinds.
const (
	JobPRComment = "pr_comment"
	JobSyncPR    = "sync_pr"
	JobPRCheck   = "pr_check"
)

// Job is a background task.
type Job struct {
	ID       int64
	Kind     string
	Key      string
	Payload  json.RawMessage
	Attempts int
}

// Enqueue schedules a job to run after delay. A pending job with the same kind and key is
// pushed back to the new time instead (debounce).
func (s *Store) Enqueue(ctx context.Context, kind, key string, payload any, delay time.Duration) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.PG.Exec(ctx, `INSERT INTO jobs (kind, key, payload, run_at) VALUES ($1, $2, $3, now() + make_interval(secs => $4))
		ON CONFLICT (kind, key) DO UPDATE SET payload = EXCLUDED.payload, run_at = EXCLUDED.run_at, attempts = 0`, kind, key, b, delay.Seconds())
	return err
}

// ClaimJob takes the next due job and runs fn on it. Success deletes the job; failure
// retries with backoff (at most 8 attempts). It returns false when no job was due.
func (s *Store) ClaimJob(ctx context.Context, fn func(context.Context, Job) error) (bool, error) {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var j Job
	err = tx.QueryRow(ctx, `SELECT id, kind, key, payload, attempts FROM jobs WHERE run_at <= now() ORDER BY run_at LIMIT 1 FOR UPDATE SKIP LOCKED`).
		Scan(&j.ID, &j.Kind, &j.Key, &j.Payload, &j.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if runErr := fn(ctx, j); runErr != nil {
		if j.Attempts+1 >= 8 {
			_, err = tx.Exec(ctx, `DELETE FROM jobs WHERE id = $1`, j.ID)
		} else {
			backoff := time.Duration(1<<j.Attempts) * 10 * time.Second
			_, err = tx.Exec(ctx, `UPDATE jobs SET attempts = attempts + 1, last_error = $2, run_at = now() + make_interval(secs => $3) WHERE id = $1`,
				j.ID, runErr.Error(), backoff.Seconds())
		}
		if err != nil {
			return true, err
		}
		return true, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM jobs WHERE id = $1`, j.ID); err != nil {
		return true, err
	}
	return true, tx.Commit(ctx)
}
