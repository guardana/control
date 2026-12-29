package inventory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// TestAFileSwappedAfterItsJudgementIsRefused puts another file, and a link to
// one, at the name between the judgement and the open.
func TestAFileSwappedAfterItsJudgementIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		swap func(path, other string) error
		want File
	}{
		"another file": {func(path, other string) error { return os.Rename(other, path) },
			File{State: StateRefused, Refusal: RefusalChanged}},
		"a link": {func(path, other string) error {
			return errors.Join(os.Remove(path), os.Symlink(filepath.Base(other), path))
		}, File{State: StateRefused, Refusal: RefusalChanged}},
		"nothing": {func(path, _ string) error { return os.Remove(path) }, File{State: StateAbsent}},
	} {
		root := t.TempDir()
		path, other := filepath.Join(root, ".mcp.json"), filepath.Join(root, "other.json")
		for _, p := range []string{path, other} {
			if err := os.WriteFile(p, []byte(`{"mcpServers":{"a":{}}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		afterJudged = func() {
			afterJudged = func() {}
			if err := c.swap(path, other); err != nil {
				t.Error(err)
			}
		}
		inv, err := Discover(Options{Projects: []string{root}})
		if err != nil {
			t.Fatal(err)
		}
		f := inv.Files[0]
		if f.FileKind != clients.ProjectMCPJSON || f.State != c.want.State || f.Refusal != c.want.Refusal || f.Servers != nil {
			t.Errorf("%s: %+v, want it %s %s", name, f, c.want.State, c.want.Refusal)
		}
	}
}

func TestAnErrorIsAReasonOrUnreadable(t *testing.T) {
	for _, c := range []struct {
		err  error
		want Refusal
	}{
		{fs.ErrPermission, RefusalUnreadable},
		{errors.New("input/output error"), RefusalUnreadable},
		{fmt.Errorf("x: %w", files.ErrNotRegular), RefusalNotRegular},
	} {
		if f := (File{}).refused(c.err); f.State != StateRefused || f.Refusal != c.want || f.Detail != "" {
			t.Errorf("%v: %+v, want %s", c.err, f, c.want)
		}
	}
}

func TestAnOwnerThatIsNotKnownIsSaidToBe(t *testing.T) {
	for err, want := range map[error]Owner{nil: OwnerSelf, files.ErrOwner: OwnerAnother, files.ErrOwnerUnknown: OwnerUnknown} {
		if got := ownerFrom(err); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
}
