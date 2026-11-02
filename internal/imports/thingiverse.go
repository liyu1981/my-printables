package imports

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

const (
	thingiverseAPI  = "https://api.thingiverse.com"
	thingiverseSite = "https://www.thingiverse.com"
)

type ThingiverseProvider struct {
	client  *SafeClient
	baseURL string
	siteURL string
}

func NewThingiverseProvider(client *SafeClient) *ThingiverseProvider {
	return &ThingiverseProvider{client: client, baseURL: thingiverseAPI, siteURL: thingiverseSite}
}

func (p *ThingiverseProvider) ID() string { return ProviderThingiverse }

func (p *ThingiverseProvider) Match(u *url.URL) (Ref, bool) {
	host := strings.ToLower(u.Hostname())
	if host != "thingiverse.com" && host != "www.thingiverse.com" {
		return Ref{}, false
	}
	path := strings.Trim(u.Path, "/")
	var id string
	switch {
	case strings.HasPrefix(path, "thing:"):
		id = leadingDigits(strings.TrimPrefix(path, "thing:"))
	case strings.HasPrefix(path, "thing/"):
		id = leadingDigits(strings.TrimPrefix(path, "thing/"))
	case strings.HasPrefix(path, "things/"):
		id = leadingDigits(strings.TrimPrefix(path, "things/"))
	}
	if id == "" {
		return Ref{}, false
	}
	return Ref{Provider: ProviderThingiverse, ExternalID: id, CanonicalURL: p.siteURL + "/thing:" + id}, true
}

type thingiverseFile struct {
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	Size        int64   `json:"size"`
	DownloadURL string  `json:"download_url"`
	DirectURL   *string `json:"direct_url"`
}

type thingiverseImage struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type thingiverseThing struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	DescriptionHTML  string `json:"description_html"`
	Instructions     string `json:"instructions"`
	InstructionsHTML string `json:"instructions_html"`
	PublicURL        string `json:"public_url"`
	Thumbnail        string `json:"thumbnail"`
	PreviewImage     string `json:"preview_image"`
	License          string `json:"license"`
	AllowsDerivative *bool  `json:"allows_derivatives"`
	Creator          struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		PublicURL string `json:"public_url"`
		URL       string `json:"url"`
		Thumbnail string `json:"thumbnail"`
	} `json:"creator"`
	DefaultImage *thingiverseImage `json:"default_image"`
	Tags         []struct {
		Name string `json:"name"`
		Tag  string `json:"tag"`
	} `json:"tags"`
	ZipData struct {
		Files  []thingiverseFile  `json:"files"`
		Images []thingiverseImage `json:"images"`
	} `json:"zip_data"`
	FilesURL   string `json:"files_url"`
	ImagesURL  string `json:"images_url"`
	Categories []struct {
		Name string `json:"name"`
	} `json:"-"`
}

type thingiverseMe struct {
	Name     string `json:"name"`
	Username string `json:"username"`
}

func (p *ThingiverseProvider) Fetch(ctx context.Context, ref Ref, creds Credentials) (*RemoteModel, error) {
	if strings.TrimSpace(creds.ThingiverseToken) == "" {
		return nil, ErrTokenRequired
	}
	headers := p.authHeaders(creds.ThingiverseToken, ref.CanonicalURL)
	var thing thingiverseThing
	if err := p.client.GetJSON(ctx, p.baseURL+"/things/"+ref.ExternalID, headers, 8<<20, &thing); err != nil {
		return nil, mapThingiverseError(err)
	}
	model := &RemoteModel{
		Provider:      ProviderThingiverse,
		ExternalID:    ref.ExternalID,
		SourceURL:     ref.CanonicalURL,
		Title:         strings.TrimSpace(thing.Name),
		AuthorName:    strings.TrimSpace(thing.Creator.Name),
		AuthorHandle:  strings.TrimSpace(thing.Creator.Name),
		License:       NormalizeLicense(thing.License),
		CategoryName:  "",
		PublishedYear: 0,
	}
	model.Description = thingiverseDescription(&thing)
	if model.AuthorName == "" {
		model.AuthorName = "Thingiverse creator"
	}
	model.AuthorURL = strings.TrimSpace(thing.Creator.PublicURL)
	if model.AuthorURL == "" {
		model.AuthorURL = strings.TrimSpace(thing.Creator.URL)
	}
	for _, tag := range thing.Tags {
		name := strings.TrimSpace(tag.Name)
		if name == "" {
			name = strings.TrimSpace(tag.Tag)
		}
		if name != "" {
			model.Tags = append(model.Tags, name)
		}
	}
	model.Images = p.images(&thing)
	model.Files = p.files(ctx, ref.ExternalID, &thing, headers)
	if len(model.Files) == 0 {
		return nil, ErrNoFiles
	}
	if category := p.category(ctx, ref, headers); category != "" {
		model.CategoryName = category
	}
	raw, _ := json.Marshal(map[string]any{
		"id": thing.ID, "name": thing.Name, "license": thing.License, "file_count": len(model.Files),
	})
	model.RawMetadata = raw
	return model, nil
}

