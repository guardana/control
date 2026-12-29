package change

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/guardana/control/internal/files"
)

// BackupKind is the format a backup names.
const BackupKind = "mcp-setup-backup/v1alpha1"

// MaxBackupBytes bounds a backup, which holds the largest project's file in
// base64 with room for its other members.
const MaxBackupBytes = 2 << 20

// Backup is a client's file as it was before a plan was applied. It holds
// whatever credentials the file did, so it is never printed.
type Backup struct {
	Kind string `json:"kind"`
	// PlanSHA256 is the digest of the plan's file, byte for byte.
	PlanSHA256 string `json:"plan_sha256"`
	// Path is the client's file.
	Path string `json:"path"`
	// Before is the digest of File, and After of the file as the plan leaves it.
	Before string `json:"before_sha256"`
	After  string `json:"after_sha256"`
	// Mode is the file's permission bits in octal.
	Mode string `json:"mode"`
	// CreatedAt is when the plan was first applied, in UTC.
	CreatedAt time.Time `json:"created_at"`
	// File is the file's bytes, in base64 in the document.
	File []byte `json:"file_base64"`
}

var backupFormat = format{
	kind: BackupKind, maxBytes: MaxBackupBytes,
	tooLarge: ErrBackupTooLarge, otherKind: ErrBackupKind, malformed: ErrBackupMalformed,
}

// EncodeBackup is the backup as a document ReadBackup reads, refused when it
// is over MaxBackupBytes or is not one Apply makes.
func EncodeBackup(b Backup) ([]byte, error) {
	if err := b.check(); err != nil {
		return nil, err
	}
	return backupFormat.write(b)
}

// ReadBackup reads one backup and refuses any that EncodeBackup would not
// write, a file that is not the one its digest names among them.
func ReadBackup(raw []byte) (Backup, error) {
	var b Backup
	if err := backupFormat.read(raw, &b); err != nil {
		return Backup{}, err
	}
	if err := b.check(); err != nil {
		return Backup{}, err
	}
	return b, nil
}

// check refuses a backup Apply does not make.
func (b Backup) check() error {
	if b.Kind != BackupKind {
		return ErrBackupKind
	}
	pathWrong := !filepath.IsAbs(b.Path) || filepath.Clean(b.Path) != b.Path || !utf8.ValidString(b.Path)
	_, modeErr := b.perm()
	_, offset := b.CreatedAt.Zone()
	return ErrBackupMalformed.firstWrong([]part{
		{"the plan's digest", !isDigest(b.PlanSHA256)},
		{"the file's path", pathWrong},
		{"the file's digests", !isDigest(b.After) || b.Before == b.After},
		{"the file's mode", modeErr != nil},
		{"the time it was made", b.CreatedAt.IsZero() || offset != 0},
		{"a file that is not the one its digest names", digest(b.File) != b.Before},
	})
}

func modeString(perm fs.FileMode) string { return fmt.Sprintf("%04o", perm) }

// perm is the mode the backup states, spelled one way and one Apply keeps.
func (b Backup) perm() (fs.FileMode, error) {
	bits, err := strconv.ParseUint(b.Mode, 8, 32)
	if err != nil || modeString(fs.FileMode(bits)) != b.Mode {
		return 0, ErrFileMode
	}
	return fs.FileMode(bits), judgeMode(fs.FileMode(bits))
}

// backupName is the name of the backup of the plan with the digest.
func backupName(plan string) string { return plan[:32] + ".backup.json" }

// stateDir is the directory backups are kept in, opened once.
type stateDir struct {
	root *os.Root
	path string
}

func (s *stateDir) close() { _ = s.root.Close() }

// pathOf is where the backup of the plan with the digest stands.
func (s *stateDir) pathOf(plan string) string { return filepath.Join(s.path, backupName(plan)) }

// keep writes the backup under its plan's name, unless an earlier Apply wrote
// it there, which has to be the same but for its time.
func (s *stateDir) keep(b Backup) error {
	if err := s.holds(b); !errors.Is(err, ErrNoBackup) {
		return err
	}
	body, err := EncodeBackup(b)
	if err != nil {
		return err
	}
	beforeBackup()
	err = files.CreateNoReplaceIn(s.root, backupName(b.PlanSHA256), body, 0o600)
	switch {
	case errors.Is(err, files.ErrExists):
		return s.holds(b)
	case err != nil:
		return fmt.Errorf("%w: %w", ErrBackup, err)
	}
	return nil
}

// holds refuses unless the backup under the plan's name is b, byte for byte
// but for its time.
func (s *stateDir) holds(b Backup) error {
	raw, found, err := s.read(b.PlanSHA256)
	if err != nil {
		return err
	}
	b.CreatedAt = found.CreatedAt
	same, err := EncodeBackup(b)
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, same) {
		return ErrOtherBackup
	}
	return nil
}

// read is the backup of the plan with the digest, as it is stored and as it
// reads, when it is this account's file and nobody else can open it.
func (s *stateDir) read(plan string) ([]byte, Backup, error) {
	_, raw, err := readOwn(s.root, backupName(plan), MaxBackupBytes, judgeOthers)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, Backup{}, ErrNoBackup
	case err != nil:
		return nil, Backup{}, fmt.Errorf("%w: %w", ErrBackup, err)
	}
	b, err := ReadBackup(raw)
	return raw, b, err
}
