package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/devstroop/ai-gateway/internal/admin"
	"github.com/devstroop/ai-gateway/internal/auth"
	"github.com/devstroop/ai-gateway/internal/config"
	"github.com/devstroop/ai-gateway/internal/handlers"
	"github.com/devstroop/ai-gateway/internal/health"
	"github.com/devstroop/ai-gateway/internal/metrics"
	"github.com/devstroop/ai-gateway/internal/middleware"
	"github.com/devstroop/ai-gateway/internal/storage"
)

type Server struct {
	cfg       config.Config
	sharedCfg *atomic.Pointer[config.Config]
	logger    *slog.Logger
	db        *storage.DB
	http      *http.Server
}

// New builds a Server from cfg. It returns an error instead of terminating the
// process so callers (main, tests, embedders) can decide how to report a
// configuration failure and still run deferred cleanup.
func New(cfg config.Config, logger *slog.Logger) (*Server, error) {
	// config.Load already applies GATEWAY_DB_PATH and
	// GATEWAY_DB_HARDEN_READONLY_MAIN (env beats TOML). Callers that build a
	// Config directly would otherwise silently lose them, and losing the
	// hardening flag means silently falling back to "off" for a security
	// setting. ApplyDBEnvDefaults only fills values the caller did not set, so
	// it is a no-op when Load ran.
	warnings, err := cfg.ApplyDBEnvDefaults()
	if err != nil {
		return nil, fmt.Errorf("apply database env defaults: %w", err)
	}
	// Report ignored environment values through the configured logger so they
	// are formatted and filtered like every other diagnostic.
	for _, w := range warnings {
		logger.Warn(w)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", health.Health)
	mux.HandleFunc("/metrics", metrics.Handler())

	sharedCfg := new(atomic.Pointer[config.Config])
	c := handlers.CloneConfig(cfg)
	sharedCfg.Store(&c)

	driver := cfg.Server.DBDriverResolved()
	dsn := cfg.Server.DatabaseURL
	if dsn == "" {
		dsn = cfg.Server.DBPath
	}
	if dsn == "" {
		if driver == "sqlite" {
			dsn = "gateway.db"
		} else {
			return nil, errors.New("database url required for postgres")
		}
	}
	db, err := storage.OpenWithDriver(driver, dsn, storage.Options{
		HardenReadOnlyMain: cfg.Server.HardenReadOnlyMainEnabled(),
	})
	if err != nil {
		if db != nil {
			_ = db.Close()
		}
		return nil, fmt.Errorf("open storage: %w", err)
	}
	if db == nil {
		return nil, errors.New("open storage: returned nil database")
	}
	readyCheck := func() bool { return db.Ping() == nil }
	mux.HandleFunc("/ready", health.ReadyHandler(readyCheck))
	runtimeSettings := storage.NewRuntimeSettings(db)
	adminStore := admin.NewStore(db, logger)
	// Providers are managed exclusively in the database. Config-file provider
	// definitions are no longer seeded; use the admin API or a migration to
	// populate providers.
	adminHandlers := handlers.NewAdminHandlers(adminStore, runtimeSettings, cfg, sharedCfg, logger)

	chatPassthrough := handlers.NewChatHandler(cfg, sharedCfg, logger, adminStore)
	chatBridge := handlers.NewChatBridgeHandler(cfg, sharedCfg, logger, adminStore)
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		dbProviders, err := adminStore.GetProvidersAsConfig()
		hasChatProvider := false
		if err != nil {
			logger.Warn("failed to load providers for routing", "error", err)
		} else {
			for _, p := range dbProviders {
				if p.APIType == "" || p.APIType == config.ApiTypeChatCompletions || p.APIType == config.ApiTypeSystemone {
					hasChatProvider = true
					break
				}
			}
		}
		if hasChatProvider {
			chatPassthrough.ServeHTTP(w, r)
		} else {
			chatBridge.ServeHTTP(w, r)
		}
	})

	modelsHandler := handlers.NewModelsHandler(cfg, sharedCfg, adminStore, logger)
	mux.HandleFunc("/v1/models", modelsHandler.ServeHTTP)

	embeddingsHandler := handlers.NewEmbeddingsHandler(cfg, sharedCfg, logger, adminStore)
	mux.HandleFunc("/v1/embeddings", embeddingsHandler.ServeHTTP)
	mux.HandleFunc("/v1/auth/whoami", handlers.Whoami)

	s := &Server{cfg: cfg, sharedCfg: sharedCfg, logger: logger, db: db}

	mux.HandleFunc("/api/admin/setup/status", adminHandlers.SetupStatus)
	mux.HandleFunc("/api/admin/setup", adminHandlers.Setup)
	mux.HandleFunc("/api/admin/auth/login", adminHandlers.Login)
	mux.HandleFunc("/api/admin/auth/session", adminHandlers.Session)
	mux.HandleFunc("/api/admin/auth/logout", adminHandlers.Logout)
	mux.HandleFunc("/api/admin/runtime", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			adminHandlers.GetRuntime(w, r)
		case http.MethodPut:
			adminHandlers.PutRuntime(w, r)
		case http.MethodDelete:
			adminHandlers.DeleteRuntime(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/admin/providers", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListProviders(w, r)
		case http.MethodPost:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.CreateProvider(w, r)
		case http.MethodPut:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.UpdateProvider(w, r)
		case http.MethodDelete:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.DeleteProvider(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/admin/providers/fetch-models", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !adminHandlers.RequireAdmin(w, r) {
			return
		}
		adminHandlers.FetchProviderModels(w, r)
	})
	mux.HandleFunc("/api/admin/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListSessions(w, r)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc("/api/admin/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.GetConfig(w, r)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc("/api/admin/logs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListLogs(w, r)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc("/api/admin/usage", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.GetUsage(w, r)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc("/api/admin/audit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListAudit(w, r)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc("/api/admin/models", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListModels(w, r)
		case http.MethodPost:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.CreateModel(w, r)
		case http.MethodDelete:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.DeleteModel(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/admin/api-keys", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListApiKeys(w, r)
		case http.MethodPost:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.CreateApiKey(w, r)
		case http.MethodDelete:
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.DeleteApiKey(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/admin/users", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.ListUsers(w, r)
			return
		}
		if r.Method == http.MethodPost {
			if !adminHandlers.RequireAdmin(w, r) {
				return
			}
			adminHandlers.CreateUser(w, r)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	// Create both handler variants; select per request based on current DB
	// providers so providers added via the admin API take effect without restart.
	messagesPassthrough := handlers.NewPassthroughHandler(cfg, sharedCfg, logger, "/messages", []config.ApiType{config.ApiTypeMessages}, adminStore)
	messagesBridge := handlers.NewMessagesBridgeHandler(cfg, sharedCfg, logger, adminStore)
	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		dbProviders, err := adminStore.GetProvidersAsConfig()
		hasMessagesProvider := false
		if err != nil {
			logger.Warn("failed to load providers for routing", "error", err)
		} else {
			for _, p := range dbProviders {
				if p.APIType == config.ApiTypeMessages {
					hasMessagesProvider = true
					break
				}
			}
		}
		if hasMessagesProvider {
			messagesPassthrough.ServeHTTP(w, r)
		} else {
			messagesBridge.ServeHTTP(w, r)
		}
	})

	responsesPassthrough := handlers.NewPassthroughHandler(cfg, sharedCfg, logger, "/responses", []config.ApiType{config.ApiTypeResponses}, adminStore)
	responsesBridge := handlers.NewResponsesBridgeHandler(cfg, sharedCfg, logger, adminStore)
	mux.HandleFunc("/v1/responses", func(w http.ResponseWriter, r *http.Request) {
		dbProviders, err := adminStore.GetProvidersAsConfig()
		hasResponsesProvider := false
		if err != nil {
			logger.Warn("failed to load providers for routing", "error", err)
		} else {
			for _, p := range dbProviders {
				if p.APIType == config.ApiTypeResponses {
					hasResponsesProvider = true
					break
				}
			}
		}
		if hasResponsesProvider {
			responsesPassthrough.ServeHTTP(w, r)
		} else {
			responsesBridge.ServeHTTP(w, r)
		}
	})

	if dir := staticDir(); dir != "" {
		mux.HandleFunc("/", spaHandler(dir).ServeHTTP)
	}

	// Middleware order (outermost -> innermost): Recover -> RequestID -> Logging -> mux.
	// Recover is outermost to catch panics from RequestID; Logging folds its own
	// recovery for the inner chain. RequestID must wrap Logging so the request
	// context carries the id. Do not reorder.
	handler := auth.Middleware(sharedCfg, cfg, adminStore)(mux)
	handler = middleware.RecordRequests(adminStore)(handler)
	handler = middleware.Logging(logger)(handler)
	handler = middleware.RequestID(handler)
	handler = middleware.Recover(logger)(handler)
	origins := cfg.Server.CORSOrigins
	handler = middleware.CORS(origins)(handler)
	handler = metrics.Middleware()(handler)
	corsMode := middleware.CORSMode(origins)
	if corsMode == "disabled" {
		logger.Warn("cors disabled: no origins configured; cross-origin browser requests will be blocked (set cors_origins = [\"*\"] to allow any origin)", "mode", corsMode)
	} else {
		logger.Info("cors configured", "mode", corsMode, "origins", origins)
	}

	s.http = &http.Server{
		Addr:              net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port)),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.Timeout(),
		WriteTimeout:      0, // disabled: allow long/streaming responses
		IdleTimeout:       120 * time.Second,
	}
	return s, nil
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	cfg := s.cfg
	if s.sharedCfg != nil {
		if p := s.sharedCfg.Load(); p != nil {
			cfg = *p
		}
	}
	s.http.Addr = net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port))
	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("server starting", "addr", s.http.Addr)
		errCh <- s.http.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.http.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if s.db != nil {
				_ = s.db.Close()
			}
			return err
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			if s.db != nil {
				_ = s.db.Close()
			}
			return err
		}
		if s.db != nil {
			_ = s.db.Close()
		}
		return nil
	}
}