func thingiverseDescription(thing *thingiverseThing) string {
	description := strings.TrimSpace(thing.Description)
	if strings.TrimSpace(thing.DescriptionHTML) != "" {
		description = HTMLToMarkdown(thing.DescriptionHTML)
	} else {
		description = NormalizeDescription(description)
	}
	instructions := strings.TrimSpace(thing.Instructions)
	if strings.TrimSpace(thing.InstructionsHTML) != "" {
		instructions = HTMLToMarkdown(thing.InstructionsHTML)
	} else if instructions != "" {
		instructions = NormalizeDescription(instructions)
	}
	if instructions != "" {
		description = strings.TrimSpace(description + "\n\n## Instructions\n\n" + instructions)
	}
	return description
}

func (p *ThingiverseProvider) images(thing *thingiverseThing) []RemoteImage {
	var out []RemoteImage
	seen := map[string]bool{}
	add := func(name, rawURL string) {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" || seen[rawURL] {
			return
		}
		seen[rawURL] = true
		out = append(out, RemoteImage{Name: SanitizeFilename(name), URL: rawURL})
	}
	if thing.DefaultImage != nil {
		add(thing.DefaultImage.Name, thing.DefaultImage.URL)
	}
	for _, image := range thing.ZipData.Images {
		add(image.Name, image.URL)
	}
	add("", thing.Thumbnail)
	add("", thing.PreviewImage)
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func (p *ThingiverseProvider) files(ctx context.Context, thingID string, thing *thingiverseThing, headers map[string]string) []RemoteFile {
	var out []RemoteFile
	seen := map[string]bool{}
	add := func(name, rawURL string, size int64, auth bool) {
		name = SanitizeFilename(name)
		rawURL = strings.TrimSpace(rawURL)
		if name == "" || rawURL == "" || seen[rawURL] {
			return
		}
		kind := FileKind(name)
		if kind == "" {
			return
		}
		seen[rawURL] = true
		format, _ := FormatForName(name)
		out = append(out, RemoteFile{Name: name, URL: rawURL, SizeBytes: size, Format: format, Kind: kind, Auth: auth})
	}
	for _, f := range thing.ZipData.Files {
		add(f.Name, f.URL, f.Size, false)
	}
	if len(out) == 0 {
		var entries []thingiverseFile
		if err := p.client.GetJSON(ctx, p.baseURL+"/things/"+thingID+"/files", headers, 8<<20, &entries); err == nil {
			for _, f := range entries {
				url := ""
				auth := false
				if f.DirectURL != nil && strings.TrimSpace(*f.DirectURL) != "" {
					url = strings.TrimSpace(*f.DirectURL)
				} else if f.DownloadURL != "" {
					url = strings.TrimSpace(f.DownloadURL)
					auth = true
				} else {
					url = strings.TrimSpace(f.URL)
				}
				if strings.HasPrefix(url, "/") {
					url = p.baseURL + url
				}
				add(f.Name, url, f.Size, auth)
			}
		}
	}
	return out
}

func (p *ThingiverseProvider) category(ctx context.Context, ref Ref, headers map[string]string) string {
	var categories []struct {
		Name string `json:"name"`
	}
	if err := p.client.GetJSON(ctx, p.baseURL+"/things/"+ref.ExternalID+"/categories", headers, 1<<20, &categories); err != nil {
		return ""
	}
	for _, c := range categories {
		if strings.TrimSpace(c.Name) != "" {
			return strings.TrimSpace(c.Name)
		}
	}
	return ""
}

func (p *ThingiverseProvider) authHeaders(token, referer string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/json",
		"Referer":       referer,
	}
}

// ValidateToken checks a Thingiverse App Token against /users/me.
func (p *ThingiverseProvider) ValidateToken(ctx context.Context, token string) (thingiverseMe, error) {
	var me thingiverseMe
	if strings.TrimSpace(token) == "" {
		return me, ErrTokenRequired
	}
	err := p.client.GetJSON(ctx, p.baseURL+"/users/me", p.authHeaders(token, p.siteURL), 1<<20, &me)
	if err != nil {
		return me, mapThingiverseError(err)
	}
	return me, nil
}

func mapThingiverseError(err error) error {
	var ie *Error
	if errors.As(err, &ie) {
		switch ie.Code {
		case "provider_forbidden", "provider_unauthorized":
			return ErrTokenInvalid
		}
	}
	return err
}
