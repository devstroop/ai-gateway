package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devstroop/ai-gateway/internal/admin"
	"github.com/devstroop/ai-gateway/internal/config"

	"golang.org/x/sync/singleflight"
)

type upstreamCacheEntry struct {
	models    []string
	expiresAt time.Time
}

var (
	upstreamCacheMu sync.Mutex
	upstreamCache   = map[string]upstreamCacheEntry{}

	transportCache sync.Map

	upstreamSF singleflight.Group
)

func upstreamTransport(p config.ProviderConfig) *http.Transport {
	key := strings.TrimSpace(p.Proxy)
	if v, ok := transportCache.Load(key); ok {
		if t, ok := v.(*http.Transport); ok && t != nil {
			return t
		}
	}
	var base *http.Transport
	if t, ok := http.DefaultTransport.(*http.Transport); ok && t != nil {
		base = t.Clone()
	} else {
		base = &http.Transport{}
	}
	proxyRaw := strings.TrimSpace(p.Proxy)
	proxyHost := ""
	if proxyRaw != "" {
		if pu, err := url.Parse(proxyRaw); err == nil {
			proxyHost = strings.ToLower(pu.Hostname())
		}
	}
	base.DialTLSContext = nil
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
			port = ""
		}
		host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
		if port == "" {
			port = "80"
		}
		ips := []net.IP{}
		if ip := net.ParseIP(host); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			ips = append(ips, ip)
		} else {
			resolver := &net.Resolver{PreferGo: true}
			resolved, err := resolver.LookupIP(ctx, "ip", host)
			if err != nil || len(resolved) == 0 {
				return nil, fmt.Errorf("dns lookup failed")
			}
			for _, ip := range resolved {
				if v4 := ip.To4(); v4 != nil {
					ips = append(ips, v4)
				} else {
					ips = append(ips, ip)
				}
			}
		}
		skipSSRF := false
		if proxyHost != "" && strings.EqualFold(host, proxyHost) && len(ips) > 0 {
			ctx2, cancel2 := context.WithTimeout(ctx, 5*time.Second)
			defer cancel2()
			resolver := &net.Resolver{PreferGo: true}
			proxyResolved := []net.IP{}
			if ip := net.ParseIP(proxyHost); ip != nil {
				proxyResolved = append(proxyResolved, ip)
			} else {
				if resolved, err := resolver.LookupIP(ctx2, "ip", proxyHost); err == nil {
					proxyResolved = resolved
				}
			}
			normalizeIP := func(ip net.IP) string {
				if v4 := ip.To4(); v4 != nil {
					return v4.String()
				}
				return ip.String()
			}
			proxySet := map[string]bool{}
			for _, ip := range proxyResolved {
				proxySet[normalizeIP(ip)] = true
			}
			if len(proxySet) > 0 {
				allKnown := true
				for _, ip := range ips {
					if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
						allKnown = false
						break
					}
					if !proxySet[normalizeIP(ip)] {
						allKnown = false
						break
					}
				}
				skipSSRF = allKnown
			}
		}
		if !skipSSRF {
			for _, ip := range ips {
				if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
					return nil, fmt.Errorf("dial to private address blocked")
				}
			}
		}
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		var lastErr error
		for _, ip := range ips {
			var addr string
			if port != "" {
				addr = net.JoinHostPort(ip.String(), port)
			} else {
				addr = ip.String()
			}
			conn, err := dialer.DialContext(ctx, network, addr)
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("no dialable address")
		}
		return nil, lastErr
	}
	// Validate the destination host at request time (closes the rebinding window
	// even when a proxy is configured) and route through the configured proxy.
	base.Proxy = func(req *http.Request) (*url.URL, error) {
		if !validateFetchURL(req.URL.String()) {
			return nil, fmt.Errorf("destination not allowed")
		}
		if proxyRaw == "" {
			return nil, nil
		}
		pu, err := url.Parse(proxyRaw)
		if err != nil {
			return nil, err
		}
		return pu, nil
	}
	actual, _ := transportCache.LoadOrStore(key, base)
	if t, ok := actual.(*http.Transport); ok && t != nil {
		return t
	}
	return base
}

