package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// HTTPExchange is a stored API request and response.
type HTTPExchange struct {
	Method          string      `json:"method"`
	URL             string      `json:"url"`
	RequestHeaders  [][2]string `json:"request_headers,omitempty"`
	RequestBody     string      `json:"request_body,omitempty"`
	Status          int         `json:"status"`
	ResponseHeaders [][2]string `json:"response_headers,omitempty"`
	ResponseBody    string      `json:"response_body,omitempty"`
	DurationMS      int64       `json:"duration_ms,omitempty"`
}

// Evidence is a piece of evidence.
type Evidence struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	ProofID     uuid.UUID
	Step        int
	Kind        string
	Title       string
	Description string
	DataSource  string
	ContentType string
	SizeBytes   int64
	SHA256      string
	StorageKey  string
	Text        string
	HTTP        *HTTPExchange
	State       string
	// Markers are where each step starts in a video, ordered by StartMS (ADR 0041).
	Markers []VideoMarker
	// Captions are a video's subtitles, ordered by StartMS (ADR 0061).
	Captions  []VideoCaption
	CreatedAt time.Time
}

// VideoMarker is a moment in a video where one of the steps it shows starts.
type VideoMarker struct {
	StartMS int64  `json:"start_ms"`
	Title   string `json:"title"`
	Step    int    `json:"step,omitempty"`
}

// VideoCaption is a subtitle of a video, shown until the next one starts. Kind is goal,
// action, expect, problem or empty.
type VideoCaption struct {
	StartMS int64  `json:"start_ms"`
	Kind    string `json:"kind,omitempty"`
	Text    string `json:"text"`
}

const evidenceCols = `id, org_id, proof_id, step, kind, title, description, data_source, content_type, size_bytes, sha256, storage_key, body_text, body_json, state, markers, captions, created_at`

func scanEvidence(row pgx.Row) (Evidence, error) {
	var e Evidence
	var body, markers, captions []byte
	err := row.Scan(&e.ID, &e.OrgID, &e.ProofID, &e.Step, &e.Kind, &e.Title, &e.Description, &e.DataSource, &e.ContentType, &e.SizeBytes, &e.SHA256,
		&e.StorageKey, &e.Text, &body, &e.State, &markers, &captions, &e.CreatedAt)
	if err != nil {
		return e, notFound(err)
	}
	if len(markers) > 0 {
		if err := json.Unmarshal(markers, &e.Markers); err != nil {
			return e, err
		}
	}
	if len(captions) > 0 {
		if err := json.Unmarshal(captions, &e.Captions); err != nil {
			return e, err
		}
	}
	if len(body) > 0 {
		e.HTTP = &HTTPExchange{}
		if err := json.Unmarshal(body, e.HTTP); err != nil {
			return e, err
		}
	}
	return e, nil
}

// NewEvidenceID returns an id for an evidence item about to be stored (its storage key
// is derived from it).
func NewEvidenceID() uuid.UUID { return newID() }

// CreateEvidence inserts an evidence item. e.ID may be preset.
func (s *Store) CreateEvidence(ctx context.Context, e Evidence) (Evidence, error) {
	if e.ID == uuid.Nil {
		e.ID = newID()
	}
	if e.State == "" {
		e.State = "ready"
	}
	if e.DataSource == "" {
		e.DataSource = "unspecified"
	}
	var body []byte
	if e.HTTP != nil {
		var err error
		if body, err = json.Marshal(e.HTTP); err != nil {
			return e, err
		}
	}
	markers, err := listJSON(e.Markers)
	if err != nil {
		return e, err
	}
	captions, err := listJSON(e.Captions)
	if err != nil {
		return e, err
	}
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return e, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE proofs SET updated_at = now() WHERE org_id = $1 AND id = $2`, e.OrgID, e.ProofID)
	if err != nil {
		return e, err
	}
	if tag.RowsAffected() == 0 {
		return e, ErrNotFound
	}
	if _, err := tx.Exec(ctx, `INSERT INTO evidence (`+evidenceCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, now())`,
		e.ID, e.OrgID, e.ProofID, e.Step, e.Kind, e.Title, e.Description, e.DataSource, e.ContentType, e.SizeBytes, e.SHA256, e.StorageKey, e.Text, body, e.State, markers, captions); err != nil {
		return e, err
	}
	if err := tx.Commit(ctx); err != nil {
		return e, err
	}
	return s.GetEvidence(ctx, e.OrgID, e.ID)
}

