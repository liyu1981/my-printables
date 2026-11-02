package imports

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestPrintablesMatch(t *testing.T) {
	p := NewPrintablesProvider(NewSafeClientWithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("no request expected")
		return nil, nil
	})))
	for _, raw := range []string{
		"https://www.printables.com/model/123456-example",
		"https://printables.com/model/123456",
	} {
		u, _ := url.Parse(raw)
		ref, ok := p.Match(u)
		if !ok || ref.ExternalID != "123456" || ref.Provider != ProviderPrintables {
			t.Fatalf("%s: %+v %v", raw, ref, ok)
		}
	}
	u, _ := url.Parse("https://example.com/model/1")
	if _, ok := p.Match(u); ok {
		t.Fatal("unrelated host matched")
	}
}

func TestPrintablesFetch(t *testing.T) {
	client := NewSafeClientWithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "getDownloadLink") {
			return jsonResponse(`{"data":{"getDownloadLink":{"ok":true,"errors":null,"output":{"files":[
				{"id":"11","link":"https://files.printables.com/a.stl"},
				{"id":"12","link":"https://files.printables.com/b.3mf"}
			]}}}}`), nil
		}
		return jsonResponse(`{"data":{"print":{
			"id":"123456","name":"Test Model","description":"<p>Hello <strong>world</strong></p>",
			"user":{"id":"9","handle":"maker","publicUsername":"Maker Name"},
			"image":{"filePath":"/cover.jpg"},"images":[{"filePath":"/gallery.jpg"},{"filePath":"/cover.jpg"}],
			"tags":[{"name":"desk"},{"name":"organizer"}],
			"category":{"id":"cat","name":"Household"},
			"license":{"id":"1","name":"Creative Commons — Attribution"},
			"stls":[{"id":"11","name":"a.stl"},{"id":"12","name":"b.3mf"}],
			"downloadPacks":[]
		}}}`), nil
	}))
	p := NewPrintablesProvider(client)
	model, err := p.Fetch(context.Background(), Ref{Provider: ProviderPrintables, ExternalID: "123456", CanonicalURL: "https://www.printables.com/model/123456"}, Credentials{})
	if err != nil {
		t.Fatal(err)
	}
	if model.Title != "Test Model" || model.AuthorName != "Maker Name" || model.AuthorHandle != "maker" {
		t.Fatalf("unexpected metadata: %+v", model)
	}
	if model.License.ID != "CC-BY-4.0" || !model.License.ImportAllowed {
		t.Fatalf("unexpected license: %+v", model.License)
	}
	if len(model.Files) != 2 || model.Files[0].URL != "https://files.printables.com/a.stl" || model.Files[1].Format != "3mf" {
		t.Fatalf("unexpected files: %+v", model.Files)
	}
	if len(model.Images) != 2 {
		t.Fatalf("unexpected images: %+v", model.Images)
	}
	if !strings.Contains(model.Description, "**world**") {
		t.Fatalf("description not converted: %q", model.Description)
	}
}
