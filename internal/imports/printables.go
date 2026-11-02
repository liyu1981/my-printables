package imports

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"
)

const (
	printablesGraphQL = "https://api.printables.com/graphql/"
	printablesMedia   = "https://media.printables.com"
	printablesSite    = "https://www.printables.com"
)

type PrintablesProvider struct {
	client       *SafeClient
	graphqlURL   string
	mediaBaseURL string
	siteURL      string
}

func NewPrintablesProvider(client *SafeClient) *PrintablesProvider {
	return &PrintablesProvider{client: client, graphqlURL: printablesGraphQL, mediaBaseURL: printablesMedia, siteURL: printablesSite}
}

func (p *PrintablesProvider) ID() string { return ProviderPrintables }

func (p *PrintablesProvider) Match(u *url.URL) (Ref, bool) {
	host := strings.ToLower(u.Hostname())
	if host != "printables.com" && host != "www.printables.com" {
		return Ref{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] != "model" {
			continue
		}
		id := leadingDigits(parts[i+1])
		if id == "" {
			return Ref{}, false
		}
		return Ref{Provider: ProviderPrintables, ExternalID: id, CanonicalURL: p.siteURL + "/model/" + id}, true
	}
	return Ref{}, false
}

func leadingDigits(s string) string {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
}

const printablesModelQuery = `
query ($id: ID!) {
  print(id: $id) {
    id
    name
    description
    user { id handle publicUsername }
    image { filePath }
    images { filePath }
    tags { name }
    category { id name }
    license { id name }
    stls { id name }
    downloadPacks { id fileType }
  }
}`

const printablesDownloadMutation = `
mutation ($printId: ID!, $source: DownloadSourceEnum!, $files: [DownloadFileInput!]) {
  getDownloadLink(printId: $printId, source: $source, files: $files) {
    ok
    errors { field messages code }
    output { files { id link } }
  }
}`

const printablesPackMutation = `
mutation ($printId: ID!, $source: DownloadSourceEnum!, $fileType: DownloadFileTypeEnum, $id: ID) {
  getDownloadLink(printId: $printId, source: $source, fileType: $fileType, id: $id) {
    ok
    errors { field messages code }
    output { link files { id link } }
  }
}`

type printablesGQLError struct {
	Message  string   `json:"message"`
	Messages []string `json:"messages"`
}

type printablesPrint struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	User        struct {
		ID             string `json:"id"`
		Handle         string `json:"handle"`
		PublicUsername string `json:"publicUsername"`
	} `json:"user"`
	Image *struct {
		FilePath string `json:"filePath"`
	} `json:"image"`
	Images []struct {
		FilePath string `json:"filePath"`
	} `json:"images"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Category struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"category"`
	License struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"license"`
	Stls []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"stls"`
	DownloadPacks []struct {
		ID       string `json:"id"`
		FileType string `json:"fileType"`
	} `json:"downloadPacks"`
}

type printablesModel struct {
	Data struct {
		Print *printablesPrint `json:"print"`
	} `json:"data"`
	Errors []printablesGQLError `json:"errors"`
}

type printablesLinkResult struct {
	Data struct {
		GetDownloadLink struct {
			OK     bool `json:"ok"`
			Errors []struct {
				Field    string   `json:"field"`
				Messages []string `json:"messages"`
				Code     string   `json:"code"`
			} `json:"errors"`
			Output struct {
				Link  string `json:"link"`
				Files []struct {
					ID   string `json:"id"`
					Link string `json:"link"`
				} `json:"files"`
			} `json:"output"`
		} `json:"getDownloadLink"`
	} `json:"data"`
	Errors []printablesGQLError `json:"errors"`
}

func (p *PrintablesProvider) Fetch(ctx context.Context, ref Ref, _ Credentials) (*RemoteModel, error) {
	var doc printablesModel
	vars := map[string]any{"id": ref.ExternalID}
	if err := p.graphql(ctx, printablesModelQuery, vars, ref.CanonicalURL, &doc); err != nil {
		return nil, err
	}
	if doc.Data.Print == nil {
		if msg := graphqlError(doc.Errors); msg != "" && !isNotFoundMessage(msg) {
			return nil, newError("provider_error", msg, 502)
		}
		return nil, ErrNotFound
	}
	print := doc.Data.Print
	model := &RemoteModel{
		Provider:     ProviderPrintables,
		ExternalID:   ref.ExternalID,
		SourceURL:    ref.CanonicalURL,
		Title:        strings.TrimSpace(print.Name),
		Description:  HTMLToMarkdown(print.Description),
		AuthorHandle: strings.TrimSpace(print.User.Handle),
		CategoryName: strings.TrimSpace(print.Category.Name),
		License:      NormalizeLicense(print.License.Name),
	}
	model.AuthorName = strings.TrimSpace(print.User.PublicUsername)
	if model.AuthorName == "" {
		model.AuthorName = model.AuthorHandle
	}
	if model.AuthorName == "" {
		model.AuthorName = "Printables creator"
	}
	if model.AuthorHandle != "" {
		model.AuthorURL = p.siteURL + "/@" + model.AuthorHandle
	}
	for _, tag := range print.Tags {
		if name := strings.TrimSpace(tag.Name); name != "" {
			model.Tags = append(model.Tags, name)
		}
	}
	if model.Title == "" {
		model.Title = "Imported Printables model"
	}
	model.Images = p.images(print)
	files, raw, err := p.files(ctx, ref, print)
	if err != nil {
		return nil, err
	}
	model.Files, model.RawMetadata = files, raw
	if len(model.Files) == 0 {
		return nil, ErrNoFiles
	}
	return model, nil
}

