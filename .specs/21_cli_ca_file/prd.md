---
spec_id: "21"
spec_name: "cli_ca_file"
title: "Trust a private certificate authority in the CLI"
status: "active"
created_at: "2026-12-10T21:01:04Z"
intent_hash: "81f1a6abe96b58b142b5a47176bb06c02a1d1b623cfa9af22fe6a6d77f0a34ab"
contract_hash:
  requirements.json: "b0d479ceddfd8d211aac7f971ff0b2f2e500e2ce67ab9b0ded56a0e72cc31da1"
  tasks.json: "e67293f226047b554bd733284f779b5e331a92ee00301db8287c284a96dcdfea"
schema_version: 3
source: "docs/prd/02-support-service-accounts-in-consuming-projects.md"
---
# Trust a private certificate authority in the CLI

## Intent

Let a CLI built on apikit's command tree talk to a server whose certificate is signed by a private certificate authority: the operator names a file of CA certificates once, every request the CLI sends then trusts those authorities as well as the system's, and the CLI refuses to send anything when the file cannot be used or the server's certificate is not trusted.

## Goals

- A CLI built on apikit's command tree reaches a server whose certificate is signed by a private CA when it is given that CA's certificate, and refuses to send a request when the CA file cannot be used.
- The setting is given like the CLI's other settings, by flag, environment variable or `config.toml`, and `login` stores it.
- A consuming project's own commands get the same trust with no code of their own.

## Non-goals

- Local users, tokens for them and the exported permission checks. Packages `18_local_users`, `19_local_user_tokens` and `20_exported_permission_checks`.
- Serving HTTPS from apikit's server. It keeps listening on plain HTTP; a consuming project puts TLS in front of it (a proxy or a route).
- A CA setting in the Go and Python SDK clients. The Go client already takes a caller's `http.Client` (`WithHTTPClient`).
- Mutual TLS: the CLI presents no client certificate.
- A way to switch certificate verification off.
- A CA setting for a client a consuming project builds itself with `NewCLIClient`. The setting reaches the client the command tree provides.

## Background

- The CLI's HTTP client (`CmdClient` in `internal/cli/user.go`, exported as `apikit.CLIClient`) uses `http.DefaultClient`, and so the system's certificate authorities. `login` (`internal/cli/login.go`: provider discovery, code exchange, API key validation) and `version` (`internal/cli/version.go`) send their requests with `http.DefaultClient` too.
- The CLI's settings are `endpoint_url`, `user_id` and `api_key`, each from a persistent flag of the root command, then a prefixed environment variable (`<PREFIX>_ENDPOINT_URL`), then `$HOME/.<prefix>/config.toml` (`internal/cli/config.go`, `internal/cli/root.go`). The three existing settings also fall back to an unprefixed variable (`ENDPOINT_URL`), kept for backward compatibility. There is no way to name a CA.
- The root command's `PersistentPreRunE` resolves the settings and puts a `CmdClient` in the command's context; the built-in authenticated commands, the `admin` commands and a consuming project's commands (`apikit.CLIClientFromCmd`) take it from there. `login` and `version` are marked `auth: none`, skip that step and resolve the endpoint themselves (`ResolveEndpointURL`).
- `login` writes `endpoint_url`, `user_id` and `api_key` to `config.toml` (`SaveConfig`) after it succeeded, in both its browser flow and its `--api-key` flow.
- `version` prints the CLI's version whether or not a server answers: when the server cannot be reached it writes a warning to stderr, leaves `server_version` out and exits 0.
- An error from a command is printed as the error envelope on stdout; an error that is not an API refusal gives exit code 2 (`ExitCode` in `internal/cli/output.go`).
- Two things a consuming project might expect to be missing are already there: the CLI prints `error_type` in its error envelope (`internal/cli/output.go`), and `CmdClient.DoRequest` applies its 30 s timeout only when the context has no deadline.
- This PRD comes from fleetctl (github.com/rhadp-examples/fleetctl), whose CLI talks to a server behind a private CA.

## Requirements

### Trusting a private certificate authority in the CLI

A CLI built on apikit's command tree takes one more setting, the path of a PEM file with one or more CA certificates: the flag `--ca-file`, then the environment variable `<PREFIX>_CA_FILE`, then `ca_file` in `config.toml`, resolved as the other settings are. It is optional. When it is set, every request the CLI sends, those of `login` and `version` and of a consuming project's commands that use `CLIClientFromCmd` among them, accepts a server certificate signed by a CA in that file as well as one signed by a CA the system trusts. When it is not set, nothing changes.

