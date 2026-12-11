package apikit

import (
	"github.com/spf13/cobra"
	"github.com/txsvc/apikit/internal/cli"
)

// RootCommand returns the base CLI command tree (version, help,
// persistent flags for --endpoint-url, --api-key, --user-id).
// Add subcommands with rootCmd.AddCommand().
func RootCommand() *cobra.Command {
	return cli.RootCommand()
}

// LoginCmd returns the `login` command for browser-based OAuth authentication.
func LoginCmd() *cobra.Command { return cli.NewLoginCmd() }

// UserCmd returns the `user` command group (show, update).
func UserCmd() *cobra.Command { return cli.NewUserCmd() }

// KeysCmd returns the `keys` command group (list, refresh, revoke).
func KeysCmd() *cobra.Command { return cli.NewKeysCmd() }

// TokensCmd returns the `tokens` command group (create, list, show, revoke).
func TokensCmd() *cobra.Command { return cli.NewTokensCmd() }

// OrgsCmd returns the `orgs` command group (list, show, members).
func OrgsCmd() *cobra.Command { return cli.NewOrgsCmd() }

// AdminCmd returns the `admin` command group (users, orgs, keys, tokens).
func AdminCmd() *cobra.Command { return cli.NewAdminCmd() }

// CLIExecute runs the root command with centralized error handling.
// Returns the error from Execute() for the caller to handle exit codes.
func CLIExecute() error { return cli.Execute() }

// CLIPrintError writes a JSON error envelope to stdout for a non-nil error.
// Skips errors already printed by command-level handlers.
func CLIPrintError(err error) { cli.PrintError(err) }

// CLIExitCode maps an error to an integer exit code:
//   - 0: nil (success)
//   - 1: API error (APIError, or CLIError/CmdError with code 1 or >= 400)
//   - 2: client error (CLIError/CmdError with code 2 or other non-API codes, or other non-nil errors)
func CLIExitCode(err error) int { return cli.ExitCode(err) }

// ---------------------------------------------------------------------------
// Public CLI client API for custom commands
// ---------------------------------------------------------------------------

// CLIClient is an authenticated HTTP client for CLI commands. It handles
// Bearer-token injection, JSON request/response marshaling, the /api/v1
// path prefix, and server error envelope decoding.
//
// Custom commands should retrieve the client from the Cobra context via
// CLIClientFromCmd rather than constructing one directly — this ensures
// the client inherits credentials resolved by apikit's PersistentPreRunE
// (config file, environment variables, and CLI flags), and the CA file
// setting with them.
type CLIClient = cli.CmdClient

// CLIError represents a client-side or API error with an integer code and
// message. It satisfies the error interface and is used by CLIHandleError
// to render JSON error envelopes.
type CLIError = cli.CmdError

// NewCLIClient constructs a CLIClient with the given endpoint URL and API
// key. Prefer CLIClientFromCmd for commands registered on apikit's root
// command tree — it automatically uses resolved credentials.
//
// A client built here does not carry the CA file setting (--ca-file,
// <PREFIX>_CA_FILE, ca_file in config.toml): it verifies a server's
// certificate against the system's certificate authorities alone. Only the
// client from the command tree, which CLIClientFromCmd returns, trusts the
// CA file.
func NewCLIClient(endpointURL, apiKey string) *CLIClient {
	return cli.NewCmdClient(endpointURL, apiKey)
}

// NewCLIError creates a CLIError with the given code and message.
func NewCLIError(code int, message string) *CLIError {
	return cli.NewCmdError(code, message)
}

// CLIClientFromCmd retrieves the authenticated CLIClient from a Cobra
// command's context. The client is injected by apikit's PersistentPreRunE
// after resolving credentials from flags, environment variables, and the
// config file. Returns an error if no client is available (e.g., the user
// has not run "login" yet).
//
// The client carries the CA file setting: when a CA file is set and the
// endpoint URL begins with https://, its requests accept a server
// certificate signed by a CA of that file as well as one the system trusts,
// with no code in the command. A server certificate that fails verification
// makes DoRequest and DoRequestRaw return a CLIError with code 2 and the
// message "server certificate is not trusted: <endpoint_url>: <reason>";
// the request and its credential are not sent.
func CLIClientFromCmd(cmd *cobra.Command) (*CLIClient, error) {
	return cli.NewAuthenticatedCmdClient(cmd)
}

// CLIPrintResult writes v as indented JSON (two-space indent, no HTML
// escaping) to cmd's stdout. Use this for successful command output.
func CLIPrintResult(cmd *cobra.Command, v any) error {
	return cli.CmdPrintJSON(cmd, v)
}

// CLIHandleError writes a JSON error envelope to cmd's stdout and returns
// the error wrapped so that CLIPrintError will not double-print it.
// Use this to report errors from custom command RunE functions.
func CLIHandleError(cmd *cobra.Command, err error) error {
	return cli.CmdHandleError(cmd, err)
}
