//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAFileSwappedAfterItWasListedIsNotPlanned: it lists the same servers, so
// nothing but the judgement of the file tells the two apart.
func TestAFileSwappedAfterItWasListedIsNotPlanned(t *testing.T) {
	for name, swap := range map[string]func(other, at string) error{
		"another file": os.Rename,
		"a link to one": func(other, at string) error {
			if err := os.Remove(at); err != nil {
				return err
			}
			return os.Symlink(other, at)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML)
			other := filepath.Join(r.base, "other.json")
			setupWrite(t, other, setupFile+"\n")
			saved := afterListed
			t.Cleanup(func() { afterListed = saved })
			afterListed = func() {
				if err := swap(other, r.client); err != nil {
					t.Fatal(err)
				}
			}
			stdout, stderr := setupRun(t, exitFail, r.planArgs()...)
			if stdout != "" {
				t.Errorf("printed %q", stdout)
			}
			says(t, stderr, "files: not the file that was judged")
		})
	}
}
