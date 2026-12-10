package handlers_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/txsvc/apikit/internal/auth"
	"github.com/txsvc/apikit/internal/db"
	"github.com/txsvc/apikit/internal/handlers"
)

// countUsers returns the number of rows in the users table.
func countUsers(t *testing.T, sqlDB *sql.DB) int {
	t.Helper()
	var n int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		t.Fatalf("failed to count users: %v", err)
	}
	return n
}

// TestCreateUser_LocalUser verifies that POST /users without a provider and a
// provider_id, or with both empty, creates a local user: provider "local" and
// provider_id equal to the user's own id.
func TestCreateUser_LocalUser(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"no provider keys", `{"username":"agent-1","email":"agent-1@example.com"}`},
		{"empty provider and provider_id", `{"username":"agent-1","email":"agent-1@example.com","provider":"","provider_id":""}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, sqlDB := setupAdminTestServer(t)

			rec := sendJSON(t, e, http.MethodPost, "/users", tt.body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
			}

			user := parseUserResponse(t, rec)
			if !isUUID(user.ID) {
				t.Errorf("expected id to be a UUID, got %q", user.ID)
			}
			if user.Username != "agent-1" || user.Email != "agent-1@example.com" {
				t.Errorf("unexpected username/email: %q / %q", user.Username, user.Email)
			}
			if user.FullName != "" {
				t.Errorf("expected empty full_name, got %q", user.FullName)
			}
			if user.Role != "user" || user.Status != "active" {
				t.Errorf("expected role user and status active, got %q / %q", user.Role, user.Status)
			}
			if user.Provider != "local" {
				t.Errorf("expected provider %q, got %q", "local", user.Provider)
			}
			if user.ProviderID != user.ID {
				t.Errorf("expected provider_id to equal id %q, got %q", user.ID, user.ProviderID)
			}

			var dbProvider, dbProviderID string
			err := sqlDB.QueryRow("SELECT provider, provider_id FROM users WHERE id = ?", user.ID).
				Scan(&dbProvider, &dbProviderID)
			if err != nil {
				t.Fatalf("failed to read the created row: %v", err)
			}
			if dbProvider != "local" || dbProviderID != user.ID {
				t.Errorf("row has provider %q and provider_id %q, want %q and %q",
					dbProvider, dbProviderID, "local", user.ID)
			}
			if n := countUsers(t, sqlDB); n != 1 {
				t.Errorf("expected 1 user row, got %d", n)
			}
		})
	}
}

// TestCreateUser_ReservedProviderLocal verifies that the provider name "local"
// cannot be given in a request, with or without a provider_id, and that the
// name is matched exactly.
func TestCreateUser_ReservedProviderLocal(t *testing.T) {
	refused := []struct {
		name string
		body string
	}{
		{"local with provider_id", `{"username":"a","email":"a@example.com","provider":"local","provider_id":"x"}`},
		{"local without provider_id", `{"username":"a","email":"a@example.com","provider":"local"}`},
	}

	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			e, sqlDB := setupAdminTestServer(t)

			rec := sendJSON(t, e, http.MethodPost, "/users", tt.body)

			assertErrorResponse(t, rec, http.StatusBadRequest, `provider "local" is reserved`)
			if n := countUsers(t, sqlDB); n != 0 {
				t.Errorf("expected no user row, got %d", n)
			}
		})
	}

	t.Run("another spelling is a provider like any other", func(t *testing.T) {
		e, _ := setupAdminTestServer(t)

		body := `{"username":"a","email":"a@example.com","provider":"Local","provider_id":"x"}`
		rec := sendJSON(t, e, http.MethodPost, "/users", body)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
		}
		if user := parseUserResponse(t, rec); user.Provider != "Local" || user.ProviderID != "x" {
			t.Errorf("expected provider Local and provider_id x, got %q / %q", user.Provider, user.ProviderID)
		}
	})
}

// TestCreateUser_LocalUserDuplicate verifies that a local user cannot take a
// username or an email another user holds.
func TestCreateUser_LocalUserDuplicate(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		message string
	}{
		{"username taken", `{"username":"taken","email":"new@example.com"}`, "username already exists"},
		{"email taken", `{"username":"new","email":"taken@example.com"}`, "email already exists"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, sqlDB := setupAdminTestServer(t)
			insertTestUser(t, sqlDB, "existing-user", "taken", "taken@example.com", "github", "gh-001")

			rec := sendJSON(t, e, http.MethodPost, "/users", tt.body)

			assertErrorResponse(t, rec, http.StatusConflict, tt.message)
			if n := countUsers(t, sqlDB); n != 1 {
				t.Errorf("expected the 1 existing user row, got %d", n)
			}
		})
	}
}

// TestCreateUser_LocalUserNotAdmin verifies that only an admin-level caller
// creates a local user.
func TestCreateUser_LocalUserNotAdmin(t *testing.T) {
	tests := []struct {
		name string
		info auth.AuthInfo
	}{
		{"API key of a user with role user", auth.AuthInfo{CredentialType: "api_key", UserID: "u-1", Role: "user"}},
		{"personal access token", auth.AuthInfo{CredentialType: "pat", UserID: "u-1", Role: "admin", TokenID: "t-1", Permissions: []string{"users:read"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, err := db.OpenMemory()
			if err != nil {
				t.Fatalf("failed to open in-memory database: %v", err)
			}
			t.Cleanup(func() { database.Close() })

			info := tt.info
			e := echo.New()
			g := e.Group("")
			g.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
				return func(c echo.Context) error {
					auth.SetAuthInfo(c, &info)
					return next(c)
				}
			})
			handlers.RegisterUserHandlers(g, database.SqlDB)

			rec := sendJSON(t, e, http.MethodPost, "/users", `{"username":"agent-1","email":"agent-1@example.com"}`)

			assertErrorResponse(t, rec, http.StatusForbidden, "forbidden")
			if n := countUsers(t, database.SqlDB); n != 0 {
				t.Errorf("expected no user row, got %d", n)
			}
		})
	}
}

// TestLocalUser_AdminEndpoints verifies that an admin lists, shows, updates,
// blocks, unblocks and deletes a local user as any other user.
func TestLocalUser_AdminEndpoints(t *testing.T) {
	e, _ := setupAdminTestServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/users", `{"username":"agent-1","email":"agent-1@example.com"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}
	local := parseUserResponse(t, rec)

	// List.
	rec = sendGet(t, e, "/users")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /users: expected 200, got %d", rec.Code)
	}
	found := false
	for _, u := range parseUsersResponse(t, rec) {
		if u.ID == local.ID {
			found = true
			if u.Provider != "local" {
				t.Errorf("listed local user has provider %q", u.Provider)
			}
		}
	}
	if !found {
		t.Errorf("GET /users does not list the local user")
	}

	// Show, by each selector.
	for _, sel := range []string{local.ID, "agent-1", "agent-1@example.com"} {
		rec = sendGet(t, e, "/users/"+sel)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /users/%s: expected 200, got %d", sel, rec.Code)
		}
		if u := parseUserResponse(t, rec); u.ID != local.ID || u.Provider != "local" {
			t.Errorf("GET /users/%s returned id %q provider %q", sel, u.ID, u.Provider)
		}
	}

	// Update.
	rec = sendJSON(t, e, http.MethodPatch, "/users/"+local.ID, `{"full_name":"Agent One"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if u := parseUserResponse(t, rec); u.FullName != "Agent One" {
		t.Errorf("expected full_name %q, got %q", "Agent One", u.FullName)
	}

	// Block and unblock.
	for _, step := range []struct{ action, status string }{{"block", "blocked"}, {"unblock", "active"}} {
		rec = sendPost(t, e, "/users/"+local.ID+"/"+step.action)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", step.action, rec.Code)
		}
		var u handlers.User
		if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
			t.Fatalf("%s: cannot parse body: %v", step.action, err)
		}
		if u.Status != step.status {
			t.Errorf("%s: expected status %q, got %q", step.action, step.status, u.Status)
		}
	}

	// Delete.
	rec = sendDelete(t, e, "/users/"+local.ID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE: expected 204, got %d; body: %s", rec.Code, rec.Body.String())
	}
	rec = sendGet(t, e, "/users/"+local.ID)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET after delete: expected 404, got %d", rec.Code)
	}
}

// TestPromoteUser_LocalUserRefused verifies that a local user cannot be made
// an admin and that the refusal writes nothing.
func TestPromoteUser_LocalUserRefused(t *testing.T) {
	e, sqlDB := setupAdminTestServer(t)

	rec := sendJSON(t, e, http.MethodPost, "/users", `{"username":"agent-1","email":"agent-1@example.com"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected HTTP 201, got %d; body: %s", rec.Code, rec.Body.String())
	}
	local := parseUserResponse(t, rec)
	roleBefore, _, updatedBefore := fetchUserFromDB(t, sqlDB, local.ID)

	for _, sel := range []string{local.ID, "agent-1", "agent-1@example.com"} {
		rec = sendPost(t, e, "/users/"+sel+"/promote")
		assertErrorResponse(t, rec, http.StatusConflict, "local users cannot be admins")
	}

	role, _, updated := fetchUserFromDB(t, sqlDB, local.ID)
	if role != "user" || role != roleBefore {
		t.Errorf("expected role to stay %q, got %q", roleBefore, role)
	}
	if updated != updatedBefore {
		t.Errorf("expected updated_at to stay %q, got %q", updatedBefore, updated)
	}
}
