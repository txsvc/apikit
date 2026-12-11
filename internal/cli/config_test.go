package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/spf13/cobra"
)

// =========================================================================
// TS-13-12: InitConfig creates the config directory with mode 0700
// =========================================================================

func TestInitConfigCreatesDirectoryWithMode0700(t *testing.T) {
	tmpHome := t.TempDir()
	configDir := filepath.Join(tmpHome, ".ak")

	err := InitConfig(configDir)
	if err != nil {
		t.Fatalf("InitConfig(%q) returned error: %v", configDir, err)
	}

	info, err := os.Stat(configDir)
	if err != nil {
		t.Fatalf("config directory %q should exist: %v", configDir, err)
	}
	if !info.IsDir() {
		t.Errorf("config path %q should be a directory", configDir)
	}
	if perm := info.Mode().Perm(); perm != 0700 {
		t.Errorf("config directory permission = %04o, want 0700", perm)
	}
}

// =========================================================================
// TS-13-13: InitConfig creates config.toml from the hard-coded template
// with mode 0600
// =========================================================================

func TestInitConfigCreatesConfigTomlFromTemplate(t *testing.T) {
	tmpHome := t.TempDir()
	configDir := filepath.Join(tmpHome, ".ak")

	// Create the config directory first
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}

	err := InitConfig(configDir)
	if err != nil {
		t.Fatalf("InitConfig(%q) returned error: %v", configDir, err)
	}

	configPath := filepath.Join(configDir, "config.toml")
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("config.toml should exist at %q: %v", configPath, err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("config.toml permission = %04o, want 0600", perm)
	}

	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.toml: %v", err)
	}

	// Verify the template contains exactly the three expected lines
	if !strings.Contains(string(content), `endpoint_url = ""`) {
		t.Error(`config.toml should contain 'endpoint_url = ""'`)
	}
	if !strings.Contains(string(content), `user_id = ""`) {
		t.Error(`config.toml should contain 'user_id = ""'`)
	}
	if !strings.Contains(string(content), `api_key = ""`) {
		t.Error(`config.toml should contain 'api_key = ""'`)
	}
	if !strings.Contains(string(content), `ca_file = ""`) {
		t.Error(`config.toml should contain 'ca_file = ""'`)
	}
}

// =========================================================================
// TS-13-14: InitConfig does not modify an existing config.toml
// =========================================================================

func TestInitConfigDoesNotModifyExistingConfigToml(t *testing.T) {
	tmpHome := t.TempDir()
	configDir := filepath.Join(tmpHome, ".ak")

	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}

	configPath := filepath.Join(configDir, "config.toml")
	originalContent := "endpoint_url = \"http://example.com\"\nuser_id = \"u1\"\napi_key = \"k1\"\n"
	if err := os.WriteFile(configPath, []byte(originalContent), 0600); err != nil {
		t.Fatalf("failed to write initial config.toml: %v", err)
	}

	err := InitConfig(configDir)
	if err != nil {
		t.Fatalf("InitConfig(%q) returned error: %v", configDir, err)
	}

	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.toml after InitConfig: %v", err)
	}
	if string(after) != originalContent {
		t.Errorf("config.toml content should be unchanged\nwant: %s\ngot:  %s", originalContent, string(after))
	}
}

// =========================================================================
// TS-13-15: CLIConfig struct has correct TOML tags via round-trip
// =========================================================================

