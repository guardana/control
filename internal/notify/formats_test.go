package notify

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The state directory's fixtures, which internal/formatcompat requires and
// only this package can open: each read- one opens as a run's state, each
// refuse- one is refused naming the marker.
func TestTheStateDirectoryFixturesReadAndRefuse(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata/formats/notify-state-directory")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		err := openFixtureState(t, filepath.Join(dir, e.Name()))
		switch {
		case strings.HasPrefix(e.Name(), "read-"):
			if err != nil {
				t.Errorf("%s is refused: %v", e.Name(), err)
			}
		case !strings.HasPrefix(e.Name(), "refuse-"):
			t.Errorf("%s is not a fixture name", e.Name())
		case err == nil:
			t.Errorf("%s is read, and the state must be refused", e.Name())
		case !strings.Contains(err.Error(), markerName):
			t.Errorf("%s is refused by %q, which does not name %s", e.Name(), err, markerName)
		}
	}
}

// openFixtureState opens a copy of the fixture whose files are 0600 and
// whose directory is 0700, as a run leaves them.
func openFixtureState(t *testing.T, src string) error {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(src, f.Name())) //nolint:gosec // G304: a fixture of this repository
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, f.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := openState(dst, false, osOps)
	if err != nil {
		return err
	}
	return errors.Join(err, s.close())
}
