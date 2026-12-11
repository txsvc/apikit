package oauth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/txsvc/apikit/internal/apiutil"
	"github.com/txsvc/apikit/internal/bootstrap"
	"github.com/txsvc/apikit/internal/db"
)

// callbackRequest represents the JSON body of POST /auth/callback.
type callbackRequest struct {
	Provider    string `json:"provider"`
	Code        string `json:"code"`
	RedirectURI string `json:"redirect_uri"`
	Expires     *int   `json:"expires"`
}

// RegisterOAuthHandlers mounts the OAuth endpoints on the given Echo group:
//   - GET  /auth/providers  — lists the ready providers (cached 5 min while
//     every configured provider is ready)
//   - POST /auth/callback   — exchanges an authorization code for a user + API key
//
// An optional after-user-create hook may be passed as the last argument.
// When provided, it is called within the transaction after a new user INSERT
// in the OAuth callback. Existing callers that omit the hook are unaffected.
func RegisterOAuthHandlers(group *echo.Group, registry *Registry, database *db.DB, externalURL string, hooks ...func(ctx context.Context, tx *sql.Tx, userID, username, email string) error) {
	var hook func(ctx context.Context, tx *sql.Tx, userID, username, email string) error
	if len(hooks) > 0 {
		hook = hooks[0]
	}
	group.GET("/auth/providers", handleProviders(registry))
	group.POST("/auth/callback", handleCallback(registry, database, externalURL, hook))
}