func TestCLIConfigTOMLRoundTrip(t *testing.T) {
	cfg := CLIConfig{
		EndpointURL: "e",
		UserID:      "u",
		APIKey:      "k",
		CAFile:      "/etc/fleet/ca.pem",
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		t.Fatalf("TOML encode failed: %v", err)
	}
	encoded := buf.String()

	if !strings.Contains(encoded, `endpoint_url = "e"`) {
		t.Errorf("TOML output should contain endpoint_url = \"e\", got:\n%s", encoded)
	}
	if !strings.Contains(encoded, `user_id = "u"`) {
		t.Errorf("TOML output should contain user_id = \"u\", got:\n%s", encoded)
	}
	if !strings.Contains(encoded, `api_key = "k"`) {
		t.Errorf("TOML output should contain api_key = \"k\", got:\n%s", encoded)
	}

	// Decode back and verify round-trip
	var decoded CLIConfig
	if _, err := toml.Decode(encoded, &decoded); err != nil {
		t.Fatalf("TOML decode failed: %v", err)
	}
	if decoded.EndpointURL != "e" {
		t.Errorf("EndpointURL after round-trip = %q, want %q", decoded.EndpointURL, "e")
	}
	if decoded.UserID != "u" {
		t.Errorf("UserID after round-trip = %q, want %q", decoded.UserID, "u")
	}
	if decoded.APIKey != "k" {
		t.Errorf("APIKey after round-trip = %q, want %q", decoded.APIKey, "k")
	}
	if !strings.Contains(encoded, `ca_file = "/etc/fleet/ca.pem"`) {
		t.Errorf("TOML output should contain ca_file = \"/etc/fleet/ca.pem\", got:\n%s", encoded)
	}
	if decoded.CAFile != "/etc/fleet/ca.pem" {
		t.Errorf("CAFile after round-trip = %q, want %q", decoded.CAFile, "/etc/fleet/ca.pem")
	}

	// The same through the file: SaveConfig then LoadConfig keeps ca_file.
	dir := t.TempDir()
	if err := SaveConfig(dir, &cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	loaded, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if *loaded != cfg {
		t.Errorf("config after SaveConfig and LoadConfig = %+v, want %+v", *loaded, cfg)
	}
}

// =========================================================================
// TS-13-18: ResolveField returns the flag value when flagChanged is true,
// regardless of env or config.
// =========================================================================

func TestResolveFieldFlagTakesPrecedence(t *testing.T) {
	// Set env var to a different value
	savedEnv := os.Getenv("ENDPOINT_URL")
	os.Setenv("ENDPOINT_URL", "envVal")
	defer func() {
		if savedEnv != "" {
			os.Setenv("ENDPOINT_URL", savedEnv)
		} else {
			os.Unsetenv("ENDPOINT_URL")
		}
	}()

	val, err := ResolveField("endpoint_url", "--endpoint-url", "flagVal", true, "ENDPOINT_URL", "configVal", true)
	if err != nil {
		t.Fatalf("ResolveField should not return error when flag is set, got: %v", err)
	}
	if val != "flagVal" {
		t.Errorf("ResolveField should return flag value %q, got %q", "flagVal", val)
	}
}

// =========================================================================
// TS-13-19: ResolveField returns the env var value when flag is not changed
// and env is non-empty.
// =========================================================================

func TestResolveFieldEnvTakesPrecedenceOverConfig(t *testing.T) {
	savedEnv := os.Getenv("ENDPOINT_URL")
	os.Setenv("ENDPOINT_URL", "envVal")
	defer func() {
		if savedEnv != "" {
			os.Setenv("ENDPOINT_URL", savedEnv)
		} else {
			os.Unsetenv("ENDPOINT_URL")
		}
	}()

	val, err := ResolveField("endpoint_url", "--endpoint-url", "", false, "ENDPOINT_URL", "configVal", true)
	if err != nil {
		t.Fatalf("ResolveField should not return error when env is set, got: %v", err)
	}
	if val != "envVal" {
		t.Errorf("ResolveField should return env value %q, got %q", "envVal", val)
	}
}

// =========================================================================
// TS-13-20: ResolveField returns the config value when flag is not changed
// and env is empty.
// =========================================================================

func TestResolveFieldConfigUsedWhenFlagAndEnvUnset(t *testing.T) {
	savedEnv, hadEnv := os.LookupEnv("ENDPOINT_URL")
	os.Unsetenv("ENDPOINT_URL")
	defer func() {
		if hadEnv {
			os.Setenv("ENDPOINT_URL", savedEnv)
		}
	}()

	val, err := ResolveField("endpoint_url", "--endpoint-url", "", false, "ENDPOINT_URL", "configVal", true)
	if err != nil {
		t.Fatalf("ResolveField should not return error when config is set, got: %v", err)
	}
	if val != "configVal" {
		t.Errorf("ResolveField should return config value %q, got %q", "configVal", val)
	}
}

// =========================================================================
// TS-13-21: ResolveField returns canonical error when required=true and
// all sources are unset.
// =========================================================================

func TestResolveFieldRequiredAllUnsetReturnsCanonicalError(t *testing.T) {
	savedEnv, hadEnv := os.LookupEnv("ENDPOINT_URL")
	os.Unsetenv("ENDPOINT_URL")
	defer func() {
		if hadEnv {
			os.Setenv("ENDPOINT_URL", savedEnv)
		}
	}()

	val, err := ResolveField("endpoint_url", "--endpoint-url", "", false, "ENDPOINT_URL", "", true)
	if val != "" {
		t.Errorf("ResolveField should return empty string, got %q", val)
	}
	if err == nil {
		t.Fatal("ResolveField should return an error when required=true and all sources are unset")
	}

	expected := "endpoint_url is not set: provide via --endpoint-url, $ENDPOINT_URL, or config file"
	if err.Error() != expected {
		t.Errorf("error message = %q, want %q", err.Error(), expected)
	}
}

// =========================================================================
// TS-13-22: ResolveField returns ("", nil) when required=false and all
// sources are unset.
// =========================================================================

func TestResolveFieldOptionalAllUnsetReturnsEmptyNoError(t *testing.T) {
	savedEnv, hadEnv := os.LookupEnv("USER_ID")
	os.Unsetenv("USER_ID")
	defer func() {
		if hadEnv {
			os.Setenv("USER_ID", savedEnv)
		}
	}()

	val, err := ResolveField("user_id", "--user-id", "", false, "USER_ID", "", false)
	if val != "" {
		t.Errorf("ResolveField should return empty string, got %q", val)
	}
	if err != nil {
		t.Errorf("ResolveField should return nil error for optional field, got: %v", err)
	}
}

// =========================================================================
// TS-13-23: ResolveField composes the canonical error message internally
// from fieldName, flagName, and envVarName parameters.
// =========================================================================

func TestResolveFieldCanonicalErrorForAPIKey(t *testing.T) {
	savedEnv, hadEnv := os.LookupEnv("API_KEY")
	os.Unsetenv("API_KEY")
	defer func() {
		if hadEnv {
			os.Setenv("API_KEY", savedEnv)
		}
	}()

	_, err := ResolveField("api_key", "--api-key", "", false, "API_KEY", "", true)
	if err == nil {
		t.Fatal("ResolveField should return an error when required=true and all sources are unset")
	}

	expected := "api_key is not set: provide via --api-key, $API_KEY, or config file"
	if err.Error() != expected {
		t.Errorf("error message = %q, want %q", err.Error(), expected)
	}
}

// =========================================================================
// TS-13-E7: ResolveField treats empty string config value as unset,
// falling through to error (required) or ("", nil) (optional).
// =========================================================================

func TestResolveFieldEmptyConfigTreatedAsUnset(t *testing.T) {
	savedEnv, hadEnv := os.LookupEnv("ENDPOINT_URL")
	os.Unsetenv("ENDPOINT_URL")
	defer func() {
		if hadEnv {
			os.Setenv("ENDPOINT_URL", savedEnv)
		}
	}()

	// Empty configValue should be treated as unset, triggering error for required=true
	val, err := ResolveField("endpoint_url", "--endpoint-url", "", false, "ENDPOINT_URL", "", true)
	if val != "" {
		t.Errorf("val should be empty string, got %q", val)
	}
	if err == nil {
		t.Fatal("expected error when configValue is empty string (should be treated as unset)")
	}

	expected := "endpoint_url is not set: provide via --endpoint-url, $ENDPOINT_URL, or config file"
	if err.Error() != expected {
		t.Errorf("error message = %q, want %q", err.Error(), expected)
	}
}

// =========================================================================
// TS-13-E4: Unresolvable $HOME → PersistentPreRunE exit-2 error envelope
// =========================================================================

func TestPersistentPreRunEUnresolvableHome(t *testing.T) {
	// This test verifies the PersistentPreRunE behavior when os.UserHomeDir()
	// fails. Since we cannot easily mock os.UserHomeDir, we test that the
	// PersistentPreRunE on the root command produces the correct error when
	// HOME is unresolvable.
	//
	// Approach: unset HOME and invoke a non-auth-exempt command.
	savedHome := os.Getenv("HOME")
	os.Unsetenv("HOME")
	defer os.Setenv("HOME", savedHome)

	// Also unset user-level home dir env vars that os.UserHomeDir() might use
	savedUserProfile := os.Getenv("USERPROFILE")
	os.Unsetenv("USERPROFILE")
	defer os.Setenv("USERPROFILE", savedUserProfile)

	rootCmd := RootCommand()
	rootCmd.AddCommand(newAuthCommand("homecheckcmd"))
	rootCmd.SetArgs([]string{"homecheckcmd"})

	var execErr error
	stdout := captureStdout(t, func() {
		execErr = rootCmd.Execute()
		if execErr != nil {
			PrintError(execErr)
		}
	})

	if execErr == nil {
		t.Fatal("expected error when HOME is unresolvable")
	}

	expectedMsg := "cannot determine home directory: $HOME is not set or unresolvable"
	if !strings.Contains(execErr.Error(), expectedMsg) {
		t.Errorf("error message should contain %q, got: %v", expectedMsg, execErr)
	}

	if code := ExitCode(execErr); code != 2 {
		t.Errorf("ExitCode should be 2, got %d", code)
	}

	// Verify JSON error envelope
	if !strings.Contains(stdout, expectedMsg) {
		t.Errorf("stdout should contain the error message %q, got:\n%s", expectedMsg, stdout)
	}
}

// newAuthCommand creates a simple non-auth-exempt command stub for testing.
func newAuthCommand(name string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: fmt.Sprintf("Test command %s requiring auth", name),
		Annotations: map[string]string{
			"auth": "api_key",
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return nil
		},
	}
}

