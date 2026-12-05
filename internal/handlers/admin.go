package handlers

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devstroop/ai-gateway/internal/admin"
	"github.com/devstroop/ai-gateway/internal/config"
	"github.com/devstroop/ai-gateway/internal/storage"
)

func CloneConfig(cfg config.Config) config.Config {
	keys := make([]config.KeyConfig, len(cfg.Keys))
	copy(keys, cfg.Keys)
	cfg.Keys = keys
	if cfg.ModelMap != nil {
		mm := make(map[string]string, len(cfg.ModelMap))
		for k, v := range cfg.ModelMap {
			mm[k] = v
		}
		cfg.ModelMap = mm
	}
	if cfg.ModelPrefixes != nil {
		mp := make([]string, len(cfg.ModelPrefixes))
		copy(mp, cfg.ModelPrefixes)
		cfg.ModelPrefixes = mp
	}
	return cfg
}

type AdminHandlers struct {
	Store     *admin.Store
	Runtime   *storage.RuntimeSettings
	Cfg       config.Config
	SharedCfg *atomic.Pointer[config.Config]
	Logger    *slog.Logger
	mu        sync.RWMutex
}

func NewAdminHandlers(store *admin.Store, runtime *storage.RuntimeSettings, cfg config.Config, sharedCfg *atomic.Pointer[config.Config], logger *slog.Logger) *AdminHandlers {
	if logger == nil {
		logger = slog.Default()
	}
	if sharedCfg == nil {
		sharedCfg = new(atomic.Pointer[config.Config])
	}
	if sharedCfg.Load() == nil {
		c := CloneConfig(cfg)
		sharedCfg.Store(&c)
	}
	return &AdminHandlers{Store: store, Runtime: runtime, Cfg: cfg, SharedCfg: sharedCfg, Logger: logger}
}

func (h *AdminHandlers) Login(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !validRequestOrigin(r) {
		writeError(w, http.StatusForbidden, "invalid_origin", "Invalid request origin")
		return
	}
	if !allowRateLimit(clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	sess, u, err := h.Store.AuthenticateAndCreateSession(req.Username, req.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Invalid username or password")
		return
	}
	_ = u
	http.SetCookie(w, &http.Cookie{
		Name:     "gw_admin_session",
		Value:    sess.ID,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"csrf_token": sess.CSRFToken,
		"username":   u.Username,
		"role":       u.Role,
	})
}

func (h *AdminHandlers) Session(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	c, err := r.Cookie("gw_admin_session")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Not logged in")
		return
	}
	sess, ok := h.Store.GetSession(c.Value)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Session expired")
		return
	}
	u, ok, err := h.Store.GetUser(sess.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", "Failed to verify session")
		return
	}
	if !ok {
		h.Store.DeleteSession(c.Value)
		writeError(w, http.StatusUnauthorized, "unauthorized", "User not found")
		return
	}
	if u.Role != "admin" {
		writeError(w, http.StatusForbidden, "forbidden", "Admin role required")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"username":   sess.Username,
		"role":       u.Role,
		"csrf_token": sess.CSRFToken,
	})
}

func (h *AdminHandlers) Logout(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !validRequestOrigin(r) {
		writeError(w, http.StatusForbidden, "invalid_origin", "Invalid request origin")
		return
	}
	if c, err := r.Cookie("gw_admin_session"); err == nil {
		if sess, ok := h.Store.GetSession(c.Value); ok {
			supplied := r.Header.Get("X-CSRF-Token")
			if supplied == "" || sess.CSRFToken == "" || subtle.ConstantTimeCompare([]byte(supplied), []byte(sess.CSRFToken)) != 1 {
				writeError(w, http.StatusForbidden, "csrf", "Invalid CSRF token")
				return
			}
		}
		h.Store.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "gw_admin_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

func (h *AdminHandlers) SetupStatus(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"setup_required": !h.Store.SetupComplete(),
	})
}

