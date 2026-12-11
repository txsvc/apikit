package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Test helpers for spec 15 user/keys/tokens command tests.
//
// These tests use package cli (internal) for access to unexported types
// like CLIConfig. The pattern follows login_test.go from group 2.
// ---------------------------------------------------------------------------

// errorEnvelopeSpec15 is the JSON error envelope structure for parsing test output.
// Defined here (not in admin_*_test.go) because those are in package cli_test.
type errorEnvelopeSpec15 struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// executeUserCmd constructs the user command tree from NewUserCmd, sets the
// provided args, captures stdout and stderr, and executes. Returns stdout,
// stderr, and the error from Execute.
// Used for tests that do NOT inject a client (e.g., missing-API-key tests).
func executeUserCmd(args ...string) (stdout, stderr string, err error) {
	cmd := NewUserCmd()
	stdoutBuf := new(bytes.Buffer)
	stderrBuf := new(bytes.Buffer)
	cmd.SetOut(stdoutBuf)
	cmd.SetErr(stderrBuf)
	cmd.SetArgs(args)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	err = cmd.Execute()
	return stdoutBuf.String(), stderrBuf.String(), err
}

// executeUserCmdWithClient is like executeUserCmd but injects a *CmdClient
// into the command's context via ContextWithClient. Used for happy-path
// and integration tests that need an authenticated client.
func executeUserCmdWithClient(client *CmdClient, args ...string) (stdout, stderr string, err error) {
	cmd := NewUserCmd()
	stdoutBuf := new(bytes.Buffer)
	stderrBuf := new(bytes.Buffer)
	cmd.SetOut(stdoutBuf)
	cmd.SetErr(stderrBuf)
	cmd.SetArgs(args)
	if client != nil {
		ctx := ContextWithClient(context.Background(), client)
		cmd.SetContext(ctx)
	}
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	err = cmd.Execute()
	return stdoutBuf.String(), stderrBuf.String(), err
}

// ===========================================================================
// Subtask 3.1: User show and user update integration tests
// ===========================================================================

// ---------------------------------------------------------------------------
// TS-15-21: Verify that user show constructs an authenticated client, calls
// GetUser, and prints response.Data as indented JSON to stdout.
// Requirement: 15-REQ-3.1
// ---------------------------------------------------------------------------

func TestUserShow_HappyPath(t *testing.T) {
	var requestCount int32

	// Mock server: GET /api/v1/user returns a User JSON object.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requestCount, 1)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/user") && r.Method == http.MethodGet {
			resp := map[string]any{
				"id":        "user-abc",
				"username":  "alice",
				"email":     "alice@example.com",
				"full_name": "Alice Wonderland",
				"status":    "active",
				"role":      "user",
			}
			respJSON, _ := json.Marshal(resp)
			w.Write(respJSON)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := &CmdClient{
		endpointURL: server.URL,
		apiKey:      "ak_keyid_secret",
	}
	stdout, _, err := executeUserCmdWithClient(client, "show")

	// Exit code must be 0.
	if err != nil {
		t.Errorf("user show returned error: %v, want nil (exit 0)", err)
	}

	// stdout must contain valid indented JSON.
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("stdout is empty; expected User JSON output")
	}

	if !json.Valid([]byte(stdout)) {
		t.Fatalf("stdout is not valid JSON: %s", stdout)
	}

	// Verify two-space indentation pattern.
	if !strings.Contains(stdout, "  ") {
		t.Error("stdout does not contain two-space indentation")
	}

	// Verify the user data is present.
	var userJSON map[string]any
	if err := json.Unmarshal([]byte(stdout), &userJSON); err != nil {
		t.Fatalf("failed to parse stdout as JSON: %v", err)
	}

	// Verify the mock server received the request.
	if count := atomic.LoadInt32(&requestCount); count == 0 {
		t.Error("mock server received 0 requests; expected GET /user call")
	}
}

// ---------------------------------------------------------------------------
// TS-15-22: Verify that user show exits with code 2 and the missing API key
// error JSON when api_key is absent, without making any network request.
// Requirement: 15-REQ-3.2
// ---------------------------------------------------------------------------