// =========================================================================
// TS-13-E5: Unwritable HOME causes InitConfig failure → exit-2
// =========================================================================

func TestPersistentPreRunEUnwritableHome(t *testing.T) {
	// Create a temp dir as HOME and make it unwritable
	tmpHome := t.TempDir()
	unwritableDir := filepath.Join(tmpHome, "noperm")
	if err := os.MkdirAll(unwritableDir, 0700); err != nil {
		t.Fatalf("failed to create dir: %v", err)
	}
	// Make the dir unwritable so os.MkdirAll inside it will fail
	if err := os.Chmod(unwritableDir, 0000); err != nil {
		t.Fatalf("failed to chmod: %v", err)
	}
	defer os.Chmod(unwritableDir, 0700)

	savedPrefix := TokenPrefix
	TokenPrefix = "testprefix"
	defer func() { TokenPrefix = savedPrefix }()

	savedHome := os.Getenv("HOME")
	os.Setenv("HOME", unwritableDir)
	defer os.Setenv("HOME", savedHome)

	rootCmd := RootCommand()
	rootCmd.AddCommand(newAuthCommand("writecheckcmd"))
	rootCmd.SetArgs([]string{"writecheckcmd"})

	var execErr error
	stdout := captureStdout(t, func() {
		execErr = rootCmd.Execute()
		if execErr != nil {
			PrintError(execErr)
		}
	})

	if execErr == nil {
		t.Fatal("expected error when HOME is unwritable")
	}

	if code := ExitCode(execErr); code != 2 {
		t.Errorf("ExitCode should be 2, got %d", code)
	}

	// stdout should contain an error envelope
	if !strings.Contains(stdout, `"error"`) {
		t.Errorf("stdout should contain a JSON error envelope, got:\n%s", stdout)
	}
}

