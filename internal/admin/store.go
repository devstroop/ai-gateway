package admin

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"golang.org/x/sync/singleflight"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/devstroop/ai-gateway/internal/config"
	"github.com/devstroop/ai-gateway/internal/storage"
)

var dummyPasswordHash []byte

func init() {
	hash, err := bcrypt.GenerateFromPassword([]byte("dummy"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	dummyPasswordHash = hash
}

type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
}

type Session struct {
	ID        string
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

type LogEntry struct {
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	Status     int       `json:"status"`
	DurationMs int64     `json:"duration_ms"`
	At         time.Time `json:"at"`
}

type AuditEntry struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
}

var ErrSetupComplete = errors.New("setup already completed")

// isUniqueViolation reports whether err is a unique/primary-key constraint
// violation, across SQLite and Postgres.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	// Postgres: SQLSTATE 23505 (unique_violation). storage methods return the
	// driver error (or wrap with %w), so errors.As can unwrap to *pgconn.PgError.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return true
	}
	msg := strings.ToLower(err.Error())
	// SQLite (modernc driver) reports "constraint failed: UNIQUE constraint
	// failed: ..." / "PRIMARY KEY constraint failed: ...".
	if strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "primary key constraint failed") ||
		strings.Contains(msg, "constraint failed: unique") ||
		strings.Contains(msg, "constraint failed: primary key") {
		return true
	}
	// Conservative fallback for other drivers/wrappers. Includes the
	// driver-specific phrasings used by SQLite/Postgres/MySQL plus the
	// broader phrases that appear in their error messages.
	if strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "primary key constraint") {
		return true
	}
	return false
}

type Store struct {
	db                 *storage.DB
	logger             *slog.Logger
	mu                 sync.RWMutex
	setupMu            sync.Mutex
	sessions           map[string]*Session
	logs               []LogEntry
	usage              map[string]int
	audit              []AuditEntry
	providersCache     []config.ProviderConfig
	providersCached    bool
	providersCacheGen  uint64
	providersCachedGen uint64
	providersSF        singleflight.Group
}

func NewStore(db *storage.DB, logger ...*slog.Logger) *Store {
	lg := slog.Default()
	if len(logger) > 0 && logger[0] != nil {
		lg = logger[0]
	}
	return &Store{db: db, logger: lg, sessions: map[string]*Session{}, usage: map[string]int{}, logs: make([]LogEntry, 0, 200), audit: make([]AuditEntry, 0, 200)}
}

func (s *Store) Logger() *slog.Logger {
	if s == nil || s.logger == nil {
		return slog.Default()
	}
	return s.logger
}

func (s *Store) Authenticate(username, password string) (User, bool) {
	if s.db == nil {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return User{}, false
	}
	u, ok, err := s.db.GetAdminUser(username)
	if err != nil || !ok {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return User{}, false
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return User{}, false
	}
	// Revalidate password hash after bcrypt verification.
	u2, ok2, err2 := s.db.GetAdminUser(username)
	if err2 != nil || !ok2 || u2.PasswordHash != u.PasswordHash {
		return User{}, false
	}
	safe := User{ID: u2.Username, Username: u2.Username, Role: u2.Role}
	return safe, true
}

func (s *Store) GetUser(username string) (User, bool, error) {
	if s.db == nil {
		return User{}, false, errors.New("no db")
	}
	u, ok, err := s.db.GetAdminUser(username)
	if err != nil {
		return User{}, false, err
	}
	if !ok {
		return User{}, false, nil
	}
	return User{ID: u.Username, Username: u.Username, Role: u.Role}, true, nil
}

func (s *Store) CreateSession(username string) (Session, error) {
	if s.db == nil {
		return Session{}, errors.New("no db")
	}
	if _, ok, err := s.db.GetAdminUser(username); err != nil {
		return Session{}, err
	} else if !ok {
		return Session{}, errors.New("user not found")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Session{}, err
	}
	id := hex.EncodeToString(b)
	b2 := make([]byte, 32)
	if _, err := rand.Read(b2); err != nil {
		return Session{}, err
	}
	csrf := hex.EncodeToString(b2)
	sess := Session{ID: id, Username: username, CSRFToken: csrf, ExpiresAt: time.Now().Add(12 * time.Hour)}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Revalidate user existence after acquiring the lock.
	if _, ok, err := s.db.GetAdminUser(username); err != nil {
		return Session{}, err
	} else if !ok {
		return Session{}, errors.New("user not found")
	}
	now := time.Now()
	for sid, ss := range s.sessions {
		if now.After(ss.ExpiresAt) {
			delete(s.sessions, sid)
		}
	}
	s.sessions[id] = &sess
	return sess, nil
}

