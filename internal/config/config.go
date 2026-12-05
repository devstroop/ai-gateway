package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type ServerConfig struct {
	Host        string   `toml:"host"`
	Port        int      `toml:"port"`
	CORSOrigins []string `toml:"cors_origins"`
	// DBPath is the SQLite database path. Empty means "gateway.db".
	DBPath string `toml:"db_path"`
	// HardenReadOnlyMain clears the world-write bit on the main database file
	// when opening a read-only DSN. Off by default: a read-only open must not
	// modify a shared database, which may be intentionally world-writable.
	//
	// It is a pointer so "unset" is distinguishable from an explicit false: a
	// caller that deliberately disables hardening (a --harden-readonly-main=false
	// flag, a test, an embedder) must not be overridden by the environment.
	// Use HardenReadOnlyMainEnabled to read it.
	HardenReadOnlyMain *bool `toml:"harden_readonly_main"`
}

// HardenReadOnlyMainEnabled reports whether read-only main-file hardening is
// enabled. A nil pointer means unset, which is treated as disabled.
func (s ServerConfig) HardenReadOnlyMainEnabled() bool {
	return s.HardenReadOnlyMain != nil && *s.HardenReadOnlyMain
}

type ApiType string

const (
	ApiTypeChatCompletions ApiType = "chat-completions"
	ApiTypeMessages        ApiType = "messages"
	ApiTypeResponses       ApiType = "responses"
	ApiTypeSystemone       ApiType = "systemone"
	ApiTypeEmbeddings      ApiType = "embeddings"
	ApiTypeModerations     ApiType = "moderations"
)

type ProviderConfig struct {
	ID            string  `toml:"id" json:"id"`
	Name          string  `toml:"name" json:"name"`
	Vendor        string  `toml:"vendor" json:"vendor"`
	APIType       ApiType `toml:"api_type" json:"api_type"`
	Models        []any   `toml:"models" json:"models"`
	URL           string  `toml:"url" json:"url"`
	Authorization string  `toml:"authorization" json:"authorization"`
	Proxy         string  `toml:"proxy" json:"proxy"`
}

// ModelConfig describes a single model entry for a provider. It may be
// represented in configuration as a plain string (id only) or as an object
// carrying overrides such as name, api_type and url.
type ModelConfig struct {
	ID            string  `toml:"id" json:"id"`
	Name          string  `toml:"name" json:"name,omitempty"`
	APIType       ApiType `toml:"api_type" json:"api_type,omitempty"`
	URL           string  `toml:"url" json:"url,omitempty"`
	Authorization string  `toml:"authorization" json:"authorization,omitempty"`
}

// ModelConfigFor returns the ModelConfig for a given model id within a provider.
func (p ProviderConfig) ModelConfig(model string) (ModelConfig, bool) {
	for _, m := range p.Models {
		mc := ToModelConfig(m)
		if ModelID(mc) == ModelID(model) || mc.ID == model {
			return mc, true
		}
	}
	return ModelConfig{}, false
}

// toString normalizes a value to a trimmed string when possible.
func toString(v any) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case fmt.Stringer:
		return strings.TrimSpace(val.String())
	default:
		s := fmt.Sprintf("%v", val)
		return strings.TrimSpace(s)
	}
}

