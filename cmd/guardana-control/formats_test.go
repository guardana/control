package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures of the two formats only this command reads, run through its
// readers; internal/formatcompat holds every other format's and requires
// these directories.
func TestTheCommandsFormatFixturesReadAndRefuse(t *testing.T) {
	for dir, read := range map[string]func(string) error{
		"testdata/formats/policy-test-case": func(path string) error {
			raw, err := os.ReadFile(path) //nolint:gosec // G304: a fixture of this repository
			if err != nil {
				return err
			}
			_, err = readCase(raw)
			return err
		},
		"testdata/formats/procedure-test-cases": func(path string) error {
			_, err := readCasesFile(filepath.Join(path, "cases.json"))
			return err
		},
	} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			entries, err := os.ReadDir(filepath.Join("..", "..", dir))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				err := read(filepath.Join("..", "..", dir, e.Name()))
				if p := commandFixtureProblem(e, err); p != "" {
					t.Error(p)
				}
			}
		})
	}
}

// commandFixtureProblem says what is wrong with the reader's answer err to
// the fixture e, or nothing: a read- fixture is read, and a
// refuse-<case>-<what> one is refused naming what, or for a version the
// member that carries it.
func commandFixtureProblem(e os.DirEntry, err error) string {
	name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
	if e.IsDir() {
		name = e.Name()
	}
	refuse, what, _ := strings.Cut(strings.TrimPrefix(name, "refuse-"), "-")
	switch {
	case strings.HasPrefix(name, "read"):
		if err != nil {
			return fmt.Sprintf("%s is refused: %v", e.Name(), err)
		}
	case !strings.HasPrefix(name, "refuse-") || refuse == "":
		return e.Name() + " is not a fixture name"
	case err == nil:
		return e.Name() + " is read, and the command must refuse it"
	case !strings.Contains(err.Error(), what) && (refuse != "version" || !strings.Contains(err.Error(), "schema_version")):
		return fmt.Sprintf("%s is refused by %q, which does not name %q", e.Name(), err, what)
	}
	return ""
}
