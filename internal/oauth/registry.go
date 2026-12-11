package oauth

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

// discoveryTimeout is how long the registry waits for the discovery
// document of an OpenID Connect provider.
const discoveryTimeout = 10 * time.Second

// discoveryRetryInterval is the shortest time between the starts of two
// reads of one provider's discovery document.
const discoveryRetryInterval = 30 * time.Second

// Registry holds all configured OAuth providers, keyed by name.
//
// A provider is ready when every endpoint it needs is known. An OpenID
// Connect provider whose discovery document could not be read yet is
// configured but not ready: Get and List leave it out, and Resolve and
// Refresh read its document again, at most once every 30 s, until one is
// accepted.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
	pending   map[string]*pendingProvider

	client           *http.Client
	logger           Logger
	now              func() time.Time
	discoveryTimeout time.Duration
}

// pendingProvider is a configured OpenID Connect provider that is not
// ready: its discovery document has not been accepted yet.
type pendingProvider struct {
	config ProviderConfig

	mu       sync.Mutex
	reading  bool      // a read is running
	read     bool      // a read was started at least once
	lastRead time.Time // when the last read started
}

// NewRegistry creates an empty Registry with no registered providers.
func NewRegistry() *Registry {
	return &Registry{
		providers:        make(map[string]Provider),
		pending:          make(map[string]*pendingProvider),
		now:              time.Now,
		discoveryTimeout: discoveryTimeout,
	}
}

// Register adds a provider to the registry.
// Returns an error if a provider with the same name is already registered.
func (r *Registry) Register(p Provider) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := p.Name()
	if r.configured(name) {
		return fmt.Errorf("provider %q already registered", name)
	}
	r.providers[name] = p
	return nil
}

// configured reports whether a provider of that name is registered, ready
// or not. The caller holds r.mu.
func (r *Registry) configured(name string) bool {
	_, ready := r.providers[name]
	_, pending := r.pending[name]
	return ready || pending
}

// Get returns the ready Provider registered under the given name, or nil
// if no provider with that name exists or it is not ready.
func (r *Registry) Get(name string) Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.providers[name]
}

// List returns the names of all ready providers sorted in alphabetical
// order.
func (r *Registry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.listLocked()
}

// listLocked is List for a caller that holds r.mu.
func (r *Registry) listLocked() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Resolve returns the provider a login names. When it is configured but not
// ready, its discovery document is read again first, if that is due.
// configured is false when no provider of that name is configured; a nil
// provider with configured true is one that is not ready.
func (r *Registry) Resolve(name string) (provider Provider, configured bool) {
	r.mu.RLock()
	provider, pending := r.providers[name], r.pending[name]
	r.mu.RUnlock()
	if provider != nil {
		return provider, true
	}
	if pending == nil {
		return nil, false
	}
	r.discover(pending)
	return r.Get(name), true
}

// Refresh reads the discovery document of every provider that is not ready
// and whose next read is due, all at the same time, and waits for them.
func (r *Registry) Refresh() {
	r.mu.RLock()
	pending := make([]*pendingProvider, 0, len(r.pending))
	for _, p := range r.pending {
		pending = append(pending, p)
	}
	r.mu.RUnlock()

	var wg sync.WaitGroup
	for _, p := range pending {
		wg.Add(1)
		go func(p *pendingProvider) {
			defer wg.Done()
			r.discover(p)
		}(p)
	}
	wg.Wait()
}

// Ready returns the ready providers in the alphabetical order of their
// names, and whether every configured provider is among them.
func (r *Registry) Ready() (providers []Provider, all bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := r.listLocked()
	providers = make([]Provider, 0, len(names))
	for _, name := range names {
		providers = append(providers, r.providers[name])
	}
	return providers, len(r.pending) == 0
}

// discover reads the discovery document of a provider that is not ready and
// makes the provider ready when the document is accepted. It reads nothing
// while another read of the provider is running or less than 30 s have
// passed since the start of the last one. A document that is not accepted
// is logged as a warning.
func (r *Registry) discover(p *pendingProvider) {
	now := r.now()
	p.mu.Lock()
	if p.reading || (p.read && now.Sub(p.lastRead) < discoveryRetryInterval) {
		p.mu.Unlock()
		return
	}
	p.reading, p.read, p.lastRead = true, true, now
	p.mu.Unlock()

	endpoints, err := discoverEndpoints(r.client, p.config, r.discoveryTimeout)

	p.mu.Lock()
	p.reading = false
	p.mu.Unlock()

	name := p.config.Name
	if err != nil {
		if r.logger != nil {
			r.logger.Warnf("oauth provider %s is not ready: %v", name, err)
		}
		return
	}

	config := p.config
	config.AuthorizeURL = endpoints.authorizeURL
	config.TokenURL = endpoints.tokenURL
	config.UserinfoURL = endpoints.userinfoURL

	r.mu.Lock()
	r.providers[name] = NewOIDCProvider(config, r.client)
	delete(r.pending, name)
	r.mu.Unlock()
}

