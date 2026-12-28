package noticepost

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/guardana/control/internal/files"
)

// MaxCredentialBytes bounds a credential file.
const MaxCredentialBytes = 4 << 10

// ReadCredential reads a credential file: a regular file of this account,
// not a link, that the group and others cannot reach, of at most
// MaxCredentialBytes. One line ending is taken off its end; what is left
// must not be empty. A refusal names the path and never the content.
func ReadCredential(path string) ([]byte, error) {
	judged, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCredential, err)
	}
	if judged.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s is a link", ErrCredential, path)
	}
	raw, err := files.ReadOwnedOf(path, MaxCredentialBytes, 0o077, os.Geteuid(), judged)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrCredential, path, credentialCause(err))
	}
	raw = bytes.TrimSuffix(bytes.TrimSuffix(raw, []byte("\n")), []byte("\r"))
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: %s is empty", ErrCredential, path)
	}
	return raw, nil
}

// credentialCause is err without a path in it.
func credentialCause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