func TestUserShow_MissingAPIKey(t *testing.T) {
	var requestCount int32

	// Mock server that records request counts.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requestCount, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	stdout, _, err := executeUserCmd("show")

	// Must exit with code 2 (non-nil error).
	if err == nil {
		t.Fatal("user show with no api_key returned nil error, want exit code 2")
	}

	// stdout must contain the missing API key error envelope.
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("stdout is empty; expected error envelope JSON")
	}

	var env errorEnvelopeSpec15
	if jsonErr := json.Unmarshal([]byte(stdout), &env); jsonErr != nil {
		t.Fatalf("stdout is not valid JSON error envelope: %v\nstdout: %s", jsonErr, stdout)
	}
	if env.Error.Code != 2 {
		t.Errorf("error envelope code = %d, want 2", env.Error.Code)
	}
	if !strings.Contains(env.Error.Message, "no API key configured") {
		t.Errorf("error envelope message = %q, want to contain %q",
			env.Error.Message, "no API key configured")
	}

	// Mock server must receive zero requests.
	if count := atomic.LoadInt32(&requestCount); count != 0 {
		t.Errorf("mock server received %d requests, want 0 (no network request)", count)
	}
}

// ---------------------------------------------------------------------------
// TS-15-23: Verify that user update calls UpdateUser with the provided
// --full-name value and prints the updated User as indented JSON to stdout.
// Requirement: 15-REQ-4.1
// ---------------------------------------------------------------------------

func TestUserUpdate_HappyPath(t *testing.T) {
	var capturedBody map[string]any

	// Mock server: PATCH /api/v1/user captures request body and returns updated User.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/user") && r.Method == http.MethodPatch {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &capturedBody)

			resp := map[string]any{
				"id":        "user-abc",
				"username":  "alice",
				"email":     "alice@example.com",
				"full_name": "Alice Smith",
				"status":    "active",
				"role":      "user",
			}
			respJSON, _ := json.Marshal(resp)
			w.Write(respJSON)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := &CmdClient{
		endpointURL: server.URL,
		apiKey:      "ak_k_s",
	}
	stdout, _, err := executeUserCmdWithClient(client, "update", "--full-name", "Alice Smith")

	// Exit code must be 0.
	if err != nil {
		t.Errorf("user update returned error: %v, want nil (exit 0)", err)
	}

	// Mock server must have received the PATCH with full_name.
	if capturedBody == nil {
		t.Fatal("mock server did not receive PATCH request body")
	}
	if capturedBody["full_name"] != "Alice Smith" {
		t.Errorf("captured full_name = %v, want %q", capturedBody["full_name"], "Alice Smith")
	}

	// stdout must contain the updated user JSON.
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("stdout is empty; expected updated User JSON")
	}

	var userJSON map[string]any
	if err := json.Unmarshal([]byte(stdout), &userJSON); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\nstdout: %s", err, stdout)
	}
	if userJSON["full_name"] != "Alice Smith" {
		t.Errorf("stdout user full_name = %v, want %q", userJSON["full_name"], "Alice Smith")
	}
}

// ---------------------------------------------------------------------------
// TS-15-24: Verify that a 422 server error from user update surfaces as
// exit code 1 with the server's error envelope JSON to stdout.
// Requirement: 15-REQ-4.2
// ---------------------------------------------------------------------------

func TestUserUpdate_ServerError422(t *testing.T) {
	// Mock server returns HTTP 422 with error envelope.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"error":{"code":422,"message":"full_name cannot be empty"}}`))
	}))
	defer server.Close()

	client := &CmdClient{
		endpointURL: server.URL,
		apiKey:      "ak_k_s",
	}
	stdout, _, err := executeUserCmdWithClient(client, "update", "--full-name", "")

	// Must exit with code 1 (API error).
	if err == nil {
		t.Fatal("user update with 422 response returned nil error, want exit code 1")
	}

	// stdout must contain server's error envelope.
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("stdout is empty; expected server error envelope JSON")
	}

	var env errorEnvelopeSpec15
	if jsonErr := json.Unmarshal([]byte(stdout), &env); jsonErr != nil {
		t.Fatalf("stdout is not valid JSON: %v\nstdout: %s", jsonErr, stdout)
	}
	if env.Error.Code == 0 {
		t.Error("error envelope code is 0; want server error code (422)")
	}
}

