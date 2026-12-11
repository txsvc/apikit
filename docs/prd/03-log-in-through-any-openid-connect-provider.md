# Log in through any OpenID Connect provider

## Intent

Let a project built on apikit use the identity provider its organisation already runs, such as Keycloak, instead of only GitHub or Google: an operator names an OpenID Connect provider in the configuration, by its issuer or by its endpoints, and people then log in through it exactly as they do through GitHub today, with no code in the consuming project.

## Goals

- With one `[[oauth.providers]]` entry of type `oidc` that names a Keycloak realm's issuer, a client id and a client secret, `akc login --provider <name>` logs a person in through that realm and stores their API key.
- A user who logs in this way carries the entry's name as `provider`, the provider's subject identifier as `provider_id`, and the provider's username.
- A configuration with `github`, `google` and several `oidc` entries side by side loads, and each is offered by `GET /auth/providers`.
- A server whose OpenID Connect provider is down still starts and serves every request that does not log in through that provider.
- A configuration that loads today loads unchanged and behaves as before.
- The documentation describes all three kinds of provider and what to set up at Keycloak.

## Non-goals

- Changing how the `github` and `google` providers work, or reaching a GitHub Enterprise server.
- Limiting login to some of the provider's users, by group, role or claim. The provider decides who may use the client; whoever it lets through becomes a user, as today.
- Verifying an ID token. The user's identity is read from the provider's userinfo endpoint with the access token, as the `google` provider does; no signature is checked and no signing keys are fetched.
- PKCE and the `nonce` parameter. The flow stays the authorization code flow with a client secret that apikit has today.
- Logout at the provider, refresh tokens, and keeping a session with the provider. A login ends with apikit's own API key.
- Linking one person's identities at two providers into one user.
- A setting for a private certificate authority of the provider. The server trusts the system's authorities; on Linux the Go runtime reads more from `SSL_CERT_FILE` and `SSL_CERT_DIR`.
- A way for a consuming project to register a provider it implements itself. The `Provider` type stays exported; providers still come from the configuration only.
- New REST endpoints, and changes to the Go and Python SDKs. The OpenAPI specification changes only where it describes providers in words.

## Background

- Providers are the entries of `[[oauth.providers]]` in `config.toml`, each with `name`, `client_id`, `client_secret` and optionally `authorize_url`, `token_url` and `userinfo_url` (`ProviderConfig` in `internal/oauth/registry.go`). The name picks the implementation: `BuildRegistryFromConfig` knows `github` and `google` and answers any other name with `unknown provider: <name>`, so the server does not start. The name `local` is reserved.
- A provider is four operations (`Provider` in `internal/oauth/provider.go`): its name, the authorization URL for a state and a redirect address, the exchange of a code for an access token, and the user's identity (`UserInfo`: username, email, provider id) for an access token.
- The `google` provider (`internal/oauth/google.go`) is already OpenID Connect in what it sends and reads: it asks for the scope `openid email profile`, sends the client id and secret in the form body of the token request, and reads `sub`, `name`, `given_name`, `email` and `email_verified` from the userinfo endpoint. It refuses a login whose email is missing or not verified, and uses the display name as the username.
- `GET /auth/providers` lists each configured provider with its `name` and `authorize_url`. `POST /auth/callback` takes `provider`, `code` and `redirect_uri`: an unknown provider is refused with 400, a failed exchange with 401, a failed userinfo call with 502. A user is found by `(provider, provider_id)`; an empty username becomes `<provider>-<provider_id>`.
- `akc login` (`internal/cli/login.go`) asks `GET /auth/providers`, looks for the provider named by `--provider`, whose default is `github`, and fails with `provider '<name>' not found` when it is not listed. It then opens the browser and waits for the code on `http://127.0.0.1:<port>/callback`, a port it picks itself; the server accepts that redirect address for any port.
- `docs/configuration.md` says `github` is the only supported provider; the code also has `google`.

## Requirements

### Configuring an OpenID Connect provider

An operator adds a provider by writing an entry, with no code.

An entry of `[[oauth.providers]]` gains three optional keys: `type`, `issuer` and `require_verified_email`. The keys it has today keep their meaning. `type` is `oidc` or left out. Left out, the entry is what it is today: its name must be `github` or `google` and picks that implementation.

With `type = "oidc"`:

- `name` is the operator's choice: 1 to 32 characters of `a-z`, `0-9`, `-` and `_`, starting with a letter. It is what `--provider` takes, what `GET /auth/providers` lists and what is stored as the user's `provider`. `github`, `google` and `local` cannot be used.
- `client_id` and `client_secret` are required, as for every provider.
- The provider's endpoints come from `issuer`, from the three keys `authorize_url`, `token_url` and `userinfo_url`, or from both. With `issuer`, apikit reads the provider's discovery document at `<issuer>/.well-known/openid-configuration` and takes `authorization_endpoint`, `token_endpoint` and `userinfo_endpoint` from it. A URL written in the entry wins over the discovered one. With all three URLs written and no `issuer`, no discovery document is read.
- `issuer` and each URL must be `https`, or `http` on `localhost` or `127.0.0.1`.
- `require_verified_email` is `true` when left out.

