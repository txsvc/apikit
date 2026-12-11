package apikit

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/txsvc/apikit/internal/auth"
)

// TestShutdown_DrainTimeoutConstant verifies that drainTimeout is defined as
// a named compile-time constant equal to 15 * time.Second in the server package.
// This test uses package apikit (not apikit_test) to access the unexported
// constant directly.
// Covers TS-01-27 (Requirement: 01-REQ-6.2).
func TestShutdown_DrainTimeoutConstant(t *testing.T) {
	expected := 15 * time.Second
	if drainTimeout != expected {
		t.Errorf("drainTimeout = %v, want %v", drainTimeout, expected)
	}
}

// sameVerdict reports whether two results of a permission check agree: both
// nil, or both an *echo.HTTPError with the same code and the same message.
func sameVerdict(got, want error) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	var g, w *echo.HTTPError
	if !errors.As(got, &g) || !errors.As(want, &w) {
		return false
	}
	return g.Code == w.Code && g.Message == w.Message
}

// TestPermissionChecks_AgreeWithInternalAuth verifies that the three checks
// the root package exports hold no rules of their own: for every credential
// and every argument they return what the checks of internal/auth, which
// apikit's own handlers call, return.
func TestPermissionChecks_AgreeWithInternalAuth(t *testing.T) {
	credentialTypes := []string{"", "admin_token", "api_key", "pat"}
	roles := []string{"admin", "user"}
	userIDs := []string{"", "u1"}
	permissionSets := [][]string{{}, {"widgets:read"}, {"widgets:read", "users:read"}}
	required := [][2]string{{"widgets", "read"}, {"widgets", "create"}}
	owners := []string{"", "u1", "u2"}

	cases := 0
	for _, credentialType := range credentialTypes {
		for _, role := range roles {
			for _, userID := range userIDs {
				for _, permissions := range permissionSets {
					e := echo.New()
					c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
					// The empty credential type stands for a request with no AuthInfo.
					if credentialType != "" {
						SetAuthInfo(c, &AuthInfo{
							CredentialType: credentialType,
							Role:           role,
							UserID:         userID,
							Permissions:    permissions,
						})
					}
					label := fmt.Sprintf("credential %q, role %q, user %q, permissions %v",
						credentialType, role, userID, permissions)

					if got, want := RequireAdmin(c), auth.RequireAdmin(c); !sameVerdict(got, want) {
						t.Errorf("%s: RequireAdmin = %v, internal/auth says %v", label, got, want)
					}
					for _, r := range required {
						got, want := RequirePermission(c, r[0], r[1]), auth.RequirePermission(c, r[0], r[1])
						if !sameVerdict(got, want) {
							t.Errorf("%s: RequirePermission(%s:%s) = %v, internal/auth says %v", label, r[0], r[1], got, want)
						}
					}
					for _, owner := range owners {
						got, want := RequireOwnerOrAdmin(c, owner), auth.RequireOwnerOrAdmin(c, owner)
						if !sameVerdict(got, want) {
							t.Errorf("%s: RequireOwnerOrAdmin(%q) = %v, internal/auth says %v", label, owner, got, want)
						}
					}
					cases++
				}
			}
		}
	}
	if cases != 48 {
		t.Errorf("compared %d credentials, want 48", cases)
	}
}
