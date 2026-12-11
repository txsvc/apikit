package handlers_test

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/txsvc/apikit"
	"github.com/txsvc/apikit/internal/auth"
	"github.com/txsvc/apikit/internal/db"
	"github.com/txsvc/apikit/internal/handlers"
)

// ========================================================================
// Task 1.1: Unit tests for generateTokenID and generateSecret
// Test Spec: TS-09-5, TS-09-6, TS-09-P8
// Requirements: 09-REQ-2.1, 09-REQ-2.2
// ========================================================================

// TestGenerateTokenID_Length verifies that generateTokenID returns a string
// of exactly 8 characters.
//
// Test Spec: TS-09-5
// Requirement: 09-REQ-2.1
func TestGenerateTokenID_Length(t *testing.T) {
	id, err := handlers.GenerateTokenID()
	if err != nil {
		t.Fatalf("generateTokenID returned unexpected error: %v", err)
	}
	if len(id) != 8 {
		t.Fatalf("expected generateTokenID to return 8 characters, got %d: %q", len(id), id)
	}
}

// TestGenerateTokenID_Alphanumeric verifies that every character in the
// token ID is in the set [a-z0-9].
//
// Test Spec: TS-09-5
// Requirement: 09-REQ-2.1
func TestGenerateTokenID_Alphanumeric(t *testing.T) {
	id, err := handlers.GenerateTokenID()
	if err != nil {
		t.Fatalf("generateTokenID returned unexpected error: %v", err)
	}
	if len(id) == 0 {
		t.Fatal("generateTokenID returned empty string")
	}
	for i, ch := range id {
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
			t.Fatalf("character at index %d is %q, not in [a-z0-9]", i, string(ch))
		}
	}
}

// TestGenerateSecret_Length verifies that generateSecret returns a string
// of exactly 32 characters.
//
// Test Spec: TS-09-6
// Requirement: 09-REQ-2.2
func TestGenerateSecret_Length(t *testing.T) {
	secret, err := handlers.GenerateSecret()
	if err != nil {
		t.Fatalf("generateSecret returned unexpected error: %v", err)
	}
	if len(secret) != 32 {
		t.Fatalf("expected generateSecret to return 32 characters, got %d: %q", len(secret), secret)
	}
}

// TestGenerateSecret_Alphanumeric verifies that every character in the
// secret is in the set [a-z0-9].
//
// Test Spec: TS-09-6
// Requirement: 09-REQ-2.2
func TestGenerateSecret_Alphanumeric(t *testing.T) {
	secret, err := handlers.GenerateSecret()
	if err != nil {
		t.Fatalf("generateSecret returned unexpected error: %v", err)
	}
	if len(secret) == 0 {
		t.Fatal("generateSecret returned empty string")
	}
	for i, ch := range secret {
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
			t.Fatalf("character at index %d is %q, not in [a-z0-9]", i, string(ch))
		}
	}
}

// TestGenerateTokenID_BoundedIterations is a property-based test (TS-09-P8)
// that calls generateTokenID N times and verifies each call produces a valid
// 8-character alphanumeric string. This demonstrates that the function
// terminates reliably without unbounded retry loops.
//
// Test Spec: TS-09-P8
// Requirements: 09-REQ-2.1
func TestGenerateTokenID_BoundedIterations(t *testing.T) {
	const iterations = 100
	validChar := regexp.MustCompile(`^[a-z0-9]+$`)

	for i := 0; i < iterations; i++ {
		id, err := handlers.GenerateTokenID()
		if err != nil {
			t.Fatalf("iteration %d: generateTokenID returned error: %v", i, err)
		}
		if len(id) != 8 {
			t.Fatalf("iteration %d: expected 8 characters, got %d: %q", i, len(id), id)
		}
		if !validChar.MatchString(id) {
			t.Fatalf("iteration %d: token ID %q contains characters outside [a-z0-9]", i, id)
		}
	}
}

// TestGenerateSecret_BoundedIterations is a property-based test (TS-09-P8)
// that calls generateSecret N times and verifies each call produces a valid
// 32-character alphanumeric string. This demonstrates that the function
// terminates reliably without unbounded retry loops.
//
// Test Spec: TS-09-P8
// Requirements: 09-REQ-2.2
func TestGenerateSecret_BoundedIterations(t *testing.T) {
	const iterations = 100
	validChar := regexp.MustCompile(`^[a-z0-9]+$`)

	for i := 0; i < iterations; i++ {
		secret, err := handlers.GenerateSecret()
		if err != nil {
			t.Fatalf("iteration %d: generateSecret returned error: %v", i, err)
		}
		if len(secret) != 32 {
			t.Fatalf("iteration %d: expected 32 characters, got %d: %q", i, len(secret), secret)
		}
		if !validChar.MatchString(secret) {
			t.Fatalf("iteration %d: secret %q contains characters outside [a-z0-9]", i, secret)
		}
	}
}

// ========================================================================
// Task 1.2: Unit tests for hashSecret and token format construction
// Test Spec: TS-09-7, TS-09-8, TS-09-P6
// Requirements: 09-REQ-2.3, 09-REQ-2.4
// ========================================================================

// TestHashSecret_Deterministic verifies that hashSecret is deterministic:
// calling it twice with the same input produces the same output.
//
// Test Spec: TS-09-7
// Requirement: 09-REQ-2.3
func TestHashSecret_Deterministic(t *testing.T) {
	hash1 := handlers.HashSecret("hello")
	hash2 := handlers.HashSecret("hello")
	if hash1 == "" {
		t.Fatal("hashSecret returned empty string; expected a 64-character hex digest")
	}
	if hash1 != hash2 {
		t.Fatalf("hashSecret is not deterministic: %q != %q", hash1, hash2)
	}
}

// TestHashSecret_KnownVector verifies that hashSecret("hello") produces
// the known SHA-256 hex digest.
//
// Test Spec: TS-09-7
// Requirement: 09-REQ-2.3
func TestHashSecret_KnownVector(t *testing.T) {
	const expected = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	got := handlers.HashSecret("hello")
	if got != expected {
		t.Fatalf("hashSecret(\"hello\") = %q, want %q", got, expected)
	}
}

// TestHashSecret_Length verifies that hashSecret returns a 64-character
// lowercase hex string (SHA-256 digest).
//
// Test Spec: TS-09-7
// Requirement: 09-REQ-2.3
func TestHashSecret_Length(t *testing.T) {
	hash := handlers.HashSecret("test-input")
	if len(hash) != 64 {
		t.Fatalf("expected hashSecret to return 64 characters, got %d: %q", len(hash), hash)
	}
	// Verify all characters are lowercase hex.
	for i, ch := range hash {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			t.Fatalf("character at index %d is %q, not a lowercase hex digit", i, string(ch))
		}
	}
}

// TestHashSecret_Lowercase verifies that hashSecret always returns
// lowercase hex, never uppercase.
//
// Test Spec: TS-09-7
// Requirement: 09-REQ-2.3
func TestHashSecret_Lowercase(t *testing.T) {
	hash := handlers.HashSecret("hello")
	for i, ch := range hash {
		if ch >= 'A' && ch <= 'F' {
			t.Fatalf("character at index %d is uppercase hex %q, expected lowercase", i, string(ch))
		}
	}
	// Also verify it's not empty.
	if len(hash) == 0 {
		t.Fatal("hashSecret returned empty string")
	}
}

// TestTokenFormat_Construction verifies that the PAT token string is
// assembled as <TokenPrefix>_pat_<token_id>_<secret> and matches the
// expected regex pattern.
//
// Test Spec: TS-09-8
// Requirement: 09-REQ-2.4
func TestTokenFormat_Construction(t *testing.T) {
	tokenID := "a1b2c3d4"
	secret := "deadbeefdeadbeefdeadbeefdeadbeef"
	expected := apikit.TokenPrefix + "_pat_" + tokenID + "_" + secret

	// The expected value is "ak_pat_a1b2c3d4_deadbeefdeadbeefdeadbeefdeadbeef"
	if expected != "ak_pat_a1b2c3d4_deadbeefdeadbeefdeadbeefdeadbeef" {
		t.Fatalf("unexpected token construction: got %q", expected)
	}

	// Verify it matches the regex pattern.
	pattern := regexp.MustCompile(`^[a-z0-9]+_pat_[a-z0-9]{8}_[a-z0-9]{32}$`)
	if !pattern.MatchString(expected) {
		t.Fatalf("token %q does not match pattern %s", expected, pattern)
	}
}

// TestTokenFormat_PrefixSegment verifies that the leading segment of the
// token format (before _pat_) equals apikit.TokenPrefix.
//
// Test Spec: TS-09-8
// Requirement: 09-REQ-2.4
func TestTokenFormat_PrefixSegment(t *testing.T) {
	tokenID := "abcd1234"
	secret := "abcdefghijklmnopqrstuvwxyz012345"
	token := apikit.TokenPrefix + "_pat_" + tokenID + "_" + secret

	// Extract prefix: everything before "_pat_"
	idx := len(apikit.TokenPrefix)
	prefix := token[:idx]
	if prefix != apikit.TokenPrefix {
		t.Fatalf("token prefix = %q, want %q", prefix, apikit.TokenPrefix)
	}
}

// TestTokenFormat_PropertyRegex is a property-based test (TS-09-P6)
// that generates N token IDs and secrets, assembles them into the full
// PAT token format, and verifies each matches the canonical regex pattern
// with the correct prefix.
//
// Test Spec: TS-09-P6
// Requirements: 09-REQ-2.4, 09-REQ-5.1
func TestTokenFormat_PropertyRegex(t *testing.T) {
	const iterations = 50
	pattern := regexp.MustCompile(`^[a-z0-9]+_pat_[a-z0-9]{8}_[a-z0-9]{32}$`)

	for i := 0; i < iterations; i++ {
		tokenID, err := handlers.GenerateTokenID()
		if err != nil {
			t.Fatalf("iteration %d: generateTokenID error: %v", i, err)
		}
		secret, err := handlers.GenerateSecret()
		if err != nil {
			t.Fatalf("iteration %d: generateSecret error: %v", i, err)
		}

		token := fmt.Sprintf("%s_pat_%s_%s", apikit.TokenPrefix, tokenID, secret)

		if !pattern.MatchString(token) {
			t.Fatalf("iteration %d: token %q does not match regex %s", i, token, pattern)
		}

		// Verify the prefix segment equals apikit.TokenPrefix.
		prefixEnd := len(apikit.TokenPrefix)
		if prefixEnd >= len(token) {
			t.Fatalf("iteration %d: token too short: %q", i, token)
		}
		if token[:prefixEnd] != apikit.TokenPrefix {
			t.Fatalf("iteration %d: prefix = %q, want %q", i, token[:prefixEnd], apikit.TokenPrefix)
		}

		// Verify token_id length is 8.
		if len(tokenID) != 8 {
			t.Fatalf("iteration %d: token_id length = %d, want 8", i, len(tokenID))
		}

		// Verify secret length is 32.
		if len(secret) != 32 {
			t.Fatalf("iteration %d: secret length = %d, want 32", i, len(secret))
		}
	}
}

// ========================================================================
// Task 1.3: Unit tests for NewPATHandler constructor and RegisterRoutes
// Test Spec: TS-09-1, TS-09-2, TS-09-E1
// Requirements: 09-REQ-1.1, 09-REQ-1.2, 09-REQ-1.E1
// ========================================================================

// TestNewPATHandler_Success verifies that NewPATHandler returns a non-nil
// *PATHandler when both database and registry parameters are non-nil.
//
// Test Spec: TS-09-1
// Requirement: 09-REQ-1.1
func TestNewPATHandler_Success(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	defer database.Close()

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("expected non-nil *PATHandler, got nil")
	}
}

// TestNewPATHandler_NilDB verifies that NewPATHandler panics with a
// descriptive message when the database parameter is nil.
//
// Test Spec: TS-09-E1
// Requirement: 09-REQ-1.E1
func TestNewPATHandler_NilDB(t *testing.T) {
	registry := auth.NewPermissionRegistry()

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected NewPATHandler to panic when database is nil, but it did not")
		}
		msg, ok := r.(string)
		if !ok {
			t.Fatalf("expected panic value to be a string, got %T: %v", r, r)
		}
		if msg == "" {
			t.Fatal("expected panic message to be descriptive, got empty string")
		}
	}()

	handlers.NewPATHandler(nil, registry)
}

// TestNewPATHandler_NilRegistry verifies that NewPATHandler panics with a
// descriptive message when the registry parameter is nil.
//
// Test Spec: TS-09-E1
// Requirement: 09-REQ-1.E1
func TestNewPATHandler_NilRegistry(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	defer database.Close()

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected NewPATHandler to panic when registry is nil, but it did not")
		}
		msg, ok := r.(string)
		if !ok {
			t.Fatalf("expected panic value to be a string, got %T: %v", r, r)
		}
		if msg == "" {
			t.Fatal("expected panic message to be descriptive, got empty string")
		}
	}()

	handlers.NewPATHandler(database, nil)
}

// TestRegisterRoutes_PATEndpoints verifies that RegisterRoutes registers all
// four PAT lifecycle routes: POST /user/tokens, GET /user/tokens,
// GET /user/tokens/:token_id, DELETE /user/tokens/:token_id.
//
// Test Spec: TS-09-2
// Requirement: 09-REQ-1.2
func TestRegisterRoutes_PATEndpoints(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	defer database.Close()

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test RegisterRoutes")
	}

	e := echo.New()
	g := e.Group("")
	handler.RegisterRoutes(g)

	// Expected routes that must be registered.
	expected := map[string]bool{
		"POST /user/tokens":             false,
		"GET /user/tokens":              false,
		"GET /user/tokens/:token_id":    false,
		"DELETE /user/tokens/:token_id": false,
	}

	routes := e.Routes()
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if _, ok := expected[key]; ok {
			expected[key] = true
		}
	}

	found := 0
	for key, registered := range expected {
		if !registered {
			t.Errorf("expected route %q was not registered", key)
		} else {
			found++
		}
	}

	if found != len(expected) {
		t.Errorf("expected %d routes registered, only found %d", len(expected), found)
	}
}

// ========================================================================
// Task 2: Unit tests for CreatePAT request validation
// ========================================================================

// createPATResponse represents the JSON response from POST /user/tokens
// for use in test assertions. Includes the one-time plaintext token field.
type createPATResponse struct {
	TokenID     string   `json:"token_id"`
	Name        string   `json:"name"`
	Token       string   `json:"token"`
	Permissions []string `json:"permissions"`
	ExpiresAt   *string  `json:"expires_at"`
	CreatedAt   string   `json:"created_at"`
}

// setupCreatePATServer creates an Echo instance with PAT handler routes
// registered, API key auth middleware injected, and CacheMiddleware applied.
// A test user is inserted into the database for FK constraint satisfaction.
// Returns the Echo instance and the db.DB handle.
func setupCreatePATServer(t *testing.T) (*echo.Echo, *db.DB) {
	t.Helper()

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Insert a test user so that PAT INSERT satisfies FK constraint.
	testUserID := testUUID("test-user-uuid")
	insertTestUser(t, database.SqlDB, testUserID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test CreatePAT validation")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(testUserID))
	handler.RegisterRoutes(g)

	return e, database
}

// ========================================================================
// Task 2.1: Unit tests for name and permissions validation
// Test Spec: TS-09-9, TS-09-10, TS-09-11, TS-09-15
// Requirements: 09-REQ-3.1, 09-REQ-3.2, 09-REQ-3.3, 09-REQ-3.7
// ========================================================================

// TestCreatePAT_MissingName verifies that POST /user/tokens returns HTTP 400
// with message "name is required" when the name field is absent.
//
// Test Spec: TS-09-9
// Requirement: 09-REQ-3.1
func TestCreatePAT_MissingName(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"permissions": ["tokens:read"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "name is required")
}

// TestCreatePAT_EmptyName verifies that POST /user/tokens returns HTTP 400
// with message "name is required" when the name field is an empty string.
//
// Test Spec: TS-09-9
// Requirement: 09-REQ-3.1
func TestCreatePAT_EmptyName(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "", "permissions": ["tokens:read"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "name is required")
}

// TestCreatePAT_NameTooLong verifies that POST /user/tokens returns HTTP 400
// with message "name must be 255 characters or fewer" when the name exceeds
// 255 characters.
//
// Test Spec: TS-09-10
// Requirement: 09-REQ-3.2
func TestCreatePAT_NameTooLong(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	longName := strings.Repeat("a", 256)
	body := fmt.Sprintf(`{"name": %q, "permissions": ["tokens:read"], "expires": 30}`, longName)
	rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)

	assertErrorResponse(t, rec, http.StatusBadRequest, "name must be 255 characters or fewer")
}

// TestCreatePAT_MissingPermissions verifies that POST /user/tokens returns
// HTTP 400 with message "permissions are required" when the permissions field
// is absent from the request body.
//
// Test Spec: TS-09-11
// Requirement: 09-REQ-3.3
func TestCreatePAT_MissingPermissions(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestCreatePAT_EmptyPermissions verifies that POST /user/tokens returns
// HTTP 400 with message "permissions are required" when the permissions field
// is an empty array.
//
// Test Spec: TS-09-11
// Requirement: 09-REQ-3.3
func TestCreatePAT_EmptyPermissions(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": [], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestCreatePAT_MalformedJSON verifies that POST /user/tokens returns
// HTTP 400 with message "invalid request body" when the JSON body cannot
// be decoded.
//
// Test Spec: TS-09-15
// Requirement: 09-REQ-3.7
func TestCreatePAT_MalformedJSON(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens", "not valid json {")

	assertErrorResponse(t, rec, http.StatusBadRequest, "invalid request body")
}

// ========================================================================
// Task 2.2: Unit tests for permission format and registry validation
// Test Spec: TS-09-12, TS-09-13, TS-09-E5
// Requirements: 09-REQ-3.4, 09-REQ-3.5, 09-REQ-3.E3
// ========================================================================

// TestCreatePAT_InvalidPermissionFormat verifies that POST /user/tokens
// returns HTTP 400 with message "invalid permission format: usersread" when
// a permission string does not contain exactly one colon separator.
//
// Test Spec: TS-09-12
// Requirement: 09-REQ-3.4
func TestCreatePAT_InvalidPermissionFormat(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["usersread"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "invalid permission format: usersread")
}

// TestCreatePAT_UnknownPermission verifies that POST /user/tokens returns
// HTTP 400 with message "unknown permission: widgets:delete" when a permission
// string is well-formed but not registered in the PermissionRegistry.
//
// Test Spec: TS-09-13
// Requirement: 09-REQ-3.5
func TestCreatePAT_UnknownPermission(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["widgets:delete"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "unknown permission: widgets:delete")
}

// TestCreatePAT_PermissionFailFast verifies that POST /user/tokens returns
// only the first validation error when multiple permissions are invalid,
// confirming fail-fast behavior (no error accumulation).
//
// Test Spec: TS-09-E5
// Requirement: 09-REQ-3.E3
func TestCreatePAT_PermissionFailFast(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["widgets:delete", "gadgets:create"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "unknown permission: widgets:delete")

	// Verify the error message references only the first invalid permission,
	// not the second one — confirming fail-fast behavior.
	resp := parseErrorResponse(t, rec)
	if strings.Contains(resp.Error.Message, "gadgets:create") {
		t.Errorf("error message should only reference the first invalid permission, "+
			"but got: %q", resp.Error.Message)
	}
}

// ========================================================================
// Task 2.3: Unit tests for expires validation and defaulting
// Test Spec: TS-09-14, TS-09-16, TS-09-E3, TS-09-E4
// Requirements: 09-REQ-3.6, 09-REQ-3.8, 09-REQ-3.E1, 09-REQ-3.E2
// ========================================================================

// TestCreatePAT_InvalidExpires verifies that POST /user/tokens returns
// HTTP 400 with message "expires must be 0, 30, 60, or 90" for invalid
// expires values.
//
// Test Spec: TS-09-14
// Requirement: 09-REQ-3.6
func TestCreatePAT_InvalidExpires(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	for _, v := range []int{7, 365, 999, 1, -1} {
		body := fmt.Sprintf(`{"name": "ci-deploy", "permissions": ["tokens:read"], "expires": %d}`, v)
		rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)
		assertErrorResponse(t, rec, http.StatusBadRequest, "expires must be 0, 30, 60, or 90")
	}
}

// TestCreatePAT_DefaultExpires verifies that POST /user/tokens treats an
// omitted expires field as 90 days and returns expires_at = created_at + 90*24h.
//
// Test Spec: TS-09-16
// Requirement: 09-REQ-3.8
func TestCreatePAT_DefaultExpires(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["tokens:read"]}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.ExpiresAt == nil {
		t.Fatal("expected non-nil expires_at for default 90-day expiry, got null")
	}

	createdAt, err := db.ParseTime(resp.CreatedAt)
	if err != nil {
		t.Fatalf("failed to parse created_at %q: %v", resp.CreatedAt, err)
	}

	expiresAt, err := db.ParseTime(*resp.ExpiresAt)
	if err != nil {
		t.Fatalf("failed to parse expires_at %q: %v", *resp.ExpiresAt, err)
	}

	expected := createdAt.Add(90 * 24 * time.Hour)
	if !expiresAt.Equal(expected) {
		t.Fatalf("expires_at = %v, want created_at + 90 days = %v", expiresAt, expected)
	}
}

// TestCreatePAT_NoExpiry verifies that POST /user/tokens with expires=0
// sets expires_at to null in the response and NULL in the database.
//
// Test Spec: TS-09-E3
// Requirement: 09-REQ-3.E1
func TestCreatePAT_NoExpiry(t *testing.T) {
	e, database := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "forever", "permissions": ["tokens:read"], "expires": 0}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Response should have expires_at: null.
	if resp.ExpiresAt != nil {
		t.Fatalf("expected expires_at to be null, got %q", *resp.ExpiresAt)
	}

	// Verify the database row also has NULL expires_at.
	var expiresAt sql.NullString
	err := database.SqlDB.QueryRow(
		"SELECT expires_at FROM pats WHERE token_id = ?", resp.TokenID,
	).Scan(&expiresAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if expiresAt.Valid {
		t.Fatalf("expected NULL expires_at in database, got %q", expiresAt.String)
	}
}

// TestCreatePAT_InvalidExpiresExtended verifies that POST /user/tokens
// returns HTTP 400 with the correct error message for an extended set of
// invalid expires values, including negative integers and values near the
// valid boundaries.
//
// Test Spec: TS-09-E4
// Requirement: 09-REQ-3.E2
func TestCreatePAT_InvalidExpiresExtended(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	for _, v := range []int{-1, 7, 29, 31, 59, 61, 89, 91, 365, 999} {
		body := fmt.Sprintf(`{"name": "test", "permissions": ["tokens:read"], "expires": %d}`, v)
		rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)
		assertErrorResponse(t, rec, http.StatusBadRequest, "expires must be 0, 30, 60, or 90")
	}
}

// ========================================================================
// Task 3: Unit tests for CreatePAT privilege escalation and auth
// ========================================================================

