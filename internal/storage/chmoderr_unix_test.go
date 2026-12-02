//go:build unix

package storage

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
)

// TestIsReadOnlyFilesystemError pins the classification the chmod fallback
// relies on to avoid warning on every startup for a read-only mount. Only
// EROFS qualifies: ENOTSUP means chmod is unsupported, not that the file is
// unwritable, so it must keep being reported as a hardening failure.
func TestIsReadOnlyFilesystemError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "EROFS", err: syscall.EROFS, want: true},
		{name: "wrapped EROFS", err: fmt.Errorf("chmod: %w", syscall.EROFS), want: true},
		// ENOTSUP only means chmod is unimplemented; the file may still be
		// world-writable, so it must not be suppressed.
		{name: "ENOTSUP", err: syscall.ENOTSUP, want: false},
		{name: "EPERM", err: syscall.EPERM, want: false},
		{name: "EACCES", err: syscall.EACCES, want: false},
		{name: "os.ErrPermission", err: os.ErrPermission, want: false},
		{name: "nil", err: nil, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isReadOnlyFilesystemError(tt.err); got != tt.want {
				t.Fatalf("isReadOnlyFilesystemError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestIsExpectedChmodErrorIncludesReadOnlyFilesystem guards the relationship
// the two predicates must keep: a read-only filesystem is also an expected
// chmod error, so the descriptor path keeps downgrading it.
func TestIsExpectedChmodErrorIncludesReadOnlyFilesystem(t *testing.T) {
	for _, err := range []error{syscall.EROFS, syscall.ENOTSUP, syscall.EPERM, syscall.EACCES} {
		if !isExpectedChmodError(err) {
			t.Fatalf("isExpectedChmodError(%v) = false, want true", err)
		}
	}
	if isExpectedChmodError(errors.New("boom")) {
		t.Fatal("isExpectedChmodError(unexpected) = true, want false")
	}
}
