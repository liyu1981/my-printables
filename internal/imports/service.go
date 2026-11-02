package imports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"myprintables/internal/config"
	imgproc "myprintables/internal/imaging"
	"myprintables/internal/secrets"
	"myprintables/internal/storage"
	"myprintables/internal/store"
)

var errDuplicateFile = errors.New("duplicate file")

const (
	defaultMaxTotalMB = 2048
	defaultMaxFiles   = 50
	maxDescription    = 20000
	maxTitle          = 120
)

// State is the API view of an import and its provenance.
type State struct {
	Job    *store.ImportJob   `json:"job"`
	Import *store.ModelImport `json:"import"`
	Model  *store.Model       `json:"model"`
}

// CredentialStatus is the safe, non-secret view of a provider credential.
type CredentialStatus struct {
	Configured     bool   `json:"configured"`
	Last4          string `json:"last4,omitempty"`
	LastVerifiedAt *int64 `json:"lastVerifiedAt"`
	InvalidAt      *int64 `json:"invalidAt"`
	Verified       bool   `json:"verified"`
	Warning        string `json:"warning,omitempty"`
}

// Service owns provider adapters and the background import worker.
type Service struct {
	cfg       *config.Config
	st        *store.Store
	fs        *storage.Store
	log       *slog.Logger
	client    *SafeClient
	providers map[string]Provider
	creds     *secrets.Box
	credErr   error

	queue   chan string
	stop    chan struct{}
	sem     chan struct{}
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

func New(cfg *config.Config, st *store.Store, fs *storage.Store, log *slog.Logger) *Service {
	box, err := secrets.Open(cfg.DataDir, cfg.SecretKey)
	client := NewSafeClient()
	s := &Service{
		cfg: cfg, st: st, fs: fs, log: log, client: client,
		providers: map[string]Provider{},
		creds:     box, credErr: err,
		queue: make(chan string, 64), stop: make(chan struct{}),
		sem: make(chan struct{}, 2), cancels: map[string]context.CancelFunc{},
	}
	if err != nil {
		log.Warn("provider credentials disabled", "error", err)
	}
	s.providers[ProviderPrintables] = NewPrintablesProvider(client)
	s.providers[ProviderThingiverse] = NewThingiverseProvider(client)
	go s.recover()
	go s.loop()
	return s
}

// Close stops accepting new jobs. Active downloads continue until the process exits.
func (s *Service) Close() { close(s.stop) }

func (s *Service) recover() {
	ids, err := s.st.RecoverImportJobs(context.Background())
	if err != nil {
		s.log.Error("recover imports", "error", err)
		return
	}
	for _, id := range ids {
		s.enqueue(id)
	}
}

func (s *Service) loop() {
	for {
		select {
		case <-s.stop:
			return
		case id := <-s.queue:
			s.sem <- struct{}{}
			go func(jobID string) {
				defer func() { <-s.sem }()
				s.process(jobID)
			}(id)
		}
	}
}

func (s *Service) enqueue(id string) {
	select {
	case s.queue <- id:
	default:
		s.log.Warn("import queue full", "job", id)
	}
}

func (s *Service) ImportEnabled() bool {
	return s.st.Setting("import_enabled", "true") == "true"
}

func (s *Service) providerForURL(raw string) (Provider, Ref, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, Ref{}, ErrUnsupportedURL
	}
	for _, p := range s.providers {
		if ref, ok := p.Match(u); ok {
			return p, ref, nil
		}
	}
	return nil, Ref{}, ErrUnsupportedURL
}