// setupCreatePATServerWithPATAuth creates an Echo instance with PAT handler
// routes registered, PAT auth middleware injected (with specified permissions),
// and CacheMiddleware applied. A test user is inserted into the database.
// Returns the Echo instance and the db.DB handle.
func setupCreatePATServerWithPATAuth(t *testing.T, permissions []string) (*echo.Echo, *db.DB) {
	t.Helper()

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Insert a test user so that PAT INSERT satisfies FK constraint.
	testUserID := testUUID("test-user-uuid")
	insertTestUser(t, database.SqlDB, testUserID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test CreatePAT privilege escalation")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(testUserID, permissions))
	handler.RegisterRoutes(g)

	return e, database
}

// ========================================================================
// Task 3.1: Unit tests for privilege escalation checks
// Test Spec: TS-09-17, TS-09-18, TS-09-19, TS-09-E6
// Requirements: 09-REQ-4.1, 09-REQ-4.2, 09-REQ-4.3, 09-REQ-4.E1
// ========================================================================

// TestCreatePAT_PrivilegeEscalation_PAT verifies that POST /user/tokens
// returns HTTP 403 with message "cannot grant permission: keys:manage" when a
// PAT credential with permissions [tokens:manage, users:read] attempts to
// create a new PAT requesting [keys:manage].
//
// Test Spec: TS-09-17
// Requirement: 09-REQ-4.1
func TestCreatePAT_PrivilegeEscalation_PAT(t *testing.T) {
	e, _ := setupCreatePATServerWithPATAuth(t, []string{"tokens:manage", "users:read"})

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["keys:manage"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusForbidden, "cannot grant permission: keys:manage")
}

// TestCreatePAT_APIKey_AnyRegisteredPermission verifies that POST /user/tokens
// with an API key credential creates a PAT with any registered permissions
// without privilege escalation restrictions.
//
// Test Spec: TS-09-18
// Requirement: 09-REQ-4.2
func TestCreatePAT_APIKey_AnyRegisteredPermission(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["users:read", "keys:manage", "tokens:manage"], "expires": 30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.TokenID == "" {
		t.Fatal("expected non-empty token_id in response")
	}
}

// TestCreatePAT_RegistryCheckBeforeEscalation verifies that registry validation
// (HTTP 400 "unknown permission") fires before privilege escalation checking
// (HTTP 403). A PAT credential requesting an unregistered permission should get
// HTTP 400 with "unknown permission", not HTTP 403 with "cannot grant permission".
//
// Test Spec: TS-09-19
// Requirement: 09-REQ-4.3
func TestCreatePAT_RegistryCheckBeforeEscalation(t *testing.T) {
	e, _ := setupCreatePATServerWithPATAuth(t, []string{"tokens:manage"})

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["widgets:delete"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "unknown permission: widgets:delete")
}

// TestCreatePAT_EscalationSubsetAllowed verifies that a PAT with permissions
// [tokens:manage, users:read] can create a new PAT requesting a subset
// [users:read] — privilege escalation check passes for subsets.
//
// Test Spec: TS-09-E6
// Requirement: 09-REQ-4.E1
func TestCreatePAT_EscalationSubsetAllowed(t *testing.T) {
	e, _ := setupCreatePATServerWithPATAuth(t, []string{"tokens:manage", "users:read"})

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "subset", "permissions": ["users:read"], "expires": 30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201 for subset permissions, got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.TokenID == "" {
		t.Fatal("expected non-empty token_id in response")
	}
}

// TestCreatePAT_EscalationSupersetDenied verifies that a PAT with permissions
// [tokens:manage, users:read] is rejected when requesting [users:read, keys:manage]
// because keys:manage is not in the creating PAT's permissions.
//
// Test Spec: TS-09-E6
// Requirement: 09-REQ-4.E1
func TestCreatePAT_EscalationSupersetDenied(t *testing.T) {
	e, _ := setupCreatePATServerWithPATAuth(t, []string{"tokens:manage", "users:read"})

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "escalated", "permissions": ["users:read", "keys:manage"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusForbidden, "cannot grant permission: keys:manage")
}

// ========================================================================
// Task 3.2: Integration tests for CreatePAT permission requirement
// Test Spec: TS-09-25
// Requirements: 09-REQ-5.6
// ========================================================================

// TestCreatePAT_RequiresTokensManage verifies that a PAT credential with only
// [tokens:read] (lacking tokens:manage) receives HTTP 403 when calling
// POST /user/tokens, and no PAT is created in the database.
//
// Test Spec: TS-09-25
// Requirement: 09-REQ-5.6
func TestCreatePAT_RequiresTokensManage(t *testing.T) {
	e, database := setupCreatePATServerWithPATAuth(t, []string{"tokens:read"})

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["tokens:read"], "expires": 30}`)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403, got %d; body: %s", rec.Code, rec.Body.String())
	}

	// Verify no PAT row was inserted in the database.
	var count int
	err := database.SqlDB.QueryRow("SELECT COUNT(*) FROM pats").Scan(&count)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 PATs in database after permission denial, got %d", count)
	}
}

// ========================================================================
// Task 3.3: Property test for privilege escalation invariant
// Test Spec: TS-09-P4
// Requirements: 09-REQ-4.1, 09-REQ-4.2
// ========================================================================

// mustMarshalJSON marshals v to a JSON string, panicking on error.
// Used by property tests to build request bodies dynamically.
func mustMarshalJSON(v interface{}) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("json.Marshal failed: %v", err))
	}
	return string(data)
}

// TestPATPrivilegeEscalation_Property is a property-based test that iterates
// over all subsets P and Q of the registered permissions set and verifies the
// privilege escalation invariant:
//   - PAT credential with permissions P: Q ⊆ P → HTTP 201; Q ⊄ P → HTTP 403
//   - API key credential: any valid Q → HTTP 201
//
// Test Spec: TS-09-P4
// Requirements: 09-REQ-4.1, 09-REQ-4.2
func TestPATPrivilegeEscalation_Property(t *testing.T) {
	allPerms := []string{
		"users:read", "orgs:read", "keys:read",
		"keys:manage", "tokens:read", "tokens:manage",
	}

	// Generate all non-empty subsets of allPerms using bitmask enumeration.
	type permSubset struct {
		mask  int
		perms []string
	}
	var subsets []permSubset
	for mask := 1; mask < (1 << len(allPerms)); mask++ {
		var perms []string
		for i := 0; i < len(allPerms); i++ {
			if mask&(1<<uint(i)) != 0 {
				perms = append(perms, allPerms[i])
			}
		}
		subsets = append(subsets, permSubset{mask: mask, perms: perms})
	}

	// tokensManageBit is the bitmask bit for "tokens:manage" (index 5).
	const tokensManageBit = 1 << 5

	// Test PAT credentials: for each P containing tokens:manage, verify
	// the escalation invariant against all Q subsets.
	t.Run("PAT_credential", func(t *testing.T) {
		for _, p := range subsets {
			if p.mask&tokensManageBit == 0 {
				continue // P must include tokens:manage for RequirePermission to pass.
			}

			e, _ := setupCreatePATServerWithPATAuth(t, p.perms)

			for _, q := range subsets {
				body := fmt.Sprintf(
					`{"name":"prop-test","permissions":%s,"expires":30}`,
					mustMarshalJSON(q.perms),
				)
				rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)

				// Q ⊆ P iff (q.mask & p.mask) == q.mask (all Q bits are set in P).
				qSubsetOfP := (q.mask & p.mask) == q.mask

				if qSubsetOfP {
					if rec.Code != http.StatusCreated {
						t.Errorf("PAT P=%v, Q=%v (Q⊆P): expected 201, got %d; body: %s",
							p.perms, q.perms, rec.Code, rec.Body.String())
					}
				} else {
					if rec.Code != http.StatusForbidden {
						t.Errorf("PAT P=%v, Q=%v (Q⊄P): expected 403, got %d; body: %s",
							p.perms, q.perms, rec.Code, rec.Body.String())
					}
					resp := parseErrorResponse(t, rec)
					if !strings.HasPrefix(resp.Error.Message, "cannot grant permission:") {
						t.Errorf("PAT P=%v, Q=%v: expected message prefix "+
							"'cannot grant permission:', got %q",
							p.perms, q.perms, resp.Error.Message)
					}
				}
			}
		}
	})

	// Test API key credentials: any valid Q should succeed (HTTP 201).
	t.Run("APIKey_credential", func(t *testing.T) {
		e, _ := setupCreatePATServer(t)

		for _, q := range subsets {
			body := fmt.Sprintf(
				`{"name":"prop-test","permissions":%s,"expires":30}`,
				mustMarshalJSON(q.perms),
			)
			rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)

			if rec.Code != http.StatusCreated {
				t.Errorf("APIKey Q=%v: expected 201, got %d; body: %s",
					q.perms, rec.Code, rec.Body.String())
			}
		}
	})
}

// ========================================================================
// Task 4 helper functions
// ========================================================================

// sha256Hex computes the SHA-256 hash of s and returns a lowercase hex string.
// Used in test assertions to verify secret hashing.
func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// extractSecretFromToken extracts the secret (last segment) from a PAT token
// in the format <prefix>_pat_<token_id>_<secret>.
func extractSecretFromToken(token string) string {
	// Split on "_pat_" to get [prefix, <token_id>_<secret>]
	parts := strings.SplitN(token, "_pat_", 2)
	if len(parts) != 2 {
		return ""
	}
	// The remainder is "<token_id>_<secret>" — split on first "_" to get secret.
	rest := parts[1]
	idx := strings.Index(rest, "_")
	if idx < 0 {
		return ""
	}
	return rest[idx+1:]
}

// ========================================================================
// Task 4.1: Integration tests for successful PAT creation response
// Test Spec: TS-09-20, TS-09-21, TS-09-22, TS-09-23
// Requirements: 09-REQ-5.1, 09-REQ-5.2, 09-REQ-5.3, 09-REQ-5.4
// ========================================================================

// TestCreatePAT_Success verifies that POST /user/tokens with a valid request
// body returns HTTP 201 with a CreatePATResponse containing token_id (8 chars),
// name matching the request, token matching the canonical regex pattern,
// permissions in insertion order, non-null expires_at (for expires=90),
// and a non-empty created_at.
//
// Test Spec: TS-09-20
// Requirement: 09-REQ-5.1
func TestCreatePAT_Success(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["users:read", "orgs:read"], "expires": 90}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// token_id must be 8 characters.
	if len(resp.TokenID) != 8 {
		t.Errorf("expected token_id length 8, got %d: %q", len(resp.TokenID), resp.TokenID)
	}

	// name must match the request.
	if resp.Name != "ci-deploy" {
		t.Errorf("expected name %q, got %q", "ci-deploy", resp.Name)
	}

	// token must match the canonical regex pattern.
	pattern := regexp.MustCompile(`^[a-z0-9]+_pat_[a-z0-9]{8}_[a-z0-9]{32}$`)
	if !pattern.MatchString(resp.Token) {
		t.Errorf("token %q does not match pattern %s", resp.Token, pattern)
	}

	// permissions must preserve insertion order.
	expectedPerms := []string{"users:read", "orgs:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d", len(expectedPerms), len(resp.Permissions))
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// expires_at must be non-null for expires=90.
	if resp.ExpiresAt == nil {
		t.Error("expected non-null expires_at for expires=90")
	}

	// created_at must be non-empty.
	if resp.CreatedAt == "" {
		t.Error("expected non-empty created_at")
	}
}

// TestCreatePAT_SecretHashed verifies that the pats table row stores
// secret_hash = SHA-256(secret) and never contains the plaintext secret.
//
// Test Spec: TS-09-21
// Requirement: 09-REQ-5.2
func TestCreatePAT_SecretHashed(t *testing.T) {
	e, database := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["tokens:read"], "expires": 30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Extract secret from the token string.
	secret := extractSecretFromToken(resp.Token)
	if secret == "" {
		t.Fatal("failed to extract secret from token")
	}

	// Query the database for the stored secret_hash.
	var secretHash string
	err := database.SqlDB.QueryRow(
		"SELECT secret_hash FROM pats WHERE token_id = ?", resp.TokenID,
	).Scan(&secretHash)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}

	// Verify secret_hash equals SHA-256(secret).
	expectedHash := sha256Hex(secret)
	if secretHash != expectedHash {
		t.Errorf("secret_hash = %q, want SHA-256(secret) = %q", secretHash, expectedHash)
	}

	// Verify secret_hash is NOT the plaintext secret.
	if secretHash == secret {
		t.Error("secret_hash equals the plaintext secret — secrets must be hashed")
	}
}

// TestCreatePAT_PermissionsInsertionOrder verifies that the permissions array
// is preserved in insertion order in both the CreatePATResponse and the pats
// table.
//
// Test Spec: TS-09-22
// Requirement: 09-REQ-5.3
func TestCreatePAT_PermissionsInsertionOrder(t *testing.T) {
	e, database := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["orgs:read", "tokens:read", "users:read"], "expires": 30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse CreatePATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify response permissions match insertion order.
	expectedPerms := []string{"orgs:read", "tokens:read", "users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions in response, got %d",
			len(expectedPerms), len(resp.Permissions))
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("response permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// Verify database stores permissions in the same order.
	var permJSON string
	err := database.SqlDB.QueryRow(
		"SELECT permissions FROM pats WHERE token_id = ?", resp.TokenID,
	).Scan(&permJSON)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}

	var dbPerms []string
	if err := json.Unmarshal([]byte(permJSON), &dbPerms); err != nil {
		t.Fatalf("failed to parse permissions JSON from DB: %v", err)
	}

	if len(dbPerms) != len(expectedPerms) {
		t.Fatalf("expected %d permissions in DB, got %d",
			len(expectedPerms), len(dbPerms))
	}
	for i, perm := range dbPerms {
		if perm != expectedPerms[i] {
			t.Errorf("DB permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestCreatePAT_ResponseOmitsRevokedAtAndExpiresDays verifies that the HTTP 201
// response JSON does not contain 'revoked_at' or 'expires_days' keys.
//
// Test Spec: TS-09-23
// Requirement: 09-REQ-5.4
func TestCreatePAT_ResponseOmitsRevokedAtAndExpiresDays(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["tokens:read"], "expires": 30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	// Parse as a raw map to check key presence.
	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("failed to parse response as map: %v\nbody: %s", err, rec.Body.String())
	}

	if _, exists := raw["revoked_at"]; exists {
		t.Error("response should not contain 'revoked_at' key for a newly created PAT")
	}

	if _, exists := raw["expires_days"]; exists {
		t.Error("response should not contain 'expires_days' key — internal field not exposed")
	}
}

// ========================================================================
// Task 4.2: Tests for duplicate names and transaction rollback
// Test Spec: TS-09-24, TS-09-26, TS-09-E7, TS-09-E8
// Requirements: 09-REQ-5.5, 09-REQ-5.7, 09-REQ-5.E1, 09-REQ-5.E2
// ========================================================================

// TestCreatePAT_DuplicateName verifies that two PATs with the same name can
// be created for the same user without error; both return HTTP 201 with
// distinct token_ids, and two rows exist in the database.
//
// Test Spec: TS-09-26
// Requirement: 09-REQ-5.7
func TestCreatePAT_DuplicateName(t *testing.T) {
	e, database := setupCreatePATServer(t)

	// Create first PAT with name "ci-deploy".
	rec1 := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["tokens:read"], "expires": 30}`)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first create: expected HTTP 201, got %d; body: %s",
			rec1.Code, rec1.Body.String())
	}

	var resp1 createPATResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("failed to parse first CreatePATResponse: %v", err)
	}

	// Create second PAT with same name "ci-deploy".
	rec2 := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "ci-deploy", "permissions": ["tokens:read"], "expires": 60}`)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("second create: expected HTTP 201, got %d; body: %s",
			rec2.Code, rec2.Body.String())
	}

	var resp2 createPATResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("failed to parse second CreatePATResponse: %v", err)
	}

	// token_ids must be distinct.
	if resp1.TokenID == resp2.TokenID {
		t.Errorf("expected distinct token_ids, got same: %q", resp1.TokenID)
	}

	// Verify two rows exist in the database with name "ci-deploy".
	var count int
	err := database.SqlDB.QueryRow(
		"SELECT COUNT(*) FROM pats WHERE name = ?", "ci-deploy",
	).Scan(&count)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if count != 2 {
		t.Errorf("expected 2 rows with name 'ci-deploy', got %d", count)
	}
}

// TestCreatePAT_TransactionRollback verifies that when the db.WithTx
// transaction fails, HTTP 500 is returned with message "internal server error"
// and no PAT row is persisted. The database is closed after server setup to
// simulate a transaction failure.
//
// Test Spec: TS-09-24, TS-09-E7
// Requirements: 09-REQ-5.5, 09-REQ-5.E1
func TestCreatePAT_TransactionRollback(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	// Insert a test user while the database is still open.
	insertTestUser(t, database.SqlDB, "test-user-uuid", "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(testUUID("test-user-uuid")))
	handler.RegisterRoutes(g)

	// Close the database AFTER server setup to simulate a DB/transaction failure.
	// Any db.WithTx call will now fail, triggering the rollback path.
	database.Close()

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["tokens:read"], "expires": 30}`)

	assertErrorResponse(t, rec, http.StatusInternalServerError, "internal server error")
}

// TestCreatePAT_GeneratedBeforeTransaction verifies that token generation
// (token_id and secret) occurs before the db.WithTx transaction opens so
// that a transaction failure discards the generated values cleanly without
// any intermediate state being partially visible. No token material should
// appear in the error response.
//
// Test Spec: TS-09-E8
// Requirement: 09-REQ-5.E2
func TestCreatePAT_GeneratedBeforeTransaction(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	// Insert a test user.
	insertTestUser(t, database.SqlDB, "test-user-uuid", "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(testUUID("test-user-uuid")))
	handler.RegisterRoutes(g)

	// Close the database to cause the WithTx transaction to fail.
	// Token generation should have already happened before the transaction.
	database.Close()

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["tokens:read"], "expires": 30}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected HTTP 500, got %d; body: %s", rec.Code, rec.Body.String())
	}

	// Verify no token material is present in the error response.
	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}

	if _, exists := raw["token"]; exists {
		t.Error("error response should not contain a 'token' field — " +
			"generated token must be discarded on failure")
	}

	if _, exists := raw["token_id"]; exists {
		t.Error("error response should not contain a 'token_id' field — " +
			"generated token_id must be discarded on failure")
	}
}

// ========================================================================
// Task 4.3: Edge case tests for crypto/rand failure
// Test Spec: TS-09-E2
// Requirement: 09-REQ-2.E1
// ========================================================================

// TestCreatePAT_RandFailure verifies that when crypto/rand fails during
// token generation, the CreatePAT handler returns HTTP 500 with message
// "internal server error", no token field in the response, and no rows
// in the pats table.
//
// Test Spec: TS-09-E2
// Requirement: 09-REQ-2.E1
func TestCreatePAT_RandFailure(t *testing.T) {
	e, database := setupCreatePATServer(t)

	// Override the random reader to simulate a crypto/rand failure.
	handlers.SetRandReader(iotest.ErrReader(errors.New("simulated rand failure")))
	defer handlers.SetRandReader(rand.Reader)

	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "test", "permissions": ["tokens:read"], "expires": 30}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected HTTP 500, got %d; body: %s", rec.Code, rec.Body.String())
	}

	assertErrorResponse(t, rec, http.StatusInternalServerError, "internal server error")

	// Verify no token field in the error response.
	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if _, exists := raw["token"]; exists {
		t.Error("error response should not contain a 'token' field when rand fails")
	}

	// Verify pats table has zero rows.
	var count int
	err := database.SqlDB.QueryRow("SELECT COUNT(*) FROM pats").Scan(&count)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if count != 0 {
		t.Errorf("expected 0 rows in pats table after rand failure, got %d", count)
	}
}

// ========================================================================
// Task 4.4: Property tests for secret storage invariant
// Test Spec: TS-09-P1
// Requirements: 09-REQ-5.1, 09-REQ-5.2
// ========================================================================

// TestPATSecretNeverPersisted_Property is a property-based test that creates
// N valid PATs with varying inputs and verifies after each creation that:
// 1. The pats table row has secret_hash == SHA-256(secret)
// 2. The plaintext secret does not appear in any row field
//
// Test Spec: TS-09-P1
// Requirements: 09-REQ-5.1, 09-REQ-5.2
func TestPATSecretNeverPersisted_Property(t *testing.T) {
	e, database := setupCreatePATServer(t)

	// Test with varying inputs: different names, permissions, and expires values.
	testCases := []struct {
		name    string
		perms   string
		expires int
	}{
		{"daily-build", `["users:read"]`, 30},
		{"staging-deploy", `["orgs:read","users:read"]`, 60},
		{"prod-monitor", `["tokens:read"]`, 90},
		{"permanent-key", `["users:read","orgs:read","tokens:read"]`, 0},
		{"short-name", `["keys:read"]`, 30},
		{"ci-runner", `["tokens:manage","tokens:read"]`, 60},
		{"read-only", `["keys:read","users:read","orgs:read"]`, 90},
		{"full-access", `["users:read","orgs:read","keys:read","keys:manage","tokens:read","tokens:manage"]`, 0},
	}

	for i, tc := range testCases {
		body := fmt.Sprintf(`{"name": %q, "permissions": %s, "expires": %d}`,
			tc.name, tc.perms, tc.expires)

		rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)

		if rec.Code != http.StatusCreated {
			t.Fatalf("iteration %d (%s): expected HTTP 201, got %d; body: %s",
				i, tc.name, rec.Code, rec.Body.String())
		}

		var resp createPATResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("iteration %d (%s): failed to parse CreatePATResponse: %v",
				i, tc.name, err)
		}

		// Extract the secret from the token string.
		secret := extractSecretFromToken(resp.Token)
		if secret == "" {
			t.Fatalf("iteration %d (%s): failed to extract secret from token %q",
				i, tc.name, resp.Token)
		}

		// Query all fields from the pats row.
		var (
			tokenID    string
			userID     string
			name       string
			secretHash string
			permsJSON  string
			createdAt  string
		)
		err := database.SqlDB.QueryRow(
			"SELECT token_id, user_id, name, secret_hash, permissions, created_at "+
				"FROM pats WHERE token_id = ?",
			resp.TokenID,
		).Scan(&tokenID, &userID, &name, &secretHash, &permsJSON, &createdAt)
		if err != nil {
			t.Fatalf("iteration %d (%s): failed to query pats table: %v",
				i, tc.name, err)
		}

		// Verify secret_hash == SHA-256(secret).
		expectedHash := sha256Hex(secret)
		if secretHash != expectedHash {
			t.Errorf("iteration %d (%s): secret_hash = %q, want SHA-256(secret) = %q",
				i, tc.name, secretHash, expectedHash)
		}

		// Verify the plaintext secret does not appear in any row field.
		rowFields := []string{tokenID, userID, name, secretHash, permsJSON, createdAt}
		for _, field := range rowFields {
			if field == secret {
				t.Errorf("iteration %d (%s): plaintext secret %q found in pats row field",
					i, tc.name, secret)
			}
		}
	}
}

