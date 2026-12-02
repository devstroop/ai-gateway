package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	// Load applies env overrides after the (absent) file, so isolate the test
	// from ambient variables that would otherwise change the defaults.
	t.Setenv("GATEWAY_DB_PATH", "")
	t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 8080 {
		t.Fatalf("port = %d", cfg.Server.Port)
	}
	if cfg.Server.HardenReadOnlyMainEnabled() {
		t.Fatal("HardenReadOnlyMain must default to false")
	}
}

func TestLoadHardenReadOnlyMainEnv(t *testing.T) {
	tests := []struct {
		value   string
		want    bool
		wantErr bool
	}{
		{value: "true", want: true},
		{value: "1", want: true},
		{value: "yes", want: true},
		{value: "on", want: true},
		{value: "enabled", want: true},
		{value: "false", want: false},
		{value: "0", want: false},
		{value: "no", want: false},
		{value: "off", want: false},
		{value: "disabled", want: false},
		{value: " TRUE ", want: true},
		// A typo must be reported, not silently treated as false.
		{value: "ture", wantErr: true},
		{value: "maybe", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", tt.value)
			cfg, err := Load("")
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tt.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Server.HardenReadOnlyMainEnabled() != tt.want {
				t.Fatalf("HardenReadOnlyMain = %v, want %v", cfg.Server.HardenReadOnlyMainEnabled(), tt.want)
			}
		})
	}
}

func TestLoadDBPathEnv(t *testing.T) {
	// Load applies env overrides after the file, so clear the sibling variable
	// to keep this test independent of the runner's environment.
	t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "")
	t.Setenv("GATEWAY_DB_PATH", "/var/lib/gateway.db")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.DBPath != "/var/lib/gateway.db" {
		t.Fatalf("DBPath = %q", cfg.Server.DBPath)
	}
}

// TestLoadDBFromTOML covers the toml tags for the new keys, which the env-only
// tests above cannot catch. Load applies env overrides after the file, so the
// variables are cleared to keep the test independent of the runner's
// environment.
func TestLoadDBFromTOML(t *testing.T) {
	t.Setenv("GATEWAY_DB_PATH", "")
	t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "")
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	content := `
[server]
db_path = "/srv/gateway/data.db"
harden_readonly_main = true
`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.DBPath != "/srv/gateway/data.db" {
		t.Fatalf("DBPath = %q, want /srv/gateway/data.db", cfg.Server.DBPath)
	}
	if !cfg.Server.HardenReadOnlyMainEnabled() {
		t.Fatal("HardenReadOnlyMain = false, want true from TOML")
	}
}

// TestLoadDBEnvOverridesTOML locks in the override ordering: env must win over
// the TOML file for both keys.
func TestLoadDBEnvOverridesTOML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	content := `
[server]
db_path = "/from/toml.db"
harden_readonly_main = true
`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_DB_PATH", "/from/env.db")
	t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "false")

	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.DBPath != "/from/env.db" {
		t.Fatalf("DBPath = %q, want env value /from/env.db", cfg.Server.DBPath)
	}
	if cfg.Server.HardenReadOnlyMainEnabled() {
		t.Fatal("HardenReadOnlyMain = true, want env override false")
	}
}