// ModelID extracts the model id from a raw model entry (string or object).
func ModelID(m any) string {
	switch v := m.(type) {
	case string:
		return strings.TrimSpace(v)
	case ModelConfig:
		return strings.TrimSpace(v.ID)
	case *ModelConfig:
		if v == nil {
			return ""
		}
		return strings.TrimSpace(v.ID)
	case map[string]any:
		if id, ok := v["id"]; ok {
			return toString(id)
		}
	case map[string]string:
		if id, ok := v["id"]; ok {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

// ToModelConfig normalizes a raw model entry into a ModelConfig.
func ToModelConfig(m any) ModelConfig {
	switch v := m.(type) {
	case string:
		return ModelConfig{ID: strings.TrimSpace(v)}
	case ModelConfig:
		v.ID = strings.TrimSpace(v.ID)
		v.Name = strings.TrimSpace(v.Name)
		v.APIType = ApiType(strings.TrimSpace(string(v.APIType)))
		v.URL = strings.TrimSpace(v.URL)
		v.Authorization = strings.TrimSpace(v.Authorization)
		return v
	case *ModelConfig:
		if v == nil {
			return ModelConfig{}
		}
		cp := *v
		cp.ID = strings.TrimSpace(cp.ID)
		cp.Name = strings.TrimSpace(cp.Name)
		cp.APIType = ApiType(strings.TrimSpace(string(cp.APIType)))
		cp.URL = strings.TrimSpace(cp.URL)
		cp.Authorization = strings.TrimSpace(cp.Authorization)
		return cp
	case map[string]any:
		mc := ModelConfig{}
		if id, ok := v["id"]; ok {
			mc.ID = toString(id)
		}
		if name, ok := v["name"]; ok {
			mc.Name = toString(name)
		}
		if at, ok := v["api_type"]; ok {
			mc.APIType = ApiType(toString(at))
		}
		if u, ok := v["url"]; ok {
			mc.URL = toString(u)
		}
		if a, ok := v["authorization"]; ok {
			mc.Authorization = toString(a)
		}
		return mc
	case map[string]string:
		mc := ModelConfig{}
		if id, ok := v["id"]; ok {
			mc.ID = strings.TrimSpace(id)
		}
		if name, ok := v["name"]; ok {
			mc.Name = strings.TrimSpace(name)
		}
		if at, ok := v["api_type"]; ok {
			mc.APIType = ApiType(strings.TrimSpace(at))
		}
		if u, ok := v["url"]; ok {
			mc.URL = strings.TrimSpace(u)
		}
		if a, ok := v["authorization"]; ok {
			mc.Authorization = strings.TrimSpace(a)
		}
		return mc
	}
	return ModelConfig{}
}

// MarshalJSON ensures provider secrets (authorization) are never serialized,
// even if the field's json tag is bypassed or the struct is encoded via maps.
// MarshalJSON ensures model-level secrets (authorization) are never serialized.
func (m ModelConfig) MarshalJSON() ([]byte, error) {
	out := map[string]any{
		"id":                m.ID,
		"has_authorization": m.Authorization != "",
	}
	if m.Name != "" {
		out["name"] = m.Name
	}
	if m.APIType != "" {
		out["api_type"] = m.APIType
	}
	if m.URL != "" {
		out["url"] = RedactURL(m.URL)
	}
	return json.Marshal(out)
}

// MarshalJSON ensures provider secrets (authorization) are never serialized,
// even if the field's json tag is bypassed or the struct is encoded via maps.
func (p ProviderConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"id":                p.ID,
		"name":              p.Name,
		"vendor":            p.Vendor,
		"api_type":          p.APIType,
		"models":            redactModels(p.Models),
		"url":               redactURL(p.URL),
		"proxy":             redactURL(p.Proxy),
		"has_authorization": p.Authorization != "",
	})
}

// modelConfigStorage is a storage-safe view of ModelConfig that does not apply
// the redacting MarshalJSON, so authorization and url are preserved verbatim.
type modelConfigStorage ModelConfig

// MarshalForStorage serializes a ModelConfig including authorization for database storage.
func (m ModelConfig) MarshalForStorage() ([]byte, error) {
	return json.Marshal(modelConfigStorage(m))
}

// storageModels converts provider models into a form that preserves secrets when
// marshaled, bypassing ModelConfig's redacting MarshalJSON.
func storageModels(models []any) []any {
	if models == nil {
		return []any{}
	}
	out := make([]any, 0, len(models))
	for _, m := range models {
		switch v := m.(type) {
		case ModelConfig:
			out = append(out, modelConfigStorage(v))
		case *ModelConfig:
			if v == nil {
				continue
			}
			out = append(out, modelConfigStorage(*v))
		default:
			out = append(out, m)
		}
	}
	return out
}

// MarshalForStorage serializes the provider config including authorization for database storage.
// This is used when storing providers in the database where the authorization must be preserved.
func (p ProviderConfig) MarshalForStorage() ([]byte, error) {
	return json.Marshal(map[string]any{
		"id":            p.ID,
		"name":          p.Name,
		"vendor":        p.Vendor,
		"api_type":      p.APIType,
		"models":        storageModels(p.Models),
		"url":           p.URL,
		"proxy":         p.Proxy,
		"authorization": p.Authorization,
	})
}

func RedactModels(models []any) []any { return redactModels(models) }

func redactModels(models []any) []any {
	if models == nil {
		return []any{}
	}
	out := make([]any, 0, len(models))
	for _, m := range models {
		switch v := m.(type) {
		case string:
			if strings.TrimSpace(v) == "" {
				continue
			}
			out = append(out, v)
		case ModelConfig:
			if strings.TrimSpace(v.ID) == "" {
				continue
			}
			v.URL = redactURL(v.URL)
			if v.Authorization != "" {
				v.Authorization = "[redacted]"
			}
			out = append(out, v)
		case *ModelConfig:
			if v == nil || strings.TrimSpace(v.ID) == "" {
				continue
			}
			cp := *v
			cp.URL = redactURL(cp.URL)
			if cp.Authorization != "" {
				cp.Authorization = "[redacted]"
			}
			out = append(out, cp)
		case map[string]any, map[string]string:
			mc := ToModelConfig(m)
			if mc.ID == "" {
				continue
			}
			mc.URL = redactURL(mc.URL)
			if mc.Authorization != "" {
				mc.Authorization = "[redacted]"
			}
			out = append(out, mc)
		default:
			mc := ToModelConfig(m)
			if mc.ID == "" {
				// Try a JSON round-trip for non-standard representations
				// (e.g. structs) so their url/authorization fields are redacted.
				if b, err := json.Marshal(m); err == nil {
					var mm map[string]any
					if json.Unmarshal(b, &mm) == nil {
						mc = ToModelConfig(mm)
					}
				}
			}
			if mc.ID != "" {
				mc.URL = redactURL(mc.URL)
				if mc.Authorization != "" {
					mc.Authorization = "[redacted]"
				}
				out = append(out, mc)
			}
			// Fail closed: omit entries that cannot be normalized/redacted.
		}
	}
	return out
}

func RedactURL(raw string) string { return redactURL(raw) }

func redactURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[invalid url]"
	}
	u.User = nil
	u.Fragment = ""
	q := u.Query()
	for key := range q {
		lk := strings.ToLower(key)
		if strings.Contains(lk, "key") || strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "password") || strings.Contains(lk, "auth") || strings.Contains(lk, "credential") || strings.Contains(lk, "jwt") || strings.Contains(lk, "access_token") || strings.Contains(lk, "accesskey") {
			q.Set(key, "[redacted]")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type KeyConfig struct {
	Name    string `toml:"name"`
	Key     string `toml:"key"`
	KeyHash string `toml:"key_hash"`
	Role    string `toml:"role"`
	Owner   string `toml:"owner"`
}

func (k KeyConfig) MarshalJSON() ([]byte, error) {
	type alias struct {
		Name    string `json:"name"`
		Key     string `json:"key"`
		KeyHash string `json:"key_hash"`
		Role    string `json:"role"`
		Owner   string `json:"owner"`
	}
	a := alias{Name: k.Name, Role: k.Role, Owner: k.Owner}
	if k.Key != "" {
		a.Key = "[REDACTED]"
	}
	if k.KeyHash != "" {
		a.KeyHash = "[REDACTED]"
	}
	return json.Marshal(a)
}

type Config struct {
	Server   ServerConfig `toml:"server"`
	LogLevel string       `toml:"log_level"`

	DefaultModel string `toml:"default_model"`
	TimeoutMs    int    `toml:"timeout_ms"`

	OwnedBy       string            `toml:"owned_by"`
	ModelPrefixes []string          `toml:"model_prefixes"`
	ModelMap      map[string]string `toml:"model_map"`
	Providers     []ProviderConfig  `toml:"providers"`

	Keys []KeyConfig `toml:"keys"`
}

func Default() Config {
	return Config{
		Server:        ServerConfig{Host: "0.0.0.0", Port: 8080},
		LogLevel:      "info",
		DefaultModel:  "default",
		TimeoutMs:     30000,
		OwnedBy:       "ai-gateway",
		ModelMap:      map[string]string{},
		ModelPrefixes: []string{},
	}
}

func (c Config) EffectiveProviders() []ProviderConfig {
	if len(c.Providers) == 0 {
		return nil
	}
	out := make([]ProviderConfig, len(c.Providers))
	copy(out, c.Providers)
	for i := range out {
		models := make([]any, len(out[i].Models))
		for j, m := range out[i].Models {
			mc := ToModelConfig(m)
			if mc.Name == "" {
				mc.Name = mc.ID
			}
			models[j] = mc
		}
		out[i].Models = models
		if out[i].APIType == "" {
			out[i].APIType = ApiTypeChatCompletions
		}
		if out[i].Vendor == "" {
			out[i].Vendor = "opencode"
		}
		if out[i].Name == "" {
			out[i].Name = out[i].ID
		}
	}
	return out
}

// ApplyDBEnvDefaults fills the database settings from the environment when
// they are still at their zero values.
//
// Load already applies GATEWAY_DB_PATH and GATEWAY_DB_HARDEN_READONLY_MAIN
// after the TOML file (env beats TOML). This method exists for callers that
// build a Config directly — tests, embedders, a future flag-parsing path —
// which would otherwise silently lose the overrides. Because
// HardenReadOnlyMain is a security setting, losing it means silently falling
// back to "off", so server.New calls this defensively.
//
// Unlike Load, it never overrides a value the caller already set: an explicit
// DBPath or HardenReadOnlyMain (including an explicit false) wins. The
// environment is only consumed when the value would actually be used, so a
// stray or malformed ambient variable cannot fail construction for a caller
// that supplied an explicit config.
//
// The returned warnings describe environment values that were ignored. They
// are returned rather than logged so this package stays independent of a logger
// dependency and the caller can route them through its own handler (server.New
// logs them with the configured logger).
//
// A malformed GATEWAY_DB_HARDEN_READONLY_MAIN is a warning when an explicit
// HardenReadOnlyMain overrides it, and an error otherwise: with no explicit
// value the variable is the only source of a security setting, so silently
// falling back to "off" is not acceptable. A well-formed value that disagrees
// with an explicit setting is a warning, since the operator set the variable
// expecting it to take effect. GATEWAY_DB_PATH is not checked for disagreement:
// it is not security-sensitive, and an explicit path is an unambiguous
// override.
//
// Note that an empty DBPath is indistinguishable from unset, so the
// environment fills it; empty already means "use the default gateway.db", so
// this only changes which default applies.
func (c *Config) ApplyDBEnvDefaults() ([]string, error) {
	var warnings []string
	if c.Server.DBPath == "" {
		c.Server.DBPath = os.Getenv("GATEWAY_DB_PATH")
	}
	v := os.Getenv("GATEWAY_DB_HARDEN_READONLY_MAIN")
	if v == "" {
		return warnings, nil
	}
	b, err := parseBoolLoose(v)
	if err != nil {
		if c.Server.HardenReadOnlyMain != nil {
			// The explicit value wins, so this is not fatal, but the operator
			// clearly tried to use the variable and it was unusable.
			warnings = append(warnings, fmt.Sprintf(
				"ignoring invalid GATEWAY_DB_HARDEN_READONLY_MAIN %q: %v", v, err))
			return warnings, nil
		}
		return warnings, fmt.Errorf("invalid GATEWAY_DB_HARDEN_READONLY_MAIN %q: %w", v, err)
	}
	if c.Server.HardenReadOnlyMain != nil {
		// An explicit value (including false) wins over the environment. Warn
		// when the two disagree, since the operator set the variable expecting
		// it to take effect.
		if *c.Server.HardenReadOnlyMain != b {
			warnings = append(warnings, fmt.Sprintf(
				"ignoring GATEWAY_DB_HARDEN_READONLY_MAIN=%t: overridden by explicit harden_readonly_main=%t",
				b, *c.Server.HardenReadOnlyMain))
		}
		return warnings, nil
	}
	c.Server.HardenReadOnlyMain = &b
	return warnings, nil
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				return Config{}, fmt.Errorf("config file not found: %s", path)
			}
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
		var rawCfg map[string]any
		if _, err := toml.Decode(string(raw), &rawCfg); err == nil {
			if _, ok := rawCfg["upstream"]; ok {
				fmt.Println("WARN: [upstream] section is no longer supported; configure providers via [[providers]]")
			}
			if _, ok := rawCfg["api_keys"]; ok {
				fmt.Println("WARN: api_keys is no longer supported; use [[keys]]")
			}
		}
		if _, err := toml.Decode(string(raw), &cfg); err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", path, err)
		}
	}
	if v := os.Getenv("HOST"); v != "" {
		cfg.Server.Host = v
	}
	if v := os.Getenv("PORT"); v != "" {
		p, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid PORT %q: %w", v, err)
		}
		cfg.Server.Port = p
	}
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		cfg.LogLevel = v
	}
	if v := os.Getenv("GATEWAY_CORS_ORIGINS"); v != "" {
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		cfg.Server.CORSOrigins = out
	}
	if v := os.Getenv("GATEWAY_DB_PATH"); v != "" {
		cfg.Server.DBPath = v
	}
	if v := os.Getenv("GATEWAY_DB_HARDEN_READONLY_MAIN"); v != "" {
		b, err := parseBoolLoose(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid GATEWAY_DB_HARDEN_READONLY_MAIN %q: %w", v, err)
		}
		cfg.Server.HardenReadOnlyMain = &b
	}
	for i := range cfg.Providers {
		cfg.Providers[i].Authorization = expandEnv(cfg.Providers[i].Authorization)
		cfg.Providers[i].URL = expandEnv(cfg.Providers[i].URL)
		cfg.Providers[i].Proxy = expandEnv(cfg.Providers[i].Proxy)
		for j := range cfg.Providers[i].Models {
			switch v := cfg.Providers[i].Models[j].(type) {
			case string:
				// leave as-is
			case ModelConfig:
				v.URL = expandEnv(v.URL)
				v.Authorization = expandEnv(v.Authorization)
				cfg.Providers[i].Models[j] = v
			case *ModelConfig:
				if v != nil {
					cp := *v
					cp.URL = expandEnv(cp.URL)
					cp.Authorization = expandEnv(cp.Authorization)
					cfg.Providers[i].Models[j] = &cp
				}
			case map[string]any:
				cp := make(map[string]any, len(v))
				for k, val := range v {
					cp[k] = val
				}
				if u, ok := v["url"].(string); ok {
					cp["url"] = expandEnv(u)
				}
				if a, ok := v["authorization"].(string); ok {
					cp["authorization"] = expandEnv(a)
				}
				cfg.Providers[i].Models[j] = cp
			case map[string]string:
				if u, ok := v["url"]; ok {
					v["url"] = expandEnv(u)
				}
				if a, ok := v["authorization"]; ok {
					v["authorization"] = expandEnv(a)
				}
				cfg.Providers[i].Models[j] = v
			}
		}
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if c.Server.Host == "" {
		return fmt.Errorf("server host must not be empty")
	}
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("invalid server port: %d", c.Server.Port)
	}
	switch strings.ToLower(c.LogLevel) {
	case "", "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid log_level: %s", c.LogLevel)
	}
	if c.TimeoutMs < 1000 || c.TimeoutMs > 300000 {
		return fmt.Errorf("invalid timeout_ms: %d", c.TimeoutMs)
	}
	for i, p := range c.ModelPrefixes {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("model_prefixes[%d] must not be empty", i)
		}
		if p != strings.TrimSpace(p) {
			return fmt.Errorf("model_prefixes[%d] must not have surrounding whitespace", i)
		}
	}
	for k, v := range c.ModelMap {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("model_map key must not be empty")
		}
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("model_map value for %q must not be empty", k)
		}
		if k != strings.TrimSpace(k) || v != strings.TrimSpace(v) {
			return fmt.Errorf("model_map key/value must not have surrounding whitespace")
		}
	}
	seen := map[string]bool{}
	for i, p := range c.Providers {
		if p.ID == "" {
			return fmt.Errorf("providers[%d]: id is required", i)
		}
		if seen[p.ID] {
			return fmt.Errorf("duplicate provider id: %s", p.ID)
		}
		seen[p.ID] = true
		if p.URL == "" {
			return fmt.Errorf("providers[%d] (%s): url is required", i, p.ID)
		}
		u, err := url.ParseRequestURI(p.URL)
		if err != nil {
			return fmt.Errorf("providers[%d] (%s): invalid url: %w", i, p.ID, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("providers[%d] (%s): invalid url scheme: %s", i, p.ID, u.Scheme)
		}
		if u.Host == "" {
			return fmt.Errorf("providers[%d] (%s): invalid url: missing host", i, p.ID)
		}
		if p.APIType != "" {
			switch p.APIType {
			case ApiTypeChatCompletions, ApiTypeMessages, ApiTypeResponses, ApiTypeSystemone, ApiTypeEmbeddings, ApiTypeModerations:
			default:
				return fmt.Errorf("providers[%d] (%s): unknown api_type: %s", i, p.ID, p.APIType)
			}
		}
		apiType := p.APIType
		if apiType == "" {
			apiType = ApiTypeChatCompletions
		}
		for j, m := range p.Models {
			if s, ok := m.(string); ok && s != strings.TrimSpace(s) {
				return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
			}
			if mp, ok := m.(map[string]any); ok {
				if id, ok := mp["id"].(string); ok && id != strings.TrimSpace(id) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			}
			if ms, ok := m.(map[string]string); ok {
				if id, ok := ms["id"]; ok && id != strings.TrimSpace(id) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			}
			if mc, ok := m.(ModelConfig); ok {
				if mc.ID != strings.TrimSpace(mc.ID) || mc.Name != strings.TrimSpace(mc.Name) || mc.URL != strings.TrimSpace(mc.URL) || mc.Authorization != strings.TrimSpace(mc.Authorization) || string(mc.APIType) != strings.TrimSpace(string(mc.APIType)) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			}
			if pmc, ok := m.(*ModelConfig); ok && pmc != nil {
				if pmc.ID != strings.TrimSpace(pmc.ID) || pmc.Name != strings.TrimSpace(pmc.Name) || pmc.URL != strings.TrimSpace(pmc.URL) || pmc.Authorization != strings.TrimSpace(pmc.Authorization) || string(pmc.APIType) != strings.TrimSpace(string(pmc.APIType)) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			}
			if mp, ok := m.(map[string]any); ok {
				for _, key := range []string{"id", "name", "url", "authorization", "api_type"} {
					if v, ok := mp[key].(string); ok && v != strings.TrimSpace(v) {
						return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
					}
				}
			}
			if ms, ok := m.(map[string]string); ok {
				for _, key := range []string{"id", "name", "url", "authorization", "api_type"} {
					if v, ok := ms[key]; ok && v != strings.TrimSpace(v) {
						return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
					}
				}
			}
			id := ModelID(m)
			if id == "" {
				return fmt.Errorf("providers[%d] (%s): models[%d] must not be empty", i, p.ID, j)
			}
			mc := ToModelConfig(m)
			if mc.APIType != "" {
				switch mc.APIType {
				case ApiTypeChatCompletions, ApiTypeMessages, ApiTypeResponses, ApiTypeSystemone, ApiTypeEmbeddings, ApiTypeModerations:
				default:
					return fmt.Errorf("providers[%d] (%s): models[%d]: unknown api_type: %s", i, p.ID, j, mc.APIType)
				}
			}
			if mc.URL != "" {
				u, err := url.ParseRequestURI(mc.URL)
				if err != nil {
					return fmt.Errorf("providers[%d] (%s): models[%d]: invalid url: %w", i, p.ID, j, err)
				}
				if u.Scheme != "http" && u.Scheme != "https" {
					return fmt.Errorf("providers[%d] (%s): models[%d]: invalid url scheme: %s", i, p.ID, j, u.Scheme)
				}
			}
		}
		if apiType == ApiTypeChatCompletions {
			if len(p.Models) == 0 {
				return fmt.Errorf("providers[%d] (%s): chat provider must declare at least one model or \"*\"", i, p.ID)
			}
		}
	}

	// Reject duplicate model claims among chat-completion providers.
	modelOwners := map[string]string{}
	catchAllCount := 0
	for _, p := range c.Providers {
		apiType := p.APIType
		if apiType == "" {
			apiType = ApiTypeChatCompletions
		}
		if apiType != ApiTypeChatCompletions && apiType != ApiTypeSystemone {
			continue
		}
		for _, m := range p.Models {
			id := ModelID(m)
			if id == "*" {
				catchAllCount++
				if catchAllCount > 1 {
					return fmt.Errorf("multiple catch-all (\"*\") chat providers: %s", p.ID)
				}
				continue
			}
			if prev, ok := modelOwners[id]; ok {
				return fmt.Errorf("model %q claimed by multiple providers: %s, %s", id, prev, p.ID)
			}
			modelOwners[id] = p.ID
		}
	}
	return nil
}

func (c Config) HasAuth() bool {
	for _, kc := range c.Keys {
		if kc.Key != "" || kc.KeyHash != "" {
			return true
		}
	}
	return false
}

func (c Config) Timeout() time.Duration {
	return time.Duration(c.TimeoutMs) * time.Millisecond
}

var envVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// parseBoolLoose parses a boolean environment value, accepting the common
// operator spellings that strconv.ParseBool rejects ("yes", "on", "enabled",
// "no", "off", "disabled"). It returns an error for anything else so a typo is
// reported instead of silently disabling a security setting.
func parseBoolLoose(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "on", "enabled", "enable":
		return true, nil
	case "no", "off", "disabled", "disable":
		return false, nil
	}
	return strconv.ParseBool(strings.TrimSpace(s))
}

func expandEnv(s string) string {
	return envVar.ReplaceAllStringFunc(s, func(m string) string {
		var key string
		if strings.HasPrefix(m, "${") {
			key = m[2 : len(m)-1]
		} else {
			key = m[1:]
		}
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return m
	})
}
