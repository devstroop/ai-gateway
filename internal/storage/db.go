package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// DB wraps *sql.DB. The field is embedded (anonymous) so convenience methods
// (Ping, Close, pool tuning, Stats, BeginTx, ...) stay promoted, but it is
// unexported (sqlDB) so external callers cannot reach the raw *sql.DB and
// bypass placeholder rebinding. SQL-executing methods (Exec, Query, QueryRow,
// Prepare and their Context variants) are overridden on *DB and *Tx to rebind
// '?' -> '$n' for Postgres, so callers must use those rather than reaching
// through the embedded field.
type sqlDB = *sql.DB

type DB struct {
	sqlDB
	Driver string
}

// Close releases the underlying connection pool.
func (db *DB) Close() error { return db.sqlDB.Close() }

// Ping verifies the connection is alive.
func (db *DB) Ping() error { return db.sqlDB.Ping() }

// dsnInfo describes the on-disk target of a SQLite DSN.
type dsnInfo struct {
	path     string
	hasFile  bool
	readOnly bool
}

// parseDSN extracts the on-disk target path from a SQLite DSN so permissions
// can be hardened on the file SQLite actually opens. It handles URI-style DSNs
// ("file:..."), percent-decoding, and the query parameters that affect whether
// a file is used at all. In-memory databases and DSNs whose target cannot be
// determined (e.g. non-local authorities, which SQLite rejects) report
// hasFile=false.
func parseDSN(dsn string) dsnInfo {
	if dsn == "" {
		return dsnInfo{}
	}
	p := dsn
	isURI := false
	if strings.HasPrefix(p, "file:") {
		isURI = true
		p = strings.TrimPrefix(p, "file:")
	}
	// Split off the query string.
	var query string
	if i := strings.IndexByte(p, '?'); i >= 0 {
		query = p[i+1:]
		p = p[:i]
	}
	// Handle the URI authority component (file://host/path).
	if isURI && strings.HasPrefix(p, "//") {
		rest := strings.TrimPrefix(p, "//")
		authority := rest
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			authority = rest[:slash]
			p = rest[slash:]
		} else {
			p = ""
		}
		// SQLite only accepts an empty or "localhost" authority; anything else
		// is rejected, so do not harden a path that will never be opened.
		if authority != "" && authority != "localhost" {
			return dsnInfo{}
		}
	}
	// URI filenames are percent-encoded; decode so we harden the real path.
	if isURI {
		if dec, err := url.PathUnescape(p); err == nil {
			p = dec
		}
	}
	// Extract the mode defensively. url.ParseQuery drops any key=value pair
	// containing a semicolon (which SQLite accepts), so a semicolon inside the
	// mode value itself would silently lose the mode. Scan the raw query for
	// the mode token instead, so read-only/memory DSNs are never misclassified.
	readOnly := false
	switch dsnMode(query) {
	case "memory":
		return dsnInfo{}
	case "ro":
		readOnly = true
	}
	if p == "" || p == ":memory:" {
		return dsnInfo{}
	}
	return dsnInfo{path: p, hasFile: true, readOnly: readOnly}
}

// dsnMode returns the value of the "mode" query parameter, tolerating values
// that url.ParseQuery would reject (e.g. those containing a semicolon).
//
// SQLite separates query parameters with '&' only; a ';' is not a separator,
// so it can only appear inside a value. We therefore split on '&' alone and
// match the exact "mode" key, which means a semicolon inside another
// parameter's value (e.g. "vfs=foo;mode=memory") can never fabricate a mode.
// When the mode value itself contains a semicolon (e.g. "mode=ro;foo") the
// leading token is used, since SQLite would reject the remainder anyway.
func dsnMode(query string) string {
	for _, part := range strings.Split(query, "&") {
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if k, err := url.QueryUnescape(key); err == nil {
			key = k
		}
		if key != "mode" {
			continue
		}
		if i := strings.IndexByte(val, ';'); i >= 0 {
			val = val[:i]
		}
		if v, err := url.QueryUnescape(val); err == nil {
			val = v
		}
		return val
	}
	return ""
}