func (h *AdminHandlers) Setup(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !validRequestOrigin(r) {
		writeError(w, http.StatusForbidden, "invalid_origin", "Invalid request origin")
		return
	}
	if !allowRateLimit(clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	sess, err := h.Store.SetupAdminSession(req.Username, req.Password)
	if err != nil {
		if errors.Is(err, admin.ErrSetupComplete) {
			writeError(w, http.StatusConflict, "setup_complete", "Setup already completed")
		} else {
			writeError(w, http.StatusBadRequest, "setup_failed", err.Error())
		}
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "gw_admin_session", Value: sess.ID, Path: "/", HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode})
	h.Store.RecordAudit(req.Username, "setup", "admin")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"csrf_token": sess.CSRFToken})
}

func (h *AdminHandlers) ListUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	users, err := h.Store.ListUsersWithError()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		out = append(out, map[string]any{"username": u.Username, "role": u.Role})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"users": out})
}

func (h *AdminHandlers) ListSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	sessions := h.Store.ListSessions()
	out := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		masked := s.ID
		if len(masked) > 8 {
			masked = masked[:4] + "…" + masked[len(masked)-4:]
		} else if masked != "" {
			masked = "…"
		}
		out = append(out, map[string]any{
			"id":         masked,
			"username":   s.Username,
			"expires_at": s.ExpiresAt,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"sessions": out})
}

func (h *AdminHandlers) GetConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	h.mu.RLock()
	defaultModel := h.Cfg.DefaultModel
	timeoutMs := h.Cfg.TimeoutMs
	h.mu.RUnlock()

	dbProviders, err := h.Store.GetProvidersAsConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		return
	}
	out := make([]map[string]any, 0, len(dbProviders))
	for _, p := range dbProviders {
		name := p.Name
		if name == "" {
			name = p.ID
		}
		out = append(out, map[string]any{
			"id":                p.ID,
			"name":              name,
			"vendor":            p.Vendor,
			"api_type":          p.APIType,
			"models":            config.RedactModels(p.Models),
			"url":               config.RedactURL(p.URL),
			"proxy":             config.RedactURL(p.Proxy),
			"has_authorization": p.Authorization != "",
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"default_model": defaultModel,
		"timeout_ms":    timeoutMs,
		"providers":     out,
	})
}

func (h *AdminHandlers) ListLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"logs": h.Store.RecentLogs()})
}

func (h *AdminHandlers) GetUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"usage": h.Store.UsageStats()})
}

func (h *AdminHandlers) ListAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"audit": h.Store.RecentAudit()})
}

func (h *AdminHandlers) ListModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	models, err := h.Store.ListCustomModelsWithError()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	out := make([]map[string]any, 0, len(models))
	for _, m := range models {
		out = append(out, map[string]any{
			"id":       m.ID,
			"name":     m.Name,
			"api_type": m.APIType,
			"url":      config.RedactURL(m.URL),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"models": out})
}

