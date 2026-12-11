package apikit_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/txsvc/apikit"
)

// contextWithAuth returns an Echo context for a request whose credential the
// authentication middleware resolved to info. A nil info is a request no
// middleware authenticated.
func contextWithAuth(info *apikit.AuthInfo) echo.Context {
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	if info != nil {
		apikit.SetAuthInfo(c, info)
	}
	return c
}

// assertRefusal checks that err is the refusal a handler returns unchanged:
// an *echo.HTTPError with status 403 and the message.
func assertRefusal(t *testing.T, err error, wantMessage string) {
	t.Helper()

	var he *echo.HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("error = %v, want an *echo.HTTPError", err)
	}
	if he.Code != http.StatusForbidden {
		t.Errorf("code = %d, want 403", he.Code)
	}
	if he.Message != wantMessage {
		t.Errorf("message = %v, want %q", he.Message, wantMessage)
	}
}

// The credentials a request can carry.
var (
	adminTokenAuth  = &apikit.AuthInfo{CredentialType: "admin_token"}
	adminAPIKeyAuth = &apikit.AuthInfo{CredentialType: "api_key", UserID: "a1", Role: "admin"}
	userAPIKeyAuth  = &apikit.AuthInfo{CredentialType: "api_key", UserID: "u1", Role: "user"}
)

// patAuth is a personal access token of user u1 with the given role.
func patAuth(role string, permissions ...string) *apikit.AuthInfo {
	return &apikit.AuthInfo{CredentialType: "pat", UserID: "u1", Role: role, TokenID: "t1", Permissions: permissions}
}

func TestRequirePermission_AdminTokenAndAPIKeyPass(t *testing.T) {
	credentials := map[string]*apikit.AuthInfo{
		"admin token":         adminTokenAuth,
		"api key of an admin": adminAPIKeyAuth,
		"api key of a user":   userAPIKeyAuth,
	}
	permissions := [][2]string{{"widgets", "read"}, {"never", "registered"}}

	for name, info := range credentials {
		for _, p := range permissions {
			t.Run(name+"/"+p[0]+":"+p[1], func(t *testing.T) {
				if err := apikit.RequirePermission(contextWithAuth(info), p[0], p[1]); err != nil {
					t.Errorf("RequirePermission = %v, want nil", err)
				}
			})
		}
	}
}

func TestRequirePermission_TokenWithThePermissionPasses(t *testing.T) {
	c := contextWithAuth(patAuth("user", "users:read", "widgets:read"))

	if err := apikit.RequirePermission(c, "widgets", "read"); err != nil {
		t.Errorf("RequirePermission = %v, want nil", err)
	}
}

func TestRequirePermission_TokenWithoutThePermissionIsRefused(t *testing.T) {
	tests := []struct {
		name        string
		permissions []string
		resource    string
		action      string
	}{
		{"another action", []string{"widgets:read"}, "widgets", "create"},
		{"no permissions", nil, "widgets", "read"},
		{"a prefix of the action", []string{"widgets:read"}, "widgets", "rea"},
		{"a prefix of the resource", []string{"widgets:read"}, "widget", "read"},
		{"a longer permission", []string{"widgets:read:extra"}, "widgets", "read"},
		{"a permission no registry holds", []string{"users:read"}, "never", "registered"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := contextWithAuth(patAuth("user", tt.permissions...))

			err := apikit.RequirePermission(c, tt.resource, tt.action)

			assertRefusal(t, err, "insufficient permissions")
		})
	}
}

func TestRequirePermission_NoAuthInfoIsRefused(t *testing.T) {
	err := apikit.RequirePermission(contextWithAuth(nil), "widgets", "read")

	assertRefusal(t, err, "forbidden")
}

func TestRequireAdmin_AdminLevelPasses(t *testing.T) {
	for name, info := range map[string]*apikit.AuthInfo{
		"admin token":         adminTokenAuth,
		"api key of an admin": adminAPIKeyAuth,
	} {
		t.Run(name, func(t *testing.T) {
			if err := apikit.RequireAdmin(contextWithAuth(info)); err != nil {
				t.Errorf("RequireAdmin = %v, want nil", err)
			}
		})
	}
}

func TestRequireAdmin_EveryoneElseIsRefused(t *testing.T) {
	for name, info := range map[string]*apikit.AuthInfo{
		"api key of a user": userAPIKeyAuth,
		"token of a user":   patAuth("user", "widgets:read"),
		"token of an admin with every permission": patAuth("admin",
			"users:read", "users:write", "orgs:read", "orgs:write", "keys:read", "keys:manage",
			"tokens:read", "tokens:write", "tokens:manage", "widgets:read"),
		"no AuthInfo": nil,
	} {
		t.Run(name, func(t *testing.T) {
			err := apikit.RequireAdmin(contextWithAuth(info))

			assertRefusal(t, err, "forbidden")
		})
	}
}

func TestRequireOwnerOrAdmin_OwnerAndAdminPass(t *testing.T) {
	tests := []struct {
		name  string
		info  *apikit.AuthInfo
		owner string
	}{
		{"api key of the owner", userAPIKeyAuth, "u1"},
		{"token of the owner", patAuth("user"), "u1"},
		{"admin token", adminTokenAuth, "u1"},
		{"admin token, no owner", adminTokenAuth, ""},
		{"api key of an admin who is not the owner", adminAPIKeyAuth, "u1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := apikit.RequireOwnerOrAdmin(contextWithAuth(tt.info), tt.owner); err != nil {
				t.Errorf("RequireOwnerOrAdmin = %v, want nil", err)
			}
		})
	}
}

func TestRequireOwnerOrAdmin_EveryoneElseIsRefused(t *testing.T) {
	tests := []struct {
		name  string
		info  *apikit.AuthInfo
		owner string
	}{
		{"api key of another user", userAPIKeyAuth, "u2"},
		{"token of another user", patAuth("user", "widgets:read"), "u2"},
		{"an empty owner matches nobody", userAPIKeyAuth, ""},
		{"no AuthInfo, no owner", nil, ""},
		{"no AuthInfo", nil, "u1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := apikit.RequireOwnerOrAdmin(contextWithAuth(tt.info), tt.owner)

			assertRefusal(t, err, "forbidden")
		})
	}
}
