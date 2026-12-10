---
spec_id: "20"
spec_name: "exported_permission_checks"
title: "Export the permission checks to consuming projects"
status: "active"
created_at: "2026-12-10T20:58:54Z"
intent_hash: "1ee875ba0aea40034b4e8a3668781000b7db791ad464a563b9bf9461a66f4a5b"
contract_hash:
  requirements.json: "9d08f962d9cffd186076f4df154b2b3f3a7038ab5ac8ebba32a447e4f8b992a1"
  tasks.json: "8d12651c1f84ed3f04c6e130c3e9173e849bc3f890c6bcfdbc02ae85a9c5a547"
schema_version: 3
source: "docs/prd/02-support-service-accounts-in-consuming-projects.md"
---
# Export the permission checks to consuming projects

## Intent

Let the handlers of a project built on apikit decide who may call them with the same rules apikit's own handlers use: the project calls one exported function of the root package to require a permission, admin-level access or ownership, and gets the answer apikit's handlers give, so that a personal access token is held to its permissions on the project's routes too.

## Goals

- A handler of a consuming project refuses a personal access token that lacks a permission, and lets an API key and the admin token through, by calling one exported function of the root package, with the result apikit's own handlers give.
- A handler that returns the check's error unchanged answers 403 with apikit's error envelope.
- The example server guards a route of its own with a permission of its own, and the documentation shows it.

## Non-goals

- Local users and tokens for them. Packages `18_local_users` and `19_local_user_tokens`.
- The CLI's CA file setting. A later package, `21_cli_ca_file`.
- Roles or permissions for API keys. An API key keeps the full rights of its user.
- New rules. The three checks keep the rules they have in `internal/auth`; this package only makes them reachable.
- A middleware form of the checks. A handler calls the function.

## Background

- A consuming project registers its own permissions by passing `apikit.Permission` values to `Server.MountHandlers`, and tokens can then carry them. The functions that check them, `RequireAdmin`, `RequireOwnerOrAdmin` and `RequirePermission`, are in `internal/auth` (`auth.go`), which a consuming project cannot import. The root package exports `GetAuthInfo`, `SetAuthInfo`, `GetUserID` and the `AuthInfo` type (`CredentialType`, `UserID`, `Role`, `KeyID`, `TokenID`, `Permissions`) in `apikit.go`, so a project can only rebuild the rules by hand.
- Each check returns an `*echo.HTTPError` with status 403. The server's error handler (`HTTPErrorHandler` in `errors.go`) writes any `*echo.HTTPError` a handler returns as apikit's error envelope, `{"error": {"code": 403, "message": "..."}}`.
- `docs/authentication.md` already describes the three checks by these names, and shows permission registration through `internal/auth`, which a consuming project cannot use.
- The example server (`examples/server/main.go`) registers `widgets:read` and `widgets:create` and serves `GET /hello` with no check; the example CLI (`examples/cli/main.go`) already calls `/widgets`. Both examples are modules of their own, with no tests.
- This PRD comes from fleetctl (github.com/rhadp-examples/fleetctl), whose handlers need to check its own permissions.

## Requirements

### Checking permissions in a consuming project's handlers

The root package exports the three checks apikit's own handlers use, with the same names and the same rules: `RequirePermission(c, resourceType, action)`, `RequireAdmin(c)` and `RequireOwnerOrAdmin(c, resourceOwnerID)` (new in the root package; they exist in `internal/auth`). Each returns nil when the request may proceed and an error when it may not.

- `RequirePermission` returns nil for the admin token and for an API key, and for a personal access token that carries exactly `resourceType:action`; otherwise an error.
- `RequireAdmin` returns nil for the admin token and for the API key of a user with role `admin`; otherwise an error. It never returns nil for a personal access token.
- `RequireOwnerOrAdmin` returns nil when the authenticated user's id equals `resourceOwnerID`, and otherwise decides as `RequireAdmin`; an empty `resourceOwnerID` matches nobody.

A handler that returns the error unchanged answers 403 with apikit's error envelope: message `insufficient permissions` from `RequirePermission` for a token without the permission, `forbidden` in every other case.

The example server (`examples/server`) registers a permission of its own and guards a route with `RequirePermission`, and `docs/authentication.md` shows it.

Failures: with no `AuthInfo` on the request (a route registered outside the authenticated group), each of the three returns an error and the answer is 403 `forbidden`; none ever lets such a request through. A permission that was never registered is checked like any other: a token cannot carry it, so only the admin token and API keys pass.

## Design Decisions

1. **Under which names are the permission checks exported?** The names they have in `internal/auth`, from the root package. Why: The documentation already describes them by these names, and the root package is where a consuming project finds `GetAuthInfo`.
2. **Do the exported functions hold rules of their own?** No: each calls the function of `internal/auth`, as `ValidateCredential` and `GetAuthInfo` in `apikit.go` call theirs. Why: One set of rules, so apikit's handlers and a project's handlers cannot drift apart. Decided in the spec run.
3. **What type is the error?** The `*echo.HTTPError` the internal check returns, with code 403 and the message as its `Message`. Why: It is what the server's error handler turns into the envelope when a handler returns it unchanged. Decided in the spec run, from `errors.go`.
4. **Which route does the example server guard?** `GET /widgets`, with `widgets:read`, a permission it already registers. Why: The example CLI already calls `/widgets`, so the two examples then work together. Decided in the spec run.
5. **How is the example server's guard verified?** By building the example and by the end-to-end check of this package, which wires the same route on a real server in the root package's tests. Why: The examples are modules of their own with no tests, and `go test ./...` does not reach them. Decided in the spec run.
6. **Is this a `full` package?** Yes. It has two requirements, but the answer a caller sees crosses the authentication middleware, the project's handler, the check and the error handler. Decided in the spec run.

## Dependencies

- `.specs/archive/05_auth_middleware`: the three authorization checks, which this exports. Archived, in an earlier format version.
- `.specs/archive/09_pat_lifecycle`: the permission registry and the tokens that carry a project's permissions. Archived.

## Glossary

- **consuming project**: A program that imports apikit as a library and adds its own routes, permissions and CLI commands.
- **admin-level**: The rights of the admin token and of the API key of a user with role `admin`. No personal access token has them.
- **permission registry**: The set of `resource:action` pairs a token may carry: apikit's own and those a consuming project passes to `Server.MountHandlers`.
- **error envelope**: The JSON body of every error answer: `{"error": {"code": <status>, "message": "<text>"}}`.