// handleCallback returns an Echo handler for POST /auth/callback.
// It implements the full OAuth callback flow:
//  1. Parse and validate request body
//  2. Look up the provider in the registry; one that is not ready is 503
//  3. Validate redirect URI against the allowlist
//  4. Exchange the authorization code for an access token
//  5. Retrieve user info from the identity provider
//  6. Upsert user record and generate API key within a single transaction
//  7. Return the user object and API key in the response
func handleCallback(registry *Registry, database *db.DB, externalURL string, afterUserCreate func(ctx context.Context, tx *sql.Tx, userID, username, email string) error) echo.HandlerFunc {
	return func(c echo.Context) error {
		// --- 8.1: Request parsing and validation ---

		var req callbackRequest
		if err := c.Bind(&req); err != nil {
			return oauthError(c, http.StatusBadRequest, err.Error())
		}

		// Validate required fields.
		if req.Provider == "" {
			return oauthError(c, http.StatusBadRequest, "provider is required")
		}
		if req.Code == "" {
			return oauthError(c, http.StatusBadRequest, "code is required")
		}
		if req.RedirectURI == "" {
			return oauthError(c, http.StatusBadRequest, "redirect_uri is required")
		}

		// Validate and default expires.
		expires := 90
		if req.Expires != nil {
			expires = *req.Expires
			switch expires {
			case 0, 30, 60, 90:
				// valid
			default:
				return oauthError(c, http.StatusBadRequest, "expires must be 0, 30, 60, or 90")
			}
		}

		// Provider lookup. A configured provider whose discovery document
		// was not accepted yet is not ready: no login can go through it.
		provider, configured := registry.Resolve(req.Provider)
		if !configured {
			return oauthError(c, http.StatusBadRequest, "unknown provider: "+req.Provider)
		}
		if provider == nil {
			return oauthError(c, http.StatusServiceUnavailable, "provider unavailable: "+req.Provider)
		}

		// --- 8.2: Redirect URI validation, code exchange, user info ---

		// Redirect URI validation.
		if err := ValidateRedirectURI(req.RedirectURI, externalURL); err != nil {
			return oauthError(c, http.StatusBadRequest, "redirect_uri is not allowed")
		}

		// Exchange authorization code for access token.
		ctx := c.Request().Context()
		accessToken, err := provider.Exchange(ctx, req.Code, req.RedirectURI)
		if err != nil {
			return oauthError(c, http.StatusUnauthorized, "authorization code exchange failed")
		}

		// Retrieve user info from the identity provider.
		userInfo, err := provider.UserInfo(ctx, accessToken)
		if errors.Is(err, ErrEmailNotVerified) {
			return oauthError(c, http.StatusBadGateway, "email not verified by provider")
		}
		if err != nil {
			return oauthError(c, http.StatusBadGateway, "failed to retrieve user info from provider")
		}
		// Guard against provider returning nil without error.
		if userInfo == nil {
			return oauthError(c, http.StatusBadGateway, "failed to retrieve user info from provider")
		}

		// Validate email is non-empty.
		if userInfo.Email == "" {
			return oauthError(c, http.StatusBadRequest, "provider returned empty email; email is required")
		}

		// Validate the provider identity. (provider, provider_id) is the key
		// that binds an OAuth login to a local account; an empty provider_id
		// would map every such login onto one shared account.
		if userInfo.ProviderID == "" {
			return oauthError(c, http.StatusBadGateway, "provider returned empty user id")
		}

		// Derive the username. Providers may return an empty display name;
		// fall back to a stable, provider-scoped identifier rather than
		// storing an empty (and globally unique) username.
		providerUsername := userInfo.Username
		if providerUsername == "" {
			providerUsername = req.Provider + "-" + userInfo.ProviderID
		}

		// --- 8.3 & 8.4: User upsert, key revocation, key generation in a single transaction ---

		// Capture the current time for consistent timestamps within the transaction.
		now := time.Now().UTC()
		nowStr := db.FormatTime(now)

		// These variables capture data from the transaction for the response.
		var (
			userID      string
			username    string
			email       string
			fullName    *string
			status      string
			role        string
			providerStr string
			providerID  string
			createdAt   string
			updatedAt   string
			apiKeyRes   *APIKeyResult
		)

		txErr := database.WithTx(ctx, func(tx *sql.Tx) error {
			// Query for existing user by (provider, provider_id).
			var existingID, existingUsername, existingEmail, existingRole, existingStatus string
			var existingFullName *string
			var existingCreatedAt, existingUpdatedAt string

			err := tx.QueryRowContext(ctx,
				`SELECT id, username, email, full_name, role, status, created_at, updated_at
				 FROM users WHERE provider = ? AND provider_id = ?`,
				req.Provider, userInfo.ProviderID,
			).Scan(&existingID, &existingUsername, &existingEmail, &existingFullName,
				&existingRole, &existingStatus, &existingCreatedAt, &existingUpdatedAt)

			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				// Unexpected DB error.
				return err
			}

			if err == nil {
				// Existing user found.
				if existingStatus == "blocked" {
					return errUserBlocked
				}

				// Update username, email, updated_at for active user.
				finalUsername := providerUsername
				_, updateErr := tx.ExecContext(ctx,
					`UPDATE users SET username = ?, email = ?, updated_at = ? WHERE id = ?`,
					providerUsername, userInfo.Email, nowStr, existingID,
				)
				if updateErr != nil && isUsernameConflict(updateErr) {
					// Another account already holds the provider-supplied
					// username (display names are user-controlled and not
					// unique across providers). Keep the existing username so
					// a provider-side rename can never lock a user out.
					finalUsername = existingUsername
					_, updateErr = tx.ExecContext(ctx,
						`UPDATE users SET email = ?, updated_at = ? WHERE id = ?`,
						userInfo.Email, nowStr, existingID,
					)
				}
				if updateErr != nil {
					return updateErr
				}

				// Populate response data from existing record (updated fields).
				userID = existingID
				username = finalUsername
				email = userInfo.Email
				fullName = existingFullName
				status = existingStatus
				role = existingRole
				providerStr = req.Provider
				providerID = userInfo.ProviderID
				createdAt = existingCreatedAt
				updatedAt = nowStr
			} else {
				// New user — determine role.
				newRole := "user"

				promote, promoteErr := bootstrap.ShouldAutoPromote(ctx, tx, userInfo.Email)
				if promoteErr != nil {
					return promoteErr
				}
				if promote {
					var adminCount int
					countErr := tx.QueryRowContext(ctx,
						`SELECT COUNT(*) FROM users WHERE role = 'admin'`,
					).Scan(&adminCount)
					if countErr != nil {
						return countErr
					}
					if adminCount == 0 {
						newRole = "admin"
					}
				}

				// Insert new user. The username column is globally unique but
				// the provider-supplied value is not (a Google display name can
				// equal a GitHub login), so on a username collision retry with
				// a numeric suffix instead of refusing the signup.
				newID := uuid.New().String()
				chosenUsername := ""
				for attempt := 0; attempt < maxUsernameAttempts; attempt++ {
					candidate := providerUsername
					if attempt > 0 {
						candidate = fmt.Sprintf("%s-%d", providerUsername, attempt+1)
					}
					_, insertErr := tx.ExecContext(ctx,
						`INSERT INTO users (id, username, email, full_name, role, status, provider, provider_id, created_at, updated_at)
						 VALUES (?, ?, ?, NULL, ?, 'active', ?, ?, ?, ?)`,
						newID, candidate, userInfo.Email, newRole,
						req.Provider, userInfo.ProviderID, nowStr, nowStr,
					)
					if insertErr == nil {
						chosenUsername = candidate
						break
					}
					if !isUsernameConflict(insertErr) || attempt == maxUsernameAttempts-1 {
						return insertErr
					}
				}

				// Populate response data.
				userID = newID
				username = chosenUsername
				email = userInfo.Email
				fullName = nil
				status = "active"
				role = newRole
				providerStr = req.Provider
				providerID = userInfo.ProviderID
				createdAt = nowStr
				updatedAt = nowStr

				// Call the after-user-create hook if registered (04-REQ-2.1).
				// The hook runs within the transaction so that any side effects
				// (e.g. personal org creation) are atomic with the user INSERT.
				// A non-nil error rolls back the entire transaction (04-REQ-2.2).
				if afterUserCreate != nil {
					if hookErr := afterUserCreate(ctx, tx, newID, chosenUsername, userInfo.Email); hookErr != nil {
						return hookErr
					}
				}
			}

			// --- 8.4: Key revocation and new key generation ---

			// Revoke all active (non-revoked) keys for this user.
			_, revokeErr := tx.ExecContext(ctx,
				`UPDATE api_keys SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
				nowStr, userID,
			)
			if revokeErr != nil {
				return revokeErr
			}

			// Generate new API key material.
			apiKeyRes, err = GenerateAPIKey(apiutil.TokenPrefix, expires)
			if err != nil {
				return err
			}

			// Compute expires_at for storage.
			var expiresAtStr *string
			if apiKeyRes.ExpiresAt != nil {
				s := db.FormatTime(*apiKeyRes.ExpiresAt)
				expiresAtStr = &s
			}

			// Insert new API key record.
			// CRITICAL: api_keys uses key_id as PK (no separate id column).
			// CRITICAL: expires_days (INTEGER NOT NULL) must be included.
			_, keyInsertErr := tx.ExecContext(ctx,
				`INSERT INTO api_keys (key_id, user_id, secret_hash, expires_days, expires_at, created_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				apiKeyRes.KeyID, userID, apiKeyRes.SecretHash,
				expires, expiresAtStr, nowStr,
			)
			if keyInsertErr != nil {
				return keyInsertErr
			}

			return nil
		})

		if txErr != nil {
			// Check for blocked user sentinel.
			if errors.Is(txErr, errUserBlocked) {
				return oauthError(c, http.StatusForbidden, "user is blocked")
			}
			// Map DB-layer errors to appropriate HTTP status codes.
			wrappedErr := db.WrapError(txErr)
			if errors.Is(wrappedErr, db.ErrConflict) {
				return oauthError(c, http.StatusConflict, "user already exists")
			}
			return oauthError(c, http.StatusInternalServerError, "internal server error")
		}

		// --- 8.5: Build and return success response ---

		var expiresAtResp *string
		if apiKeyRes.ExpiresAt != nil {
			s := db.FormatTime(*apiKeyRes.ExpiresAt)
			expiresAtResp = &s
		}

		resp := callbackResponse{
			User: callbackUser{
				ID:         userID,
				Username:   username,
				Email:      email,
				FullName:   fullName,
				Status:     status,
				Role:       role,
				Provider:   providerStr,
				ProviderID: providerID,
				CreatedAt:  createdAt,
				UpdatedAt:  updatedAt,
			},
			APIKey: callbackAPIKey{
				Key:       apiKeyRes.FullKey,
				KeyID:     apiKeyRes.KeyID,
				ExpiresAt: expiresAtResp,
			},
		}

		return c.JSON(http.StatusOK, resp)
	}
}

// maxUsernameAttempts bounds the number of INSERT attempts made while
// searching for a free username (base, base-2, base-3, ...).
const maxUsernameAttempts = 10

// isUsernameConflict reports whether err is a UNIQUE constraint violation on
// users.username. SQLite reports the offending column in the error text and
// db.WrapError collapses all constraint failures into ErrConflict, so the
// column identity has to be recovered from the message. A failed statement
// inside a SQLite transaction only aborts that statement, so callers may
// retry within the same transaction.
func isUsernameConflict(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: users.username")
}

// errUserBlocked is a sentinel error used within the db.WithTx callback to
// signal that the matched user has status='blocked'. The transaction is rolled
// back and the handler returns HTTP 403.
var errUserBlocked = errors.New("user is blocked")

// oauthError writes a standard JSON error response envelope.
// Produces the same format as the root apikit.WriteAPIError function:
//
//	{"error": {"code": <int>, "message": "<string>"}}
//
// Defined locally to avoid a circular import with the root apikit package.
func oauthError(c echo.Context, code int, message string) error {
	type detail struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	type envelope struct {
		Error detail `json:"error"`
	}
	return c.JSON(code, envelope{
		Error: detail{Code: code, Message: message},
	})
}
