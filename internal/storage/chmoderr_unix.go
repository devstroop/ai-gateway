//go:build unix

package storage

import (
	"errors"
	"os"
	"syscall"
)

// isExpectedChmodError reports whether err is a non-actionable failure when
// restricting permissions: we do not own the file (EPERM/EACCES), or the
// filesystem is read-only or does not support chmod (EROFS/ENOTSUP). These are
// expected for shared databases and read-only mounts, so they are logged at
// Debug rather than Warn.
func isExpectedChmodError(err error) bool {
	return errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EROFS) ||
		errors.Is(err, syscall.ENOTSUP)
}

// isReadOnlyFilesystemError reports whether err means the filesystem is
// mounted read-only (EROFS).
//
// It deliberately does not match ENOTSUP: that only means the filesystem does
// not implement chmod (common on FUSE, network, and some pseudo filesystems),
// and the file can remain world-writable. Treating it as safe would suppress
// the only signal that hardening failed on a file that is still exposed.
func isReadOnlyFilesystemError(err error) bool {
	return errors.Is(err, syscall.EROFS)
}
