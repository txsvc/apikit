package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// providerTypeOIDC is the type of a provider entry for a generic OpenID
// Connect provider.
const providerTypeOIDC = "oidc"

// ErrEmailNotVerified is the error of OIDCProvider.UserInfo for a user whose
// email the provider does not report as verified, when the entry requires a
// verified email. The callback answers it with its own message.
var ErrEmailNotVerified = errors.New("userinfo: email not verified")

// oidcEndpoints are the three endpoints of an OpenID Connect provider that
// a login uses.
type oidcEndpoints struct {
	authorizeURL string
	tokenURL     string
	userinfoURL  string
}

// OIDCProvider implements the Provider interface for any OpenID Connect
// provider, such as a Keycloak realm. Its name is the operator's choice; the
// user's identity is read from the userinfo endpoint with the access token.
type OIDCProvider struct {
	name                 string
	clientID             string
	clientSecret         string
	requireVerifiedEmail bool
	endpoints            oidcEndpoints
	httpClient           *http.Client
}

// NewOIDCProvider constructs the provider of an entry of type "oidc" whose
// three endpoints are known. A verified email is required unless the entry
// says require_verified_email = false. The shared *http.Client is injected
// and must not be nil.
func NewOIDCProvider(pc ProviderConfig, client *http.Client) *OIDCProvider {
	return &OIDCProvider{
		name:                 pc.Name,
		clientID:             pc.ClientID,
		clientSecret:         pc.ClientSecret,
		requireVerifiedEmail: pc.RequireVerifiedEmail == nil || *pc.RequireVerifiedEmail,
		endpoints: oidcEndpoints{
			authorizeURL: pc.AuthorizeURL,
			tokenURL:     pc.TokenURL,
			userinfoURL:  pc.UserinfoURL,
		},
		httpClient: client,
	}
}

// Name returns the name of the provider's entry.
func (p *OIDCProvider) Name() string {
	return p.name
}

// AuthorizeURL constructs the authorization URL: the authorization endpoint
// with client_id, response_type=code, scope=openid email profile, state and
// redirect_uri added to the query it already carries.
func (p *OIDCProvider) AuthorizeURL(state, redirectURI string) string {
	u, err := url.Parse(p.endpoints.authorizeURL)
	if err != nil {
		// A malformed endpoint must not panic the handler; return it
		// unchanged so the misconfiguration is visible to the operator.
		return p.endpoints.authorizeURL
	}
	q := u.Query()
	q.Set("client_id", p.clientID)
	q.Set("response_type", "code")
	q.Set("scope", "openid email profile")
	q.Set("state", state)
	q.Set("redirect_uri", redirectURI)
	u.RawQuery = q.Encode()
	return u.String()
}

// Exchange exchanges an authorization code for an access token by POSTing
// to the token endpoint with the client's id and secret in the form body.
func (p *OIDCProvider) Exchange(ctx context.Context, code, redirectURI string) (string, error) {
	form := url.Values{
		"client_id":     {p.clientID},
		"client_secret": {p.clientSecret},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoints.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("exchange: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("exchange: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("exchange: token endpoint returned HTTP %d", resp.StatusCode)
	}

	var result struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("exchange: %w", err)
	}

	if result.Error != "" {
		return "", fmt.Errorf("exchange: %s", result.Error)
	}
	if result.AccessToken == "" {
		return "", fmt.Errorf("exchange: access token not returned")
	}

	return result.AccessToken, nil
}

// UserInfo reads the user's claims from the userinfo endpoint with the
// access token. The provider id is the claim sub, the email the claim
// email, and the username preferred_username, or name when that is empty;
// with neither the username is left empty for the callback's fallback.
//
// It returns ErrEmailNotVerified when a verified email is required and the
// claim email_verified is anything but the JSON boolean true.
func (p *OIDCProvider) UserInfo(ctx context.Context, accessToken string) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoints.userinfoURL, nil)
	if err != nil {
		return nil, fmt.Errorf("userinfo: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("userinfo: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("userinfo: endpoint returned HTTP %d", resp.StatusCode)
	}

	// The claims are decoded one by one, so that a claim of an unexpected
	// type counts as absent instead of failing the whole answer.
	var claims map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&claims); err != nil {
		return nil, fmt.Errorf("userinfo: %w", err)
	}

	sub := stringClaim(claims, "sub")
	if sub == "" {
		return nil, fmt.Errorf("userinfo: subject identifier not returned")
	}
	email := stringClaim(claims, "email")
	if email == "" {
		return nil, fmt.Errorf("userinfo: email not returned")
	}
	if p.requireVerifiedEmail {
		var verified bool
		if raw, ok := claims["email_verified"]; !ok || json.Unmarshal(raw, &verified) != nil || !verified {
			return nil, ErrEmailNotVerified
		}
	}

	username := stringClaim(claims, "preferred_username")
	if username == "" {
		username = stringClaim(claims, "name")
	}

	return &UserInfo{
		Username:   username,
		Email:      email,
		ProviderID: sub,
	}, nil
}

// stringClaim returns the claim name when it is a JSON string, and ""
// when it is absent or of another type.
func stringClaim(claims map[string]json.RawMessage, name string) string {
	var value string
	if raw, ok := claims[name]; !ok || json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}