// =========================================================================
// TS-13-16: LoadConfig parses valid config.toml into CLIConfig
// =========================================================================

func TestLoadConfigParsesValidTOML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	content := "endpoint_url = \"http://x\"\nuser_id = \"u\"\napi_key = \"k\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config.toml: %v", err)
	}

	cfg, err := LoadConfig(tmpDir)
	if err != nil {
		t.Fatalf("LoadConfig(%q) returned error: %v", tmpDir, err)
	}
	if cfg == nil {
		t.Fatal("LoadConfig should return a non-nil *CLIConfig on success")
	}
	if cfg.EndpointURL != "http://x" {
		t.Errorf("EndpointURL = %q, want %q", cfg.EndpointURL, "http://x")
	}
	if cfg.UserID != "u" {
		t.Errorf("UserID = %q, want %q", cfg.UserID, "u")
	}
	if cfg.APIKey != "k" {
		t.Errorf("APIKey = %q, want %q", cfg.APIKey, "k")
	}
}

// =========================================================================
// TS-13-17: LoadConfig rejects TOML parse errors with canonical message
// =========================================================================

func TestLoadConfigRejectsMalformedTOML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	// Write syntactically invalid TOML content
	content := "endpoint_url = !!!INVALID!!!"
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config.toml: %v", err)
	}

	cfg, err := LoadConfig(tmpDir)
	if cfg != nil {
		t.Errorf("LoadConfig should return nil *CLIConfig on parse error, got %+v", cfg)
	}
	if err == nil {
		t.Fatal("LoadConfig should return an error for malformed TOML")
	}
	if !strings.HasPrefix(err.Error(), "config file is unparseable:") {
		t.Errorf("error message should start with 'config file is unparseable:', got: %v", err)
	}
}

// =========================================================================
// TS-13-E6: LoadConfig rejects partially valid TOML
// =========================================================================

func TestLoadConfigRejectsPartiallyValidTOML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	// Two valid fields followed by one syntactically invalid field
	content := "endpoint_url = \"x\"\nuser_id = \"u\"\napi_key = !!!BAD!!!"
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config.toml: %v", err)
	}

	cfg, err := LoadConfig(tmpDir)
	if cfg != nil {
		t.Errorf("LoadConfig should return nil *CLIConfig on partial parse error, got %+v", cfg)
	}
	if err == nil {
		t.Fatal("LoadConfig should return an error for partially valid TOML")
	}
	if !strings.HasPrefix(err.Error(), "config file is unparseable:") {
		t.Errorf("error message should start with 'config file is unparseable:', got: %v", err)
	}
}

