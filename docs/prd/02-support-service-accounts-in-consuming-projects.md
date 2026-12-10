# Support service accounts and permission checks in consuming projects

## Intent

Let a project built on apikit run without an identity provider and give non-human callers, such as AI agents and automation, credentials of their own: an admin creates a user that has no OAuth identity and issues permission-scoped personal access tokens for it, the project's own handlers check those permissions with the same rules apikit's handlers use, and the project's CLI can trust a server certificate signed by a private certificate authority.

## Goals

- With no OAuth provider configured, an admin holding only the admin token creates a user and a personal access token for it, and a request with that token is authenticated as that user.
- `akc admin users create --username <name> --email <email>` creates a local user, and `akc admin tokens create <user> --name <n> --permissions <list>` prints a token for it once. The same command for a user who has an OAuth identity is refused, and no token is created.
- A handler of a consuming project refuses a personal access token that lacks a permission, and lets an API key and the admin token through, by calling one exported function of the root package, with the result apikit's own handlers give.
- A CLI built on apikit's command tree reaches a server whose certificate is signed by a private CA when it is given that CA's certificate, and refuses to send a request when the CA file cannot be used.
- A database created by the current version keeps every user, key and token when the new version starts on it.
- The OpenAPI specification, the Go SDK, the Python SDK and `akc` cover the two new server behaviours.

## Non-goals

- Serving HTTPS from apikit's server. It keeps listening on plain HTTP; a consuming project puts TLS in front of it (a proxy or a route).
- API keys for local users, and passwords. A local user acts only through personal access tokens an admin creates.
- Attaching an OAuth identity to a local user later, or turning an OAuth user into a local one.
- Local users with admin rights. A personal access token is never admin-level, and a local user has no other credential.
- An admin creating a token for a user who has an OAuth identity. Such a user creates their own tokens, as today.
- Other expiry choices for tokens. The choices stay 0, 30, 60 and 90 days.
- A CA setting in the Go and Python SDK clients. The Go client already takes a caller's `http.Client` (`WithHTTPClient`).
- Mutual TLS: the CLI presents no client certificate.
- Roles or permissions for API keys. An API key keeps the full rights of its user.

## Background

- A user is created by an OAuth login or by an admin through `POST /users` (`createUser` in `internal/handlers/users.go`), which refuses a request without `provider` and `provider_id` with 400 `missing required field: <field>`. `akc admin users create` (`internal/cli/admin_users.go`) requires `--username`, `--email`, `--provider` and `--provider-id`. The `users` table (`internal/db/schema.go`) declares `provider` and `provider_id` as `NOT NULL` and unique together. A username and an email are each unique; a duplicate is refused with 409.
- An API key is issued only at OAuth login. So a user an admin created has no credential until the person behind it logs in with that provider identity.
- A personal access token is created only by its own user, through `POST /user/tokens` (`createPAT` in `internal/handlers/pat.go`): `name` (1 to 255 characters), `permissions` (each `resource:action` and in the permission registry) and `expires` (0, 30, 60 or 90 days, 90 when omitted). An admin can list and revoke another user's tokens (`GET /users/:id/tokens`, `DELETE /users/:id/tokens/:token_id`, `akc admin tokens list|revoke`, `Client.ListUserTokens`, `Client.RevokeUserToken`) but cannot create one.
- A consuming project registers its own permissions by passing `apikit.Permission` values to `Server.MountHandlers`, and tokens can then carry them. The functions that check them, `RequireAdmin`, `RequireOwnerOrAdmin` and `RequirePermission`, are in `internal/auth` (`auth.go`), which a consuming project cannot import. The root package exports `GetAuthInfo` and the `AuthInfo` type (`CredentialType`, `UserID`, `Role`, `KeyID`, `TokenID`, `Permissions`), so a project can only rebuild the rules by hand.
- The CLI's HTTP client (`CmdClient` in `internal/cli/user.go`) uses the system's certificate authorities. Its settings are `endpoint_url`, `user_id` and `api_key`, each from a flag, then a prefixed environment variable (`<PREFIX>_ENDPOINT_URL`), then `$HOME/.<prefix>/config.toml` (`internal/cli/config.go`, `internal/cli/root.go`). There is no way to name a CA.
- Two things a consuming project might expect to be missing are already there: the CLI prints `error_type` in its error envelope (`internal/cli/output.go`), and `CmdClient.DoRequest` applies its 30 s timeout only when the context has no deadline.
- This PRD comes from fleetctl (github.com/rhadp-examples/fleetctl), a fleet service built on apikit whose operators are people and AI agents alike. Its agents need tokens when no GitHub application is configured, its handlers need to check its own permissions, and its CLI talks to a server behind a private CA.

## Requirements

### Flow: Creating a local user

A user with no OAuth identity, made by an admin, for a caller that is not a person.

An admin sends `POST /users` with `username` and `email` and without `provider` and `provider_id`. The server creates the user with role `user` and status `active` and answers 201 with the user, whose `provider` is `local` and whose `provider_id` is the user's own id. `full_name` is taken as today. Every endpoint that returns users returns local users with the others, told apart by `provider`.

