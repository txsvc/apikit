package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	apikit "github.com/txsvc/apikit"
	"github.com/txsvc/apikit/internal/cli"
)

// ===========================================================================
// Smoke tests for admin command wiring verification (task group 12).
//
// These tests verify the full end-to-end paths described in the spec:
// TS-14-SMOKE-1 through TS-14-SMOKE-7, plus a NewAdminCmd registration test.
// ===========================================================================

// ---------------------------------------------------------------------------
// TS-14-SMOKE-1: Successful admin users list: loadConfig reads config,
// newClient constructs client, ListUsers called with IncludeBlocked:false,
// JSON array printed to stdout, exits 0.
// Execution path: 14-PATH-1
// Requirements: 14-REQ-2.1
// ---------------------------------------------------------------------------

func TestSMOKE1_AdminUsersListSuccess(t *testing.T) {
	mock := &mockAdminUsersClient{
		listUsersResult: []*apikit.User{
			{ID: "u1", Username: "alice"},
			{ID: "u2", Username: "bob"},
		},
	}

	stdout, err := executeAdminCmdWithClient(makeUsersRunner(mock), "users", "list")

	// Exit code 0.
	if err != nil {
		t.Fatalf("expected nil error (exit 0), got: %v", err)
	}

	// stdout is a valid JSON array of user objects.
	if !json.Valid([]byte(stdout)) {
		t.Fatalf("stdout is not valid JSON: %q", stdout)
	}

	// ListUsers called with IncludeBlocked==false.
	if !mock.listUsersCalled {
		t.Fatal("ListUsers was not called")
	}
	if mock.listUsersOpts == nil {
		t.Fatal("ListUsers opts is nil")
	}
	if mock.listUsersOpts.IncludeBlocked {
		t.Error("ListUsers called with IncludeBlocked=true, want false")
	}

	// Parse the output and verify we got the users back.
	var users []map[string]any
	if err := json.Unmarshal([]byte(stdout), &users); err != nil {
		t.Fatalf("failed to parse JSON array: %v", err)
	}
	if len(users) != 2 {
		t.Errorf("expected 2 users, got %d", len(users))
	}
}

// ---------------------------------------------------------------------------
// TS-14-SMOKE-2: API error path: admin users show with non-existent id
// returns 404 APIError, handleError prints error envelope to stdout, exits 1.
// Execution path: 14-PATH-2
// Requirements: 14-REQ-2.2
// ---------------------------------------------------------------------------

func TestSMOKE2_AdminUsersShow404Error(t *testing.T) {
	mock := &mockAdminUsersClient{
		getUserErr: &apikit.APIError{Code: 404, Message: "user not found"},
	}

	stdout, err := executeAdminCmdWithClient(makeUsersRunner(mock), "users", "show", "abc-nonexistent-id")

	// Exit code 1 (API error).
	if err == nil {
		t.Fatal("expected non-nil error for API error response")
	}

	// stdout contains the error envelope.
	var env errorEnvelope
	if jsonErr := json.Unmarshal([]byte(stdout), &env); jsonErr != nil {
		t.Fatalf("failed to parse error envelope: %v\nstdout: %q", jsonErr, stdout)
	}
	if env.Error.Code != 404 {
		t.Errorf("error code = %d, want 404", env.Error.Code)
	}
	if env.Error.Message != "user not found" {
		t.Errorf("error message = %q, want %q", env.Error.Message, "user not found")
	}
}

// ---------------------------------------------------------------------------
// TS-14-SMOKE-3: Client validation error: admin users create with missing
// --provider-id flag prints missing-flag error envelope to stdout, exits 2,
// SDK not called.
// Execution path: 14-PATH-3
// Requirements: 14-REQ-3.2
// ---------------------------------------------------------------------------

func TestSMOKE3_AdminUsersCreateMissingProviderID(t *testing.T) {
	mock := &mockAdminUsersClient{}

	stdout, err := executeAdminCmdWithClient(makeUsersRunner(mock),
		"users", "create",
		"--username", "alice",
		"--email", "alice@example.com",
		"--provider", "github",
		// --provider-id is intentionally missing
	)

	// Expect error (exit code 2 for client errors).
	if err == nil {
		t.Fatal("expected non-nil error for missing flag")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}

	// stdout contains the error envelope with the missing-flag message.
	var env errorEnvelope
	if jsonErr := json.Unmarshal([]byte(stdout), &env); jsonErr != nil {
		t.Fatalf("failed to parse error envelope: %v\nstdout: %q", jsonErr, stdout)
	}
	if env.Error.Code != 0 {
		t.Errorf("error code = %d, want 0", env.Error.Code)
	}
	if env.Error.Message != "missing required flag: --provider-id" {
		t.Errorf("error message = %q, want %q", env.Error.Message, "missing required flag: --provider-id")
	}

	// CreateUser SDK method must never have been called.
	if mock.createUserCalled {
		t.Error("CreateUser was called; expected SDK method NOT to be called for missing flag")
	}
}