func (s *Service) resolve(ctx context.Context, userID, rawURL string) (Provider, Ref, *RemoteModel, string, string, error) {
	provider, ref, err := s.providerForURL(rawURL)
	if err != nil {
		return nil, Ref{}, nil, "", "", err
	}
	creds, err := s.credentialsFor(ctx, userID, provider.ID())
	if err != nil {
		return nil, Ref{}, nil, "", "", err
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rm, err := provider.Fetch(fetchCtx, ref, creds)
	if err != nil {
		if errors.Is(err, ErrTokenInvalid) || errors.Is(err, ErrUnauthorized) {
			s.markCredentialInvalid(ctx, userID)
			return nil, Ref{}, nil, "", "", ErrTokenInvalid
		}
		return nil, Ref{}, nil, "", "", normalizeProviderError(err)
	}
	if !rm.License.ImportAllowed {
		msg := rm.License.Note
		if msg == "" {
			msg = "That model's license does not allow importing it."
		}
		return nil, Ref{}, nil, "", "", newError("license_blocked", msg, 403)
	}
	rm.Files = s.filterFiles(rm.Files)
	if len(rm.Files) == 0 {
		return nil, Ref{}, nil, "", "", ErrNoFiles
	}
	if len(rm.Files) > s.maxFiles() {
		return nil, Ref{}, nil, "", "", newError("too_many_files", fmt.Sprintf("That model has more than %d files.", s.maxFiles()), 400)
	}
	categoryID, categoryName := MapCategory(ctx, s.st, rm.CategoryName)
	return provider, ref, rm, categoryID, categoryName, nil
}

func (s *Service) Preview(ctx context.Context, userID, rawURL string) (Preview, error) {
	if !s.ImportEnabled() {
		return Preview{}, newError("import_disabled", "Import is disabled on this instance.", 403)
	}
	_, ref, rm, categoryID, categoryName, err := s.resolve(ctx, userID, rawURL)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{
		Provider:       rm.Provider,
		ExternalID:     rm.ExternalID,
		SourceURL:      rm.SourceURL,
		Title:          rm.Title,
		Description:    rm.Description,
		AuthorName:     rm.AuthorName,
		AuthorHandle:   rm.AuthorHandle,
		AuthorURL:      rm.AuthorURL,
		CategoryID:     categoryID,
		CategoryName:   categoryName,
		Tags:           rm.Tags,
		License:        rm.License,
		TotalFiles:     len(rm.Files),
		PublishAllowed: rm.License.PublishAllowed,
	}
	for _, f := range rm.Files {
		p.Files = append(p.Files, PreviewFile{Name: f.Name, Format: f.Format, Kind: f.Kind, SizeBytes: f.SizeBytes})
		p.TotalBytes += f.SizeBytes
	}
	for _, im := range rm.Images {
		p.Images = append(p.Images, im.URL)
	}
	if existing, err := s.st.ModelImportBySource(ctx, userID, ref.Provider, ref.ExternalID); err == nil {
		p.ExistingModelID = existing.ModelID
		if m, err := s.st.ModelByID(ctx, existing.ModelID, userID); err == nil {
			p.ExistingModelSlug = m.Slug
		}
	}
	return p, nil
}

func (s *Service) Start(ctx context.Context, userID, rawURL string) (store.Model, store.ImportJob, error) {
	if !s.ImportEnabled() {
		return store.Model{}, store.ImportJob{}, newError("import_disabled", "Import is disabled on this instance.", 403)
	}
	provider, ref, rm, categoryID, _, err := s.resolve(ctx, userID, rawURL)
	if err != nil {
		return store.Model{}, store.ImportJob{}, err
	}
	if existing, err := s.st.ModelImportBySource(ctx, userID, ref.Provider, ref.ExternalID); err == nil {
		if m, err := s.st.ModelByID(ctx, existing.ModelID, userID); err == nil {
			return store.Model{}, store.ImportJob{}, newError("already_imported", "You already imported this model: "+m.Title, 409)
		}
	}
	if active, err := s.st.CountActiveImports(ctx, userID); err == nil && active > 0 {
		return store.Model{}, store.ImportJob{}, newError("import_in_progress", "Finish or cancel your current import first.", 409)
	}
	now := time.Now().Unix()
	m := store.Model{
		ID: store.NewID(), OwnerID: userID,
		Title:       truncateRunes(strings.TrimSpace(rm.Title), maxTitle),
		Description: truncateRunes(rm.Description, maxDescription),
		CategoryID:  categoryID, License: rm.License.Name, SourceURL: rm.SourceURL,
		Visibility: "private", Status: "draft",
	}
	if len([]rune(m.Title)) < 3 {
		m.Title = "Imported " + provider.ID() + " model"
	}
	if err := s.st.CreateModel(ctx, &m, cleanTags(rm.Tags)); err != nil {
		return store.Model{}, store.ImportJob{}, err
	}
	rawMetadata := rm.RawMetadata
	if len(rawMetadata) == 0 {
		rawMetadata = []byte("{}")
	}
	imp := store.ModelImport{
		ModelID: m.ID, Provider: rm.Provider, ExternalID: rm.ExternalID, SourceURL: rm.SourceURL,
		SourceTitle: rm.Title, AuthorName: rm.AuthorName, AuthorHandle: rm.AuthorHandle, AuthorURL: rm.AuthorURL,
		LicenseRaw: rm.License.Raw, LicenseID: rm.License.ID, LicenseURL: rm.License.URL,
		PublishAllowed: rm.License.PublishAllowed, RawMetadataJSON: string(rawMetadata),
		ImportedBy: userID, ImportedAt: now,
	}
	if err := s.st.CreateModelImport(ctx, imp); err != nil {
		paths, _ := s.st.DeleteModel(ctx, m.ID)
		for _, p := range paths {
			s.fs.Remove(p)
		}
		return store.Model{}, store.ImportJob{}, err
	}
	job := store.ImportJob{
		ID: store.NewID(), OwnerID: userID, ModelID: m.ID, Provider: rm.Provider,
		SourceURL: rm.SourceURL, ExternalID: rm.ExternalID, Status: "queued", Stage: "queued",
		TotalFiles: len(rm.Files) + len(rm.Images), CreatedAt: now,
	}
	if err := s.st.CreateImportJob(ctx, job); err != nil {
		paths, _ := s.st.DeleteModel(ctx, m.ID)
		for _, p := range paths {
			s.fs.Remove(p)
		}
		return store.Model{}, store.ImportJob{}, err
	}
	s.enqueue(job.ID)
	created, err := s.st.ModelByID(ctx, m.ID, userID)
	if err != nil {
		created = m
	}
	return created, job, nil
}

func (s *Service) Status(ctx context.Context, userID, jobID string) (State, error) {
	job, err := s.st.ImportJobByID(ctx, jobID)
	if err != nil {
		return State{}, ErrNotFound
	}
	if job.OwnerID != userID {
		return State{}, newError("forbidden", "You cannot view this import.", 403)
	}
	return s.stateFor(ctx, job)
}

func (s *Service) StatusForModel(ctx context.Context, userID, modelID string) (State, error) {
	m, err := s.st.ModelByID(ctx, modelID, userID)
	if err != nil {
		return State{}, ErrNotFound
	}
	if m.OwnerID != userID {
		return State{}, newError("forbidden", "You cannot view this import.", 403)
	}
	imp, impErr := s.st.ModelImportByModelID(ctx, modelID)
	if impErr != nil {
		return State{Model: &m}, nil
	}
	job, jobErr := s.st.LatestImportForModel(ctx, modelID)
	if jobErr != nil {
		return State{Model: &m, Import: &imp}, nil
	}
	return State{Job: &job, Import: &imp, Model: &m}, nil
}

func (s *Service) stateFor(ctx context.Context, job store.ImportJob) (State, error) {
	st := State{Job: &job}
	if imp, err := s.st.ModelImportByModelID(ctx, job.ModelID); err == nil {
		st.Import = &imp
	}
	if m, err := s.st.ModelByID(ctx, job.ModelID, job.OwnerID); err == nil {
		st.Model = &m
	}
	return st, nil
}

func (s *Service) Retry(ctx context.Context, userID, jobID string) (store.ImportJob, error) {
	job, err := s.st.ImportJobByID(ctx, jobID)
	if err != nil || job.OwnerID != userID {
		return store.ImportJob{}, ErrNotFound
	}
	if job.Status != "failed" && job.Status != "canceled" {
		return store.ImportJob{}, newError("invalid_state", "This import cannot be retried right now.", 409)
	}
	paths, err := s.st.ClearModelMedia(ctx, job.ModelID)
	if err != nil {
		return store.ImportJob{}, err
	}
	for _, p := range paths {
		s.fs.Remove(p)
	}
	if err := s.st.UpdateImportJob(ctx, job.ID, map[string]any{
		"status": "queued", "stage": "queued", "completed_files": 0, "bytes_done": 0,
		"error_code": "", "error_message": "", "started_at": nil, "finished_at": nil,
	}); err != nil {
		return store.ImportJob{}, err
	}
	s.enqueue(job.ID)
	return s.st.ImportJobByID(ctx, job.ID)
}

func (s *Service) Cancel(ctx context.Context, userID, jobID string) (store.ImportJob, error) {
	job, err := s.st.ImportJobByID(ctx, jobID)
	if err != nil || job.OwnerID != userID {
		return store.ImportJob{}, ErrNotFound
	}
	if job.Status != "queued" && job.Status != "running" {
		return job, nil
	}
	s.mu.Lock()
	cancel := s.cancels[job.ID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	now := time.Now().Unix()
	_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{
		"status": "canceled", "stage": "", "finished_at": now,
	})
	return s.st.ImportJobByID(ctx, job.ID)
}

func (s *Service) process(jobID string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[jobID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.cancels, jobID)
		s.mu.Unlock()
	}()
	job, err := s.st.ImportJobByID(ctx, jobID)
	if err != nil || job.Status != "queued" {
		return
	}
	claimed, err := s.st.ClaimImportJob(ctx, jobID, time.Now().Unix())
	if err != nil || !claimed {
		return
	}
	job.Status = "running"
	job.Stage = "resolving"
	s.runJob(ctx, job)
}