func (h *AdminHandlers) CreateModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	var req struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		Family           string   `json:"family"`
		Providers        []string `json:"providers"`
		APIType          string   `json:"api_type"`
		URL              string   `json:"url"`
		ContextWindow    int      `json:"context_window"`
		MaxTokens        int      `json:"max_tokens"`
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.ID) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.APIType != "" {
		switch req.APIType {
		case "chat-completions", "messages", "responses", "systemone", "embeddings", "moderations":
		default:
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid api_type")
			return
		}
	}
	if req.URL != "" && !validateFetchURL(req.URL) {
		writeError(w, http.StatusBadRequest, "invalid_url", "URL must use http or https with a valid host")
		return
	}
	model := storage.AdminModel{
		ID:               req.ID,
		Name:             req.Name,
		Family:           req.Family,
		Providers:        req.Providers,
		APIType:          req.APIType,
		URL:              req.URL,
		ContextWindow:    req.ContextWindow,
		MaxTokens:        req.MaxTokens,
		InputModalities:  req.InputModalities,
		OutputModalities: req.OutputModalities,
	}
	// Best-effort: fetch upstream metadata if name not provided.
	if model.Name == "" {
		dbProviders, err := h.Store.GetProvidersAsConfig()
		if err != nil {
			if h.Logger != nil {
				h.Logger.Warn("failed to list providers for metadata fetch", "error", err)
			}
		} else {
			var prov config.ProviderConfig
			found := false
			for _, p := range dbProviders {
				for _, m := range p.Models {
					if config.ModelID(m) == "*" {
						prov = p
						found = true
						break
					}
				}
				if found {
					break
				}
			}
			if found {
				if meta, ok := fetchUpstreamModelMeta(r.Context(), prov, req.ID); ok {
					if model.Name == "" {
						model.Name = meta.Name
					}
					if model.Family == "" {
						model.Family = meta.Family
					}
					// (upstream metadata does not provide api_type or url)
					if model.ContextWindow == 0 {
						model.ContextWindow = meta.ContextWindow
					}
					if model.MaxTokens == 0 {
						model.MaxTokens = meta.MaxTokens
					}
				}
			}
		}
	}
	if err := h.Store.CreateCustomModel(model); err != nil {
		writeError(w, http.StatusBadRequest, "create_failed", err.Error())
		return
	}
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "create_model", req.ID)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID})
}