Several `oidc` entries may be configured, each with its own name.

Failures, each of which keeps the configuration from loading, so the server does not start, with a message naming the entry and the key: a `type` other than `oidc`; a name without `type` that is not `github` or `google` (`unknown provider: <name>`, as today); with `type = "oidc"`, a name that breaks the rule above or is `github`, `google` or `local`; neither `issuer` nor all three URLs; an `issuer` or URL that is not a URL or has a scheme that is not allowed; `issuer` or `require_verified_email` on an entry without `type = "oidc"`. Two entries with the same name are refused as today.

### Flow: Reading the provider's discovery document

The server does not depend on the provider to start.

For each `oidc` entry with an `issuer` that still needs an endpoint from it, the server reads the discovery document when it starts, with a timeout of 10 s. The document is accepted when it is JSON, its `issuer` equals the configured `issuer` (a trailing `/` aside), and it holds every endpoint the entry did not write out, each under the same scheme rule as a written URL.

When the document was accepted, the provider is ready. When it was not, the server starts all the same and logs the reason; the provider is not ready. A provider that is not ready is left out of `GET /auth/providers`, and the server reads the document again at the next request that names or lists it, at most once every 30 s. The first accepted document makes the provider ready, and it is not read again until the server restarts.

Failures: `POST /auth/callback` naming a provider that is not ready answers 503 `provider unavailable: <name>` and creates no user. A document that is not JSON, names another issuer, or lacks a needed endpoint is treated as not read, and the log says which of these it was. A provider that changes its endpoints while the server runs is followed only after a restart.

### Flow: Logging in through an OpenID Connect provider

A person logs in as through GitHub; only what is read from the provider differs.

A ready provider is listed by `GET /auth/providers` with its `name` and its `authorize_url`. The authorization URL apikit builds carries `client_id`, `response_type=code`, `scope=openid email profile`, `state` and `redirect_uri`. `POST /auth/callback` with the provider's name exchanges the code at the token endpoint, sending the client id and secret in the form body, and reads the userinfo endpoint with the access token.

From the userinfo answer: `sub` is the user's `provider_id`; `email` is the email; the username is `preferred_username`, or `name` when that is empty, or apikit's existing `<provider>-<provider_id>` when both are. Everything after that is today's callback: the user is found by `(provider, provider_id)` or created, a blocked user is refused, a username taken by another user gets today's numeric suffix, and the answer carries the user and a new API key.

Failures, each creating and changing no user: a failed code exchange, 401 as today; a userinfo call that fails or answers without `sub`, 502 as today; no `email`, refused as for the `google` provider today; `email_verified` absent or not `true` while `require_verified_email` is `true`, refused as the `google` provider refuses an unverified email today, with a message that says the email is not verified. With `require_verified_email = false`, the email is accepted whatever `email_verified` says. A provider whose email is the email of a local user is refused as today.

### Choosing the provider in the CLI

A server with one provider needs no `--provider`.

`akc login` without `--provider` uses the server's only provider when `GET /auth/providers` lists exactly one, whatever its name. When several are listed it uses `github` if that is one of them, as today. `--provider <name>` always means that provider. A CLI built on apikit's command tree behaves the same.

Failures: without `--provider`, several providers and none named `github`: the command exits 2 with `--provider is required: <names>`, the names sorted and separated by `, `, and opens no browser. No provider listed: it fails as today. `--provider` naming one that is not listed: `provider '<name>' not found`, as today.

### Documentation

`docs/configuration.md` describes the three kinds of provider and every key, and no longer says `github` is the only one. `docs/authentication.md` gains the `oidc` provider in its table of providers, with the claims it reads, and a section on setting up a Keycloak client: a confidential client with the standard flow, a redirect address on the loopback interface with any port, and the scopes `email` and `profile`. An example entry for Keycloak is in both.

## Design Decisions

