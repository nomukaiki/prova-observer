package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Repository is a tracked repository.
type Repository struct {
	ID             uuid.UUID
	Provider       string
	Owner, Name    string
	ExternalID     int64
	InstallationID int64
	DefaultBranch  string
	ProofCount     int
	// AppID and AppName are the app the repository belongs to (ListRepositories).
	AppID   uuid.UUID
	AppName string
	// Connection is how Prova follows its pull requests (ListRepositories): "github_app",
	// "public", "unreachable" or "unknown".
	Connection string
	// PRWorkflow is the pull request workflow in effect (ADR 0038); PRWorkflowOverride the
	// repository's own ("" follows the app). PRWorkflowVariable is the value last written to
	// its Actions variable PR_WORKFLOW and PRWorkflowError why the last write failed
	// (ListRepositories). PRWorkflowFound is the value someone else set on GitHub, which
	// Prova kept (PRWorkflowError "kept").
	PRWorkflow, PRWorkflowOverride, PRWorkflowVariable, PRWorkflowError, PRWorkflowFound string
}

// connectionExpr says how Prova follows a repository's pull requests: through the App;
// anonymously (some pull request got a state without the App, so it is public); not at
// all (GitHub would not show them: private without the App); or not known yet.
const connectionExpr = `CASE WHEN r.installation_id IS NOT NULL THEN 'github_app'
	WHEN EXISTS (SELECT 1 FROM pull_requests cp WHERE cp.repository_id = r.id AND cp.state <> '') THEN 'public'
	WHEN EXISTS (SELECT 1 FROM pull_requests cp WHERE cp.repository_id = r.id AND cp.synced_at IS NOT NULL) THEN 'unreachable'
	ELSE 'unknown' END`

// FullName is "owner/name".
func (r Repository) FullName() string { return r.Owner + "/" + r.Name }

// EnsureRepository returns the team's repository owner/name, creating it.
func (s *Store) EnsureRepository(ctx context.Context, org uuid.UUID, owner, name string) (Repository, error) {
	var r Repository
	var ext, inst *int64
	err := s.PG.QueryRow(ctx, `INSERT INTO repositories (id, org_id, owner, name) VALUES ($1, $2, $3, $4)
		ON CONFLICT (org_id, provider, owner, name) DO UPDATE SET owner = repositories.owner
		RETURNING id, provider, owner, name, external_id, installation_id, default_branch`, newID(), org, owner, name).
		Scan(&r.ID, &r.Provider, &r.Owner, &r.Name, &ext, &inst, &r.DefaultBranch)
	if ext != nil {
		r.ExternalID = *ext
	}
	if inst != nil {
		r.InstallationID = *inst
	}
	return r, err
}

// FindRepository returns the team's repository owner/name (case-insensitive).
func (s *Store) FindRepository(ctx context.Context, org uuid.UUID, owner, name string) (Repository, error) {
	var r Repository
	var ext, inst *int64
	err := s.PG.QueryRow(ctx, `SELECT id, provider, owner, name, external_id, installation_id, default_branch FROM repositories
		WHERE org_id = $1 AND lower(owner) = lower($2) AND lower(name) = lower($3)`, org, owner, name).
		Scan(&r.ID, &r.Provider, &r.Owner, &r.Name, &ext, &inst, &r.DefaultBranch)
	if ext != nil {
		r.ExternalID = *ext
	}
	if inst != nil {
		r.InstallationID = *inst
	}
	return r, notFound(err)
}

// SetRepositoryInstallation records the GitHub App installation that covers a repository
// in every team that tracks it under that installation's team.
func (s *Store) SetRepositoryInstallation(ctx context.Context, org uuid.UUID, owner, name string, externalID, installationID int64, defaultBranch string) error {
	r, err := s.EnsureRepository(ctx, org, owner, name)
	if err != nil {
		return err
	}
	_, err = s.PG.Exec(ctx, `UPDATE repositories SET external_id = $2, installation_id = $3, default_branch = COALESCE(NULLIF($4, ''), default_branch) WHERE id = $1`,
		r.ID, externalID, installationID, defaultBranch)
	return err
}

