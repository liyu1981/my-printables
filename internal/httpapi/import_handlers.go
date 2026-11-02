package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"myprintables/internal/imports"
	"myprintables/internal/store"
)

func (s *Server) mountImports(api chi.Router) {
	api.Group(func(p chi.Router) {
		p.Use(s.requireAuth)
		p.Use(s.csrf)
		p.Post("/import/preview", s.handleImportPreview)
		p.Post("/imports", s.handleStartImport)
		p.Get("/imports", s.handleListImports)
		p.Get("/imports/{id}", s.handleGetImport)
		p.Post("/imports/{id}/retry", s.handleRetryImport)
		p.Delete("/imports/{id}", s.handleCancelImport)
		p.Get("/models/{id}/import", s.handleGetModelImport)
		p.Get("/provider-credentials/thingiverse", s.handleGetThingiverseCredential)
		p.Put("/provider-credentials/thingiverse", s.handleSaveThingiverseCredential)
		p.Delete("/provider-credentials/thingiverse", s.handleDeleteThingiverseCredential)
	})
}

func (s *Server) handleImportPreview(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if !s.limiter.Allow("import:preview:"+u.ID, 30, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many import previews. Wait a moment.")
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.URL) == "" {
		writeErr(w, http.StatusBadRequest, "validation", "Paste a model URL.")
		return
	}
	preview, err := s.imp.Preview(r.Context(), u.ID, in.URL)
	if err != nil {
		writeImportErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleStartImport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if !s.limiter.Allow("import:start:"+u.ID, 10, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many imports. Try again later.")
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.URL) == "" {
		writeErr(w, http.StatusBadRequest, "validation", "Paste a model URL.")
		return
	}
	model, job, err := s.imp.Start(r.Context(), u.ID, in.URL)
	if err != nil {
		writeImportErr(w, err)
		return
	}
	s.audit(r, u.ID, "import.started", "model", model.ID, jsonMap(map[string]any{
		"provider": job.Provider, "jobId": job.ID, "sourceUrl": job.SourceURL,
	}))
	writeJSON(w, http.StatusCreated, map[string]any{"model": model, "job": job})
}

func (s *Server) handleListImports(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.st.ImportJobsByOwner(r.Context(), u.ID, 50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load imports.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetImport(w http.ResponseWriter, r *http.Request) {
	state, err := s.imp.Status(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeImportErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleGetModelImport(w http.ResponseWriter, r *http.Request) {
	state, err := s.imp.StatusForModel(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeImportErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleRetryImport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	job, err := s.imp.Retry(r.Context(), u.ID, chi.URLParam(r, "id"))
	if err != nil {
		writeImportErr(w, err)
		return
	}
	s.audit(r, u.ID, "import.retried", "model", job.ModelID, jsonMap(map[string]any{"jobId": job.ID}))
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleCancelImport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	job, err := s.imp.Cancel(r.Context(), u.ID, chi.URLParam(r, "id"))
	if err != nil {
		writeImportErr(w, err)
		return
	}
	s.audit(r, u.ID, "import.canceled", "model", job.ModelID, jsonMap(map[string]any{"jobId": job.ID}))
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleGetThingiverseCredential(w http.ResponseWriter, r *http.Request) {
	status, err := s.imp.ThingiverseCredentialStatus(r.Context(), currentUser(r).ID)
	if err != nil {
		writeImportErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleSaveThingiverseCredential(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "Invalid request.")
		return
	}
	status, err := s.imp.SaveThingiverseToken(r.Context(), currentUser(r).ID, in.Token)
	if err != nil {
		writeImportErr(w, err)
		return
	}
	s.audit(r, currentUser(r).ID, "provider_credential.saved", "provider", "thingiverse", `{}`)
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleDeleteThingiverseCredential(w http.ResponseWriter, r *http.Request) {
	if err := s.imp.DeleteThingiverseToken(r.Context(), currentUser(r).ID); err != nil {
		writeImportErr(w, err)
		return
	}
	s.audit(r, currentUser(r).ID, "provider_credential.deleted", "provider", "thingiverse", `{}`)
	writeJSON(w, http.StatusOK, map[string]any{"configured": false})
}

func writeImportErr(w http.ResponseWriter, err error) {
	var ie *imports.Error
	if errors.As(err, &ie) {
		status := ie.Status
		if status == 0 {
			status = http.StatusInternalServerError
		}
		writeErr(w, status, ie.Code, ie.Message)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found", "Import not found.")
		return
	}
	writeErr(w, http.StatusInternalServerError, "import_failed", "The import failed.")
}