// listJSON encodes a video's markers or captions; none is NULL.
func listJSON[T any](l []T) ([]byte, error) {
	if len(l) == 0 {
		return nil, nil
	}
	return json.Marshal(l)
}

// SetVideoMarkers replaces the markers of a video of the team (none clears them).
func (s *Store) SetVideoMarkers(ctx context.Context, org, id uuid.UUID, m []VideoMarker) (Evidence, error) {
	b, err := listJSON(m)
	if err != nil {
		return Evidence{}, err
	}
	return s.setVideoColumn(ctx, org, id, "markers", b)
}

// SetVideoCaptions replaces the subtitles of a video of the team (none clears them).
func (s *Store) SetVideoCaptions(ctx context.Context, org, id uuid.UUID, c []VideoCaption) (Evidence, error) {
	b, err := listJSON(c)
	if err != nil {
		return Evidence{}, err
	}
	return s.setVideoColumn(ctx, org, id, "captions", b)
}

// setVideoColumn sets a JSON column (a fixed name, never input) of a video.
func (s *Store) setVideoColumn(ctx context.Context, org, id uuid.UUID, column string, b []byte) (Evidence, error) {
	var proof uuid.UUID
	if err := s.PG.QueryRow(ctx, `UPDATE evidence SET `+column+` = $3 WHERE org_id = $1 AND id = $2 AND kind = 'video' RETURNING proof_id`, org, id, b).Scan(&proof); err != nil {
		return Evidence{}, notFound(err)
	}
	if _, err := s.PG.Exec(ctx, `UPDATE proofs SET updated_at = now() WHERE org_id = $1 AND id = $2`, org, proof); err != nil {
		return Evidence{}, err
	}
	return s.GetEvidence(ctx, org, id)
}

// GetEvidence returns an evidence item of the team.
func (s *Store) GetEvidence(ctx context.Context, org, id uuid.UUID) (Evidence, error) {
	return scanEvidence(s.PG.QueryRow(ctx, `SELECT `+evidenceCols+` FROM evidence WHERE org_id = $1 AND id = $2`, org, id))
}

// GetEvidenceByID returns an evidence item without a team filter (signed blob URLs carry
// the id and are verified before this is called).
func (s *Store) GetEvidenceByID(ctx context.Context, id uuid.UUID) (Evidence, error) {
	return scanEvidence(s.PG.QueryRow(ctx, `SELECT `+evidenceCols+` FROM evidence WHERE id = $1`, id))
}

