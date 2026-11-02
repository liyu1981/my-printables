package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"myprintables/internal/config"
	"myprintables/internal/store"
)

func TestImportPreviewValidation(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), SiteName: "Test", AppURL: "http://localhost", Port: 8200, AutoMigrate: true}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(New(&cfg, st, log).Handler())
	defer server.Close()

	anon := newTestClient(t, server.URL)
	if status, _ := anon.request(http.MethodPost, "/api/import/preview", map[string]any{"url": "https://example.com/model/1"}); status != http.StatusUnauthorized {
		t.Fatalf("anonymous preview status = %d, want 401", status)
	}

	admin := newTestClient(t, server.URL)
	status, body := admin.request(http.MethodPost, "/api/setup", map[string]any{
		"email": "admin@example.com", "username": "admin", "displayName": "Admin", "password": "correct-horse-battery",
	})
	if status != http.StatusCreated {
		t.Fatalf("setup status %d: %v", status, body)
	}
	admin.csrf = body["csrf"].(string)

	status, body = admin.request(http.MethodPost, "/api/import/preview", map[string]any{"url": "https://example.com/model/1"})
	if status != http.StatusBadRequest {
		t.Fatalf("unsupported URL status = %d: %v", status, body)
	}
	errBody, _ := body["error"].(map[string]any)
	if errBody["code"] != "unsupported_url" {
		t.Fatalf("unexpected error: %v", body)
	}

	status, body = admin.request(http.MethodPost, "/api/import/preview", map[string]any{"url": "https://www.thingiverse.com/thing:42"})
	if status != http.StatusBadRequest {
		t.Fatalf("thingiverse without token status = %d: %v", status, body)
	}
	errBody, _ = body["error"].(map[string]any)
	if errBody["code"] != "thingiverse_token_required" {
		t.Fatalf("unexpected thingiverse error: %v", body)
	}

	status, body = admin.request(http.MethodGet, "/api/provider-credentials/thingiverse", nil)
	if status != http.StatusOK || body["configured"] != false {
		t.Fatalf("credential status = %d: %v", status, body)
	}
}

func TestImportedLicenseBlocksPublish(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), SiteName: "Test", AppURL: "http://localhost", Port: 8200, AutoMigrate: true}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(New(&cfg, st, log).Handler())
	defer server.Close()

	admin := newTestClient(t, server.URL)
	status, body := admin.request(http.MethodPost, "/api/setup", map[string]any{
		"email": "admin@example.com", "username": "admin", "displayName": "Admin", "password": "correct-horse-battery",
	})
	if status != http.StatusCreated {
		t.Fatalf("setup status %d: %v", status, body)
	}
	admin.csrf = body["csrf"].(string)

	status, body = admin.request(http.MethodPost, "/api/models", map[string]any{
		"title": "Imported Test", "description": "test", "visibility": "private", "status": "draft",
	})
	if status != http.StatusCreated {
		t.Fatalf("create model status %d: %v", status, body)
	}
	modelID := body["model"].(map[string]any)["id"].(string)
	now := time.Now().Unix()
	_, err = st.DB.Exec(`INSERT INTO model_imports(model_id,provider,external_id,source_url,source_title,
		author_name,author_handle,author_url,license_raw,license_id,license_url,publish_allowed,raw_metadata_json,
		imported_by,imported_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		modelID, "printables", "1", "https://www.printables.com/model/1", "Imported Test",
		"Maker", "maker", "https://www.printables.com/@maker", "Personal Use Only", "personal-use", "", 0, "{}", nil, now)
	if err != nil {
		t.Fatal(err)
	}

	status, body = admin.request(http.MethodPatch, "/api/models/"+modelID, map[string]any{"status": "published"})
	if status != http.StatusForbidden {
		t.Fatalf("publish status = %d: %v", status, body)
	}
	errBody, _ := body["error"].(map[string]any)
	if errBody["code"] != "license_restricted" {
		t.Fatalf("unexpected error: %v", body)
	}
}