// hardenPath creates the DB file with restrictive permissions and, when it
// creates the containing directory itself, makes that directory private. It
// deliberately avoids chmod-ing pre-existing directories, which may be shared
// or owned by another user, and never mutates process-global state (umask).
// When readOnly is set the file is not pre-created.
func hardenPath(path string, readOnly bool) error {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
			if readOnly {
				// Do not create directories for a read-only connection.
				return nil
			}
			// We are creating the directory, so it is dedicated to the DB and
			// safe to make private. This also protects sidecar files created
			// later, regardless of the process umask.
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return fmt.Errorf("create db dir: %w", err)
			}
		} else if statErr != nil {
			return fmt.Errorf("stat db dir: %w", statErr)
		}
		// Pre-existing directories are left untouched: chmod-ing them could
		// fail (not owned by us) or tighten a directory shared with other
		// services. Sidecar files are tightened explicitly after WAL is
		// enabled (see hardenSidecars) to cover this case.
	}
	if readOnly {
		return nil
	}
	// Pre-create the database file with restrictive permissions so it is never
	// world-readable, independent of the process umask.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("create db file: %w", err)
	}
	return f.Close()
}

// hardenSidecars tightens the DB file and its SQLite sidecar files. It is
// best-effort: files that do not exist yet are ignored, and a later call after
// migration catches any created in the meantime. Chmod failures are logged so
// permission problems are observable rather than silent.
func hardenSidecars(path string) {
	chmodLogged(path, 0o600)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		chmodLogged(path+suffix, 0o600)
	}
}

// hardenReadOnly restricts permissions for a read-only connection. The main
// database file is never modified unless hardenMain is set: a read-only open
// must not change a shared database, since a snapshot may be intentionally
// world-writable so other processes can write to it. When hardenMain is set,
// only the "other" write bit is cleared (see hardenMainWritable). Sidecar files
// are transient artifacts of this connection, so their "other" bits are always
// cleared.
func hardenReadOnly(path string, hardenMain bool) {
	if hardenMain {
		hardenMainWritable(path)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		chmodIfExposed(path + suffix)
	}
}

// hardenMainWritable clears the "other" write bit of the main database file
// when it is world-writable, leaving every other bit untouched (0666 -> 0664).
// It is opt-in (see Options.HardenReadOnlyMain) because it mutates a file a
// read-only connection would otherwise leave alone.
//
// Note that group write is deliberately preserved: a group-shared database
// (e.g. 0664) is a supported deployment, and any member of that group is
// trusted to write it. Operators who do not share the database via a group
// should create it 0600 instead.
func hardenMainWritable(path string) {
	// warn=true: hardening was explicitly requested, so a failure to apply it
	// is worth surfacing rather than hiding at Debug.
	chmodPathMask(path, 0o002, func(mode os.FileMode) bool {
		return mode&0o002 != 0
	}, true)
}

// chmodMode returns the permission and special bits of fi, suitable for passing
// to os.Chmod. Unlike fi.Mode().Perm() it preserves setuid/setgid/sticky bits,
// so restricting "other" access does not silently clear them.
func chmodMode(fi os.FileInfo) os.FileMode {
	return fi.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
}

// chmodIfExposed clears the "other" permission bits of path when it grants any
// permission to "other". It preserves owner, group, and special bits, so a
// 0644 file becomes 0640 (not 0600) and a 0444 file becomes 0440 (never gaining
// owner write). Files that do not exist are ignored; stat failures are logged
// at Debug.
func chmodIfExposed(path string) {
	chmodPathMask(path, 0o007, func(mode os.FileMode) bool {
		return mode&0o007 != 0
	}, false)
}

