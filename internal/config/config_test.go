package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveLoadPermissionsAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")

	f := &File{
		CurrentProfile: "prod",
		Profiles: map[string]Profile{
			"prod": {
				Endpoint:   "https://10.0.0.10:8444",
				APIKey:     "profile-key",
				APIVersion: "v8",
				Insecure:   true,
				Timeout:    "45s",
			},
		},
	}
	if err := Save(cfgPath, f); err != nil {
		t.Fatalf("Save: %v", err)
	}

	st, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected config file mode 0600, got %o", mode)
	}

	// Profile defaults
	res, err := Resolve(Overrides{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("Resolve profile: %v", err)
	}
	if res.Endpoint != "https://10.0.0.10:8444" || res.APIKey != "profile-key" || res.APIVersion != "v8" || !res.Insecure || res.Timeout != 45*time.Second {
		t.Fatalf("unexpected resolved profile: %+v", res)
	}

	// Env overrides profile
	t.Setenv("HNAS_API_KEY", "env-key")
	t.Setenv("HNAS_API_VERSION", "v9")
	res, err = Resolve(Overrides{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("Resolve env: %v", err)
	}
	if res.APIKey != "env-key" || res.APIVersion != "v9" {
		t.Fatalf("env did not override profile: %+v", res)
	}

	// CLI flags override env
	insecFalse := false
	res, err = Resolve(Overrides{
		ConfigPath: cfgPath,
		APIKey:     "flag-key",
		Insecure:   &insecFalse,
	})
	if err != nil {
		t.Fatalf("Resolve flag: %v", err)
	}
	if res.APIKey != "flag-key" || res.Insecure != false {
		t.Fatalf("flags did not override env/profile: %+v", res)
	}
}
