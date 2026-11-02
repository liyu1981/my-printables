package imports

import (
	"context"
	"net/url"
	"time"
)

const (
	ProviderPrintables  = "printables"
	ProviderThingiverse = "thingiverse"
)

// Ref is a normalized link to a model on a supported provider.
type Ref struct {
	Provider     string
	ExternalID   string
	CanonicalURL string
}

// RemoteFile is a downloadable file exposed by a provider.
type RemoteFile struct {
	Name      string
	URL       string
	SizeBytes int64
	Format    string
	Kind      string // model, image, attachment, archive
	Auth      bool   // send the provider bearer token when downloading
}

// RemoteImage is a gallery image exposed by a provider.
type RemoteImage struct {
	Name string
	URL  string
}

// RemoteModel is the provider-neutral metadata used to create a draft.
type RemoteModel struct {
	Provider      string
	ExternalID    string
	SourceURL     string
	Title         string
	Description   string
	AuthorName    string
	AuthorHandle  string
	AuthorURL     string
	CategoryName  string
	Tags          []string
	License       License
	Files         []RemoteFile
	Images        []RemoteImage
	RawMetadata   []byte
	PublishedYear int
}

// Credentials are the per-user provider secrets needed by an adapter.
type Credentials struct {
	ThingiverseToken string
}

// Provider fetches metadata and file links for one external site.
type Provider interface {
	ID() string
	Match(u *url.URL) (Ref, bool)
	Fetch(ctx context.Context, ref Ref, creds Credentials) (*RemoteModel, error)
}

// Preview is the metadata shown before the user confirms an import.
type Preview struct {
	Provider          string        `json:"provider"`
	ExternalID        string        `json:"externalId"`
	SourceURL         string        `json:"sourceUrl"`
	Title             string        `json:"title"`
	Description       string        `json:"description"`
	AuthorName        string        `json:"authorName"`
	AuthorHandle      string        `json:"authorHandle"`
	AuthorURL         string        `json:"authorUrl"`
	CategoryID        string        `json:"categoryId"`
	CategoryName      string        `json:"categoryName"`
	Tags              []string      `json:"tags"`
	License           License       `json:"license"`
	Files             []PreviewFile `json:"files"`
	Images            []string      `json:"images"`
	TotalFiles        int           `json:"totalFiles"`
	TotalBytes        int64         `json:"totalBytes"`
	ExistingModelID   string        `json:"existingModelId,omitempty"`
	ExistingModelSlug string        `json:"existingModelSlug,omitempty"`
	PublishAllowed    bool          `json:"publishAllowed"`
}

// PreviewFile describes one file that will be imported.
type PreviewFile struct {
	Name      string `json:"name"`
	Format    string `json:"format"`
	Kind      string `json:"kind"`
	SizeBytes int64  `json:"sizeBytes"`
}

// Error is a user-facing import failure with a stable code.
type Error struct {
	Code       string
	Message    string
	Status     int
	RetryAfter time.Duration
}

func (e *Error) Error() string { return e.Message }

func newError(code, message string, status int) *Error {
	return &Error{Code: code, Message: message, Status: status}
}

var (
	ErrUnsupportedURL = newError("unsupported_url", "Paste a Printables or Thingiverse model link.", 400)
	ErrNotFound       = newError("not_found", "That model could not be found or is not public.", 404)
	ErrTokenRequired  = newError("thingiverse_token_required", "Thingiverse needs your API token before it can be imported.", 400)
	ErrTokenInvalid   = newError("thingiverse_token_invalid", "Thingiverse rejected the saved token. Enter a new one.", 401)
	ErrNoFiles        = newError("no_files", "No supported 3D files were found on that model.", 400)
	ErrBlocked        = newError("provider_blocked", "The provider blocked this request. Try again later.", 502)
	ErrRateLimited    = newError("provider_rate_limited", "The provider is rate-limiting requests. Wait a moment and retry.", 429)
	ErrUnauthorized   = newError("provider_unauthorized", "The provider rejected the saved credential.", 401)
)