func (h *AdminHandlers) DeleteModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only DELETE is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	if err := h.Store.DeleteCustomModel(id); err != nil {
		writeError(w, http.StatusBadRequest, "delete_failed", err.Error())
		return
	}
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "delete_model", id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *AdminHandlers) ListApiKeys(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	h.mu.RLock()
	cfgKeys := make([]config.KeyConfig, len(h.Cfg.Keys))
	copy(cfgKeys, h.Cfg.Keys)
	h.mu.RUnlock()
	out := make([]map[string]any, 0)
	seen := map[string]bool{}
	for _, k := range cfgKeys {
		if seen[k.Name] {
			continue
		}
		seen[k.Name] = true
		out = append(out, map[string]any{"name": k.Name, "role": k.Role, "owner": k.Owner})
	}
	dbKeys, err := h.Store.ListApiKeysWithError()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	for _, k := range dbKeys {
		if seen[k.Name] {
			continue
		}
		seen[k.Name] = true
		out = append(out, map[string]any{"name": k.Name, "role": k.Role, "owner": k.Owner})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": out})
}

func (h *AdminHandlers) CreateApiKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	var req struct {
		Name  string `json:"name"`
		Role  string `json:"role"`
		Owner string `json:"owner"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	h.mu.RLock()
	cfgKeys := make([]config.KeyConfig, len(h.Cfg.Keys))
	copy(cfgKeys, h.Cfg.Keys)
	h.mu.RUnlock()
	for _, k := range cfgKeys {
		if k.Name == req.Name {
			writeError(w, http.StatusConflict, "conflict", "api key name already exists")
			return
		}
	}
	dbKeys, err := h.Store.ListApiKeysWithError()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	for _, k := range dbKeys {
		if k.Name == req.Name {
			writeError(w, http.StatusConflict, "conflict", "api key name already exists")
			return
		}
	}
	secret, err := h.Store.CreateApiKey(req.Name, req.Role, req.Owner)
	if err != nil {
		writeError(w, http.StatusBadRequest, "create_failed", err.Error())
		return
	}
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "create_api_key", req.Name)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"name": req.Name, "secret": secret})
}

func (h *AdminHandlers) DeleteApiKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only DELETE is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if err := h.Store.DeleteApiKey(name); err != nil {
		writeError(w, http.StatusBadRequest, "delete_failed", err.Error())
		return
	}
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "delete_api_key", name)
	w.WriteHeader(http.StatusNoContent)
}

func (h *AdminHandlers) ListProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	dbProviders, err := h.Store.ListProviders()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		return
	}
	out := make([]map[string]any, 0, len(dbProviders))
	for _, p := range dbProviders {
		var pc config.ProviderConfig
		if err := json.Unmarshal([]byte(p.Data), &pc); err != nil {
			continue
		}
		if pc.ID == "" {
			pc.ID = p.ID
		}
		name := pc.Name
		if name == "" {
			name = pc.ID
		}
		out = append(out, map[string]any{
			"id":                pc.ID,
			"name":              name,
			"vendor":            pc.Vendor,
			"api_type":          pc.APIType,
			"models":            config.RedactModels(pc.Models),
			"url":               config.RedactURL(pc.URL),
			"proxy":             config.RedactURL(pc.Proxy),
			"has_authorization": pc.Authorization != "",
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"providers": out})
}

func (h *AdminHandlers) CreateProvider(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	var p config.ProviderConfig
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	if p.ID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	if p.URL != "" && !validateProviderURL(p.URL) {
		writeError(w, http.StatusBadRequest, "invalid_url", "URL must use http or https with a valid host")
		return
	}
	if p.Proxy != "" && !validateProviderURL(p.Proxy) {
		writeError(w, http.StatusBadRequest, "invalid_proxy", "Proxy must use http or https with a valid host")
		return
	}
	if !validateModelURLs(p.Models) {
		writeError(w, http.StatusBadRequest, "invalid_model_url", "Model URL must use http or https with a valid host")
		return
	}
	if p.ID == "" {
		writeError(w, http.StatusBadRequest, "invalid_provider", "id is required")
		return
	}
	if p.URL == "" {
		writeError(w, http.StatusBadRequest, "invalid_provider", "url is required")
		return
	}
	if p.APIType != "" {
		switch p.APIType {
		case config.ApiTypeChatCompletions, config.ApiTypeMessages, config.ApiTypeResponses, config.ApiTypeSystemone, config.ApiTypeEmbeddings, config.ApiTypeModerations:
		default:
			writeError(w, http.StatusBadRequest, "invalid_provider", "unknown api_type")
			return
		}
	}
	// Duplicate check.
	if _, found, err := h.Store.GetProvider(p.ID); err == nil && found {
		writeError(w, http.StatusConflict, "conflict", "provider id already exists")
		return
	}
	// Cross-provider validation against the current DB provider set.
	existingProviders, err := h.Store.GetProvidersAsConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		return
	}
	candidateProviders := append([]config.ProviderConfig{}, existingProviders...)
	candidateProviders = append(candidateProviders, p)
	if err := config.ValidateProviders(candidateProviders); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	// Non-fatal warning when the new provider claims a model already served by
	// another provider; selection then resolves by provider ID order.
	if overlapping := overlappingModelClaims(p, existingProviders); len(overlapping) > 0 && h.Logger != nil {
		h.Logger.Warn("provider claims models already served by another provider; selection resolves by provider ID order", "provider", p.ID, "models", overlapping)
	}
	data, err := p.MarshalForStorage()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to marshal provider")
		return
	}
	if err := h.Store.CreateProvider(p.ID, string(data)); err != nil {
		// Prefer an existence check over fragile error-string matching.
		if _, found, gerr := h.Store.GetProvider(p.ID); gerr == nil && found {
			writeError(w, http.StatusConflict, "conflict", "provider id already exists")
		} else {
			lower := strings.ToLower(err.Error())
			if strings.Contains(lower, "already exists") ||
				strings.Contains(lower, "unique") ||
				strings.Contains(lower, "primary key") ||
				strings.Contains(lower, "constraint") {
				writeError(w, http.StatusConflict, "conflict", "provider id already exists")
			} else {
				writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
			}
		}
		return
	}
	invalidateUpstreamCache()
	h.mu.Lock()
	if h.SharedCfg != nil {
		c := CloneConfig(h.Cfg)
		h.SharedCfg.Store(&c)
	}
	h.mu.Unlock()
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "create_provider", p.ID)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": p.ID})
}

func (h *AdminHandlers) UpdateProvider(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only PUT is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	var req struct {
		Name          string         `json:"name"`
		Vendor        string         `json:"vendor"`
		APIType       config.ApiType `json:"api_type"`
		Models        []any          `json:"models"`
		URL           *string        `json:"url"`
		Proxy         *string        `json:"proxy"`
		Authorization *string        `json:"authorization"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	if req.URL != nil && *req.URL != "" && !validateProviderURL(*req.URL) {
		writeError(w, http.StatusBadRequest, "invalid_url", "URL must use http or https with a valid host")
		return
	}
	if req.Proxy != nil && *req.Proxy != "" && !validateProviderURL(*req.Proxy) {
		writeError(w, http.StatusBadRequest, "invalid_proxy", "Proxy must use http or https with a valid host")
		return
	}
	if req.Models != nil && !validateModelURLs(req.Models) {
		writeError(w, http.StatusBadRequest, "invalid_model_url", "Model URL must use http or https with a valid host")
		return
	}

	// Get existing provider from DB
	existingProvider, found, err := h.Store.GetProvider(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "provider not found")
		return
	}
	var existing config.ProviderConfig
	if err := json.Unmarshal([]byte(existingProvider.Data), &existing); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to parse existing provider")
		return
	}

	p := config.ProviderConfig{ID: id}
	p.Name = existing.Name
	p.Vendor = existing.Vendor
	p.APIType = existing.APIType
	p.Models = existing.Models
	p.URL = existing.URL
	p.Proxy = existing.Proxy
	p.Authorization = existing.Authorization

	if req.Name != "" {
		p.Name = req.Name
	}
	if req.Vendor != "" {
		p.Vendor = req.Vendor
	}
	if req.APIType != "" {
		p.APIType = req.APIType
	}
	if req.Models != nil {
		p.Models = req.Models
	}
	if req.URL != nil {
		p.URL = *req.URL
	}
	if req.Proxy != nil {
		p.Proxy = *req.Proxy
	}
	if req.Authorization != nil {
		p.Authorization = *req.Authorization
	}

	if p.URL != "" && !validateProviderURL(p.URL) {
		writeError(w, http.StatusBadRequest, "invalid_url", "URL must use http or https with a valid host")
		return
	}
	existingProviders, err := h.Store.GetProvidersAsConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		return
	}
	candidateProviders := append([]config.ProviderConfig{}, existingProviders...)
	foundTmp := false
	for i, cp := range candidateProviders {
		if cp.ID == id {
			candidateProviders[i] = p
			foundTmp = true
			break
		}
	}
	if !foundTmp {
		candidateProviders = append(candidateProviders, p)
	}
	if err := config.ValidateProviders(candidateProviders); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	if overlapping := overlappingModelClaimsExcluding(p, existingProviders, id); len(overlapping) > 0 && h.Logger != nil {
		h.Logger.Warn("provider claims models already served by another provider; selection resolves by provider ID order", "provider", p.ID, "models", overlapping)
	}
	data, err := p.MarshalForStorage()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to marshal provider")
		return
	}
	if err := h.Store.UpdateProvider(id, string(data)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "provider not found")
		} else {
			writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		}
		return
	}
	invalidateUpstreamCache()
	h.mu.Lock()
	if h.SharedCfg != nil {
		c := CloneConfig(h.Cfg)
		h.SharedCfg.Store(&c)
	}
	h.mu.Unlock()
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "update_provider", id)
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": p.ID})
}