// chmodPathMask clears the bits in mask from path's mode when shouldClear
// reports true for the current mode. shouldClear receives the full mode
// (permission and special bits), so a mask containing special bits behaves as
// expected.
//
// On Unix the mode is read and the change applied through the same file
// descriptor, so a concurrent rename or chmod of the path cannot cause a stale
// mode to be written to a different inode. That guarantee does not hold on
// Windows, where os.File.Chmod re-resolves the file name.
//
// If the file cannot be opened for reading (e.g. it is write-only, mode 0202,
// or world-writable with no owner read bit) the function retries with a
// write-only descriptor: fchmod does not require read access, so the
// descriptor guarantee is preserved for exactly the files this is meant to
// protect. Only when the file cannot be opened at all does it fall back to
// stat+chmod by path, which reintroduces the stat/chmod race. That fallback is
// attempted for every non-ENOENT open failure, including transient ones like
// EMFILE: leaving a world-writable database unhardened because of a temporary
// fd shortage would fail open on a security setting. Files that do not exist
// are ignored; failures are logged at Debug, or at Warn when warn is set, and
// only once per file (after the retry has also failed).
//
// A read-only filesystem (EROFS) is special: the mode cannot be changed now,
// but the on-disk mode is unchanged, so remounting read-write (or mounting the
// volume elsewhere) would expose the file again. It therefore warns once per
// path when hardening was requested, rather than on every startup, and stays
// at Debug for best-effort sidecar hardening.
func chmodPathMask(path string, mask os.FileMode, shouldClear func(os.FileMode) bool, warn bool) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		// Write-only file: fchmod needs no read access, so keep the
		// descriptor-based guarantee instead of going straight to a path.
		// Only a permission error can be fixed by retrying write-only; other
		// errors (EMFILE, ELOOP, ...) go straight to the path fallback.
		if errors.Is(err, os.ErrPermission) {
			f, err = os.OpenFile(path, os.O_WRONLY, 0)
		}
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return
			}
			// Last resort: the file cannot be opened at all, so stat+chmod by
			// path is the only way to harden it. Report the outcome exactly
			// once: silence when the fallback succeeds, and a single warning
			// naming both causes when it fails, so the operator learns the
			// file was left unhardened rather than only that it could not be
			// opened.
			//
			// Permission failures (EPERM/EACCES) are reported even though
			// isExpectedChmodError normally downgrades them: the file is known
			// to be exposed and the caller explicitly asked for hardening, so
			// silence would hide a real failure to harden.
			//
			// A read-only filesystem (EROFS) is reported once per path rather
			// than on every startup, because the condition is persistent but
			// the file stays exposed if the volume is later remounted
			// read-write. ENOTSUP is deliberately not treated this way: it only
			// means chmod is unsupported, so the file may still be writable by
			// anyone and must be reported as left unhardened.
			openErr := err
			if ferr := chmodPathMaskByPathFn(path, mask, shouldClear); ferr != nil {
				if errors.Is(ferr, os.ErrNotExist) {
					return
				}
				if isReadOnlyFilesystemError(ferr) {
					if warn {
						logChmodIssueOnce("cannot harden db file permissions: filesystem is read-only; file stays exposed if remounted read-write", path, ferr)
					} else {
						slog.Default().Debug("cannot harden db file permissions: filesystem is read-only",
							"path", path, "error", ferr)
					}
					return
				}
				logChmodIssue(warn, "cannot harden db file permissions; file left unhardened", path,
					fmt.Errorf("open: %w; fallback: %w", openErr, ferr))
			}
			return
		}
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		logChmodIssue(warn, "cannot stat db file for permission check", path, err)
		return
	}
	mode := chmodMode(fi)
	if !shouldClear(mode) {
		return
	}
	chmodFileLogged(f, path, mode&^mask)
}

// chmodPathMaskByPathFn is the stat+chmod fallback used only when the file
// cannot be opened at all. It cannot avoid the stat/chmod race, but it works
// for files the process owns yet cannot open. It returns an error instead of
// logging so the caller can report the whole outcome in a single line; a
// missing file is not an error (sidecars are created lazily).
//
// It is a variable so tests can inject a specific failure (e.g. EROFS) without
// needing a real read-only mount.
var chmodPathMaskByPathFn = chmodPathMaskByPathImpl

func chmodPathMaskByPathImpl(path string, mask os.FileMode, shouldClear func(os.FileMode) bool) error {
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat: %w", err)
	}
	mode := chmodMode(fi)
	if !shouldClear(mode) {
		return nil
	}
	return chmodFileErr(nil, path, mode&^mask)
}

// logChmodIssue logs a permission-check failure at Warn when the caller
// requested hardening, otherwise at Debug.
func logChmodIssue(warn bool, msg, path string, err error) {
	if warn {
		slog.Default().Warn(msg, "path", path, "error", err)
		return
	}
	slog.Default().Debug(msg, "path", path, "error", err)
}