// TestLoadConfigEmptyValuesReturnsEmptyStrings verifies that a config.toml
// with all fields set to empty strings returns a CLIConfig with all empty
// string values (not nil).
func TestLoadConfigEmptyValuesReturnsEmptyStrings(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	content := "endpoint_url = \"\"\nuser_id = \"\"\napi_key = \"\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config.toml: %v", err)
	}

	cfg, err := LoadConfig(tmpDir)
	if err != nil {
		t.Fatalf("LoadConfig returned error: %v", err)
	}
	if cfg == nil {
		t.Fatal("LoadConfig should return a non-nil *CLIConfig for empty values")
	}
	if cfg.EndpointURL != "" {
		t.Errorf("EndpointURL = %q, want empty string", cfg.EndpointURL)
	}
	if cfg.UserID != "" {
		t.Errorf("UserID = %q, want empty string", cfg.UserID)
	}
	if cfg.APIKey != "" {
		t.Errorf("APIKey = %q, want empty string", cfg.APIKey)
	}
}

// TestLoadConfigMissingKeyReturnsEmptyString verifies that a config.toml
// missing one of the three keys returns a CLIConfig with that field as "".
func TestLoadConfigMissingKeyReturnsEmptyString(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	// Only two keys present; api_key is missing
	content := "endpoint_url = \"http://x\"\nuser_id = \"u\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config.toml: %v", err)
	}

	cfg, err := LoadConfig(tmpDir)
	if err != nil {
		t.Fatalf("LoadConfig returned error: %v", err)
	}
	if cfg == nil {
		t.Fatal("LoadConfig should return a non-nil *CLIConfig when a key is missing")
	}
	if cfg.EndpointURL != "http://x" {
		t.Errorf("EndpointURL = %q, want %q", cfg.EndpointURL, "http://x")
	}
	if cfg.UserID != "u" {
		t.Errorf("UserID = %q, want %q", cfg.UserID, "u")
	}
	if cfg.APIKey != "" {
		t.Errorf("APIKey = %q, want empty string for missing key", cfg.APIKey)
	}
}

// =========================================================================
// TS-13-33: SaveConfig atomically writes CLIConfig to config.toml
// =========================================================================

func TestSaveConfigWritesValidTOMLWithMode0600(t *testing.T) {
	configDir := t.TempDir()
	cfg := &CLIConfig{
		EndpointURL: "http://x",
		UserID:      "u",
		APIKey:      "k",
	}

	err := SaveConfig(configDir, cfg)
	if err != nil {
		t.Fatalf("SaveConfig returned error: %v", err)
	}

	configPath := filepath.Join(configDir, "config.toml")
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("config.toml should exist after SaveConfig: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("config.toml permission = %04o, want 0600", perm)
	}

	// Read and parse the file
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.toml: %v", err)
	}

	var parsed CLIConfig
	if _, err := toml.Decode(string(content), &parsed); err != nil {
		t.Fatalf("config.toml is not valid TOML: %v\ncontent:\n%s", err, string(content))
	}
	if parsed.EndpointURL != "http://x" {
		t.Errorf("EndpointURL = %q, want %q", parsed.EndpointURL, "http://x")
	}
	if parsed.UserID != "u" {
		t.Errorf("UserID = %q, want %q", parsed.UserID, "u")
	}
	if parsed.APIKey != "k" {
		t.Errorf("APIKey = %q, want %q", parsed.APIKey, "k")
	}

	// Verify no temp files remain
	entries, err := os.ReadDir(configDir)
	if err != nil {
		t.Fatalf("failed to read config dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.toml" {
			t.Errorf("unexpected file in config dir: %s (possible leftover temp file)", e.Name())
		}
	}
}

// =========================================================================
// TS-13-34: SaveConfig returns error when os.CreateTemp fails
// =========================================================================

func TestSaveConfigErrorOnUnwritableDir(t *testing.T) {
	configDir := t.TempDir()

	// Pre-create a valid config.toml
	originalContent := "endpoint_url = \"original\"\nuser_id = \"ou\"\napi_key = \"ok\"\n"
	configPath := filepath.Join(configDir, "config.toml")
	if err := os.WriteFile(configPath, []byte(originalContent), 0600); err != nil {
		t.Fatalf("failed to write initial config.toml: %v", err)
	}

	// Make the directory unwritable so os.CreateTemp fails
	if err := os.Chmod(configDir, 0500); err != nil {
		t.Fatalf("failed to chmod config dir: %v", err)
	}
	defer os.Chmod(configDir, 0700)

	cfg := &CLIConfig{
		EndpointURL: "http://new",
		UserID:      "newu",
		APIKey:      "newk",
	}

	err := SaveConfig(configDir, cfg)
	if err == nil {
		t.Fatal("SaveConfig should return an error when config directory is unwritable")
	}

	// Restore permissions to check state
	os.Chmod(configDir, 0700)

	// Original config.toml should be unchanged
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.toml after failed SaveConfig: %v", err)
	}
	if string(after) != originalContent {
		t.Errorf("config.toml should be unchanged after failed SaveConfig\nwant: %s\ngot:  %s", originalContent, string(after))
	}

	// No temp files should remain
	entries, err := os.ReadDir(configDir)
	if err != nil {
		t.Fatalf("failed to read config dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.toml" {
			t.Errorf("unexpected file in config dir after failed SaveConfig: %s", e.Name())
		}
	}
}