// ========================================================================
// Task 5: Tests for ListPATs handler
// ========================================================================

// patResponse represents the JSON response for list, get, and revoke PAT
// operations — metadata only, never includes the plaintext secret.
type patResponse struct {
	TokenID     string   `json:"token_id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	ExpiresAt   *string  `json:"expires_at"`
	CreatedAt   string   `json:"created_at"`
	RevokedAt   *string  `json:"revoked_at"`
}

// setupListPATServer creates an Echo instance with PAT handler routes registered,
// API key auth middleware injected (which bypasses RequirePermission checks), and
// CacheMiddleware applied. A test user is inserted into the database.
// Returns the Echo instance and the db.DB handle.
func setupListPATServer(t *testing.T, userID string) (*echo.Echo, *db.DB) {
	t.Helper()

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Insert a test user so that PAT INSERT satisfies FK constraint.
	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test ListPATs")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(userID))
	handler.RegisterRoutes(g)

	return e, database
}

// setupListPATServerWithPATAuth creates an Echo instance with PAT handler routes
// registered, PAT auth middleware injected (with specified permissions), and
// CacheMiddleware applied. Returns the Echo instance and the db.DB handle.
func setupListPATServerWithPATAuth(t *testing.T, userID string, permissions []string) (*echo.Echo, *db.DB) {
	t.Helper()

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test ListPATs with PAT auth")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, permissions))
	handler.RegisterRoutes(g)

	return e, database
}

// sendGET sends an HTTP GET request with no body to the given Echo instance
// and returns the response recorder.
func sendGET(t *testing.T, e *echo.Echo, path string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	return rec
}

// sendDELETE sends an HTTP DELETE request with no body to the given Echo
// instance and returns the response recorder.
func sendDELETE(t *testing.T, e *echo.Echo, path string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodDelete, path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	return rec
}

// ========================================================================
// Task 5.1: Integration tests for ListPATs success cases
// Test Spec: TS-09-27, TS-09-28, TS-09-29, TS-09-30
// Requirements: 09-REQ-6.1, 09-REQ-6.2, 09-REQ-6.3, 09-REQ-6.4
// ========================================================================

// TestListPATs_Success verifies that GET /user/tokens returns HTTP 200 with a
// JSON array of PATResponse objects ordered by created_at DESC when the
// authenticated user has multiple PATs.
//
// Test Spec: TS-09-27
// Requirement: 09-REQ-6.1
func TestListPATs_Success(t *testing.T) {
	userID := testUUID("user-list-1")
	e, database := setupListPATServer(t, userID)

	// Insert 3 PATs at different timestamps.
	insertTestPAT(t, database.SqlDB, "aaaaaaaa", userID, "oldest-token",
		"hash1", `["tokens:read"]`, 90, nullStr("2024-04-01T00:00:00Z"), nullStrEmpty(), "2024-01-01T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "bbbbbbbb", userID, "middle-token",
		"hash2", `["tokens:read","users:read"]`, 60, nullStr("2024-05-01T00:00:00Z"), nullStrEmpty(), "2024-03-01T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "cccccccc", userID, "newest-token",
		"hash3", `["users:read"]`, 30, nullStr("2024-07-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	if len(pats) != 3 {
		t.Fatalf("expected 3 PATs, got %d", len(pats))
	}

	// Verify ordering: newest first (created_at DESC).
	for i := 0; i < len(pats)-1; i++ {
		createdI, errI := db.ParseTime(pats[i].CreatedAt)
		createdJ, errJ := db.ParseTime(pats[i+1].CreatedAt)
		if errI != nil || errJ != nil {
			t.Fatalf("failed to parse created_at: %v, %v", errI, errJ)
		}
		if createdI.Before(createdJ) {
			t.Errorf("PATs not in created_at DESC order: pats[%d].created_at=%s < pats[%d].created_at=%s",
				i, pats[i].CreatedAt, i+1, pats[i+1].CreatedAt)
		}
	}
}

// TestListPATs_IncludesExpiredAndRevoked verifies that GET /user/tokens includes
// all PATs regardless of status: active, expired, and revoked PATs all appear.
//
// Test Spec: TS-09-28
// Requirement: 09-REQ-6.2
func TestListPATs_IncludesExpiredAndRevoked(t *testing.T) {
	userID := testUUID("user-list-2")
	e, database := setupListPATServer(t, userID)

	// Active PAT: expires in the future, not revoked.
	insertTestPAT(t, database.SqlDB, "act11111", userID, "active-pat",
		"hash1", `["tokens:read"]`, 90, nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Expired PAT: expires_at in the past, not revoked.
	insertTestPAT(t, database.SqlDB, "exp22222", userID, "expired-pat",
		"hash2", `["tokens:read"]`, 30, nullStr("2020-01-01T00:00:00Z"), nullStrEmpty(), "2019-12-01T00:00:00Z")

	// Revoked PAT: revoked_at is set.
	insertTestPAT(t, database.SqlDB, "rev33333", userID, "revoked-pat",
		"hash3", `["tokens:read"]`, 60, nullStr("2025-01-01T00:00:00Z"), nullStr("2024-06-15T00:00:00Z"), "2024-05-01T00:00:00Z")

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	if len(pats) != 3 {
		t.Fatalf("expected 3 PATs (active + expired + revoked), got %d", len(pats))
	}

	// Count revoked PATs.
	var revokedCount int
	for _, p := range pats {
		if p.RevokedAt != nil {
			revokedCount++
		}
	}
	if revokedCount != 1 {
		t.Errorf("expected 1 revoked PAT, got %d", revokedCount)
	}

	// Count expired PATs (expires_at in the past).
	now := time.Now()
	var expiredCount int
	for _, p := range pats {
		if p.ExpiresAt != nil {
			expiresAt, err := db.ParseTime(*p.ExpiresAt)
			if err != nil {
				t.Fatalf("failed to parse expires_at %q: %v", *p.ExpiresAt, err)
			}
			if expiresAt.Before(now) {
				expiredCount++
			}
		}
	}
	if expiredCount < 1 {
		t.Errorf("expected at least 1 expired PAT, got %d", expiredCount)
	}
}

// TestListPATs_NoSecrets verifies that the GET /user/tokens response does not
// include secret_hash, plaintext token, or expires_days fields in any element.
//
// Test Spec: TS-09-29
// Requirement: 09-REQ-6.3
func TestListPATs_NoSecrets(t *testing.T) {
	userID := testUUID("user-list-3")
	e, database := setupListPATServer(t, userID)

	insertTestPAT(t, database.SqlDB, "nosec111", userID, "secret-check",
		"hash1", `["tokens:read"]`, 90, nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	// Parse as raw JSON array of maps to check key presence.
	var rawPats []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawPats); err != nil {
		t.Fatalf("failed to parse response as array of maps: %v\nbody: %s",
			err, rec.Body.String())
	}

	if len(rawPats) == 0 {
		t.Fatal("expected at least 1 PAT in response, got 0")
	}

	for i, pat := range rawPats {
		if _, exists := pat["secret_hash"]; exists {
			t.Errorf("pats[%d]: response should not contain 'secret_hash' key", i)
		}
		if _, exists := pat["token"]; exists {
			t.Errorf("pats[%d]: response should not contain 'token' key", i)
		}
		if _, exists := pat["expires_days"]; exists {
			t.Errorf("pats[%d]: response should not contain 'expires_days' key", i)
		}
	}
}

// TestListPATs_OtherUserTokensExcluded verifies that GET /user/tokens returns
// only PATs belonging to the authenticated user; PATs from other users are
// excluded from the result.
//
// Test Spec: TS-09-30
// Requirement: 09-REQ-6.4
func TestListPATs_OtherUserTokensExcluded(t *testing.T) {
	user1ID := testUUID("user-list-4a")
	user2ID := testUUID("user-list-4b")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Insert both test users.
	insertTestUser(t, database.SqlDB, user1ID, "user1", "user1@example.com", "github", "gh-1")
	insertTestUser(t, database.SqlDB, user2ID, "user2", "user2@example.com", "github", "gh-2")

	// Insert 2 PATs for user-1.
	insertTestPAT(t, database.SqlDB, "u1pat111", user1ID, "user1-pat-a",
		"hash1a", `["tokens:read"]`, 90, nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "u1pat222", user1ID, "user1-pat-b",
		"hash1b", `["users:read"]`, 60, nullStr("2025-02-01T00:00:00Z"), nullStrEmpty(), "2024-07-01T00:00:00Z")

	// Insert 3 PATs for user-2.
	insertTestPAT(t, database.SqlDB, "u2pat111", user2ID, "user2-pat-a",
		"hash2a", `["tokens:read"]`, 90, nullStr("2025-03-01T00:00:00Z"), nullStrEmpty(), "2024-08-01T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "u2pat222", user2ID, "user2-pat-b",
		"hash2b", `["users:read"]`, 60, nullStr("2025-04-01T00:00:00Z"), nullStrEmpty(), "2024-09-01T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "u2pat333", user2ID, "user2-pat-c",
		"hash2c", `["orgs:read"]`, 30, nullStr("2025-05-01T00:00:00Z"), nullStrEmpty(), "2024-10-01T00:00:00Z")

	// Set up server authenticated as user-1.
	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test ListPATs user isolation")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(user1ID))
	handler.RegisterRoutes(g)

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	// User-1 should see only their 2 PATs, not user-2's 3.
	if len(pats) != 2 {
		t.Fatalf("expected 2 PATs for user-1, got %d", len(pats))
	}

	// Verify each returned PAT belongs to user-1 by checking token_id.
	for _, p := range pats {
		var ownerID string
		err := database.SqlDB.QueryRow(
			"SELECT user_id FROM pats WHERE token_id = ?", p.TokenID,
		).Scan(&ownerID)
		if err != nil {
			t.Fatalf("failed to query owner for token_id %q: %v", p.TokenID, err)
		}
		if ownerID != user1ID {
			t.Errorf("PAT %q belongs to %q, expected %q", p.TokenID, ownerID, user1ID)
		}
	}
}

// ========================================================================
// Task 5.2: Tests for ListPATs edge cases and permissions
// Test Spec: TS-09-31, TS-09-E9, TS-09-E10
// Requirements: 09-REQ-6.5, 09-REQ-6.E1, 09-REQ-6.E2
// ========================================================================

// TestListPATs_RequiresTokensRead verifies that GET /user/tokens returns
// HTTP 403 when the credential is a PAT lacking the tokens:read permission.
//
// Test Spec: TS-09-31
// Requirement: 09-REQ-6.5
func TestListPATs_RequiresTokensRead(t *testing.T) {
	// PAT with only tokens:manage (no tokens:read).
	e, _ := setupListPATServerWithPATAuth(t, "user-perm-1", []string{"tokens:manage"})

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for PAT lacking tokens:read, got %d; body: %s",
			rec.Code, rec.Body.String())
	}
}

// TestListPATs_Empty verifies that GET /user/tokens returns HTTP 200 with an
// empty JSON array [] when the authenticated user has no PATs.
//
// Test Spec: TS-09-E9
// Requirement: 09-REQ-6.E1
func TestListPATs_Empty(t *testing.T) {
	e, _ := setupListPATServer(t, "user-empty-1")

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	if pats == nil {
		t.Fatal("expected empty array [], got null")
	}

	if len(pats) != 0 {
		t.Fatalf("expected 0 PATs, got %d", len(pats))
	}

	// Also verify the raw body is exactly "[]" (not "null").
	body := strings.TrimSpace(rec.Body.String())
	if body != "[]" {
		t.Errorf("expected body to be %q, got %q", "[]", body)
	}
}

// TestListPATs_DBError verifies that GET /user/tokens returns HTTP 500 with
// message "internal server error" when the database query fails.
//
// Test Spec: TS-09-E10
// Requirement: 09-REQ-6.E2
func TestListPATs_DBError(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	insertTestUser(t, database.SqlDB, "user-dberr-1", "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test ListPATs DB error")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(testUUID("user-dberr-1")))
	handler.RegisterRoutes(g)

	// Close the database AFTER setup to cause query failures.
	database.Close()

	rec := sendGET(t, e, "/user/tokens")

	assertErrorResponse(t, rec, http.StatusInternalServerError, "internal server error")
}

// TestListPATs_OrderByCreatedAtDesc verifies that GET /user/tokens returns PATs
// in descending chronological order by created_at timestamp.
//
// Requirement: 09-REQ-6.1
func TestListPATs_OrderByCreatedAtDesc(t *testing.T) {
	userID := testUUID("user-order-1")
	e, database := setupListPATServer(t, userID)

	// Insert PATs with intentionally non-sequential token_ids to ensure
	// ordering comes from created_at, not from insertion order or token_id.
	insertTestPAT(t, database.SqlDB, "zzzzzzzz", userID, "first-created",
		"hash1", `["tokens:read"]`, 90, nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-01-15T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "aaaaaaab", userID, "second-created",
		"hash2", `["tokens:read"]`, 90, nullStr("2025-06-01T00:00:00Z"), nullStrEmpty(), "2024-03-20T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "mmmmmmmm", userID, "third-created",
		"hash3", `["tokens:read"]`, 90, nullStr("2025-12-01T00:00:00Z"), nullStrEmpty(), "2024-09-10T00:00:00Z")

	rec := sendGET(t, e, "/user/tokens")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	if len(pats) != 3 {
		t.Fatalf("expected 3 PATs, got %d", len(pats))
	}

	// Verify descending order: newest first.
	// third-created (2024-09-10) > second-created (2024-03-20) > first-created (2024-01-15)
	expectedOrder := []string{"third-created", "second-created", "first-created"}
	for i, expectedName := range expectedOrder {
		if pats[i].Name != expectedName {
			t.Errorf("pats[%d].name = %q, want %q (expected created_at DESC order)",
				i, pats[i].Name, expectedName)
		}
	}
}

// ========================================================================
// Task 5.3: Property test for user isolation invariant
// Test Spec: TS-09-P2
// Requirements: 09-REQ-6.4, 09-REQ-7.1, 09-REQ-7.2, 09-REQ-7.E1,
//               09-REQ-8.1, 09-REQ-8.E2
// ========================================================================

// TestPATUserIsolation_Property is a property-based test that verifies user
// isolation: for any PAT belonging to user A, requests authenticated as
// user B (B != A) always return HTTP 404 for GET and DELETE, and the PAT
// never appears in user B's list response.
//
// Test Spec: TS-09-P2
// Requirements: 09-REQ-6.4, 09-REQ-7.1, 09-REQ-7.2, 09-REQ-7.E1,
//
//	09-REQ-8.1, 09-REQ-8.E2
func TestPATUserIsolation_Property(t *testing.T) {
	// Generate pairs of distinct users.
	userPairs := []struct {
		userA string
		userB string
	}{
		{"iso-user-a1", "iso-user-b1"},
		{"iso-user-a2", "iso-user-b2"},
		{"iso-user-a3", "iso-user-b3"},
	}

	for _, pair := range userPairs {
		t.Run(fmt.Sprintf("%s_vs_%s", pair.userA, pair.userB), func(t *testing.T) {
			database, err := db.OpenMemory()
			if err != nil {
				t.Fatalf("failed to open in-memory database: %v", err)
			}
			t.Cleanup(func() { database.Close() })

			// Convert to UUIDs for consistency between DB inserts and middleware.
			userAID := testUUID(pair.userA)
			userBID := testUUID(pair.userB)

			// Insert both users.
			insertTestUser(t, database.SqlDB, userAID, "userA",
				"a@example.com", "github", "gh-a")
			insertTestUser(t, database.SqlDB, userBID, "userB",
				"b@example.com", "github", "gh-b")

			// Create PATs for user A with different characteristics.
			userAPATs := []string{"isopataa", "isopatab", "isopatac"}
			for i, tokenID := range userAPATs {
				createdAt := fmt.Sprintf("2024-0%d-01T00:00:00Z", i+1)
				insertTestPAT(t, database.SqlDB, tokenID, userAID,
					fmt.Sprintf("userA-pat-%d", i),
					fmt.Sprintf("hash-a-%d", i),
					`["tokens:read"]`, 90, nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), createdAt)
			}

			// Set up server authenticated as user B (API key for full permissions).
			registry := auth.NewPermissionRegistry()
			handler := handlers.NewPATHandler(database, registry)
			if handler == nil {
				t.Fatal("NewPATHandler returned nil; cannot test user isolation")
			}

			e := echo.New()
			g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
			g.Use(nonAdminAuthMiddleware(userBID))
			handler.RegisterRoutes(g)

			// Verify GET /user/tokens/:token_id for each of userA's PATs returns 404.
			for _, tokenID := range userAPATs {
				rec := sendGET(t, e, "/user/tokens/"+tokenID)
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET /user/tokens/%s as userB: expected 404, got %d; body: %s",
						tokenID, rec.Code, rec.Body.String())
				}
				resp := parseErrorResponse(t, rec)
				if resp.Error.Message != "token not found" {
					t.Errorf("GET /user/tokens/%s as userB: expected message %q, got %q",
						tokenID, "token not found", resp.Error.Message)
				}
			}

			// Verify DELETE /user/tokens/:token_id for each of userA's PATs returns 404.
			for _, tokenID := range userAPATs {
				rec := sendDELETE(t, e, "/user/tokens/"+tokenID)
				if rec.Code != http.StatusNotFound {
					t.Errorf("DELETE /user/tokens/%s as userB: expected 404, got %d; body: %s",
						tokenID, rec.Code, rec.Body.String())
				}
				resp := parseErrorResponse(t, rec)
				if resp.Error.Message != "token not found" {
					t.Errorf("DELETE /user/tokens/%s as userB: expected message %q, got %q",
						tokenID, "token not found", resp.Error.Message)
				}
			}

			// Verify ListPATs as userB never returns userA's PATs.
			rec := sendGET(t, e, "/user/tokens")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /user/tokens as userB: expected 200, got %d; body: %s",
					rec.Code, rec.Body.String())
			}

			var pats []patResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
				t.Fatalf("failed to parse list response: %v\nbody: %s",
					err, rec.Body.String())
			}

			// User B has no PATs, so the list should be empty.
			if len(pats) != 0 {
				t.Errorf("expected 0 PATs for userB, got %d", len(pats))
				for _, p := range pats {
					t.Errorf("  unexpected PAT: token_id=%s name=%s", p.TokenID, p.Name)
				}
			}

			// Extra check: none of userA's token_ids appear in userB's list.
			userATokenSet := make(map[string]bool)
			for _, id := range userAPATs {
				userATokenSet[id] = true
			}
			for _, p := range pats {
				if userATokenSet[p.TokenID] {
					t.Errorf("userA's token_id %q appeared in userB's list response", p.TokenID)
				}
			}
		})
	}
}

// ========================================================================
// Task 6.1: Integration and unit tests for GetPAT
// Test Spec: TS-09-32, TS-09-33, TS-09-34, TS-09-E11, TS-09-E12
// Requirements: 09-REQ-7.1, 09-REQ-7.2, 09-REQ-7.3, 09-REQ-7.E1, 09-REQ-7.E2
// ========================================================================

// TestGetPAT_Success verifies that GET /user/tokens/:token_id returns HTTP 200
// with a PATResponse containing the correct metadata for a token belonging to
// the authenticated user. The response must NOT include the plaintext token
// or secret_hash fields.
//
// Test Spec: TS-09-32
// Requirement: 09-REQ-7.1
func TestGetPAT_Success(t *testing.T) {
	userID := testUUID("user-get-1")
	e, database := setupListPATServer(t, userID)

	// Insert a PAT with known attributes.
	insertTestPAT(t, database.SqlDB, "abc12345", userID, "ci-deploy",
		"hash-abc", `["tokens:read","users:read"]`, 90,
		nullStr("2025-04-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendGET(t, e, "/user/tokens/abc12345")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify token_id matches.
	if resp.TokenID != "abc12345" {
		t.Errorf("expected token_id %q, got %q", "abc12345", resp.TokenID)
	}

	// Verify name matches.
	if resp.Name != "ci-deploy" {
		t.Errorf("expected name %q, got %q", "ci-deploy", resp.Name)
	}

	// Verify permissions match and preserve order.
	expectedPerms := []string{"tokens:read", "users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d", len(expectedPerms), len(resp.Permissions))
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// Verify created_at is non-empty.
	if resp.CreatedAt == "" {
		t.Error("expected non-empty created_at")
	}

	// Verify expires_at is non-null.
	if resp.ExpiresAt == nil {
		t.Error("expected non-null expires_at")
	}

	// Verify response does NOT contain 'token' or 'secret_hash' keys.
	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("failed to parse response as map: %v", err)
	}
	if _, exists := raw["token"]; exists {
		t.Error("response should not contain 'token' key — only CreatePATResponse includes the plaintext token")
	}
	if _, exists := raw["secret_hash"]; exists {
		t.Error("response should not contain 'secret_hash' key")
	}
}

// TestGetPAT_NotFound verifies that GET /user/tokens/:token_id returns
// HTTP 404 with message "token not found" when the token_id does not exist
// for the authenticated user.
//
// Test Spec: TS-09-33
// Requirement: 09-REQ-7.2
func TestGetPAT_NotFound(t *testing.T) {
	e, _ := setupListPATServer(t, "user-get-nf")

	rec := sendGET(t, e, "/user/tokens/nonexistent")

	assertErrorResponse(t, rec, http.StatusNotFound, "token not found")
}

// TestGetPAT_RequiresTokensRead verifies that GET /user/tokens/:token_id
// returns HTTP 403 when the authenticated credential is a PAT lacking
// the tokens:read permission.
//
// Test Spec: TS-09-34
// Requirement: 09-REQ-7.3
func TestGetPAT_RequiresTokensRead(t *testing.T) {
	userID := testUUID("user-get-perm")
	// PAT with only tokens:manage — no tokens:read.
	e, database := setupListPATServerWithPATAuth(t, userID, []string{"tokens:manage"})

	insertTestPAT(t, database.SqlDB, "abc12345", userID, "test-pat",
		"hash-abc", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendGET(t, e, "/user/tokens/abc12345")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for PAT lacking tokens:read, got %d; body: %s",
			rec.Code, rec.Body.String())
	}
}

// TestGetPAT_OtherUserToken verifies that GET /user/tokens/:token_id returns
// HTTP 404 (not 403) when the token_id exists in the pats table but belongs
// to a different user, to avoid leaking token existence information.
//
// Test Spec: TS-09-E11
// Requirement: 09-REQ-7.E1
func TestGetPAT_OtherUserToken(t *testing.T) {
	user1ID := testUUID("user-get-a")
	user2ID := testUUID("user-get-b")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Insert both users.
	insertTestUser(t, database.SqlDB, user1ID, "user1", "user1@example.com", "github", "gh-1")
	insertTestUser(t, database.SqlDB, user2ID, "user2", "user2@example.com", "github", "gh-2")

	// Insert a PAT belonging to user-2.
	insertTestPAT(t, database.SqlDB, "user2pat1", user2ID, "user2-pat",
		"hash-u2", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Set up server authenticated as user-1.
	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test GetPAT cross-user isolation")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(user1ID))
	handler.RegisterRoutes(g)

	// User-1 requests user-2's PAT — should get 404, not 403.
	rec := sendGET(t, e, "/user/tokens/user2pat1")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected HTTP 404, got %d; body: %s", rec.Code, rec.Body.String())
	}
	resp := parseErrorResponse(t, rec)
	if resp.Error.Message != "token not found" {
		t.Errorf("expected message %q, got %q", "token not found", resp.Error.Message)
	}
}

// TestGetPAT_DBError verifies that GET /user/tokens/:token_id returns
// HTTP 500 with message "internal server error" when the database query
// fails with an error other than db.ErrNotFound.
//
// Test Spec: TS-09-E12
// Requirement: 09-REQ-7.E2
func TestGetPAT_DBError(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	insertTestUser(t, database.SqlDB, "user-get-dberr", "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test GetPAT DB error")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(testUUID("user-get-dberr")))
	handler.RegisterRoutes(g)

	// Close the database AFTER setup to cause query failures.
	database.Close()

	rec := sendGET(t, e, "/user/tokens/abc12345")

	assertErrorResponse(t, rec, http.StatusInternalServerError, "internal server error")
}

// ========================================================================
// Task 6.2: Integration tests for RevokePAT success and permission
// Test Spec: TS-09-35, TS-09-37, TS-09-38
// Requirements: 09-REQ-8.1, 09-REQ-8.3, 09-REQ-8.4
// ========================================================================

// TestRevokePAT_Success verifies that DELETE /user/tokens/:token_id issues
// a conditional UPDATE setting revoked_at and returns HTTP 200 with the
// updated PATResponse including a non-null revoked_at timestamp. The row
// must persist in the pats table with revoked_at set.
//
// Test Spec: TS-09-35
// Requirement: 09-REQ-8.1
func TestRevokePAT_Success(t *testing.T) {
	userID := testUUID("user-revoke-1")
	e, database := setupListPATServer(t, userID)

	// Insert an active (non-revoked) PAT.
	insertTestPAT(t, database.SqlDB, "abc12345", userID, "active-pat",
		"hash-abc", `["tokens:read","users:read"]`, 90,
		nullStr("2025-04-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendDELETE(t, e, "/user/tokens/abc12345")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify revoked_at is set in the response.
	if resp.RevokedAt == nil {
		t.Fatal("expected revoked_at to be non-null in response")
	}

	// Verify the token_id matches.
	if resp.TokenID != "abc12345" {
		t.Errorf("expected token_id %q, got %q", "abc12345", resp.TokenID)
	}

	// Verify the pats table row still exists with revoked_at set.
	var revokedAt sql.NullString
	err := database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "abc12345",
	).Scan(&revokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if !revokedAt.Valid {
		t.Fatal("expected revoked_at to be set in database, but it was NULL")
	}
}

// TestRevokePAT_RequiresTokensManage verifies that DELETE /user/tokens/:token_id
// returns HTTP 403 when the authenticated credential is a PAT lacking the
// tokens:manage permission. The token must remain unrevoked in the database.
//
// Test Spec: TS-09-37
// Requirement: 09-REQ-8.3
func TestRevokePAT_RequiresTokensManage(t *testing.T) {
	userID := testUUID("user-revoke-perm")
	// PAT with only tokens:read — no tokens:manage.
	e, database := setupListPATServerWithPATAuth(t, userID, []string{"tokens:read"})

	insertTestPAT(t, database.SqlDB, "abc12345", userID, "test-pat",
		"hash-abc", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendDELETE(t, e, "/user/tokens/abc12345")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for PAT lacking tokens:manage, got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	// Verify the PAT was NOT revoked in the database.
	var revokedAt sql.NullString
	err := database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "abc12345",
	).Scan(&revokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if revokedAt.Valid {
		t.Fatal("expected revoked_at to remain NULL after permission denial, but it was set")
	}
}

// TestRevokePAT_DoesNotDelete verifies that DELETE /user/tokens/:token_id
// does not remove the PAT row from the pats table; it only sets revoked_at.
// The record is preserved for audit purposes.
//
// Test Spec: TS-09-38
// Requirement: 09-REQ-8.4
func TestRevokePAT_DoesNotDelete(t *testing.T) {
	userID := testUUID("user-revoke-nodelete")
	e, database := setupListPATServer(t, userID)

	// Insert an active PAT.
	insertTestPAT(t, database.SqlDB, "abc12345", userID, "audit-trail-pat",
		"hash-abc", `["tokens:read"]`, 90,
		nullStr("2025-04-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendDELETE(t, e, "/user/tokens/abc12345")

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	// Verify the row still exists in the pats table.
	var tokenID string
	var revokedAt sql.NullString
	err := database.SqlDB.QueryRow(
		"SELECT token_id, revoked_at FROM pats WHERE token_id = ?", "abc12345",
	).Scan(&tokenID, &revokedAt)
	if err != nil {
		t.Fatalf("PAT row should still exist after revocation, but query failed: %v", err)
	}
	if tokenID != "abc12345" {
		t.Errorf("expected token_id %q, got %q", "abc12345", tokenID)
	}
	if !revokedAt.Valid {
		t.Error("expected revoked_at to be set after revocation, but it was NULL")
	}

	// Verify the total row count hasn't decreased.
	var count int
	err = database.SqlDB.QueryRow(
		"SELECT COUNT(*) FROM pats WHERE token_id = ?", "abc12345",
	).Scan(&count)
	if err != nil {
		t.Fatalf("failed to count pats rows: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 row for token_id 'abc12345' after revocation, got %d", count)
	}
}

// ========================================================================
// Task 6.3: Unit and integration tests for RevokePAT error cases and concurrency
// Test Spec: TS-09-36, TS-09-E13, TS-09-E14, TS-09-E15
// Requirements: 09-REQ-8.2, 09-REQ-8.E1, 09-REQ-8.E2, 09-REQ-8.E3
// ========================================================================

// TestRevokePAT_NotFound verifies that DELETE /user/tokens/:token_id returns
// HTTP 404 with message "token not found" when the token_id does not exist
// in the pats table for the authenticated user.
//
// Test Spec: TS-09-36
// Requirement: 09-REQ-8.2
func TestRevokePAT_NotFound(t *testing.T) {
	e, _ := setupListPATServer(t, "user-revoke-nf")

	rec := sendDELETE(t, e, "/user/tokens/missing00")

	assertErrorResponse(t, rec, http.StatusNotFound, "token not found")
}

// TestRevokePAT_AlreadyRevoked verifies that DELETE /user/tokens/:token_id
// returns HTTP 400 with message "token already revoked" when the token exists
// but its revoked_at is already set.
//
// Test Spec: TS-09-36
// Requirement: 09-REQ-8.2
func TestRevokePAT_AlreadyRevoked(t *testing.T) {
	userID := testUUID("user-revoke-already")
	e, database := setupListPATServer(t, userID)

	// Insert a revoked PAT.
	insertTestPAT(t, database.SqlDB, "revoked01", userID, "old-revoked-pat",
		"hash-rev", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStr("2024-08-01T00:00:00Z"), "2024-06-01T00:00:00Z")

	rec := sendDELETE(t, e, "/user/tokens/revoked01")

	assertErrorResponse(t, rec, http.StatusBadRequest, "token already revoked")
}

// TestRevokePAT_OtherUserToken verifies that DELETE /user/tokens/:token_id
// returns HTTP 404 (not 403) when the token_id exists but belongs to a
// different user, to avoid information leakage.
//
// Test Spec: TS-09-E14
// Requirement: 09-REQ-8.E2
func TestRevokePAT_OtherUserToken(t *testing.T) {
	user1ID := testUUID("user-revoke-a")
	user2ID := testUUID("user-revoke-b")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Insert both users.
	insertTestUser(t, database.SqlDB, user1ID, "user1", "user1@example.com", "github", "gh-1")
	insertTestUser(t, database.SqlDB, user2ID, "user2", "user2@example.com", "github", "gh-2")

	// Insert an active PAT belonging to user-2.
	insertTestPAT(t, database.SqlDB, "user2pat1", user2ID, "user2-pat",
		"hash-u2", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Set up server authenticated as user-1.
	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test RevokePAT cross-user isolation")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(user1ID))
	handler.RegisterRoutes(g)

	// User-1 attempts to revoke user-2's PAT — should get 404, not 403.
	rec := sendDELETE(t, e, "/user/tokens/user2pat1")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected HTTP 404, got %d; body: %s", rec.Code, rec.Body.String())
	}
	resp := parseErrorResponse(t, rec)
	if resp.Error.Message != "token not found" {
		t.Errorf("expected message %q, got %q", "token not found", resp.Error.Message)
	}

	// Verify user-2's PAT was NOT revoked.
	var revokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "user2pat1",
	).Scan(&revokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if revokedAt.Valid {
		t.Error("user-2's PAT should not be revoked by user-1's request")
	}
}

// TestRevokePAT_Concurrent verifies that when two concurrent DELETE requests
// arrive for the same token, exactly one receives HTTP 200 with revoked_at set,
// and the other receives HTTP 400 with "token already revoked". The revoked_at
// timestamp is set exactly once in the database.
//
// Test Spec: TS-09-E13
// Requirement: 09-REQ-8.E1
func TestRevokePAT_Concurrent(t *testing.T) {
	userID := testUUID("user-revoke-concurrent")
	e, database := setupListPATServer(t, userID)

	// Insert an active PAT.
	insertTestPAT(t, database.SqlDB, "concurpat", userID, "concurrent-test-pat",
		"hash-conc", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	const goroutines = 2
	results := make([]*httptest.ResponseRecorder, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodDelete, "/user/tokens/concurpat", nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			results[idx] = rec
		}(i)
	}

	wg.Wait()

	// Count success (200) and already-revoked (400) responses.
	successCount := 0
	alreadyRevokedCount := 0
	for _, rec := range results {
		switch rec.Code {
		case http.StatusOK:
			successCount++
			var resp patResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("failed to parse 200 response: %v", err)
			}
			if resp.RevokedAt == nil {
				t.Error("HTTP 200 response should have revoked_at set")
			}
		case http.StatusBadRequest:
			alreadyRevokedCount++
			resp := parseErrorResponse(t, rec)
			if resp.Error.Message != "token already revoked" {
				t.Errorf("expected message %q, got %q", "token already revoked", resp.Error.Message)
			}
		default:
			t.Errorf("unexpected HTTP status %d; body: %s", rec.Code, rec.Body.String())
		}
	}

	if successCount != 1 {
		t.Errorf("expected exactly 1 HTTP 200 response, got %d", successCount)
	}
	if alreadyRevokedCount != 1 {
		t.Errorf("expected exactly 1 HTTP 400 response, got %d", alreadyRevokedCount)
	}

	// Verify revoked_at is set exactly once in the database.
	var count int
	err := database.SqlDB.QueryRow(
		"SELECT COUNT(*) FROM pats WHERE token_id = ? AND revoked_at IS NOT NULL", "concurpat",
	).Scan(&count)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if count != 1 {
		t.Errorf("expected exactly 1 row with revoked_at set, got %d", count)
	}
}

// TestRevokePAT_DBError verifies that DELETE /user/tokens/:token_id returns
// HTTP 500 with message "internal server error" when the UPDATE or follow-up
// SELECT query fails with a database error.
//
// Test Spec: TS-09-E15
// Requirement: 09-REQ-8.E3
func TestRevokePAT_DBError(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	insertTestUser(t, database.SqlDB, "user-revoke-dberr", "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test RevokePAT DB error")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(testUUID("user-revoke-dberr")))
	handler.RegisterRoutes(g)

	// Close the database AFTER setup to cause UPDATE failures.
	database.Close()

	rec := sendDELETE(t, e, "/user/tokens/abc12345")

	assertErrorResponse(t, rec, http.StatusInternalServerError, "internal server error")
}

// ========================================================================
// Task 6.4: Property tests for revocation idempotency and Cache-Control
// Test Spec: TS-09-P5, TS-09-P7
// Requirements: 09-REQ-8.E1, 09-REQ-1.4
// ========================================================================

// TestRevocationIdempotency_Property is a property-based test that dispatches
// N concurrent DELETE /user/tokens/:token_id requests for the same active PAT
// and verifies: exactly 1 receives HTTP 200, N-1 receive HTTP 400 with
// message "token already revoked", and revoked_at is set exactly once in
// the database.
//
// Test Spec: TS-09-P5
// Requirements: 09-REQ-8.1, 09-REQ-8.2, 09-REQ-8.E1
func TestRevocationIdempotency_Property(t *testing.T) {
	// Test with varying concurrency levels.
	for _, n := range []int{2, 5, 10} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			userID := testUUID("user-idem-prop")
			tokenID := fmt.Sprintf("idem%04d", n)

			e, database := setupListPATServer(t, userID)

			// Insert an active PAT.
			insertTestPAT(t, database.SqlDB, tokenID, userID, "idempotency-test",
				"hash-idem", `["tokens:read"]`, 90,
				nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

			results := make([]*httptest.ResponseRecorder, n)
			var wg sync.WaitGroup
			wg.Add(n)

			for i := 0; i < n; i++ {
				go func(idx int) {
					defer wg.Done()
					req := httptest.NewRequest(http.MethodDelete, "/user/tokens/"+tokenID, nil)
					rec := httptest.NewRecorder()
					e.ServeHTTP(rec, req)
					results[idx] = rec
				}(i)
			}

			wg.Wait()

			successCount := 0
			alreadyRevokedCount := 0
			for _, rec := range results {
				switch rec.Code {
				case http.StatusOK:
					successCount++
				case http.StatusBadRequest:
					alreadyRevokedCount++
					resp := parseErrorResponse(t, rec)
					if resp.Error.Message != "token already revoked" {
						t.Errorf("expected message %q, got %q",
							"token already revoked", resp.Error.Message)
					}
				default:
					t.Errorf("unexpected HTTP status %d; body: %s", rec.Code, rec.Body.String())
				}
			}

			if successCount != 1 {
				t.Errorf("expected exactly 1 HTTP 200, got %d", successCount)
			}
			if alreadyRevokedCount != n-1 {
				t.Errorf("expected %d HTTP 400 responses, got %d", n-1, alreadyRevokedCount)
			}

			// Verify revoked_at is set exactly once.
			var count int
			err := database.SqlDB.QueryRow(
				"SELECT COUNT(*) FROM pats WHERE token_id = ? AND revoked_at IS NOT NULL", tokenID,
			).Scan(&count)
			if err != nil {
				t.Fatalf("failed to query pats table: %v", err)
			}
			if count != 1 {
				t.Errorf("expected 1 row with revoked_at set, got %d", count)
			}
		})
	}
}

// TestCacheControlHeader_Property is a property-based test that sends a
// variety of valid and invalid requests to all four PAT endpoints and verifies
// that every response includes the Cache-Control: no-store header, regardless
// of HTTP status code (2xx, 4xx, or 5xx).
//
// Test Spec: TS-09-P7
// Requirement: 09-REQ-1.4
//
// NOTE: This is the original group-6 cache-control property test.
// See also TestCacheControl below (group-7, TS-09-4) for the spec-driven
// integration variant.
func TestCacheControlHeader_Property(t *testing.T) {
	userID := testUUID("user-cache-prop")
	e, database := setupListPATServer(t, userID)

	// Insert PATs for various test scenarios.
	insertTestPAT(t, database.SqlDB, "cacheact1", userID, "active-cache-test",
		"hash-cc1", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")
	insertTestPAT(t, database.SqlDB, "cacherev1", userID, "revoked-cache-test",
		"hash-cc2", `["tokens:read"]`, 90,
		nullStr("2025-01-01T00:00:00Z"), nullStr("2024-08-01T00:00:00Z"), "2024-06-01T00:00:00Z")

	// Define a set of requests covering various status codes across all endpoints.
	requests := []struct {
		label  string
		method string
		path   string
		body   string
	}{
		// POST /user/tokens — valid request (should be 201)
		{"POST valid", http.MethodPost, "/user/tokens",
			`{"name":"cache-test","permissions":["tokens:read"],"expires":30}`},
		// POST /user/tokens — invalid request body (should be 400)
		{"POST invalid-json", http.MethodPost, "/user/tokens", "not json"},
		// POST /user/tokens — missing name (should be 400)
		{"POST missing-name", http.MethodPost, "/user/tokens",
			`{"permissions":["tokens:read"]}`},
		// GET /user/tokens — list (should be 200)
		{"GET list", http.MethodGet, "/user/tokens", ""},
		// GET /user/tokens/:token_id — existing (should be 200)
		{"GET existing", http.MethodGet, "/user/tokens/cacheact1", ""},
		// GET /user/tokens/:token_id — not found (should be 404)
		{"GET notfound", http.MethodGet, "/user/tokens/nonexistent", ""},
		// DELETE /user/tokens/:token_id — active token (should be 200)
		{"DELETE active", http.MethodDelete, "/user/tokens/cacheact1", ""},
		// DELETE /user/tokens/:token_id — already revoked (should be 400)
		{"DELETE already-revoked", http.MethodDelete, "/user/tokens/cacherev1", ""},
		// DELETE /user/tokens/:token_id — not found (should be 404)
		{"DELETE notfound", http.MethodDelete, "/user/tokens/nonexistent", ""},
	}

	for _, req := range requests {
		t.Run(req.label, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if req.body != "" {
				rec = sendJSON(t, e, req.method, req.path, req.body)
			} else {
				switch req.method {
				case http.MethodGet:
					rec = sendGET(t, e, req.path)
				case http.MethodDelete:
					rec = sendDELETE(t, e, req.path)
				default:
					t.Fatalf("unsupported method %q for no-body request", req.method)
				}
			}

			cacheControl := rec.Header().Get("Cache-Control")
			if cacheControl != "no-store" {
				t.Errorf("HTTP %d %s %s: Cache-Control = %q, want %q",
					rec.Code, req.method, req.path, cacheControl, "no-store")
			}
		})
	}
}

// ========================================================================
// Task 7.1: End-to-end integration tests for PAT lifecycle flows
// Test Spec: TS-09-39, TS-09-40, TS-09-41, TS-09-E16
// Requirements: 09-REQ-9.1, 09-REQ-9.2, 09-REQ-9.3, 09-REQ-9.E1
// ========================================================================

// TestCreateAndListPATs verifies the end-to-end flow: create 3 PATs, list them,
// and verify all 3 are present in created_at DESC order.
//
// Requirements: 09-REQ-5.1, 09-REQ-6.1
func TestCreateAndListPATs(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	// Create 3 PATs with distinct names.
	names := []string{"first-pat", "second-pat", "third-pat"}
	var createdTokenIDs []string

	for _, name := range names {
		body := fmt.Sprintf(`{"name": %q, "permissions": ["tokens:read"], "expires": 30}`, name)
		rec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %q: expected HTTP 201, got %d; body: %s",
				name, rec.Code, rec.Body.String())
		}

		var resp createPATResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("create %q: failed to parse response: %v", name, err)
		}
		createdTokenIDs = append(createdTokenIDs, resp.TokenID)
	}

	// List all PATs.
	rec := sendGET(t, e, "/user/tokens")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("list: failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	if len(pats) != 3 {
		t.Fatalf("expected 3 PATs in list, got %d", len(pats))
	}

	// Verify created_at DESC order.
	for i := 0; i < len(pats)-1; i++ {
		createdI, errI := db.ParseTime(pats[i].CreatedAt)
		createdJ, errJ := db.ParseTime(pats[i+1].CreatedAt)
		if errI != nil || errJ != nil {
			t.Fatalf("failed to parse created_at: %v, %v", errI, errJ)
		}
		if createdI.Before(createdJ) {
			t.Errorf("PATs not in created_at DESC order: pats[%d]=%s < pats[%d]=%s",
				i, pats[i].CreatedAt, i+1, pats[i+1].CreatedAt)
		}
	}

	// Verify all created token_ids are present in the list.
	listedIDs := make(map[string]bool)
	for _, p := range pats {
		listedIDs[p.TokenID] = true
	}
	for _, id := range createdTokenIDs {
		if !listedIDs[id] {
			t.Errorf("created token_id %q not found in list response", id)
		}
	}
}

// TestCreateAndGetPAT verifies the end-to-end flow: create a PAT, then get it
// by token_id and verify that the metadata matches the creation response.
//
// Requirements: 09-REQ-5.1, 09-REQ-7.1
func TestCreateAndGetPAT(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	// Create a PAT.
	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "get-test-pat", "permissions": ["tokens:read", "users:read"], "expires": 60}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var createResp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("create: failed to parse response: %v", err)
	}

	// Get the PAT by token_id.
	rec = sendGET(t, e, "/user/tokens/"+createResp.TokenID)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var getResp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("get: failed to parse response: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify metadata matches creation response.
	if getResp.TokenID != createResp.TokenID {
		t.Errorf("token_id: get=%q, create=%q", getResp.TokenID, createResp.TokenID)
	}
	if getResp.Name != createResp.Name {
		t.Errorf("name: get=%q, create=%q", getResp.Name, createResp.Name)
	}
	if len(getResp.Permissions) != len(createResp.Permissions) {
		t.Fatalf("permissions length: get=%d, create=%d",
			len(getResp.Permissions), len(createResp.Permissions))
	}
	for i, perm := range getResp.Permissions {
		if perm != createResp.Permissions[i] {
			t.Errorf("permissions[%d]: get=%q, create=%q", i, perm, createResp.Permissions[i])
		}
	}
	if getResp.CreatedAt != createResp.CreatedAt {
		t.Errorf("created_at: get=%q, create=%q", getResp.CreatedAt, createResp.CreatedAt)
	}

	// Get response should not contain the plaintext token.
	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("get: failed to parse raw response: %v", err)
	}
	if _, exists := raw["token"]; exists {
		t.Error("get response should not contain 'token' key")
	}
}

// TestCreateAndRevokePAT verifies the end-to-end flow: create a PAT, revoke it,
// then GET to verify revoked_at is set.
//
// Requirements: 09-REQ-5.1, 09-REQ-8.1
func TestCreateAndRevokePAT(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	// Create a PAT.
	rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
		`{"name": "revoke-test-pat", "permissions": ["tokens:read"], "expires": 30}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var createResp createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("create: failed to parse response: %v", err)
	}

	// Revoke the PAT.
	rec = sendDELETE(t, e, "/user/tokens/"+createResp.TokenID)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke: expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var revokeResp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &revokeResp); err != nil {
		t.Fatalf("revoke: failed to parse response: %v", err)
	}

	if revokeResp.RevokedAt == nil {
		t.Fatal("revoke: expected non-null revoked_at in revoke response")
	}

	// Get the revoked PAT and verify revoked_at is set.
	rec = sendGET(t, e, "/user/tokens/"+createResp.TokenID)
	if rec.Code != http.StatusOK {
		t.Fatalf("get after revoke: expected HTTP 200, got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var getResp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("get after revoke: failed to parse response: %v", err)
	}

	if getResp.RevokedAt == nil {
		t.Fatal("get after revoke: expected non-null revoked_at")
	}
}