func (s *Service) runJob(ctx context.Context, job store.ImportJob) {
	fail := func(code, message string) {
		if s.jobCanceled(ctx, job.ID) {
			return
		}
		now := time.Now().Unix()
		_ = s.st.UpdateImportJob(context.Background(), job.ID, map[string]any{
			"status": "failed", "stage": "", "error_code": code, "error_message": message, "finished_at": now,
		})
	}
	provider, ok := s.providers[job.Provider]
	if !ok {
		fail("unsupported_provider", "This provider is no longer supported.")
		return
	}
	model, err := s.st.ModelByID(ctx, job.ModelID, job.OwnerID)
	if err != nil {
		fail("missing_model", "The draft model is missing.")
		return
	}
	creds, err := s.credentialsFor(ctx, job.OwnerID, provider.ID())
	if err != nil {
		fail(errorCode(err), errorMessage(err))
		return
	}
	ref := Ref{Provider: job.Provider, ExternalID: job.ExternalID, CanonicalURL: job.SourceURL}
	fetchCtx, fetchCancel := context.WithTimeout(ctx, 60*time.Second)
	rm, err := provider.Fetch(fetchCtx, ref, creds)
	fetchCancel()
	if err != nil {
		if errors.Is(err, ErrTokenInvalid) || errors.Is(err, ErrUnauthorized) {
			s.markCredentialInvalid(context.Background(), job.OwnerID)
		}
		fail(errorCode(err), errorMessage(err))
		return
	}
	if !rm.License.ImportAllowed {
		fail("license_blocked", "The model's license no longer allows importing it.")
		return
	}
	files := s.filterFiles(rm.Files)
	var modelFiles, attachmentFiles []RemoteFile
	for _, f := range files {
		if f.Kind == "attachment" {
			attachmentFiles = append(attachmentFiles, f)
		} else {
			modelFiles = append(modelFiles, f)
		}
	}
	if len(modelFiles) == 0 {
		fail("no_files", "No supported 3D files were found.")
		return
	}
	total := len(modelFiles) + len(attachmentFiles) + len(rm.Images)
	_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"stage": "downloading", "total_files": total})
	if free, err := freeDiskBytes(s.cfg.DataDir); err == nil && free > 0 && free < 512<<20 {
		fail("storage_full", "The data directory is almost full. Free some space and retry.")
		return
	}
	staging := filepath.Join(s.cfg.DataDir, "tmp", "import-"+job.ID)
	if err := os.MkdirAll(staging, 0o750); err != nil {
		fail("storage_error", "Could not prepare import storage.")
		return
	}
	defer os.RemoveAll(staging)

	completed := 0
	var bytesDone int64
	sortOrder := 0
	imageOrder := 0
	firstFile := true
	maxFile := s.maxFileBytes()
	maxTotal := s.maxTotalBytes()
	headers := map[string]string{"Referer": rm.SourceURL}
	for _, f := range modelFiles {
		if s.jobCanceled(ctx, job.ID) {
			return
		}
		if f.Kind == "archive" {
			paths, size, err := s.downloadArchive(ctx, staging, f, fileHeaders(headers, f, creds), maxFile)
			if err != nil {
				fail(errorCode(err), errorMessage(err))
				return
			}
			bytesDone += size
			if _, err := s.storeArchive(ctx, job, model, paths, staging, &sortOrder, &firstFile, &completed, &bytesDone, &imageOrder); err != nil {
				fail(errorCode(err), errorMessage(err))
				return
			}
			if bytesDone > maxTotal {
				fail("import_too_large", "The imported files exceed the configured import size limit.")
				return
			}
			continue
		}
		size, err := s.storeRemoteModelFile(ctx, job, model, f, staging, fileHeaders(headers, f, creds), maxFile, sortOrder, firstFile)
		if err != nil {
			if errors.Is(err, errDuplicateFile) {
				completed++
				_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"completed_files": completed})
				continue
			}
			fail(errorCode(err), errorMessage(err))
			return
		}
		sortOrder++
		firstFile = false
		completed++
		bytesDone += size
		if bytesDone > maxTotal {
			fail("import_too_large", "The imported files exceed the configured import size limit.")
			return
		}
		_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"completed_files": completed, "bytes_done": bytesDone})
	}
	for _, f := range attachmentFiles {
		if s.jobCanceled(ctx, job.ID) {
			return
		}
		size, err := s.storeRemoteAttachment(ctx, job, model, f, staging, fileHeaders(headers, f, creds), maxFile)
		if err != nil {
			s.log.Warn("import attachment skipped", "job", job.ID, "error", err)
			continue
		}
		completed++
		bytesDone += size
		_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"completed_files": completed, "bytes_done": bytesDone})
	}
	if len(rm.Images) > 0 {
		_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"stage": "images"})
	}
	for _, im := range rm.Images {
		if s.jobCanceled(ctx, job.ID) {
			return
		}
		size, err := s.storeRemoteImage(ctx, job, model, im, staging, headers, maxFile, imageOrder)
		if err != nil {
			s.log.Warn("import image skipped", "job", job.ID, "error", err)
			continue
		}
		imageOrder++
		completed++
		bytesDone += size
		if bytesDone > maxTotal {
			fail("import_too_large", "The imported files exceed the configured import size limit.")
			return
		}
		_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"completed_files": completed, "bytes_done": bytesDone})
	}
	_ = s.st.UpdateImportJob(ctx, job.ID, map[string]any{"stage": "finalizing"})
	_, _ = s.st.DB.ExecContext(ctx, `UPDATE models SET updated_at = ? WHERE id = ?`, time.Now().Unix(), model.ID)
	if s.jobCanceled(ctx, job.ID) {
		return
	}
	now := time.Now().Unix()
	_ = s.st.UpdateImportJob(context.Background(), job.ID, map[string]any{
		"status": "succeeded", "stage": "done", "completed_files": completed,
		"bytes_done": bytesDone, "finished_at": now,
	})
}