func (h *AdminHandlers) DeleteProvider(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only DELETE is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	if err := h.Store.DeleteProvider(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "provider not found")
		} else {
			writeError(w, http.StatusInternalServerError, "storage_error", err.Error())
		}
		return
	}
	invalidateUpstreamCache()
	h.mu.Lock()
	if h.SharedCfg != nil {
		c := CloneConfig(h.Cfg)
		h.SharedCfg.Store(&c)
	}
	h.mu.Unlock()
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "delete_provider", id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *AdminHandlers) CreateUser(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	if err := h.Store.CreateUser(req.Username, req.Password, req.Role); err != nil {
		writeError(w, http.StatusBadRequest, "create_failed", err.Error())
		return
	}
	h.Store.RecordAudit(actorFromRequest(h.Store, r), "create_user", req.Username)
	w.WriteHeader(http.StatusCreated)
}

func adminSessionFromRequest(store *admin.Store, r *http.Request) (admin.Session, bool) {
	if store == nil {
		return admin.Session{}, false
	}
	c, err := r.Cookie("gw_admin_session")
	if err != nil {
		return admin.Session{}, false
	}
	return store.GetSession(c.Value)
}

func actorFromRequest(store *admin.Store, r *http.Request) string {
	if sess, ok := adminSessionFromRequest(store, r); ok && sess.Username != "" {
		return sess.Username
	}
	return "admin"
}

