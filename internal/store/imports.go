package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ImportJob tracks one model import from an external provider.
type ImportJob struct {
	ID             string `json:"id"`
	OwnerID        string `json:"-"`
	ModelID        string `json:"modelId"`
	Provider       string `json:"provider"`
	SourceURL      string `json:"sourceUrl"`
	ExternalID     string `json:"externalId"`
	Status         string `json:"status"`
	Stage          string `json:"stage"`
	TotalFiles     int    `json:"totalFiles"`
	CompletedFiles int    `json:"completedFiles"`
	BytesTotal     int64  `json:"bytesTotal"`
	BytesDone      int64  `json:"bytesDone"`
	ErrorCode      string `json:"errorCode"`
	ErrorMessage   string `json:"errorMessage"`
	CreatedAt      int64  `json:"createdAt"`
	StartedAt      *int64 `json:"startedAt"`
	FinishedAt     *int64 `json:"finishedAt"`
}

// ModelImport is the provenance record for an imported model.
type ModelImport struct {
	ModelID         string `json:"modelId"`
	Provider        string `json:"provider"`
	ExternalID      string `json:"externalId"`
	SourceURL       string `json:"sourceUrl"`
	SourceTitle     string `json:"sourceTitle"`
	AuthorName      string `json:"authorName"`
	AuthorHandle    string `json:"authorHandle"`
	AuthorURL       string `json:"authorUrl"`
	LicenseRaw      string `json:"licenseRaw"`
	LicenseID       string `json:"licenseId"`
	LicenseURL      string `json:"licenseUrl"`
	PublishAllowed  bool   `json:"publishAllowed"`
	RawMetadataJSON string `json:"-"`
	ImportedBy      string `json:"-"`
	ImportedAt      int64  `json:"importedAt"`
}

// ProviderCredential is a per-user, reversibly encrypted provider secret.
type ProviderCredential struct {
	UserID         string
	Provider       string
	Ciphertext     []byte
	Nonce          []byte
	KeyVersion     int
	LastVerifiedAt *int64
	InvalidAt      *int64
	CreatedAt      int64
	UpdatedAt      int64
}

func (s *Store) CreateImportJob(ctx context.Context, j ImportJob) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO import_jobs(id,owner_id,model_id,provider,source_url,external_id,
		status,stage,total_files,completed_files,bytes_total,bytes_done,error_code,error_message,created_at,started_at,finished_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.OwnerID, j.ModelID, j.Provider, j.SourceURL, j.ExternalID, j.Status, j.Stage,
		j.TotalFiles, j.CompletedFiles, j.BytesTotal, j.BytesDone, j.ErrorCode, j.ErrorMessage,
		j.CreatedAt, nullInt64(j.StartedAt), nullInt64(j.FinishedAt))
	return err
}

func (s *Store) ImportJobByID(ctx context.Context, id string) (ImportJob, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id,owner_id,model_id,provider,source_url,external_id,status,stage,
		total_files,completed_files,bytes_total,bytes_done,error_code,error_message,created_at,started_at,finished_at
		FROM import_jobs WHERE id = ?`, id)
	return scanImportJob(row)
}

func (s *Store) LatestImportForModel(ctx context.Context, modelID string) (ImportJob, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id,owner_id,model_id,provider,source_url,external_id,status,stage,
		total_files,completed_files,bytes_total,bytes_done,error_code,error_message,created_at,started_at,finished_at
		FROM import_jobs WHERE model_id = ? ORDER BY created_at DESC LIMIT 1`, modelID)
	return scanImportJob(row)
}

func (s *Store) ImportJobsByOwner(ctx context.Context, ownerID string, limit int) ([]ImportJob, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,owner_id,model_id,provider,source_url,external_id,status,stage,
		total_files,completed_files,bytes_total,bytes_done,error_code,error_message,created_at,started_at,finished_at
		FROM import_jobs WHERE owner_id = ? ORDER BY created_at DESC LIMIT ?`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportJob
	for rows.Next() {
		j, err := scanImportJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if out == nil {
		out = []ImportJob{}
	}
	return out, rows.Err()
}

// ClaimImportJob atomically moves a queued job to running. It returns false
// when another worker already claimed the job.
func (s *Store) ClaimImportJob(ctx context.Context, id string, startedAt int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE import_jobs SET status='running', stage='resolving', started_at=?
		WHERE id = ? AND status = 'queued'`, startedAt, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) UpdateImportJob(ctx context.Context, id string, fields map[string]any) error {
	allowed := map[string]bool{
		"status": true, "stage": true, "total_files": true, "completed_files": true,
		"bytes_total": true, "bytes_done": true, "error_code": true, "error_message": true,
		"started_at": true, "finished_at": true,
	}
	var sets []string
	var args []any
	for k, v := range fields {
		if !allowed[k] {
			return fmt.Errorf("invalid import job field %q", k)
		}
		sets = append(sets, k+" = ?")
		args = append(args, v)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	_, err := s.DB.ExecContext(ctx, `UPDATE import_jobs SET `+joinComma(sets)+` WHERE id = ?`, args...)
	return err
}

func (s *Store) CountActiveImports(ctx context.Context, ownerID string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_jobs WHERE owner_id = ? AND status IN ('queued','running')`, ownerID).Scan(&n)
	return n, err
}

// RecoverImportJobs marks jobs interrupted by a restart as failed and returns
// queued jobs that still need a worker.
func (s *Store) RecoverImportJobs(ctx context.Context) ([]string, error) {
	now := time.Now().Unix()
	_, err := s.DB.ExecContext(ctx, `UPDATE import_jobs SET status='failed',stage='',finished_at=?,
		error_code='interrupted',error_message='The import was interrupted by a server restart. Retry it.'
		WHERE status='running'`, now)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM import_jobs WHERE status='queued' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) CreateModelImport(ctx context.Context, m ModelImport) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO model_imports(model_id,provider,external_id,source_url,source_title,
		author_name,author_handle,author_url,license_raw,license_id,license_url,publish_allowed,raw_metadata_json,
		imported_by,imported_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ModelID, m.Provider, m.ExternalID, m.SourceURL, m.SourceTitle, m.AuthorName, m.AuthorHandle,
		m.AuthorURL, m.LicenseRaw, m.LicenseID, m.LicenseURL, boolInt(m.PublishAllowed), m.RawMetadataJSON,
		nullString(m.ImportedBy), m.ImportedAt)
	return err
}

func (s *Store) ModelImportByModelID(ctx context.Context, modelID string) (ModelImport, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT model_id,provider,external_id,source_url,source_title,author_name,
		author_handle,author_url,license_raw,license_id,license_url,publish_allowed,raw_metadata_json,
		COALESCE(imported_by,''),imported_at FROM model_imports WHERE model_id = ?`, modelID)
	return scanModelImport(row)
}