func (s *Service) storeRemoteModelFile(ctx context.Context, job store.ImportJob, model store.Model, f RemoteFile, staging string, headers map[string]string, maxFile int64, sortOrder int, isPreview bool) (int64, error) {
	dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	path, size, sum, contentType, err := s.client.DownloadToTemp(dlCtx, staging, f.URL, headers, maxFile)
	if err != nil {
		return 0, err
	}
	defer os.Remove(path)
	name := EnsureExtension(f.Name, contentType)
	format, ok := FormatForName(name)
	if !ok || !s.allowedFormats()[format] || format == "gcode" {
		return 0, nil
	}
	if err := ValidateModelFile(path, format); err != nil {
		return 0, newError("invalid_file", "The provider returned an invalid "+strings.ToUpper(format)+" file.", 400)
	}
	if exists, err := s.st.ModelFileSHAExists(ctx, model.ID, sum); err == nil && exists {
		return 0, errDuplicateFile
	}
	fileID := store.NewID()
	ext := strings.ToLower(filepath.Ext(name))
	rel := s.fs.Rel("media", "models", model.ID, "files", fileID+ext)
	if err := s.fs.EnsureDir(s.fs.Rel("media", "models", model.ID, "files")); err != nil {
		return 0, newError("storage_error", "Could not prepare storage.", 500)
	}
	abs, err := s.fs.Abs(rel)
	if err != nil {
		return 0, newError("storage_error", "Invalid storage path.", 500)
	}
	if err := os.Rename(path, abs); err != nil {
		return 0, newError("storage_error", "Could not store the downloaded file.", 500)
	}
	if err := s.st.AddFile(ctx, store.ModelFile{
		ID: fileID, ModelID: model.ID, Filename: name, Format: format, SizeBytes: size,
		SHA256: sum, IsPreview: isPreview, SortOrder: sortOrder, StorageRel: rel,
	}); err != nil {
		return 0, err
	}
	return size, nil
}