// ---------------------------------------------------------------------------
// TS-14-SMOKE-4: Void-response path: admin orgs delete calls DeleteOrg,
// receives nil error, prints '{}' to stdout, exits 0.
// Execution path: 14-PATH-4
// Requirements: 14-REQ-15.1, 14-REQ-25.2
// ---------------------------------------------------------------------------

func TestSMOKE4_AdminOrgsDeleteVoidResponse(t *testing.T) {
	mock := &mockAdminOrgsClient{
		deleteOrgErr: nil, // success
	}

	stdout, err := executeAdminCmdWithClient(makeOrgsRunner(mock), "orgs", "delete", "org-uuid-123")

	// Exit code 0.
	if err != nil {
		t.Fatalf("expected nil error (exit 0), got: %v", err)
	}

	// DeleteOrg called with correct ID.
	if !mock.deleteOrgCalled {
		t.Fatal("DeleteOrg was not called")
	}
	if mock.deleteOrgID != "org-uuid-123" {
		t.Errorf("DeleteOrg ID = %q, want %q", mock.deleteOrgID, "org-uuid-123")
	}

	// stdout is '{}'.
	trimmed := strings.TrimSpace(stdout)
	if trimmed != "{}" {
		t.Errorf("stdout = %q, want %q", trimmed, "{}")
	}
}

// ---------------------------------------------------------------------------
// TS-14-SMOKE-5: Empty-patch warning path: admin orgs update with no flags
// emits warnf warning to stderr, calls UpdateOrg with nil fields, prints
// org JSON, exits 0.
// Execution path: 14-PATH-5
// Requirements: 14-REQ-14.2
// ---------------------------------------------------------------------------

func TestSMOKE5_AdminOrgsUpdateEmptyPatch(t *testing.T) {
	mock := &mockAdminOrgsClient{
		updateOrgResult: &apikit.Organization{ID: "org-uuid-456"},
	}

	// Need to capture stderr separately, so build the command manually.
	cmd := cli.NewAdminCmd()
	stdoutBuf := new(bytes.Buffer)
	stderrBuf := new(bytes.Buffer)
	cmd.SetOut(stdoutBuf)
	cmd.SetErr(stderrBuf)
	cmd.SetArgs([]string{"orgs", "update", "org-uuid-456"})

	ctx := cli.ContextWithClient(context.Background(), makeOrgsRunner(mock))
	cmd.SetContext(ctx)

	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	silenceSubcommands(cmd)

	err := cmd.Execute()

	// Exit code 0.
	if err != nil {
		t.Fatalf("expected nil error (exit 0), got: %v", err)
	}

	stdout := stdoutBuf.String()
	stderr := stderrBuf.String()

	// stderr contains the warnf warning.
	if !strings.Contains(stderr, "no fields specified for update") {
		t.Errorf("stderr = %q, want it to contain %q", stderr, "no fields specified for update")
	}

	// UpdateOrg called with both fields nil (empty patch).
	if !mock.updateOrgCalled {
		t.Fatal("UpdateOrg was not called")
	}
	if mock.updateOrgReq == nil {
		t.Fatal("UpdateOrg request is nil")
	}
	if mock.updateOrgReq.Name != nil {
		t.Errorf("req.Name = %v, want nil", mock.updateOrgReq.Name)
	}
	if mock.updateOrgReq.URL != nil {
		t.Errorf("req.URL = %v, want nil", mock.updateOrgReq.URL)
	}

	// stdout is valid JSON (the org object).
	if !json.Valid([]byte(stdout)) {
		t.Errorf("stdout is not valid JSON: %q", stdout)
	}
}

// ---------------------------------------------------------------------------
// TS-14-SMOKE-6: Network failure path: admin keys list encounters TCP
// connection failure, handleError prints code-0 error envelope to stdout,
// exits 2.
// Execution path: 14-PATH-6
// Requirements: 14-REQ-2.3
// ---------------------------------------------------------------------------

