package oauth_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/txsvc/apikit/internal/config"
)

// ========================================================================
// Helpers
// ========================================================================

// mustUnsetenv unsets an environment variable and restores it on cleanup.
func mustUnsetenv(t *testing.T, key string) {
	t.Helper()
	if val, ok := os.LookupEnv(key); ok {
		t.Cleanup(func() { os.Setenv(key, val) })
	}
	os.Unsetenv(key)
}

// clearXDGVars ensures XDG_CONFIG_HOME and XDG_DATA_HOME are not set.
func clearXDGVars(t *testing.T) {
	t.Helper()
	mustUnsetenv(t, "XDG_CONFIG_HOME")
	mustUnsetenv(t, "XDG_DATA_HOME")
}

// loadWithTOML writes content to config.toml in a temp dir and calls Load.
// XDG vars are cleared so loading uses the current directory.
func loadWithTOML(t *testing.T, content string) (*config.Config, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}
	clearXDGVars(t)
	t.Chdir(dir)
	return config.Load()
}

// ========================================================================
// TS-06-13: TOML with [[oauth.providers]] correctly unmarshals
// (Requirement: 06-REQ-4.1)
// ========================================================================

// TestConfig_OAuthProviderUnmarshal verifies that a [[oauth.providers]]
// TOML entry correctly unmarshals into Config.OAuth.Providers including
// optional URL overrides.
func TestConfig_OAuthProviderUnmarshal(t *testing.T) {
	tomlContent := `
[[oauth.providers]]
name = "github"
client_id = "cid"
client_secret = "csec"
authorize_url = "https://custom.example.com/auth"
token_url = "https://custom.example.com/token"
userinfo_url = "https://custom.example.com/user"
`
	cfg, err := loadWithTOML(t, tomlContent)
	if err != nil {
		t.Fatalf("LoadConfig error = %v, want nil", err)
	}
	if cfg == nil {
		t.Fatal("LoadConfig returned nil Config")
	}

	if len(cfg.OAuth.Providers) != 1 {
		t.Fatalf("len(OAuth.Providers) = %d, want 1", len(cfg.OAuth.Providers))
	}

	p := cfg.OAuth.Providers[0]
	if p.Name != "github" {
		t.Errorf("Name = %q, want %q", p.Name, "github")
	}
	if p.ClientID != "cid" {
		t.Errorf("ClientID = %q, want %q", p.ClientID, "cid")
	}
	if p.ClientSecret != "csec" {
		t.Errorf("ClientSecret = %q, want %q", p.ClientSecret, "csec")
	}
	if p.AuthorizeURL != "https://custom.example.com/auth" {
		t.Errorf("AuthorizeURL = %q, want %q", p.AuthorizeURL, "https://custom.example.com/auth")
	}
	if p.TokenURL != "https://custom.example.com/token" {
		t.Errorf("TokenURL = %q, want %q", p.TokenURL, "https://custom.example.com/token")
	}
	if p.UserinfoURL != "https://custom.example.com/user" {
		t.Errorf("UserinfoURL = %q, want %q", p.UserinfoURL, "https://custom.example.com/user")
	}
}

// ========================================================================
// TS-06-14: Missing client_id returns (nil, error)
// (Requirement: 06-REQ-4.2)
// ========================================================================

// TestConfig_OAuthProviderMissingClientID verifies that LoadConfig returns
// (nil, error) when a provider entry is missing client_id.
func TestConfig_OAuthProviderMissingClientID(t *testing.T) {
	tomlContent := `
[[oauth.providers]]
name = "github"
client_secret = "csec"
`
	cfg, err := loadWithTOML(t, tomlContent)
	if cfg != nil {
		t.Error("expected nil config for missing client_id")
	}
	if err == nil {
		t.Fatal("expected non-nil error for missing client_id")
	}
	errMsg := err.Error()
	if !containsStr(errMsg, "client_id") {
		t.Errorf("error message %q does not mention 'client_id'", errMsg)
	}
}