func (p *PrintablesProvider) images(print *printablesPrint) []RemoteImage {
	var out []RemoteImage
	seen := map[string]bool{}
	add := func(filePath, name string) {
		url := p.mediaURL(filePath)
		if url == "" || seen[url] {
			return
		}
		seen[url] = true
		if name == "" {
			name = path.Base(filePath)
		}
		out = append(out, RemoteImage{Name: name, URL: url})
	}
	if print.Image != nil {
		add(print.Image.FilePath, "")
	}
	for _, image := range print.Images {
		add(image.FilePath, "")
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func (p *PrintablesProvider) mediaURL(filePath string) string {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return ""
	}
	if strings.HasPrefix(filePath, "http://") || strings.HasPrefix(filePath, "https://") {
		return filePath
	}
	if !strings.HasPrefix(filePath, "/") {
		filePath = "/" + filePath
	}
	return p.mediaBaseURL + filePath
}

func (p *PrintablesProvider) files(ctx context.Context, ref Ref, print *printablesPrint) ([]RemoteFile, []byte, error) {
	type candidate struct {
		id   string
		name string
	}
	var candidates []candidate
	meta := map[string]any{"downloadPacks": print.DownloadPacks}
	for _, stl := range print.Stls {
		format, ok := FormatForName(stl.Name)
		if !ok || format == "gcode" {
			continue
		}
		candidates = append(candidates, candidate{id: stl.ID, name: SanitizeFilename(stl.Name)})
	}
	if len(candidates) == 0 {
		var packID string
		for _, pack := range print.DownloadPacks {
			if strings.EqualFold(pack.FileType, "MODEL_FILES") && pack.ID != "" {
				packID = pack.ID
				break
			}
		}
		raw, _ := json.Marshal(meta)
		if packID == "" {
			return nil, raw, nil
		}
		link, err := p.packLink(ctx, ref, packID)
		if err != nil {
			return nil, raw, err
		}
		if link == "" {
			return nil, raw, nil
		}
		return []RemoteFile{{Name: "printables-model-files.zip", URL: link, Format: "zip", Kind: "archive"}}, raw, nil
	}
	ids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.id)
	}
	links, err := p.downloadLinks(ctx, ref, ids)
	raw, _ := json.Marshal(meta)
	if err != nil {
		return nil, raw, err
	}
	var files []RemoteFile
	for _, c := range candidates {
		link := links[c.id]
		if link == "" {
			continue
		}
		format, _ := FormatForName(c.name)
		files = append(files, RemoteFile{Name: c.name, URL: link, Format: format, Kind: "model"})
	}
	return files, raw, nil
}

func (p *PrintablesProvider) downloadLinks(ctx context.Context, ref Ref, ids []string) (map[string]string, error) {
	var doc printablesLinkResult
	vars := map[string]any{
		"printId": ref.ExternalID,
		"source":  "model_detail",
		"files":   []map[string]any{{"fileType": "stl", "ids": ids}},
	}
	if err := p.graphql(ctx, printablesDownloadMutation, vars, ref.CanonicalURL, &doc); err != nil {
		return nil, err
	}
	result := doc.Data.GetDownloadLink
	if !result.OK {
		msg := printablesResultError(result.Errors)
		if msg == "" {
			msg = "Printables rejected the download request."
		}
		return nil, newError("provider_error", msg, 502)
	}
	links := map[string]string{}
	for _, file := range result.Output.Files {
		if file.ID != "" && file.Link != "" {
			links[file.ID] = file.Link
		}
	}
	return links, nil
}

func (p *PrintablesProvider) packLink(ctx context.Context, ref Ref, packID string) (string, error) {
	var doc printablesLinkResult
	vars := map[string]any{"printId": ref.ExternalID, "source": "model_detail", "fileType": "pack", "id": packID}
	if err := p.graphql(ctx, printablesPackMutation, vars, ref.CanonicalURL, &doc); err != nil {
		return "", err
	}
	result := doc.Data.GetDownloadLink
	if !result.OK {
		return "", errors.New("pack download rejected")
	}
	if result.Output.Link != "" {
		return result.Output.Link, nil
	}
	for _, file := range result.Output.Files {
		if file.Link != "" {
			return file.Link, nil
		}
	}
	return "", nil
}

func (p *PrintablesProvider) graphql(ctx context.Context, query string, variables map[string]any, referer string, out any) error {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	headers := map[string]string{
		"Origin":  p.siteURL,
		"Referer": referer,
		"Accept":  "application/json",
	}
	body, _, err := p.client.PostJSON(ctx, p.graphqlURL, headers, payload, 8<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return newError("provider_invalid_response", "Printables returned an unexpected response.", 502)
	}
	return nil
}

func printablesResultError(errs []struct {
	Field    string   `json:"field"`
	Messages []string `json:"messages"`
	Code     string   `json:"code"`
}) string {
	for _, e := range errs {
		for _, m := range e.Messages {
			if strings.TrimSpace(m) != "" {
				return strings.TrimSpace(m)
			}
		}
	}
	return ""
}

func graphqlError(errs []printablesGQLError) string {
	for _, e := range errs {
		if strings.TrimSpace(e.Message) != "" {
			return strings.TrimSpace(e.Message)
		}
		for _, m := range e.Messages {
			if strings.TrimSpace(m) != "" {
				return strings.TrimSpace(m)
			}
		}
	}
	return ""
}

func isNotFoundMessage(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not found") || strings.Contains(m, "does not exist") || strings.Contains(m, "matching query")
}
