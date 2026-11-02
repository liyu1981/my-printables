package imports

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"myprintables/internal/config"
	"myprintables/internal/storage"
	"myprintables/internal/store"
)

type fakeProvider struct {
	remote *RemoteModel
	fail   error
}

func (f *fakeProvider) ID() string { return "fake" }
func (f *fakeProvider) Match(u *url.URL) (Ref, bool) {
	if u.Hostname() != "fake.example" {
		return Ref{}, false
	}
	return Ref{Provider: "fake", ExternalID: "1", CanonicalURL: "https://fake.example/model/1"}, true
}
func (f *fakeProvider) Fetch(context.Context, Ref, Credentials) (*RemoteModel, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	return f.remote, nil
}

func newTestService(t *testing.T) (*Service, *store.Store, string) {
	t.Helper()
	cfg := config.Config{DataDir: t.TempDir(), SiteName: "Test", AppURL: "http://localhost", Port: 8200, AutoMigrate: true}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	user := store.User{ID: store.NewID(), Email: "u@example.com", Username: "user", DisplayName: "User", Role: "user", IsActive: true}
	if err := st.CreateUser(ctx, user, "hash"); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(&cfg, st, storage.New(cfg.DataDir), log)
	t.Cleanup(svc.Close)
	return svc, st, user.ID
}

func TestServiceImportsModel(t *testing.T) {
	svc, st, userID := newTestService(t)
	svc.providers = map[string]Provider{"fake": &fakeProvider{remote: &RemoteModel{
		Provider: "fake", ExternalID: "1", SourceURL: "https://fake.example/model/1",
		Title: "Imported Widget", Description: "A widget", AuthorName: "Maker", License: NormalizeLicense("CC BY"),
		Files: []RemoteFile{{Name: "widget.stl", URL: "https://files.fake/widget.stl", Format: "stl", Kind: "model"}},
	}}}
	svc.client = NewSafeClientWithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"model/stl"}},
			Body:       io.NopCloser(bytes.NewReader([]byte("solid widget\nendsolid widget\n"))),
		}, nil
	}))
	model, job, err := svc.Start(context.Background(), userID, "https://fake.example/model/1")
	if err != nil {
		t.Fatal(err)
	}
	if model.Status != "draft" || model.Visibility != "private" {
		t.Fatalf("expected private draft, got %+v", model)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := st.ImportJobByID(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == "succeeded" {
			break
		}
		if got.Status == "failed" {
			t.Fatalf("import failed: %s %s", got.ErrorCode, got.ErrorMessage)
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for import")
		}
		time.Sleep(25 * time.Millisecond)
	}
	loaded, err := st.ModelByID(context.Background(), model.ID, userID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Files) != 1 || loaded.Files[0].Filename != "widget.stl" || !loaded.Files[0].IsPreview {
		t.Fatalf("unexpected files: %+v", loaded.Files)
	}
	abs, err := storage.New(svc.cfg.DataDir).Abs(loaded.Files[0].StorageRel)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(abs)
	if err != nil || !strings.Contains(string(data), "solid widget") {
		t.Fatalf("stored file: %q %v", data, err)
	}
}

func TestThingiverseCredentialRoundTrip(t *testing.T) {
	svc, _, userID := newTestService(t)
	tp := svc.providers[ProviderThingiverse].(*ThingiverseProvider)
	tp.client = NewSafeClientWithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/users/me") {
			return jsonResponse(`{"name":"Maker","username":"maker"}`), nil
		}
		return jsonResponse(`{}`), nil
	}))
	status, err := svc.SaveThingiverseToken(context.Background(), userID, "secret-token-1234")
	if err != nil {
		t.Fatal(err)
	}
	if !status.Configured || !status.Verified || status.Last4 != "1234" {
		t.Fatalf("unexpected status: %+v", status)
	}
	creds, err := svc.credentialsFor(context.Background(), userID, ProviderThingiverse)
	if err != nil {
		t.Fatal(err)
	}
	if creds.ThingiverseToken != "secret-token-1234" {
		t.Fatalf("token did not round-trip: %q", creds.ThingiverseToken)
	}
	if err := svc.DeleteThingiverseToken(context.Background(), userID); err != nil {
		t.Fatal(err)
	}
	after, err := svc.ThingiverseCredentialStatus(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Configured {
		t.Fatalf("token still configured: %+v", after)
	}
}
