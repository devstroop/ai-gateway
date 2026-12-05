package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
)

type AdminUser struct {
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
}

func (db *DB) ListAdminUsers() ([]AdminUser, error) {
	rows, err := db.Query(`SELECT username, password_hash, role FROM admin_users`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]AdminUser, 0)
	for rows.Next() {
		var u AdminUser
		if err := rows.Scan(&u.Username, &u.PasswordHash, &u.Role); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (db *DB) GetAdminUser(username string) (AdminUser, bool, error) {
	row := db.QueryRow(`SELECT username, password_hash, role FROM admin_users WHERE username = ?`, username)
	var u AdminUser
	if err := row.Scan(&u.Username, &u.PasswordHash, &u.Role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AdminUser{}, false, nil
		}
		return AdminUser{}, false, err
	}
	return u, true, nil
}

func (db *DB) CreateAdminUser(username, passwordHash, role string) error {
	_, err := db.Exec(`INSERT INTO admin_users (username, password_hash, role) VALUES (?, ?, ?)`, username, passwordHash, role)
	return err
}

func (db *DB) UpdateAdminUserPassword(username, passwordHash string) error {
	res, err := db.Exec(`UPDATE admin_users SET password_hash = ? WHERE username = ?`, passwordHash, username)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) AdminUserCount() (int, error) {
	row := db.QueryRow(`SELECT COUNT(*) FROM admin_users`)
	var n int
	if err := row.Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

type AdminModel struct {
	ID               string   `json:"id"`
	Name             string   `json:"name,omitempty"`
	Family           string   `json:"family,omitempty"`
	Providers        []string `json:"providers,omitempty"`
	APIType          string   `json:"api_type,omitempty"`
	URL              string   `json:"url,omitempty"`
	ContextWindow    int      `json:"context_window,omitempty"`
	MaxTokens        int      `json:"max_tokens,omitempty"`
	InputModalities  []string `json:"input_modalities,omitempty"`
	OutputModalities []string `json:"output_modalities,omitempty"`
}

func (db *DB) ListAdminModels() ([]AdminModel, error) {
	rows, err := db.Query(`SELECT id, data FROM models`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]AdminModel, 0)
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var m AdminModel
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			// Skip corrupt rows instead of failing the whole listing.
			slog.Default().Warn("skipping corrupt model row", "id", id, "error", err)
			continue
		}
		if m.ID == "" {
			m.ID = id
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (db *DB) CreateAdminModel(m AdminModel) error {
	if m.ID == "" {
		return errors.New("model id required")
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO models (id, data) VALUES (?, ?)`, m.ID, string(data))
	return err
}

func (db *DB) GetAdminModel(id string) (AdminModel, bool, error) {
	row := db.QueryRow(`SELECT data FROM models WHERE id = ?`, id)
	var data string
	if err := row.Scan(&data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AdminModel{}, false, nil
		}
		return AdminModel{}, false, err
	}
	var m AdminModel
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		return AdminModel{}, false, fmt.Errorf("invalid model %s: %w", id, err)
	}
	if m.ID == "" {
		m.ID = id
	}
	return m, true, nil
}

func (db *DB) DeleteAdminModel(id string) error {
	res, err := db.Exec(`DELETE FROM models WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type AdminApiKey struct {
	Name    string `json:"name"`
	KeyHash string `json:"-"`
	Role    string `json:"role"`
	Owner   string `json:"owner"`
}

func (db *DB) ListAdminApiKeys() ([]AdminApiKey, error) {
	rows, err := db.Query(`SELECT name, key_hash, role, owner FROM admin_api_keys`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]AdminApiKey, 0)
	for rows.Next() {
		var k AdminApiKey
		if err := rows.Scan(&k.Name, &k.KeyHash, &k.Role, &k.Owner); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (db *DB) CreateAdminApiKey(name, keyHash, role, owner string) error {
	_, err := db.Exec(`INSERT INTO admin_api_keys (name, key_hash, role, owner) VALUES (?, ?, ?, ?)`, name, keyHash, role, owner)
	return err
}

func (db *DB) DeleteAdminApiKey(name string) error {
	res, err := db.Exec(`DELETE FROM admin_api_keys WHERE name = ?`, name)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) GetAdminApiKey(name string) (AdminApiKey, bool, error) {
	row := db.QueryRow(`SELECT name, key_hash, role, owner FROM admin_api_keys WHERE name = ?`, name)
	var k AdminApiKey
	if err := row.Scan(&k.Name, &k.KeyHash, &k.Role, &k.Owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AdminApiKey{}, false, nil
		}
		return AdminApiKey{}, false, err
	}
	return k, true, nil
}

func (db *DB) GetAdminApiKeyByHash(hash string) (AdminApiKey, bool, error) {
	row := db.QueryRow(`SELECT name, key_hash, role, owner FROM admin_api_keys WHERE key_hash = ?`, hash)
	var k AdminApiKey
	if err := row.Scan(&k.Name, &k.KeyHash, &k.Role, &k.Owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AdminApiKey{}, false, nil
		}
		return AdminApiKey{}, false, err
	}
	return k, true, nil
}

// AdminProvider represents a provider stored in the database.
type AdminProvider struct {
	ID        string `json:"id"`
	Data      string `json:"-"` // JSON of config.ProviderConfig
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func (db *DB) ListAdminProviders() ([]AdminProvider, error) {
	rows, err := db.Query(`SELECT id, data, created_at, updated_at FROM providers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]AdminProvider, 0)
	for rows.Next() {
		var p AdminProvider
		if err := rows.Scan(&p.ID, &p.Data, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (db *DB) GetAdminProvider(id string) (AdminProvider, bool, error) {
	row := db.QueryRow(`SELECT id, data, created_at, updated_at FROM providers WHERE id = ?`, id)
	var p AdminProvider
	if err := row.Scan(&p.ID, &p.Data, &p.CreatedAt, &p.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AdminProvider{}, false, nil
		}
		return AdminProvider{}, false, err
	}
	return p, true, nil
}

func (db *DB) CreateAdminProvider(id, data string) error {
	_, err := db.Exec(`INSERT INTO providers (id, data, created_at, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, id, data)
	return err
}

func (db *DB) UpdateAdminProvider(id, data string) error {
	res, err := db.Exec(`UPDATE providers SET data = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, data, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) DeleteAdminProvider(id string) error {
	res, err := db.Exec(`DELETE FROM providers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) AdminProviderCount() (int, error) {
	row := db.QueryRow(`SELECT COUNT(*) FROM providers`)
	var n int
	if err := row.Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