// chmodWarned records paths that have already produced a permission warning so
// a persistent condition (e.g. a read-only filesystem) warns once instead of
// on every startup. The number of distinct database paths is tiny (the main
// file plus three sidecars), so the map does not need eviction.
var chmodWarned sync.Map

// logChmodIssueOnce logs at Warn the first time it is called for path and is
// silent afterwards.
func logChmodIssueOnce(msg, path string, err error) {
	if _, loaded := chmodWarned.LoadOrStore(path, struct{}{}); loaded {
		return
	}
	slog.Default().Warn(msg, "path", path, "error", err)
}

// chmodLogged chmods path, ignoring "not exist" (sidecars are created lazily).
// Permission errors (EPERM/EACCES) are expected for files we do not own, and
// EROFS/ENOTSUP are expected on read-only filesystems/mounts (a common place
// for read-only databases), so both are logged at Debug to avoid flooding logs
// on every Open; other failures are logged at Warn.
func chmodLogged(path string, mode os.FileMode) {
	chmodFileLogged(nil, path, mode)
}

// chmodFileLogged applies mode to f when non-nil, otherwise to path, and logs
// the outcome. Using the already-open descriptor avoids a stat/chmod race
// where the path is replaced between the permission check and the change.
func chmodFileLogged(f *os.File, path string, mode os.FileMode) {
	err := chmodFileErr(f, path, mode)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return
	}
	if isExpectedChmodError(err) {
		slog.Default().Debug("cannot restrict db file permissions", "path", path, "error", err)
		return
	}
	slog.Default().Warn("failed to restrict db file permissions", "path", path, "error", err)
}

// chmodFileErr applies mode to f when non-nil, otherwise to path, and returns
// the raw error so callers that report the outcome themselves can do so once.
func chmodFileErr(f *os.File, path string, mode os.FileMode) error {
	if f != nil {
		return f.Chmod(mode)
	}
	return os.Chmod(path, mode)
}

// Options controls optional permission-hardening behavior for OpenWithOptions.
type Options struct {
	// HardenReadOnlyMain clears the world-write bit on the main database file
	// when opening a read-only DSN. It is off by default because a read-only
	// connection must not modify a shared database: a snapshot may be
	// intentionally world-writable so other processes can write to it.
	// Enable it when the database is not shared for writing and you want
	// defense-in-depth against local tampering.
	HardenReadOnlyMain bool
}

// Open opens the SQLite database at path with default options. See
// OpenWithOptions.
func Open(path string) (*DB, error) {
	return OpenWithOptions(path, Options{})
}

// OpenWithOptions opens the SQLite database at path, hardening file
// permissions according to opts.
func OpenWithOptions(path string, opts Options) (*DB, error) {
	return OpenWithDriver("sqlite", path, opts)
}

