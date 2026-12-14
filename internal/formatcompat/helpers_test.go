package formatcompat

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// bytesOf reads a file fixture whole and hands it to parse.
func bytesOf(parse func([]byte) error) func(string) error {
	return func(path string) error {
		b, err := os.ReadFile(path) //nolint:gosec // G304: a fixture of this repository
		if err != nil {
			return err
		}
		return parse(b)
	}
}

// stagedDir hands read a copy of a directory fixture whose directories are
// 0700 and whose files are 0600, as the tree writes them: git keeps neither
// mode, and the readers refuse what another account could change.
func stagedDir(read func(dir string) error) func(string) error {
	return func(path string) (err error) {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New(path + " is not a directory fixture")
		}
		parent, err := os.MkdirTemp("", "formatcompat-")
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(parent)) }()
		dst := filepath.Join(parent, filepath.Base(path))
		if err := copyTree(path, dst); err != nil {
			return err
		}
		return read(dst)
	}
}

// stagedFile hands read a copy of a file fixture, mode 0600, in a new
// directory of mode 0700.
func stagedFile(read func(path string) error) func(string) error {
	return func(path string) (err error) {
		b, err := os.ReadFile(path) //nolint:gosec // G304: a fixture of this repository
		if err != nil {
			return err
		}
		parent, err := os.MkdirTemp("", "formatcompat-")
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(parent)) }()
		dst := filepath.Join(parent, filepath.Base(path))
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			return err
		}
		return read(dst)
	}
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.Mkdir(to, 0o700)
		case d.Type().IsRegular():
			b, err := os.ReadFile(path) //nolint:gosec // G304: a fixture of this repository
			if err != nil {
				return err
			}
			return os.WriteFile(to, b, 0o600)
		}
		return errors.New(path + " is neither a file nor a directory")
	})
}
