package middleware

import (
	"net/http"
	"strings"
)

// corsPolicy is the parsed form of an allowed-origins list, shared by CORS and
// CORSMode so the logged mode can never diverge from enforcement.
type corsPolicy struct {
	allowAll bool
	origins  map[string]bool
}

func parseCORS(allowed []string) corsPolicy {
	p := corsPolicy{origins: map[string]bool{}}
	for _, o := range allowed {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			p.allowAll = true
			continue
		}
		p.origins[o] = true
	}
	return p
}

// CORS returns middleware that applies Cross-Origin Resource Sharing headers
// for the given allowed origins. An explicit "*" entry allows any origin; an
// empty list (or one containing only empty/whitespace entries) disables
// cross-origin access entirely, which is the safe default for a gateway.
//
// NOTE: This is a breaking change from earlier builds where an empty list
// implicitly allowed any origin. Set cors_origins = ["*"] to restore the old
// allow-any behavior.
func CORS(allowed []string) func(http.Handler) http.Handler {
	policy := parseCORS(allowed)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			allowedOrigin := ""
			if origin != "" {
				if policy.allowAll {
					allowedOrigin = origin
				} else if policy.origins[origin] {
					allowedOrigin = origin
				}
			}
			if allowedOrigin != "" {
				w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
				// Credentials are only safe with an explicit origin allowlist;
				// never combine credentialed access with allow-all mode.
				if !policy.allowAll {
					w.Header().Set("Access-Control-Allow-Credentials", "true")
				}
				w.Header().Add("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				if allowedOrigin != "" {
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
					w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key, X-CSRF-Token, X-Request-Id")
					w.Header().Set("Access-Control-Max-Age", "86400")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CORSMode describes the effective CORS posture for a given origin list, for
// use in startup logging so operators can see which mode is active.
func CORSMode(allowed []string) string {
	policy := parseCORS(allowed)
	switch {
	case policy.allowAll:
		return "allow-all"
	case len(policy.origins) == 0:
		return "disabled"
	default:
		return "allowlist"
	}
}