func invalidateUpstreamCache() {
	upstreamCacheMu.Lock()
	upstreamCache = map[string]upstreamCacheEntry{}
	upstreamCacheMu.Unlock()
	transportCache.Range(func(key, value any) bool {
		if t, ok := value.(*http.Transport); ok && t != nil {
			t.CloseIdleConnections()
		}
		transportCache.Delete(key)
		return true
	})
}

type ModelEntry struct {
	ID        string   `json:"id"`
	Object    string   `json:"object"`
	OwnedBy   string   `json:"owned_by"`
	Providers []string `json:"providers"`
}

type ModelsHandler struct {
	Cfg       config.Config
	SharedCfg *atomic.Pointer[config.Config]
	Store     *admin.Store
	Logger    *slog.Logger
}

func NewModelsHandler(cfg config.Config, sharedCfg *atomic.Pointer[config.Config], store *admin.Store, logger *slog.Logger) *ModelsHandler {
	if logger == nil {
		logger = slog.Default()
	}
	if sharedCfg == nil {
		sharedCfg = new(atomic.Pointer[config.Config])
		c := CloneConfig(cfg)
		sharedCfg.Store(&c)
	}
	return &ModelsHandler{Cfg: cfg, SharedCfg: sharedCfg, Store: store, Logger: logger}
}