func (s *Store) GetSession(id string) (Session, bool) {
	s.mu.RLock()
	sess, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		return Session{}, false
	}
	if time.Now().After(sess.ExpiresAt) {
		s.mu.RUnlock()
		s.mu.Lock()
		if cur, ok := s.sessions[id]; ok && time.Now().After(cur.ExpiresAt) {
			delete(s.sessions, id)
		}
		s.mu.Unlock()
		return Session{}, false
	}
	out := *sess
	s.mu.RUnlock()
	return out, true
}

func (s *Store) DeleteSession(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *Store) ListSessions() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0, len(s.sessions))
	now := time.Now()
	for id, ss := range s.sessions {
		if now.After(ss.ExpiresAt) {
			delete(s.sessions, id)
			continue
		}
		cp := *ss
		cp.CSRFToken = ""
		out = append(out, cp)
	}
	return out
}

func (s *Store) ListApiKeys() []storage.AdminApiKey {
	keys, err := s.ListApiKeysWithError()
	if err != nil {
		return nil
	}
	return keys
}

func (s *Store) HasApiKeys() bool {
	if s.db == nil {
		return false
	}
	keys, err := s.db.ListAdminApiKeys()
	if err != nil {
		// Fail closed: treat a storage error as keys possibly existing.
		return true
	}
	return len(keys) > 0
}

func (s *Store) ListApiKeysWithError() ([]storage.AdminApiKey, error) {
	if s.db == nil {
		return nil, errors.New("no db")
	}
	return s.db.ListAdminApiKeys()
}

func (s *Store) GetAdminApiKeyByHash(hash string) (storage.AdminApiKey, bool, error) {
	if s.db == nil {
		return storage.AdminApiKey{}, false, errors.New("no db")
	}
	return s.db.GetAdminApiKeyByHash(hash)
}

func (s *Store) CreateApiKey(name, role, owner string) (string, error) {
	if s.db == nil {
		return "", errors.New("no db")
	}
	if name == "" {
		return "", errors.New("name required")
	}
	if role == "" {
		role = "user"
	}
	if role != "admin" && role != "user" {
		return "", errors.New("invalid role")
	}
	if owner == "" {
		owner = name
	}
	if _, ok, err := s.db.GetAdminApiKey(name); err != nil {
		return "", err
	} else if ok {
		return "", errors.New("key already exists")
	}
	// generate secret
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(secret))
	hash := "sha256:" + hex.EncodeToString(sum[:])
	if err := s.db.CreateAdminApiKey(name, hash, role, owner); err != nil {
		if isUniqueViolation(err) {
			return "", errors.New("key already exists")
		}
		return "", err
	}
	return secret, nil
}

func (s *Store) DeleteApiKey(name string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if err := s.db.DeleteAdminApiKey(name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("key not found")
		}
		return err
	}
	return nil
}

func (s *Store) ListCustomModels() []storage.AdminModel {
	models, err := s.ListCustomModelsWithError()
	if err != nil {
		return nil
	}
	return models
}

func (s *Store) ListCustomModelsWithError() ([]storage.AdminModel, error) {
	if s.db == nil {
		return nil, errors.New("no db")
	}
	return s.db.ListAdminModels()
}

func (s *Store) CreateCustomModel(m storage.AdminModel) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if m.ID == "" {
		return errors.New("model id required")
	}
	if err := s.db.CreateAdminModel(m); err != nil {
		if isUniqueViolation(err) {
			return errors.New("model already exists")
		}
		return err
	}
	return nil
}

func (s *Store) DeleteCustomModel(id string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if err := s.db.DeleteAdminModel(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("model not found")
		}
		return err
	}
	return nil
}

func (s *Store) ListProviders() ([]storage.AdminProvider, error) {
	if s.db == nil {
		return nil, errors.New("no db")
	}
	return s.db.ListAdminProviders()
}

