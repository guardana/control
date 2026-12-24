// Package formatseeds hands a format's fixtures in testdata/formats to the
// fuzz target of the format's reader as its first seeds. Only tests import it.
package formatseeds

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"testing"
)

// Files is the bytes of each file under testdata/formats/slug whose path
// there matches one of patterns, as path.Match matches it, or of every file when
// no pattern is given. It fails tb for a directory that is missing or holds
// no byte, and for a pattern that matches no file, so a target never starts
// from fewer fixtures than it names.
func Files(tb testing.TB, slug string, patterns ...string) [][]byte {
	tb.Helper()
	files, err := read(fixtures(tb), slug, patterns...)
	if err != nil {
		tb.Fatal(err)
	}
	return files
}

// Payloads is Files for DSSE envelopes, each file's payload decoded, for a
// target that takes a signed body and signs it itself.
func Payloads(tb testing.TB, slug string, patterns ...string) [][]byte {
	tb.Helper()
	files := Files(tb, slug, patterns...)
	out := make([][]byte, 0, len(files))
	for i, raw := range files {
		body, err := payload(raw)
		if err != nil {
			tb.Fatalf("%s: file %d: %v", slug, i, err)
		}
		out = append(out, body)
	}
	return out
}

func payload(raw []byte) ([]byte, error) {
	var env struct {
		Payload []byte `json:"payload"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if len(env.Payload) == 0 {
		return nil, errors.New("the envelope has no payload")
	}
	return env.Payload, nil
}

// read is the bytes of each file of slug's directory that one of patterns
// matches, in the order of their paths.
func read(fsys fs.FS, slug string, patterns ...string) ([][]byte, error) {
	matched := map[string]bool{}
	held := 0
	var out [][]byte
	err := fs.WalkDir(fsys, slug, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		taken := len(patterns) == 0
		for _, p := range patterns {
			ok, err := path.Match(slug+"/"+p, name)
			if err != nil {
				return fmt.Errorf("%q: %w", p, err)
			}
			if ok {
				taken, matched[p] = true, true
			}
		}
		if !taken {
			return nil
		}
		raw, err := fs.ReadFile(fsys, name)
		held += len(raw)
		out = append(out, raw)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, p := range patterns {
		if !matched[p] {
			return nil, fmt.Errorf("no fixture of %q matches %q", slug, p)
		}
	}
	if held == 0 {
		return nil, fmt.Errorf("the fixtures of %q hold nothing to start from", slug)
	}
	return out, nil
}

// fixtures is testdata/formats of the repository this file was built from.
func fixtures(tb testing.TB) fs.FS {
	tb.Helper()
	return os.DirFS(filepath.Join(repoRoot(tb), "testdata", "formats"))
}

func repoRoot(tb testing.TB) string {
	tb.Helper()
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("no caller to find the repository from")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(self)))
}