// TestApplyDBEnvDefaults covers the defensive fallback used by server.New for
// callers that build a Config without going through Load.
func TestApplyDBEnvDefaults(t *testing.T) {
	t.Run("fills zero values", func(t *testing.T) {
		t.Setenv("GATEWAY_DB_PATH", "/env/gateway.db")
		t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "yes")
		cfg := Default()
		warnings, err := cfg.ApplyDBEnvDefaults()
		if err != nil {
			t.Fatalf("ApplyDBEnvDefaults: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v, want none", warnings)
		}
		if cfg.Server.DBPath != "/env/gateway.db" {
			t.Fatalf("DBPath = %q", cfg.Server.DBPath)
		}
		if !cfg.Server.HardenReadOnlyMainEnabled() {
			t.Fatal("HardenReadOnlyMain = false, want true")
		}
	})

	t.Run("does not override explicit values", func(t *testing.T) {
		t.Setenv("GATEWAY_DB_PATH", "/env/gateway.db")
		t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "true")
		cfg := Default()
		cfg.Server.DBPath = "/explicit/gateway.db"
		trueVal := true
		cfg.Server.HardenReadOnlyMain = &trueVal
		warnings, err := cfg.ApplyDBEnvDefaults()
		if err != nil {
			t.Fatalf("ApplyDBEnvDefaults: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v, want none when env agrees", warnings)
		}
		if cfg.Server.DBPath != "/explicit/gateway.db" {
			t.Fatalf("DBPath = %q, want explicit value preserved", cfg.Server.DBPath)
		}
		if !cfg.Server.HardenReadOnlyMainEnabled() {
			t.Fatal("HardenReadOnlyMain = false, want explicit true preserved")
		}
	})

	t.Run("explicit false is not overridden by env", func(t *testing.T) {
		t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "true")
		cfg := Default()
		falseVal := false
		cfg.Server.HardenReadOnlyMain = &falseVal
		warnings, err := cfg.ApplyDBEnvDefaults()
		if err != nil {
			t.Fatalf("ApplyDBEnvDefaults: %v", err)
		}
		if cfg.Server.HardenReadOnlyMainEnabled() {
			t.Fatal("HardenReadOnlyMain = true, want explicit false preserved")
		}
		// The env value parses but disagrees with the explicit one, so the
		// operator must be told it was ignored.
		if len(warnings) != 1 || !strings.Contains(warnings[0], "GATEWAY_DB_HARDEN_READONLY_MAIN") {
			t.Fatalf("warnings = %v, want one naming the variable", warnings)
		}
	})

	t.Run("warns about invalid value when already set", func(t *testing.T) {
		// The env value is never consumed when the caller set the flag, so a
		// malformed ambient variable must not fail construction — but it must
		// still be reported, since it is a security setting the operator
		// clearly tried to use.
		t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "ture")
		cfg := Default()
		trueVal := true
		cfg.Server.HardenReadOnlyMain = &trueVal
		warnings, err := cfg.ApplyDBEnvDefaults()
		if err != nil {
			t.Fatalf("ApplyDBEnvDefaults: %v", err)
		}
		if !cfg.Server.HardenReadOnlyMainEnabled() {
			t.Fatal("HardenReadOnlyMain = false, want explicit true preserved")
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "GATEWAY_DB_HARDEN_READONLY_MAIN") {
			t.Fatalf("warnings = %v, want one naming the variable", warnings)
		}
	})

	t.Run("no warning for valid value when already set", func(t *testing.T) {
		t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "false")
		cfg := Default()
		falseVal := false
		cfg.Server.HardenReadOnlyMain = &falseVal
		warnings, err := cfg.ApplyDBEnvDefaults()
		if err != nil {
			t.Fatalf("ApplyDBEnvDefaults: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v, want none when env agrees", warnings)
		}
	})

	t.Run("reports invalid value", func(t *testing.T) {
		t.Setenv("GATEWAY_DB_HARDEN_READONLY_MAIN", "ture")
		cfg := Default()
		if _, err := cfg.ApplyDBEnvDefaults(); err == nil {
			t.Fatal("expected error for invalid boolean")
		}
	})
}

func TestEffectiveProvidersFromConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	content := `
[[providers]]
id = "p1"
api_type = "chat-completions"
models = ["m1"]
url = "http://example.com/v1"

[[providers]]
id = "p2"
api_type = "chat-completions"
models = ["m2"]
url = "http://example2.com/v1"
`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	ps := cfg.EffectiveProviders()
	if len(ps) != 2 {
		t.Fatalf("providers = %d", len(ps))
	}
	if ps[0].ID != "p1" || ps[1].ID != "p2" {
		t.Fatalf("ids = %s %s", ps[0].ID, ps[1].ID)
	}
}

func TestValidateDuplicateProvider(t *testing.T) {
	cfg := Default()
	cfg.Providers = []ProviderConfig{
		{ID: "a", URL: "http://x/v1", Models: []any{"m"}},
		{ID: "a", URL: "http://y/v1", Models: []any{"m2"}},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected duplicate error")
	}
}