func (s *Store) GetProvider(id string) (storage.AdminProvider, bool, error) {
	if s.db == nil {
		return storage.AdminProvider{}, false, errors.New("no db")
	}
	return s.db.GetAdminProvider(id)
}

func (s *Store) CreateProvider(id, data string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if id == "" {
		return errors.New("provider id required")
	}
	if _, ok, err := s.db.GetAdminProvider(id); err != nil {
		return err
	} else if ok {
		return errors.New("provider already exists")
	}
	if err := s.db.CreateAdminProvider(id, data); err != nil {
		return err
	}
	s.InvalidateProvidersCache()
	return nil
}

func (s *Store) UpdateProvider(id, data string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if err := s.db.UpdateAdminProvider(id, data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("provider not found")
		}
		return err
	}
	s.InvalidateProvidersCache()
	return nil
}

func (s *Store) DeleteProvider(id string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if err := s.db.DeleteAdminProvider(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("provider not found")
		}
		return err
	}
	s.InvalidateProvidersCache()
	return nil
}

func (s *Store) SeedProvidersFromConfig(providers []config.ProviderConfig) error {
	if s.db == nil {
		return errors.New("no db")
	}
	count, err := s.db.AdminProviderCount()
	if err != nil {
		return err
	}
	if count > 0 {
		// Already seeded, skip
		return nil
	}
	for _, p := range providers {
		data, err := p.MarshalForStorage()
		if err != nil {
			return err
		}
		if err := s.db.CreateAdminProvider(p.ID, string(data)); err != nil {
			return err
		}
	}
	s.InvalidateProvidersCache()
	return nil
}

func (s *Store) GetProvidersAsConfig() ([]config.ProviderConfig, error) {
	for attempt := 0; attempt < 3; attempt++ {
		s.mu.RLock()
		gen := s.providersCacheGen
		if s.providersCached && s.providersCachedGen == gen {
			out := make([]config.ProviderConfig, len(s.providersCache))
			copy(out, s.providersCache)
			s.mu.RUnlock()
			return out, nil
		}
		s.mu.RUnlock()

		v, err, _ := s.providersSF.Do(fmt.Sprintf("providers:%d", gen), func() (interface{}, error) {
			s.mu.RLock()
			if s.providersCached && s.providersCachedGen == s.providersCacheGen {
				out := make([]config.ProviderConfig, len(s.providersCache))
				copy(out, s.providersCache)
				s.mu.RUnlock()
				return out, nil
			}
			startGen := gen
			s.mu.RUnlock()

			if s.db == nil {
				return nil, errors.New("no db")
			}
			dbProviders, err := s.db.ListAdminProviders()
			if err != nil {
				s.mu.RLock()
				if s.providersCached && s.providersCachedGen == s.providersCacheGen {
					out := make([]config.ProviderConfig, len(s.providersCache))
					copy(out, s.providersCache)
					s.mu.RUnlock()
					return out, nil
				}
				s.mu.RUnlock()
				return nil, err
			}
			out := make([]config.ProviderConfig, 0, len(dbProviders))
			for _, p := range dbProviders {
				var pc config.ProviderConfig
				if err := json.Unmarshal([]byte(p.Data), &pc); err != nil {
					s.Logger().Warn("skipping corrupt provider row", "id", p.ID, "error", err)
					continue
				}
				if pc.ID == "" {
					pc.ID = p.ID
				}
				out = append(out, pc)
			}
			s.mu.Lock()
			if s.providersCacheGen == startGen {
				s.providersCache = out
				s.providersCached = true
				s.providersCachedGen = startGen
			}
			s.mu.Unlock()

			res := make([]config.ProviderConfig, len(out))
			copy(res, out)
			return res, nil
		})
		if err != nil {
			s.mu.RLock()
			if s.providersCached && s.providersCachedGen == s.providersCacheGen {
				out := make([]config.ProviderConfig, len(s.providersCache))
				copy(out, s.providersCache)
				s.mu.RUnlock()
				return out, nil
			}
			s.mu.RUnlock()
			return nil, err
		}
		// If invalidated during fetch, retry with the new generation.
		s.mu.RLock()
		currentGen := s.providersCacheGen
		s.mu.RUnlock()
		res := v.([]config.ProviderConfig)
		if currentGen != gen {
			continue
		}
		out := make([]config.ProviderConfig, len(res))
		copy(out, res)
		return out, nil
	}
	// Final fallback: fetch directly (uncached).
	if s.db == nil {
		return nil, errors.New("no db")
	}
	dbProviders, err := s.db.ListAdminProviders()
	if err != nil {
		return nil, err
	}
	out := make([]config.ProviderConfig, 0, len(dbProviders))
	for _, p := range dbProviders {
		var pc config.ProviderConfig
		if err := json.Unmarshal([]byte(p.Data), &pc); err != nil {
			s.Logger().Warn("skipping corrupt provider row", "id", p.ID, "error", err)
			continue
		}
		if pc.ID == "" {
			pc.ID = p.ID
		}
		out = append(out, pc)
	}
	return out, nil
}