func (s *Service) storeRemoteImage(ctx context.Context, job store.ImportJob, model store.Model, im RemoteImage, staging string, headers map[string]string, maxFile int64, sortOrder int) (int64, error) {
	dlCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	path, size, _, contentType, err := s.client.DownloadToTemp(dlCtx, staging, im.URL, headers, min64(maxFile, 30<<20))
	if err != nil {
		return 0, err
	}
	defer os.Remove(path)
	name := EnsureExtension(im.Name, contentType)
	if !imageExt[strings.ToLower(filepath.Ext(name))] {
		return 0, errors.New("unsupported image type")
	}
	imageID := store.NewID()
	destRel := s.fs.Rel("media", "models", model.ID, "images", imageID)
	destAbs, err := s.fs.Abs(destRel)
	if err != nil {
		return 0, err
	}
	res, err := imgproc.Process(path, destAbs, imageID)
	if err != nil {
		return 0, err
	}
	rel := func(p string) string {
		r, _ := filepath.Rel(s.cfg.DataDir, p)
		return filepath.ToSlash(r)
	}
	if err := s.st.AddImage(ctx, store.ModelImage{
		ID: imageID, ModelID: model.ID, OriginalPath: rel(res.OriginalPath), LargePath: rel(res.LargePath),
		ThumbPath: rel(res.ThumbPath), Width: res.Width, Height: res.Height, Kind: "upload", SortOrder: sortOrder,
	}); err != nil {
		return 0, err
	}
	return size, nil
}

func (s *Service) storeRemoteAttachment(ctx context.Context, job store.ImportJob, model store.Model, f RemoteFile, staging string, headers map[string]string, maxFile int64) (int64, error) {
	dlCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	path, size, sum, contentType, err := s.client.DownloadToTemp(dlCtx, staging, f.URL, headers, min64(maxFile, 50<<20))
	if err != nil {
		return 0, err
	}
	defer os.Remove(path)
	name := EnsureExtension(f.Name, contentType)
	ext := strings.ToLower(filepath.Ext(name))
	if !attachmentExt[ext] {
		return 0, errors.New("unsupported attachment type")
	}
	attachmentID := store.NewID()
	rel := s.fs.Rel("media", "models", model.ID, "attachments", attachmentID+ext)
	if err := s.fs.EnsureDir(s.fs.Rel("media", "models", model.ID, "attachments")); err != nil {
		return 0, err
	}
	abs, err := s.fs.Abs(rel)
	if err != nil {
		return 0, err
	}
	if err := os.Rename(path, abs); err != nil {
		return 0, err
	}
	if err := s.st.AddAttachment(ctx, store.ModelAttachment{
		ID: attachmentID, ModelID: model.ID, Filename: name, MimeType: attachmentMime(ext),
		SizeBytes: size, SHA256: sum, SortOrder: 0, StorageRel: rel,
	}); err != nil {
		return 0, err
	}
	return size, nil
}

