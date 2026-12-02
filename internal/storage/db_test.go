package storage

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// requireUnixPerms skips tests that assert exact Unix permission bits. On
// Windows os.Chmod only honors the read-only attribute and os.Stat reports
// 0666/0444 for ModePerm, so those assertions cannot hold there.
func requireUnixPerms(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("exact Unix permission bits are not representable on Windows")
	}
}

func TestParseDSN(t *testing.T) {
	tests := []struct {
		name     string
		dsn      string
		wantPath string
		wantFile bool
		wantRO   bool
	}{
		{name: "empty", dsn: "", wantFile: false},
		{name: "plain path", dsn: "gateway.db", wantPath: "gateway.db", wantFile: true},
		{name: "absolute path", dsn: "/var/lib/gateway.db", wantPath: "/var/lib/gateway.db", wantFile: true},
		{name: "memory colon", dsn: ":memory:", wantFile: false},
		{name: "uri plain", dsn: "file:gateway.db", wantPath: "gateway.db", wantFile: true},
		{name: "uri with query", dsn: "file:gateway.db?cache=shared", wantPath: "gateway.db", wantFile: true},
		{name: "uri percent-encoded", dsn: "file:/var/lib/gate%20way.db", wantPath: "/var/lib/gate way.db", wantFile: true},
		{name: "uri localhost authority", dsn: "file://localhost/var/lib/gateway.db", wantPath: "/var/lib/gateway.db", wantFile: true},
		{name: "uri foreign authority rejected", dsn: "file://example.com/var/lib/gateway.db", wantFile: false},
		{name: "mode memory", dsn: "file:gateway.db?mode=memory", wantFile: false},
		{name: "mode ro", dsn: "file:gateway.db?mode=ro", wantPath: "gateway.db", wantFile: true, wantRO: true},
		{name: "mode rw", dsn: "file:gateway.db?mode=rw", wantPath: "gateway.db", wantFile: true},
		// Substring in an unrelated value must not be mistaken for the mode.
		{name: "mode substring in vfs", dsn: "file:gateway.db?vfs=mode=memory", wantPath: "gateway.db", wantFile: true},
		{name: "mode substring in cache", dsn: "file:gateway.db?cache=mode=ro", wantPath: "gateway.db", wantFile: true},
		// ParseQuery reports an error for a semicolon in a value, but still
		// returns the parsed mode; it must not be silently dropped.
		{name: "mode ro with semicolon value", dsn: "file:gateway.db?mode=ro&vfs=foo;bar", wantPath: "gateway.db", wantFile: true, wantRO: true},
		{name: "mode memory with semicolon value", dsn: "file:gateway.db?mode=memory&vfs=foo;bar", wantFile: false},
		// A semicolon inside the mode value itself must still be detected.
		{name: "mode ro with semicolon in mode", dsn: "file:gateway.db?mode=ro;foo", wantPath: "gateway.db", wantFile: true, wantRO: true},
		{name: "mode memory with semicolon in mode", dsn: "file:gateway.db?mode=memory;foo", wantFile: false},
		// A semicolon inside another parameter's value must not fabricate a
		// mode: SQLite does not treat ';' as a separator.
		{name: "semicolon injects mode in vfs", dsn: "file:gateway.db?vfs=foo;mode=memory", wantPath: "gateway.db", wantFile: true},
		{name: "semicolon injects ro in cache", dsn: "file:gateway.db?cache=foo;mode=ro", wantPath: "gateway.db", wantFile: true},
		// Percent-encoded mode value is decoded before comparison.
		{name: "mode percent-encoded ro", dsn: "file:gateway.db?mode=%72o", wantPath: "gateway.db", wantFile: true, wantRO: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseDSN(tt.dsn)
			if got.hasFile != tt.wantFile {
				t.Fatalf("hasFile = %v, want %v", got.hasFile, tt.wantFile)
			}
			if got.path != tt.wantPath {
				t.Fatalf("path = %q, want %q", got.path, tt.wantPath)
			}
			if got.readOnly != tt.wantRO {
				t.Fatalf("readOnly = %v, want %v", got.readOnly, tt.wantRO)
			}
		})
	}
}

func TestOpenCreatesPrivateFile(t *testing.T) {
	requireUnixPerms(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "gateway.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat db: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("db perm = %o, want 600", perm)
	}
	// The directory we created should be private.
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("dir perm = %o, want 700", perm)
	}
	// Sidecar files created by WAL setup must also be private.
	for _, suffix := range []string{"-wal", "-shm"} {
		si, err := os.Stat(path + suffix)
		if err != nil {
			// A sidecar may not exist if WAL was checkpointed; skip it.
			continue
		}
		if perm := si.Mode().Perm(); perm != 0o600 {
			t.Fatalf("%s perm = %o, want 600", suffix, perm)
		}
	}
}

