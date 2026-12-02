//go:build unix

package storage

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// captureLogs installs a JSON slog handler on slog.Default for the duration of
// the test and returns a function that yields the captured records.
func captureLogs(t *testing.T) func() []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&lockedWriter{w: &buf, mu: &mu}, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("decode log line %q: %v", line, err)
			}
			out = append(out, rec)
		}
		return out
	}
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// seedUnopenable creates a file the process owns but can neither read nor
// write, so chmodPathMask is forced into the stat+chmod fallback.
func seedUnopenable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sidecar")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Chmod(path, 0o002); err != nil {
		t.Fatalf("chmod seed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	return path
}

// withFallbackError replaces the fallback for the duration of the test.
func withFallbackError(t *testing.T, err error) {
	t.Helper()
	prev := chmodPathMaskByPathFn
	chmodPathMaskByPathFn = func(string, os.FileMode, func(os.FileMode) bool) error { return err }
	t.Cleanup(func() { chmodPathMaskByPathFn = prev })
}

// TestChmodPathMaskReadOnlyFilesystemWarnsOnce covers the EROFS branch: the
// file stays exposed if the volume is remounted read-write, so hardening was
// requested and the failure must be reported — but only once per path, since
// the condition is persistent.
func TestChmodPathMaskReadOnlyFilesystemWarnsOnce(t *testing.T) {
	requireUnixPerms(t)
	if os.Geteuid() == 0 {
		t.Skip("root can open any file, so the path fallback is not exercised")
	}
	path := seedUnopenable(t)
	withFallbackError(t, syscall.EROFS)
	logs := captureLogs(t)

	chmodPathMask(path, 0o002, func(mode os.FileMode) bool { return mode&0o002 != 0 }, true)
	chmodPathMask(path, 0o002, func(mode os.FileMode) bool { return mode&0o002 != 0 }, true)

	var warns int
	for _, rec := range logs() {
		if rec["level"] == "WARN" {
			warns++
			if msg, _ := rec["msg"].(string); !strings.Contains(msg, "read-only") {
				t.Fatalf("warn msg = %q, want it to mention read-only", msg)
			}
		}
	}
	if warns != 1 {
		t.Fatalf("warnings = %d, want exactly 1 for a persistent read-only filesystem", warns)
	}
}

// TestChmodPathMaskReadOnlyFilesystemQuietWhenBestEffort covers the sidecar
// case: with warn=false a read-only filesystem stays at Debug.
func TestChmodPathMaskReadOnlyFilesystemQuietWhenBestEffort(t *testing.T) {
	requireUnixPerms(t)
	if os.Geteuid() == 0 {
		t.Skip("root can open any file, so the path fallback is not exercised")
	}
	path := seedUnopenable(t)
	withFallbackError(t, syscall.EROFS)
	logs := captureLogs(t)

	chmodPathMask(path, 0o002, func(mode os.FileMode) bool { return mode&0o002 != 0 }, false)

	for _, rec := range logs() {
		if rec["level"] == "WARN" {
			t.Fatalf("unexpected warning for best-effort hardening: %v", rec)
		}
	}
}

// TestChmodPathMaskENOTSUPStillWarns is the regression guard for the
// over-broad classification: ENOTSUP means chmod is unsupported, not that the
// file is unwritable, so it must be reported as left unhardened.
func TestChmodPathMaskENOTSUPStillWarns(t *testing.T) {
	requireUnixPerms(t)
	if os.Geteuid() == 0 {
		t.Skip("root can open any file, so the path fallback is not exercised")
	}
	path := seedUnopenable(t)
	withFallbackError(t, syscall.ENOTSUP)
	logs := captureLogs(t)

	chmodPathMask(path, 0o002, func(mode os.FileMode) bool { return mode&0o002 != 0 }, true)

	var found bool
	for _, rec := range logs() {
		if rec["level"] != "WARN" {
			continue
		}
		if msg, _ := rec["msg"].(string); strings.Contains(msg, "left unhardened") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no 'left unhardened' warning for ENOTSUP; logs = %v", logs())
	}
}