func (s *Service) downloadArchive(ctx context.Context, staging string, f RemoteFile, headers map[string]string, maxFile int64) ([]string, int64, error) {
	dlCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	path, size, _, _, err := s.client.DownloadToTemp(dlCtx, staging, f.URL, headers, maxFile)
	if err != nil {
		return nil, 0, err
	}
	defer os.Remove(path)
	dir := filepath.Join(staging, "archive")
	files, err := ExtractArchive(path, dir, maxFile, s.maxFiles())
	if err != nil {
		return nil, 0, newError("invalid_archive", "The provider archive could not be read.", 400)
	}
	return files, size, nil
}

func (s *Service) storeArchive(ctx context.Context, job store.ImportJob, model store.Model, paths []string, staging string, sortOrder *int, firstFile *bool, completed *int, bytesDone *int64, imageOrder *int) (int, error) {
	count := 0
	for _, path := range paths {
		name := filepath.Base(path)
		if i := strings.IndexByte(name, '-'); i >= 0 && i < 6 {
			name = name[i+1:]
		}
		switch FileKind(name) {
		case "model":
			format, ok := FormatForName(name)
			if !ok || !s.allowedFormats()[format] || format == "gcode" {
				continue
			}
			if err := ValidateModelFile(path, format); err != nil {
				continue
			}
			if info, err := os.Stat(path); err == nil {
				*bytesDone += info.Size()
			}
			if err := s.storeLocalModelFile(ctx, model, path, name, format, *sortOrder, *firstFile); err != nil {
				if errors.Is(err, errDuplicateFile) {
					continue
				}
				return count, err
			}
			*sortOrder = *sortOrder + 1
			*firstFile = false
			*completed = *completed + 1
			count++
		case "image":
			if info, err := os.Stat(path); err == nil {
				*bytesDone += info.Size()
			}
			if err := s.storeLocalImage(ctx, model, path, name, *imageOrder); err == nil {
				*imageOrder = *imageOrder + 1
				*completed = *completed + 1
				count++
			}
		case "attachment":
			if info, err := os.Stat(path); err == nil {
				*bytesDone += info.Size()
			}
			if err := s.storeLocalAttachment(ctx, model, path, name, *sortOrder); err == nil {
				*completed = *completed + 1
				count++
			}
		}
	}
	return count, nil
}

func (s *Service) storeLocalModelFile(ctx context.Context, model store.Model, path, name, format string, sortOrder int, isPreview bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return err
	}
	if exists, err := s.st.ModelFileSHAExists(ctx, model.ID, sum); err == nil && exists {
		return errDuplicateFile
	}
	fileID := store.NewID()
	ext := strings.ToLower(filepath.Ext(name))
	rel := s.fs.Rel("media", "models", model.ID, "files", fileID+ext)
	if err := s.fs.EnsureDir(s.fs.Rel("media", "models", model.ID, "files")); err != nil {
		return err
	}
	abs, err := s.fs.Abs(rel)
	if err != nil {
		return err
	}
	if err := os.Rename(path, abs); err != nil {
		return err
	}
	return s.st.AddFile(ctx, store.ModelFile{
		ID: fileID, ModelID: model.ID, Filename: name, Format: format, SizeBytes: info.Size(),
		SHA256: sum, IsPreview: isPreview, SortOrder: sortOrder, StorageRel: rel,
	})
}

func (s *Service) storeLocalImage(ctx context.Context, model store.Model, path, name string, sortOrder int) error {
	if !imageExt[strings.ToLower(filepath.Ext(name))] {
		return errors.New("unsupported image type")
	}
	imageID := store.NewID()
	destRel := s.fs.Rel("media", "models", model.ID, "images", imageID)
	destAbs, err := s.fs.Abs(destRel)
	if err != nil {
		return err
	}
	res, err := imgproc.Process(path, destAbs, imageID)
	if err != nil {
		return err
	}
	rel := func(p string) string {
		r, _ := filepath.Rel(s.cfg.DataDir, p)
		return filepath.ToSlash(r)
	}
	return s.st.AddImage(ctx, store.ModelImage{
		ID: imageID, ModelID: model.ID, OriginalPath: rel(res.OriginalPath), LargePath: rel(res.LargePath),
		ThumbPath: rel(res.ThumbPath), Width: res.Width, Height: res.Height, Kind: "upload", SortOrder: sortOrder,
	})
}