// ===========================================================================
// Subtask 3.6: JSON output formatting and API error propagation tests
// ===========================================================================

// ---------------------------------------------------------------------------
// TS-15-46: Verify that all commands format successful output using
// json.MarshalIndent with two-space indentation and no HTML escaping.
// Requirement: 15-REQ-20.1
// ---------------------------------------------------------------------------

func TestUserShow_NoHTMLEscaping(t *testing.T) {
	// Mock server returns a user with HTML-sensitive characters.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/user") && r.Method == http.MethodGet {
			// Return User with HTML chars in full_name.
			resp := map[string]any{
				"id":        "user-html",
				"username":  "admin",
				"email":     "admin@example.com",
				"full_name": "<Admin & Owner>",
				"status":    "active",
				"role":      "admin",
			}
			respJSON, _ := json.Marshal(resp)
			w.Write(respJSON)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := &CmdClient{
		endpointURL: server.URL,
		apiKey:      "ak_k_s",
	}
	stdout, _, err := executeUserCmdWithClient(client, "show")

	if err != nil {
		t.Logf("user show returned error: %v", err)
	}

	// stdout must contain unescaped HTML chars.
	if !strings.Contains(stdout, "<Admin & Owner>") {
		t.Errorf("stdout does not contain '<Admin & Owner>' unescaped; got: %s", stdout)
	}

	// Must NOT contain HTML-escaped versions (Unicode escape sequences).
	if strings.Contains(stdout, `\u003c`) {
		t.Errorf("stdout contains \\u003c (HTML-escaped '<'); output must not HTML-escape")
	}
	if strings.Contains(stdout, `\u0026`) {
		t.Errorf("stdout contains \\u0026 (HTML-escaped '&'); output must not HTML-escape")
	}
	if strings.Contains(stdout, `\u003e`) {
		t.Errorf("stdout contains \\u003e (HTML-escaped '>'); output must not HTML-escape")
	}

	// Verify two-space indentation.
	lines := strings.Split(stdout, "\n")
	hasIndent := false
	for _, line := range lines {
		if strings.HasPrefix(line, "  ") {
			hasIndent = true
			break
		}
	}
	if !hasIndent {
		t.Error("stdout does not have two-space indentation")
	}
}

// ---------------------------------------------------------------------------
// TS-15-47: Verify that a 401 server error from any command surfaces as
// exit code 1 with the server's error envelope JSON to stdout.
// Requirement: 15-REQ-20.2
// ---------------------------------------------------------------------------

func TestUserShow_APIError401(t *testing.T) {
	// Mock server returns HTTP 401 with error envelope.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"code":401,"message":"unauthorized"}}`))
	}))
	defer server.Close()

	client := &CmdClient{
		endpointURL: server.URL,
		apiKey:      "ak_k_s",
	}
	stdout, _, err := executeUserCmdWithClient(client, "show")

	// Must exit with code 1 (API error).
	if err == nil {
		t.Fatal("user show with 401 response returned nil error, want exit code 1")
	}

	// stdout must contain server's error envelope.
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("stdout is empty; expected error envelope JSON")
	}

	var env errorEnvelopeSpec15
	if jsonErr := json.Unmarshal([]byte(stdout), &env); jsonErr != nil {
		t.Fatalf("stdout is not valid JSON: %v\nstdout: %s", jsonErr, stdout)
	}
	if env.Error.Code == 0 {
		t.Error("error envelope code is 0; want server error code")
	}
}

// ---------------------------------------------------------------------------
// Issue #47: CmdClient.DoRequest/DoRequestRaw lack a default timeout
// ---------------------------------------------------------------------------

// AC-1 / AC-2: Verify default timeout is 30 seconds.
func TestCmdClient_DefaultRequestTimeout_Value(t *testing.T) {
	if defaultRequestTimeout != 30*time.Second {
		t.Fatalf("expected defaultRequestTimeout to be 30s, got %v", defaultRequestTimeout)
	}
}

