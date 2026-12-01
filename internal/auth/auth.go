package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"github.com/devstroop/ai-gateway/internal/admin"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/devstroop/ai-gateway/internal/config"
)

type Identity struct {
	Name       string
	Role       string
	Owner      string
	Downstream string
}

type ctxKey string

const identityKey ctxKey = "identity"

func FromContext(ctx context.Context) (Identity, bool) {
	v, ok := ctx.Value(identityKey).(Identity)
	return v, ok
}

func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityKey, id)
}

func Middleware(shared *atomic.Pointer[config.Config], fallback config.Config, store *admin.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cfg := fallback
			if shared != nil {
				if p := shared.Load(); p != nil {
					cfg = *p
				}
			}
			if r.URL.Path == "/health" || r.URL.Path == "/ready" || r.URL.Path == "/metrics" {
				next.ServeHTTP(w, r)
				return
			}
			// Public admin auth endpoints do not require an API key.
			normPath := strings.TrimRight(r.URL.Path, "/")
			isPublicAdmin := normPath == "/api/admin/setup/status" || normPath == "/api/admin/setup" ||
				normPath == "/api/admin/auth/login" || normPath == "/api/admin/auth/session"
			if r.URL.Path == "/api/admin" || strings.HasPrefix(r.URL.Path, "/api/admin/") {
				if store == nil {
					writeAuthError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
					return
				}
				if isPublicAdmin {
					next.ServeHTTP(w, r)
					return
				}
				c, err := r.Cookie("gw_admin_session")
				if err != nil {
					writeAuthError(w, http.StatusUnauthorized, "missing_session", "Admin login required")
					return
				}
				sess, ok := store.GetSession(c.Value)
				if !ok {
					writeAuthError(w, http.StatusUnauthorized, "invalid_session", "Session expired")
					return
				}
				u, ok, err := store.GetUser(sess.Username)
				if err != nil {
					writeAuthError(w, http.StatusInternalServerError, "storage_error", "Failed to verify session")
					return
				}
				if !ok || u.Role != "admin" {
					writeAuthError(w, http.StatusForbidden, "forbidden", "Admin role required")
					return
				}
				// CSRF check for unsafe methods.
				if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
					supplied := r.Header.Get("X-CSRF-Token")
					if supplied == "" || sess.CSRFToken == "" || subtle.ConstantTimeCompare([]byte(supplied), []byte(sess.CSRFToken)) != 1 {
						writeAuthError(w, http.StatusForbidden, "csrf", "Invalid CSRF token")
						return
					}
				}
				id := Identity{Name: sess.Username, Role: u.Role, Owner: sess.Username, Downstream: "session:" + sess.Username}
				ctx := WithIdentity(r.Context(), id)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			storeHasKeys := false
			if store != nil {
				storeHasKeys = store.HasApiKeys()
			}
			if !cfg.HasAuth() && !storeHasKeys {
				next.ServeHTTP(w, r)
				return
			}
			token := extractToken(r)
			if token == "" {
				writeAuthError(w, http.StatusUnauthorized, "missing_api_key", "Missing API key")
				return
			}
			id, ok, err := validate(cfg, store, token)
			if err != nil {
				writeAuthError(w, http.StatusInternalServerError, "auth_backend_error", "Authentication backend unavailable")
				return
			}
			if !ok {
				writeAuthError(w, http.StatusUnauthorized, "invalid_api_key", "Invalid API key")
				return
			}
			ctx := context.WithValue(r.Context(), identityKey, id)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func extractToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		parts := strings.SplitN(h, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			return strings.TrimSpace(parts[1])
		}
	}
	if h := r.Header.Get("X-API-Key"); h != "" {
		return strings.TrimSpace(h)
	}
	return ""
}

func validate(cfg config.Config, store *admin.Store, token string) (Identity, bool, error) {
	sum := sha256.Sum256([]byte(token))
	hexsum := "sha256:" + hex.EncodeToString(sum[:])
	for _, kc := range cfg.Keys {
		role := kc.Role
		if role == "" {
			role = "user"
		}
		name := kc.Name
		if name == "" {
			name = "key"
		}
		owner := kc.Owner
		if owner == "" {
			owner = name
		}
		if kc.Key != "" && token != "" && subtle.ConstantTimeCompare([]byte(kc.Key), []byte(token)) == 1 {
			return Identity{Name: name, Role: role, Owner: owner, Downstream: "key:" + name}, true, nil
		}
		if kc.KeyHash != "" && token != "" && subtle.ConstantTimeCompare([]byte(kc.KeyHash), []byte(hexsum)) == 1 {
			return Identity{Name: name, Role: role, Owner: owner, Downstream: "key:" + name}, true, nil
		}
	}
	if store != nil && token != "" {
		kc, ok, err := store.GetAdminApiKeyByHash(hexsum)
		if err != nil {
			slog.Default().Warn("admin api key lookup failed", "error", err)
			return Identity{}, false, err
		}
		if ok && kc.KeyHash != "" && subtle.ConstantTimeCompare([]byte(kc.KeyHash), []byte(hexsum)) == 1 {
			role := kc.Role
			if role == "" {
				role = "user"
			}
			owner := kc.Owner
			if owner == "" {
				owner = kc.Name
			}
			return Identity{Name: kc.Name, Role: role, Owner: owner, Downstream: "key:" + kc.Name}, true, nil
		}
	}
	return Identity{}, false, nil
}

func writeAuthError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    "authentication_error",
			"code":    code,
		},
	})
}