// OpenWithDriver opens a database using the given driver ("sqlite" or
// "postgres"). For sqlite, path is a file path or "file:" DSN; for postgres,
// path is a connection URL/string.
func OpenWithDriver(driver, path string, opts Options) (*DB, error) {
	driver = strings.TrimSpace(strings.ToLower(driver))
	if driver == "" {
		driver = "sqlite"
	}
	if path == "" {
		if driver == "sqlite" {
			path = "gateway.db"
		} else {
			return nil, errors.New("database url required for postgres")
		}
	}
	if driver == "postgres" {
		return openPostgres(path)
	}
	// sqlite path below
	info := parseDSN(path)
	// Determine the on-disk target (if any) so we can harden permissions
	// without mutating process-global state like the umask.
	if info.hasFile {
		if err := hardenPath(info.path, info.readOnly); err != nil {
			return nil, err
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
	// Permissions are hardened above via hardenPath/hardenSidecars, which
	// operate on the parsed on-disk path and respect read-only mode. Do not
	// chmod the raw DSN here: it is not a filesystem path, and doing so would
	// also mutate the main DB in read-only mode.
	db.SetMaxOpenConns(1)
	// Busy timeout + WAL for better concurrency.
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set busy_timeout: %w", err)
	}
	// A read-only connection cannot change the journal mode or run migrations,
	// so skip both; the schema is expected to already exist.
	if !info.readOnly {
		if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("set wal: %w", err)
		}
		// Tighten the DB and sidecar files immediately after WAL is enabled,
		// before migration writes any data, so they are never world-readable
		// even in a pre-existing directory.
		if info.hasFile {
			hardenSidecars(info.path)
		}
		// Ensure sidecars created during migration are tightened even if
		// migration fails partway through.
		defer func() {
			if info.hasFile {
				hardenSidecars(info.path)
			}
		}()
		if err := migrate(db); err != nil {
			_ = db.Close()
			return nil, err
		}
	} else {
		// A read-only connection cannot change the journal mode or run
		// migrations, so skip both; the schema is expected to already exist.
		// Ping forces the lazy connection open so a missing or unreadable DB
		// fails fast here instead of at the first query. It does not verify
		// the schema: an un-migrated DB still passes and fails later.
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping read-only db: %w", err)
		}
		// Read-only connections must not modify the main database file: it may
		// be an intentionally shared snapshot (e.g. world-writable, so other
		// processes can write to it). Clearing the world-write bit is therefore
		// opt-in via Options.HardenReadOnlyMain. Sidecars are transient
		// artifacts of this connection and are always restricted. Both are
		// gated on ownership so we never chmod files belonging to another user.
		if info.hasFile && ownedByUs(info.path) {
			hardenReadOnly(info.path, opts.HardenReadOnlyMain)
		}
	}
	return &DB{sqlDB: db, Driver: "sqlite"}, nil
}

