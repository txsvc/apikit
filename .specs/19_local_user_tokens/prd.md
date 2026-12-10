---
spec_id: "19"
spec_name: "local_user_tokens"
title: "Issue personal access tokens for local users"
status: "active"
created_at: "2026-12-10T20:56:38Z"
intent_hash: "ff39f025f25110334bddff25de43308aa70074a456f577c4007961a336cc985a"
contract_hash:
  requirements.json: "fb2e483efffd5282ed34a08f76906ac2a4311aa4b2ef64e94d348df8e8ce539c"
  tasks.json: "61b8f55953db36a17d518aea55daab63e34bea70b12ad84a82ab34f9c20c54fb"
schema_version: 3
source: "docs/prd/02-support-service-accounts-in-consuming-projects.md"
---
# Issue personal access tokens for local users

## Intent

Give a non-human caller, such as an AI agent or automation, a credential of its own in a project built on apikit: an admin issues a permission-scoped personal access token for a local user, the token is shown once, and a request that carries it is that user's request and is never admin-level.

## Goals

- An admin holding only the admin token creates a personal access token for a local user, and a request with that token is authenticated as that user.
- `akc admin tokens create <user> --name <n> --permissions <list>` prints a token for a local user once. The same command for a user who has an OAuth identity is refused, and no token is created.
- The OpenAPI specification, the Go SDK, the Python SDK and `akc` cover the new endpoint.

## Non-goals

- Creating local users. That is package `18_local_users`, which this one builds on.
- The permission checks exported from the root package. A later package, `20_exported_permission_checks`.
- The CLI's CA file setting. A later package, `21_cli_ca_file`.
- An admin creating a token for a user who has an OAuth identity. Such a user creates their own tokens, as today.
- Other expiry choices for tokens. The choices stay 0, 30, 60 and 90 days.
- API keys for local users, and passwords.
- Local users with admin rights. A personal access token is never admin-level, and a local user has no other credential.
- Roles or permissions for API keys.

## Background

- A personal access token is created only by its own user, through `POST /user/tokens` (`createPAT` in `internal/handlers/pat.go`): `name` (1 to 255 characters), `permissions` (each `resource:action` and in the permission registry) and `expires` (0, 30, 60 or 90 days, 90 when omitted). The answer is 201 with `token_id`, `name`, `token` (the plaintext `<prefix>_pat_<token_id>_<secret>`), `permissions`, `expires_at` and `created_at`; only a hash of the secret is stored.
- An admin can list and revoke another user's tokens (`GET /users/:id/tokens`, `DELETE /users/:id/tokens/:token_id` in `internal/handlers/users.go`, `akc admin tokens list|revoke`, `Client.ListUserTokens`, `Client.RevokeUserToken`) but cannot create one.
- A user is named in `/users/:id` by id, username or email (`resolveUserID` in `internal/handlers/resolve.go`); a selector that matches nobody is answered with 404 `user not found`.
- A consuming project registers its own permissions by passing `apikit.Permission` values to `Server.MountHandlers`, and tokens can then carry them.
- The authentication middleware (`internal/auth`) refuses a token of a blocked user with 403 `user is blocked` and a revoked token with 401 `credential revoked`. `RequireAdmin` never passes a personal access token.
- A local user (package 18) has provider `local`, no API key and no OAuth login, so it has no way to call `POST /user/tokens` for itself.
- This PRD comes from fleetctl (github.com/rhadp-examples/fleetctl), whose agents need tokens when no GitHub application is configured.

## Requirements

### Flow: Creating a personal access token for a local user

An admin issues the credential a local user acts with. It works only for local users: a user who has an OAuth identity creates their own tokens, as today.

An admin sends `POST /users/:id/tokens` (new) with the body `POST /user/tokens` takes: `name`, `permissions` and optionally `expires`. The user is named as the other `/users/:id` endpoints name one, and must be a local user. The server creates a token owned by that user and answers 201 with the full token object, the plaintext token included, which is not shown again. The admin may grant any permission in the registry, a consuming project's own included. The token then appears in `GET /users/:id/tokens`, and in the owner's `GET /user/tokens` when the owner asks with a credential that may list tokens. An admin revokes it as today.

A request authenticated with such a token is that user's request: `AuthInfo` carries the user's id, the credential type `pat`, the token's id and its permissions. It is never admin-level. A blocked local user's tokens are refused as a blocked user's are today.