// TestConfig_OAuthProviderMissingName verifies that LoadConfig returns
// (nil, error) when a provider entry is missing name.
func TestConfig_OAuthProviderMissingName(t *testing.T) {
	tomlContent := `
[[oauth.providers]]
client_id = "cid"
client_secret = "csec"
`
	cfg, err := loadWithTOML(t, tomlContent)
	if cfg != nil {
		t.Error("expected nil config for missing name")
	}
	if err == nil {
		t.Fatal("expected non-nil error for missing name")
	}
	errMsg := err.Error()
	if !containsStr(errMsg, "name") {
		t.Errorf("error message %q does not mention 'name'", errMsg)
	}
}

// TestConfig_OAuthProviderMissingClientSecret verifies that LoadConfig returns
// (nil, error) when a provider entry is missing client_secret.
func TestConfig_OAuthProviderMissingClientSecret(t *testing.T) {
	tomlContent := `
[[oauth.providers]]
name = "github"
client_id = "cid"
`
	cfg, err := loadWithTOML(t, tomlContent)
	if cfg != nil {
		t.Error("expected nil config for missing client_secret")
	}
	if err == nil {
		t.Fatal("expected non-nil error for missing client_secret")
	}
	errMsg := err.Error()
	if !containsStr(errMsg, "client_secret") {
		t.Errorf("error message %q does not mention 'client_secret'", errMsg)
	}
}

// ========================================================================
// TS-06-15: Duplicate provider names returns (nil, error)
// (Requirement: 06-REQ-4.3)
// ========================================================================

// TestConfig_OAuthProviderDuplicateNames verifies that LoadConfig returns
// (nil, error) when two [[oauth.providers]] entries share the same name.
func TestConfig_OAuthProviderDuplicateNames(t *testing.T) {
	tomlContent := `
[[oauth.providers]]
name = "github"
client_id = "cid1"
client_secret = "csec1"

[[oauth.providers]]
name = "github"
client_id = "cid2"
client_secret = "csec2"
`
	cfg, err := loadWithTOML(t, tomlContent)
	if cfg != nil {
		t.Error("expected nil config for duplicate provider names")
	}
	if err == nil {
		t.Fatal("expected non-nil error for duplicate provider names")
	}
	errMsg := err.Error()
	if !containsStr(errMsg, "duplicate") && !containsStr(errMsg, "github") {
		t.Errorf("error message %q does not indicate duplicate or mention 'github'", errMsg)
	}
}

// TestConfig_OAuthProviderReservedName verifies that a provider cannot be
// named "local", the provider of users without an OAuth identity: the
// configuration does not load, so the server does not start.
func TestConfig_OAuthProviderReservedName(t *testing.T) {
	tomlContent := `
[[oauth.providers]]
name = "local"
client_id = "cid"
client_secret = "csec"
`
	cfg, err := loadWithTOML(t, tomlContent)
	if cfg != nil {
		t.Error("expected nil config for a provider named local")
	}
	if err == nil {
		t.Fatal("expected non-nil error for a provider named local")
	}
	if !containsStr(err.Error(), `"local" is reserved`) {
		t.Errorf("error message %q does not say that \"local\" is reserved", err.Error())
	}
}

// ========================================================================
// TS-06-17: Empty/absent [[oauth.providers]] is valid
// (Requirement: 06-REQ-4.5)
// ========================================================================

// TestConfig_OAuthProvidersEmpty verifies that LoadConfig accepts empty or
// absent [[oauth.providers]] array as valid.
func TestConfig_OAuthProvidersEmpty(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		// Config with no oauth section at all
		cfg, err := loadWithTOML(t, "[server]\nport = 8080\n")
		if err != nil {
			t.Fatalf("LoadConfig error = %v, want nil", err)
		}
		if cfg == nil {
			t.Fatal("LoadConfig returned nil Config")
		}
		if len(cfg.OAuth.Providers) != 0 {
			t.Errorf("len(OAuth.Providers) = %d, want 0", len(cfg.OAuth.Providers))
		}
	})

	t.Run("empty_section", func(t *testing.T) {
		// Config with [oauth] section but no [[oauth.providers]] entries
		cfg, err := loadWithTOML(t, "[oauth]\n")
		if err != nil {
			t.Fatalf("LoadConfig error = %v, want nil", err)
		}
		if cfg == nil {
			t.Fatal("LoadConfig returned nil Config")
		}
		if len(cfg.OAuth.Providers) != 0 {
			t.Errorf("len(OAuth.Providers) = %d, want 0", len(cfg.OAuth.Providers))
		}
	})
}