// AC-1: Given a CmdClient built via NewCmdClient/defaultNewAPIClient with no
// explicit httpClient or context deadline, when DoRequest is called against a
// server that never responds, then the call returns an error within a bounded
// default time instead of hanging indefinitely.
func TestCmdClient_DoRequest_DefaultTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	orig := defaultRequestTimeout
	defaultRequestTimeout = 50 * time.Millisecond
	defer func() { defaultRequestTimeout = orig }()

	// Test with client from NewCmdClient
	client := NewCmdClient(server.URL, "ak_test")
	start := time.Now()
	_, err := client.DoRequest(context.Background(), http.MethodGet, "/user", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("DoRequest took too long: %v (expected ~50ms)", elapsed)
	}

	// Test with client from defaultNewAPIClient
	rawClient := defaultNewAPIClient(server.URL, "ak_test")
	apiClient, ok := rawClient.(*CmdClient)
	if !ok {
		t.Fatalf("expected *CmdClient from defaultNewAPIClient, got %T", rawClient)
	}
	start = time.Now()
	_, err = apiClient.DoRequest(context.Background(), http.MethodGet, "/user", nil)
	elapsed = time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("DoRequest took too long: %v (expected ~50ms)", elapsed)
	}
}

// AC-1: Given a CmdClient built via NewCmdClient/defaultNewAPIClient with no
// explicit httpClient or context deadline, when DoRequestRaw is called against a
// server that never responds, then the call returns an error within a bounded
// default time instead of hanging indefinitely.
func TestCmdClient_DoRequestRaw_DefaultTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	orig := defaultRequestTimeout
	defaultRequestTimeout = 50 * time.Millisecond
	defer func() { defaultRequestTimeout = orig }()

	// Test with client from NewCmdClient
	client := NewCmdClient(server.URL, "ak_test")
	start := time.Now()
	_, _, err := client.DoRequestRaw(context.Background(), http.MethodGet, "/user", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("DoRequestRaw took too long: %v (expected ~50ms)", elapsed)
	}

	// Test with client from defaultNewAPIClient
	rawClient := defaultNewAPIClient(server.URL, "ak_test")
	apiClient, ok := rawClient.(*CmdClient)
	if !ok {
		t.Fatalf("expected *CmdClient from defaultNewAPIClient, got %T", rawClient)
	}
	start = time.Now()
	_, _, err = apiClient.DoRequestRaw(context.Background(), http.MethodGet, "/user", nil)
	elapsed = time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("DoRequestRaw took too long: %v (expected ~50ms)", elapsed)
	}
}

// AC-2: Given a caller that already wrapped its context with a shorter deadline
// via context.WithTimeout/WithDeadline, when DoRequest/DoRequestRaw is called,
// then that caller-supplied deadline is respected and not overridden by the new default.
func TestCmdClient_DoRequest_CallerDeadlinePreserved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	// Keep defaultRequestTimeout at default 30s
	client := NewCmdClient(server.URL, "ak_test")

	// Caller specifies a 50ms deadline
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := client.DoRequest(ctx, http.MethodGet, "/user", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// The call must abort within the caller's 50ms deadline, NOT wait 30s
	if elapsed > 2*time.Second {
		t.Fatalf("caller deadline was not respected; took %v (expected ~50ms)", elapsed)
	}
}

// AC-2: Same check for DoRequestRaw
func TestCmdClient_DoRequestRaw_CallerDeadlinePreserved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	// Keep defaultRequestTimeout at default 30s
	client := NewCmdClient(server.URL, "ak_test")

	// Caller specifies a 50ms deadline
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, err := client.DoRequestRaw(ctx, http.MethodGet, "/user", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// The call must abort within the caller's 50ms deadline, NOT wait 30s
	if elapsed > 2*time.Second {
		t.Fatalf("caller deadline was not respected; took %v (expected ~50ms)", elapsed)
	}
}

