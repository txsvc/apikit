package oauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	}
	mux := http.NewServeMux()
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