`akc admin tokens create <user_id|username|email> --name <name> --permissions <p1,p2,...> [--expires 0|30|60|90]` (new) does this and prints the full token object as JSON. The Go SDK gains `Client.CreateUserToken` (new) taking the user's id and a `CreateTokenRequest` and returning a `PATFull`; the Python SDK gains `create_user_token` (new). The OpenAPI specification describes the endpoint.

Failures:

- A caller that is not admin, a personal access token among them: 403 `forbidden`, and no token is created.
- A user that does not exist: 404, with the message the other `/users/:id` endpoints give.
- A user that is not a local user (its `provider` is not `local`): 409 `tokens can be created only for local users`, and no token is created. The user is checked before the body, so this is the answer whatever the body holds.
- A user that is blocked: 409 `user is blocked`, and no token is created.
- `name` empty or longer than 255 characters, `permissions` empty, a permission not of the form `resource:action`, a permission that is not registered, an `expires` other than 0, 30, 60 or 90: 400 with the message `POST /user/tokens` gives for the same mistake.
- In `akc`: `--name` or `--permissions` missing is exit code 2 naming the flag, and no request is sent; a refusal by the server is exit code 1 with the error envelope on stdout.

## Design Decisions

1. **Which permissions may an admin grant in a token for a local user?** Any registered permission, with today's expiry choices; the token is shown once and is never admin-level. Why: The person's decision.
2. **For which users may an admin create a token?** Local users only. A user with an OAuth identity is refused with 409. Why: The person's decision. A token an admin creates for a person would let the admin token act as that person. A local user has no other way to get a credential; a person does.
3. **In which order are the refusals decided?** The caller (403), then the user (404), then that it is a local user (409), then that it is not blocked (409), then the body (400). Why: The PRD puts the user before the body; a user who is not local is refused whatever its status, so that refusal comes before the blocked one. Decided in the spec run.
4. **Does the privilege check of `POST /user/tokens` apply?** No. That check keeps a token from granting what it does not carry; the new endpoint is open only to admin-level callers, which carry every permission. Decided in the spec run, from `createPAT`.
5. **How does `akc admin tokens create` treat `--permissions` and `--expires`?** As `akc tokens create` does: the list is split on commas and trimmed, a list with no entry and an `--expires` other than 0, 30, 60 or 90 are refused with exit code 2 before any request, and `--expires` is 90 when not given. Why: The two commands take the same flags and share the helpers `parsePermissions` and `validateExpires`. Decided in the spec run, from `internal/cli/tokens.go`.
6. **What does `akc` print for a missing flag?** The admin commands' error envelope: `missing required flag: --name` or `missing required flag: --permissions`, and `missing required argument: user_id` for a missing user. Why: It is what every `akc admin` command prints. Decided in the spec run, from `internal/cli/admin.go`.
7. **Where does the new endpoint live?** With the personal access token handlers, which hold the permission registry, so that both creation endpoints validate a body with the same code and the same messages. Decided in the spec run.

## Dependencies

- `.specs/18_local_users`: the local user this package issues tokens for.
- `.specs/archive/09_pat_lifecycle` and `.specs/archive/17_pat_permission_updates`: the token body, its validation and the permission registry, which the new endpoint reuses. Archived, in an earlier format version.
- `.specs/archive/14_cli_admin_commands` and `.specs/archive/16_flexible_resource_selectors`: the `admin tokens` commands and how a user is named. Archived.
- `.specs/archive/11_python_sdk` and `.specs/archive/12_go_sdk`: the SDK clients, which gain one call each. Archived.
- `api/openapi.yaml`: canonical for the REST surface; `make check-spec` validates it.

## Glossary

- **local user**: A user with no OAuth identity, created by an admin; its `provider` is `local`. It has no API key and acts only through personal access tokens.
- **service account**: A caller that is not a person, such as an AI agent or automation; in apikit, a local user with a token.
- **admin-level**: The rights of the admin token and of the API key of a user with role `admin`. No personal access token has them.
- **permission registry**: The set of `resource:action` pairs a token may carry: apikit's own and those a consuming project passes to `Server.MountHandlers`.
- **full token object**: The answer to a token's creation: `token_id`, `name`, `token` (the plaintext), `permissions`, `expires_at` and `created_at`.