// AC-2: Verify that when caller sets a deadline longer than defaultRequestTimeout,
// DoRequest does not override it with the default timeout.
func TestCmdClient_DoRequest_CallerLongerDeadlineNotOverridden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	orig := defaultRequestTimeout
	defaultRequestTimeout = 50 * time.Millisecond
	defer func() { defaultRequestTimeout = orig }()

	client := NewCmdClient(server.URL, "ak_test")
	// Caller provides a deadline of 200ms (longer than defaultRequestTimeout's 50ms).
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := client.DoRequest(ctx, http.MethodGet, "/user", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// If defaultRequestTimeout was erroneously applied, elapsed would be ~50ms (<100ms).
	// Since caller deadline is respected, elapsed should be >= 150ms.
	if elapsed < 150*time.Millisecond {
		t.Fatalf("caller deadline was prematurely canceled by defaultRequestTimeout: took %v (expected >= 150ms)", elapsed)
	}
}

// TestRootClient_WithoutCAFileSendsAsBefore verifies that with no CA file
// set the client the root command puts in the context sends its request to
// an http endpoint and returns the server's answer.
func TestRootClient_WithoutCAFileSendsAsBefore(t *testing.T) {
	setupCATestEnv(t)
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		caTestAPI.ServeHTTP(w, r)
	}))
	defer server.Close()

	stdout, _, err := runCLITree(t, caTestProjectCmds(), "widgets", "--endpoint-url", server.URL, "--api-key", "k")

	if err != nil {
		t.Fatalf("the command failed: %v\nstdout: %s", err, stdout)
	}
	assertSameJSON(t, stdout, `{"widgets":["gear"]}`)
	if gotAuth != "Bearer k" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer k")
	}
}

// TestCAFileIgnoredForHTTPEndpoint verifies that with an http endpoint the
// CA file setting is ignored: a path that names no file is no error, and the
// request is sent as with no CA file.
func TestCAFileIgnoredForHTTPEndpoint(t *testing.T) {
	tests := []struct {
		command []string
		request string
		// check inspects the command's stdout.
		check func(t *testing.T, stdout string)
	}{
		{
			command: []string{"user", "show", "--api-key", "k"},
			request: "GET /api/v1/user",
			check: func(t *testing.T, stdout string) {
				assertSameJSON(t, stdout, `{"id":"u1","username":"alice"}`)
			},
		},
		{
			command: []string{"version"},
			request: "GET /version",
			check: func(t *testing.T, stdout string) {
				var out versionOutputJSON
				if err := json.Unmarshal([]byte(stdout), &out); err != nil {
					t.Fatalf("stdout is not the version object: %v\nstdout: %s", err, stdout)
				}
				if out.ServerVersion == nil || out.ServerVersion.Commit != "c" {
					t.Errorf("server_version = %+v, want the server's answer", out.ServerVersion)
				}
			},
		},
		{
			command: []string{"login", "--api-key", "k"},
			request: "GET /api/v1/user",
			check: func(t *testing.T, stdout string) {
				var user map[string]any
				if err := json.Unmarshal([]byte(stdout), &user); err != nil {
					t.Fatalf("stdout is not the user: %v\nstdout: %s", err, stdout)
				}
				if user["id"] != "u1" || user["username"] != "alice" {
					t.Errorf("user = %v, want the server's answer", user)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.command[0], func(t *testing.T) {
			setupCATestEnv(t)
			var mu sync.Mutex
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.Method+" "+r.URL.Path)
				mu.Unlock()
				caTestAPI.ServeHTTP(w, r)
			}))
			defer server.Close()

			args := append(append([]string{}, tt.command...),
				"--endpoint-url", server.URL, "--ca-file", "/nonexistent/ca.pem")
			stdout, _, err := runCLITree(t, nil, args...)

			if err != nil {
				t.Fatalf("the command failed: %v\nstdout: %s", err, stdout)
			}
			mu.Lock()
			got := append([]string(nil), requests...)
			mu.Unlock()
			if len(got) != 1 || got[0] != tt.request {
				t.Errorf("requests the server received = %v, want [%s]", got, tt.request)
			}
			tt.check(t, stdout)
		})
	}
}