func TestOpenReadOnlyDoesNotCreate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.db")
	// mode=ro against a non-existent file must not pre-create it.
	if _, err := Open("file:" + path + "?mode=ro"); err == nil {
		t.Fatal("expected error opening non-existent read-only db")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("read-only open created file: %v", err)
	}
}

func TestOpenReadOnlyMainFilePermissions(t *testing.T) {
	requireUnixPerms(t)
	tests := []struct {
		name       string
		seed       os.FileMode
		hardenMain bool
		want       os.FileMode
	}{
		// By default a read-only open never modifies the main file, even when
		// it is world-writable: a shared snapshot may be intentionally so.
		{name: "world writable untouched by default", seed: 0o666, want: 0o666},
		{name: "world readable untouched by default", seed: 0o644, want: 0o644},
		{name: "group shared untouched by default", seed: 0o640, want: 0o640},
		{name: "already private untouched by default", seed: 0o600, want: 0o600},
		// Opting in clears only the "other" write bit, preserving world read
		// and group write.
		{name: "opt-in clears other write", seed: 0o666, hardenMain: true, want: 0o664},
		{name: "opt-in leaves world readable", seed: 0o644, hardenMain: true, want: 0o644},
		{name: "opt-in leaves group writable", seed: 0o664, hardenMain: true, want: 0o664},
		{name: "opt-in leaves private", seed: 0o600, hardenMain: true, want: 0o600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gateway.db")
			if err := os.WriteFile(path, nil, tt.seed); err != nil {
				t.Fatalf("seed db: %v", err)
			}
			if err := os.Chmod(path, tt.seed); err != nil {
				t.Fatalf("chmod seed: %v", err)
			}
			db, err := OpenWithOptions("file:"+path+"?mode=ro", Options{HardenReadOnlyMain: tt.hardenMain})
			if err != nil {
				t.Fatalf("Open read-only: %v", err)
			}
			defer func() { _ = db.Close() }()

			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat db: %v", err)
			}
			if perm := info.Mode().Perm(); perm != tt.want {
				t.Fatalf("read-only db perm = %o, want %o", perm, tt.want)
			}
		})
	}
}

func TestOpenReadOnlyHardensSidecarsOnly(t *testing.T) {
	requireUnixPerms(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed db: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod db: %v", err)
	}
	// Seed all three sidecars world-readable.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.WriteFile(path+suffix, nil, 0o644); err != nil {
			t.Fatalf("seed %s: %v", suffix, err)
		}
		if err := os.Chmod(path+suffix, 0o644); err != nil {
			t.Fatalf("chmod %s: %v", suffix, err)
		}
	}
	db, err := Open("file:" + path + "?mode=ro")
	if err != nil {
		t.Fatalf("Open read-only: %v", err)
	}
	defer func() { _ = db.Close() }()

	// The main file keeps its world-read bit.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat db: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("main db perm = %o, want 644", perm)
	}
	// Sidecars lose their "other" bits but keep group read.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		si, err := os.Stat(path + suffix)
		if err != nil {
			t.Fatalf("stat %s: %v", suffix, err)
		}
		if perm := si.Mode().Perm(); perm != 0o640 {
			t.Fatalf("%s perm = %o, want 640", suffix, perm)
		}
	}
}

func TestChmodIfExposedClearsOnlyOtherBits(t *testing.T) {
	requireUnixPerms(t)
	tests := []struct {
		name string
		seed os.FileMode
		want os.FileMode
	}{
		{name: "world readable keeps group", seed: 0o644, want: 0o640},
		{name: "read-only file never gains owner write", seed: 0o444, want: 0o440},
		{name: "group shared untouched", seed: 0o640, want: 0o640},
		{name: "already private untouched", seed: 0o600, want: 0o600},
		{name: "world writable cleared", seed: 0o666, want: 0o660},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sidecar")
			if err := os.WriteFile(path, nil, tt.seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if err := os.Chmod(path, tt.seed); err != nil {
				t.Fatalf("chmod seed: %v", err)
			}
			chmodIfExposed(path)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if perm := info.Mode().Perm(); perm != tt.want {
				t.Fatalf("perm = %o, want %o", perm, tt.want)
			}
		})
	}
}