func TestSMOKE6_AdminKeysListNetworkError(t *testing.T) {
	mock := &mockAdminKeysClient{
		listKeysErr: errors.New("connection refused"),
	}

	stdout, err := executeAdminCmdWithClient(makeKeysRunner(mock), "keys", "list", "user-uuid-789")

	// Expect error (exit code 2 for non-API errors).
	if err == nil {
		t.Fatal("expected non-nil error for network failure")
	}

	// stdout contains the error envelope with code 0.
	var env errorEnvelope
	if jsonErr := json.Unmarshal([]byte(stdout), &env); jsonErr != nil {
		t.Fatalf("failed to parse error envelope: %v\nstdout: %q", jsonErr, stdout)
	}
	if env.Error.Code != 0 {
		t.Errorf("error code = %d, want 0", env.Error.Code)
	}
	if env.Error.Message != "connection refused" {
		t.Errorf("error message = %q, want %q", env.Error.Message, "connection refused")
	}
}

// ---------------------------------------------------------------------------
// TS-14-SMOKE-7: Full agent-discovery-then-create flow: agent parses
// help --json, constructs admin users create command, executes it,
// receives user JSON on stdout.
// Execution path: 14-PATH-7
// Requirements: 14-REQ-2.1, 14-REQ-27.1
// ---------------------------------------------------------------------------

func TestSMOKE7_AgentDiscoveryThenCreate(t *testing.T) {
	// Step 1: Verify the admin users create command is registered with
	// correct annotations (method, path, auth).
	adminCmd := cli.NewAdminCmd()
	var createCmd *cobra.Command
	for _, sub := range adminCmd.Commands() {
		if sub.Name() == "users" {
			for _, usub := range sub.Commands() {
				if usub.Name() == "create" {
					createCmd = usub
					break
				}
			}
			break
		}
	}
	if createCmd == nil {
		t.Fatal("admin users create command not found in command tree")
	}

	// Check annotations.
	if createCmd.Annotations["method"] != "POST" {
		t.Errorf("method annotation = %q, want %q", createCmd.Annotations["method"], "POST")
	}
	if createCmd.Annotations["path"] != "/users" {
		t.Errorf("path annotation = %q, want %q", createCmd.Annotations["path"], "/users")
	}
	if createCmd.Annotations["auth"] != "admin" {
		t.Errorf("auth annotation = %q, want %q", createCmd.Annotations["auth"], "admin")
	}

	// Step 2: Execute admin users create with all required flags.
	mock := &mockAdminUsersClient{
		createUserResult: &apikit.User{ID: "new-id", Username: "bot"},
	}

	stdout, err := executeAdminCmdWithClient(makeUsersRunner(mock),
		"users", "create",
		"--username", "bot",
		"--email", "bot@ci.example.com",
		"--provider", "local",
		"--provider-id", "bot-001",
	)

	// Exit code 0.
	if err != nil {
		t.Fatalf("expected nil error (exit 0), got: %v", err)
	}

	// CreateUser called with correct request.
	if !mock.createUserCalled {
		t.Fatal("CreateUser was not called")
	}
	if mock.createUserReq == nil {
		t.Fatal("CreateUser request is nil")
	}
	if mock.createUserReq.Username != "bot" {
		t.Errorf("req.Username = %q, want %q", mock.createUserReq.Username, "bot")
	}
	if mock.createUserReq.Email != "bot@ci.example.com" {
		t.Errorf("req.Email = %q, want %q", mock.createUserReq.Email, "bot@ci.example.com")
	}
	if mock.createUserReq.Provider != "local" {
		t.Errorf("req.Provider = %q, want %q", mock.createUserReq.Provider, "local")
	}
	if mock.createUserReq.ProviderID != "bot-001" {
		t.Errorf("req.ProviderID = %q, want %q", mock.createUserReq.ProviderID, "bot-001")
	}

	// stdout is valid user JSON with username='bot'.
	if !json.Valid([]byte(stdout)) {
		t.Fatalf("stdout is not valid JSON: %q", stdout)
	}
	var user map[string]any
	if jsonErr := json.Unmarshal([]byte(stdout), &user); jsonErr != nil {
		t.Fatalf("failed to parse user JSON: %v", jsonErr)
	}
	if user["username"] != "bot" {
		t.Errorf("username = %v, want %q", user["username"], "bot")
	}
}