`akc admin users create --username <name> --email <email>` without `--provider` and `--provider-id` does this and prints the user as JSON. The Go SDK's `Client.CreateUser` with an empty `Provider` and `ProviderID`, and the Python SDK's `create_user` without them, do the same. With both given, all four behave as today.

A local user has no API key and cannot get one: no OAuth login matches it, since `local` is not a provider anyone can log in with. An admin shows, updates, blocks, unblocks and deletes it as any user. A blocked local user's tokens are refused as a blocked user's are today.

`local` is reserved: it cannot be the name of an OAuth provider.

Failures:

- `provider` given without `provider_id`, or the reverse, in the request: 400 `missing required field: <the missing one>`, as today. In `akc`: exit code 2 naming the missing flag, and no request is sent.
- `provider` given as `local` in the request: 400 `provider "local" is reserved`.
- A `username` or `email` that exists already: 409 `username already exists` or `email already exists`, as today, and no user is created.
- A caller that is not admin: 403 `forbidden`, as today.
- Promoting a local user (`POST` of the promote endpoint, `akc admin users promote`): 409 `local users cannot be admins`, and the role is unchanged.
- An OAuth login whose provider reports an email a local user has: no API key is issued for the local user and the local user is unchanged.
- A configuration with an OAuth provider named `local`: the server does not start, and the error names the reserved name.
- A database of the current version: the new version starts on it, and every user, API key and token in it reads back as before.

### Flow: Creating a personal access token for a local user

An admin issues the credential a local user acts with. It works only for local users: a user who has an OAuth identity creates their own tokens, as today.

An admin sends `POST /users/:id/tokens` (new) with the body `POST /user/tokens` takes: `name`, `permissions` and optionally `expires`. The user is named as the other `/users/:id` endpoints name one, and must be a local user. The server creates a token owned by that user and answers 201 with the full token object, the plaintext token included, which is not shown again. The admin may grant any permission in the registry, a consuming project's own included. The token then appears in `GET /users/:id/tokens`, and in the owner's `GET /user/tokens` when the owner asks with a credential that may list tokens. An admin revokes it as today.

A request authenticated with such a token is that user's request: `AuthInfo` carries the user's id, the credential type `pat`, the token's id and its permissions. It is never admin-level.

`akc admin tokens create <user_id|username|email> --name <name> --permissions <p1,p2,...> [--expires 0|30|60|90]` (new) does this and prints the full token object as JSON. The Go SDK gains `Client.CreateUserToken` (new) taking the user's id and a `CreateTokenRequest` and returning a `PATFull`; the Python SDK gains `create_user_token` (new). The OpenAPI specification describes the endpoint.

Failures:

- A caller that is not admin, a personal access token among them: 403 `forbidden`, and no token is created.
- A user that does not exist: 404, with the message the other `/users/:id` endpoints give.
- A user that is not a local user (its `provider` is not `local`): 409 `tokens can be created only for local users`, and no token is created. The user is checked before the body, so this is the answer whatever the body holds.
- A user that is blocked: 409 `user is blocked`, and no token is created.
- `name` empty or longer than 255 characters, `permissions` empty, a permission not of the form `resource:action`, a permission that is not registered, an `expires` other than 0, 30, 60 or 90: 400 with the message `POST /user/tokens` gives for the same mistake.
- In `akc`: `--name` or `--permissions` missing is exit code 2 naming the flag, and no request is sent; a refusal by the server is exit code 1 with the error envelope on stdout.

### Checking permissions in a consuming project's handlers

The root package exports the three checks apikit's own handlers use, with the same names and the same rules: `RequirePermission(c, resourceType, action)`, `RequireAdmin(c)` and `RequireOwnerOrAdmin(c, resourceOwnerID)` (new in the root package; they exist in `internal/auth`). Each returns nil when the request may proceed and an error when it may not.

- `RequirePermission` returns nil for the admin token and for an API key, and for a personal access token that carries exactly `resourceType:action`; otherwise an error.
- `RequireAdmin` returns nil for the admin token and for the API key of a user with role `admin`; otherwise an error. It never returns nil for a personal access token.
- `RequireOwnerOrAdmin` returns nil when the authenticated user's id equals `resourceOwnerID`, and otherwise decides as `RequireAdmin`; an empty `resourceOwnerID` matches nobody.

A handler that returns the error unchanged answers 403 with apikit's error envelope: message `insufficient permissions` from `RequirePermission` for a token without the permission, `forbidden` in every other case.

The example server (`examples/server`) registers a permission of its own and guards a route with `RequirePermission`, and `docs/authentication.md` shows it.

Failures: with no `AuthInfo` on the request (a route registered outside the authenticated group), each of the three returns an error and the answer is 403 `forbidden`; none ever lets such a request through. A permission that was never registered is checked like any other: a token cannot carry it, so only the admin token and API keys pass.

### Trusting a private certificate authority in the CLI