func TestChmodIfExposedPreservesSpecialBits(t *testing.T) {
	requireUnixPerms(t)
	path := filepath.Join(t.TempDir(), "sidecar")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Set the setgid bit alongside world read. Some filesystems silently drop
	// it; skip rather than fail if the seed did not stick.
	if err := os.Chmod(path, 0o644|os.ModeSetgid); err != nil {
		t.Skipf("cannot set setgid bit: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if before.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve the setgid bit")
	}

	chmodIfExposed(path)

	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if after.Mode()&os.ModeSetgid == 0 {
		t.Fatal("setgid bit was cleared")
	}
	if perm := after.Mode().Perm(); perm != 0o640 {
		t.Fatalf("perm = %o, want 640", perm)
	}
}

func TestChmodPathMaskAppliesToOpenDescriptor(t *testing.T) {
	requireUnixPerms(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "sidecar")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod seed: %v", err)
	}
	// Replace the path with a different file after the descriptor is opened.
	// The chmod must apply to the originally opened inode, not the new one.
	orig := filepath.Join(dir, "orig")
	if err := os.Rename(path, orig); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed replacement: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod replacement: %v", err)
	}

	// chmodIfExposed opens by path, so it acts on the replacement; verify the
	// descriptor-based helper instead, which is what the race fix relies on.
	f, err := os.Open(orig)
	if err != nil {
		t.Fatalf("open orig: %v", err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		t.Fatalf("stat orig: %v", err)
	}
	chmodFileLogged(f, orig, chmodMode(fi)&^0o007)

	oi, err := os.Stat(orig)
	if err != nil {
		t.Fatalf("stat orig: %v", err)
	}
	if perm := oi.Mode().Perm(); perm != 0o640 {
		t.Fatalf("orig perm = %o, want 640", perm)
	}
	// The replacement file must be untouched.
	ri, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat replacement: %v", err)
	}
	if perm := ri.Mode().Perm(); perm != 0o644 {
		t.Fatalf("replacement perm = %o, want 644 (must be untouched)", perm)
	}
}

// TestChmodPathMaskUsesProductionEntryPoint exercises chmodPathMask itself, so
// a regression back to stat-by-path plus os.Chmod is caught.
func TestChmodPathMaskUsesProductionEntryPoint(t *testing.T) {
	requireUnixPerms(t)
	path := filepath.Join(t.TempDir(), "sidecar")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod seed: %v", err)
	}

	chmodPathMask(path, 0o007, func(mode os.FileMode) bool {
		return mode&0o007 != 0
	}, false)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Fatalf("perm = %o, want 640", perm)
	}
}

// TestChmodPathMaskHardensUnreadableFile covers the write-only case: a file the
// process owns but cannot read (mode 0202) must still be hardened, since that
// is exactly the world-writable case the option targets. It is hardened
// through a write-only descriptor, so the stat/chmod race is still avoided.
func TestChmodPathMaskHardensUnreadableFile(t *testing.T) {
	requireUnixPerms(t)
	if os.Geteuid() == 0 {
		t.Skip("root can read any file, so the fallback path is not exercised")
	}
	path := filepath.Join(t.TempDir(), "sidecar")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Owner write only, plus world write: no read permission at all.
	if err := os.Chmod(path, 0o202); err != nil {
		t.Fatalf("chmod seed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	chmodPathMask(path, 0o002, func(mode os.FileMode) bool {
		return mode&0o002 != 0
	}, true)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o200 {
		t.Fatalf("perm = %o, want 200 (world write cleared despite unreadable file)", perm)
	}
}

// TestChmodPathMaskHardensUnopenableFile covers the last-resort path fallback:
// a file with no owner read or write permission cannot be opened for reading
// or writing, so stat+chmod by path is the only way to harden it. Mode 0002
// carries the world-write bit, so the fallback must actually clear it; the
// assertion would fail if chmodPathMaskByPath were removed.
func TestChmodPathMaskHardensUnopenableFile(t *testing.T) {
	requireUnixPerms(t)
	if os.Geteuid() == 0 {
		t.Skip("root can open any file, so the path fallback is not exercised")
	}
	path := filepath.Join(t.TempDir(), "sidecar")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// World write only: the owner can neither read nor write, so neither
	// os.Open nor os.OpenFile succeeds, but the owner can still chmod.
	if err := os.Chmod(path, 0o002); err != nil {
		t.Fatalf("chmod seed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	chmodPathMask(path, 0o002, func(mode os.FileMode) bool {
		return mode&0o002 != 0
	}, true)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o000 {
		t.Fatalf("perm = %o, want 000 (world write cleared by path fallback)", perm)
	}
}
