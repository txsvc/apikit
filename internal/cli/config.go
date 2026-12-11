package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/spf13/cobra"
)

// CLIConfig represents the TOML config file.
type CLIConfig struct {
	EndpointURL string `toml:"endpoint_url"`
	UserID      string `toml:"user_id"`
	APIKey      string `toml:"api_key"`
	// CAFile is the path of a PEM file of CA certificates to trust in
	// addition to the system's. Empty, or absent from the file, means none.
	CAFile string `toml:"ca_file"`
}

// configTemplate is the hard-coded template for initial config.toml,
// ensuring all keys appear in the file regardless of TOML encoder behavior.
const configTemplate = `endpoint_url = ""
user_id = ""
api_key = ""
ca_file = ""
`

// InitConfig creates the config directory and initial config.toml if they
// do not exist. The directory is created with mode 0700 and the file with
// mode 0600.
func InitConfig(configDir string) error {
	// Create config directory with mode 0700.
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return err
	}

	configPath := filepath.Join(configDir, "config.toml")

	// Only create config.toml if it does not already exist.
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if err := os.WriteFile(configPath, []byte(configTemplate), 0600); err != nil {
			return err
		}
	}

	return nil
}

// LoadConfig reads and parses config.toml into a CLIConfig struct.
// Returns (nil, error) with a descriptive message if the file is unparseable.
func LoadConfig(configDir string) (*CLIConfig, error) {
	configPath := filepath.Join(configDir, "config.toml")

	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var cfg CLIConfig
	expanded := os.ExpandEnv(string(data))
	if _, err := toml.Decode(expanded, &cfg); err != nil {
		return nil, fmt.Errorf("config file is unparseable: %s", err.Error())
	}

	return &cfg, nil
}

