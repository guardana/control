package checkpointlog

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/guardana/control/internal/spool"
)

// TestTheCursorIsTheFileTheSpoolLeaves: the spool takes the cursor's file
// as no file of its own.
func TestTheCursorIsTheFileTheSpoolLeaves(t *testing.T) {
	if CursorFile != spool.NestedCursor {
		t.Fatalf("CursorFile %q, the spool leaves %q", CursorFile, spool.NestedCursor)
	}
}

// TestACursorKeepsItsPositionAcrossOpens: a position stored is the one a
// cursor of the same log loads again, a shorter one replacing a longer one
// whole; none stored and one of another log load as 0.
func TestACursorKeepsItsPositionAcrossOpens(t *testing.T) {
	dir := spoolDir(t)
	wantLoad(t, dir, "log-a", 0)
	store(t, dir, "log-a", 12345)
	wantLoad(t, dir, "log-a", 12345)
	store(t, dir, "log-a", 7)
	wantLoad(t, dir, "log-a", 7)
	wantLoad(t, dir, "log-b", 0)
	info, err := os.Lstat(filepath.Join(dir, CursorFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		t.Errorf("the cursor's file is of mode %v", info.Mode())
	}
}

func store(t *testing.T, dir, logID string, at uint64) {
	t.Helper()
	if err := NewCursor(dir, logID).Store(at); err != nil {
		t.Fatal(err)
	}
}

// wantLoad holds a fresh cursor of logID in dir to load want, with no error.
func wantLoad(t *testing.T, dir, logID string, want uint64) {
	t.Helper()
	if at, err := NewCursor(dir, logID).Load(); err != nil || at != want {
		t.Errorf("a cursor of %s: Load = %d, %v; want %d", logID, at, err, want)
	}
}

// TestACursorItCannotReadIsAnError: a file that is not one cursor line
// loads as 0 with an error, never as a position.
func TestACursorItCannotReadIsAnError(t *testing.T) {
	for name, body := range map[string]string{
		"empty":            "",
		"no line end":      "log-a 3",
		"two lines":        "log-a 3\nlog-a 4\n",
		"no position":      "log-a\n",
		"a sign":           "log-a +3\n",
		"a leading zero":   "log-a 03\n",
		"two spaces":       "log-a  3\n",
		"past uint64":      "log-a 18446744073709551616\n",
		"a carriage":       "log-a 3\r\n",
		"too long":         "log-" + string(make([]byte, 200)) + " 3\n",
		"another log's 03": "log-b 03\n",
	} {
		dir := spoolDir(t)
		if err := os.WriteFile(filepath.Join(dir, CursorFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if at, err := NewCursor(dir, "log-a").Load(); err == nil || at != 0 {
			t.Errorf("%s: Load = %d, %v; want 0 and an error", name, at, err)
		}
	}
}

// TestACursorWritesNoFileItDidNotMake: a link at the cursor's name is
// refused, and the file it names keeps its bytes.
func TestACursorWritesNoFileItDidNotMake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on windows")
	}
	dir := spoolDir(t)
	target := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(target, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, CursorFile)); err != nil {
		t.Fatal(err)
	}
	if err := NewCursor(dir, "log-a").Store(3); err == nil {
		t.Error("Store wrote through a link")
	}
	if _, err := NewCursor(dir, "log-a").Load(); err == nil {
		t.Error("Load read through a link")
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "kept\n" { //nolint:gosec // G304: a test's own temporary file
		t.Errorf("the linked file holds %q, %v", raw, err)
	}
	if err := os.Remove(filepath.Join(dir, CursorFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, CursorFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := NewCursor(dir, "log-a").Store(3); !errors.Is(err, ErrCursor) {
		t.Errorf("a directory at the cursor's name: Store = %v, want ErrCursor", err)
	}
}
