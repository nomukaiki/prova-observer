// Package migrations applies the embedded SQL schema to Postgres.
//
// Files are applied in lexical order and recorded in a schema_migrations table. Applied
// files are never edited; changes go in a new NNNN_name.sql file.
//
// Distributions built on the engine (prova-cloud) add their own schema with a Set: its
// files are recorded as "<namespace>/<version>" so they never collide with engine versions.
// Apply the engine's migrations first, then the extension sets.
package migrations

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed postgres/*.sql
var files embed.FS

type migration struct {
	version string
	sql     string
}

// Set is a group of migrations outside the engine, e.g. a hosted distribution's tables.
// Postgres holds NNNN_name.sql files at its root.
type Set struct {
	Namespace string // required, e.g. "cloud"; must not contain "/"
	Postgres  fs.FS
}

func (s Set) validate() error {
	if s.Namespace == "" || strings.Contains(s.Namespace, "/") {
		return fmt.Errorf("migrations: invalid namespace %q", s.Namespace)
	}
	return nil
}

func engineFS(dir string) fs.FS {
	sub, err := fs.Sub(files, dir)
	if err != nil {
		panic(err) // embedded directory always exists
	}
	return sub
}

// load reads *.sql files at the root of fsys, sorted by name. Versions get prefix
// prepended ("" for the engine's own files, which keeps existing records valid).
func load(fsys fs.FS, prefix string) ([]migration, error) {
	if fsys == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: prefix + strings.TrimSuffix(e.Name(), ".sql"), sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// Postgres applies the engine's pending Postgres migrations, each in its own transaction.
func Postgres(ctx context.Context, pool *pgxpool.Pool, logf func(string, ...any)) error {
	ms, err := load(engineFS("postgres"), "")
	if err != nil {
		return err
	}
	return applyPostgres(ctx, pool, ms, logf)
}

// PostgresSet applies a Set's pending Postgres migrations. Run it after Postgres.
func PostgresSet(ctx context.Context, pool *pgxpool.Pool, set Set, logf func(string, ...any)) error {
	if err := set.validate(); err != nil {
		return err
	}
	ms, err := load(set.Postgres, set.Namespace+"/")
	if err != nil {
		return err
	}
	return applyPostgres(ctx, pool, ms, logf)
}

// lockKey is the Postgres advisory lock held while migrations run, so concurrent runs (two
// migrate jobs, or test packages sharing a database) apply each file once, one at a time.
const lockKey = 7_291_046_218_334_101 // arbitrary, fixed

func applyPostgres(ctx context.Context, pool *pgxpool.Pool, ms []migration, logf func(string, ...any)) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(lockKey)); err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, int64(lockKey)) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	for _, m := range ms {
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, m.version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("postgres migration %s: %w", m.version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		logf("postgres: applied %s", m.version)
	}
	return nil
}
