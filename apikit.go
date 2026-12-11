// Package apikit provides the foundational HTTP server infrastructure.
package apikit

import (
	"context"
	"fmt"

	"github.com/labstack/echo/v4"
	"github.com/sirupsen/logrus"

	"github.com/txsvc/apikit/internal/apiutil"
	"github.com/txsvc/apikit/internal/auth"
	"github.com/txsvc/apikit/internal/authctx"
	"github.com/txsvc/apikit/internal/bootstrap"
	"github.com/txsvc/apikit/internal/config"
	"github.com/txsvc/apikit/internal/db"
	"github.com/txsvc/apikit/internal/keys"
	"github.com/txsvc/apikit/internal/oauth"
)

func init() {
	apiutil.TokenPrefix = TokenPrefix
}

// Build-time configurable variables, overridable via -ldflags.
var (
	// Version holds the semantic version string.
	Version = "dev"
	// Commit holds the short git commit SHA.
	Commit = "dev"
	// BuildTime holds the UTC build timestamp (e.g. "2025-06-01T00:00:00Z").
	BuildTime = ""
	// TokenPrefix is the token namespace prefix.
	TokenPrefix = "ak"
)

// Config is a type alias for the internal config type.
// This allows consumers to use *apikit.Config without importing internal/config.
type Config = config.Config

// DB is a type alias for the internal db type.
// Consumers can use *apikit.DB without importing internal/db.
type DB = db.DB

// Provider is a type alias for the internal oauth.Provider interface.
// Consuming projects can implement custom providers without importing internal/oauth.
type Provider = oauth.Provider

// UserInfo is a type alias for the internal oauth.UserInfo struct.
// Consuming projects can use *apikit.UserInfo without importing internal/oauth.
type UserInfo = oauth.UserInfo

// APIKeyResult is a type alias for the internal keys.APIKeyResult struct.
// Consumers can use *apikit.APIKeyResult without importing internal/keys.
type APIKeyResult = keys.APIKeyResult

// AuthInfo is a type alias for the internal authctx.AuthInfo struct.
// Consumers can use *apikit.AuthInfo to inspect the authenticated credential
// without importing internal/authctx.
type AuthInfo = authctx.AuthInfo

// AuthError is a type alias for the internal auth.AuthError struct.
// Consumers can use *apikit.AuthError to inspect authentication error details
// (Code, Message) without importing internal/auth.
type AuthError = auth.AuthError

// Sentinels for credential validation errors returned by ValidateCredential.
var (
	// ErrUnrecognizedToken is returned when a token string cannot be parsed as any supported token type.
	ErrUnrecognizedToken = auth.ErrUnrecognizedToken
	// ErrInvalidCredentials is returned when a credential is not found, its format or hex suffix is invalid, or its secret does not match.
	ErrInvalidCredentials = auth.ErrInvalidCredentials
	// ErrCredentialRevoked is returned when the credential has been revoked.
	ErrCredentialRevoked = auth.ErrCredentialRevoked
	// ErrCredentialExpired is returned when the credential has passed its expiration date.
	ErrCredentialExpired = auth.ErrCredentialExpired
	// ErrUserBlocked is returned when the user owning the credential is in blocked status.
	ErrUserBlocked = auth.ErrUserBlocked
	// ErrInternalServer is returned when an internal database or server error occurs during validation.
	ErrInternalServer = auth.ErrInternalServer
)

// ValidateCredential validates a raw token string (admin token, API key, or PAT)
// against the database without requiring an Echo context.
// The rawToken may optionally include a "Bearer " prefix.
// Returns the resolved AuthInfo or an AuthError.
func ValidateCredential(ctx context.Context, database *DB, rawToken string) (*AuthInfo, error) {
	return auth.ValidateCredential(ctx, database, rawToken)
}

// GetAuthInfo retrieves the AuthInfo struct from the Echo request context.
// Returns nil if no AuthInfo has been injected (e.g. no auth middleware ran).
func GetAuthInfo(c echo.Context) *AuthInfo {
	return authctx.GetAuthInfo(c)
}

// SetAuthInfo stores the AuthInfo in the request's context.Context, making it
// available via GetAuthInfo. Test code can call this to inject auth state
// without running the full middleware stack.
func SetAuthInfo(c echo.Context, info *AuthInfo) {
	authctx.SetAuthInfo(c, info)
}

// GetUserID returns the authenticated user's UUID string from the context
// AuthInfo, or an empty string if AuthInfo is nil or UserID is empty.
func GetUserID(c echo.Context) string {
	return authctx.GetUserID(c)
}

// RequirePermission decides whether the request may use the permission
// resourceType:action, with the rule apikit's own handlers use. It returns nil
// when the request may proceed:
//
//   - for the admin token and for any API key, which carry every permission
//     of their access level; no permission list is looked at
//   - for a personal access token whose permissions hold exactly the string
//     resourceType:action
//
// For a personal access token without that permission it returns an
// *echo.HTTPError with status 403 and the message "insufficient permissions".
// A permission that was never registered is checked like any other: no token
// can carry it, so only the admin token and API keys pass. For a request with
// no AuthInfo, such as one on a route outside the authenticated API group, it
// returns an *echo.HTTPError with status 403 and the message "forbidden".
//
// A handler returns the error unchanged, and the server answers 403 with the
// error envelope:
//
//	api := server.APIGroup()
//	api.GET("/widgets", func(c echo.Context) error {
//	    if err := apikit.RequirePermission(c, "widgets", "read"); err != nil {
//	        return err
//	    }
//	    return c.JSON(http.StatusOK, widgets)
//	})
//
// Register the permission by passing it to Server.MountHandlers, so that
// tokens can carry it.
func RequirePermission(c echo.Context, resourceType, action string) error {
	return auth.RequirePermission(c, resourceType, action)
}

