package imports

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestThingiverseMatch(t *testing.T) {
	p := NewThingiverseProvider(NewSafeClientWithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("no request expected")
		return nil, nil
	})))
	for _, raw := range []string{
		"https://www.thingiverse.com/thing:12345",
		"https://thingiverse.com/thing:12345/some-slug",
		"https://www.thingiverse.com/things/12345",
	} {
		u, _ := url.Parse(raw)
		ref, ok := p.Match(u)
		if !ok || ref.ExternalID != "12345" || ref.Provider != ProviderThingiverse {
			t.Fatalf("%s: %+v %v", raw, ref, ok)
		}
	}
	u, _ := url.Parse("https://example.com/thing:1")
	if _, ok := p.Match(u); ok {
		t.Fatal("unrelated host matched")
	}
}

func TestThingiverseFetch(t *testing.T) {
	client := NewSafeClientWithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/things/42"):
			return jsonResponse(`{
				"id":42,"name":"Test Thing","description_html":"<p>Hello <b>maker</b></p>",
				"instructions_html":"<p>Print it.</p>","license":"CC BY-SA",
				"creator":{"id":7,"name":"Maker","public_url":"https://www.thingiverse.com/maker"},
				"default_image":{"name":"cover.jpg","url":"https://cdn.thingiverse.com/cover.jpg"},
				"tags":[{"name":"desk","tag":"desk"}],
				"zip_data":{"files":[
					{"name":"part.stl","url":"https://cdn.thingiverse.com/part.stl","size":123},
					{"name":"manual.pdf","url":"https://cdn.thingiverse.com/manual.pdf","size":456}
				],"images":[{"name":"gallery.jpg","url":"https://cdn.thingiverse.com/gallery.jpg"}]}
			}`), nil
		case strings.HasSuffix(r.URL.Path, "/categories"):
			return jsonResponse(`[{"name":"Household"}]`), nil
		default:
			return jsonResponse(`{}`), nil
		}
	}))
	p := NewThingiverseProvider(client)
	model, err := p.Fetch(context.Background(), Ref{Provider: ProviderThingiverse, ExternalID: "42", CanonicalURL: "https://www.thingiverse.com/thing:42"}, Credentials{ThingiverseToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if model.Title != "Test Thing" || model.AuthorName != "Maker" || model.License.ID != "CC-BY-SA-4.0" {
		t.Fatalf("unexpected metadata: %+v", model)
	}
	if !strings.Contains(model.Description, "**maker**") || !strings.Contains(model.Description, "## Instructions") {
		t.Fatalf("unexpected description: %q", model.Description)
	}
	if len(model.Files) != 2 || model.Files[0].Kind != "model" || model.Files[1].Kind != "attachment" {
		t.Fatalf("unexpected files: %+v", model.Files)
	}
	if len(model.Images) != 2 {
		t.Fatalf("unexpected images: %+v", model.Images)
	}
	if model.CategoryName != "Household" {
		t.Fatalf("unexpected category: %q", model.CategoryName)
	}
}

func TestThingiverseTokenRequired(t *testing.T) {
	p := NewThingiverseProvider(NewSafeClientWithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("no request expected")
		return nil, nil
	})))
	_, err := p.Fetch(context.Background(), Ref{ExternalID: "1"}, Credentials{})
	if !errors.Is(err, ErrTokenRequired) {
		t.Fatalf("got %v, want ErrTokenRequired", err)
	}
}

func TestThingiverseInvalidToken(t *testing.T) {
	client := NewSafeClientWithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"bad token"}`)),
		}, nil
	}))
	p := NewThingiverseProvider(client)
	_, err := p.ValidateToken(context.Background(), "bad")
	if !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("got %v, want ErrTokenInvalid", err)
	}
}
