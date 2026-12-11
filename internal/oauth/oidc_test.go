package oauth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/txsvc/apikit/internal/db"
	"github.com/txsvc/apikit/internal/oauth"
)

// ========================================================================
// Helpers: a server that plays an OpenID Connect provider
// ========================================================================

// fakeIdP plays an OpenID Connect provider: a token endpoint at /token and a
// userinfo endpoint at /userinfo. A test sets what they answer and reads
// what they were asked.
type fakeIdP struct {
	*httptest.Server

	mu             sync.Mutex
	tokenStatus    int
	tokenBody      string
	userinfoStatus int
	userinfoBody   string

	tokenRequests []tokenRequest
	userinfoAuth  []string

	// The discovery document at /.well-known/openid-configuration:
	// its status, its body ("" is the document of this provider), the
	// paths it was requested with, and, while discoveryHold is set, a
	// request waits until the channel is closed. discoveryEntered gets a
	// value when a request arrives.
	discoveryStatus  int
	discoveryBody    string
	discoveryPaths   []string
	discoveryHold    chan struct{}
	discoveryEntered chan struct{}
}

// tokenRequest is what the token endpoint received.
type tokenRequest struct {
	method        string
	contentType   string
	authorization string
	form          url.Values
}

// newFakeIdP starts a provider that hands out the access token "at-1" and
// answers the userinfo of a user with a verified email.
func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	idp := &fakeIdP{
		tokenStatus:    http.StatusOK,
		tokenBody:      `{"access_token":"at-1","token_type":"Bearer"}`,
		userinfoStatus: http.StatusOK,
		userinfoBody:   `{"sub":"sub-1","email":"ada@example.com","email_verified":true,"preferred_username":"ada","name":"Ada L"}`,

		discoveryStatus:  http.StatusOK,
		discoveryEntered: make(chan struct{}, 16),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		idp.mu.Lock()
		idp.discoveryPaths = append(idp.discoveryPaths, r.URL.Path)
		hold := idp.discoveryHold
		idp.mu.Unlock()
		select {
		case idp.discoveryEntered <- struct{}{}:
		default:
		}
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		idp.mu.Lock()
		status, body := idp.discoveryStatus, idp.discoveryBody
		idp.mu.Unlock()
		if body == "" {
			body = idp.discoveryDocument(nil)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		idp.mu.Lock()
		idp.tokenRequests = append(idp.tokenRequests, tokenRequest{
			method:        r.Method,
			contentType:   r.Header.Get("Content-Type"),
			authorization: r.Header.Get("Authorization"),
			form:          r.PostForm,
		})
		status, body := idp.tokenStatus, idp.tokenBody
		idp.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		idp.mu.Lock()
		idp.userinfoAuth = append(idp.userinfoAuth, r.Header.Get("Authorization"))
		status, body := idp.userinfoStatus, idp.userinfoBody
		idp.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	idp.Server = httptest.NewServer(mux)
	t.Cleanup(idp.Close)
	return idp
}

// setToken sets the answer of the token endpoint.
func (idp *fakeIdP) setToken(status int, body string) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.tokenStatus, idp.tokenBody = status, body
}

// setUserinfo sets the answer of the userinfo endpoint.
func (idp *fakeIdP) setUserinfo(status int, body string) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.userinfoStatus, idp.userinfoBody = status, body
}

// seenTokenRequests returns the requests the token endpoint received.
func (idp *fakeIdP) seenTokenRequests() []tokenRequest {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	return append([]tokenRequest(nil), idp.tokenRequests...)
}

// seenUserinfoAuth returns the Authorization headers the userinfo endpoint
// received.
func (idp *fakeIdP) seenUserinfoAuth() []string {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	return append([]string(nil), idp.userinfoAuth...)
}

// discoveryDocument returns the discovery document of this provider, after
// change, when given, has changed its fields.
func (idp *fakeIdP) discoveryDocument(change func(doc map[string]any)) string {
	doc := map[string]any{
		"issuer":                 idp.URL,
		"authorization_endpoint": idp.URL + "/auth",
		"token_endpoint":         idp.URL + "/token",
		"userinfo_endpoint":      idp.URL + "/userinfo",
	}
	if change != nil {
		change(doc)
	}
	body, _ := json.Marshal(doc)
	return string(body)
}

// setDiscovery sets the answer of the discovery document; an empty body is
// the document of this provider.
func (idp *fakeIdP) setDiscovery(status int, body string) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.discoveryStatus, idp.discoveryBody = status, body
}

// holdDiscovery makes requests for the discovery document wait until the
// returned function is called.
func (idp *fakeIdP) holdDiscovery() (release func()) {
	hold := make(chan struct{})
	idp.mu.Lock()
	idp.discoveryHold = hold
	idp.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			idp.mu.Lock()
			idp.discoveryHold = nil
			idp.mu.Unlock()
			close(hold)
		})
	}
}

// seenDiscoveryPaths returns the paths the discovery document was
// requested with.
func (idp *fakeIdP) seenDiscoveryPaths() []string {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	return append([]string(nil), idp.discoveryPaths...)
}