func (h *ModelsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported")
		return
	}
	cfg := h.Cfg
	if h.SharedCfg != nil {
		if p := h.SharedCfg.Load(); p != nil {
			cfg = *p
		}
	}
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "no_storage", "storage unavailable")
		return
	}
	// Get providers from database
	providers, err := h.Store.GetProvidersAsConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "storage_error", "Failed to load providers")
		return
	}
	// Listed IDs are the raw provider model names. Chat routing also accepts
	// configured prefixes (stripped) and ModelMap aliases, so clients may use
	// either the advertised ID or an alias.
	// Pre-fetch upstream model lists for catch-all providers concurrently.
	upstreamResults := map[string][]string{}
	{
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, p := range providers {
			hasCatchAll := false
			for _, m := range p.Models {
				if config.ModelID(m) == "*" {
					hasCatchAll = true
					break
				}
			}
			if !hasCatchAll {
				continue
			}
			wg.Add(1)
			go func(prov config.ProviderConfig) {
				defer wg.Done()
				res := fetchUpstreamModels(r.Context(), prov, h.Logger)
				mu.Lock()
				upstreamResults[prov.ID] = res
				mu.Unlock()
			}(p)
		}
		wg.Wait()
	}

	modelProviders := map[string][]string{}
	modelVendors := map[string]string{}
	modelOrder := []string{}
	addModel := func(id, providerID, vendor string) {
		if id == "*" || id == "" {
			return
		}
		if _, ok := modelProviders[id]; !ok {
			modelOrder = append(modelOrder, id)
			modelProviders[id] = []string{}
		}
		for _, existing := range modelProviders[id] {
			if existing == providerID {
				return
			}
		}
		modelProviders[id] = append(modelProviders[id], providerID)
		if v, ok := modelVendors[id]; !ok || ((v == "" || v == "ai-gateway") && vendor != "") {
			if vendor == "" {
				vendor = "ai-gateway"
			}
			modelVendors[id] = vendor
		}
	}
	for _, p := range providers {
		if p.APIType != "" && p.APIType != config.ApiTypeChatCompletions && p.APIType != config.ApiTypeSystemone {
			continue
		}
		models := append([]any{}, p.Models...)
		hasCatchAll := false
		for _, m := range p.Models {
			if config.ModelID(m) == "*" {
				hasCatchAll = true
				break
			}
		}
		if hasCatchAll {
			if upstream, ok := upstreamResults[p.ID]; ok && len(upstream) > 0 {
				for _, u := range upstream {
					models = append(models, u)
				}
			} else if cfg.DefaultModel != "" && cfg.DefaultModel != "*" {
				models = append(models, cfg.DefaultModel)
			}
			filtered := make([]any, 0, len(models))
			for _, m := range models {
				if config.ModelID(m) != "*" {
					filtered = append(filtered, m)
				}
			}
			models = filtered
		}
		for _, m := range models {
			addModel(config.ModelID(m), p.ID, p.Vendor)
		}
	}
	// Embedding models are advertised as bare ids owned by the gateway.
	// Providers with "*" or empty model lists contribute no discoverable
	// entries (they act as catch-alls at request time).
	for _, p := range providers {
		if p.APIType != config.ApiTypeEmbeddings {
			continue
		}
		if strings.TrimSpace(p.URL) == "" {
			continue
		}
		models := append([]any{}, p.Models...)
		hasCatchAll := false
		for _, m := range p.Models {
			if config.ModelID(m) == "*" {
				hasCatchAll = true
				break
			}
		}
		if hasCatchAll {
			if upstream, ok := upstreamResults[p.ID]; ok && len(upstream) > 0 {
				for _, u := range upstream {
					models = append(models, u)
				}
			} else if cfg.DefaultModel != "" && cfg.DefaultModel != "*" {
				models = append(models, cfg.DefaultModel)
			}
			filtered := make([]any, 0, len(models))
			for _, m := range models {
				if config.ModelID(m) != "*" {
					filtered = append(filtered, m)
				}
			}
			models = filtered
		}
		for _, m := range models {
			addModel(config.ModelID(m), p.ID, p.Vendor)
		}
	}

	// Models from admin store (served by a catch-all provider when available).
	if h.Store != nil {
		customModels, err := h.Store.ListCustomModelsWithError()
		if err != nil {
			if h.Logger != nil {
				h.Logger.Warn("failed to list models", "error", err)
			}
		} else {
			providerID := ""
			for _, p := range providers {
				if p.APIType != "" && p.APIType != config.ApiTypeChatCompletions && p.APIType != config.ApiTypeSystemone {
					continue
				}
				for _, m := range p.Models {
					if config.ModelID(m) == "*" {
						providerID = p.ID
						break
					}
				}
				if providerID != "" {
					break
				}
			}
			if providerID != "" {
				vendor := "ai-gateway"
				for _, p := range providers {
					if p.ID == providerID && p.Vendor != "" {
						vendor = p.Vendor
						break
					}
				}
				for _, m := range customModels {
					addModel(config.ModelID(m.ID), providerID, vendor)
				}
			}
		}
	}

	entries := make([]ModelEntry, 0, len(modelOrder))
	for _, id := range modelOrder {
		providers := modelProviders[id]
		if providers == nil {
			providers = []string{}
		}
		ownedBy := modelVendors[id]
		if ownedBy == "" {
			ownedBy = "ai-gateway"
		}
		entries = append(entries, ModelEntry{
			ID:        id,
			Object:    "model",
			OwnedBy:   ownedBy,
			Providers: providers,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   entries,
	}); err != nil {
		if h.Logger != nil {
			h.Logger.Error("failed to encode models response", "error", err)
		}
	}
}