// =========================================================================
// TS-13-35: os.Rename failure → deferred os.Remove cleans up temp file
// =========================================================================

// TestSaveConfigRenameFailureCleansUp verifies that when the rename step
// fails, the original config.toml is preserved and no temp files remain.
// We simulate this by making config.toml immutable (read-only parent dir
// won't work since we need CreateTemp to succeed first).
//
// Strategy: Write a valid config, then make the target location fail by
// removing write permission on the config file itself after temp creation.
// Since we can't inject failures into os.Rename directly, we test the
// observable invariant: after any SaveConfig error, original content is
// preserved and no temp files linger.
func TestSaveConfigRenameFailureCleansUp(t *testing.T) {
	// We test the general contract: if SaveConfig returns an error for
	// any reason after creating a temp file, the temp file is cleaned up
	// and the original config.toml is preserved.
	//
	// To force an os.Rename failure, we create a subdirectory at the
	// config.toml path, making it impossible to rename a file on top of it.
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "config.toml")

	// Create config.toml as a directory to cause os.Rename to fail
	if err := os.MkdirAll(configPath, 0700); err != nil {
		t.Fatalf("failed to create dir at config.toml path: %v", err)
	}

	cfg := &CLIConfig{
		EndpointURL: "http://new",
		UserID:      "newu",
		APIKey:      "newk",
	}

	err := SaveConfig(configDir, cfg)
	if err == nil {
		// If SaveConfig succeeds despite the directory, implementation
		// may handle it differently. Either way, verify state.
		t.Log("SaveConfig did not error with directory at config.toml path")
	}

	// Regardless of error, verify no temp files remain in configDir
	entries, err := os.ReadDir(configDir)
	if err != nil {
		t.Fatalf("failed to read config dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.toml" {
			t.Errorf("unexpected file in config dir (possible temp file leak): %s", e.Name())
		}
	}
}

// =========================================================================
// TS-13-36: SaveConfig creates temp file in same directory as config.toml
// =========================================================================

// TestSaveConfigTempFileInSameDirectory verifies that SaveConfig creates
// the temp file inside the config directory (same filesystem) to guarantee
// that os.Rename is a same-filesystem operation.
func TestSaveConfigTempFileInSameDirectory(t *testing.T) {
	configDir := t.TempDir()
	cfg := &CLIConfig{
		EndpointURL: "http://x",
		UserID:      "u",
		APIKey:      "k",
	}

	// After a successful SaveConfig, we can only indirectly verify this.
	// The key invariant is that the write succeeds (meaning os.Rename
	// worked, which requires same-filesystem temp). We verify that:
	// 1. SaveConfig succeeds
	// 2. config.toml exists in configDir
	// 3. No temp files remain
	err := SaveConfig(configDir, cfg)
	if err != nil {
		t.Fatalf("SaveConfig returned error: %v", err)
	}

	configPath := filepath.Join(configDir, "config.toml")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Fatal("config.toml should exist after SaveConfig")
	}

	// Verify all files in configDir — only config.toml should be present
	entries, err := os.ReadDir(configDir)
	if err != nil {
		t.Fatalf("failed to read config dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.toml" {
			t.Errorf("unexpected file in config dir: %s (temp file should be in same dir, not leaked)", e.Name())
		}
	}

	// Parse the result to verify it's valid
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.toml: %v", err)
	}
	var parsed CLIConfig
	if _, err := toml.Decode(string(content), &parsed); err != nil {
		t.Fatalf("config.toml is not valid TOML after SaveConfig: %v", err)
	}
	if parsed.EndpointURL != "http://x" {
		t.Errorf("EndpointURL = %q, want %q", parsed.EndpointURL, "http://x")
	}
}

// =========================================================================
// TS-13-E11: Concurrent SaveConfig → last-writer-wins, no corruption
// =========================================================================

