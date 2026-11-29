package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type DB struct {
	*sql.DB
}

func Open(path string) (*DB, error) {
	if path == "" {
		path = "gateway.db"
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	dsn := path
	if strings.Contains(dsn, "?") {
		dsn += "&_txlock=immediate"
	} else {
		dsn += "?_txlock=immediate"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Restrict DB file permissions; ignore errors for in-memory/missing paths.
	_ = os.Chmod(path, 0o600)
	db.SetMaxOpenConns(1)
	// Busy timeout + WAL for better concurrency.
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set busy_timeout: %w", err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set wal: %w", err)
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{DB: db}, nil
}

func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("migrate begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS runtime_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS admin_users (
			username TEXT PRIMARY KEY,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS models (
			id TEXT PRIMARY KEY,
			data TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS admin_api_keys (
			name TEXT PRIMARY KEY,
			key_hash TEXT NOT NULL UNIQUE,
			role TEXT NOT NULL,
			owner TEXT NOT NULL
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_admin_api_keys_hash ON admin_api_keys(key_hash);`,
		`CREATE TABLE IF NOT EXISTS setup_state (id INTEGER PRIMARY KEY CHECK (id = 1), done INTEGER NOT NULL DEFAULT 0);`,
		`INSERT OR IGNORE INTO setup_state (id, done) VALUES (1, 0);`,
	}
	for _, s := range stmts {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// Backfill columns for older databases first, only when missing.
	var tableExists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='admin_models'`).Scan(&tableExists); err != nil {
		return fmt.Errorf("migrate admin_models check: %w", err)
	}
	if tableExists > 0 {
		for _, col := range []string{"name", "family", "api_type", "url", "providers", "context_window", "max_tokens", "input_modalities", "output_modalities"} {
			var exists int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('admin_models') WHERE name = ?`, col).Scan(&exists); err != nil {
				return fmt.Errorf("migrate pragma admin_models: %w", err)
			}
			if exists == 0 {
				if _, err := tx.Exec(`ALTER TABLE admin_models ADD COLUMN ` + col + ` TEXT`); err != nil {
					if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") && !strings.Contains(strings.ToLower(err.Error()), "no such table") {
						return fmt.Errorf("migrate alter admin_models.%s: %w", col, err)
					}
				}
			}
		}
	}
	// Migrate legacy admin_models table into models (JSON) if present.
	var legacyCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='admin_models'`).Scan(&legacyCount); err != nil {
		return fmt.Errorf("migrate legacy check: %w", err)
	}
	if legacyCount > 0 {
		// Detect available columns dynamically.
		cols := map[string]bool{}
		crows, err := tx.Query(`SELECT name FROM pragma_table_info('admin_models')`)
		if err != nil {
			return fmt.Errorf("migrate pragma admin_models: %w", err)
		}
		for crows.Next() {
			var c string
			if err := crows.Scan(&c); err != nil {
				_ = crows.Close()
				return fmt.Errorf("migrate pragma scan: %w", err)
			}
			cols[c] = true
		}
		_ = crows.Close()
		if err := crows.Err(); err != nil {
			return fmt.Errorf("migrate pragma rows: %w", err)
		}
		args := []string{"'id', CAST(id AS TEXT)"}
		if cols["name"] {
			args = append(args, "'name', COALESCE(name,'')")
		}
		if cols["family"] {
			args = append(args, "'family', COALESCE(family,'')")
		}
		if cols["api_type"] {
			args = append(args, "'api_type', COALESCE(api_type,'')")
		}
		if cols["url"] {
			args = append(args, "'url', COALESCE(url,'')")
		}
		if cols["providers"] {
			args = append(args, "'providers', CASE WHEN providers IS NULL OR TRIM(providers)='' OR json_valid(providers)=0 THEN json('[]') ELSE json(providers) END")
		}
		if cols["context_window"] {
			args = append(args, "'context_window', CAST(COALESCE(context_window,0) AS INTEGER)")
		}
		if cols["max_tokens"] {
			args = append(args, "'max_tokens', CAST(COALESCE(max_tokens,0) AS INTEGER)")
		}
		if cols["input_modalities"] {
			args = append(args, "'input_modalities', CASE WHEN input_modalities IS NULL OR TRIM(input_modalities)='' OR json_valid(input_modalities)=0 THEN json('[]') ELSE json(input_modalities) END")
		}
		if cols["output_modalities"] {
			args = append(args, "'output_modalities', CASE WHEN output_modalities IS NULL OR TRIM(output_modalities)='' OR json_valid(output_modalities)=0 THEN json('[]') ELSE json(output_modalities) END")
		}
		sqlStmt := `INSERT OR IGNORE INTO models (id, data) SELECT id, json_object(` + strings.Join(args, ", ") + `) FROM admin_models`
		if _, err := tx.Exec(sqlStmt); err != nil {
			return fmt.Errorf("migrate legacy models: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate commit: %w", err)
	}
	return nil
}

func (db *DB) Close() error { return db.DB.Close() }