func (s *Store) ModelImportBySource(ctx context.Context, ownerID, provider, externalID string) (ModelImport, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT model_id,provider,external_id,source_url,source_title,author_name,
		author_handle,author_url,license_raw,license_id,license_url,publish_allowed,raw_metadata_json,
		COALESCE(imported_by,''),imported_at FROM model_imports
		WHERE provider = ? AND external_id = ? AND imported_by = ?`, provider, externalID, ownerID)
	return scanModelImport(row)
}

// ClearModelMedia removes files, images, and attachments from a draft and
// returns their storage paths. Used before retrying an import.
// ModelFileSHAExists reports whether a file with the same content already
// exists on the model.
func (s *Store) ModelFileSHAExists(ctx context.Context, modelID, sha string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM model_files WHERE model_id = ? AND sha256 = ?`, modelID, sha).Scan(&n)
	return n > 0, err
}

func (s *Store) ClearModelMedia(ctx context.Context, modelID string) ([]string, error) {
	m, err := s.ModelByID(ctx, modelID, "")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, f := range m.Files {
		paths = append(paths, f.StorageRel)
	}
	for _, im := range m.Images {
		paths = append(paths, im.OriginalPath, im.LargePath, im.ThumbPath)
	}
	for _, a := range m.Attachments {
		paths = append(paths, a.StorageRel)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM model_files WHERE model_id = ?`, modelID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM model_images WHERE model_id = ?`, modelID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM model_attachments WHERE model_id = ?`, modelID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return paths, nil
}

func (s *Store) SetProviderCredential(ctx context.Context, c ProviderCredential) error {
	now := time.Now().Unix()
	if c.CreatedAt == 0 {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	_, err := s.DB.ExecContext(ctx, `INSERT INTO provider_credentials(user_id,provider,secret_ciphertext,
		secret_nonce,key_version,last_verified_at,invalid_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id,provider) DO UPDATE SET secret_ciphertext=excluded.secret_ciphertext,
		secret_nonce=excluded.secret_nonce,key_version=excluded.key_version,
		last_verified_at=excluded.last_verified_at,invalid_at=excluded.invalid_at,
		updated_at=excluded.updated_at`,
		c.UserID, c.Provider, c.Ciphertext, c.Nonce, c.KeyVersion, nullInt64(c.LastVerifiedAt),
		nullInt64(c.InvalidAt), c.CreatedAt, c.UpdatedAt)
	return err
}

func (s *Store) ProviderCredential(ctx context.Context, userID, provider string) (ProviderCredential, error) {
	var c ProviderCredential
	var verified, invalid sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT user_id,provider,secret_ciphertext,secret_nonce,key_version,
		last_verified_at,invalid_at,created_at,updated_at FROM provider_credentials
		WHERE user_id = ? AND provider = ?`, userID, provider).Scan(
		&c.UserID, &c.Provider, &c.Ciphertext, &c.Nonce, &c.KeyVersion, &verified, &invalid, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.LastVerifiedAt = int64Ptr(verified)
	c.InvalidAt = int64Ptr(invalid)
	return c, err
}

func (s *Store) DeleteProviderCredential(ctx context.Context, userID, provider string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM provider_credentials WHERE user_id = ? AND provider = ?`, userID, provider)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanImportJob(row rowScanner) (ImportJob, error) {
	var j ImportJob
	var started, finished sql.NullInt64
	err := row.Scan(&j.ID, &j.OwnerID, &j.ModelID, &j.Provider, &j.SourceURL, &j.ExternalID, &j.Status,
		&j.Stage, &j.TotalFiles, &j.CompletedFiles, &j.BytesTotal, &j.BytesDone, &j.ErrorCode, &j.ErrorMessage,
		&j.CreatedAt, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	j.StartedAt = int64Ptr(started)
	j.FinishedAt = int64Ptr(finished)
	return j, err
}

func scanModelImport(row rowScanner) (ModelImport, error) {
	var m ModelImport
	var publish int
	err := row.Scan(&m.ModelID, &m.Provider, &m.ExternalID, &m.SourceURL, &m.SourceTitle, &m.AuthorName,
		&m.AuthorHandle, &m.AuthorURL, &m.LicenseRaw, &m.LicenseID, &m.LicenseURL, &publish, &m.RawMetadataJSON,
		&m.ImportedBy, &m.ImportedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	m.PublishAllowed = publish == 1
	return m, err
}

func nullInt64(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func int64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}
