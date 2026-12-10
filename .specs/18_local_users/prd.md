---
spec_id: "18"
spec_name: "local_users"
title: "Create local users without an OAuth identity"
status: "active"
created_at: "2026-12-10T20:54:19Z"
intent_hash: "f9b4244ecd99cb793d04c588146fee0f16d12178da9fc268f13efdc106ef32a3"
contract_hash:
  requirements.json: "b3fbaf26a9054e7a4ab08fac63ace2ca6e9e777d0d7bc475deb4896d28b59148"
  tasks.json: "813c31a6ea4e3786da91d23fde699f24587531a0af40a90f0befe6a2dc35e8fd"
schema_version: 3
source: "docs/prd/02-support-service-accounts-in-consuming-projects.md"
---
# Create local users without an OAuth identity

## Intent

Let an admin of a project built on apikit create a user that has no OAuth identity, so that the project can run without an identity provider and a non-human caller, such as an AI agent or automation, can have a user of its own. Such a local user is told apart by its provider `local`, can never log in through OAuth, and can never hold admin rights.

## Goals

- With no OAuth provider configured, an admin holding only the admin token creates a user by leaving `provider` and `provider_id` out of `POST /users`.
- `akc admin users create --username <name> --email <email>` creates a local user and prints it.
- The Go SDK's `Client.CreateUser`, the Python SDK's `create_user` and the OpenAPI specification cover the new form of the request.
- A local user cannot be promoted to admin, and no OAuth login can claim it or get an API key for it.
- A database created by the current version keeps every user, key and token when the new version starts on it.

## Non-goals

- Personal access tokens for local users: `POST /users/:id/tokens`, `akc admin tokens create`, `Client.CreateUserToken` and `create_user_token`. A later package, `19_local_user_tokens`, built on this one.
- The permission checks exported from the root package. A later package, `20_exported_permission_checks`.
- The CLI's CA file setting. A later package, `21_cli_ca_file`.
- Serving HTTPS from apikit's server.
- API keys for local users, and passwords. A local user acts only through personal access tokens an admin creates.
- Attaching an OAuth identity to a local user later, or turning an OAuth user into a local one.
- Local users with admin rights.
- Roles or permissions for API keys.

## Background

- A user is created by an OAuth login or by an admin through `POST /users` (`createUser` in `internal/handlers/users.go`), which refuses a request without `provider` and `provider_id` with 400 `missing required field: <field>`. `akc admin users create` (`internal/cli/admin_users.go`) requires `--username`, `--email`, `--provider` and `--provider-id`. The `users` table (`internal/db/schema.go`) declares `provider` and `provider_id` as `NOT NULL` and unique together. A username and an email are each unique; a duplicate is refused with 409.
- An API key is issued only at OAuth login (`POST /auth/callback`, `internal/oauth/handler.go`), which finds its user by `(provider, provider_id)`. A login whose provider is not in the registry is refused with 400 `unknown provider: <name>`. A login that would create a user with an email another user holds is refused with 409 `user already exists`, and nothing is written.
- The OAuth registry is built from `[[oauth.providers]]` in the server configuration (`internal/oauth/registry.go`), validated when the configuration is loaded (`validateOAuthProviders` in `internal/config/load.go`).
- `POST /users/:id/promote` (`promoteUser` in `internal/handlers/users.go`) sets the role `admin` on any user.
- This PRD comes from fleetctl (github.com/rhadp-examples/fleetctl), a fleet service built on apikit whose operators are people and AI agents alike. Its agents need users of their own when no GitHub application is configured.

## Requirements

### Flow: Creating a local user

A user with no OAuth identity, made by an admin, for a caller that is not a person.

An admin sends `POST /users` with `username` and `email` and without `provider` and `provider_id`. The server creates the user with role `user` and status `active` and answers 201 with the user, whose `provider` is `local` and whose `provider_id` is the user's own id. `full_name` is taken as today. Every endpoint that returns users returns local users with the others, told apart by `provider`.