A CLI built on apikit's command tree takes one more setting, the path of a PEM file with one or more CA certificates: the flag `--ca-file`, then the environment variable `<PREFIX>_CA_FILE`, then `ca_file` in `config.toml`, resolved as the other settings are. It is optional. When it is set, every request the CLI sends, those of `login` and `version` and of a consuming project's commands that use `CLIClientFromCmd` among them, accepts a server certificate signed by a CA in that file as well as one signed by a CA the system trusts. When it is not set, nothing changes.

`akc login` writes `ca_file` to `config.toml` when it was given, beside the settings it writes today. `docs/cli.md`, `docs/custom-cli.md` and `docs/configuration.md` describe the setting.

Failures:

- The file does not exist or cannot be read: exit code 2, the error names the path, and no request is sent.
- The file holds no PEM certificate: exit code 2, the error says so and names the path, and no request is sent.
- The server's certificate is signed by no CA the CLI trusts: exit code 2, the error says the certificate is not trusted and names the endpoint; no credential is sent.
- An endpoint URL that begins with `http://`: the setting is ignored and the request is sent as today.

## Design Decisions

1. **What is a user an admin creates with no identity provider?** A local user: provider `local`, tokens only, no API key and no OAuth login. Why: The person's decision; it is meant for agents and service accounts.
2. **Which permissions may an admin grant in a token for a local user?** Any registered permission, with today's expiry choices; the token is shown once and is never admin-level. Why: The person's decision.
3. **Does apikit serve HTTPS?** No; a consuming project puts TLS in front. Only the CLI's CA setting is added. Why: The person's decision.
4. **How is a local user created?** By leaving `provider` and `provider_id` out of the existing `POST /users` and `akc admin users create`; no second endpoint or command. Why: It is the same resource, and existing callers that give both see no change.
5. **What does a local user's `provider_id` hold?** The user's own id. Why: Every client reads the field as a non-empty string today, and it keeps the pair unique.
6. **For which users may an admin create a token?** Local users only. A user with an OAuth identity is refused with 409. Why: The person's decision. A token an admin creates for a person would let the admin token act as that person. That includes what a consuming project keeps from the admin token because it has no user behind it, such as owning resources or reading a user's own settings. A local user has no other way to get a credential; a person does.
7. **Can a local user be promoted to admin?** No: refused with 409. Why: It has no credential that could use admin rights, so the role would only mislead.
8. **Is `local` a reserved provider name?** Yes: refused in a request and in the configuration. Why: A login as provider `local` must not be able to claim a local user.
9. **Under which names are the permission checks exported?** The names they have in `internal/auth`, from the root package. Why: The documentation already describes them by these names, and the root package is where a consuming project finds `GetAuthInfo`.
10. **Does the CA file replace the system's authorities or add to them?** It adds. Why: A CLI that talks to a private server still follows redirects and logs in through public sites.
11. **Is the CA setting written by `login`?** Yes, when given. Why: `login` is where the other settings are stored, and a login that succeeded with a CA would be followed by commands that fail without it.
12. **Do the SDK clients get a CA setting?** No. Why: The Go client already takes an `http.Client`; adding a second way would be the only thing this PRD does to the SDKs beyond the new endpoint.

## Dependencies

- `.specs/archive/07_user_management`: user creation and its refusals, which this changes. Archived.
- `.specs/archive/09_pat_lifecycle` and `.specs/archive/17_pat_permission_updates`: the token body, its validation and the permission registry, which the new endpoint reuses. Archived.
- `.specs/archive/05_auth_middleware`: the three authorization checks, which this exports. Archived.
- `.specs/archive/13_cli_core` and `.specs/archive/14_cli_admin_commands`: the CLI's settings and the `admin` commands, which this extends. Archived.
- `.specs/archive/16_flexible_resource_selectors`: how a user is named in `/users/:id` and in `akc admin` commands. Archived.
- `.specs/archive/11_python_sdk` and `.specs/archive/12_go_sdk`: the SDK clients, which gain one call each. Archived.
- `.specs/archive/06_oauth_provider_registry`: provider names, one of which becomes reserved. Archived.
- `api/openapi.yaml`: canonical for the REST surface; `make check-spec` validates it.
- github.com/rhadp-examples/fleetctl, `.specs/prd/01-fleet-service.md`: the consuming project that needs these changes.

## Glossary

- **local user**: New. A user with no OAuth identity, created by an admin; its `provider` is `local`. It has no API key and acts only through personal access tokens.
- **service account**: A caller that is not a person, such as an AI agent or automation; in apikit, a local user with a token.
- **consuming project**: A program that imports apikit as a library and adds its own routes, permissions and CLI commands.
- **admin-level**: The rights of the admin token and of the API key of a user with role `admin`. No personal access token has them.
- **permission registry**: The set of `resource:action` pairs a token may carry: apikit's own and those a consuming project passes to `Server.MountHandlers`.
- **CA file**: A PEM file of certificate authority certificates the CLI trusts in addition to the system's.
