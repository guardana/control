package recovery

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestUnreadIsOnlyWhatTheSystemRefusedToRead: a refusal of permission is
// ErrUnread; a path with no file at it and every refusal of this package,
// taken from the readers that make them, come back as they were.
func TestUnreadIsOnlyWhatTheSystemRefusedToRead(t *testing.T) {
	dir := t.TempDir()
	one, other := filepath.Join(dir, "one"), filepath.Join(dir, "other")
	for _, p := range []string{one, other} {
		if err := os.WriteFile(p, []byte("four"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	otherInfo, err := os.Lstat(other)
	if err != nil {
		t.Fatal(err)
	}
	_, replaced := readRegular(one, otherInfo)
	_, irregular := readListed(dir, 4)
	_, oversized := readListed(one, 3)
	system := func(cause error) error { return &fs.PathError{Op: "open", Path: one, Err: cause} }
	for _, c := range []struct {
		name   string
		err    error
		is     error
		unread bool
	}{
		{"permission", system(syscall.EACCES), fs.ErrPermission, true},
		{"a missing file", system(syscall.ENOENT), fs.ErrNotExist, false},
		{"a file on its way", system(syscall.ENOTDIR), syscall.ENOTDIR, false},
		{"a looping link", system(syscall.ELOOP), syscall.ELOOP, false},
		{"permission without a path", syscall.EACCES, fs.ErrPermission, false},
		{"a file replaced while it was read", replaced, ErrNotRegular, false},
		{"a directory", irregular, ErrNotRegular, false},
		{"a file over its bound", oversized, ErrManifest, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !errors.Is(c.err, c.is) {
				t.Fatalf("the case's error is %v, want %v", c.err, c.is)
			}
			got := unread(c.err)
			if errors.Is(got, ErrUnread) != c.unread || !errors.Is(got, c.is) {
				t.Errorf("unread(%v) = %v; want ErrUnread %t and the cause kept", c.err, got, c.unread)
			}
		})
	}
	if err := unread(nil); err != nil {
		t.Errorf("unread(nil) = %v", err)
	}
}