// RequireAdmin decides whether the request has admin-level access, with the
// rule apikit's own handlers use. It returns nil for the admin token and for
// the API key of a user with role "admin".
//
// For every other request it returns an *echo.HTTPError with status 403 and
// the message "forbidden": the API key of a user with role "user", a request
// with no AuthInfo, and any personal access token. A personal access token
// never passes, whatever permissions it carries and whatever the role of its
// user.
//
// A handler returns the error unchanged, and the server answers 403 with the
// error envelope.
func RequireAdmin(c echo.Context) error {
	return auth.RequireAdmin(c)
}

// RequireOwnerOrAdmin decides whether the request may touch a resource that
// belongs to the user resourceOwnerID, with the rule apikit's own handlers
// use. It returns nil when the authenticated user's id equals
// resourceOwnerID, for an API key and for a personal access token alike, and
// otherwise decides as RequireAdmin does.
//
// An empty resourceOwnerID matches nobody, so only an admin-level request
// passes. A request with no AuthInfo is refused. The refusal is an
// *echo.HTTPError with status 403 and the message "forbidden"; a handler
// returns it unchanged, and the server answers 403 with the error envelope.
func RequireOwnerOrAdmin(c echo.Context, resourceOwnerID string) error {
	return auth.RequireOwnerOrAdmin(c, resourceOwnerID)
}

// Permission defines a custom PAT permission scope. Register custom
// permissions by passing them to MountHandlers:
//
//	server.MountHandlers(database,
//	    apikit.Permission{Resource: "workspaces", Action: "read"},
//	    apikit.Permission{Resource: "workspaces", Action: "create"},
//	)
type Permission struct {
	Resource string
	Action   string
}

// ErrBootstrapComplete is returned by Bootstrap when the bootstrap sequence
// generates an admin token (first boot or token rotation). The caller must
// exit the process cleanly without starting the HTTP server — the operator
// needs to save the token and delete the file before the next start.
var ErrBootstrapComplete = bootstrap.ErrTokenGenerated

// BootstrapOptions configures the admin bootstrap sequence.
type BootstrapOptions struct {
	// AdminEmail is the designated admin email (--admin-email flag).
	// Required on first boot; silently ignored on subsequent boots.
	AdminEmail string
	// ResetToken triggers admin token rotation when true (--reset-admin-token flag).
	ResetToken bool
}

// LoadConfig loads the server configuration from config.toml,
// respecting XDG base directory conventions.
func LoadConfig() (*Config, error) {
	return config.Load()
}

// ConfigDir returns the directory containing config.toml,
// used for resolving adjacent files like admin_token.
func ConfigDir() string {
	return config.ConfigDir()
}

// ConfigPath returns the resolved path to config.toml.
func ConfigPath() string {
	return config.ConfigPath()
}

// OpenDatabase opens and initializes a SQLite database at the given path.
// The schema is applied automatically. The caller must call Close when done.
func OpenDatabase(path string) (*DB, error) {
	return db.Open(path)
}

// Bootstrap runs the admin bootstrap sequence when applicable.
// It detects whether bootstrap is needed (admin email provided, reset flag,
// or server already bootstrapped) and executes the appropriate sequence.
// Returns nil without action when no bootstrap is needed.
//
// Returns ErrBootstrapComplete when a token is generated (first boot or
// token rotation). The caller must exit the process cleanly without
// starting the HTTP server. Returns nil on a successful subsequent boot
// (server should proceed to start). Any other non-nil error is fatal.
//
// Must be called after the database is opened and before the HTTP server
// begins accepting requests.
func Bootstrap(ctx context.Context, database *DB, opts BootstrapOptions) error {
	var bootstrapped bool
	if err := database.SqlDB.QueryRow(
		"SELECT EXISTS(SELECT 1 FROM admin_config WHERE key = 'admin_token_hash')",
	).Scan(&bootstrapped); err != nil {
		return fmt.Errorf("checking bootstrap state: %w", err)
	}

	if opts.AdminEmail == "" && !opts.ResetToken && !bootstrapped {
		return nil
	}

	return bootstrap.Run(ctx, bootstrap.BootstrapParams{
		DB:          database.SqlDB,
		AdminEmail:  opts.AdminEmail,
		ResetToken:  opts.ResetToken,
		ConfigDir:   ConfigDir(),
		TokenPrefix: TokenPrefix,
		Logger:      logrus.StandardLogger(),
	})
}

// GenerateAPIKey creates a new API key for the given user, revoking any
// existing active keys. It delegates to keys.GenerateAPIKey.
func GenerateAPIKey(tx db.Executor, userID string, expiresDays int, logger echo.Logger) (*APIKeyResult, error) {
	return keys.GenerateAPIKey(tx, userID, expiresDays, logger)
}