// SaveConfig atomically writes an updated CLIConfig to config.toml.
// It creates a temp file in the same directory, writes the TOML content,
// sets permissions to 0600, and renames it into place.
// If any step fails, the original config.toml is untouched.
func SaveConfig(configDir string, cfg *CLIConfig) error {
	configPath := filepath.Join(configDir, "config.toml")

	// Create temp file in the same directory for atomic rename.
	tmpFile, err := os.CreateTemp(configDir, "config-*.toml.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmpFile.Name())

	// Encode the config as TOML.
	if err := toml.NewEncoder(tmpFile).Encode(cfg); err != nil {
		tmpFile.Close()
		return err
	}

	// Set permissions before closing.
	if err := tmpFile.Chmod(0600); err != nil {
		tmpFile.Close()
		return err
	}

	if err := tmpFile.Close(); err != nil {
		return err
	}

	// Atomic rename into place.
	return os.Rename(tmpFile.Name(), configPath)
}

// ConfigDir returns the directory used for CLI configuration.
// It checks the environment variable <PREFIX>_CONFIG_DIR (e.g. AK_CONFIG_DIR or AF_CONFIG_DIR)
// first. If unset, it validates that TokenPrefix is non-empty and returns $HOME/.<TokenPrefix>/.
func ConfigDir() (string, error) {
	if envDir := os.Getenv(PrefixedEnvVar("CONFIG_DIR")); envDir != "" {
		return envDir, nil
	}
	if TokenPrefix == "" {
		return "", fmt.Errorf("TokenPrefix is empty: binary was built without a valid -ldflags TokenPrefix value")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("cannot determine home directory: $HOME is not set or unresolvable")
	}
	return filepath.Join(home, "."+TokenPrefix), nil
}

// resolveEnv looks up an environment variable with fallback from prefixed to bare name.
// If envVarName is already prefixed with EnvPrefixName() + "_", it checks envVarName then the bare name.
// If envVarName is bare, it checks PrefixedEnvVar(envVarName) then envVarName.
func resolveEnv(envVarName string) string {
	if envVarName == "" {
		return ""
	}
	prefix := EnvPrefixName() + "_"
	var prefixed, bare string
	if strings.HasPrefix(envVarName, prefix) {
		prefixed = envVarName
		bare = strings.TrimPrefix(envVarName, prefix)
	} else {
		prefixed = PrefixedEnvVar(envVarName)
		bare = envVarName
	}

	if val := os.Getenv(prefixed); val != "" {
		return val
	}
	if bare != "" {
		if val := os.Getenv(bare); val != "" {
			return val
		}
	}
	return ""
}

// ResolveField resolves a single credential field using the four-level
// precedence chain:
//  1. CLI flag (when flagChanged is true and flagValue is non-empty)
//  2. Non-empty environment variable (looked up via envVarName)
//  3. Non-empty config value
//  4. Error (required) or ("", nil) (optional)
//
// Parameters:
//   - fieldName: credential field name (e.g., "endpoint_url")
//   - flagName: CLI flag name (e.g., "--endpoint-url")
//   - flagValue: the value of the CLI flag
//   - flagChanged: whether the CLI flag was explicitly set
//   - envVarName: the environment variable name (e.g., "ENDPOINT_URL")
//   - configValue: the value from config.toml
//   - required: whether the field is required
func ResolveField(fieldName, flagName, flagValue string, flagChanged bool, envVarName, configValue string, required bool) (string, error) {
	// 1. Flag takes highest precedence when explicitly changed.
	if flagChanged && flagValue != "" {
		return flagValue, nil
	}

	// 2. Environment variable.
	if envVal := resolveEnv(envVarName); envVal != "" {
		return envVal, nil
	}

	// 3. Config value (empty string treated as unset).
	if configValue != "" {
		return configValue, nil
	}

	// 4. All sources exhausted.
	if required {
		return "", fmt.Errorf("%s is not set: provide via %s, $%s, or config file",
			fieldName, flagName, envVarName)
	}

	return "", nil
}

// resolveCAFile resolves the optional CA file setting: the flag --ca-file
// when it was given and is non-empty, else the prefixed environment variable
// (such as AK_CA_FILE), else ca_file of config.toml. It returns "" when none
// is set. Unlike the older settings it has no unprefixed environment
// variable.
func resolveCAFile(flagValue string, flagChanged bool, configValue string) string {
	if flagChanged && flagValue != "" {
		return flagValue
	}
	if envVal := os.Getenv(PrefixedEnvVar("CA_FILE")); envVal != "" {
		return envVal
	}
	return configValue
}

// ResolveEndpointURL is a package-level helper for auth-exempt commands
// that need to optionally resolve endpoint_url without going through
// PersistentPreRunE. It reads the persistent --endpoint-url flag from
// cmd.Root().PersistentFlags(), checks the environment, loads config,
// and calls ResolveField with required: false.
func ResolveEndpointURL(cmd *cobra.Command) string {
	flags := cmd.Root().PersistentFlags()

	flagValue, _ := flags.GetString("endpoint-url")
	flagChanged := flags.Changed("endpoint-url")

	// Try to load config for the config value.
	var configValue string
	if configDir, err := ConfigDir(); err == nil {
		if cfg, err := LoadConfig(configDir); err == nil && cfg != nil {
			configValue = cfg.EndpointURL
		}
	}

	// Resolve with required: false — returns ("", nil) when all sources are empty.
	val, _ := ResolveField("endpoint_url", "--endpoint-url", flagValue, flagChanged, PrefixedEnvVar("ENDPOINT_URL"), configValue, false)
	return val
}

// ResolveCAFile is the counterpart of ResolveEndpointURL for the CA file
// setting, for auth-exempt commands that do not go through
// PersistentPreRunE. It reads the persistent --ca-file flag, the prefixed
// environment variable and config.toml, and returns "" when no CA file is
// set.
func ResolveCAFile(cmd *cobra.Command) string {
	flags := cmd.Root().PersistentFlags()

	flagValue, _ := flags.GetString("ca-file")
	flagChanged := flags.Changed("ca-file")

	var configValue string
	if configDir, err := ConfigDir(); err == nil {
		if cfg, err := LoadConfig(configDir); err == nil && cfg != nil {
			configValue = cfg.CAFile
		}
	}

	return resolveCAFile(flagValue, flagChanged, configValue)
}

// absoluteCAFile returns the form of the CA file setting that login stores:
// an absolute path, so that later commands find the file from any working
// directory, or "" when no CA file is set.
func absoluteCAFile(caFile string) string {
	if caFile == "" {
		return ""
	}
	abs, err := filepath.Abs(caFile)
	if err != nil {
		return caFile
	}
	return abs
}