func fetchUpstreamModels(ctx context.Context, p config.ProviderConfig, logger *slog.Logger) []string {
	cacheKey := p.ID
	if cacheKey == "" {
		cacheKey = p.URL
	}
	cacheKey = cacheKey + "|" + strings.TrimSpace(p.URL)
	authHash := ""
	if p.Authorization != "" {
		sum := sha256.Sum256([]byte(p.Authorization))
		authHash = hex.EncodeToString(sum[:])
	}
	cacheKey = cacheKey + "|" + strings.TrimSpace(p.Proxy) + "|" + authHash

	// Check cache (including negative entries).
	upstreamCacheMu.Lock()
	if e, ok := upstreamCache[cacheKey]; ok && time.Now().Before(e.expiresAt) {
		models := append([]string(nil), e.models...)
		upstreamCacheMu.Unlock()
		return models
	}
	upstreamCacheMu.Unlock()

	v, _, _ := upstreamSF.Do(cacheKey, func() (interface{}, error) {
		// Re-check cache inside singleflight.
		upstreamCacheMu.Lock()
		if e, ok := upstreamCache[cacheKey]; ok && time.Now().Before(e.expiresAt) {
			models := append([]string(nil), e.models...)
			upstreamCacheMu.Unlock()
			return models, nil
		}
		upstreamCacheMu.Unlock()

		base := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if base == "" {
			cacheNegative(cacheKey)
			return []string(nil), nil
		}
		if !validateFetchURL(base) {
			cacheNegative(cacheKey)
			return []string(nil), nil
		}
		u, err := url.Parse(strings.TrimSpace(base))
		if err != nil {
			cacheNegative(cacheKey)
			return []string(nil), nil
		}
		u.Path = strings.TrimRight(u.Path, "/")
		if !strings.HasSuffix(u.Path, "/models") {
			u.Path = u.Path + "/models"
		}
		endpoint := u.String()
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			if logger != nil {
				logger.Warn("upstream models request build failed", "provider", p.ID, "error", err)
			}
			cacheNegative(cacheKey)
			return []string(nil), nil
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
		if strings.TrimSpace(p.Proxy) != "" {
			if _, err := url.Parse(strings.TrimSpace(p.Proxy)); err != nil {
				if logger != nil {
					logger.Warn("invalid proxy url", "provider", p.ID, "error", err)
				}
			}
		}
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
			if logger != nil {
				logger.Warn("upstream models fetch failed", "provider", p.ID, "error", err)
			}
			cacheNegative(cacheKey)
			return []string(nil), nil
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			if logger != nil {
				logger.Warn("upstream models fetch non-2xx", "provider", p.ID, "status", resp.StatusCode)
			}
			cacheNegative(cacheKey)
			return []string(nil), nil
		}
		var payload struct {
			Data []struct {
				ID   interface{} `json:"id"`
				Name interface{} `json:"name"`
			} `json:"data"`
			Models []struct {
				ID   interface{} `json:"id"`
				Name interface{} `json:"name"`
			} `json:"models"`
		}
		limited := io.LimitReader(resp.Body, 1<<20)
		if err := json.NewDecoder(limited).Decode(&payload); err != nil {
			if logger != nil {
				logger.Warn("upstream models decode failed", "provider", p.ID, "error", err)
			}
			cacheNegative(cacheKey)
			return []string(nil), nil
		}
		out := make([]string, 0)
		seen := map[string]bool{}
		for _, m := range payload.Data {
			id := fmt.Sprintf("%v", m.ID)
			if id == "" || id == "<nil>" {
				id = fmt.Sprintf("%v", m.Name)
			}
			if id == "" || id == "<nil>" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		for _, m := range payload.Models {
			id := fmt.Sprintf("%v", m.ID)
			if id == "" || id == "<nil>" {
				id = fmt.Sprintf("%v", m.Name)
			}
			if id == "" || id == "<nil>" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		upstreamCacheMu.Lock()
		upstreamCache[cacheKey] = upstreamCacheEntry{models: append([]string(nil), out...), expiresAt: time.Now().Add(5 * time.Minute)}
		upstreamCacheMu.Unlock()
		return append([]string(nil), out...), nil
	})
	if v == nil {
		return nil
	}
	if models, ok := v.([]string); ok {
		return models
	}
	return nil
}

func cacheNegative(key string) {
	upstreamCacheMu.Lock()
	upstreamCache[key] = upstreamCacheEntry{models: nil, expiresAt: time.Now().Add(30 * time.Second)}
	upstreamCacheMu.Unlock()
}