1. **How is an OpenID Connect provider told apart from the built-in ones?** By a new key `type = "oidc"`; without it the name picks `github` or `google`, as today. Why: The name of such a provider must be free, since it is the operator's (`keycloak`, a company's name) and several may coexist; every existing configuration keeps loading.
2. **Issuer or endpoints?** Either: `issuer` with discovery, the three URLs written out, or both, a written URL winning. Why: The person's decision.
3. **Which username does a user get?** `preferred_username`, then `name`, then the existing fallback; not configurable. Why: The person's decision; it is the standard claim and Keycloak's username.
4. **Must the email be verified?** Yes, unless the entry says `require_verified_email = false`. Why: The person's decision; safe by default, usable with an internal provider that does not verify emails.
5. **Can login be limited to some of the provider's users?** No; the provider decides who may use the client. Why: The person's decision.
6. **Does the server need the provider to start?** No: it starts, leaves the provider out until its discovery document was read, and answers 503 for it meanwhile. Why: A service that cannot start because its identity provider is down also locks out every caller with an API key or a token, who needs no provider.
7. **Where does the identity come from?** The userinfo endpoint, read with the access token; no ID token is verified. Why: It is what the `google` provider does, needs no key handling, and the token comes straight from the provider over TLS.
8. **How does apikit authenticate to the token endpoint?** Client id and secret in the form body, as the existing providers do. Why: One way for all three kinds; Keycloak accepts it.
9. **Which names may an `oidc` provider have?** Lower-case letters, digits, `-` and `_`, at most 32 characters, and not `github`, `google` or `local`. Why: The name is typed on a command line and stored on every user; a provider called `github` that is not GitHub would mislead.
10. **May `akc login` pick the provider itself?** Yes, when the server has exactly one; otherwise `github` when listed, else it asks for `--provider`. Why: A project with one Keycloak should not have to teach every user a flag; the default for today's servers does not change.
11. **Is a private CA for the provider configurable?** No. Why: Keeps this change to the provider itself; the system's trust store, and on Linux `SSL_CERT_FILE`, cover it.
12. **Is there a way to register a provider from code?** No. Why: The generic provider covers the case that prompted this; a second way in is a separate decision.
13. **How often is a missing discovery document read again?** At a request that needs it, at most once every 30 s, and never again once accepted. Why: No background work, no load on a provider that is down, and a provider that comes back is usable within 30 s.

## Dependencies

- An OpenID Connect provider with a discovery document or known endpoints, a confidential client, and a redirect address on the loopback interface that allows any port.
- No new Go module: the standard library's HTTP client and JSON decoding do what the existing providers already do with them.

## Verified External API

### apikit's provider code at v0.5.0

Read at tag v0.5.0 (commit ce6dd6f) in `internal/oauth/provider.go`, `internal/oauth/registry.go`, `internal/oauth/google.go`, `internal/oauth/providers.go`, `internal/oauth/redirect.go`, `internal/cli/login.go`, `docs/configuration.md` and `docs/authentication.md`. `Provider` has `Name() string`, `AuthorizeURL(state, redirectURI string) string`, `Exchange(ctx context.Context, code, redirectURI string) (string, error)` and `UserInfo(ctx context.Context, accessToken string) (*UserInfo, error)`, with `UserInfo{Username, Email, ProviderID string}`. `ProviderConfig` has `Name`, `ClientID`, `ClientSecret`, `AuthorizeURL`, `TokenURL` and `UserinfoURL`. `BuildRegistryFromConfig(providers []ProviderConfig, client *http.Client) (*Registry, error)` knows the names `github` and `google`. The `login` command's `--provider` flag has the default `github`. The server accepts a redirect address `http://localhost` or `http://127.0.0.1` with any port.

Status: **verified**

### Keycloak's discovery document

Read from a realm of a Red Hat build of Keycloak running on an OpenShift cluster (2026-12-11), at `<issuer>/.well-known/openid-configuration`, the issuer being `https://<host>/realms/<realm>`. It is JSON with `issuer` equal to that URL, `authorization_endpoint`, `token_endpoint` and `userinfo_endpoint` (under `<issuer>/protocol/openid-connect/`), `token_endpoint_auth_methods_supported` including `client_secret_post`, `scopes_supported` including `openid`, `email` and `profile`, and `claims_supported` including `sub`, `name`, `preferred_username` and `email`. The Keycloak version was not read. Not tried: a login through it.

Status: **verified**

### Keycloak: `email_verified` and loopback redirect addresses

Assumed: the userinfo endpoint answers `email_verified` with the scope `email` (the claim is not in the document's `claims_supported`), and a Keycloak client can allow a redirect address on `127.0.0.1` with any port. Neither was read or tried.

Status: **unverified**

## Glossary

- **OpenID Connect provider**: An identity provider that speaks OpenID Connect: an authorization endpoint, a token endpoint and a userinfo endpoint, usually announced in a discovery document.
- **issuer**: The URL that identifies an OpenID Connect provider; for Keycloak, the URL of a realm.
- **discovery document**: The JSON document at `<issuer>/.well-known/openid-configuration` that names the provider's endpoints.
- **userinfo endpoint**: The provider's endpoint that answers the logged-in user's claims for an access token.
- **claim**: One named value about the user that the provider reports, such as `sub`, `email` or `preferred_username`.
- **ready**: Of an `oidc` provider: every endpoint it needs is known, written in the entry or read from the discovery document.
- **local user**: A user with no OAuth identity, created by an admin; its provider is `local`.
