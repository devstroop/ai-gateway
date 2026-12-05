package config

import (
	"fmt"
	"net/url"
	"strings"
)

// ValidateProviders validates a set of providers as a whole, mirroring the
// invariants previously enforced at config load time. It checks required fields,
// URL validity, API types, duplicate provider ids, and duplicate model claims
// among chat-completion providers.
func ValidateProviders(providers []ProviderConfig) error {
	seen := map[string]bool{}
	for i, p := range providers {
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
			switch v := m.(type) {
			case string:
				if v != strings.TrimSpace(v) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			case ModelConfig:
				if v.ID != strings.TrimSpace(v.ID) || v.Name != strings.TrimSpace(v.Name) || v.URL != strings.TrimSpace(v.URL) || v.Authorization != strings.TrimSpace(v.Authorization) || string(v.APIType) != strings.TrimSpace(string(v.APIType)) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			case *ModelConfig:
				if v != nil && (v.ID != strings.TrimSpace(v.ID) || v.Name != strings.TrimSpace(v.Name) || v.URL != strings.TrimSpace(v.URL) || v.Authorization != strings.TrimSpace(v.Authorization) || string(v.APIType) != strings.TrimSpace(string(v.APIType))) {
					return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
				}
			case map[string]any:
				for _, key := range []string{"id", "name", "url", "authorization", "api_type"} {
					if val, ok := v[key].(string); ok && val != strings.TrimSpace(val) {
						return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
					}
				}
			case map[string]string:
				for _, key := range []string{"id", "name", "url", "authorization", "api_type"} {
					if val, ok := v[key]; ok && val != strings.TrimSpace(val) {
						return fmt.Errorf("providers[%d] (%s): models[%d] must not have surrounding whitespace", i, p.ID, j)
					}
				}
			}
			mc := ToModelConfig(m)
			if mc.ID == "" {
				return fmt.Errorf("providers[%d] (%s): models[%d] must not be empty", i, p.ID, j)
			}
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
	for _, p := range providers {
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
