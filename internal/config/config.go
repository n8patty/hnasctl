package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/api"
)

// Profile holds connection settings for a single Hitachi NAS cluster.
type Profile struct {
	Endpoint   string `json:"endpoint"`
	APIKey     string `json:"api_key"`
	AuthHeader string `json:"auth_header,omitempty"`
	APIVersion string `json:"api_version,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	CACert     string `json:"ca_cert,omitempty"`
	Timeout    string `json:"timeout,omitempty"`
	MaxRetries int    `json:"max_retries,omitempty"`
}

// File represents the persisted multi-cluster configuration file (~/.config/hnasctl/config.json).
type File struct {
	CurrentProfile string             `json:"current_profile,omitempty"`
	Profiles       map[string]Profile `json:"profiles"`
}

// Overrides captures CLI flag overrides (highest precedence).
type Overrides struct {
	ConfigPath string
	Profile    string
	Endpoint   string
	APIKey     string
	AuthHeader string
	APIVersion string
	Insecure   *bool
	CACert     string
	Timeout    time.Duration
	MaxRetries *int
}

// Resolved contains the final merged runtime configuration.
type Resolved struct {
	ProfileName string
	Endpoint    string
	APIKey      string
	AuthHeader  string
	APIVersion  string
	Insecure    bool
	CACert      string
	Timeout     time.Duration
	MaxRetries  int
}

// DefaultPath returns the default configuration file path, honoring HNAS_CONFIG and XDG_CONFIG_HOME.
func DefaultPath() (string, error) {
	if envPath := strings.TrimSpace(os.Getenv("HNAS_CONFIG")); envPath != "" {
		return envPath, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "hnasctl", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "hnasctl", "config.json"), nil
}

// Load reads a config file. Missing files return an empty File without error.
func Load(path string) (*File, error) {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, err
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &File{Profiles: make(map[string]Profile)}, nil
		}
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}

	cfg := &File{Profiles: make(map[string]Profile)}
	if len(strings.TrimSpace(string(data))) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = make(map[string]Profile)
	}
	return cfg, nil
}

// Save atomically persists the config file with 0600 permissions so API keys stay private.
func Save(path string, cfg *File) error {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return err
		}
	}
	if cfg.Profiles == nil {
		cfg.Profiles = make(map[string]Profile)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory %q: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmpFile, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config in %q: %w", dir, err)
	}
	tmpName := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("chmod config %q: %w", tmpName, err)
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp config %q: %w", tmpName, err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp config %q: %w", tmpName, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp config %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace config %q: %w", path, err)
	}
	cleanup = false
	return nil
}

// Resolve merges defaults -> config profile -> environment variables -> CLI flags.
func Resolve(ov Overrides) (Resolved, error) {
	cfg, err := Load(ov.ConfigPath)
	if err != nil {
		return Resolved{}, err
	}

	res := Resolved{
		AuthHeader: api.DefaultAuthHeader,
		APIVersion: api.DefaultAPIVersion,
		Timeout:    api.DefaultTimeout,
		MaxRetries: api.DefaultMaxRetries,
	}

	// Determine active profile name.
	profileName := ov.Profile
	if profileName == "" {
		profileName = strings.TrimSpace(os.Getenv("HNAS_PROFILE"))
	}
	if profileName == "" {
		profileName = cfg.CurrentProfile
	}
	if profileName != "" {
		if p, ok := cfg.Profiles[profileName]; ok {
			res.ProfileName = profileName
			applyProfile(&res, p)
		} else if ov.Profile != "" || strings.TrimSpace(os.Getenv("HNAS_PROFILE")) != "" {
			return Resolved{}, fmt.Errorf("profile %q not found in config", profileName)
		}
	}

	// Environment variables override profile values.
	if v := strings.TrimSpace(os.Getenv("HNAS_ENDPOINT")); v != "" {
		res.Endpoint = v
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_API_KEY")); v != "" {
		res.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_AUTH_HEADER")); v != "" {
		res.AuthHeader = v
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_API_VERSION")); v != "" {
		res.APIVersion = v
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_CA_CERT")); v != "" {
		res.CACert = v
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_INSECURE")); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			res.Insecure = b
		}
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_TIMEOUT")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			res.Timeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("HNAS_RETRIES")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			res.MaxRetries = n
		}
	}

	// CLI flags have highest precedence.
	if ov.Endpoint != "" {
		res.Endpoint = ov.Endpoint
	}
	if ov.APIKey != "" {
		res.APIKey = ov.APIKey
	}
	if ov.AuthHeader != "" {
		res.AuthHeader = ov.AuthHeader
	}
	if ov.APIVersion != "" {
		res.APIVersion = ov.APIVersion
	}
	if ov.CACert != "" {
		res.CACert = ov.CACert
	}
	if ov.Insecure != nil {
		res.Insecure = *ov.Insecure
	}
	if ov.Timeout > 0 {
		res.Timeout = ov.Timeout
	}
	if ov.MaxRetries != nil {
		res.MaxRetries = *ov.MaxRetries
	}

	return res, nil
}

func applyProfile(res *Resolved, p Profile) {
	if p.Endpoint != "" {
		res.Endpoint = p.Endpoint
	}
	if p.APIKey != "" {
		res.APIKey = p.APIKey
	}
	if p.AuthHeader != "" {
		res.AuthHeader = p.AuthHeader
	}
	if p.APIVersion != "" {
		res.APIVersion = p.APIVersion
	}
	if p.CACert != "" {
		res.CACert = p.CACert
	}
	res.Insecure = p.Insecure
	if p.Timeout != "" {
		if d, err := time.ParseDuration(p.Timeout); err == nil && d > 0 {
			res.Timeout = d
		}
	}
	if p.MaxRetries > 0 {
		res.MaxRetries = p.MaxRetries
	}
}