func (s *Store) InvalidateProvidersCache() {
	s.mu.Lock()
	s.providersCacheGen++
	s.providersCached = false
	s.providersCache = nil
	s.mu.Unlock()
}

func (s *Store) ListUsers() []User {
	users, err := s.ListUsersWithError()
	if err != nil {
		return nil
	}
	return users
}

func (s *Store) ListUsersWithError() ([]User, error) {
	if s.db == nil {
		return nil, errors.New("no db")
	}
	users, err := s.db.ListAdminUsers()
	if err != nil {
		return nil, err
	}
	out := make([]User, 0, len(users))
	for _, u := range users {
		out = append(out, User{ID: u.Username, Username: u.Username, Role: u.Role})
	}
	return out, nil
}

func (s *Store) CreateUser(username, password, role string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if username == "" || password == "" {
		return errors.New("username and password required")
	}
	if role == "" {
		role = "user"
	}
	if role != "admin" && role != "user" {
		return errors.New("invalid role")
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if _, ok, err := s.db.GetAdminUser(username); err != nil {
		return err
	} else if ok {
		return errors.New("user already exists")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.db.CreateAdminUser(username, string(hash), role); err != nil {
		if isUniqueViolation(err) {
			return errors.New("user already exists")
		}
		return err
	}
	return nil
}

func (s *Store) ChangePassword(username, newPassword string) error {
	if s.db == nil {
		return errors.New("no db")
	}
	if newPassword == "" {
		return errors.New("password required")
	}
	if _, ok, err := s.db.GetAdminUser(username); err != nil {
		return err
	} else if !ok {
		return errors.New("user not found")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.db.UpdateAdminUserPassword(username, string(hash)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("user not found")
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		if sess.Username == username {
			delete(s.sessions, id)
		}
	}
	return nil
}

func (s *Store) SetupAdminSession(username, password string) (Session, error) {
	sess, err := s.setupAdminSession(username, password)
	return sess, err
}

func (s *Store) setupAdminSession(username, password string) (Session, error) {
	if username == "" || password == "" {
		return Session{}, errors.New("username and password required")
	}
	if s.db == nil {
		return Session{}, errors.New("no db")
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()

	count, err := s.db.AdminUserCount()
	if err != nil {
		return Session{}, err
	}
	if count > 0 {
		return Session{}, ErrSetupComplete
	}
	if _, ok, err := s.db.GetAdminUser(username); err != nil {
		return Session{}, err
	} else if ok {
		return Session{}, errors.New("user already exists")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return Session{}, err
	}

	// Generate session token material before committing the user, so a failure
	// here does not leave setup permanently marked complete.
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Session{}, err
	}
	id := hex.EncodeToString(b)
	b2 := make([]byte, 32)
	if _, err := rand.Read(b2); err != nil {
		return Session{}, err
	}
	csrf := hex.EncodeToString(b2)

	// Re-validate after hashing to avoid races on the unauthenticated endpoint.
	tx, err := s.db.Begin()
	if err != nil {
		return Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	// Database-level serialization guard: atomically claim setup.
	res, err := tx.Exec(`UPDATE setup_state SET done = 1 WHERE id = 1 AND done = 0`)
	if err != nil {
		return Session{}, err
	}
	ra, _ := res.RowsAffected()
	if ra == 0 {
		return Session{}, ErrSetupComplete
	}
	var txCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_users`).Scan(&txCount); err != nil {
		return Session{}, err
	}
	if txCount > 0 {
		// roll back guard
		_, _ = tx.Exec(`UPDATE setup_state SET done = 0 WHERE id = 1`)
		return Session{}, ErrSetupComplete
	}
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_users WHERE username = ?`, username).Scan(&exists); err != nil {
		return Session{}, err
	}
	if exists > 0 {
		return Session{}, errors.New("user already exists")
	}
	if _, err := tx.Exec(`INSERT INTO admin_users (username, password_hash, role) VALUES (?, ?, ?)`, username, string(hash), "admin"); err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, err
	}
	sess := Session{ID: id, Username: username, CSRFToken: csrf, ExpiresAt: time.Now().Add(12 * time.Hour)}

	s.mu.Lock()
	s.sessions[id] = &sess
	s.mu.Unlock()
	return sess, nil
}

func (s *Store) AdminUserCount() (int, error) {
	if s.db == nil {
		return 0, nil
	}
	return s.db.AdminUserCount()
}

func (s *Store) RecordRequest(method, path string, status int, durationMs int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := LogEntry{Method: method, Path: path, Status: status, DurationMs: durationMs, At: time.Now()}
	s.logs = append(s.logs, entry)
	if len(s.logs) > 200 {
		s.logs = s.logs[len(s.logs)-200:]
	}
	s.usage["requests"]++
	if status >= 400 {
		s.usage["errors"]++
	}
}

func (s *Store) RecentLogs() []LogEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]LogEntry, len(s.logs))
	copy(out, s.logs)
	return out
}