// ========================================================================
// OpenID Connect provider entries
// ========================================================================

// oidcEntry returns an [[oauth.providers]] entry of type oidc with the given
// name and the extra lines, and a client id and secret.
func oidcEntry(name string, lines ...string) string {
	entry := "[[oauth.providers]]\ntype = \"oidc\"\nname = \"" + name + "\"\nclient_id = \"cid\"\nclient_secret = \"csec\"\n"
	for _, line := range lines {
		entry += line + "\n"
	}
	return entry
}

const (
	oidcIssuerLine    = `issuer = "https://sso.example.com/realms/fleet"`
	oidcAuthorizeLine = `authorize_url = "https://sso.example.com/auth"`
	oidcTokenLine     = `token_url = "https://sso.example.com/token"`
	oidcUserinfoLine  = `userinfo_url = "https://sso.example.com/userinfo"`
)

// TestConfig_OIDCProviderEntriesLoad verifies that entries of type oidc
// load with their type, issuer and URLs, and that require_verified_email is
// true unless the entry says false.
func TestConfig_OIDCProviderEntriesLoad(t *testing.T) {
	tests := []struct {
		name         string
		toml         string
		wantName     string
		wantIssuer   string
		wantURLs     [3]string // authorize, token, userinfo
		wantVerified bool
	}{
		{
			name:         "issuer",
			toml:         oidcEntry("keycloak", oidcIssuerLine),
			wantName:     "keycloak",
			wantIssuer:   "https://sso.example.com/realms/fleet",
			wantVerified: true,
		},
		{
			name:         "three URLs and no issuer",
			toml:         oidcEntry("corp-sso_2", oidcAuthorizeLine, oidcTokenLine, oidcUserinfoLine),
			wantName:     "corp-sso_2",
			wantURLs:     [3]string{"https://sso.example.com/auth", "https://sso.example.com/token", "https://sso.example.com/userinfo"},
			wantVerified: true,
		},
		{
			name:         "issuer and one URL",
			toml:         oidcEntry("sso", oidcIssuerLine, oidcAuthorizeLine),
			wantName:     "sso",
			wantIssuer:   "https://sso.example.com/realms/fleet",
			wantURLs:     [3]string{"https://sso.example.com/auth", "", ""},
			wantVerified: true,
		},
		{
			name:         "http issuer on localhost",
			toml:         oidcEntry("sso", `issuer = "http://localhost:8080/realms/x"`),
			wantName:     "sso",
			wantIssuer:   "http://localhost:8080/realms/x",
			wantVerified: true,
		},
		{
			name:         "http issuer on 127.0.0.1",
			toml:         oidcEntry("sso", `issuer = "http://127.0.0.1:9000"`),
			wantName:     "sso",
			wantIssuer:   "http://127.0.0.1:9000",
			wantVerified: true,
		},
		{
			name:         "verified email not required",
			toml:         oidcEntry("sso", oidcIssuerLine, `require_verified_email = false`),
			wantName:     "sso",
			wantIssuer:   "https://sso.example.com/realms/fleet",
			wantVerified: false,
		},
		{
			name:         "verified email required in words",
			toml:         oidcEntry("sso", oidcIssuerLine, `require_verified_email = true`),
			wantName:     "sso",
			wantIssuer:   "https://sso.example.com/realms/fleet",
			wantVerified: true,
		},
		{
			name:         "name of 32 characters",
			toml:         oidcEntry("a2345678901234567890123456789012", oidcIssuerLine),
			wantName:     "a2345678901234567890123456789012",
			wantIssuer:   "https://sso.example.com/realms/fleet",
			wantVerified: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithTOML(t, tt.toml)
			if err != nil {
				t.Fatalf("Load error = %v, want nil", err)
			}
			if len(cfg.OAuth.Providers) != 1 {
				t.Fatalf("len(OAuth.Providers) = %d, want 1", len(cfg.OAuth.Providers))
			}
			p := cfg.OAuth.Providers[0]
			if p.Type != "oidc" || p.Name != tt.wantName || p.Issuer != tt.wantIssuer {
				t.Errorf("entry = type %q, name %q, issuer %q; want oidc, %q, %q", p.Type, p.Name, p.Issuer, tt.wantName, tt.wantIssuer)
			}
			if got := [3]string{p.AuthorizeURL, p.TokenURL, p.UserinfoURL}; got != tt.wantURLs {
				t.Errorf("URLs = %v, want %v", got, tt.wantURLs)
			}
			if got := p.RequireVerifiedEmail == nil || *p.RequireVerifiedEmail; got != tt.wantVerified {
				t.Errorf("a verified email is required = %v, want %v", got, tt.wantVerified)
			}
		})
	}

	t.Run("github, google and two oidc entries side by side", func(t *testing.T) {
		toml := "[[oauth.providers]]\nname = \"github\"\nclient_id = \"a\"\nclient_secret = \"b\"\n" +
			"[[oauth.providers]]\nname = \"google\"\nclient_id = \"a\"\nclient_secret = \"b\"\n" +
			oidcEntry("keycloak", oidcIssuerLine) +
			oidcEntry("corp", oidcAuthorizeLine, oidcTokenLine, oidcUserinfoLine)
		cfg, err := loadWithTOML(t, toml)
		if err != nil {
			t.Fatalf("Load error = %v, want nil", err)
		}
		if len(cfg.OAuth.Providers) != 4 {
			t.Errorf("len(OAuth.Providers) = %d, want 4", len(cfg.OAuth.Providers))
		}
	})
}