`akc admin users create --username <name> --email <email>` without `--provider` and `--provider-id` does this and prints the user as JSON. The Go SDK's `Client.CreateUser` with an empty `Provider` and `ProviderID`, and the Python SDK's `create_user` without them, do the same. With both given, all four behave as today.

A local user has no API key and cannot get one: no OAuth login matches it, since `local` is not a provider anyone can log in with. An admin shows, updates, blocks, unblocks and deletes it as any user.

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

## Design Decisions

1. **What is a user an admin creates with no identity provider?** A local user: provider `local`, tokens only, no API key and no OAuth login. Why: The person's decision; it is meant for agents and service accounts.
2. **How is a local user created?** By leaving `provider` and `provider_id` out of the existing `POST /users` and `akc admin users create`; no second endpoint or command. Why: It is the same resource, and existing callers that give both see no change.
3. **What does a local user's `provider_id` hold?** The user's own id. Why: Every client reads the field as a non-empty string today, and it keeps the pair unique.
4. **Can a local user be promoted to admin?** No: refused with 409. Why: It has no credential that could use admin rights, so the role would only mislead.
5. **Is `local` a reserved provider name?** Yes: refused in a request and in the configuration. Why: A login as provider `local` must not be able to claim a local user.
6. **Is an empty `provider` or `provider_id` in the request the same as a missing one?** Yes. Why: The server treats them alike today, and the Go SDK's `CreateUserRequest` sends both fields as empty strings when they are not set. Decided in the spec run, from the code.
7. **Which refusal wins when `provider` is `local` and `provider_id` is missing?** 400 `provider "local" is reserved`: the reserved name is checked before the missing field. Why: A caller who is told to add `provider_id` would only meet the second refusal next. Decided in the spec run.
8. **Is the reserved name matched exactly?** Yes: `local`, case-sensitive. Why: Provider names are compared exactly everywhere else, and a login can only name a provider in the registry. Decided in the spec run.
9. **Does the database schema change?** No. A local user's row holds `local` and its own id in the two `NOT NULL` columns, so a database of the current version needs no migration. Decided in the spec run, from `internal/db/schema.go`.
10. **How is an OAuth login refused whose email a local user holds?** As today: 409 `user already exists`, with nothing written. Why: The unique index on `users.email` already refuses it; the PRD asks only that no key is issued and the local user is unchanged. Decided in the spec run, from `internal/oauth/handler.go`.
11. **Where is a provider named `local` refused in the configuration?** When the configuration is loaded, with an error that says `"local" is reserved`. Why: It is where the other provider entries are validated, and it stops the server before anything is mounted. Decided in the spec run.
12. **Does `akc` send `provider` and `provider_id` when the flags are not given?** No: the request body holds only `username` and `email`. Why: The request then reads as the documented form for a local user. Decided in the spec run.

## Dependencies

- `.specs/archive/07_user_management`: user creation and its refusals, which this changes. Archived, in an earlier format version.
- `.specs/archive/14_cli_admin_commands`: the `admin users` commands, which this extends. Archived.
- `.specs/archive/11_python_sdk` and `.specs/archive/12_go_sdk`: the SDK clients. Archived.
- `.specs/archive/06_oauth_provider_registry`: provider names, one of which becomes reserved. Archived.
- `api/openapi.yaml`: canonical for the REST surface; `make check-spec` validates it.

## Glossary

- **local user**: New. A user with no OAuth identity, created by an admin; its `provider` is `local` and its `provider_id` is its own id. It has no API key.
- **service account**: A caller that is not a person, such as an AI agent or automation; in apikit, a local user with a token.
- **consuming project**: A program that imports apikit as a library and adds its own routes, permissions and CLI commands.
- **admin-level**: The rights of the admin token and of the API key of a user with role `admin`.
