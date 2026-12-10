package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

// newAdminUsersCmd returns the admin users command group with subcommands:
// list, show, create, update, promote, demote, block, unblock.
// The parent command has no RunE — invoking it directly prints help.
func newAdminUsersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "users",
		Short: "Manage users (admin)",
	}

	// list subcommand — no positional args, optional --include-blocked flag.
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List all users",
		Args:  cobra.NoArgs,
		Annotations: map[string]string{
			"method": "GET",
			"path":   "/users",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			includeBlocked, _ := cmd.Flags().GetBool("include-blocked")
			result, err := runner.ListUsers(context.Background(), includeBlocked)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}
	listCmd.Flags().Bool("include-blocked", false, "Include blocked users in the response")

	// show subcommand — requires exactly one positional arg (user selector).
	showCmd := &cobra.Command{
		Use:   "show <id|username|email>",
		Short: "Show a user by ID, username, or email",
		Long:  "Retrieve and display a user by UUID, username, or email address.",
		Args:  adminCheckMissingArg("id"),
		Annotations: map[string]string{
			"method": "GET",
			"path":   "/users/:id",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			id := args[0]
			result, err := runner.GetUserByID(context.Background(), id)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}

	// create subcommand — no positional args; --username and --email are
	// required, --provider and --provider-id are given together or not at all.
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new user",
		Long: `Create a new user.

With --provider and --provider-id the user carries that OAuth identity and
logs in through that provider. With neither, the user is a local user: it has
no OAuth identity, its provider is "local", it cannot log in through a
provider and it cannot be promoted to admin.`,
		Args: cobra.NoArgs,
		Annotations: map[string]string{
			"method": "POST",
			"path":   "/users",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validate required flags in order: username, email.
			username, err := adminCheckRequiredFlag(cmd, "username")
			if err != nil {
				return err
			}
			email, err := adminCheckRequiredFlag(cmd, "email")
			if err != nil {
				return err
			}

			// --provider and --provider-id come as a pair: with one of them
			// given the other is required, with neither the user is local.
			provider, _ := cmd.Flags().GetString("provider")
			providerID, _ := cmd.Flags().GetString("provider-id")
			if provider != "" && providerID == "" {
				return adminHandleError(cmd, fmt.Errorf("missing required flag: --provider-id"))
			}
			if providerID != "" && provider == "" {
				return adminHandleError(cmd, fmt.Errorf("missing required flag: --provider"))
			}

			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			result, err := runner.CreateUser(context.Background(), username, email, provider, providerID)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}
	createCmd.Flags().String("username", "", "Username for the new user")
	createCmd.Flags().String("email", "", "Email address for the new user")
	createCmd.Flags().String("provider", "", "OAuth provider name (optional; leave out with --provider-id to create a local user)")
	createCmd.Flags().String("provider-id", "", "Provider-specific user ID (optional; required with --provider)")

	// update subcommand — requires exactly one positional arg (user selector); --full-name flag.
	updateCmd := &cobra.Command{
		Use:   "update <id|username|email>",
		Short: "Update a user by ID, username, or email",
		Long:  "Update a user identified by UUID, username, or email address.",
		Args:  adminCheckMissingArg("id"),
		Annotations: map[string]string{
			"method": "PATCH",
			"path":   "/users/:id",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validate required --full-name flag.
			fullName, err := adminCheckRequiredFlag(cmd, "full-name")
			if err != nil {
				return err
			}

			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			id := args[0]
			result, err := runner.UpdateUserByID(context.Background(), id, fullName)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}
	updateCmd.Flags().String("full-name", "", "Full name of the user")

	// promote subcommand — requires exactly one positional arg (user selector).
	promoteCmd := &cobra.Command{
		Use:   "promote <id|username|email>",
		Short: "Grant admin role to a user",
		Long:  "Promote a user to admin by UUID, username, or email address.",
		Args:  adminCheckMissingArg("id"),
		Annotations: map[string]string{
			"method": "POST",
			"path":   "/users/:id/promote",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			id := args[0]
			result, err := runner.PromoteUser(context.Background(), id)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}

	// demote subcommand — requires exactly one positional arg (user selector).
	demoteCmd := &cobra.Command{
		Use:   "demote <id|username|email>",
		Short: "Revoke admin role from a user",
		Long:  "Demote a user from admin by UUID, username, or email address.",
		Args:  adminCheckMissingArg("id"),
		Annotations: map[string]string{
			"method": "POST",
			"path":   "/users/:id/demote",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			id := args[0]
			result, err := runner.DemoteUser(context.Background(), id)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}

	// block subcommand — requires exactly one positional arg (user selector).
	blockCmd := &cobra.Command{
		Use:   "block <id|username|email>",
		Short: "Block a user",
		Long:  "Block a user by UUID, username, or email address.",
		Args:  adminCheckMissingArg("id"),
		Annotations: map[string]string{
			"method": "POST",
			"path":   "/users/:id/block",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			id := args[0]
			result, err := runner.BlockUser(context.Background(), id)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}

	// unblock subcommand — requires exactly one positional arg (user selector).
	unblockCmd := &cobra.Command{
		Use:   "unblock <id|username|email>",
		Short: "Unblock a user",
		Long:  "Unblock a user by UUID, username, or email address.",
		Args:  adminCheckMissingArg("id"),
		Annotations: map[string]string{
			"method": "POST",
			"path":   "/users/:id/unblock",
			"auth":   "admin",
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := ClientFromContext(cmd.Context())
			if raw == nil {
				return adminHandleError(cmd, fmt.Errorf("configuration not loaded: missing endpoint URL or API key"))
			}
			runner, ok := raw.(*UsersRunner)
			if !ok {
				return adminHandleError(cmd, fmt.Errorf("invalid client configuration"))
			}

			id := args[0]
			result, err := runner.UnblockUser(context.Background(), id)
			if err != nil {
				return adminHandleError(cmd, err)
			}
			if err := adminPrintJSON(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}

	cmd.AddCommand(
		listCmd,
		showCmd,
		createCmd,
		updateCmd,
		promoteCmd,
		demoteCmd,
		blockCmd,
		unblockCmd,
	)

	return cmd
}