// issuerEntry returns an oidc entry named "sso" that names the provider by
// its issuer and writes no endpoint.
func (idp *fakeIdP) issuerEntry() oauth.ProviderConfig {
	return oauth.ProviderConfig{
		Type:         "oidc",
		Name:         "sso",
		ClientID:     "cid",
		ClientSecret: "csec",
		Issuer:       idp.URL,
	}
}

// endpointsEntry returns an oidc entry named "sso" that writes out the three
// endpoints of the provider.
func (idp *fakeIdP) endpointsEntry() oauth.ProviderConfig {
	return oauth.ProviderConfig{
		Type:         "oidc",
		Name:         "sso",
		ClientID:     "cid",
		ClientSecret: "csec",
		AuthorizeURL: idp.URL + "/auth",
		TokenURL:     idp.URL + "/token",
		UserinfoURL:  idp.URL + "/userinfo",
	}
}

// oidcTestClient is the HTTP client the tests give the registry.
func oidcTestClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Second}
}

// mountRegistry mounts the OAuth handlers for registry on a new Echo
// instance, as the server does.
func mountRegistry(registry *oauth.Registry, database *db.DB) *echo.Echo {
	e := echo.New()
	oauth.RegisterOAuthHandlers(e.Group(""), registry, database, "")
	return e
}

// oidcServer builds the registry from the entries, as the server does at its
// start, and mounts the OAuth handlers on it with a database of its own.
func oidcServer(t *testing.T, entries ...oauth.ProviderConfig) (*echo.Echo, *db.DB) {
	t.Helper()
	registry, err := oauth.BuildRegistryFromConfig(entries, oidcTestClient())
	if err != nil {
		t.Fatalf("BuildRegistryFromConfig: %v", err)
	}
	database := openTestDB(t)
	return mountRegistry(registry, database), database
}

// oidcCallbackBody is a callback request for the provider "sso".
const oidcCallbackBody = `{"provider":"sso","code":"c1","redirect_uri":"http://127.0.0.1:5000/callback"}`

// oidcCallbackResponse is the part of a successful callback answer the
// tests read.
type oidcCallbackResponse struct {
	User struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		Email      string `json:"email"`
		Provider   string `json:"provider"`
		ProviderID string `json:"provider_id"`
	} `json:"user"`
	APIKey struct {
		Key string `json:"key"`
	} `json:"api_key"`
}

// boolPtr returns a pointer to b.
func boolPtr(b bool) *bool { return &b }

// ========================================================================
// Logging in through an OpenID Connect provider
// ========================================================================

// TestOIDC_AuthorizeURLCarriesTheFlowParameters verifies the authorization
// URL of an oidc provider: the authorization endpoint with client_id,
// response_type, scope, state and redirect_uri added and its own query
// kept, and the provider's name.
func TestOIDC_AuthorizeURLCarriesTheFlowParameters(t *testing.T) {
	entry := oauth.ProviderConfig{
		Type: "oidc", Name: "keycloak", ClientID: "fleet-cli", ClientSecret: "csec",
		AuthorizeURL: "https://sso.example.com/auth?kc_idp_hint=x",
		TokenURL:     "https://sso.example.com/token",
		UserinfoURL:  "https://sso.example.com/userinfo",
	}
	registry, err := oauth.BuildRegistryFromConfig([]oauth.ProviderConfig{entry}, oidcTestClient())
	if err != nil {
		t.Fatalf("BuildRegistryFromConfig: %v", err)
	}
	provider := registry.Get("keycloak")
	if provider == nil {
		t.Fatal("the registry has no provider named keycloak")
	}
	if provider.Name() != "keycloak" {
		t.Errorf("Name() = %q, want %q", provider.Name(), "keycloak")
	}

	u, err := url.Parse(provider.AuthorizeURL("st", "http://127.0.0.1:5000/callback"))
	if err != nil {
		t.Fatalf("the authorization URL does not parse: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != "https://sso.example.com/auth" {
		t.Errorf("authorization URL is on %q, want the authorization endpoint", got)
	}
	want := url.Values{
		"kc_idp_hint":   {"x"},
		"client_id":     {"fleet-cli"},
		"response_type": {"code"},
		"scope":         {"openid email profile"},
		"state":         {"st"},
		"redirect_uri":  {"http://127.0.0.1:5000/callback"},
	}
	got := u.Query()
	if len(got) != len(want) {
		t.Errorf("query = %v, want exactly %v", got, want)
	}
	for key, values := range want {
		if got.Get(key) != values[0] {
			t.Errorf("query %s = %q, want %q", key, got.Get(key), values[0])
		}
	}

	// GET /auth/providers lists it with the URL for an empty state and
	// redirect address.
	rec := getProviders(mountRegistry(registry, nil))
	var listed []providerEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("parse providers: %v (body: %s)", err, rec.Body.String())
	}
	if len(listed) != 1 || listed[0].Name != "keycloak" || listed[0].AuthorizeURL != provider.AuthorizeURL("", "") {
		t.Errorf("GET /auth/providers = %+v, want keycloak with its authorization URL", listed)
	}
}