func (s *Service) storeLocalAttachment(ctx context.Context, model store.Model, path, name string, sortOrder int) error {
	ext := strings.ToLower(filepath.Ext(name))
	if !attachmentExt[ext] {
		return errors.New("unsupported attachment")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return err
	}
	attachmentID := store.NewID()
	rel := s.fs.Rel("media", "models", model.ID, "attachments", attachmentID+ext)
	if err := s.fs.EnsureDir(s.fs.Rel("media", "models", model.ID, "attachments")); err != nil {
		return err
	}
	abs, err := s.fs.Abs(rel)
	if err != nil {
		return err
	}
	if err := os.Rename(path, abs); err != nil {
		return err
	}
	return s.st.AddAttachment(ctx, store.ModelAttachment{
		ID: attachmentID, ModelID: model.ID, Filename: name, MimeType: attachmentMime(ext),
		SizeBytes: info.Size(), SHA256: sum, SortOrder: sortOrder, StorageRel: rel,
	})
}

func (s *Service) jobCanceled(ctx context.Context, jobID string) bool {
	if ctx.Err() != nil {
		s.markCanceled(jobID)
		return true
	}
	job, err := s.st.ImportJobByID(context.Background(), jobID)
	if err == nil && job.Status == "canceled" {
		return true
	}
	return false
}

func (s *Service) markCanceled(jobID string) {
	job, err := s.st.ImportJobByID(context.Background(), jobID)
	if err != nil || job.Status == "canceled" {
		return
	}
	_ = s.st.UpdateImportJob(context.Background(), jobID, map[string]any{
		"status": "canceled", "stage": "", "finished_at": time.Now().Unix(),
	})
}

func (s *Service) credentialsFor(ctx context.Context, userID, provider string) (Credentials, error) {
	if provider != ProviderThingiverse {
		return Credentials{}, nil
	}
	if s.credErr != nil {
		return Credentials{}, newError("credentials_unavailable", "Provider credentials are unavailable.", 500)
	}
	cred, err := s.st.ProviderCredential(ctx, userID, ProviderThingiverse)
	if err != nil {
		return Credentials{}, ErrTokenRequired
	}
	if cred.InvalidAt != nil {
		return Credentials{}, ErrTokenInvalid
	}
	plain, err := s.creds.Decrypt(cred.Ciphertext, cred.Nonce)
	if err != nil {
		return Credentials{}, newError("credentials_unavailable", "Could not read the saved Thingiverse token.", 500)
	}
	token := strings.TrimSpace(string(plain))
	if token == "" {
		return Credentials{}, ErrTokenRequired
	}
	return Credentials{ThingiverseToken: token}, nil
}

// ThingiverseCredentialStatus returns a non-secret view of the saved token.
func (s *Service) ThingiverseCredentialStatus(ctx context.Context, userID string) (CredentialStatus, error) {
	if s.credErr != nil {
		return CredentialStatus{}, newError("credentials_unavailable", "Provider credentials are unavailable.", 500)
	}
	cred, err := s.st.ProviderCredential(ctx, userID, ProviderThingiverse)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return CredentialStatus{Configured: false}, nil
		}
		return CredentialStatus{}, err
	}
	plain, err := s.creds.Decrypt(cred.Ciphertext, cred.Nonce)
	if err != nil {
		return CredentialStatus{}, newError("credentials_unavailable", "Could not read the saved Thingiverse token.", 500)
	}
	return CredentialStatus{
		Configured: true, Last4: last4(string(plain)),
		LastVerifiedAt: cred.LastVerifiedAt, InvalidAt: cred.InvalidAt,
	}, nil
}

// SaveThingiverseToken validates the token when possible, then stores it encrypted.
func (s *Service) SaveThingiverseToken(ctx context.Context, userID, token string) (CredentialStatus, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		if err := s.DeleteThingiverseToken(ctx, userID); err != nil {
			return CredentialStatus{}, err
		}
		return CredentialStatus{Configured: false}, nil
	}
	if s.credErr != nil {
		return CredentialStatus{}, newError("credentials_unavailable", "Provider credentials are unavailable.", 500)
	}
	verified := false
	var warning string
	provider, ok := s.providers[ProviderThingiverse].(*ThingiverseProvider)
	if ok {
		checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, err := provider.ValidateToken(checkCtx, token)
		cancel()
		switch {
		case err == nil:
			verified = true
		case errors.Is(err, ErrTokenInvalid):
			return CredentialStatus{}, ErrTokenInvalid
		default:
			warning = "The token was saved, but it could not be verified right now. It will be used on the next import."
		}
	}
	ciphertext, nonce, err := s.creds.Encrypt([]byte(token))
	if err != nil {
		return CredentialStatus{}, newError("credentials_unavailable", "Could not encrypt the Thingiverse token.", 500)
	}
	now := time.Now().Unix()
	var verifiedAt *int64
	if verified {
		verifiedAt = &now
	}
	cred := store.ProviderCredential{
		UserID: userID, Provider: ProviderThingiverse, Ciphertext: ciphertext, Nonce: nonce,
		KeyVersion: s.creds.Version(), LastVerifiedAt: verifiedAt,
	}
	if err := s.st.SetProviderCredential(ctx, cred); err != nil {
		return CredentialStatus{}, err
	}
	return CredentialStatus{Configured: true, Last4: last4(token), LastVerifiedAt: verifiedAt, Verified: verified, Warning: warning}, nil
}