// ---------------------------------------------------------------------------
// TestSMOKE_NewAdminCmdRegistration: Verify NewAdminCmd() wiring.
// Requirement: 14-REQ-1.6
// ---------------------------------------------------------------------------

func TestSMOKE_NewAdminCmdRegistration(t *testing.T) {
	// Verify NewAdminCmd returns a valid command with Use="admin".
	cmd := cli.NewAdminCmd()
	if cmd == nil {
		t.Fatal("NewAdminCmd() returned nil")
	}
	if cmd.Use != "admin" {
		t.Errorf("Use = %q, want %q", cmd.Use, "admin")
	}

	// Verify the command has subcommands (users, orgs, keys, tokens).
	if !cmd.HasSubCommands() {
		t.Fatal("admin command has no subcommands")
	}

	expected := map[string]bool{"users": false, "orgs": false, "keys": false, "tokens": false}
	for _, sub := range cmd.Commands() {
		if _, ok := expected[sub.Name()]; ok {
			expected[sub.Name()] = true
		}
	}
	for name, found := range expected {
		if !found {
			t.Errorf("subcommand %q not found", name)
		}
	}

	// Verify admin command has no RunE (parent-only, prints help).
	if cmd.RunE != nil {
		t.Error("admin command has RunE set; expected nil (help-only)")
	}
}

// ---------------------------------------------------------------------------
// A login through an OpenID Connect provider, from the server's
// configuration file to the user the CLI shows
// ---------------------------------------------------------------------------

// smokeIdentityProvider plays an OpenID Connect provider for one person: it
// serves its discovery document, hands out one code, exchanges that code for
// one access token and answers the person's claims for that token.
type smokeIdentityProvider struct {
	*httptest.Server
	mu        sync.Mutex
	discovery int
	exchanges int
}

const (
	smokeClientID     = "fleet-cli"
	smokeClientSecret = "s3cret"
	smokeCode         = "code-1"
	smokeAccessToken  = "at-1"
	smokeSubject      = "f3a1c9d2-0000-4000-8000-000000000001"
)