// ListEvidence returns a proof's evidence in creation order.
func (s *Store) ListEvidence(ctx context.Context, org, proofID uuid.UUID) ([]Evidence, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+evidenceCols+` FROM evidence WHERE org_id = $1 AND proof_id = $2 ORDER BY created_at, id`, org, proofID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Evidence
	for rows.Next() {
		e, err := scanEvidence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteEvidence deletes an evidence item of the team and returns its storage key.
func (s *Store) DeleteEvidence(ctx context.Context, org, id uuid.UUID) (string, error) {
	var key string
	err := s.PG.QueryRow(ctx, `DELETE FROM evidence WHERE org_id = $1 AND id = $2 RETURNING storage_key`, org, id).Scan(&key)
	return key, notFound(err)
}

// Upload is a resumable upload session.
type Upload struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	EvidenceID  uuid.UUID
	Offset      int64
	Total       int64
	Parts       int
	CompletedAt *time.Time
	ExpiresAt   time.Time
	// From the evidence row.
	StorageKey  string
	ContentType string
}

// CreateUpload stores an upload session for an evidence item in state uploading.
func (s *Store) CreateUpload(ctx context.Context, org, evidenceID uuid.UUID, total int64, tokenHash []byte, ttl time.Duration) (Upload, error) {
	id := newID()
	if _, err := s.PG.Exec(ctx, `INSERT INTO uploads (id, org_id, evidence_id, upload_token_hash, total_bytes, expires_at) VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6))`,
		id, org, evidenceID, tokenHash, total, ttl.Seconds()); err != nil {
		return Upload{}, err
	}
	return s.GetUpload(ctx, org, id)
}

const uploadCols = `u.id, u.org_id, u.evidence_id, u.offset_bytes, u.total_bytes, u.parts, u.completed_at, u.expires_at, e.storage_key, e.content_type`

func scanUpload(row pgx.Row) (Upload, error) {
	var u Upload
	err := row.Scan(&u.ID, &u.OrgID, &u.EvidenceID, &u.Offset, &u.Total, &u.Parts, &u.CompletedAt, &u.ExpiresAt, &u.StorageKey, &u.ContentType)
	return u, notFound(err)
}

// GetUpload returns an upload of the team.
func (s *Store) GetUpload(ctx context.Context, org, id uuid.UUID) (Upload, error) {
	return scanUpload(s.PG.QueryRow(ctx, `SELECT `+uploadCols+` FROM uploads u JOIN evidence e ON e.id = u.evidence_id WHERE u.org_id = $1 AND u.id = $2`, org, id))
}

// UploadForToken returns an unexpired upload whose token hash matches.
func (s *Store) UploadForToken(ctx context.Context, id uuid.UUID, tokenHash []byte) (Upload, error) {
	return scanUpload(s.PG.QueryRow(ctx, `SELECT `+uploadCols+` FROM uploads u JOIN evidence e ON e.id = u.evidence_id
		WHERE u.id = $1 AND u.upload_token_hash = $2 AND u.expires_at > now()`, id, tokenHash))
}

// LockUpload starts a transaction holding the upload's row lock, so concurrent PATCH
// requests to one upload are serialised. The caller commits or rolls back.
func (s *Store) LockUpload(ctx context.Context, id uuid.UUID) (pgx.Tx, Upload, error) {
	tx, err := s.PG.Begin(ctx)
	if err != nil {
		return nil, Upload{}, err
	}
	u, err := scanUpload(tx.QueryRow(ctx, `SELECT `+uploadCols+` FROM uploads u JOIN evidence e ON e.id = u.evidence_id WHERE u.id = $1 FOR UPDATE OF u`, id))
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, u, err
	}
	return tx, u, nil
}

// AdvanceUpload records a stored part inside the lock transaction.
func AdvanceUpload(ctx context.Context, tx pgx.Tx, id uuid.UUID, newOffset int64) error {
	_, err := tx.Exec(ctx, `UPDATE uploads SET offset_bytes = $2, parts = parts + 1 WHERE id = $1`, id, newOffset)
	return err
}

// CompleteUpload marks the upload and its evidence finished inside the lock transaction.
func CompleteUpload(ctx context.Context, tx pgx.Tx, u Upload, size int64, sha string) error {
	if _, err := tx.Exec(ctx, `UPDATE uploads SET completed_at = now() WHERE id = $1`, u.ID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE evidence SET state = 'ready', size_bytes = $2, sha256 = $3 WHERE id = $1`, u.EvidenceID, size, sha)
	return err
}

// ExpiredUploads returns unfinished uploads past their expiry (worker cleanup).
func (s *Store) ExpiredUploads(ctx context.Context) ([]Upload, error) {
	rows, err := s.PG.Query(ctx, `SELECT `+uploadCols+` FROM uploads u JOIN evidence e ON e.id = u.evidence_id WHERE u.completed_at IS NULL AND u.expires_at < now() LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Upload
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// DropUpload deletes an abandoned upload and its evidence row.
func (s *Store) DropUpload(ctx context.Context, u Upload) error {
	_, err := s.PG.Exec(ctx, `DELETE FROM evidence WHERE id = $1 AND state = 'uploading'`, u.EvidenceID)
	return err
}
