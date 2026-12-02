//go:build unix

package storage

import (
	"os"
	"syscall"
)

// ownedByUs reports whether the current process owns path. It is used to avoid
// mutating permissions of files owned by another user (e.g. shared read-only
// databases).
func ownedByUs(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int(st.Uid) == os.Geteuid()
}