// TestConfig_EntriesWithoutTypeLoadAsBefore verifies that github and google
// entries without a type key load as they always did; the scheme rule of
// oidc entries does not apply to their URLs.
func TestConfig_EntriesWithoutTypeLoadAsBefore(t *testing.T) {
	toml := "[[oauth.providers]]\nname = \"github\"\nclient_id = \"a\"\nclient_secret = \"b\"\n" +
		"[[oauth.providers]]\nname = \"google\"\nclient_id = \"a\"\nclient_secret = \"b\"\n" +
		"authorize_url = \"http://example.com/auth\"\ntoken_url = \"http://example.com/token\"\nuserinfo_url = \"http://example.com/userinfo\"\n"
	cfg, err := loadWithTOML(t, toml)
	if err != nil {
		t.Fatalf("Load error = %v, want nil", err)
	}
	if len(cfg.OAuth.Providers) != 2 {
		t.Fatalf("len(OAuth.Providers) = %d, want 2", len(cfg.OAuth.Providers))
	}
	for _, p := range cfg.OAuth.Providers {
		if p.Type != "" || p.Issuer != "" || p.RequireVerifiedEmail != nil {
			t.Errorf("entry %q has type %q, issuer %q, require_verified_email %v; want none", p.Name, p.Type, p.Issuer, p.RequireVerifiedEmail)
		}
	}
	if got := cfg.OAuth.Providers[1].TokenURL; got != "http://example.com/token" {
		t.Errorf("google token_url = %q, want it as written", got)
	}
}

