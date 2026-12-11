// Package config implements configuration loading for apikit.
package config

// Config holds all server configuration.
type Config struct {
	Server    ServerConfig    `toml:"server"`
	Database  DatabaseConfig  `toml:"database"`
	Logging   LoggingConfig   `toml:"logging"`
	OAuth     OAuthConfig     `toml:"oauth"`
	Workspace WorkspaceConfig `toml:"workspace"`
}

// WorkspaceConfig holds workspace checkout settings.
type WorkspaceConfig struct {
	Path    string `toml:"path"`
	Workers int    `toml:"workers"`
}

// OAuthConfig holds the parsed [oauth] TOML configuration section.
type OAuthConfig struct {
	Providers []ProviderConfig `toml:"providers"`
}

// ProviderConfig represents a single provider entry in the
// [[oauth.providers]] TOML configuration array.
type ProviderConfig struct {
	Name         string `toml:"name"`
	ClientID     string `toml:"client_id"`
	ClientSecret string `toml:"client_secret"`
	AuthorizeURL string `toml:"authorize_url"`
	TokenURL     string `toml:"token_url"`
	UserinfoURL  string `toml:"userinfo_url"`

	// Type is "oidc" for a generic OpenID Connect provider. Left out, the
	// name picks the built-in implementation: "github" or "google".
	Type string `toml:"type"`
	// Issuer is the OpenID Connect issuer URL of an oidc entry. The
	// endpoints the entry does not write are read from its discovery
	// document at <issuer>/.well-known/openid-configuration.
	Issuer string `toml:"issuer"`
	// RequireVerifiedEmail says whether an oidc entry refuses a login whose
	// email the provider does not report as verified. Left out (nil), it
	// is true.
	RequireVerifiedEmail *bool `toml:"require_verified_email"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port        int    `toml:"port"`
	Bind        string `toml:"bind"`
	ExternalURL string `toml:"external_url"`
	MountPoint  string `toml:"mount_point"`
	MaxBodySize string `toml:"max_body_size"`

	maxBodyBytes int64 // parsed during Load
}

// MaxBodyBytes returns the parsed body size limit in bytes.
func (s *ServerConfig) MaxBodyBytes() int64 {
	return s.maxBodyBytes
}

// DatabaseConfig holds database settings.
type DatabaseConfig struct {
	Path string `toml:"path"`
}

// LoggingConfig holds logging settings.
type LoggingConfig struct {
	Level           string `toml:"level"`
	LogHealthProbes bool   `toml:"log_health_probes"`
}
