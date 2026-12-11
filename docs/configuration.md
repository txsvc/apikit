# Configuration Reference

apikit uses a TOML configuration file to control server behavior, database
location, logging, and OAuth provider setup. Every field has a sensible default,
so the server runs out of the box with no configuration file at all.

This file configures the server. The settings of the CLI (`akc`, or a CLI
built on apikit's command tree) live in a file of their own,
`$HOME/.<prefix>/config.toml`, with the keys `endpoint_url`, `user_id`,
`api_key` and `ca_file`. `ca_file` names a PEM file of CA certificates the CLI
trusts in addition to the system's, for a server behind a private certificate
authority; it can also be given as `--ca-file` or `<PREFIX>_CA_FILE`. See
[cli.md](cli.md#configuration). The server itself listens on plain HTTP; put
TLS in front of it with a proxy.

## File Location

The configuration loader resolves the path to `config.toml` using the following
rules, evaluated in order:

1. If the `XDG_CONFIG_HOME` environment variable is set, the file is read from
   `$XDG_CONFIG_HOME/config.toml`.
2. Otherwise, the file is read from `./config.toml` in the current working
   directory.

When the resolved file does not exist, all defaults are applied silently and the
server starts normally. When the file exists but contains invalid TOML, startup
fails with a parse error.

Loading the configuration performs no filesystem side effects beyond reading the
file itself -- it does not create directories or files.

## Environment Variable Expansion

Before the TOML file is parsed, all `$VAR` and `${VAR}` references in the file
text are expanded from the process environment using Go's `os.ExpandEnv`. This
lets you keep secrets out of config files:

```toml
[[oauth.providers]]
name = "github"
client_id     = "${GITHUB_CLIENT_ID}"
client_secret = "${GITHUB_CLIENT_SECRET}"
```

Any string value in the file can reference environment variables -- not just
OAuth fields. For example:

```toml
[server]
external_url = "$APP_EXTERNAL_URL"

[database]
path = "${DB_PATH}"
```

**Undefined variables** expand to an empty string. If the resulting value
violates a validation rule (for example, an empty `client_secret`), startup
fails with the usual validation error.

Expansion happens on the raw file text before TOML parsing, so it cannot be
used for non-string types like integers. Writing `port = $PORT` (unquoted)
produces a TOML parse error because the parser sees a bare string where it
expects an integer. For integer fields, write `port = 9090` directly.

## Complete Reference

### `[server]`

HTTP server settings.

| Key | Type | TOML key | Default | Description |
|-----|------|----------|---------|-------------|
| Port | integer | `port` | `8080` | TCP port to listen on. Set to `0` for an ephemeral port assigned by the OS. |
| Bind | string | `bind` | `"0.0.0.0"` | Network address to bind to. |
| ExternalURL | string | `external_url` | `""` | Public-facing base URL of the server. Used for OAuth redirect URI validation. |
| MountPoint | string | `mount_point` | `"/api/v1"` | URL path prefix for all API routes. Health endpoints (`/healthz`, `/readyz`, `/version`) are always served at the root, outside this prefix. |
| MaxBodySize | string | `max_body_size` | `"1MB"` | Maximum allowed request body size for API group routes. Format: a positive integer followed by `KB`, `MB`, or `GB` (case-sensitive in the regex, but the parser upper-cases input). Examples: `"512KB"`, `"2MB"`, `"1GB"`. Routes mounted directly on Echo via `Server.Echo()` are exempt by default. |

### `[database]`

Database settings.

| Key | Type | TOML key | Default | Description |
|-----|------|----------|---------|-------------|
| Path | string | `path` | *(resolved, see below)* | File path to the SQLite database. Resolution depends on whether the value contains a directory component and whether `XDG_DATA_HOME` is set (see below). |

**Database path resolution:**

1. If `path` contains a directory component (e.g. `"./name.db"`,
   `"/var/lib/name.db"`): used as-is, regardless of `XDG_DATA_HOME`.
2. If `path` is a bare filename (e.g. `"myapp.db"`) and `XDG_DATA_HOME` is
   set: `$XDG_DATA_HOME/myapp.db`.
3. If `path` is a bare filename and `XDG_DATA_HOME` is unset: used as-is.
4. If `path` is empty and `XDG_DATA_HOME` is set: `$XDG_DATA_HOME/apikit.db`.
5. If `path` is empty and `XDG_DATA_HOME` is unset: `./data/apikit.db`.

### `[logging]`

Logging settings.

| Key | Type | TOML key | Default | Description |
|-----|------|----------|---------|-------------|
| Level | string | `level` | `"info"` | Log verbosity level. Must be one of the seven canonical levels listed below. Comparison is case-insensitive. |
| LogHealthProbes | boolean | `log_health_probes` | `false` | When `true`, requests to `/healthz` and `/readyz` are logged at debug level. When `false` (the default), health-probe requests produce no log output at any level. |

Accepted log levels (in increasing verbosity):

- `panic`
- `fatal`
- `error`
- `warn`
- `info`
- `debug`
- `trace`

The alias `"warning"` is explicitly rejected, even though the underlying logging
library (logrus) accepts it. Use `"warn"` instead.

### `[[oauth.providers]]`

OAuth identity provider configuration. Each entry in this TOML array of tables
defines one provider people can log in through. Zero or more providers may be
configured, of three kinds side by side:

| Kind | Entry | Endpoints |
|------|-------|-----------|
| GitHub | `name = "github"`, no `type` | Built in; each can be overridden |
| Google | `name = "google"`, no `type` | Built in; each can be overridden |
| OpenID Connect | `type = "oidc"` and a name of your choice | Read from the provider's discovery document at `issuer`, or written out |

An OpenID Connect entry reaches any provider that speaks OpenID Connect, such
as a Keycloak realm. Several may be configured, each under its own name.

| Key | Type | TOML key | Required | Description |
|-----|------|----------|----------|-------------|
| Type | string | `type` | No | `"oidc"` for an OpenID Connect provider. Left out, `name` picks the built-in provider. No other value is accepted. |
| Name | string | `name` | Yes | Provider identifier. Must be unique across all entries. Stored in the `users.provider` database column and typed as `akc login --provider <name>`. Without `type` it must be `"github"` or `"google"`. With `type = "oidc"` it is your choice, under the name rule below. The name `"local"` is reserved for users without an OAuth identity. |
| ClientID | string | `client_id` | Yes | OAuth client ID. |
| ClientSecret | string | `client_secret` | Yes | OAuth client secret. |
| Issuer | string | `issuer` | `oidc`: see below | The provider's issuer URL; for Keycloak, `https://<host>/realms/<realm>`. The endpoints the entry does not write are read from `<issuer>/.well-known/openid-configuration`. Only allowed with `type = "oidc"`. |
| AuthorizeURL | string | `authorize_url` | No | Authorization endpoint URL. Empty: the built-in default (`github`, `google`) or the discovered endpoint (`oidc`). |
| TokenURL | string | `token_url` | No | Token endpoint URL. Empty: as for `authorize_url`. |
| UserinfoURL | string | `userinfo_url` | No | Userinfo endpoint URL. Empty: as for `authorize_url`. |
| RequireVerifiedEmail | boolean | `require_verified_email` | No | `oidc` only, default `true`: a login is refused unless the provider reports the email as verified. Set `false` for a provider that does not verify emails or does not report it. Only allowed with `type = "oidc"`. |

An `oidc` entry needs `issuer`, or all three of `authorize_url`, `token_url`
and `userinfo_url`, or both. With both, a written URL wins over the discovered
one; with all three written, the discovery document is never read.

```toml
[[oauth.providers]]
type = "oidc"
name = "keycloak"
issuer = "https://sso.example.com/realms/fleet"
client_id = "fleet-cli"
client_secret = "${KEYCLOAK_CLIENT_SECRET}"
```

See [Authentication](authentication.md#openid-connect-providers) for what the
server reads from the provider, what happens while the provider cannot be
reached, and how to set up the client at Keycloak.

## Example config.toml

```toml
[server]
port = 8080
bind = "0.0.0.0"
external_url = "https://api.example.com"
mount_point = "/api/v1"
max_body_size = "2MB"

[database]
path = "/var/lib/apikit/apikit.db"

[logging]
level = "info"

[[oauth.providers]]
name = "github"
client_id = "your-github-client-id"
client_secret = "your-github-client-secret"
authorize_url = ""   # empty = use GitHub default
token_url = ""       # empty = use GitHub default
userinfo_url = ""    # empty = use GitHub default

[[oauth.providers]]
type = "oidc"
name = "keycloak"
issuer = "https://sso.example.com/realms/fleet"
client_id = "fleet-cli"
client_secret = "${KEYCLOAK_CLIENT_SECRET}"
```

## Defaults

When `config.toml` is absent, the server starts with these defaults:

| Field | Default Value |
|-------|---------------|
| `server.port` | `8080` |
| `server.bind` | `"0.0.0.0"` |
| `server.external_url` | `""` (empty) |
| `server.mount_point` | `"/api/v1"` |
| `server.max_body_size` | `"1MB"` (1,048,576 bytes) |
| `database.path` | `$XDG_DATA_HOME/apikit.db` or `./data/apikit.db` |
| `logging.level` | `"info"` |
| `logging.log_health_probes` | `false` |
| `oauth.providers` | `[]` (no providers configured) |

When a config file exists but omits individual fields, the same defaults apply
to the missing fields. TOML is decoded into a struct that is pre-populated with
defaults, so absent keys retain their default values while explicitly-set-to-zero
fields (such as `port = 0` for ephemeral port selection) are honored.

## Validation Rules

The configuration loader validates all fields after parsing. Startup fails with
a descriptive error if any rule is violated.

### Port range

The `server.port` value must be an integer in the range 0--65535 inclusive.
Port 0 is valid and tells the OS to assign an ephemeral port. The actual bound
address is available programmatically via `Server.Addr()` after startup.

### Log level allowlist

The `logging.level` value must be one of exactly seven strings (case-insensitive
comparison):

```
trace  debug  info  warn  error  fatal  panic
```

The string `"warning"` is explicitly rejected. Any value not in this list
produces a validation error.

### Body size format

The `server.max_body_size` value must match the pattern
`^([1-9][0-9]*)(KB|MB|GB)$` -- a positive integer (no leading zeros, no zero
value) followed immediately by one of three unit suffixes. Spaces, lowercase
suffixes in the raw pattern, and other units (e.g. `B`, `TB`) are not accepted.
The parser upper-cases the input before matching, so `"1mb"` is accepted as
equivalent to `"1MB"`.

Examples of valid values: `"1KB"`, `"512KB"`, `"1MB"`, `"10MB"`, `"1GB"`.

Examples of rejected values: `"0MB"` (zero not allowed), `"1 MB"` (space),
`"1024B"` (unsupported suffix), `"1.5MB"` (not an integer).

### OAuth provider requirements

When one or more `[[oauth.providers]]` entries are present, each entry is
validated when the configuration is loaded. A configuration with a faulty entry
does not load, so the server does not start. Every message names the entry and
the key, as in `oauth.providers[1] (keycloak): issuer must be an https URL, ...`.

For every entry:

- `name`, `client_id` and `client_secret` must be non-empty.
- `name` must not be `local`.
- `name` must be unique across all provider entries.
- `type` must be `oidc` or left out.

For an entry without `type`:

- `name` must be `github` or `google`; any other name is refused with
  `unknown provider: <name>`.
- `issuer` and `require_verified_email` must not be set.
- `authorize_url`, `token_url` and `userinfo_url` are optional and not checked.

For an entry with `type = "oidc"`:

- `name` must be 1 to 32 characters of `a-z`, `0-9`, `-` and `_`, start with a
  letter, and must not be `github` or `google`.
- `issuer`, or all three of `authorize_url`, `token_url` and `userinfo_url`,
  must be set.
- `issuer` and every URL that is set must be an absolute URL over `https`.
  `http` is accepted only when the host is `localhost` or `127.0.0.1`, for
  development.

That the provider at `issuer` answers is not checked when the configuration is
loaded: a server whose provider is down still starts. See
[Authentication](authentication.md#when-the-provider-cannot-be-reached).

When the URLs of a `github` or `google` entry are left empty, the provider
uses its built-in defaults:

| Field | `github` | `google` |
|-------|----------|----------|
| `authorize_url` | `https://github.com/login/oauth/authorize` | `https://accounts.google.com/o/oauth2/v2/auth` |
| `token_url` | `https://github.com/login/oauth/access_token` | `https://oauth2.googleapis.com/token` |
| `userinfo_url` | `https://api.github.com/user` | `https://www.googleapis.com/oauth2/v3/userinfo` |