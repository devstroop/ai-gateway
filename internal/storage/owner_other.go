//go:build !unix

package storage

import "os"

// ownedByUs is a best-effort fallback for platforms without Unix ownership
// metadata (Windows, plan9, js/wasm). Those platforms have no portable notion
// of file ownership, so we approximate "we may chmod this file" by checking
// that the file exists and is writable by the current process. On Windows
// os.Chmod only toggles the read-only attribute, so a false positive is
// harmless.
func ownedByUs(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return fi.Mode().Perm()&0o200 != 0
}