// TestListPATs_IncludesExpiredVisible verifies that GET /user/tokens includes
// expired PATs (expires_at in the past) without filtering them out. The expired
// PAT should appear with its original expires_at value.
//
// Test Spec: TS-09-39
// Requirement: 09-REQ-9.1
func TestListPATs_IncludesExpiredVisible(t *testing.T) {
	userID := testUUID("user-expired-vis")
	e, database := setupListPATServer(t, userID)

	// Insert an expired PAT (expires_at in the past).
	insertTestPAT(t, database.SqlDB, "expvis01", userID, "expired-visible-pat",
		"hash-ev", `["tokens:read"]`, 30,
		nullStr("2020-06-01T00:00:00Z"), nullStrEmpty(), "2020-05-01T00:00:00Z")

	// Insert an active PAT for contrast.
	insertTestPAT(t, database.SqlDB, "actvis01", userID, "active-visible-pat",
		"hash-av", `["tokens:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-01-01T00:00:00Z")

	// List PATs.
	listRec := sendGET(t, e, "/user/tokens")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list: expected HTTP 200, got %d; body: %s",
			listRec.Code, listRec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("list: failed to parse response: %v", err)
	}

	// Verify the expired PAT is present in the list.
	found := false
	for _, p := range pats {
		if p.TokenID == "expvis01" {
			found = true
			if p.ExpiresAt == nil {
				t.Error("expired PAT should have non-null expires_at")
			} else {
				expiresAt, err := db.ParseTime(*p.ExpiresAt)
				if err != nil {
					t.Fatalf("failed to parse expires_at: %v", err)
				}
				if !expiresAt.Before(time.Now()) {
					t.Error("expired PAT's expires_at should be in the past")
				}
			}
		}
	}
	if !found {
		t.Error("expired PAT (expvis01) not found in list response")
	}

	// Also verify via GetPAT.
	getRec := sendGET(t, e, "/user/tokens/expvis01")
	if getRec.Code != http.StatusOK {
		t.Fatalf("get expired: expected HTTP 200, got %d; body: %s",
			getRec.Code, getRec.Body.String())
	}

	var getResp patResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("get expired: failed to parse response: %v", err)
	}

	if getResp.ExpiresAt == nil {
		t.Error("get expired: expected non-null expires_at")
	} else {
		expiresAt, err := db.ParseTime(*getResp.ExpiresAt)
		if err != nil {
			t.Fatalf("get expired: failed to parse expires_at: %v", err)
		}
		if !expiresAt.Before(time.Now()) {
			t.Error("get expired: expires_at should be in the past")
		}
	}
}

// TestGetPAT_IncludesRevokedVisible verifies that GET /user/tokens/:token_id
// and GET /user/tokens include revoked PATs (revoked_at is non-null) without
// filtering them out.
//
// Test Spec: TS-09-40
// Requirement: 09-REQ-9.2
func TestGetPAT_IncludesRevokedVisible(t *testing.T) {
	userID := testUUID("user-revoked-vis")
	e, database := setupListPATServer(t, userID)

	// Insert a revoked PAT.
	insertTestPAT(t, database.SqlDB, "revvis01", userID, "revoked-visible-pat",
		"hash-rv", `["tokens:read"]`, 90,
		nullStr("2025-06-01T00:00:00Z"), nullStr("2024-07-01T00:00:00Z"), "2024-03-01T00:00:00Z")

	// List PATs — revoked PAT should be present.
	listRec := sendGET(t, e, "/user/tokens")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list: expected HTTP 200, got %d; body: %s",
			listRec.Code, listRec.Body.String())
	}

	var pats []patResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &pats); err != nil {
		t.Fatalf("list: failed to parse response: %v", err)
	}

	revokedFound := false
	for _, p := range pats {
		if p.TokenID == "revvis01" {
			revokedFound = true
			if p.RevokedAt == nil {
				t.Error("revoked PAT in list should have non-null revoked_at")
			}
		}
	}
	if !revokedFound {
		t.Error("revoked PAT (revvis01) not found in list response")
	}

	// Get the revoked PAT directly.
	getRec := sendGET(t, e, "/user/tokens/revvis01")
	if getRec.Code != http.StatusOK {
		t.Fatalf("get revoked: expected HTTP 200, got %d; body: %s",
			getRec.Code, getRec.Body.String())
	}

	var getResp patResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("get revoked: failed to parse response: %v", err)
	}

	if getResp.RevokedAt == nil {
		t.Error("get revoked: expected non-null revoked_at")
	}
}

// TestGetPAT_ExpiredNotRejectedByHandler verifies that the GetPAT handler
// itself does not perform token expiry checks. When the auth middleware is
// stubbed to allow the request through, GetPAT returns the expired PAT
// metadata normally (HTTP 200). Expiry enforcement is solely the auth
// middleware's responsibility.
//
// Test Spec: TS-09-41
// Requirement: 09-REQ-9.3
func TestGetPAT_ExpiredNotRejectedByHandler(t *testing.T) {
	userID := testUUID("user-expired-handler")
	// Using API key auth middleware (which stubs through the auth middleware).
	e, database := setupListPATServer(t, userID)

	// Insert an expired PAT.
	insertTestPAT(t, database.SqlDB, "exphand01", userID, "expired-handler-test",
		"hash-eh", `["tokens:read"]`, 30,
		nullStr("2020-01-01T00:00:00Z"), nullStrEmpty(), "2019-12-01T00:00:00Z")

	// GET the expired PAT — should return 200, not reject at handler level.
	rec := sendGET(t, e, "/user/tokens/exphand01")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for expired PAT (handler should not reject), got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp.TokenID != "exphand01" {
		t.Errorf("expected token_id %q, got %q", "exphand01", resp.TokenID)
	}
}

// TestBlockedUser_RejectedByMiddleware verifies that blocked user requests are
// rejected by the auth middleware before any PAT handler code executes. The
// PAT lifecycle handlers themselves do NOT check blocked status.
//
// This test uses the real auth middleware with a blocked user and a real API key
// credential to verify that the middleware returns HTTP 403 before the
// handler runs.
//
// Test Spec: TS-09-E16
// Requirement: 09-REQ-9.E1
func TestBlockedUser_RejectedByMiddleware(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	registry := auth.NewPermissionRegistry()

	// Insert a blocked user.
	blockedUserID := testUUID("blocked-user-1")
	insertTestUserWithStatus(t, database.SqlDB, blockedUserID, "blockeduser",
		"blocked@example.com", "github", "gh-blocked", "blocked")

	// Insert an API key for the blocked user. The key_id must not contain
	// underscores because parseToken splits on the first underscore after
	// the prefix to separate key_id from secret.
	secretHash := sha256Hex("testsecretforblocked")
	_, err = database.SqlDB.Exec(
		`INSERT INTO api_keys (key_id, user_id, secret_hash, expires_days, created_at) VALUES (?, ?, ?, ?, ?)`,
		"blkkey01", blockedUserID, secretHash, 0, "2024-01-01T00:00:00Z",
	)
	if err != nil {
		t.Fatalf("failed to insert API key for blocked user: %v", err)
	}

	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Set up with real auth middleware (not the stub).
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(auth.NewAuthMiddleware(database, registry))
	handler.RegisterRoutes(g)

	// Construct a valid API key token for the blocked user.
	token := apikit.TokenPrefix + "_" + "blkkey01" + "_" + "testsecretforblocked"

	// Send a GET /user/tokens request as the blocked user.
	req := httptest.NewRequest(http.MethodGet, "/user/tokens", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	// Auth middleware should reject the blocked user with HTTP 403.
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for blocked user (rejected by middleware), got %d; body: %s",
			rec.Code, rec.Body.String())
	}
}

// ========================================================================
// Task 7.2: Authentication and Cache-Control integration tests
// Test Spec: TS-09-3, TS-09-4
// Requirements: 09-REQ-1.3, 09-REQ-1.4
// ========================================================================

// TestAllEndpoints_Unauthenticated verifies that all four PAT endpoints return
// HTTP 401 when no Authorization header is provided. The auth middleware rejects
// the request before any handler code executes.
//
// Test Spec: TS-09-3
// Requirement: 09-REQ-1.3
func TestAllEndpoints_Unauthenticated(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	registry := auth.NewPermissionRegistry()

	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Set up with real auth middleware (not the stub).
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(auth.NewAuthMiddleware(database, registry))
	handler.RegisterRoutes(g)

	endpoints := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/user/tokens"},
		{http.MethodGet, "/user/tokens"},
		{http.MethodGet, "/user/tokens/abc12345"},
		{http.MethodDelete, "/user/tokens/abc12345"},
	}

	for _, ep := range endpoints {
		t.Run(ep.method+"_"+ep.path, func(t *testing.T) {
			req := httptest.NewRequest(ep.method, ep.path, nil)
			// No Authorization header set.
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: expected HTTP 401, got %d; body: %s",
					ep.method, ep.path, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestCacheControl verifies that all four PAT endpoints return the
// Cache-Control: no-store header on both success and error responses.
//
// Test Spec: TS-09-4
// Requirement: 09-REQ-1.4
func TestCacheControl(t *testing.T) {
	e, _ := setupCreatePATServer(t)

	requests := []struct {
		label  string
		method string
		path   string
		body   string
	}{
		// POST /user/tokens — valid body (HTTP 201).
		{"POST valid", http.MethodPost, "/user/tokens",
			`{"name":"cache-test","permissions":["tokens:read"],"expires":30}`},
		// POST /user/tokens — invalid body (HTTP 400).
		{"POST invalid", http.MethodPost, "/user/tokens",
			`{"permissions":["tokens:read"]}`},
		// GET /user/tokens — list (HTTP 200).
		{"GET list", http.MethodGet, "/user/tokens", ""},
		// GET /user/tokens/:token_id — nonexistent (HTTP 404).
		{"GET nonexistent", http.MethodGet, "/user/tokens/nonexistent", ""},
		// DELETE /user/tokens/:token_id — nonexistent (HTTP 404).
		{"DELETE nonexistent", http.MethodDelete, "/user/tokens/nonexistent", ""},
	}

	for _, req := range requests {
		t.Run(req.label, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if req.body != "" {
				rec = sendJSON(t, e, req.method, req.path, req.body)
			} else {
				switch req.method {
				case http.MethodGet:
					rec = sendGET(t, e, req.path)
				case http.MethodDelete:
					rec = sendDELETE(t, e, req.path)
				default:
					t.Fatalf("unsupported method %q", req.method)
				}
			}

			cacheControl := rec.Header().Get("Cache-Control")
			if cacheControl != "no-store" {
				t.Errorf("HTTP %d %s %s: Cache-Control = %q, want %q",
					rec.Code, req.method, req.path, cacheControl, "no-store")
			}
		})
	}
}

// TestPATPermissionCheck_Read verifies that GET /user/tokens and
// GET /user/tokens/:token_id require the tokens:read permission.
// A PAT credential with tokens:read should succeed (HTTP 200),
// while one without should receive HTTP 403.
//
// Requirements: 09-REQ-6.5, 09-REQ-7.3
func TestPATPermissionCheck_Read(t *testing.T) {
	userID := testUUID("user-perm-read")

	// PAT with tokens:read — should succeed.
	t.Run("with_tokens_read", func(t *testing.T) {
		e, database := setupListPATServerWithPATAuth(t, userID, []string{"tokens:read"})

		insertTestPAT(t, database.SqlDB, "permrd01", userID, "perm-read-pat",
			"hash-pr", `["tokens:read"]`, 90,
			nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

		// List.
		rec := sendGET(t, e, "/user/tokens")
		if rec.Code != http.StatusOK {
			t.Errorf("list: expected HTTP 200, got %d", rec.Code)
		}

		// Get.
		rec = sendGET(t, e, "/user/tokens/permrd01")
		if rec.Code != http.StatusOK {
			t.Errorf("get: expected HTTP 200, got %d", rec.Code)
		}
	})

	// PAT without tokens:read — should get 403.
	t.Run("without_tokens_read", func(t *testing.T) {
		e, database := setupListPATServerWithPATAuth(t, userID, []string{"tokens:manage"})

		insertTestPAT(t, database.SqlDB, "permrd02", userID, "perm-read-pat-2",
			"hash-pr2", `["tokens:read"]`, 90,
			nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

		// List.
		rec := sendGET(t, e, "/user/tokens")
		if rec.Code != http.StatusForbidden {
			t.Errorf("list: expected HTTP 403, got %d", rec.Code)
		}

		// Get.
		rec = sendGET(t, e, "/user/tokens/permrd02")
		if rec.Code != http.StatusForbidden {
			t.Errorf("get: expected HTTP 403, got %d", rec.Code)
		}
	})
}

// TestPATPermissionCheck_Manage verifies that POST /user/tokens and
// DELETE /user/tokens/:token_id require the tokens:manage permission.
// A PAT credential with tokens:manage should succeed, while one without
// should receive HTTP 403.
//
// Requirements: 09-REQ-5.6, 09-REQ-8.3
func TestPATPermissionCheck_Manage(t *testing.T) {
	userID := testUUID("user-perm-manage")

	// PAT with tokens:manage — POST should succeed.
	t.Run("create_with_tokens_manage", func(t *testing.T) {
		e, _ := setupCreatePATServerWithPATAuth(t, []string{"tokens:manage", "tokens:read"})

		rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
			`{"name":"perm-test","permissions":["tokens:read"],"expires":30}`)
		if rec.Code != http.StatusCreated {
			t.Errorf("create: expected HTTP 201, got %d; body: %s",
				rec.Code, rec.Body.String())
		}
	})

	// PAT without tokens:manage — POST should fail.
	t.Run("create_without_tokens_manage", func(t *testing.T) {
		e, _ := setupCreatePATServerWithPATAuth(t, []string{"tokens:read"})

		rec := sendJSON(t, e, http.MethodPost, "/user/tokens",
			`{"name":"perm-test","permissions":["tokens:read"],"expires":30}`)
		if rec.Code != http.StatusForbidden {
			t.Errorf("create: expected HTTP 403, got %d; body: %s",
				rec.Code, rec.Body.String())
		}
	})

	// PAT with tokens:manage — DELETE should succeed.
	t.Run("revoke_with_tokens_manage", func(t *testing.T) {
		e, database := setupListPATServerWithPATAuth(t, userID, []string{"tokens:manage"})

		insertTestPAT(t, database.SqlDB, "permmg01", userID, "manage-revoke-pat",
			"hash-mg", `["tokens:read"]`, 90,
			nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

		rec := sendDELETE(t, e, "/user/tokens/permmg01")
		if rec.Code != http.StatusOK {
			t.Errorf("revoke: expected HTTP 200, got %d; body: %s",
				rec.Code, rec.Body.String())
		}
	})

	// PAT without tokens:manage — DELETE should fail.
	t.Run("revoke_without_tokens_manage", func(t *testing.T) {
		e, database := setupListPATServerWithPATAuth(t, userID, []string{"tokens:read"})

		insertTestPAT(t, database.SqlDB, "permmg02", userID, "manage-revoke-pat-2",
			"hash-mg2", `["tokens:read"]`, 90,
			nullStr("2025-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

		rec := sendDELETE(t, e, "/user/tokens/permmg02")
		if rec.Code != http.StatusForbidden {
			t.Errorf("revoke: expected HTTP 403, got %d; body: %s",
				rec.Code, rec.Body.String())
		}
	})
}

// ========================================================================
// Task 7.3: Permissions insertion order property test
// Test Spec: TS-09-P3
// Requirement: 09-REQ-5.3
// ========================================================================

// ========================================================================
// Spec 17 — PAT Permission Updates
// Task Group 1: Failing tests for tokens:write, route wiring,
// permission checks, token guards, and permission validation.
// ========================================================================

// setupPermissionUpdateServer creates an Echo instance with PAT handler routes
// registered, the specified auth middleware injected, and CacheMiddleware
// applied. A test user is inserted with a target PAT already present in the
// database. Returns the Echo instance, the database handle, and the target
// PAT's token_id.
func setupPermissionUpdateServer(t *testing.T, userID string, middleware echo.MiddlewareFunc) (*echo.Echo, *db.DB, string) {
	t.Helper()

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(middleware)
	handler.RegisterRoutes(g)

	// Insert a target PAT owned by the user with a known set of permissions.
	targetTokenID := "tgt12345"
	insertTestPAT(t, database.SqlDB, targetTokenID, userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	return e, database, targetTokenID
}

// ========================================================================
// Task 1.2: Unit tests for route registration on PATHandler
// Test Spec: TS-17-3
// Requirements: 17-REQ-2.1
// ========================================================================

// TestRegisterRoutes_PermissionEndpoints verifies that RegisterRoutes
// registers PUT, PATCH, and DELETE on /user/tokens/:token_id/permissions,
// making all three routes reachable via the Echo router.
//
// Test Spec: TS-17-3
// Requirement: 17-REQ-2.1
func TestRegisterRoutes_PermissionEndpoints(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	defer database.Close()

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil; cannot test RegisterRoutes")
	}

	e := echo.New()
	g := e.Group("")
	handler.RegisterRoutes(g)

	// Expected new routes that must be registered.
	expected := map[string]bool{
		"PUT /user/tokens/:token_id/permissions":    false,
		"PATCH /user/tokens/:token_id/permissions":  false,
		"DELETE /user/tokens/:token_id/permissions": false,
	}

	routes := e.Routes()
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if _, ok := expected[key]; ok {
			expected[key] = true
		}
	}

	for key, registered := range expected {
		if !registered {
			t.Errorf("expected route %q was not registered", key)
		}
	}
}

// ========================================================================
// Task 1.3: Unit tests for common permission check
// Test Spec: TS-17-4, TS-17-5, TS-17-6
// Requirements: 17-REQ-3.1, 17-REQ-3.2, 17-REQ-3.3, 17-REQ-3.E1
// ========================================================================

// TestPermUpdate_PATWithTokensWrite_Allowed verifies that a PAT caller
// holding tokens:write is allowed past the permission check on all three
// permission modification endpoints.
//
// Test Spec: TS-17-4
// Requirement: 17-REQ-3.1
func TestPermUpdate_PATWithTokensWrite_Allowed(t *testing.T) {
	userID := testUUID("perm-update-tw")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["users:read"]}`)
			if rec.Code == http.StatusForbidden {
				t.Errorf("%s: expected to pass permission check (not 403), got 403; body: %s",
					method, rec.Body.String())
			}
		})
	}
}

