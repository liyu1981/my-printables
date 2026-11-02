package imports

import (
	"context"
	"net/url"
)

// ThingiverseProvider is filled in during the Thingiverse phase.
type ThingiverseProvider struct {
	client *SafeClient
}

func NewThingiverseProvider(client *SafeClient) *ThingiverseProvider {
	return &ThingiverseProvider{client: client}
}

func (p *ThingiverseProvider) ID() string { return ProviderThingiverse }

func (p *ThingiverseProvider) Match(u *url.URL) (Ref, bool) { return Ref{}, false }

func (p *ThingiverseProvider) Fetch(ctx context.Context, ref Ref, creds Credentials) (*RemoteModel, error) {
	return nil, ErrTokenRequired
}