// ProviderConfig represents a single provider entry in the
// [[oauth.providers]] TOML configuration array.
type ProviderConfig struct {
	Name         string `toml:"name"`
	ClientID     string `toml:"client_id"`
	ClientSecret string `toml:"client_secret"`
	AuthorizeURL string `toml:"authorize_url"`
	TokenURL     string `toml:"token_url"`
	UserinfoURL  string `toml:"userinfo_url"`

	// Type is "oidc" for a generic OpenID Connect provider. Left out, the
	// name picks the built-in implementation: "github" or "google".
	Type string `toml:"type"`
	// Issuer is the OpenID Connect issuer URL of an oidc entry. The
	// endpoints the entry does not write are read from its discovery
	// document at <issuer>/.well-known/openid-configuration.
	Issuer string `toml:"issuer"`
	// RequireVerifiedEmail says whether an oidc entry refuses a login whose
	// email the provider does not report as verified. Left out (nil), it
	// is true.
	RequireVerifiedEmail *bool `toml:"require_verified_email"`
}

// OAuthConfig holds the parsed [oauth] TOML configuration section.
type OAuthConfig struct {
	Providers []ProviderConfig `toml:"providers"`
}

// RegistryOption changes how BuildRegistryFromConfig builds a Registry.
type RegistryOption func(*Registry)

// Logger is what a Registry logs its warnings to. An echo.Logger is one.
type Logger interface {
	Warnf(format string, args ...interface{})
}

// WithLogger makes the registry log a discovery document it could not use
// to l, at warning level. Without it nothing is logged.
func WithLogger(l Logger) RegistryOption {
	return func(r *Registry) { r.logger = l }
}

// withClock replaces the clock the 30 s between two reads are counted on.
func withClock(now func() time.Time) RegistryOption {
	return func(r *Registry) { r.now = now }
}

// withDiscoveryTimeout replaces the time a read of a discovery document
// may take.
func withDiscoveryTimeout(d time.Duration) RegistryOption {
	return func(r *Registry) { r.discoveryTimeout = d }
}

// BuildRegistryFromConfig creates a Registry from the given OAuth provider
// configurations and shared HTTP client. An entry of type "oidc" gives an
// OIDCProvider under the entry's name; without a type the name picks the
// built-in provider. It returns an error for unknown provider names.
//
// An oidc entry that writes all three URLs is ready at once. For every
// other one the discovery document is read here, all of them at the same
// time. A document that cannot be used is no error: the provider stays
// configured and not ready, and a later request reads the document again.
func BuildRegistryFromConfig(providers []ProviderConfig, client *http.Client, opts ...RegistryOption) (*Registry, error) {
	registry := NewRegistry()
	registry.client = client
	for _, opt := range opts {
		opt(registry)
	}
	for _, pc := range providers {
		if pc.Type == providerTypeOIDC {
			if pc.AuthorizeURL == "" || pc.TokenURL == "" || pc.UserinfoURL == "" {
				if registry.configured(pc.Name) {
					return nil, fmt.Errorf("provider %q already registered", pc.Name)
				}
				registry.pending[pc.Name] = &pendingProvider{config: pc}
				continue
			}
			if err := registry.Register(NewOIDCProvider(pc, client)); err != nil {
				return nil, err
			}
			continue
		}
		switch pc.Name {
		case "github":
			p := NewGitHubProvider(
				pc.ClientID,
				pc.ClientSecret,
				pc.AuthorizeURL,
				pc.TokenURL,
				pc.UserinfoURL,
				client,
			)
			if err := registry.Register(p); err != nil {
				return nil, err
			}
		case "google":
			p := NewGoogleProvider(
				pc.ClientID,
				pc.ClientSecret,
				pc.AuthorizeURL,
				pc.TokenURL,
				pc.UserinfoURL,
				client,
			)
			if err := registry.Register(p); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unknown provider: %s", pc.Name)
		}
	}
	registry.Refresh()
	return registry, nil
}