// TestPermUpdate_PATWithTokensManageOnly_Allowed verifies that a PAT
// caller holding tokens:manage (but not tokens:write) is allowed past
// the permission check on all three permission modification endpoints.
//
// Test Spec: TS-17-5
// Requirement: 17-REQ-3.2
func TestPermUpdate_PATWithTokensManageOnly_Allowed(t *testing.T) {
	userID := testUUID("perm-update-tm")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:manage", "users:read"}))

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["users:read"]}`)
			if rec.Code == http.StatusForbidden {
				t.Errorf("%s: expected to pass permission check (not 403), got 403; body: %s",
					method, rec.Body.String())
			}
		})
	}
}

// TestPermUpdate_APIKey_Allowed verifies that an API key caller bypasses
// the permission check and is allowed to proceed on all three permission
// modification endpoints.
//
// Test Spec: TS-17-6
// Requirement: 17-REQ-3.3
func TestPermUpdate_APIKey_Allowed(t *testing.T) {
	userID := testUUID("perm-update-apikey")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		nonAdminAuthMiddleware(userID))

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["users:read"]}`)
			if rec.Code == http.StatusForbidden {
				t.Errorf("%s: API key caller should not get 403, got 403; body: %s",
					method, rec.Body.String())
			}
		})
	}
}

// TestPermUpdate_PATWithNeitherPermission_Forbidden verifies that a PAT
// caller holding neither tokens:write nor tokens:manage receives HTTP 403
// on all three permission modification endpoints.
//
// Test Spec: 17-REQ-3.E1
// Requirement: 17-REQ-3.E1
func TestPermUpdate_PATWithNeitherPermission_Forbidden(t *testing.T) {
	userID := testUUID("perm-update-noperm")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"users:read", "orgs:read"}))

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["users:read"]}`)
			assertErrorResponse(t, rec, http.StatusForbidden, "insufficient permissions")
		})
	}
}

// ========================================================================
// Task 1.4: Unit tests for common token lookup and guard checks
// Test Spec: TS-17-7, TS-17-8, TS-17-9
// Requirements: 17-REQ-4.1, 17-REQ-4.2, 17-REQ-4.3, 17-REQ-4.E1
// ========================================================================

// TestPermUpdate_TokenNotFound verifies that a modification request
// with a nonexistent token_id returns HTTP 404 with
// {error: {code: 404, message: "token not found"}}.
//
// Test Spec: TS-17-7
// Requirement: 17-REQ-4.1
func TestPermUpdate_TokenNotFound(t *testing.T) {
	userID := testUUID("perm-update-notfound")
	e, _, _ := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/nonexistent-token-id/permissions",
				`{"permissions": ["users:read"]}`)
			assertErrorResponse(t, rec, http.StatusNotFound, "token not found")
		})
	}
}

// TestPermUpdate_OtherUserToken verifies that a modification request
// for a token belonging to another user returns HTTP 404 (not 403)
// to prevent user enumeration.
//
// Test Spec: TS-17-7
// Requirement: 17-REQ-4.E1
func TestPermUpdate_OtherUserToken(t *testing.T) {
	user1ID := testUUID("perm-update-user1")
	user2ID := testUUID("perm-update-user2")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, user1ID, "user1", "user1@example.com", "github", "gh-1")
	insertTestUser(t, database.SqlDB, user2ID, "user2", "user2@example.com", "github", "gh-2")

	// Insert a PAT belonging to user-2.
	insertTestPAT(t, database.SqlDB, "u2token1", user2ID, "user2-pat",
		"hash-u2", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Server authenticated as user-1.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(user1ID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/u2token1/permissions",
				`{"permissions": ["users:read"]}`)
			assertErrorResponse(t, rec, http.StatusNotFound, "token not found")
		})
	}
}

// TestPermUpdate_RevokedToken verifies that a modification request on
// a revoked token returns HTTP 400 with "token is revoked".
//
// Test Spec: TS-17-8
// Requirement: 17-REQ-4.2
func TestPermUpdate_RevokedToken(t *testing.T) {
	userID := testUUID("perm-update-revoked")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	// Insert a revoked PAT.
	insertTestPAT(t, database.SqlDB, "revtok01", userID, "revoked-pat",
		"hash-rev", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStr("2024-06-15T00:00:00Z"), "2024-06-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/revtok01/permissions",
				`{"permissions": ["users:read"]}`)
			assertErrorResponse(t, rec, http.StatusBadRequest, "token is revoked")
		})
	}
}

// TestPermUpdate_ExpiredToken verifies that a modification request on
// an expired token (expires_at in the past) returns HTTP 400 with
// "token is expired".
//
// Test Spec: TS-17-9
// Requirement: 17-REQ-4.3
func TestPermUpdate_ExpiredToken(t *testing.T) {
	userID := testUUID("perm-update-expired")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	// Insert an expired PAT (expires_at in the past, not revoked).
	insertTestPAT(t, database.SqlDB, "exptok01", userID, "expired-pat",
		"hash-exp", `["users:read"]`, 30,
		nullStr("2020-01-01T00:00:00Z"), nullStrEmpty(), "2019-12-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	methods := []string{http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/exptok01/permissions",
				`{"permissions": ["users:read"]}`)
			assertErrorResponse(t, rec, http.StatusBadRequest, "token is expired")
		})
	}
}

// ========================================================================
// Task 1.5: Unit tests for common permission validation (replace, add, remove)
// Test Spec: TS-17-10, TS-17-11, TS-17-12
// Requirements: 17-REQ-5.1, 17-REQ-5.2, 17-REQ-5.3
// ========================================================================

// TestPermUpdate_InvalidPermissionFormat_NoColon verifies that a replace
// request with a permission string containing no colon returns HTTP 400
// with "invalid permission format: usersread".
//
// Test Spec: TS-17-10, 17-REQ-5.E1
// Requirement: 17-REQ-5.1
func TestPermUpdate_InvalidPermissionFormat_NoColon(t *testing.T) {
	userID := testUUID("perm-update-nocolon")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	// Test on PUT (replace) and PATCH (add) — both should reject.
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["usersread"]}`)
			assertErrorResponse(t, rec, http.StatusBadRequest, "invalid permission format: usersread")
		})
	}
}