// ReleaseRepositories stops the team's repositories that installationID covered, other
// than those with the GitHub ids in keep, from using it: the installation no longer reaches
// them. It returns how many it released.
func (s *Store) ReleaseRepositories(ctx context.Context, org uuid.UUID, installationID int64, keep []int64) (int64, error) {
	if keep == nil {
		keep = []int64{}
	}
	tag, err := s.PG.Exec(ctx, `UPDATE repositories SET installation_id = NULL
		WHERE org_id = $1 AND installation_id = $2 AND NOT (COALESCE(external_id, 0) = ANY($3))`, org, installationID, keep)
	return tag.RowsAffected(), err
}

// ListRepositories lists the team's repositories with proof counts, app and connection.
func (s *Store) ListRepositories(ctx context.Context, org uuid.UUID) ([]Repository, error) {
	rows, err := s.PG.Query(ctx, `SELECT r.id, r.provider, r.owner, r.name, COALESCE(r.external_id, 0), COALESCE(r.installation_id, 0), r.default_branch,
			(SELECT count(DISTINCT l.proof_id) FROM proof_links l JOIN proofs lp ON lp.id = l.proof_id WHERE l.repository_id = r.id AND lp.deleted_at IS NULL),
			COALESCE(a.id, '00000000-0000-0000-0000-000000000000'::uuid), COALESCE(a.name, ''), `+connectionExpr+`,
			`+workflowExpr+`, r.pr_workflow, r.pr_workflow_variable, r.pr_workflow_error, r.pr_workflow_found
		FROM repositories r LEFT JOIN apps a ON a.id = r.app_id WHERE r.org_id = $1 ORDER BY lower(r.owner), lower(r.name)`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Repository
	for rows.Next() {
		var r Repository
		if err := rows.Scan(&r.ID, &r.Provider, &r.Owner, &r.Name, &r.ExternalID, &r.InstallationID, &r.DefaultBranch, &r.ProofCount,
			&r.AppID, &r.AppName, &r.Connection, &r.PRWorkflow, &r.PRWorkflowOverride, &r.PRWorkflowVariable, &r.PRWorkflowError, &r.PRWorkflowFound); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PullRequest is a pull request with proof counts.
type PullRequest struct {
	ID           uuid.UUID
	RepositoryID uuid.UUID
	Repository   string // owner/name
	Number       int
	Title        string
	State        string
	AuthorLogin  string
	HeadRef      string
	HeadSHA      string
	BaseRef      string
	URL          string
	UpdatedAt    time.Time
	ProofCount   int
	PassedCount  int
	FailedCount  int
}

// PullRequestMeta is what GitHub tells us about a pull request.
type PullRequestMeta struct {
	Title, State, AuthorLogin, HeadRef, HeadSHA, BaseRef, URL string
	MergedAt                                                  *time.Time
}

// EnsurePullRequest returns the pull request, creating a placeholder row.
func (s *Store) EnsurePullRequest(ctx context.Context, org uuid.UUID, repo Repository, number int) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.PG.QueryRow(ctx, `INSERT INTO pull_requests (id, org_id, repository_id, number, url) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (repository_id, number) DO UPDATE SET number = pull_requests.number RETURNING id`,
		newID(), org, repo.ID, number, "https://github.com/"+repo.FullName()+"/pull/"+itoa(number)).Scan(&id)
	return id, err
}

// UpdatePullRequestMeta stores metadata fetched from GitHub.
func (s *Store) UpdatePullRequestMeta(ctx context.Context, id uuid.UUID, m PullRequestMeta) error {
	_, err := s.PG.Exec(ctx, `UPDATE pull_requests SET title = $2, state = $3, author_login = $4, head_ref = $5, head_sha = $6, base_ref = $7,
		url = COALESCE(NULLIF($8, ''), url), merged_at = $9, synced_at = now(), updated_at = now() WHERE id = $1`,
		id, m.Title, m.State, m.AuthorLogin, m.HeadRef, m.HeadSHA, m.BaseRef, m.URL, m.MergedAt)
	return err
}

const prCols = `p.id, p.repository_id, r.owner || '/' || r.name, p.number, p.title, p.state, p.author_login, p.head_ref, p.head_sha, p.base_ref, p.url, p.updated_at,
	(SELECT count(*) FROM proof_links l JOIN proofs pr ON pr.id = l.proof_id WHERE l.pull_request_id = p.id AND pr.deleted_at IS NULL),
	(SELECT count(*) FROM proof_links l JOIN proofs pr ON pr.id = l.proof_id WHERE l.pull_request_id = p.id AND pr.deleted_at IS NULL AND pr.status = 'passed'),
	(SELECT count(*) FROM proof_links l JOIN proofs pr ON pr.id = l.proof_id WHERE l.pull_request_id = p.id AND pr.deleted_at IS NULL AND pr.status = 'failed')`

func scanPR(row pgx.Row) (PullRequest, error) {
	var p PullRequest
	err := row.Scan(&p.ID, &p.RepositoryID, &p.Repository, &p.Number, &p.Title, &p.State, &p.AuthorLogin, &p.HeadRef, &p.HeadSHA, &p.BaseRef, &p.URL, &p.UpdatedAt,
		&p.ProofCount, &p.PassedCount, &p.FailedCount)
	return p, notFound(err)
}

// GetPullRequest returns a pull request of the team by repository and number.
func (s *Store) GetPullRequest(ctx context.Context, org uuid.UUID, owner, name string, number int) (PullRequest, error) {
	return scanPR(s.PG.QueryRow(ctx, `SELECT `+prCols+` FROM pull_requests p JOIN repositories r ON r.id = p.repository_id
		WHERE p.org_id = $1 AND lower(r.owner) = lower($2) AND lower(r.name) = lower($3) AND p.number = $4`, org, owner, name, number))
}

// GetPullRequestByID returns a pull request with its team and GitHub App installation
// (worker use; no team filter).
func (s *Store) GetPullRequestByID(ctx context.Context, id uuid.UUID) (PullRequest, uuid.UUID, int64, error) {
	var p PullRequest
	var org uuid.UUID
	var inst int64
	err := s.PG.QueryRow(ctx, `SELECT `+prCols+`, p.org_id, COALESCE(r.installation_id, 0) FROM pull_requests p JOIN repositories r ON r.id = p.repository_id WHERE p.id = $1`, id).
		Scan(&p.ID, &p.RepositoryID, &p.Repository, &p.Number, &p.Title, &p.State, &p.AuthorLogin, &p.HeadRef, &p.HeadSHA, &p.BaseRef, &p.URL, &p.UpdatedAt,
			&p.ProofCount, &p.PassedCount, &p.FailedCount, &org, &inst)
	return p, org, inst, notFound(err)
}

// ListPullRequests lists pull requests that have proofs, most recently updated first.
func (s *Store) ListPullRequests(ctx context.Context, org uuid.UUID, owner, name string, pageSize int32, rd Reader) ([]PullRequest, error) {
	q := `SELECT ` + prCols + ` FROM pull_requests p JOIN repositories r ON r.id = p.repository_id
		WHERE p.org_id = $1`
	args := []any{org}
	if rd.Limited() {
		// Only pull requests with a proof the person may see (ADR 0018).
		args = append(args, rd.UserID)
		q += ` AND EXISTS (SELECT 1 FROM proof_links l JOIN proofs p2 ON p2.id = l.proof_id WHERE l.pull_request_id = p.id AND p2.deleted_at IS NULL AND ` +
			strings.ReplaceAll(visibleExpr("$2"), "p.", "p2.") + `)`
	} else {
		q += ` AND EXISTS (SELECT 1 FROM proof_links l JOIN proofs p2 ON p2.id = l.proof_id WHERE l.pull_request_id = p.id AND p2.deleted_at IS NULL)`
	}
	if owner != "" {
		q += ` AND lower(r.owner) = lower($` + itoa(len(args)+1) + `) AND lower(r.name) = lower($` + itoa(len(args)+2) + `)`
		args = append(args, owner, name)
	}
	q += ` ORDER BY p.updated_at DESC LIMIT ` + itoa(clampPage(pageSize))
	rows, err := s.PG.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PullRequest
	for rows.Next() {
		p, err := scanPR(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PullRequestsOfProof returns the ids of pull requests a proof links to.
func (s *Store) PullRequestsOfProof(ctx context.Context, proofID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.PG.Query(ctx, `SELECT pull_request_id FROM proof_links WHERE proof_id = $1 AND pull_request_id IS NOT NULL`, proofID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Link links a proof to a repository and optionally a pull request.
func (s *Store) Link(ctx context.Context, proofID, repoID uuid.UUID, prID *uuid.UUID, commit string) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO proof_links (id, proof_id, repository_id, pull_request_id, commit_sha) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (proof_id, repository_id, COALESCE(pull_request_id, '00000000-0000-0000-0000-000000000000')) DO UPDATE SET commit_sha = COALESCE(NULLIF(EXCLUDED.commit_sha, ''), proof_links.commit_sha)`,
		newID(), proofID, repoID, prID, commit)
	if err == nil && prID != nil {
		_, err = s.PG.Exec(ctx, `UPDATE pull_requests SET updated_at = now() WHERE id = $1`, *prID)
	}
	if err == nil {
		// A proof without an app takes the app of the repository it links to, and a
		// repository without an app joins the app of its first proof that has one (ADR 0017).
		_, err = s.PG.Exec(ctx, `UPDATE proofs p SET app = a.name FROM repositories r JOIN apps a ON a.id = r.app_id
			WHERE p.id = $1 AND r.id = $2 AND p.app = ''`, proofID, repoID)
	}
	if err == nil {
		_, err = s.PG.Exec(ctx, `UPDATE repositories r SET app_id = a.id FROM proofs p JOIN apps a ON a.org_id = p.org_id AND lower(a.name) = lower(p.app)
			WHERE p.id = $1 AND r.id = $2 AND r.app_id IS NULL AND p.app <> ''`, proofID, repoID)
	}
	return err
}

// Unlink removes a link.
func (s *Store) Unlink(ctx context.Context, proofID, repoID uuid.UUID, prID *uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM proof_links WHERE proof_id = $1 AND repository_id = $2 AND pull_request_id IS NOT DISTINCT FROM $3`, proofID, repoID, prID)
	return err
}

// Installation links a GitHub App installation to a team.
func (s *Store) SaveInstallation(ctx context.Context, org uuid.UUID, installationID int64, account string) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO github_installations (installation_id, org_id, account_login) VALUES ($1, $2, $3)
		ON CONFLICT (installation_id) DO UPDATE SET account_login = EXCLUDED.account_login, suspended_at = NULL`, installationID, org, account)
	return err
}

// MoveInstallation moves an installation from team from to team to. The repositories of
// team from stop using it. ErrNotFound when it is not linked to from.
func (s *Store) MoveInstallation(ctx context.Context, installationID int64, from, to uuid.UUID) error {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE github_installations SET org_id = $3 WHERE installation_id = $1 AND org_id = $2`, installationID, from, to)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE repositories SET installation_id = NULL WHERE installation_id = $1 AND org_id = $2`, installationID, from); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Installation is a GitHub App installation linked to a team.
type Installation struct {
	ID              int64
	AccountLogin    string
	RepositoryCount int
}

// ListInstallations lists the team's installations of the GitHub App, by account.
func (s *Store) ListInstallations(ctx context.Context, org uuid.UUID) ([]Installation, error) {
	rows, err := s.PG.Query(ctx, `SELECT i.installation_id, i.account_login,
			(SELECT count(*) FROM repositories r WHERE r.org_id = i.org_id AND r.installation_id = i.installation_id)
		FROM github_installations i WHERE i.org_id = $1 AND i.suspended_at IS NULL ORDER BY lower(i.account_login), i.installation_id`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Installation
	for rows.Next() {
		var in Installation
		if err := rows.Scan(&in.ID, &in.AccountLogin, &in.RepositoryCount); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// InstallationOrg returns the team of an installation.
func (s *Store) InstallationOrg(ctx context.Context, installationID int64) (uuid.UUID, error) {
	var org uuid.UUID
	err := s.PG.QueryRow(ctx, `SELECT org_id FROM github_installations WHERE installation_id = $1 AND suspended_at IS NULL`, installationID).Scan(&org)
	return org, notFound(err)
}

// DeleteInstallation forgets an installation.
func (s *Store) DeleteInstallation(ctx context.Context, installationID int64) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM github_installations WHERE installation_id = $1`, installationID)
	if err == nil {
		_, err = s.PG.Exec(ctx, `UPDATE repositories SET installation_id = NULL WHERE installation_id = $1`, installationID)
	}
	return err
}

// PRComment is the stored summary comment of a pull request.
func (s *Store) PRComment(ctx context.Context, prID uuid.UUID) (commentID int64, bodyHash string, err error) {
	err = s.PG.QueryRow(ctx, `SELECT comment_id, body_hash FROM pr_comments WHERE pull_request_id = $1`, prID).Scan(&commentID, &bodyHash)
	return commentID, bodyHash, notFound(err)
}

// SavePRComment records the summary comment.
func (s *Store) SavePRComment(ctx context.Context, prID uuid.UUID, commentID int64, bodyHash string) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO pr_comments (pull_request_id, comment_id, body_hash) VALUES ($1, $2, $3)
		ON CONFLICT (pull_request_id) DO UPDATE SET comment_id = EXCLUDED.comment_id, body_hash = EXCLUDED.body_hash, updated_at = now()`, prID, commentID, bodyHash)
	return err
}

// MarkPullRequestSynced records a sync attempt that GitHub could not answer (not visible,
// rate limited), so the refresh moves on to other pull requests.
func (s *Store) MarkPullRequestSynced(ctx context.Context, id uuid.UUID) error {
	_, err := s.PG.Exec(ctx, `UPDATE pull_requests SET synced_at = now() WHERE id = $1`, id)
	return err
}

// StalePullRequest is a pull request whose state may still change.
type StalePullRequest struct {
	ID        uuid.UUID
	Installed bool // the GitHub App covers its repository
}

// StalePullRequests returns pull requests with proofs that are not merged or closed and
// were last synced before the cutoff (or never), oldest sync first: at most limit whose
// repository has the GitHub App and at most publicLimit without it.
func (s *Store) StalePullRequests(ctx context.Context, before time.Time, limit, publicLimit int) ([]StalePullRequest, error) {
	rows, err := s.PG.Query(ctx, `SELECT id, installed FROM (
			SELECT p.id, r.installation_id IS NOT NULL AS installed, p.synced_at,
				row_number() OVER (PARTITION BY r.installation_id IS NOT NULL ORDER BY p.synced_at NULLS FIRST, p.id) AS n
			FROM pull_requests p JOIN repositories r ON r.id = p.repository_id
			WHERE p.state NOT IN ('merged', 'closed') AND (p.synced_at IS NULL OR p.synced_at < $1)
				AND EXISTS (SELECT 1 FROM proof_links l WHERE l.pull_request_id = p.id)) x
		WHERE (installed AND n <= $2) OR (NOT installed AND n <= $3)
		ORDER BY synced_at NULLS FIRST`, before, limit, publicLimit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (StalePullRequest, error) {
		var p StalePullRequest
		return p, r.Scan(&p.ID, &p.Installed)
	})
}

// SawGitHubWebhook records that a GitHub App event with a valid signature arrived. It writes
// at most once a minute.
func (s *Store) SawGitHubWebhook(ctx context.Context) error {
	_, err := s.PG.Exec(ctx, `INSERT INTO github_webhook_status (id, last_delivery_at) VALUES (true, now())
		ON CONFLICT (id) DO UPDATE SET last_delivery_at = now()
		WHERE github_webhook_status.last_delivery_at < now() - interval '1 minute'`)
	return err
}

// LastGitHubWebhook returns when the deployment last received a GitHub App event; the zero
// time when it never has.
func (s *Store) LastGitHubWebhook(ctx context.Context) (time.Time, error) {
	var t time.Time
	err := s.PG.QueryRow(ctx, `SELECT last_delivery_at FROM github_webhook_status`).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return t, err
}