// TestOIDC_CallbackLogsThePersonIn verifies a login through an oidc
// provider: the code is exchanged with the client's id and secret in the
// form body, the userinfo endpoint is read with the access token, and the
// user is created with the entry's name as provider and the subject as
// provider id. A second login finds the same user; a blocked user is
// refused.
func TestOIDC_CallbackLogsThePersonIn(t *testing.T) {
	idp := newFakeIdP(t)
	e, database := oidcServer(t, idp.endpointsEntry())

	rec := postCallbackJSON(e, oidcCallbackBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var first oidcCallbackResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("parse callback answer: %v", err)
	}
	if first.User.Provider != "sso" || first.User.ProviderID != "sub-1" ||
		first.User.Email != "ada@example.com" || first.User.Username != "ada" {
		t.Errorf("user = %+v, want provider sso, provider_id sub-1, email ada@example.com, username ada", first.User)
	}
	if first.APIKey.Key == "" {
		t.Error("the answer carries no API key")
	}

	tokenRequests := idp.seenTokenRequests()
	if len(tokenRequests) != 1 {
		t.Fatalf("the token endpoint received %d requests, want 1", len(tokenRequests))
	}
	tr := tokenRequests[0]
	if tr.method != http.MethodPost || tr.contentType != "application/x-www-form-urlencoded" {
		t.Errorf("token request = %s with Content-Type %q, want a form POST", tr.method, tr.contentType)
	}
	if tr.authorization != "" {
		t.Errorf("token request carries Authorization %q, want the credentials in the form body only", tr.authorization)
	}
	wantForm := map[string]string{
		"client_id":     "cid",
		"client_secret": "csec",
		"code":          "c1",
		"redirect_uri":  "http://127.0.0.1:5000/callback",
		"grant_type":    "authorization_code",
	}
	for key, want := range wantForm {
		if got := tr.form.Get(key); got != want {
			t.Errorf("token form %s = %q, want %q", key, got, want)
		}
	}
	if got := idp.seenUserinfoAuth(); len(got) != 1 || got[0] != "Bearer at-1" {
		t.Errorf("userinfo Authorization headers = %q, want one %q", got, "Bearer at-1")
	}

	// The same subject again: the same user, a new key.
	rec = postCallbackJSON(e, `{"provider":"sso","code":"c2","redirect_uri":"http://127.0.0.1:5000/callback"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("second login: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var second oidcCallbackResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("parse callback answer: %v", err)
	}
	if second.User.ID != first.User.ID {
		t.Errorf("second login gave user %q, want the first one %q", second.User.ID, first.User.ID)
	}
	if second.APIKey.Key == "" || second.APIKey.Key == first.APIKey.Key {
		t.Errorf("second login gave the key %q, want a new one", second.APIKey.Key)
	}
	if n := countRows(t, database, "users"); n != 1 {
		t.Errorf("users = %d, want 1", n)
	}

	// A blocked user is refused, as through every provider.
	if _, err := database.SqlDB.Exec(`UPDATE users SET status = 'blocked' WHERE id = ?`, first.User.ID); err != nil {
		t.Fatalf("block the user: %v", err)
	}
	rec = postCallbackJSON(e, oidcCallbackBody)
	if rec.Code != http.StatusForbidden {
		t.Errorf("blocked user: status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestOIDC_UsernameComesFromTheClaims verifies which claim gives the
// username: preferred_username, then name, and with neither the callback's
// fallback of provider and subject.
func TestOIDC_UsernameComesFromTheClaims(t *testing.T) {
	tests := []struct {
		name     string
		userinfo string
		want     string
		// wantStored is the username of the user the callback creates.
		wantStored string
	}{
		{"preferred_username wins", `{"sub":"sub-1","email":"a@example.com","email_verified":true,"preferred_username":"ada","name":"Ada L"}`, "ada", "ada"},
		{"name when preferred_username is empty", `{"sub":"sub-1","email":"a@example.com","email_verified":true,"preferred_username":"","name":"Ada L"}`, "Ada L", "Ada L"},
		{"name when preferred_username is absent", `{"sub":"sub-1","email":"a@example.com","email_verified":true,"name":"Ada L"}`, "Ada L", "Ada L"},
		{"neither claim", `{"sub":"sub-1","email":"a@example.com","email_verified":true}`, "", "sso-sub-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			idp.setUserinfo(http.StatusOK, tt.userinfo)
			registry, err := oauth.BuildRegistryFromConfig([]oauth.ProviderConfig{idp.endpointsEntry()}, oidcTestClient())
			if err != nil {
				t.Fatalf("BuildRegistryFromConfig: %v", err)
			}

			info, err := registry.Get("sso").UserInfo(context.Background(), "at-1")
			if err != nil {
				t.Fatalf("UserInfo error = %v, want nil", err)
			}
			if info.Username != tt.want {
				t.Errorf("Username = %q, want %q", info.Username, tt.want)
			}
			if info.ProviderID != "sub-1" || info.Email != "a@example.com" {
				t.Errorf("ProviderID, Email = %q, %q; want sub-1, a@example.com", info.ProviderID, info.Email)
			}

			rec := postCallbackJSON(mountRegistry(registry, openTestDB(t)), oidcCallbackBody)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var resp oidcCallbackResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("parse callback answer: %v", err)
			}
			if resp.User.Username != tt.wantStored {
				t.Errorf("stored username = %q, want %q", resp.User.Username, tt.wantStored)
			}
		})
	}
}

// TestOIDC_RefusedLoginsCreateNoUser verifies the logins an oidc provider's
// answers make the callback refuse, each with its status and message, and
// that none of them creates a user or a key.
func TestOIDC_RefusedLoginsCreateNoUser(t *testing.T) {
	const (
		exchangeFailed = "authorization code exchange failed"
		userinfoFailed = "failed to retrieve user info from provider"
		notVerified    = "email not verified by provider"
	)
	tests := []struct {
		name        string
		set         func(idp *fakeIdP)
		wantStatus  int
		wantMessage string
	}{
		{"token endpoint answers 400", func(idp *fakeIdP) { idp.setToken(http.StatusBadRequest, `{}`) }, http.StatusUnauthorized, exchangeFailed},
		{"token answer carries an error", func(idp *fakeIdP) { idp.setToken(http.StatusOK, `{"error":"invalid_grant"}`) }, http.StatusUnauthorized, exchangeFailed},
		{"token answer has no access token", func(idp *fakeIdP) { idp.setToken(http.StatusOK, `{"token_type":"Bearer"}`) }, http.StatusUnauthorized, exchangeFailed},
		{"userinfo answers 500", func(idp *fakeIdP) { idp.setUserinfo(http.StatusInternalServerError, `{}`) }, http.StatusBadGateway, userinfoFailed},
		{"userinfo is not JSON", func(idp *fakeIdP) { idp.setUserinfo(http.StatusOK, `<html>`) }, http.StatusBadGateway, userinfoFailed},
		{"userinfo without sub", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"email":"a@example.com","email_verified":true}`)
		}, http.StatusBadGateway, userinfoFailed},
		{"sub is empty", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"sub":"","email":"a@example.com","email_verified":true}`)
		}, http.StatusBadGateway, userinfoFailed},
		{"sub is a number", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"sub":42,"email":"a@example.com","email_verified":true}`)
		}, http.StatusBadGateway, userinfoFailed},
		{"userinfo without email", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"sub":"sub-1","email_verified":true}`)
		}, http.StatusBadGateway, userinfoFailed},
		{"email_verified absent", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"sub":"sub-1","email":"a@example.com"}`)
		}, http.StatusBadGateway, notVerified},
		{"email_verified false", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"sub":"sub-1","email":"a@example.com","email_verified":false}`)
		}, http.StatusBadGateway, notVerified},
		{"email_verified is the string true", func(idp *fakeIdP) {
			idp.setUserinfo(http.StatusOK, `{"sub":"sub-1","email":"a@example.com","email_verified":"true"}`)
		}, http.StatusBadGateway, notVerified},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			tt.set(idp)
			e, database := oidcServer(t, idp.endpointsEntry())

			rec := postCallbackJSON(e, oidcCallbackBody)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body: %s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			resp := parseIntegrationError(t, rec.Body.String())
			if resp.Error.Code != tt.wantStatus || resp.Error.Message != tt.wantMessage {
				t.Errorf("error = %d %q, want %d %q", resp.Error.Code, resp.Error.Message, tt.wantStatus, tt.wantMessage)
			}
			if users, keys := countRows(t, database, "users"), countRows(t, database, "api_keys"); users != 0 || keys != 0 {
				t.Errorf("users, api_keys = %d, %d; want 0, 0", users, keys)
			}
		})
	}
}

// TestOIDC_UnverifiedEmailIsAcceptedWhenNotRequired verifies that an entry
// with require_verified_email = false accepts an email whatever the provider
// says of its verification, and still refuses a missing email.
func TestOIDC_UnverifiedEmailIsAcceptedWhenNotRequired(t *testing.T) {
	claims := []struct {
		name  string
		claim string
	}{
		{"absent", ``},
		{"false", `,"email_verified":false`},
		{"the string false", `,"email_verified":"false"`},
		{"true", `,"email_verified":true`},
	}

	for _, c := range claims {
		t.Run("email_verified "+c.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			idp.setUserinfo(http.StatusOK, `{"sub":"sub-1","email":"a@example.com"`+c.claim+`}`)
			entry := idp.endpointsEntry()
			entry.RequireVerifiedEmail = boolPtr(false)
			e, _ := oidcServer(t, entry)

			rec := postCallbackJSON(e, oidcCallbackBody)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var resp oidcCallbackResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("parse callback answer: %v", err)
			}
			if resp.User.Email != "a@example.com" || resp.APIKey.Key == "" {
				t.Errorf("answer = %+v, want the user with the provider's email and a key", resp)
			}
		})
	}

	t.Run("a missing email is refused all the same", func(t *testing.T) {
		idp := newFakeIdP(t)
		idp.setUserinfo(http.StatusOK, `{"sub":"sub-1"}`)
		entry := idp.endpointsEntry()
		entry.RequireVerifiedEmail = boolPtr(false)
		e, database := oidcServer(t, entry)

		rec := postCallbackJSON(e, oidcCallbackBody)
		if rec.Code != http.StatusBadGateway {
			t.Errorf("status = %d, want 502 (body: %s)", rec.Code, rec.Body.String())
		}
		if n := countRows(t, database, "users"); n != 0 {
			t.Errorf("users = %d, want 0", n)
		}
	})
}

// ========================================================================
// Reading the discovery document
// ========================================================================

// githubEntry is a provider entry that needs no discovery document.
var githubEntry = oauth.ProviderConfig{Name: "github", ClientID: "gh-id", ClientSecret: "gh-secret"}

// capturedLog collects the warnings a registry logs.
type capturedLog struct {
	mu       sync.Mutex
	warnings []string
}

func (l *capturedLog) Warnf(format string, args ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

func (l *capturedLog) seen() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.warnings...)
}

// testClock is a clock a test moves by hand.
type testClock struct {
	mu    sync.Mutex
	start time.Time
	now   time.Time
}

func newTestClock() *testClock {
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	return &testClock{start: start, now: start}
}

// Now returns the clock's time.
func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// at sets the clock to its start plus offset.
func (c *testClock) at(offset time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.start.Add(offset)
}

// listProviders sends GET /auth/providers and returns the listed names, the
// entries and the Cache-Control header.
func listProviders(t *testing.T, e *echo.Echo) ([]string, []providerEntry, string) {
	t.Helper()
	rec := getProviders(e)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /auth/providers: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var entries []providerEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatalf("parse providers: %v (body: %s)", err, rec.Body.String())
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names, entries, rec.Header().Get("Cache-Control")
}

// TestOIDC_DiscoveryMakesTheProviderReady verifies that a provider named by
// its issuer gets its endpoints from the discovery document, read once when
// the registry is built, and that an endpoint the entry writes wins.
func TestOIDC_DiscoveryMakesTheProviderReady(t *testing.T) {
	tests := []struct {
		name string
		// entry changes the entry, document the discovery document.
		entry    func(idp *fakeIdP, entry *oauth.ProviderConfig)
		document func(idp *fakeIdP, doc map[string]any)
		// wantAuthorize is the start of the listed authorize_url; "" is
		// the document's authorization endpoint.
		wantAuthorize string
	}{
		{name: "issuer as the document names it"},
		{
			name:  "issuer configured with a trailing slash",
			entry: func(idp *fakeIdP, entry *oauth.ProviderConfig) { entry.Issuer = idp.URL + "/" },
		},
		{
			name:     "document's issuer with a trailing slash",
			document: func(idp *fakeIdP, doc map[string]any) { doc["issuer"] = idp.URL + "/" },
		},
		{
			name: "the entry writes authorize_url itself",
			entry: func(idp *fakeIdP, entry *oauth.ProviderConfig) {
				entry.AuthorizeURL = "https://login.example.com/authorize"
			},
			// The document need not hold an endpoint the entry writes.
			document:      func(idp *fakeIdP, doc map[string]any) { delete(doc, "authorization_endpoint") },
			wantAuthorize: "https://login.example.com/authorize?",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			entry := idp.issuerEntry()
			if tt.entry != nil {
				tt.entry(idp, &entry)
			}
			if tt.document != nil {
				idp.setDiscovery(http.StatusOK, idp.discoveryDocument(func(doc map[string]any) { tt.document(idp, doc) }))
			}
			e, _ := oidcServer(t, entry)

			names, entries, cacheControl := listProviders(t, e)
			if len(names) != 1 || names[0] != "sso" {
				t.Fatalf("listed providers = %v, want [sso]", names)
			}
			wantAuthorize := tt.wantAuthorize
			if wantAuthorize == "" {
				wantAuthorize = idp.URL + "/auth?"
			}
			if !strings.HasPrefix(entries[0].AuthorizeURL, wantAuthorize) {
				t.Errorf("authorize_url = %q, want it to start with %q", entries[0].AuthorizeURL, wantAuthorize)
			}
			if cacheControl != "public, max-age=300" {
				t.Errorf("Cache-Control = %q, want %q", cacheControl, "public, max-age=300")
			}

			// The login runs against the token and userinfo endpoints of
			// the document, and nothing reads the document a second time.
			if rec := postCallbackJSON(e, oidcCallbackBody); rec.Code != http.StatusOK {
				t.Errorf("login: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			listProviders(t, e)
			paths := idp.seenDiscoveryPaths()
			if len(paths) != 1 || paths[0] != "/.well-known/openid-configuration" {
				t.Errorf("discovery document requested with %q, want once at /.well-known/openid-configuration", paths)
			}
		})
	}
}

// TestOIDC_NoDiscoveryWhenAllEndpointsAreWritten verifies that an entry
// with all three URLs is ready at once and that its issuer is never asked.
func TestOIDC_NoDiscoveryWhenAllEndpointsAreWritten(t *testing.T) {
	for _, withIssuer := range []bool{false, true} {
		name := "no issuer"
		if withIssuer {
			name = "with an issuer"
		}
		t.Run(name, func(t *testing.T) {
			idp := newFakeIdP(t)
			// Were the document read, it would be refused.
			idp.setDiscovery(http.StatusInternalServerError, "")
			entry := idp.endpointsEntry()
			if withIssuer {
				entry.Issuer = idp.URL
			}
			e, _ := oidcServer(t, entry)

			names, _, _ := listProviders(t, e)
			if len(names) != 1 || names[0] != "sso" {
				t.Errorf("listed providers = %v, want [sso]", names)
			}
			if rec := postCallbackJSON(e, oidcCallbackBody); rec.Code != http.StatusOK {
				t.Errorf("login: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			if paths := idp.seenDiscoveryPaths(); len(paths) != 0 {
				t.Errorf("the discovery document was requested %d times, want 0", len(paths))
			}
		})
	}
}

// TestOIDC_UnusableDiscoveryDocumentLeavesTheProviderOut verifies that a
// discovery document that cannot be used does not fail the build of the
// registry: the provider is left out, the others are served, and one
// warning names the provider and says which case it was.
func TestOIDC_UnusableDiscoveryDocumentLeavesTheProviderOut(t *testing.T) {
	// Each case's warning carries its own mark and none of the others'.
	marks := []string{"unreachable", "timed out", "status 500", "not JSON", "issuer", "token_endpoint", "userinfo_endpoint"}

	tests := []struct {
		name string
		// arrange prepares the provider and returns what to undo afterwards.
		arrange func(idp *fakeIdP) (undo func())
		mark    string
	}{
		{"the provider is unreachable", func(idp *fakeIdP) func() { idp.Close(); return nil }, "unreachable"},
		{"the provider answers after the timeout", func(idp *fakeIdP) func() { return idp.holdDiscovery() }, "timed out"},
		{"status 500", func(idp *fakeIdP) func() { idp.setDiscovery(http.StatusInternalServerError, ""); return nil }, "status 500"},
		{"the body is not JSON", func(idp *fakeIdP) func() { idp.setDiscovery(http.StatusOK, "not json"); return nil }, "not JSON"},
		{"the document names another issuer", func(idp *fakeIdP) func() {
			idp.setDiscovery(http.StatusOK, idp.discoveryDocument(func(doc map[string]any) { doc["issuer"] = "https://other.example.com" }))
			return nil
		}, "issuer"},
		{"the document has no token endpoint", func(idp *fakeIdP) func() {
			idp.setDiscovery(http.StatusOK, idp.discoveryDocument(func(doc map[string]any) { delete(doc, "token_endpoint") }))
			return nil
		}, "token_endpoint"},
		{"an endpoint over http on another host", func(idp *fakeIdP) func() {
			idp.setDiscovery(http.StatusOK, idp.discoveryDocument(func(doc map[string]any) { doc["userinfo_endpoint"] = "http://sso.example.com/u" }))
			return nil
		}, "userinfo_endpoint"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			if undo := tt.arrange(idp); undo != nil {
				defer undo()
			}
			log := &capturedLog{}

			registry, err := oauth.BuildRegistryFromConfig(
				[]oauth.ProviderConfig{githubEntry, idp.issuerEntry()}, oidcTestClient(),
				oauth.WithLogger(log), oauth.WithDiscoveryTimeout(100*time.Millisecond),
			)
			if err != nil {
				t.Fatalf("BuildRegistryFromConfig error = %v, want nil", err)
			}

			names, _, _ := listProviders(t, mountRegistry(registry, nil))
			if len(names) != 1 || names[0] != "github" {
				t.Errorf("listed providers = %v, want [github]", names)
			}

			warnings := log.seen()
			if len(warnings) != 1 {
				t.Fatalf("warnings = %q, want one", warnings)
			}
			if !strings.Contains(warnings[0], "sso") {
				t.Errorf("warning %q does not name the provider", warnings[0])
			}
			for _, mark := range marks {
				if got, want := strings.Contains(warnings[0], mark), mark == tt.mark; got != want {
					t.Errorf("warning %q contains %q = %v, want %v", warnings[0], mark, got, want)
				}
			}
		})
	}

	t.Run("several providers are read at the same time", func(t *testing.T) {
		const timeout = 300 * time.Millisecond
		var entries []oauth.ProviderConfig
		for _, name := range []string{"one", "two", "three", "four"} {
			idp := newFakeIdP(t)
			defer idp.holdDiscovery()()
			entry := idp.issuerEntry()
			entry.Name = name
			entries = append(entries, entry)
		}

		began := time.Now()
		_, err := oauth.BuildRegistryFromConfig(entries, oidcTestClient(), oauth.WithDiscoveryTimeout(timeout))
		if err != nil {
			t.Fatalf("BuildRegistryFromConfig error = %v, want nil", err)
		}
		if took := time.Since(began); took >= 3*timeout {
			t.Errorf("the build took %v for four providers that time out after %v each, want about one timeout", took, timeout)
		}
	})
}

// TestOIDC_ProvidersLeaveOutAProviderThatIsNotReady verifies that the list
// of providers holds the ready ones only, and that it may not be cached
// while a configured provider is not ready.
func TestOIDC_ProvidersLeaveOutAProviderThatIsNotReady(t *testing.T) {
	t.Run("a provider is not ready", func(t *testing.T) {
		idp := newFakeIdP(t)
		idp.setDiscovery(http.StatusInternalServerError, "")
		e, _ := oidcServer(t, githubEntry, idp.issuerEntry())

		names, _, cacheControl := listProviders(t, e)
		if len(names) != 1 || names[0] != "github" {
			t.Errorf("listed providers = %v, want [github]", names)
		}
		if cacheControl != "no-store" {
			t.Errorf("Cache-Control = %q, want %q", cacheControl, "no-store")
		}
	})

	t.Run("every provider is ready", func(t *testing.T) {
		idp := newFakeIdP(t)
		e, _ := oidcServer(t, githubEntry, idp.issuerEntry())

		names, _, cacheControl := listProviders(t, e)
		if len(names) != 2 || names[0] != "github" || names[1] != "sso" {
			t.Errorf("listed providers = %v, want [github sso]", names)
		}
		if cacheControl != "public, max-age=300" {
			t.Errorf("Cache-Control = %q, want %q", cacheControl, "public, max-age=300")
		}
	})
}

// TestOIDC_CallbackForAProviderThatIsNotReadyIsRefused verifies that a login
// through a configured provider that is not ready answers 503 without a
// call to the provider's token endpoint and without a user, also when the
// request itself read the document again in vain, and that a provider that
// is not configured is still a bad request.
func TestOIDC_CallbackForAProviderThatIsNotReadyIsRefused(t *testing.T) {
	idp := newFakeIdP(t)
	idp.setDiscovery(http.StatusInternalServerError, "")
	clock := newTestClock()
	registry, err := oauth.BuildRegistryFromConfig(
		[]oauth.ProviderConfig{idp.issuerEntry()}, oidcTestClient(), oauth.WithClock(clock.Now),
	)
	if err != nil {
		t.Fatalf("BuildRegistryFromConfig error = %v, want nil", err)
	}
	database := openTestDB(t)
	e := mountRegistry(registry, database)

	refused := func(t *testing.T, wantReads int) {
		t.Helper()
		rec := postCallbackJSON(e, oidcCallbackBody)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (body: %s)", rec.Code, rec.Body.String())
		}
		resp := parseIntegrationError(t, rec.Body.String())
		if resp.Error.Code != http.StatusServiceUnavailable || resp.Error.Message != "provider unavailable: sso" {
			t.Errorf("error = %d %q, want 503 %q", resp.Error.Code, resp.Error.Message, "provider unavailable: sso")
		}
		if n := countRows(t, database, "users"); n != 0 {
			t.Errorf("users = %d, want 0", n)
		}
		if n := len(idp.seenTokenRequests()); n != 0 {
			t.Errorf("the token endpoint received %d requests, want 0", n)
		}
		if n := len(idp.seenDiscoveryPaths()); n != wantReads {
			t.Errorf("the discovery document was requested %d times, want %d", n, wantReads)
		}
	}

	t.Run("without a read", func(t *testing.T) { refused(t, 1) })

	t.Run("after a read the request started", func(t *testing.T) {
		clock.at(31 * time.Second)
		refused(t, 2)
	})

	t.Run("a redirect address that is not allowed is not looked at", func(t *testing.T) {
		rec := postCallbackJSON(e, `{"provider":"sso","code":"c","redirect_uri":"https://evil.example.com/callback"}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("a provider that is not configured", func(t *testing.T) {
		rec := postCallbackJSON(e, `{"provider":"nope","code":"c","redirect_uri":"http://127.0.0.1:5000/callback"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
		if resp := parseIntegrationError(t, rec.Body.String()); resp.Error.Message != "unknown provider: nope" {
			t.Errorf("message = %q, want %q", resp.Error.Message, "unknown provider: nope")
		}
	})
}

// TestOIDC_DiscoveryIsReadAgainAfterThirtySeconds verifies when a provider
// that is not ready has its document read again: by a request that lists
// the providers or names it, 30 s or more after the start of its last
// read, and never again once a document was accepted. A request inside
// that time, or while a read is running, reads nothing.
func TestOIDC_DiscoveryIsReadAgainAfterThirtySeconds(t *testing.T) {
	// down builds a registry whose provider failed its first read.
	down := func(t *testing.T) (*fakeIdP, *testClock, *echo.Echo) {
		t.Helper()
		idp := newFakeIdP(t)
		idp.setDiscovery(http.StatusInternalServerError, "")
		clock := newTestClock()
		registry, err := oauth.BuildRegistryFromConfig(
			[]oauth.ProviderConfig{idp.issuerEntry()}, oidcTestClient(), oauth.WithClock(clock.Now),
		)
		if err != nil {
			t.Fatalf("BuildRegistryFromConfig error = %v, want nil", err)
		}
		return idp, clock, mountRegistry(registry, openTestDB(t))
	}
	reads := func(idp *fakeIdP) int { return len(idp.seenDiscoveryPaths()) }

	t.Run("a request for the list reads it", func(t *testing.T) {
		idp, clock, e := down(t)

		clock.at(5 * time.Second)
		if names, _, _ := listProviders(t, e); len(names) != 0 || reads(idp) != 1 {
			t.Fatalf("at 5 s: listed %v after %d reads, want none after 1", names, reads(idp))
		}

		idp.setDiscovery(http.StatusOK, "")

		clock.at(29 * time.Second)
		if names, _, _ := listProviders(t, e); len(names) != 0 || reads(idp) != 1 {
			t.Fatalf("at 29 s: listed %v after %d reads, want none after 1", names, reads(idp))
		}
		if rec := postCallbackJSON(e, oidcCallbackBody); rec.Code != http.StatusServiceUnavailable || reads(idp) != 1 {
			t.Fatalf("at 29 s: callback status = %d after %d reads, want 503 after 1", rec.Code, reads(idp))
		}

		clock.at(31 * time.Second)
		names, _, cacheControl := listProviders(t, e)
		if len(names) != 1 || names[0] != "sso" || reads(idp) != 2 {
			t.Fatalf("at 31 s: listed %v after %d reads, want [sso] after 2", names, reads(idp))
		}
		if cacheControl != "public, max-age=300" {
			t.Errorf("at 31 s: Cache-Control = %q, want %q", cacheControl, "public, max-age=300")
		}
		if rec := postCallbackJSON(e, oidcCallbackBody); rec.Code != http.StatusOK {
			t.Errorf("login: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}

		for _, offset := range []time.Duration{120 * time.Second, 600 * time.Second} {
			clock.at(offset)
			listProviders(t, e)
			postCallbackJSON(e, oidcCallbackBody)
			if reads(idp) != 2 {
				t.Errorf("at %v: %d reads, want 2", offset, reads(idp))
			}
		}
	})

	t.Run("a login through the provider reads it", func(t *testing.T) {
		idp, clock, e := down(t)
		idp.setDiscovery(http.StatusOK, "")

		clock.at(31 * time.Second)
		rec := postCallbackJSON(e, oidcCallbackBody)
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if reads(idp) != 2 {
			t.Errorf("%d reads, want 2", reads(idp))
		}
	})

	t.Run("a failed read starts the 30 s again", func(t *testing.T) {
		idp, clock, e := down(t)

		clock.at(40 * time.Second)
		listProviders(t, e) // read 2 fails
		idp.setDiscovery(http.StatusOK, "")

		clock.at(65 * time.Second)
		if names, _, _ := listProviders(t, e); len(names) != 0 || reads(idp) != 2 {
			t.Errorf("at 65 s: listed %v after %d reads, want none after 2", names, reads(idp))
		}
		clock.at(70 * time.Second)
		if names, _, _ := listProviders(t, e); len(names) != 1 || reads(idp) != 3 {
			t.Errorf("at 70 s: listed %v after %d reads, want [sso] after 3", names, reads(idp))
		}
	})

	t.Run("a request during a read does not start a second one", func(t *testing.T) {
		idp, clock, e := down(t)
		for len(idp.discoveryEntered) > 0 {
			<-idp.discoveryEntered
		}
		release := idp.holdDiscovery()
		defer release()
		idp.setDiscovery(http.StatusOK, "")
		clock.at(31 * time.Second)

		// The first request starts read 2 and waits for it.
		first := make(chan []string, 1)
		go func() {
			var entries []providerEntry
			_ = json.Unmarshal(getProviders(e).Body.Bytes(), &entries)
			names := []string{}
			for _, entry := range entries {
				names = append(names, entry.Name)
			}
			first <- names
		}()
		select {
		case <-idp.discoveryEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("the first request did not read the discovery document")
		}

		// Meanwhile the provider is not ready and nothing more is read.
		if rec := postCallbackJSON(e, oidcCallbackBody); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("callback during the read: status = %d, want 503", rec.Code)
		}
		if names, _, _ := listProviders(t, e); len(names) != 0 {
			t.Errorf("list during the read = %v, want none", names)
		}
		if reads(idp) != 2 {
			t.Errorf("%d reads during the read, want 2", reads(idp))
		}

		release()
		select {
		case names := <-first:
			if len(names) != 1 || names[0] != "sso" {
				t.Errorf("the request that read the document listed %v, want [sso]", names)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the first request did not return")
		}
	})
}