// TestPermUpdate_InvalidPermissionFormat_TwoColons verifies that a replace
// request with a permission string containing two colons returns HTTP 400
// with "invalid permission format: users:read:extra".
//
// Test Spec: 17-REQ-5.E2
// Requirement: 17-REQ-5.1
func TestPermUpdate_InvalidPermissionFormat_TwoColons(t *testing.T) {
	userID := testUUID("perm-update-twocolon")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["users:read:extra"]}`)
			assertErrorResponse(t, rec, http.StatusBadRequest, "invalid permission format: users:read:extra")
		})
	}
}

// TestPermUpdate_UnknownPermission verifies that a replace or add request
// with a validly formatted but unregistered permission returns HTTP 400
// with "unknown permission: widgets:destroy".
//
// Test Spec: TS-17-11, 17-REQ-5.E3
// Requirement: 17-REQ-5.2
func TestPermUpdate_UnknownPermission(t *testing.T) {
	userID := testUUID("perm-update-unknown")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			rec := sendJSON(t, e, method,
				"/user/tokens/"+targetTokenID+"/permissions",
				`{"permissions": ["widgets:destroy"]}`)
			assertErrorResponse(t, rec, http.StatusBadRequest, "unknown permission: widgets:destroy")
		})
	}
}

// TestPermUpdate_Remove_UnregisteredPermission_Ignored verifies that a
// DELETE (remove) request with a validly formatted but unregistered
// permission silently ignores it and proceeds successfully, leaving the
// target token's existing permissions unchanged.
//
// Test Spec: TS-17-12
// Requirement: 17-REQ-5.3
func TestPermUpdate_Remove_UnregisteredPermission_Ignored(t *testing.T) {
	userID := testUUID("perm-update-rem-unreg")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": ["widgets:destroy"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 when removing unregistered permission (silently ignore), got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	// Verify the response still contains the original permissions.
	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestPermUpdate_Remove_MalformedPermission_Rejected verifies that a
// DELETE (remove) request with a malformed permission string (no colon)
// returns HTTP 400 even though unregistered permissions are silently
// ignored.
//
// Test Spec: TS-17-12
// Requirement: 17-REQ-5.3
func TestPermUpdate_Remove_MalformedPermission_Rejected(t *testing.T) {
	userID := testUUID("perm-update-rem-malformed")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": ["usersread"]}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "invalid permission format: usersread")
}

// TestPermissionsInsertionOrder_Property is a property-based test that creates
// PATs with all permutations of ['users:read', 'orgs:read', 'tokens:read'] and
// verifies that the permissions array order is preserved through the full
// lifecycle: create response, list response, get response, and revoke response.
//
// Test Spec: TS-09-P3
// Requirements: 09-REQ-5.3, 09-REQ-6.1, 09-REQ-7.1, 09-REQ-8.1
func TestPermissionsInsertionOrder_Property(t *testing.T) {
	// All permutations of 3 permissions = 6 orderings.
	perms := []string{"users:read", "orgs:read", "tokens:read"}
	permutations := [][]string{
		{perms[0], perms[1], perms[2]},
		{perms[0], perms[2], perms[1]},
		{perms[1], perms[0], perms[2]},
		{perms[1], perms[2], perms[0]},
		{perms[2], perms[0], perms[1]},
		{perms[2], perms[1], perms[0]},
	}

	e, _ := setupCreatePATServer(t)

	for i, permOrder := range permutations {
		t.Run(fmt.Sprintf("permutation_%d", i), func(t *testing.T) {
			// Build the request body with this permission order.
			permsJSON := mustMarshalJSON(permOrder)
			body := fmt.Sprintf(`{"name":"order-test-%d","permissions":%s,"expires":30}`,
				i, permsJSON)

			// Step 1: Create PAT.
			createRec := sendJSON(t, e, http.MethodPost, "/user/tokens", body)
			if createRec.Code != http.StatusCreated {
				t.Fatalf("create: expected HTTP 201, got %d; body: %s",
					createRec.Code, createRec.Body.String())
			}

			var createResp createPATResponse
			if err := json.Unmarshal(createRec.Body.Bytes(), &createResp); err != nil {
				t.Fatalf("create: failed to parse response: %v", err)
			}

			// Verify create response permissions order matches input.
			if len(createResp.Permissions) != len(permOrder) {
				t.Fatalf("create: expected %d permissions, got %d",
					len(permOrder), len(createResp.Permissions))
			}
			for j, perm := range createResp.Permissions {
				if perm != permOrder[j] {
					t.Errorf("create: permissions[%d] = %q, want %q", j, perm, permOrder[j])
				}
			}

			// Step 2: List PATs and find this one.
			listRec := sendGET(t, e, "/user/tokens")
			if listRec.Code != http.StatusOK {
				t.Fatalf("list: expected HTTP 200, got %d", listRec.Code)
			}

			var allPats []patResponse
			if err := json.Unmarshal(listRec.Body.Bytes(), &allPats); err != nil {
				t.Fatalf("list: failed to parse response: %v", err)
			}

			var listPAT *patResponse
			for idx := range allPats {
				if allPats[idx].TokenID == createResp.TokenID {
					listPAT = &allPats[idx]
					break
				}
			}
			if listPAT == nil {
				t.Fatalf("list: created token_id %q not found", createResp.TokenID)
			}

			if len(listPAT.Permissions) != len(permOrder) {
				t.Fatalf("list: expected %d permissions, got %d",
					len(permOrder), len(listPAT.Permissions))
			}
			for j, perm := range listPAT.Permissions {
				if perm != permOrder[j] {
					t.Errorf("list: permissions[%d] = %q, want %q", j, perm, permOrder[j])
				}
			}

			// Step 3: Get the PAT by token_id.
			getRec := sendGET(t, e, "/user/tokens/"+createResp.TokenID)
			if getRec.Code != http.StatusOK {
				t.Fatalf("get: expected HTTP 200, got %d", getRec.Code)
			}

			var getResp patResponse
			if err := json.Unmarshal(getRec.Body.Bytes(), &getResp); err != nil {
				t.Fatalf("get: failed to parse response: %v", err)
			}

			if len(getResp.Permissions) != len(permOrder) {
				t.Fatalf("get: expected %d permissions, got %d",
					len(permOrder), len(getResp.Permissions))
			}
			for j, perm := range getResp.Permissions {
				if perm != permOrder[j] {
					t.Errorf("get: permissions[%d] = %q, want %q", j, perm, permOrder[j])
				}
			}

			// Step 4: Revoke the PAT and check revoke response permissions.
			revokeRec := sendDELETE(t, e, "/user/tokens/"+createResp.TokenID)
			if revokeRec.Code != http.StatusOK {
				t.Fatalf("revoke: expected HTTP 200, got %d; body: %s",
					revokeRec.Code, revokeRec.Body.String())
			}

			var revokeResp patResponse
			if err := json.Unmarshal(revokeRec.Body.Bytes(), &revokeResp); err != nil {
				t.Fatalf("revoke: failed to parse response: %v", err)
			}

			if len(revokeResp.Permissions) != len(permOrder) {
				t.Fatalf("revoke: expected %d permissions, got %d",
					len(permOrder), len(revokeResp.Permissions))
			}
			for j, perm := range revokeResp.Permissions {
				if perm != permOrder[j] {
					t.Errorf("revoke: permissions[%d] = %q, want %q", j, perm, permOrder[j])
				}
			}
		})
	}
}

// ========================================================================
// Spec 17 — PAT Permission Updates
// Task Group 2: Failing tests for privilege escalation,
// replacePATPermissions, and addPATPermissions handlers.
// ========================================================================

// ========================================================================
// Task 2.1: Unit tests for privilege escalation check (replace and add)
// Test Spec: TS-17-13, TS-17-14, TS-17-15, TS-17-16
// Requirements: 17-REQ-6.1, 17-REQ-6.2, 17-REQ-6.3, 17-REQ-6.4
// ========================================================================

// TestPermUpdate_Escalation_PATReplace_Blocked verifies that a PAT caller
// attempting to replace permissions with a permission not held by their own
// PAT is rejected with HTTP 403 'cannot grant permission: <permission>'.
//
// Test Spec: TS-17-13
// Requirement: 17-REQ-6.1
func TestPermUpdate_Escalation_PATReplace_Blocked(t *testing.T) {
	userID := testUUID("escalation-replace-blocked")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	// Caller PAT has permissions ["tokens:write", "users:read"]
	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	// Target PAT exists with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "escrepl1", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Attempt to replace with ["orgs:write"] which caller does NOT hold.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/escrepl1/permissions",
		`{"permissions": ["orgs:write"]}`)

	assertErrorResponse(t, rec, http.StatusForbidden, "cannot grant permission: orgs:write")
}

// TestPermUpdate_Escalation_PATAdd_Blocked verifies that a PAT caller
// attempting to add a permission not held by their own PAT is rejected
// with HTTP 403 'cannot grant permission: <permission>'.
//
// Test Spec: TS-17-14
// Requirement: 17-REQ-6.2
func TestPermUpdate_Escalation_PATAdd_Blocked(t *testing.T) {
	userID := testUUID("escalation-add-blocked")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	// Caller PAT has permissions ["tokens:write", "users:read"]
	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	// Target PAT exists with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "escadd01", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Attempt to add ["orgs:write"] which caller does NOT hold.
	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/escadd01/permissions",
		`{"permissions": ["orgs:write"]}`)

	assertErrorResponse(t, rec, http.StatusForbidden, "cannot grant permission: orgs:write")
}

// TestPermUpdate_Escalation_APIKeyReplace_Skipped verifies that an API key
// caller skips the privilege escalation check on replace and can set any
// registered permission.
//
// Test Spec: TS-17-15
// Requirement: 17-REQ-6.3
func TestPermUpdate_Escalation_APIKeyReplace_Skipped(t *testing.T) {
	userID := testUUID("escalation-apikey-replace")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// API key auth — no permission restrictions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(userID))
	handler.RegisterRoutes(g)

	// Target PAT exists with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "apikrepl", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// API key can set any registered permission, including orgs:write and tokens:manage.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/apikrepl/permissions",
		`{"permissions": ["orgs:write", "tokens:manage"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for API key replace, got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"orgs:write", "tokens:manage"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestPermUpdate_Escalation_RemoveSkipsCheck verifies that a PAT caller
// using the DELETE (remove) endpoint skips the privilege escalation check
// entirely and can remove any permission, even one not held by the caller.
//
// Test Spec: TS-17-16
// Requirement: 17-REQ-6.4
func TestPermUpdate_Escalation_RemoveSkipsCheck(t *testing.T) {
	userID := testUUID("escalation-remove-skip")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller PAT has only ["tokens:write"] — notably does NOT hold orgs:write.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Target PAT exists with permissions ["users:read", "orgs:write"]
	insertTestPAT(t, database.SqlDB, "remskip1", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:write"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Remove ["orgs:write"] — caller doesn't hold it, but remove skips escalation.
	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remskip1/permissions",
		`{"permissions": ["orgs:write"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for remove (no escalation check), got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestPermUpdate_Escalation_PATReplace_SubsetAllowed verifies that a PAT
// caller replacing permissions on their own token with a subset of their
// own PAT's permissions is allowed — keeping or reducing permissions never
// triggers the escalation guard.
//
// Test Spec: TS-17-13 (edge case 17-REQ-6.E1)
// Requirement: 17-REQ-6.E1
func TestPermUpdate_Escalation_PATReplace_SubsetAllowed(t *testing.T) {
	userID := testUUID("escalation-replace-subset")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller PAT holds ["tokens:write", "users:read", "orgs:read"]
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT exists with permissions ["users:read", "orgs:read"]
	insertTestPAT(t, database.SqlDB, "subsrepl", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Replace with subset ["users:read"] — caller holds all of these.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/subsrepl/permissions",
		`{"permissions": ["users:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for subset replace, got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if len(resp.Permissions) != 1 || resp.Permissions[0] != "users:read" {
		t.Errorf("expected permissions [\"users:read\"], got %v", resp.Permissions)
	}
}

// TestPermUpdate_Escalation_PATReplace_ExistingPermsNoCheck verifies that
// when a PAT caller replaces permissions and the new set contains only
// permissions already on the target token (no new permissions being added),
// the escalation guard is NOT triggered even if the caller doesn't hold them.
//
// Test Spec: TS-17-13 (edge case 17-REQ-6.E3)
// Requirement: 17-REQ-6.E3
func TestPermUpdate_Escalation_PATReplace_ExistingPermsNoCheck(t *testing.T) {
	userID := testUUID("escalation-replace-existing")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller PAT holds ["tokens:write"] only — does NOT hold "orgs:read".
	// But the target token already has "orgs:read" — so replacing with it
	// should not trigger escalation, since it's not a new permission.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Target PAT has ["users:read", "orgs:read"]
	insertTestPAT(t, database.SqlDB, "existrpl", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Replace with ["orgs:read"] — already on target, so no escalation.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/existrpl/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 when replacing with existing-only permissions, got %d; body: %s",
			rec.Code, rec.Body.String())
	}
}

// ========================================================================
// Task 2.2: Unit tests for PUT replacePATPermissions — success paths
// Test Spec: TS-17-17, TS-17-18, TS-17-19
// Requirements: 17-REQ-7.1, 17-REQ-7.2, 17-REQ-7.3
// ========================================================================

// TestReplacePATPermissions_Success verifies that a valid PUT request replaces
// the token's permissions with the new set and returns HTTP 200 with an
// updated PATResponse.
//
// Test Spec: TS-17-17
// Requirement: 17-REQ-7.1
func TestReplacePATPermissions_Success(t *testing.T) {
	userID := testUUID("replace-success")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write, users:read, orgs:write permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:write"}))
	handler.RegisterRoutes(g)

	// Target PAT exists with permissions ["users:read", "orgs:read"]
	insertTestPAT(t, database.SqlDB, "rplsucc1", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Replace with ["orgs:write"]
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/rplsucc1/permissions",
		`{"permissions": ["orgs:write"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify permissions are replaced.
	expectedPerms := []string{"orgs:write"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// Verify revoked_at is null (not auto-revoked since non-empty).
	if resp.RevokedAt != nil {
		t.Errorf("expected revoked_at to be null, got %q", *resp.RevokedAt)
	}

	// Verify database reflects the update.
	var permJSON string
	err = database.SqlDB.QueryRow(
		"SELECT permissions FROM pats WHERE token_id = ?", "rplsucc1",
	).Scan(&permJSON)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	var dbPerms []string
	if err := json.Unmarshal([]byte(permJSON), &dbPerms); err != nil {
		t.Fatalf("failed to parse permissions JSON from DB: %v", err)
	}
	if len(dbPerms) != 1 || dbPerms[0] != "orgs:write" {
		t.Errorf("expected DB permissions [\"orgs:write\"], got %v", dbPerms)
	}
}

// TestReplacePATPermissions_EmptyArray_AutoRevokes verifies that a PUT
// request with an empty permissions array auto-revokes the token and returns
// HTTP 200 with revoked_at set.
//
// Test Spec: TS-17-18
// Requirement: 17-REQ-7.2
func TestReplacePATPermissions_EmptyArray_AutoRevokes(t *testing.T) {
	userID := testUUID("replace-empty-autorevoke")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write permission.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"] and revoked_at NULL.
	insertTestPAT(t, database.SqlDB, "rplempty", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Replace with empty array.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/rplempty/permissions",
		`{"permissions": []}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify permissions are empty.
	if len(resp.Permissions) != 0 {
		t.Errorf("expected empty permissions, got %v", resp.Permissions)
	}

	// Verify revoked_at is non-null (auto-revoked).
	if resp.RevokedAt == nil {
		t.Fatal("expected revoked_at to be non-null after auto-revocation")
	}

	// Verify the database also has revoked_at set.
	var revokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "rplempty",
	).Scan(&revokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if !revokedAt.Valid {
		t.Fatal("expected revoked_at to be set in database after auto-revocation")
	}
}

// TestReplacePATPermissions_IdenticalSet_Idempotent verifies that a PUT
// request where the new permissions set is identical to the current set
// still proceeds and returns HTTP 200 with the unchanged permissions.
//
// Test Spec: TS-17-19
// Requirement: 17-REQ-7.3
func TestReplacePATPermissions_IdenticalSet_Idempotent(t *testing.T) {
	userID := testUUID("replace-identical")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write and users:read permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"].
	insertTestPAT(t, database.SqlDB, "rplident", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Replace with the same permissions.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/rplident/permissions",
		`{"permissions": ["users:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// ========================================================================
// Task 2.3: Unit tests for PUT replacePATPermissions — empty/null/absent
// Test Spec: TS-17-17, TS-17-27
// Requirements: 17-REQ-7, 17-REQ-10
// ========================================================================

// TestReplacePATPermissions_AbsentPermissionsField verifies that a PUT
// request with an absent 'permissions' field (nil slice) returns HTTP 400
// with 'permissions are required'.
//
// Test Spec: TS-17-17 (edge case 17-REQ-7.E1)
// Requirement: 17-REQ-7.E1
func TestReplacePATPermissions_AbsentPermissionsField(t *testing.T) {
	userID := testUUID("replace-absent-perms")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	// Send body with no permissions field.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestReplacePATPermissions_NullPermissionsField verifies that a PUT
// request with permissions: null returns HTTP 400 with 'permissions are required'.
//
// Test Spec: TS-17-17 (edge case 17-REQ-7.E1)
// Requirement: 17-REQ-7.E1
func TestReplacePATPermissions_NullPermissionsField(t *testing.T) {
	userID := testUUID("replace-null-perms")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": null}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestReplacePATPermissions_MalformedJSON verifies that a PUT request with
// malformed JSON body returns HTTP 400 with 'invalid request body'.
//
// Test Spec: TS-17-17 (edge case 17-REQ-7.E2)
// Requirement: 17-REQ-7.E2
func TestReplacePATPermissions_MalformedJSON(t *testing.T) {
	userID := testUUID("replace-malformed-json")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/"+targetTokenID+"/permissions",
		`not valid json {`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "invalid request body")
}

// TestReplacePATPermissions_AutoRevocation_DBVerified verifies that when a
// replace operation results in an empty permissions set, revoked_at is set
// in both the response body and the database row within the same transaction.
//
// Test Spec: TS-17-27
// Requirement: 17-REQ-10.1
func TestReplacePATPermissions_AutoRevocation_DBVerified(t *testing.T) {
	userID := testUUID("replace-autorevoke-db")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"] and revoked_at NULL.
	insertTestPAT(t, database.SqlDB, "ardb0001", userID, "autorevoke-db-pat",
		"hash-ardb", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Replace with empty array.
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/ardb0001/permissions",
		`{"permissions": []}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify revoked_at is non-null in the response.
	if resp.RevokedAt == nil {
		t.Fatal("expected revoked_at to be non-null in response")
	}

	// Verify revoked_at is set in the database.
	var dbRevokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "ardb0001",
	).Scan(&dbRevokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if !dbRevokedAt.Valid {
		t.Fatal("expected revoked_at to be set in database, but it was NULL")
	}

	// Verify permissions are empty in the database.
	var permJSON string
	err = database.SqlDB.QueryRow(
		"SELECT permissions FROM pats WHERE token_id = ?", "ardb0001",
	).Scan(&permJSON)
	if err != nil {
		t.Fatalf("failed to query permissions: %v", err)
	}
	var dbPerms []string
	if err := json.Unmarshal([]byte(permJSON), &dbPerms); err != nil {
		t.Fatalf("failed to parse DB permissions: %v", err)
	}
	if len(dbPerms) != 0 {
		t.Errorf("expected empty permissions in DB, got %v", dbPerms)
	}
}

// ========================================================================
// Task 2.4: Unit tests for PATCH addPATPermissions — success paths
// Test Spec: TS-17-20, TS-17-21, TS-17-22
// Requirements: 17-REQ-8.1, 17-REQ-8.2, 17-REQ-8.3
// ========================================================================

// TestAddPATPermissions_NewPermissions verifies that a valid PATCH request
// adds new permissions to the existing set and returns HTTP 200 with the
// merged permissions.
//
// Test Spec: TS-17-20
// Requirement: 17-REQ-8.1
func TestAddPATPermissions_NewPermissions(t *testing.T) {
	userID := testUUID("add-new-perms")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write, users:read, and orgs:read permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "addnew01", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Add ["orgs:read"]
	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addnew01/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify merged permissions: existing ["users:read"] + new ["orgs:read"]
	expectedPerms := []string{"users:read", "orgs:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestAddPATPermissions_AlreadyPresent_Idempotent verifies that a PATCH
// request where all permissions are already present on the token is
// idempotent and returns HTTP 200 with unchanged permissions.
//
// Test Spec: TS-17-21
// Requirement: 17-REQ-8.2
func TestAddPATPermissions_AlreadyPresent_Idempotent(t *testing.T) {
	userID := testUUID("add-idempotent")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write, users:read, and orgs:read permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read", "orgs:read"]
	insertTestPAT(t, database.SqlDB, "addidemp", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Add ["users:read"] which is already present.
	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addidemp/permissions",
		`{"permissions": ["users:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify permissions unchanged (no duplicates).
	expectedPerms := []string{"users:read", "orgs:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestAddPATPermissions_MixNewAndExisting verifies that a PATCH request
// with a mix of new and already-present permissions appends only the new
// ones, preserving insertion order for existing permissions.
//
// Test Spec: TS-17-22
// Requirement: 17-REQ-8.3
func TestAddPATPermissions_MixNewAndExisting(t *testing.T) {
	userID := testUUID("add-mix-new-existing")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write, users:read, and orgs:read permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "addmix01", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Add ["users:read", "orgs:read"] — users:read already present, orgs:read new.
	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addmix01/permissions",
		`{"permissions": ["users:read", "orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify: existing first, new appended.
	expectedPerms := []string{"users:read", "orgs:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// Verify no duplicates: count occurrences of "users:read".
	count := 0
	for _, p := range resp.Permissions {
		if p == "users:read" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected 'users:read' to appear exactly once, got %d times", count)
	}
}

// TestAddPATPermissions_NeverAutoRevokes verifies that the addPATPermissions
// handler never triggers auto-revocation because adding permissions always
// results in a non-empty set.
//
// Test Spec: TS-17-28
// Requirement: 17-REQ-10.2
func TestAddPATPermissions_NeverAutoRevokes(t *testing.T) {
	userID := testUUID("add-no-autorevoke")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write and orgs:read permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "addnorev", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Add ["orgs:read"]
	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addnorev/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify revoked_at is null (PATCH never triggers auto-revocation).
	if resp.RevokedAt != nil {
		t.Errorf("expected revoked_at to be null after PATCH (add), got %q", *resp.RevokedAt)
	}
}

// ========================================================================
// Task 2.5: Unit tests for PATCH addPATPermissions — error paths
// Test Spec: TS-17-20, TS-17-22
// Requirements: 17-REQ-8
// ========================================================================

// TestAddPATPermissions_AbsentPermissionsField verifies that a PATCH
// request with an absent 'permissions' field returns HTTP 400 with
// 'permissions are required'.
//
// Test Spec: TS-17-20 (edge case 17-REQ-8.E1)
// Requirement: 17-REQ-8.E1
func TestAddPATPermissions_AbsentPermissionsField(t *testing.T) {
	userID := testUUID("add-absent-perms")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestAddPATPermissions_EmptyArray verifies that a PATCH request with an
// empty permissions array returns HTTP 400 with 'permissions are required'.
//
// Test Spec: TS-17-20 (edge case 17-REQ-8.E1)
// Requirement: 17-REQ-8.E1
func TestAddPATPermissions_EmptyArray(t *testing.T) {
	userID := testUUID("add-empty-array")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": []}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestAddPATPermissions_RevokedToken verifies that a PATCH request on a
// revoked token returns HTTP 400 with 'token is revoked'.
//
// Requirement: 17-REQ-4.2
func TestAddPATPermissions_RevokedToken(t *testing.T) {
	userID := testUUID("add-revoked-token")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	// Insert a revoked PAT.
	insertTestPAT(t, database.SqlDB, "addrev01", userID, "revoked-pat",
		"hash-rev", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStr("2024-06-15T00:00:00Z"), "2024-06-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addrev01/permissions",
		`{"permissions": ["users:read"]}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "token is revoked")
}

// TestAddPATPermissions_ExpiredToken verifies that a PATCH request on an
// expired token returns HTTP 400 with 'token is expired'.
//
// Requirement: 17-REQ-4.3
func TestAddPATPermissions_ExpiredToken(t *testing.T) {
	userID := testUUID("add-expired-token")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	// Insert an expired PAT.
	insertTestPAT(t, database.SqlDB, "addexp01", userID, "expired-pat",
		"hash-exp", `["users:read"]`, 30,
		nullStr("2020-01-01T00:00:00Z"), nullStrEmpty(), "2019-12-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addexp01/permissions",
		`{"permissions": ["users:read"]}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "token is expired")
}

// TestAddPATPermissions_Escalation_Blocked verifies that a PAT caller
// attempting to add a permission not held by their own PAT to a target
// token via PATCH is rejected with HTTP 403.
//
// Requirement: 17-REQ-6.2
func TestAddPATPermissions_Escalation_Blocked(t *testing.T) {
	userID := testUUID("add-escalation-blocked")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller PAT holds ["tokens:write", "users:read"] — no orgs:write.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "addesc01", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Attempt to add ["orgs:write"] which caller doesn't hold.
	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/addesc01/permissions",
		`{"permissions": ["orgs:write"]}`)

	assertErrorResponse(t, rec, http.StatusForbidden, "cannot grant permission: orgs:write")
}

// ========================================================================
// Spec 17 — PAT Permission Updates
// Task Group 3: Failing tests for removePATPermissions handler,
// auto-revocation behavior, and CLI commands.
// ========================================================================

// ========================================================================
// Task 3.1: Unit tests for DELETE removePATPermissions handler
// Test Spec: TS-17-23, TS-17-24, TS-17-25, TS-17-26
// Requirements: 17-REQ-9, 17-REQ-10
// ========================================================================

// TestRemovePATPermissions_ValidRemove verifies that a valid DELETE request
// removes the specified permissions from the token and returns HTTP 200 with
// the reduced permissions set.
//
// Test Spec: TS-17-23
// Requirement: 17-REQ-9.1
func TestRemovePATPermissions_ValidRemove(t *testing.T) {
	userID := testUUID("remove-valid")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller has tokens:write permission.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read", "orgs:read"]
	insertTestPAT(t, database.SqlDB, "remval01", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Remove ["orgs:read"]
	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remval01/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify permissions reduced to ["users:read"].
	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// Verify revoked_at is null (still has permissions).
	if resp.RevokedAt != nil {
		t.Errorf("expected revoked_at to be null, got %q", *resp.RevokedAt)
	}

	// Verify database reflects the update.
	var permJSON string
	err = database.SqlDB.QueryRow(
		"SELECT permissions FROM pats WHERE token_id = ?", "remval01",
	).Scan(&permJSON)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	var dbPerms []string
	if err := json.Unmarshal([]byte(permJSON), &dbPerms); err != nil {
		t.Fatalf("failed to parse permissions JSON from DB: %v", err)
	}
	if len(dbPerms) != 1 || dbPerms[0] != "users:read" {
		t.Errorf("expected DB permissions [\"users:read\"], got %v", dbPerms)
	}
}

// TestRemovePATPermissions_Idempotent verifies that a DELETE request where
// none of the specified permissions are present on the token is idempotent
// and returns HTTP 200 with unchanged permissions.
//
// Test Spec: TS-17-24
// Requirement: 17-REQ-9.2
func TestRemovePATPermissions_Idempotent(t *testing.T) {
	userID := testUUID("remove-idempotent")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"]
	insertTestPAT(t, database.SqlDB, "remidem1", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Remove ["orgs:read"] — not present on the token.
	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remidem1/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify permissions unchanged.
	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestRemovePATPermissions_AllRemoved_AutoRevokes verifies that a DELETE
// request that removes all permissions auto-revokes the token and returns
// HTTP 200 with revoked_at set and empty permissions.
//
// Test Spec: TS-17-25
// Requirement: 17-REQ-9.3
func TestRemovePATPermissions_AllRemoved_AutoRevokes(t *testing.T) {
	userID := testUUID("remove-all-autorevoke")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read"] and revoked_at NULL.
	insertTestPAT(t, database.SqlDB, "remall01", userID, "target-pat",
		"hash-tgt", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Remove ["users:read"] — the only permission, triggering auto-revocation.
	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remall01/permissions",
		`{"permissions": ["users:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// Verify permissions are empty.
	if len(resp.Permissions) != 0 {
		t.Errorf("expected empty permissions, got %v", resp.Permissions)
	}

	// Verify revoked_at is non-null (auto-revoked).
	if resp.RevokedAt == nil {
		t.Fatal("expected revoked_at to be non-null after auto-revocation")
	}

	// Verify the database also has revoked_at set.
	var revokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "remall01",
	).Scan(&revokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if !revokedAt.Valid {
		t.Fatal("expected revoked_at to be set in database after auto-revocation")
	}
}

// TestRemovePATPermissions_AbsentPermissionsField verifies that a DELETE
// request with an absent 'permissions' field returns HTTP 400.
//
// Requirement: 17-REQ-9.E1
func TestRemovePATPermissions_AbsentPermissionsField(t *testing.T) {
	userID := testUUID("remove-absent-perms")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestRemovePATPermissions_EmptyArray verifies that a DELETE request with
// an empty permissions array returns HTTP 400.
//
// Requirement: 17-REQ-9.E1
func TestRemovePATPermissions_EmptyArray(t *testing.T) {
	userID := testUUID("remove-empty-array")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": []}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestRemovePATPermissions_NullPermissionsField verifies that a DELETE
// request with permissions: null returns HTTP 400.
//
// Requirement: 17-REQ-9.E1
func TestRemovePATPermissions_NullPermissionsField(t *testing.T) {
	userID := testUUID("remove-null-perms")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": null}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "permissions are required")
}

// TestRemovePATPermissions_UnregisteredPermission_Ignored verifies that a
// DELETE request with unregistered but validly formatted permissions silently
// ignores them and returns HTTP 200 with unchanged permissions.
//
// Test Spec: TS-17-26
// Requirement: 17-REQ-9.4
func TestRemovePATPermissions_UnregisteredPermission_Ignored(t *testing.T) {
	userID := testUUID("remove-unreg-perm")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": ["widgets:destroy"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestRemovePATPermissions_MalformedPermission_Rejected verifies that a
// DELETE request with a malformed permission string (no colon) returns
// HTTP 400. Format validation still applies to remove operations.
//
// Requirement: 17-REQ-9
func TestRemovePATPermissions_MalformedPermission_Rejected(t *testing.T) {
	userID := testUUID("remove-malformed")
	e, _, targetTokenID := setupPermissionUpdateServer(t, userID,
		patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/"+targetTokenID+"/permissions",
		`{"permissions": ["usersread"]}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "invalid permission format: usersread")
}

// ========================================================================
// Task 3.2: Unit tests for DELETE removePATPermissions — guard and escalation
// Requirements: 17-REQ-9
// ========================================================================

// TestRemovePATPermissions_RevokedToken verifies that a DELETE request on
// a revoked token returns HTTP 400 with 'token is revoked'.
//
// Requirement: 17-REQ-4.2
func TestRemovePATPermissions_RevokedToken(t *testing.T) {
	userID := testUUID("remove-revoked-token")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	insertTestPAT(t, database.SqlDB, "remrev01", userID, "revoked-pat",
		"hash-rev", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStr("2024-06-15T00:00:00Z"), "2024-06-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remrev01/permissions",
		`{"permissions": ["users:read"]}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "token is revoked")
}

// TestRemovePATPermissions_ExpiredToken verifies that a DELETE request on
// an expired token returns HTTP 400 with 'token is expired'.
//
// Requirement: 17-REQ-4.3
func TestRemovePATPermissions_ExpiredToken(t *testing.T) {
	userID := testUUID("remove-expired-token")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	insertTestPAT(t, database.SqlDB, "remexp01", userID, "expired-pat",
		"hash-exp", `["users:read"]`, 30,
		nullStr("2020-01-01T00:00:00Z"), nullStrEmpty(), "2019-12-01T00:00:00Z")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read"}))
	handler.RegisterRoutes(g)

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remexp01/permissions",
		`{"permissions": ["users:read"]}`)

	assertErrorResponse(t, rec, http.StatusBadRequest, "token is expired")
}

// TestRemovePATPermissions_NoEscalationCheck verifies that a PAT caller
// can remove any permission from a target token without privilege escalation
// checks — even permissions the caller does not hold.
//
// Requirement: 17-REQ-6.4
func TestRemovePATPermissions_NoEscalationCheck(t *testing.T) {
	userID := testUUID("remove-no-escalation")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller PAT has only ["tokens:write"] — does NOT hold keys:manage.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read", "keys:manage"]
	insertTestPAT(t, database.SqlDB, "remnoesc", userID, "target-pat",
		"hash-tgt", `["users:read","keys:manage"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Remove ["keys:manage"] — caller doesn't hold it, but remove skips escalation.
	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remnoesc/permissions",
		`{"permissions": ["keys:manage"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for remove without escalation check, got %d; body: %s",
			rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// TestRemovePATPermissions_UnregisteredMixedWithValid verifies that a DELETE
// request with a mix of unregistered and valid permissions silently ignores
// the unregistered ones and removes the valid ones.
//
// Requirement: 17-REQ-9.4
func TestRemovePATPermissions_UnregisteredMixedWithValid(t *testing.T) {
	userID := testUUID("remove-mixed-unreg")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Target PAT with permissions ["users:read", "orgs:read"]
	insertTestPAT(t, database.SqlDB, "remmix01", userID, "target-pat",
		"hash-tgt", `["users:read","orgs:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Remove ["orgs:read", "widgets:destroy"]
	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/remmix01/permissions",
		`{"permissions": ["orgs:read", "widgets:destroy"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	expectedPerms := []string{"users:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}
}

// ========================================================================
// Task 3.3: Unit tests for auto-revocation behavior
// Test Spec: TS-17-27, TS-17-28
// Requirements: 17-REQ-10.1, 17-REQ-10.2
// ========================================================================

// TestAutoRevocation_PUT_EmptyArray verifies that when a PUT replaces
// permissions with an empty array, revoked_at is set in both the DB and response.
//
// Test Spec: TS-17-27
// Requirement: 17-REQ-10.1
func TestAutoRevocation_PUT_EmptyArray(t *testing.T) {
	userID := testUUID("autorev-put-empty")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	insertTestPAT(t, database.SqlDB, "arput001", userID, "autorevoke-put-pat",
		"hash-arput", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/arput001/permissions",
		`{"permissions": []}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.RevokedAt == nil {
		t.Fatal("expected revoked_at to be non-null in response")
	}
	if len(resp.Permissions) != 0 {
		t.Errorf("expected empty permissions, got %v", resp.Permissions)
	}

	var dbRevokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "arput001",
	).Scan(&dbRevokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if !dbRevokedAt.Valid {
		t.Fatal("expected revoked_at to be set in database, but it was NULL")
	}
}

// TestAutoRevocation_DELETE_RemovesAll verifies that when a DELETE removes
// all permissions, revoked_at is set in the same UPDATE transaction.
//
// Test Spec: TS-17-27
// Requirement: 17-REQ-10.1
func TestAutoRevocation_DELETE_RemovesAll(t *testing.T) {
	userID := testUUID("autorev-del-all")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	insertTestPAT(t, database.SqlDB, "ardel001", userID, "autorevoke-del-pat",
		"hash-ardel", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendJSON(t, e, http.MethodDelete,
		"/user/tokens/ardel001/permissions",
		`{"permissions": ["users:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.RevokedAt == nil {
		t.Fatal("expected revoked_at to be non-null after removing all permissions")
	}
	if len(resp.Permissions) != 0 {
		t.Errorf("expected empty permissions, got %v", resp.Permissions)
	}

	var dbRevokedAt sql.NullString
	var permJSON string
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at, permissions FROM pats WHERE token_id = ?", "ardel001",
	).Scan(&dbRevokedAt, &permJSON)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if !dbRevokedAt.Valid {
		t.Fatal("expected revoked_at to be set in database")
	}
	var dbPerms []string
	if err := json.Unmarshal([]byte(permJSON), &dbPerms); err != nil {
		t.Fatalf("failed to parse DB permissions: %v", err)
	}
	if len(dbPerms) != 0 {
		t.Errorf("expected empty permissions in DB, got %v", dbPerms)
	}
}

// TestAutoRevocation_PATCH_NeverRevokes verifies that the addPATPermissions
// handler (PATCH) never triggers auto-revocation.
//
// Test Spec: TS-17-28
// Requirement: 17-REQ-10.2
func TestAutoRevocation_PATCH_NeverRevokes(t *testing.T) {
	userID := testUUID("autorev-patch-never")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "orgs:read"}))
	handler.RegisterRoutes(g)

	insertTestPAT(t, database.SqlDB, "arpatch1", userID, "autorevoke-patch-pat",
		"hash-arp", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendJSON(t, e, http.MethodPatch,
		"/user/tokens/arpatch1/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.RevokedAt != nil {
		t.Errorf("expected revoked_at to be null after PATCH (add), got %q", *resp.RevokedAt)
	}

	var dbRevokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "arpatch1",
	).Scan(&dbRevokedAt)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if dbRevokedAt.Valid {
		t.Errorf("expected revoked_at to be NULL in DB after PATCH, got %q", dbRevokedAt.String)
	}
}

// TestAutoRevocation_PUT_NonEmptyResult_NoRevocation verifies that when a
// PUT replaces permissions with a non-empty set, revoked_at remains NULL.
//
// Requirement: 17-REQ-10.1
func TestAutoRevocation_PUT_NonEmptyResult_NoRevocation(t *testing.T) {
	userID := testUUID("autorev-put-nonempty")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "orgs:read"}))
	handler.RegisterRoutes(g)

	insertTestPAT(t, database.SqlDB, "arnorev1", userID, "no-autorevoke-pat",
		"hash-ar", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/arnorev1/permissions",
		`{"permissions": ["orgs:read"]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	if resp.RevokedAt != nil {
		t.Errorf("expected revoked_at to be null for non-empty result, got %q", *resp.RevokedAt)
	}
}

// TestAutoRevocation_RevokedAtInPATResponse verifies that when auto-revoked,
// the revoked_at field is included in the PATResponse JSON.
//
// Test Spec: TS-17-27
// Requirement: 17-REQ-10.1
func TestAutoRevocation_RevokedAtInPATResponse(t *testing.T) {
	userID := testUUID("autorev-response-check")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	insertTestPAT(t, database.SqlDB, "arresp01", userID, "autorevoke-resp-pat",
		"hash-arr", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/arresp01/permissions",
		`{"permissions": []}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("failed to parse response as map: %v", err)
	}

	revokedAtVal, exists := raw["revoked_at"]
	if !exists {
		t.Fatal("expected 'revoked_at' key in response JSON after auto-revocation")
	}
	if revokedAtVal == nil {
		t.Fatal("expected 'revoked_at' to be non-null after auto-revocation")
	}
}

// ========================================================================
// Task 9.5: Smoke tests and integration tests
// Test Spec: TS-17-SMOKE-1
// Execution Paths: 17-PATH-1, 17-PATH-6
// Requirements: 17-REQ-7.1, 17-REQ-8.1, 17-REQ-9.1, 17-REQ-10.1
// ========================================================================

// TestSmoke_ReplacePATPermissions_HappyPath is the end-to-end smoke test
// for TS-17-SMOKE-1. A PAT caller with tokens:write replaces a token's
// permissions and receives HTTP 200 with updated PATResponse. Verifies
// both the response body and the database state.
//
// Real components exercised: PermissionRegistry, PATHandler with all helpers
// (requireTokensWriteOrManage → lookupAndGuardPAT → validatePermissions →
// checkPrivilegeEscalation → db.WithTx UPDATE → buildPATResponse),
// pats SQLite table.
//
// Test Spec: TS-17-SMOKE-1
// Execution Path: 17-PATH-1
// Requirement: 17-REQ-7.1
func TestSmoke_ReplacePATPermissions_HappyPath(t *testing.T) {
	userID := testUUID("smoke-replace-happy")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// Caller is a PAT with tokens:write, users:read, and orgs:read permissions.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write", "users:read", "orgs:read"}))
	handler.RegisterRoutes(g)

	// Insert a target PAT with initial permissions ["keys:read"].
	insertTestPAT(t, database.SqlDB, "smoke001", userID, "smoke-test-pat",
		"hash-smoke", `["keys:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// PUT /user/tokens/smoke001/permissions with ["users:read", "orgs:read"].
	rec := sendJSON(t, e, http.MethodPut,
		"/user/tokens/smoke001/permissions",
		`{"permissions": ["users:read", "orgs:read"]}`)

	// Verify HTTP 200.
	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	// Parse PATResponse.
	var resp patResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse PATResponse: %v\nbody: %s", err, rec.Body.String())
	}

	// PATResponse.permissions equals ["users:read", "orgs:read"].
	expectedPerms := []string{"users:read", "orgs:read"}
	if len(resp.Permissions) != len(expectedPerms) {
		t.Fatalf("expected %d permissions, got %d: %v",
			len(expectedPerms), len(resp.Permissions), resp.Permissions)
	}
	for i, perm := range resp.Permissions {
		if perm != expectedPerms[i] {
			t.Errorf("permission[%d] = %q, want %q", i, perm, expectedPerms[i])
		}
	}

	// PATResponse.revoked_at is null.
	if resp.RevokedAt != nil {
		t.Errorf("expected revoked_at to be null, got %q", *resp.RevokedAt)
	}

	// Verify database state: permissions column updated.
	var permJSON string
	err = database.SqlDB.QueryRow(
		"SELECT permissions FROM pats WHERE token_id = ?", "smoke001",
	).Scan(&permJSON)
	if err != nil {
		t.Fatalf("failed to query pats table: %v", err)
	}
	if permJSON != `["users:read","orgs:read"]` {
		t.Errorf("expected DB permissions %q, got %q",
			`["users:read","orgs:read"]`, permJSON)
	}

	// Verify database state: revoked_at remains NULL.
	var dbRevokedAt sql.NullString
	err = database.SqlDB.QueryRow(
		"SELECT revoked_at FROM pats WHERE token_id = ?", "smoke001",
	).Scan(&dbRevokedAt)
	if err != nil {
		t.Fatalf("failed to query revoked_at: %v", err)
	}
	if dbRevokedAt.Valid {
		t.Errorf("expected revoked_at to be NULL in DB, got %q", dbRevokedAt.String)
	}
}

// TestIntegration_PATPermissionLifecycle exercises the full PAT permission
// lifecycle (17-PATH-6): add permissions → replace permissions → remove all
// permissions → auto-revoke. Verifies database state at each step.
//
// Uses an API key caller (bypasses permission and escalation checks) to
// focus on the data flow through the handler chain. Each step builds on
// the prior step's state, confirming the handlers compose correctly.
//
// Execution Path: 17-PATH-6
// Requirements: 17-REQ-7.1, 17-REQ-8.1, 17-REQ-9.1, 17-REQ-10.1
func TestIntegration_PATPermissionLifecycle(t *testing.T) {
	userID := testUUID("lifecycle-integration")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	// API key caller bypasses permission and escalation checks.
	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(nonAdminAuthMiddleware(userID))
	handler.RegisterRoutes(g)

	// Start: PAT with permissions ["users:read"].
	insertTestPAT(t, database.SqlDB, "life0001", userID, "lifecycle-pat",
		"hash-life", `["users:read"]`, 90,
		nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

	// Step 1: PATCH — add "orgs:read" → ["users:read", "orgs:read"]
	t.Run("Step1_Add_OrgsRead", func(t *testing.T) {
		rec := sendJSON(t, e, http.MethodPatch,
			"/user/tokens/life0001/permissions",
			`{"permissions": ["orgs:read"]}`)

		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
		}

		var resp patResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to parse response: %v", err)
		}

		expected := []string{"users:read", "orgs:read"}
		if len(resp.Permissions) != len(expected) {
			t.Fatalf("expected %d permissions, got %d: %v",
				len(expected), len(resp.Permissions), resp.Permissions)
		}
		for i, p := range expected {
			if resp.Permissions[i] != p {
				t.Errorf("permission[%d] = %q, want %q", i, resp.Permissions[i], p)
			}
		}
		if resp.RevokedAt != nil {
			t.Errorf("expected revoked_at null after add, got %q", *resp.RevokedAt)
		}
	})

	// Step 2: PUT — replace with ["orgs:write"] → ["orgs:write"]
	t.Run("Step2_Replace_OrgsWrite", func(t *testing.T) {
		rec := sendJSON(t, e, http.MethodPut,
			"/user/tokens/life0001/permissions",
			`{"permissions": ["orgs:write"]}`)

		if rec.Code != http.StatusOK {
			t.Fatalf("PUT: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
		}

		var resp patResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to parse response: %v", err)
		}

		if len(resp.Permissions) != 1 || resp.Permissions[0] != "orgs:write" {
			t.Errorf("expected [\"orgs:write\"], got %v", resp.Permissions)
		}
		if resp.RevokedAt != nil {
			t.Errorf("expected revoked_at null after replace, got %q", *resp.RevokedAt)
		}

		// Verify DB state.
		var permJSON string
		err := database.SqlDB.QueryRow(
			"SELECT permissions FROM pats WHERE token_id = ?", "life0001",
		).Scan(&permJSON)
		if err != nil {
			t.Fatalf("failed to query DB: %v", err)
		}
		if permJSON != `["orgs:write"]` {
			t.Errorf("expected DB permissions %q, got %q", `["orgs:write"]`, permJSON)
		}
	})

	// Step 3: DELETE — remove "orgs:write" → [] → auto-revoke
	t.Run("Step3_Remove_OrgsWrite_AutoRevoke", func(t *testing.T) {
		rec := sendJSON(t, e, http.MethodDelete,
			"/user/tokens/life0001/permissions",
			`{"permissions": ["orgs:write"]}`)

		if rec.Code != http.StatusOK {
			t.Fatalf("DELETE: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
		}

		var resp patResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to parse response: %v", err)
		}

		// Permissions should be empty.
		if len(resp.Permissions) != 0 {
			t.Errorf("expected empty permissions after remove, got %v", resp.Permissions)
		}

		// Token should be auto-revoked.
		if resp.RevokedAt == nil {
			t.Fatal("expected revoked_at non-null after removing all permissions")
		}

		// Verify DB: both permissions and revoked_at are set in the same transaction.
		var dbPermJSON string
		var dbRevokedAt sql.NullString
		err := database.SqlDB.QueryRow(
			"SELECT permissions, revoked_at FROM pats WHERE token_id = ?", "life0001",
		).Scan(&dbPermJSON, &dbRevokedAt)
		if err != nil {
			t.Fatalf("failed to query DB: %v", err)
		}
		if dbPermJSON != `[]` {
			t.Errorf("expected DB permissions %q, got %q", `[]`, dbPermJSON)
		}
		if !dbRevokedAt.Valid {
			t.Fatal("expected revoked_at set in DB after auto-revocation")
		}
	})

	// Step 4: Verify that the revoked token cannot be modified further.
	t.Run("Step4_RevokedToken_Rejected", func(t *testing.T) {
		rec := sendJSON(t, e, http.MethodPatch,
			"/user/tokens/life0001/permissions",
			`{"permissions": ["users:read"]}`)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for revoked token, got %d; body: %s",
				rec.Code, rec.Body.String())
		}

		var raw map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("failed to parse error response: %v", err)
		}
		errObj, _ := raw["error"].(map[string]interface{})
		if errObj == nil {
			t.Fatalf("expected error envelope, got %v", raw)
		}
		msg, _ := errObj["message"].(string)
		if msg != "token is revoked" {
			t.Errorf("expected error message %q, got %q", "token is revoked", msg)
		}
	})
}

// TestIntegration_AutoRevocationTransaction verifies that when auto-revocation
// is triggered, both the permissions update and the revoked_at timestamp are
// set in the same db.WithTx transaction. This is verified by checking that
// both columns are updated atomically — if the permissions are empty AND
// revoked_at is set, the transaction committed both together.
//
// Requirement: 17-REQ-10.1
func TestIntegration_AutoRevocationTransaction(t *testing.T) {
	userID := testUUID("autorevoke-tx-integration")

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	insertTestUser(t, database.SqlDB, userID, "testuser",
		"test@example.com", "github", "gh-test")

	registry := auth.NewPermissionRegistry()
	handler := handlers.NewPATHandler(database, registry)
	if handler == nil {
		t.Fatal("NewPATHandler returned nil")
	}

	e := echo.New()
	g := e.Group("", apikit.CacheMiddleware(apikit.CacheNoStore))
	g.Use(patAuthMiddleware(userID, []string{"tokens:write"}))
	handler.RegisterRoutes(g)

	// Test with PUT (empty array → auto-revoke).
	t.Run("PUT_EmptyArray", func(t *testing.T) {
		insertTestPAT(t, database.SqlDB, "artx0001", userID, "autorevoke-tx-put",
			"hash-tx1", `["users:read"]`, 90,
			nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

		rec := sendJSON(t, e, http.MethodPut,
			"/user/tokens/artx0001/permissions",
			`{"permissions": []}`)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
		}

		// Verify both columns updated atomically.
		var dbPermJSON string
		var dbRevokedAt sql.NullString
		err := database.SqlDB.QueryRow(
			"SELECT permissions, revoked_at FROM pats WHERE token_id = ?", "artx0001",
		).Scan(&dbPermJSON, &dbRevokedAt)
		if err != nil {
			t.Fatalf("failed to query DB: %v", err)
		}
		if dbPermJSON != `[]` {
			t.Errorf("expected DB permissions %q, got %q", `[]`, dbPermJSON)
		}
		if !dbRevokedAt.Valid {
			t.Fatal("expected revoked_at set in DB — transaction should commit both permissions and revoked_at")
		}
	})

	// Test with DELETE (remove all → auto-revoke).
	t.Run("DELETE_RemoveAll", func(t *testing.T) {
		insertTestPAT(t, database.SqlDB, "artx0002", userID, "autorevoke-tx-del",
			"hash-tx2", `["users:read"]`, 90,
			nullStr("2099-01-01T00:00:00Z"), nullStrEmpty(), "2024-06-01T00:00:00Z")

		rec := sendJSON(t, e, http.MethodDelete,
			"/user/tokens/artx0002/permissions",
			`{"permissions": ["users:read"]}`)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
		}

		// Verify both columns updated atomically.
		var dbPermJSON string
		var dbRevokedAt sql.NullString
		err := database.SqlDB.QueryRow(
			"SELECT permissions, revoked_at FROM pats WHERE token_id = ?", "artx0002",
		).Scan(&dbPermJSON, &dbRevokedAt)
		if err != nil {
			t.Fatalf("failed to query DB: %v", err)
		}
		if dbPermJSON != `[]` {
			t.Errorf("expected DB permissions %q, got %q", `[]`, dbPermJSON)
		}
		if !dbRevokedAt.Valid {
			t.Fatal("expected revoked_at set in DB — transaction should commit both permissions and revoked_at")
		}
	})
}

// ========================================================================
// Tokens an admin creates for a local user: POST /users/:id/tokens
// ========================================================================

// adminTokenAuthMiddleware injects the AuthInfo the admin token gives:
// admin-level, with no user behind it.
func adminTokenAuthMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			auth.SetAuthInfo(c, &auth.AuthInfo{CredentialType: "admin_token"})
			return next(c)
		}
	}
}

// openUserTokenDB opens an empty in-memory database for the tests of
// POST /users/:id/tokens.
func openUserTokenDB(t *testing.T) *db.DB {
	t.Helper()

	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// newUserTokenServer returns an Echo instance with the user handlers and the
// token handlers on one group over database, every request authenticated by
// mw. The permission registry also holds the custom permission widgets:read,
// as a consuming project would register it.
func newUserTokenServer(t *testing.T, database *db.DB, mw echo.MiddlewareFunc) *echo.Echo {
	t.Helper()

	registry := auth.NewPermissionRegistry()
	if err := registry.Register("widgets", "read"); err != nil {
		t.Fatalf("failed to register widgets:read: %v", err)
	}

	e := echo.New()
	g := e.Group("")
	g.Use(mw)
	handlers.RegisterUserHandlers(g, database.SqlDB)
	handlers.NewPATHandler(database, registry).RegisterRoutes(g)
	return e
}

// insertLocalTestUser inserts a local user, whose provider_id is its own id,
// and returns the id.
func insertLocalTestUser(t *testing.T, database *db.DB, username, status string) string {
	t.Helper()

	id := testUUID("local-" + username)
	insertTestUserWithStatus(t, database.SqlDB, id, username, username+"@example.com", "local", id, status)
	return id
}

// countPATRows returns the number of rows in the pats table.
func countPATRows(t *testing.T, database *db.DB) int {
	t.Helper()

	var n int
	if err := database.SqlDB.QueryRow("SELECT COUNT(*) FROM pats").Scan(&n); err != nil {
		t.Fatalf("failed to count pats: %v", err)
	}
	return n
}

const validUserTokenBody = `{"name": "agent", "permissions": ["users:read", "widgets:read"]}`

// TestCreateUserToken_LocalUser verifies that an admin-level caller creates a
// token for an active local user named by id, username or email: the answer
// is 201 with the plaintext token, the row belongs to the local user and
// holds only the hash of the secret, and the expiry follows expires.
func TestCreateUserToken_LocalUser(t *testing.T) {
	database := openUserTokenDB(t)
	e := newUserTokenServer(t, database, adminTokenAuthMiddleware())
	localID := insertLocalTestUser(t, database, "agent-1", "active")

	selectors := map[string]string{
		"id":       localID,
		"username": "agent-1",
		"email":    "agent-1@example.com",
	}
	expiries := []struct {
		name string
		json string
		days int
	}{
		{name: "absent", json: "", days: 90},
		{name: "0", json: `, "expires": 0`, days: 0},
		{name: "30", json: `, "expires": 30`, days: 30},
		{name: "60", json: `, "expires": 60`, days: 60},
		{name: "90", json: `, "expires": 90`, days: 90},
	}

	for selName, sel := range selectors {
		for _, exp := range expiries {
			t.Run(selName+"/expires "+exp.name, func(t *testing.T) {
				before := countPATRows(t, database)

				body := `{"name": "agent", "permissions": ["users:read", "widgets:read"]` + exp.json + `}`
				rec := sendJSON(t, e, http.MethodPost, "/users/"+sel+"/tokens", body)
				if rec.Code != http.StatusCreated {
					t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
				}

				var resp createPATResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("failed to parse response: %v; body: %s", err, rec.Body.String())
				}
				if resp.Name != "agent" {
					t.Errorf("name = %q, want %q", resp.Name, "agent")
				}
				if len(resp.TokenID) != 8 {
					t.Errorf("token_id = %q, want 8 characters", resp.TokenID)
				}
				if !strings.HasPrefix(resp.Token, "ak_pat_"+resp.TokenID+"_") {
					t.Errorf("token = %q, want the prefix %q", resp.Token, "ak_pat_"+resp.TokenID+"_")
				}
				wantPerms := []string{"users:read", "widgets:read"}
				if len(resp.Permissions) != 2 || resp.Permissions[0] != wantPerms[0] || resp.Permissions[1] != wantPerms[1] {
					t.Errorf("permissions = %v, want %v", resp.Permissions, wantPerms)
				}

				createdAt, err := time.Parse(time.RFC3339, resp.CreatedAt)
				if err != nil {
					t.Fatalf("created_at %q is not RFC 3339: %v", resp.CreatedAt, err)
				}
				if exp.days == 0 {
					if resp.ExpiresAt != nil {
						t.Errorf("expires_at = %q, want null for expires 0", *resp.ExpiresAt)
					}
				} else {
					if resp.ExpiresAt == nil {
						t.Fatalf("expires_at is null, want created_at plus %d days", exp.days)
					}
					expiresAt, err := time.Parse(time.RFC3339, *resp.ExpiresAt)
					if err != nil {
						t.Fatalf("expires_at %q is not RFC 3339: %v", *resp.ExpiresAt, err)
					}
					if want := createdAt.Add(time.Duration(exp.days) * 24 * time.Hour); !expiresAt.Equal(want) {
						t.Errorf("expires_at = %s, want %s", expiresAt, want)
					}
				}

				var rowUserID, rowHash string
				if err := database.SqlDB.QueryRow(
					`SELECT user_id, secret_hash FROM pats WHERE token_id = ?`, resp.TokenID,
				).Scan(&rowUserID, &rowHash); err != nil {
					t.Fatalf("the token is not in the database: %v", err)
				}
				if rowUserID != localID {
					t.Errorf("row user_id = %q, want the local user %q", rowUserID, localID)
				}
				if want := sha256Hex(extractSecretFromToken(resp.Token)); rowHash != want {
					t.Errorf("row secret_hash = %q, want the SHA-256 of the secret %q", rowHash, want)
				}
				if after := countPATRows(t, database); after != before+1 {
					t.Errorf("pats rows = %d, want %d", after, before+1)
				}
			})
		}
	}
}

// TestCreateUserToken_RequiresAdmin verifies that POST /users/:id/tokens is
// refused with 403 "forbidden" for a caller that is not admin-level: the API
// key of a user with role user, and a personal access token, even one that
// carries tokens:manage and belongs to a user with role admin.
func TestCreateUserToken_RequiresAdmin(t *testing.T) {
	callers := map[string]echo.MiddlewareFunc{
		"api key of a user": nonAdminAuthMiddleware(testUUID("plain-user")),
		"token of an admin": func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				auth.SetAuthInfo(c, &auth.AuthInfo{
					CredentialType: "pat",
					UserID:         testUUID("admin-user"),
					Role:           "admin",
					Permissions:    []string{"tokens:manage", "tokens:read"},
				})
				return next(c)
			}
		},
	}

	for name, mw := range callers {
		t.Run(name, func(t *testing.T) {
			database := openUserTokenDB(t)
			e := newUserTokenServer(t, database, mw)
			localID := insertLocalTestUser(t, database, "agent-1", "active")

			rec := sendJSON(t, e, http.MethodPost, "/users/"+localID+"/tokens", validUserTokenBody)

			assertErrorResponse(t, rec, http.StatusForbidden, "forbidden")
			if n := countPATRows(t, database); n != 0 {
				t.Errorf("pats rows = %d, want 0", n)
			}
		})
	}
}

// TestCreateUserToken_UnknownUser verifies that a selector that matches no
// user by id, username or email is answered with 404 "user not found".
func TestCreateUserToken_UnknownUser(t *testing.T) {
	database := openUserTokenDB(t)
	e := newUserTokenServer(t, database, adminTokenAuthMiddleware())
	insertLocalTestUser(t, database, "agent-1", "active")

	for _, sel := range []string{testUUID("nobody"), "nobody", "nobody@example.com"} {
		t.Run(sel, func(t *testing.T) {
			rec := sendJSON(t, e, http.MethodPost, "/users/"+sel+"/tokens", validUserTokenBody)

			assertErrorResponse(t, rec, http.StatusNotFound, "user not found")
			if n := countPATRows(t, database); n != 0 {
				t.Errorf("pats rows = %d, want 0", n)
			}
		})
	}
}

// TestCreateUserToken_NotLocalUser verifies that a user with an OAuth
// identity gets no token from an admin, whatever its status and whatever the
// body holds: the user is checked before the body is read.
func TestCreateUserToken_NotLocalUser(t *testing.T) {
	database := openUserTokenDB(t)
	e := newUserTokenServer(t, database, adminTokenAuthMiddleware())

	users := map[string]string{
		"active":  testUUID("github-active"),
		"blocked": testUUID("github-blocked"),
	}
	for status, id := range users {
		insertTestUserWithStatus(t, database.SqlDB, id, "gh-"+status, "gh-"+status+"@example.com", "github", "gh-"+status, status)
	}
	bodies := map[string]string{
		"valid body": validUserTokenBody,
		"empty body": `{}`,
		"not JSON":   `{not json`,
	}

	for status, id := range users {
		for bodyName, body := range bodies {
			t.Run(status+"/"+bodyName, func(t *testing.T) {
				rec := sendJSON(t, e, http.MethodPost, "/users/"+id+"/tokens", body)

				assertErrorResponse(t, rec, http.StatusConflict, "tokens can be created only for local users")
				if n := countPATRows(t, database); n != 0 {
					t.Errorf("pats rows = %d, want 0", n)
				}
			})
		}
	}
}

// TestCreateUserToken_BlockedLocalUser verifies that a blocked local user
// gets no token, and that this is decided before the body is read.
func TestCreateUserToken_BlockedLocalUser(t *testing.T) {
	database := openUserTokenDB(t)
	e := newUserTokenServer(t, database, adminTokenAuthMiddleware())
	localID := insertLocalTestUser(t, database, "agent-1", "blocked")

	for name, body := range map[string]string{"valid body": validUserTokenBody, "empty body": `{}`} {
		t.Run(name, func(t *testing.T) {
			rec := sendJSON(t, e, http.MethodPost, "/users/"+localID+"/tokens", body)

			assertErrorResponse(t, rec, http.StatusConflict, "user is blocked")
			if n := countPATRows(t, database); n != 0 {
				t.Errorf("pats rows = %d, want 0", n)
			}
		})
	}
}

// TestCreateUserToken_InvalidBody verifies that POST /users/:id/tokens
// refuses a body with the status and message POST /user/tokens gives for the
// same body, and creates no token. A name of 255 characters is accepted.
func TestCreateUserToken_InvalidBody(t *testing.T) {
	database := openUserTokenDB(t)
	admin := newUserTokenServer(t, database, adminTokenAuthMiddleware())
	localID := insertLocalTestUser(t, database, "agent-1", "active")

	// The caller of POST /user/tokens: a user with an API key.
	ownerID := testUUID("token-owner")
	insertTestUser(t, database.SqlDB, ownerID, "owner", "owner@example.com", "github", "gh-owner")
	owner := newUserTokenServer(t, database, nonAdminAuthMiddleware(ownerID))

	tests := []struct {
		name    string
		body    string
		message string
	}{
		{"not JSON", `{invalid json`, "invalid request body"},
		{"name absent", `{"permissions": ["tokens:read"], "expires": 30}`, "name is required"},
		{"name empty", `{"name": "", "permissions": ["tokens:read"], "expires": 30}`, "name is required"},
		{"name of 256 characters", fmt.Sprintf(`{"name": %q, "permissions": ["tokens:read"]}`, strings.Repeat("a", 256)), "name must be 255 characters or fewer"},
		{"permissions absent", `{"name": "test"}`, "permissions are required"},
		{"permissions empty", `{"name": "test", "permissions": []}`, "permissions are required"},
		{"permission without a colon", `{"name": "test", "permissions": ["tokensread"]}`, "invalid permission format: tokensread"},
		{"permission with two colons", `{"name": "test", "permissions": ["tokens:read:all"]}`, "invalid permission format: tokens:read:all"},
		{"permission not registered", `{"name": "test", "permissions": ["gadgets:read"]}`, "unknown permission: gadgets:read"},
		{"name before permissions", `{"name": "", "permissions": []}`, "name is required"},
		{"permissions before expires", `{"name": "test", "permissions": ["gadgets:read"], "expires": 45}`, "unknown permission: gadgets:read"},
		{"expires 45", `{"name": "test", "permissions": ["tokens:read"], "expires": 45}`, "expires must be 0, 30, 60, or 90"},
		{"expires -1", `{"name": "test", "permissions": ["tokens:read"], "expires": -1}`, "expires must be 0, 30, 60, or 90"},
		{"expires 365", `{"name": "test", "permissions": ["tokens:read"], "expires": 365}`, "expires must be 0, 30, 60, or 90"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := sendJSON(t, admin, http.MethodPost, "/users/"+localID+"/tokens", tt.body)
			b := sendJSON(t, owner, http.MethodPost, "/user/tokens", tt.body)

			assertErrorResponse(t, a, http.StatusBadRequest, tt.message)
			assertErrorResponse(t, b, http.StatusBadRequest, tt.message)

			var n int
			if err := database.SqlDB.QueryRow(
				`SELECT COUNT(*) FROM pats WHERE user_id = ?`, localID,
			).Scan(&n); err != nil {
				t.Fatalf("failed to count the local user's tokens: %v", err)
			}
			if n != 0 {
				t.Errorf("the local user has %d tokens, want 0", n)
			}
		})
	}

	t.Run("name of 255 characters is accepted", func(t *testing.T) {
		body := fmt.Sprintf(`{"name": %q, "permissions": ["tokens:read"]}`, strings.Repeat("a", 255))
		rec := sendJSON(t, admin, http.MethodPost, "/users/"+localID+"/tokens", body)
		if rec.Code != http.StatusCreated {
			t.Errorf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestCreateUserToken_ListedForAdminAndOwner verifies that a token an admin
// created shows in the admin's GET /users/:id/tokens and in the owner's
// GET /user/tokens, in both without the plaintext token or its hash.
func TestCreateUserToken_ListedForAdminAndOwner(t *testing.T) {
	database := openUserTokenDB(t)
	admin := newUserTokenServer(t, database, adminTokenAuthMiddleware())
	localID := insertLocalTestUser(t, database, "agent-1", "active")

	rec := sendJSON(t, admin, http.MethodPost, "/users/"+localID+"/tokens",
		`{"name": "agent", "permissions": ["tokens:read"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}
	var created createPATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	owner := newUserTokenServer(t, database, patAuthMiddleware(localID, []string{"tokens:read"}))
	lists := map[string]*httptest.ResponseRecorder{
		"admin list": sendGET(t, admin, "/users/"+localID+"/tokens"),
		"owner list": sendGET(t, owner, "/user/tokens"),
	}

	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			if list.Code != http.StatusOK {
				t.Fatalf("expected HTTP 200, got %d; body: %s", list.Code, list.Body.String())
			}
			var entries []map[string]any
			if err := json.Unmarshal(list.Body.Bytes(), &entries); err != nil {
				t.Fatalf("failed to parse list: %v; body: %s", err, list.Body.String())
			}
			if len(entries) != 1 {
				t.Fatalf("list has %d entries, want 1", len(entries))
			}
			entry := entries[0]
			if entry["token_id"] != created.TokenID || entry["name"] != "agent" {
				t.Errorf("entry has token_id %v and name %v, want %q and %q",
					entry["token_id"], entry["name"], created.TokenID, "agent")
			}
			if perms, _ := entry["permissions"].([]any); len(perms) != 1 || perms[0] != "tokens:read" {
				t.Errorf("entry permissions = %v, want [tokens:read]", entry["permissions"])
			}
			for _, key := range []string{"token", "secret_hash"} {
				if _, exists := entry[key]; exists {
					t.Errorf("entry holds the key %q", key)
				}
			}
			if strings.Contains(list.Body.String(), created.Token) {
				t.Error("the list holds the plaintext token")
			}
		})
	}
}
