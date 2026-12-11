package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

// newAdminTokensCmd returns the admin tokens command group with subcommands:
// list, revoke and create.
// The parent command has no RunE — invoking it directly prints help.
func newAdminTokensCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tokens",
		Short: "Manage user personal access tokens (admin)",
	}

	// list subcommand — requires exactly one positional arg (user selector).
	listCmd := &cobra.Command{
		Use:   "list <user_id|username|email>",
		Short: "List a user's personal access tokens",
		Long:  "List all personal access tokens for a user identified by UUID, username, or email address.",
		Args:  adminCheckMissingArg("user_id"),
		Annotations: map[string]string{
			"method": "GET",
			"path":   "/users/:id/tokens",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*TokensRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			userID := args[0]
			result, err := runner.ListUserTokens(context.Background(), userID)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}

	// revoke subcommand — requires exactly two positional args (user selector, token ID).
	revokeCmd := &cobra.Command{
		Use:   "revoke <user_id|username|email> <token_id>",
		Short: "Revoke a user's personal access token",
		Long:  "Revoke a personal access token for a user identified by UUID, username, or email address.",
		Args:  adminCheckTwoArgs("user_id", "token_id"),
		Annotations: map[string]string{
			"method": "DELETE",
			"path":   "/users/:id/tokens/:token_id",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*TokensRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			userID := args[0]
			tokenID := args[1]
			if err := runner.RevokeUserToken(context.Background(), userID, tokenID); err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, struct{}{}); err != nil {
				return err
			}
			return nil
		},
	}

	cmd.AddCommand(
		listCmd,
		revokeCmd,
		newAdminTokensCreateCmd(),
	)

	return cmd
}

// newAdminTokensCreateCmd returns the `akc admin tokens create` subcommand:
// an admin creates a personal access token for a local user and gets the
// full token object, the plaintext token included, which is not shown again.
//
// It takes the flags of `akc tokens create` and treats them the same way:
// --permissions is split on commas and trimmed, and a list with no entry or
// an --expires other than 0, 30, 60 and 90 is refused before anything is sent.
func newAdminTokensCreateCmd() *cobra.Command {
	var (
		name        string
		permissions string
		expires     int
	)

	cmd := &cobra.Command{
		Use:   "create <user_id|username|email>",
		Short: "Create a personal access token for a local user",
		Long: "Create a personal access token for a local user identified by UUID, username, or email address.\n\n" +
			"The user must be a local user: a user who has an OAuth identity creates their own tokens with `tokens create`.\n" +
			"The token is printed once and cannot be retrieved later.",
		Args: adminCheckMissingArg("user_id"),
		Annotations: map[string]string{
			"method": "POST",
			"path":   "/users/:id/tokens",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := adminCheckRequiredFlag(cmd, "name"); err != nil {
				return err
			}
			if _, err := adminCheckRequiredFlag(cmd, "permissions"); err != nil {
				return err
			}
			perms, err := parsePermissions(permissions)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := validateExpires(expires); err != nil {
				return adminHandleError(cmd, err)
			}

			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*TokensRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			result, err := runner.CreateUserToken(context.Background(), args[0], name, perms, expires)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			return adminPrintJSON(cmd, result)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Token name (required)")
	cmd.Flags().StringVar(&permissions, "permissions", "", "Comma-separated permissions, e.g. users:read,orgs:read (required)")
	cmd.Flags().IntVar(&expires, "expires", 90, "Token expiry in days (0, 30, 60, or 90; 0 means no expiry)")

	return cmd
}