func (s *Store) UsageStats() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]int, len(s.usage))
	for k, v := range s.usage {
		out[k] = v
	}
	return out
}

func (s *Store) RecordAudit(actor, action, target string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audit = append(s.audit, AuditEntry{At: time.Now(), Actor: actor, Action: action, Target: target})
	if len(s.audit) > 500 {
		s.audit = s.audit[len(s.audit)-500:]
	}
}

func (s *Store) RecentAudit() []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AuditEntry, len(s.audit))
	copy(out, s.audit)
	return out
}

func (s *Store) SetupComplete() bool {
	if s.db == nil {
		return false
	}
	count, err := s.db.AdminUserCount()
	if err != nil {
		return false
	}
	return count > 0
}

func (s *Store) AuthenticateAndCreateSession(username, password string) (Session, User, error) {
	if s.db == nil {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return Session{}, User{}, errors.New("invalid credentials")
	}
	u, ok, err := s.db.GetAdminUser(username)
	if err != nil || !ok {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return Session{}, User{}, errors.New("invalid credentials")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return Session{}, User{}, errors.New("invalid credentials")
	}
	// Revalidate password hash after bcrypt verification.
	u2, ok2, err2 := s.db.GetAdminUser(username)
	if err2 != nil || !ok2 || u2.PasswordHash != u.PasswordHash {
		return Session{}, User{}, errors.New("invalid credentials")
	}
	u = u2
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Session{}, User{}, err
	}
	id := hex.EncodeToString(b)
	b2 := make([]byte, 32)
	if _, err := rand.Read(b2); err != nil {
		return Session{}, User{}, err
	}
	csrf := hex.EncodeToString(b2)
	sess := Session{ID: id, Username: username, CSRFToken: csrf, ExpiresAt: time.Now().Add(12 * time.Hour)}
	// Revalidate password hash after token generation.
	u3, ok3, err3 := s.db.GetAdminUser(username)
	if err3 != nil || !ok3 || u3.PasswordHash != u.PasswordHash {
		return Session{}, User{}, errors.New("invalid credentials")
	}
	u = u3
	s.mu.Lock()
	defer s.mu.Unlock()
	// Revalidate under lock to close the window with concurrent password changes.
	u4, ok4, err4 := s.db.GetAdminUser(username)
	if err4 != nil || !ok4 || u4.PasswordHash != u.PasswordHash {
		return Session{}, User{}, errors.New("invalid credentials")
	}
	u = u4
	now := time.Now()
	for sid, ss := range s.sessions {
		if now.After(ss.ExpiresAt) {
			delete(s.sessions, sid)
		}
	}
	s.sessions[id] = &sess
	safe := User{ID: u.Username, Username: u.Username, Role: u.Role}
	return sess, safe, nil
}