// TestConfig_FaultyProviderEntryIsRefused verifies that a configuration with
// a faulty provider entry does not load, and that the error names the entry
// and the key it is about.
func TestConfig_FaultyProviderEntryIsRefused(t *testing.T) {
	plain := func(name string, lines ...string) string {
		entry := "[[oauth.providers]]\nname = \"" + name + "\"\nclient_id = \"cid\"\nclient_secret = \"csec\"\n"
		for _, line := range lines {
			entry += line + "\n"
		}
		return entry
	}

	tests := []struct {
		name string
		toml string
		// want are texts the error message must contain.
		want []string
	}{
		{"type is not oidc", plain("sso", `type = "saml"`, oidcIssuerLine), []string{"oauth.providers[0] (sso): ", "type"}},
		{"type in upper case", plain("sso", `type = "OIDC"`, oidcIssuerLine), []string{"oauth.providers[0] (sso): ", "type"}},
		{"unknown name without type", plain("keycloak"), []string{"oauth.providers[0]", "unknown provider: keycloak"}},
		{"name in upper case", oidcEntry("Keycloak", oidcIssuerLine), []string{"oauth.providers[0] (Keycloak): ", "name"}},
		{"name starts with a digit", oidcEntry("1sso", oidcIssuerLine), []string{"oauth.providers[0] (1sso): ", "name"}},
		{"name with a space", oidcEntry("a b", oidcIssuerLine), []string{"oauth.providers[0] (a b): ", "name"}},
		{"name of 33 characters", oidcEntry("a23456789012345678901234567890123", oidcIssuerLine), []string{"oauth.providers[0]", "name"}},
		{"oidc entry named github", oidcEntry("github", oidcIssuerLine), []string{"oauth.providers[0] (github): ", "name"}},
		{"oidc entry named google", oidcEntry("google", oidcIssuerLine), []string{"oauth.providers[0] (google): ", "name"}},
		{"oidc entry named local", oidcEntry("local", oidcIssuerLine), []string{"oauth.providers[0]", "local"}},
		{"neither issuer nor all three URLs", oidcEntry("sso", oidcAuthorizeLine, oidcTokenLine), []string{"oauth.providers[0] (sso): ", "issuer", "userinfo_url"}},
		{"no endpoint at all", oidcEntry("sso"), []string{"oauth.providers[0] (sso): ", "issuer"}},
		{"issuer is no URL", oidcEntry("sso", `issuer = "not a url"`), []string{"oauth.providers[0] (sso): ", "issuer"}},
		{"issuer over http on another host", oidcEntry("sso", `issuer = "http://sso.example.com"`), []string{"oauth.providers[0] (sso): ", "issuer"}},
		{"issuer with another scheme", oidcEntry("sso", `issuer = "ftp://localhost/x"`), []string{"oauth.providers[0] (sso): ", "issuer"}},
		{"token_url over http on another host", oidcEntry("sso", oidcIssuerLine, `token_url = "http://sso.example.com/token"`), []string{"oauth.providers[0] (sso): ", "token_url"}},
		{"userinfo_url without a host", oidcEntry("sso", oidcIssuerLine, `userinfo_url = "/userinfo"`), []string{"oauth.providers[0] (sso): ", "userinfo_url"}},
		{"authorize_url over http on an address", oidcEntry("sso", oidcIssuerLine, `authorize_url = "http://10.0.0.1/auth"`), []string{"oauth.providers[0] (sso): ", "authorize_url"}},
		{"issuer on a github entry", plain("github", oidcIssuerLine), []string{"oauth.providers[0] (github): ", "issuer"}},
		{"require_verified_email on a google entry", plain("google", `require_verified_email = false`), []string{"oauth.providers[0] (google): ", "require_verified_email"}},
		{"second entry is the faulty one", plain("github") + oidcEntry("sso"), []string{"oauth.providers[1] (sso): ", "issuer"}},
		{"two oidc entries with one name", oidcEntry("sso", oidcIssuerLine) + oidcEntry("sso", oidcIssuerLine), []string{"duplicate", "sso"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithTOML(t, tt.toml)
			if err == nil {
				t.Fatalf("Load error = nil, want the configuration refused (config: %+v)", cfg)
			}
			if cfg != nil {
				t.Error("Load returned a configuration together with an error")
			}
			for _, want := range tt.want {
				if !containsStr(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err.Error(), want)
				}
			}
		})
	}
}