func openPostgres(dsn string) (*DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	wrapped := &DB{sqlDB: db, Driver: "postgres"}
	if err := wrapped.migratePostgres(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return wrapped, nil
}

// migratePostgres creates the schema on Postgres. Mirrors migrate() but uses
// Postgres-compatible DDL and skips the SQLite-only legacy backfill.
//
// Table set must stay in parity with migrate() (runtime_settings, admin_users,
// models, admin_api_keys, setup_state, providers); verified by
// TestMigrationTableParity (storage) when TEST_DATABASE_URL is set.
func (db *DB) migratePostgres() error {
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
		`CREATE TABLE IF NOT EXISTS setup_state (id INTEGER PRIMARY KEY CHECK (id = 1), done INTEGER NOT NULL DEFAULT 0);`,
		`INSERT INTO setup_state (id, done) VALUES (1, 0) ON CONFLICT (id) DO NOTHING;`,
		`CREATE TABLE IF NOT EXISTS providers (
			id TEXT PRIMARY KEY,
			data TEXT NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("migrate postgres: %w", err)
		}
	}
	return nil
}

// Rebind converts "?" placeholders to driver-specific form. No-op for sqlite.
func (db *DB) Rebind(q string) string {
	if db == nil || db.Driver != "postgres" {
		return q
	}
	return rebindPostgres(q)
}

// rebindPostgres converts "?" placeholders to "$1, $2, ..." for postgres,
// leaving "?" inside string literals, quoted identifiers, and SQL comments
// untouched.
func rebindPostgres(q string) string {
	var b strings.Builder
	n := 0
	i := 0
	for i < len(q) {
		// Line comment: -- ... EOL
		if i+1 < len(q) && q[i] == '-' && q[i+1] == '-' {
			j := strings.IndexByte(q[i:], '\n')
			if j < 0 {
				b.WriteString(q[i:])
				i = len(q)
				continue
			}
			b.WriteString(q[i : i+j+1])
			i += j + 1
			continue
		}
		// Block comment: /* ... */
		if i+1 < len(q) && q[i] == '/' && q[i+1] == '*' {
			j := strings.Index(q[i:], "*/")
			if j < 0 {
				b.WriteString(q[i:])
				i = len(q)
				continue
			}
			b.WriteString(q[i : i+j+2])
			i += j + 2
			continue
		}
		// Dollar-quoted string: $tag$ ... $tag$
		if q[i] == '$' {
			if tag, ok := readDollarTag(q, i); ok {
				end := strings.Index(q[i+len(tag):], tag)
				if end >= 0 {
					b.WriteString(q[i : i+len(tag)+end+len(tag)])
					i += len(tag) + end + len(tag)
					continue
				}
				// No closing tag: treat the '$' as a literal and advance.
				b.WriteByte(q[i])
				i++
				continue
			}
		}
		// Double-quoted identifier: "..." with "" escape.
		if q[i] == '"' {
			b.WriteByte(q[i])
			i++
			for i < len(q) {
				b.WriteByte(q[i])
				if q[i] == '"' {
					if i+1 < len(q) && q[i+1] == '"' {
						b.WriteByte(q[i+1])
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		// Single-quoted string: '...' with '' escape.
		if q[i] == '\'' {
			b.WriteByte(q[i])
			i++
			for i < len(q) {
				b.WriteByte(q[i])
				if q[i] == '\'' {
					if i+1 < len(q) && q[i+1] == '\'' {
						b.WriteByte(q[i+1])
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		if q[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(itoa(n))
			i++
			continue
		}
		b.WriteByte(q[i])
		i++
	}
	return b.String()
}

// readDollarTag reads a dollar-quote tag starting at i (e.g. $$ or $foo$).
// Returns the full tag (including both $) and true if valid.
func readDollarTag(q string, i int) (string, bool) {
	if i >= len(q) || q[i] != '$' {
		return "", false
	}
	j := i + 1
	for j < len(q) && (isIdentChar(q[j])) {
		j++
	}
	if j < len(q) && q[j] == '$' && j > i {
		return q[i : j+1], true
	}
	// $$ case
	if i+1 < len(q) && q[i+1] == '$' {
		return "$$", true
	}
	return "", false
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// Exec/Query/QueryRow overrides apply placeholder rebinding automatically.
func (db *DB) Exec(query string, args ...any) (sql.Result, error) {
	return db.sqlDB.Exec(db.Rebind(query), args...)
}
func (db *DB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return db.sqlDB.ExecContext(ctx, db.Rebind(query), args...)
}
func (db *DB) Query(query string, args ...any) (*sql.Rows, error) {
	return db.sqlDB.Query(db.Rebind(query), args...)
}
func (db *DB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return db.sqlDB.QueryContext(ctx, db.Rebind(query), args...)
}
func (db *DB) QueryRow(query string, args ...any) *sql.Row {
	return db.sqlDB.QueryRow(db.Rebind(query), args...)
}
func (db *DB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return db.sqlDB.QueryRowContext(ctx, db.Rebind(query), args...)
}
func (db *DB) Prepare(query string) (*sql.Stmt, error) {
	return db.sqlDB.Prepare(db.Rebind(query))
}
func (db *DB) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return db.sqlDB.PrepareContext(ctx, db.Rebind(query))
}

// Begin starts a transaction whose Exec/Query/QueryRow statements are rebound
// automatically, so callers never have to call Rebind by hand.
func (db *DB) Begin() (*Tx, error) {
	return db.BeginTx(context.Background(), nil)
}

// BeginTx is the context-aware variant of Begin; it also returns a *Tx so
// placeholders are rebound.
func (db *DB) BeginTx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	tx, err := db.sqlDB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &Tx{tx: tx, db: db}, nil
}

// Tx wraps *sql.Tx and applies placeholder rebinding automatically.
type Tx struct {
	tx *sql.Tx
	db *DB
}

func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return t.tx.Exec(t.db.Rebind(query), args...)
}
func (t *Tx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(ctx, t.db.Rebind(query), args...)
}
func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return t.tx.Query(t.db.Rebind(query), args...)
}
func (t *Tx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(ctx, t.db.Rebind(query), args...)
}
func (t *Tx) QueryRow(query string, args ...any) *sql.Row {
	return t.tx.QueryRow(t.db.Rebind(query), args...)
}
func (t *Tx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, t.db.Rebind(query), args...)
}
func (t *Tx) Prepare(query string) (*sql.Stmt, error) {
	return t.tx.Prepare(t.db.Rebind(query))
}
func (t *Tx) Commit() error   { return t.tx.Commit() }
func (t *Tx) Rollback() error { return t.tx.Rollback() }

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
		`CREATE TABLE IF NOT EXISTS providers (
			id TEXT PRIMARY KEY,
			data TEXT NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);`,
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