func requireAdmin(store *admin.Store, w http.ResponseWriter, r *http.Request) bool {
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return false
	}
	if !validRequestOrigin(r) {
		writeError(w, http.StatusForbidden, "invalid_origin", "Invalid request origin")
		return false
	}
	sess, ok := adminSessionFromRequest(store, r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Admin login required")
		return false
	}
	u, ok, err := store.GetUser(sess.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", "Failed to verify session")
		return false
	}
	if !ok || u.Role != "admin" {
		writeError(w, http.StatusForbidden, "forbidden", "Admin role required")
		return false
	}
	// CSRF check for state-changing methods
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		supplied := r.Header.Get("X-CSRF-Token")
		if supplied == "" || sess.CSRFToken == "" || subtle.ConstantTimeCompare([]byte(supplied), []byte(sess.CSRFToken)) != 1 {
			writeError(w, http.StatusForbidden, "csrf", "Invalid CSRF token")
			return false
		}
	}
	return true
}

func (h *AdminHandlers) RequireAdmin(w http.ResponseWriter, r *http.Request) bool {
	return requireAdmin(h.Store, w, r)
}

type rateBucket struct {
	count int
	reset time.Time
}

var (
	rateMu      sync.Mutex
	rateBuckets sync.Map
)

func allowRateLimit(ip string) bool {
	now := time.Now()
	rateMu.Lock()
	defer rateMu.Unlock()
	// Evict expired buckets to bound memory.
	rateBuckets.Range(func(key, value any) bool {
		if b, ok := value.(*rateBucket); ok && now.After(b.reset) {
			rateBuckets.Delete(key)
		}
		return true
	})
	v, _ := rateBuckets.Load(ip)
	b, _ := v.(*rateBucket)
	if b == nil || now.After(b.reset) {
		b = &rateBucket{count: 0, reset: now.Add(5 * time.Minute)}
		rateBuckets.Store(ip, b)
	}
	if b.count >= 5 {
		return false
	}
	b.count++
	return true
}

func clientIP(r *http.Request) string {
	if trustProxy() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				ip := strings.TrimSpace(parts[i])
				if ip != "" && net.ParseIP(ip) != nil {
					return ip
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" && net.ParseIP(xri) != nil {
			return xri
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *AdminHandlers) GetRuntime(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	if h.Runtime == nil {
		writeError(w, http.StatusNotImplemented, "not_configured", "Runtime storage not configured")
		return
	}
	dm, found, err := h.Runtime.Get("default_model")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", "Failed to read runtime settings")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"default_model": dm,
		"found":         found,
	})
}