`akc login` writes `ca_file` to `config.toml` when it was given, beside the settings it writes today. `docs/cli.md`, `docs/custom-cli.md` and `docs/configuration.md` describe the setting.

Failures:

- The file does not exist or cannot be read: exit code 2, the error names the path, and no request is sent.
- The file holds no PEM certificate: exit code 2, the error says so and names the path, and no request is sent.
- The server's certificate is signed by no CA the CLI trusts: exit code 2, the error says the certificate is not trusted and names the endpoint; no credential is sent.
- An endpoint URL that begins with `http://`: the setting is ignored and the request is sent as today.

## Design Decisions

1. **Does apikit serve HTTPS?** No; a consuming project puts TLS in front. Only the CLI's CA setting is added. Why: The person's decision.
2. **Does the CA file replace the system's authorities or add to them?** It adds. Why: A CLI that talks to a private server still follows redirects and logs in through public sites.
3. **Is the CA setting written by `login`?** Yes, when given. Why: `login` is where the other settings are stored, and a login that succeeded with a CA would be followed by commands that fail without it.
4. **Do the SDK clients get a CA setting?** No. Why: The Go client already takes an `http.Client`; adding a second way would be the only thing this PRD does to the SDKs beyond the new endpoint.
5. **In which form does `login` store the path?** As an absolute path, whichever source it came from. Why: The commands that follow run from other working directories, where a relative path would name another file. Decided in the spec run.
6. **Does the setting fall back to an unprefixed `CA_FILE` variable?** No: only `<PREFIX>_CA_FILE`. Why: The unprefixed fallback of the three older settings exists for backward compatibility, which a new setting has none of, and `CA_FILE` is a name other tools may set. Decided in the spec run.
7. **What are the error messages?** `cannot read CA file <path>: <reason>`, `CA file <path> contains no PEM certificate` and `server certificate is not trusted: <endpoint_url>: <reason>`. Why: The PRD fixes what each names, not its words. Decided in the spec run.
8. **Which failures count as a certificate that is not trusted?** Every failure to verify the server's certificate during the TLS handshake: an unknown authority, an expired certificate, a name that does not match. The message is given whether or not a CA file is set. Why: In each case the CLI cannot tell whom it is talking to, and the credential must not be sent. Decided in the spec run.
9. **How does `version` treat these failures?** As it treats a server it cannot reach: a warning on stderr that carries the same message, no `server_version`, exit code 0. With an unusable CA file it sends no request. Why: `version` reports the CLI's own version whether or not a server answers, and it sends no credential. Decided in the spec run, from `internal/cli/version.go`.
10. **Is the CA file read when the endpoint is `http://`?** No: the setting is ignored entirely, so a path that names no file is no error there. Why: The PRD says the setting is ignored and the request is sent as today. Decided in the spec run.
11. **What does `login` store when no CA file is set?** `ca_file = ""`, as it stores every key it knows. A `config.toml` written before this change, without the key, reads as no CA file. Decided in the spec run.

## Dependencies

- `.specs/archive/13_cli_core`: the CLI's settings, its root command and `version`, which this extends. Archived, in an earlier format version.
- `.specs/archive/15_cli_user_commands`: `login` and the authenticated commands. Archived.

## Verified External API

- `crypto/x509` (Go 1.27 standard library): `SystemCertPool() (*CertPool, error)` returns a copy of the system pool; `(*CertPool).AppendCertsFromPEM(pemCerts []byte) (ok bool)` reports whether any certificate was parsed.
- `crypto/tls`: `Config.RootCAs *x509.CertPool`, nil meaning the host's root CA set; `CertificateVerificationError` is the error of a failed certificate verification during the handshake.
- `net/http`: `Transport.TLSClientConfig *tls.Config`.
- `net/http/httptest`: `(*Server).Certificate() *x509.Certificate`, the certificate of a TLS test server, for the tests.

## Glossary

- **CA file**: A PEM file of one or more certificate authority certificates the CLI trusts in addition to the system's.
- **consuming project**: A program that imports apikit as a library and adds its own routes, permissions and CLI commands.
- **command tree**: The root command from `apikit.RootCommand` with the built-in commands and a project's own added to it.
- **error envelope**: The JSON object the CLI prints on stdout for an error: `{"error": {"code": <number>, "message": "<text>"}}`.
