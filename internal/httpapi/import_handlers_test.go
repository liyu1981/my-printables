package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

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