// DeleteThingiverseToken removes the saved token.
func (s *Service) DeleteThingiverseToken(ctx context.Context, userID string) error {
	return s.st.DeleteProviderCredential(ctx, userID, ProviderThingiverse)
}

func (s *Service) markCredentialInvalid(ctx context.Context, userID string) {
	if s.credErr != nil {
		return
	}
	cred, err := s.st.ProviderCredential(ctx, userID, ProviderThingiverse)
	if err != nil {
		return
	}
	now := time.Now().Unix()
	cred.InvalidAt = &now
	_ = s.st.SetProviderCredential(ctx, cred)
}

func last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

func fileHeaders(base map[string]string, f RemoteFile, creds Credentials) map[string]string {
	if !f.Auth || creds.ThingiverseToken == "" {
		return base
	}
	out := make(map[string]string, len(base)+1)
	for k, v := range base {
		out[k] = v
	}
	out["Authorization"] = "Bearer " + creds.ThingiverseToken
	return out
}

func (s *Service) filterFiles(files []RemoteFile) []RemoteFile {
	allowed := s.allowedFormats()
	out := make([]RemoteFile, 0, len(files))
	for _, f := range files {
		if f.Kind == "attachment" {
			out = append(out, f)
			if len(out) >= s.maxFiles() {
				break
			}
			continue
		}
		if f.Kind == "archive" {
			out = append(out, f)
			if len(out) >= s.maxFiles() {
				break
			}
			continue
		}
		format, ok := FormatForName(f.Name)
		if !ok || !allowed[format] || format == "gcode" {
			continue
		}
		f.Format = format
		if f.Kind == "" {
			f.Kind = "model"
		}
		out = append(out, f)
		if len(out) >= s.maxFiles() {
			break
		}
	}
	return out
}

func (s *Service) allowedFormats() map[string]bool {
	raw := s.st.Setting("allowed_formats", "stl,3mf,obj,ply,glb,gltf,gcode,step")
	out := map[string]bool{}
	for _, f := range strings.Split(raw, ",") {
		if f = strings.TrimSpace(strings.ToLower(f)); f != "" {
			out[f] = true
		}
	}
	return out
}

func (s *Service) maxFileBytes() int64 {
	mb, _ := strconv.ParseInt(s.st.Setting("max_upload_mb", "1024"), 10, 64)
	if mb < 1 {
		mb = 1024
	}
	return mb * 1024 * 1024
}

func (s *Service) maxTotalBytes() int64 {
	mb, _ := strconv.ParseInt(s.st.Setting("import_max_total_mb", strconv.Itoa(defaultMaxTotalMB)), 10, 64)
	if mb < 1 {
		mb = defaultMaxTotalMB
	}
	if mb > 102400 {
		mb = 102400
	}
	return mb * 1024 * 1024
}

func (s *Service) maxFiles() int {
	n, _ := strconv.Atoi(s.st.Setting("import_max_files", strconv.Itoa(defaultMaxFiles)))
	if n < 1 {
		n = defaultMaxFiles
	}
	if n > 200 {
		n = 200
	}
	return n
}

func cleanTags(tags []string) []string {
	out := make([]string, 0, 15)
	seen := map[string]bool{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || len([]rune(tag)) > 40 {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
		if len(out) == 15 {
			break
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return strings.TrimSpace(string(r[:max]))
	}
	return s
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func attachmentMime(ext string) string {
	switch ext {
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".md":
		return "text/markdown; charset=utf-8"
	case ".zip":
		return "application/zip"
	}
	return "application/octet-stream"
}

func normalizeProviderError(err error) error {
	var ie *Error
	if errors.As(err, &ie) {
		return ie
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return newError("provider_timeout", "The provider took too long to respond.", 504)
	}
	return newError("provider_error", "Could not read the model from the provider.", 502)
}

func errorCode(err error) string {
	var ie *Error
	if errors.As(err, &ie) {
		return ie.Code
	}
	return "import_failed"
}

func errorMessage(err error) string {
	var ie *Error
	if errors.As(err, &ie) {
		return ie.Message
	}
	return "The import failed. Try again."
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