func (h *AdminHandlers) PutRuntime(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	if h.Runtime == nil {
		writeError(w, http.StatusNotImplemented, "not_configured", "Runtime storage not configured")
		return
	}
	var req struct {
		DefaultModel string `json:"default_model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	if req.DefaultModel == "" {
		if err := h.Runtime.Delete("default_model"); err != nil {
			writeError(w, http.StatusInternalServerError, "storage_error", "Failed to store")
			return
		}
	} else {
		if err := h.Runtime.Set("default_model", req.DefaultModel); err != nil {
			writeError(w, http.StatusInternalServerError, "storage_error", "Failed to store")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AdminHandlers) DeleteRuntime(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	if h.Runtime == nil {
		writeError(w, http.StatusNotImplemented, "not_configured", "Runtime storage not configured")
		return
	}
	if err := h.Runtime.Delete("default_model"); err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", "Failed to delete runtime setting")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AdminHandlers) FetchProviderModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only POST is supported")
		return
	}
	if !requireAdmin(h.Store, w, r) {
		return
	}
	var req struct {
		URL           string `json:"url"`
		Authorization string `json:"authorization"`
		Proxy         string `json:"proxy"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON")
		return
	}
	if !validateFetchURL(req.URL) {
		writeError(w, http.StatusBadRequest, "invalid_url", "URL must use http or https with a valid host")
		return
	}
	if req.Proxy != "" && !validateFetchURL(req.Proxy) {
		writeError(w, http.StatusBadRequest, "invalid_proxy", "Proxy must use http or https with a valid host")
		return
	}
	p := config.ProviderConfig{ID: "preview", URL: req.URL, Authorization: req.Authorization, Proxy: req.Proxy, Models: []any{"*"}}
	models := fetchUpstreamModels(r.Context(), p, nil)
	if models == nil {
		models = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
}

func trustProxy() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("GATEWAY_TRUST_PROXY")))
	return v == "1" || v == "true" || v == "yes"
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !trustProxy() {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// overlappingModelClaims returns model IDs in p that are also claimed by another
// provider in existing.
func overlappingModelClaims(p config.ProviderConfig, existing []config.ProviderConfig) []string {
	return overlappingModelClaimsExcluding(p, existing, "")
}

func overlappingModelClaimsExcluding(p config.ProviderConfig, existing []config.ProviderConfig, excludeID string) []string {
	claimed := map[string]bool{}
	existingCatchAll := false
	for _, ep := range existing {
		if excludeID != "" && ep.ID == excludeID {
			continue
		}
		for _, m := range ep.Models {
			id := config.ModelID(m)
			if id == "*" {
				existingCatchAll = true
				continue
			}
			if id != "" {
				claimed[id] = true
			}
		}
	}
	pHasCatchAll := false
	for _, m := range p.Models {
		if config.ModelID(m) == "*" {
			pHasCatchAll = true
		}
	}

	seen := map[string]bool{}
	var out []string
	hasOther := false
	for _, ep := range existing {
		if excludeID != "" && ep.ID == excludeID {
			continue
		}
		hasOther = true
		break
	}
	// A catch-all overlaps everything; report a single '*' entry.
	if pHasCatchAll && hasOther {
		out = append(out, "*")
		seen["*"] = true
		return out
	}
	for _, m := range p.Models {
		id := config.ModelID(m)
		if id == "" || id == "*" {
			continue
		}
		if (claimed[id] || existingCatchAll) && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// sortedProvidersByID returns a stable copy of providers sorted by ID, so
// duplicate-model tie-breaking is deterministic regardless of caller order.
func sortedProvidersByID(providers []config.ProviderConfig) []config.ProviderConfig {
	out := append([]config.ProviderConfig(nil), providers...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func validateModelURLs(models []any) bool {
	for _, m := range models {
		var u string
		switch v := m.(type) {
		case config.ModelConfig:
			u = v.URL
		case map[string]any:
			if val, ok := v["url"].(string); ok {
				u = val
			}
		case map[string]string:
			u = v["url"]
		case *config.ModelConfig:
			if v != nil {
				u = v.URL
			}
		default:
			// Generic fallback: round-trip through JSON to extract a url field.
			if b, err := json.Marshal(v); err == nil {
				var mm map[string]any
				if json.Unmarshal(b, &mm) == nil {
					if val, ok := mm["url"].(string); ok {
						u = val
					}
				}
			}
		}
		if u != "" && !validateFetchURL(u) {
			return false
		}
	}
	return true
}

func validateProviderURL(raw string) bool {
	u, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return false
	}
	if u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" {
		return false
	}
	return true
}

func validateFetchURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	ips := []net.IP{}
	if ip := net.ParseIP(host); ip != nil {
		ips = append(ips, ip)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resolver := &net.Resolver{PreferGo: true}
		resolved, err := resolver.LookupIP(ctx, "ip", host)
		if err != nil || len(resolved) == 0 {
			return false
		}
		ips = resolved
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return false
		}
	}
	return true
}

func fetchUpstreamModelMeta(ctx context.Context, p config.ProviderConfig, modelID string) (storage.AdminModel, bool) {
	if !validateFetchURL(p.URL) {
		return storage.AdminModel{}, false
	}
	if p.Proxy != "" && !validateFetchURL(p.Proxy) {
		return storage.AdminModel{}, false
	}
	base := strings.TrimRight(strings.TrimSpace(p.URL), "/")
	if base == "" {
		return storage.AdminModel{}, false
	}
	endpoint := base
	if !strings.HasSuffix(endpoint, "/models") {
		endpoint += "/models"
	}
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return storage.AdminModel{}, false
	}
	if p.Authorization != "" {
		req.Header.Set("Authorization", p.Authorization)
		if strings.HasPrefix(p.Authorization, "Bearer ") {
			req.Header.Set("x-api-key", strings.TrimSpace(strings.TrimPrefix(p.Authorization, "Bearer ")))
		} else {
			req.Header.Set("x-api-key", p.Authorization)
		}
	}
	transport := upstreamTransport(p)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		if !validateFetchURL(req.URL.String()) {
			return fmt.Errorf("redirect target not allowed")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return storage.AdminModel{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return storage.AdminModel{}, false
	}
	var payload struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}
	limited := io.LimitReader(resp.Body, 1<<20)
	if err := json.NewDecoder(limited).Decode(&payload); err != nil {
		return storage.AdminModel{}, false
	}
	candidates := append([]map[string]any{}, payload.Data...)
	candidates = append(candidates, payload.Models...)
	for _, c := range candidates {
		id := fmt.Sprintf("%v", c["id"])
		if id == "" || id == "<nil>" {
			id = fmt.Sprintf("%v", c["name"])
		}
		if id != modelID {
			continue
		}
		m := storage.AdminModel{ID: modelID}
		if v, ok := c["name"].(string); ok {
			m.Name = v
		}
		if v, ok := c["family"].(string); ok {
			m.Family = v
		}
		if v, ok := c["context_window"].(float64); ok {
			m.ContextWindow = int(v)
		}
		if v, ok := c["max_tokens"].(float64); ok {
			m.MaxTokens = int(v)
		}
		return m, true
	}
	return storage.AdminModel{}, false
}

func validRequestOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	referer := r.Header.Get("Referer")
	if origin == "" && referer == "" {
		// Require an Origin/Referer for unsafe methods even without a session
		// cookie (login/setup) to prevent CSRF on unauthenticated endpoints.
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			return true
		}
		return false
	}
	if origin == "" {
		// Fall back to Referer host only.
		if u, err := url.Parse(referer); err == nil && u.Scheme != "" && u.Host != "" {
			origin = u.Scheme + "://" + u.Host
		} else {
			if _, err := r.Cookie("gw_admin_session"); err == nil {
				return false
			}
			return true
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return false
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	if trustProxy() {
		if fh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fh != "" {
			host = fh
		}
	}
	expected := scheme + "://" + host
	return strings.EqualFold(u.Scheme+"://"+u.Host, expected)
}