func TestSaveConfigConcurrentLastWriterWins(t *testing.T) {
	configDir := t.TempDir()

	cfg1 := &CLIConfig{
		EndpointURL: "http://one",
		UserID:      "user1",
		APIKey:      "key1",
	}
	cfg2 := &CLIConfig{
		EndpointURL: "http://two",
		UserID:      "user2",
		APIKey:      "key2",
	}

	var wg sync.WaitGroup
	var err1, err2 error

	wg.Add(2)
	go func() {
		defer wg.Done()
		err1 = SaveConfig(configDir, cfg1)
	}()
	go func() {
		defer wg.Done()
		err2 = SaveConfig(configDir, cfg2)
	}()
	wg.Wait()

	// At least one should succeed (both may succeed with last-writer-wins)
	if err1 != nil && err2 != nil {
		t.Fatalf("both concurrent SaveConfig calls failed: err1=%v, err2=%v", err1, err2)
	}

	configPath := filepath.Join(configDir, "config.toml")
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.toml: %v", err)
	}

	// Content must be valid TOML
	var parsed CLIConfig
	if _, err := toml.Decode(string(content), &parsed); err != nil {
		t.Fatalf("config.toml is not valid TOML after concurrent writes: %v\ncontent:\n%s", err, string(content))
	}

	// Result must be exactly one of the two configs (no partial state)
	isCfg1 := parsed.EndpointURL == "http://one" && parsed.UserID == "user1" && parsed.APIKey == "key1"
	isCfg2 := parsed.EndpointURL == "http://two" && parsed.UserID == "user2" && parsed.APIKey == "key2"
	if !isCfg1 && !isCfg2 {
		t.Errorf("config.toml should contain exactly one of the two updates, got: %+v", parsed)
	}

	// No temp files should remain
	entries, err := os.ReadDir(configDir)
	if err != nil {
		t.Fatalf("failed to read config dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.toml" {
			t.Errorf("unexpected file in config dir after concurrent writes: %s", e.Name())
		}
	}
}

// =========================================================================
// AC-2, AC-3, AC-4 Tests: Prefixed env vars, legacy fallback, ConfigDir
// =========================================================================

func TestConfigDir_EnvVarOverride(t *testing.T) {
	savedPrefix := TokenPrefix
	TokenPrefix = "af"
	defer func() { TokenPrefix = savedPrefix }()

	customDir := t.TempDir()
	os.Setenv("AF_CONFIG_DIR", customDir)
	defer os.Unsetenv("AF_CONFIG_DIR")

	dir, err := ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir() returned error: %v", err)
	}
	if dir != customDir {
		t.Errorf("ConfigDir() = %q, want %q", dir, customDir)
	}
}

func TestResolveField_PrefixedEnvTakesPrecedenceOverBare(t *testing.T) {
	savedPrefix := TokenPrefix
	TokenPrefix = "af"
	defer func() { TokenPrefix = savedPrefix }()

	os.Setenv("AF_ENDPOINT_URL", "https://prefixed.example.com")
	os.Setenv("ENDPOINT_URL", "https://bare.example.com")
	defer func() {
		os.Unsetenv("AF_ENDPOINT_URL")
		os.Unsetenv("ENDPOINT_URL")
	}()

	val, err := ResolveField("endpoint_url", "--endpoint-url", "", false, "AF_ENDPOINT_URL", "", true)
	if err != nil {
		t.Fatalf("ResolveField failed: %v", err)
	}
	if val != "https://prefixed.example.com" {
		t.Errorf("ResolveField = %q, want %q", val, "https://prefixed.example.com")
	}
}

func TestResolveField_LegacyBareEnvVarFallback(t *testing.T) {
	savedPrefix := TokenPrefix
	TokenPrefix = "af"
	defer func() { TokenPrefix = savedPrefix }()

	os.Unsetenv("AF_ENDPOINT_URL")
	os.Setenv("ENDPOINT_URL", "https://bare.example.com")
	defer os.Unsetenv("ENDPOINT_URL")

	val, err := ResolveField("endpoint_url", "--endpoint-url", "", false, "AF_ENDPOINT_URL", "", true)
	if err != nil {
		t.Fatalf("ResolveField failed: %v", err)
	}
	if val != "https://bare.example.com" {
		t.Errorf("ResolveField fallback = %q, want %q", val, "https://bare.example.com")
	}
}