func newSmokeIdentityProvider(t *testing.T) *smokeIdentityProvider {
	t.Helper()
	idp := &smokeIdentityProvider{}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		idp.mu.Lock()
		idp.discovery++
		idp.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 idp.URL,
			"authorization_endpoint": idp.URL + "/protocol/openid-connect/auth",
			"token_endpoint":         idp.URL + "/protocol/openid-connect/token",
			"userinfo_endpoint":      idp.URL + "/protocol/openid-connect/userinfo",
		})
	})
	mux.HandleFunc("/protocol/openid-connect/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		idp.mu.Lock()
		idp.exchanges++
		idp.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("code") != smokeCode || r.PostForm.Get("client_id") != smokeClientID ||
			r.PostForm.Get("client_secret") != smokeClientSecret {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"` + smokeAccessToken + `","token_type":"Bearer"}`))
	})
	mux.HandleFunc("/protocol/openid-connect/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+smokeAccessToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":                smokeSubject,
			"email":              "ada@example.com",
			"email_verified":     true,
			"preferred_username": "ada",
		})
	})
	idp.Server = httptest.NewServer(mux)
	t.Cleanup(idp.Close)
	return idp
}

// authenticate plays the person's browser at the provider: for an
// authorization URL of this provider's client it redirects to the redirect
// address with the code and the state, as the provider does after the
// person logged in.
func (idp *smokeIdentityProvider) authenticate(authURL string) error {
	u, err := url.Parse(authURL)
	if err != nil {
		return err
	}
	q := u.Query()
	if got := u.Scheme + "://" + u.Host + u.Path; got != idp.URL+"/protocol/openid-connect/auth" {
		return fmt.Errorf("the browser was sent to %s, not to the provider's authorization endpoint", got)
	}
	if q.Get("client_id") != smokeClientID || q.Get("response_type") != "code" {
		return fmt.Errorf("authorization URL %s does not ask for a code for the client", authURL)
	}
	redirect := q.Get("redirect_uri") + "?code=" + smokeCode + "&state=" + url.QueryEscape(q.Get("state"))
	go func() {
		resp, err := http.Get(redirect)
		if err == nil {
			resp.Body.Close()
		}
	}()
	return nil
}

// TestSmoke_LoginThroughAnOpenIDConnectProvider runs the whole way of a
// person who logs in through the organisation's provider: the server loads
// its configuration from disk with one provider entry that names the issuer,
// reads the discovery document, and akc login, with no --provider, goes
// through that provider and stores the key. akc user show then prints the
// user the login created.
func TestSmoke_LoginThroughAnOpenIDConnectProvider(t *testing.T) {
	idp := newSmokeIdentityProvider(t)

	// The server: its configuration on disk, a database, the handlers.
	serverConfigDir := t.TempDir()
	serverConfig := fmt.Sprintf("[[oauth.providers]]\ntype = \"oidc\"\nname = \"keycloak\"\nissuer = %q\nclient_id = %q\nclient_secret = %q\n",
		idp.URL, smokeClientID, smokeClientSecret)
	if err := os.WriteFile(filepath.Join(serverConfigDir, "config.toml"), []byte(serverConfig), 0o600); err != nil {
		t.Fatalf("write the server's config.toml: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", serverConfigDir)
	cfg, err := apikit.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	database, err := apikit.OpenDatabase(filepath.Join(t.TempDir(), "smoke.db"))
	if err != nil {
		t.Fatalf("OpenDatabase: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	srv := apikit.NewServer(cfg, nil)
	if err := srv.MountHandlers(database); err != nil {
		t.Fatalf("MountHandlers: %v", err)
	}
	ts := httptest.NewServer(srv.Echo())
	t.Cleanup(ts.Close)

	// The CLI: its own config directory, and the provider in place of the
	// browser.
	savedPrefix := cli.TokenPrefix
	cli.TokenPrefix = "oidcsmoke"
	t.Cleanup(func() { cli.TokenPrefix = savedPrefix })
	cliConfigDir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OIDCSMOKE_CONFIG_DIR", cliConfigDir)
	for _, name := range []string{"ENDPOINT_URL", "API_KEY", "USER_ID", "CA_FILE"} {
		t.Setenv(name, "")
		t.Setenv("OIDCSMOKE_"+name, "")
	}
	t.Cleanup(cli.SetLoginBrowserOpener(idp.authenticate))

	run := func(args ...string) (string, error) {
		root := apikit.RootCommand()
		root.AddCommand(apikit.LoginCmd(), apikit.UserCmd())
		root.SilenceUsage = true
		root.SilenceErrors = true
		var stdout, stderr bytes.Buffer
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		root.SetArgs(args)
		err := root.Execute()
		return stdout.String(), err
	}

	// akc login, with no --provider: the server lists one provider.
	if _, err := run("login", "--endpoint-url", ts.URL); err != nil {
		t.Fatalf("login error = %v, want nil", err)
	}

	stored, err := cli.LoadConfig(cliConfigDir)
	if err != nil {
		t.Fatalf("load the CLI's config.toml: %v", err)
	}
	if stored.EndpointURL != ts.URL || stored.UserID == "" || stored.APIKey == "" {
		t.Errorf("config.toml holds endpoint %q, user id %q and an API key of %d characters; want %q, a user id and a key",
			stored.EndpointURL, stored.UserID, len(stored.APIKey), ts.URL)
	}

	// akc user show, with the stored key.
	out, err := run("user", "show")
	if err != nil {
		t.Fatalf("user show error = %v, want nil (output: %s)", err, out)
	}
	var user struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		Provider   string `json:"provider"`
		ProviderID string `json:"provider_id"`
	}
	if err := json.Unmarshal([]byte(out), &user); err != nil {
		t.Fatalf("user show printed no user: %v (output: %s)", err, out)
	}
	if user.Provider != "keycloak" || user.ProviderID != smokeSubject || user.Username != "ada" {
		t.Errorf("user = %+v, want provider keycloak, provider_id %s, username ada", user, smokeSubject)
	}
	if user.ID != stored.UserID {
		t.Errorf("user show printed user %q, config.toml holds %q", user.ID, stored.UserID)
	}

	var users int
	if err := database.SqlDB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if users != 1 {
		t.Errorf("users = %d, want 1", users)
	}

	idp.mu.Lock()
	defer idp.mu.Unlock()
	if idp.discovery != 1 || idp.exchanges != 1 {
		t.Errorf("the provider served its discovery document %d times and %d code exchanges, want 1 and 1", idp.discovery, idp.exchanges)
	}
}
