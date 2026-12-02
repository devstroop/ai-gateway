//go:build !unix

package storage

import (
	"errors"
	"os"
)

// isExpectedChmodError reports whether err is a non-actionable failure when
// restricting permissions. On non-Unix platforms there is no EROFS/ENOTSUP
// equivalent exposed by the standard library, so only permission errors are
// treated as expected.
func isExpectedChmodError(err error) bool {
	return errors.Is(err, os.ErrPermission)
}

// isReadOnlyFilesystemError reports whether err means the filesystem is
// mounted read-only. Non-Unix platforms expose no EROFS equivalent, so this is
// always false there.
func isReadOnlyFilesystemError(error) bool {
	return false
}