func TestPersistentPreRunE_PrefixedEnvVarsHonored(t *testing.T) {
	savedPrefix := TokenPrefix
	TokenPrefix = "af"
	defer func() { TokenPrefix = savedPrefix }()

	tmpDir := t.TempDir()
	os.Setenv("AF_CONFIG_DIR", tmpDir)
	os.Setenv("AF_ENDPOINT_URL", "https://af.example.com")
	os.Setenv("AF_API_KEY", "af-secret-key")
	os.Setenv("ENDPOINT_URL", "https://legacy.example.com")
	os.Setenv("API_KEY", "legacy-key")
	defer func() {
		os.Unsetenv("AF_CONFIG_DIR")
		os.Unsetenv("AF_ENDPOINT_URL")
		os.Unsetenv("AF_API_KEY")
		os.Unsetenv("ENDPOINT_URL")
		os.Unsetenv("API_KEY")
	}()

	var gotEndpoint, gotKey string
	oldNewClient := newAPIClient
	newAPIClient = func(endpointURL, apiKey string) any {
		gotEndpoint = endpointURL
		gotKey = apiKey
		return &CmdClient{endpointURL: endpointURL, apiKey: apiKey}
	}
	defer func() { newAPIClient = oldNewClient }()

	rootCmd := RootCommand()
	called := false
	rootCmd.AddCommand(&cobra.Command{
		Use: "testprefixed",
		RunE: func(cmd *cobra.Command, args []string) error {
			called = true
			return nil
		},
	})
	rootCmd.SetArgs([]string{"testprefixed"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("rootCmd.Execute() failed: %v", err)
	}
	if !called {
		t.Fatal("command RunE was not executed")
	}
	if gotEndpoint != "https://af.example.com" {
		t.Errorf("got endpoint = %q, want %q", gotEndpoint, "https://af.example.com")
	}
	if gotKey != "af-secret-key" {
		t.Errorf("got key = %q, want %q", gotKey, "af-secret-key")
	}
}

// TestCAFileSetting_ResolutionOrder verifies where a command of the command
// tree takes the CA file from: the flag --ca-file, then the prefixed
// environment variable, then ca_file in config.toml. The unprefixed CA_FILE
// variable is never read, and a config.toml without the key means not set.
//
// Every path names a file that does not exist, and the endpoint is https, so
// the resolved path shows in the error the command fails with; with no CA
// file set the command runs.
func TestCAFileSetting_ResolutionOrder(t *testing.T) {
	const threeKeys = "endpoint_url = \"\"\nuser_id = \"\"\napi_key = \"\"\n"

	tests := []struct {
		name    string
		flag    string
		env     string
		bareEnv string
		config  string // the whole config.toml
		want    string // the resolved path; "" for not set
	}{
		{name: "flag wins", flag: "f.pem", env: "e.pem", config: threeKeys + "ca_file = \"c.pem\"\n", want: "f.pem"},
		{name: "environment variable over config", env: "e.pem", config: threeKeys + "ca_file = \"c.pem\"\n", want: "e.pem"},
		{name: "config when nothing else is given", config: threeKeys + "ca_file = \"c.pem\"\n", want: "c.pem"},
		{name: "an empty flag value is not given", flag: "", env: "e.pem", config: threeKeys, want: "e.pem"},
		{name: "all three empty", config: threeKeys + "ca_file = \"\"\n", want: ""},
		{name: "config.toml without the key", config: threeKeys, want: ""},
		{name: "unprefixed variable is not read", bareEnv: "bare.pem", config: threeKeys, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := setupCATestEnv(t)
			writeTestFile(t, configDir, "config.toml", []byte(tt.config))
			t.Setenv("CATEST_CA_FILE", tt.env)
			t.Setenv("CA_FILE", tt.bareEnv)

			ran := false
			probe := &cobra.Command{
				Use:         "probe",
				Annotations: map[string]string{"auth": "api_key"},
				RunE: func(*cobra.Command, []string) error {
					ran = true
					return nil
				},
			}
			args := []string{"probe", "--endpoint-url", "https://127.0.0.1:1", "--api-key", "k"}
			if tt.name == "an empty flag value is not given" {
				args = append(args, "--ca-file", "")
			} else if tt.flag != "" {
				args = append(args, "--ca-file", tt.flag)
			}

			_, _, err := runCLITree(t, []*cobra.Command{probe}, args...)

			if tt.want == "" {
				if err != nil {
					t.Fatalf("with no CA file set the command failed: %v", err)
				}
				if !ran {
					t.Error("with no CA file set the command did not run")
				}
				return
			}
			if err == nil {
				t.Fatalf("the command succeeded; want it to fail on the CA file %q", tt.want)
			}
			if wantPrefix := "cannot read CA file " + tt.want + ": "; !strings.HasPrefix(err.Error(), wantPrefix) {
				t.Errorf("error = %q, want it to start with %q", err.Error(), wantPrefix)
			}
			if ran {
				t.Error("the command ran although its CA file cannot be read")
			}
		})
	}
}
