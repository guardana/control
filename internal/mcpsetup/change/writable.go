package change

import (
	"io/fs"
	"os"

	"github.com/guardana/control/internal/files"
)

// Writable is who may write the project's directory, and so put another file
// in the place of the client's.
type Writable string

// Who may, by the directory's permission bits alone: an access control list,
// and the directories above it, are not looked at.
const (
	WritableByOwner   Writable = "owner-alone"
	WritableByOthers  Writable = "group-or-others"
	WritableNotJudged Writable = "not-judged"
)

// ProjectWritable is who may write the directory.
func ProjectWritable(dir string) Writable {
	info, err := os.Stat(dir)
	if err != nil {
		return WritableNotJudged
	}
	return writableBy(info)
}

func writableBy(dir fs.FileInfo) Writable {
	switch {
	case !files.PermissionBits:
		return WritableNotJudged
	case dir.Mode().Perm()&0o022 != 0:
		return WritableByOthers
	}
	return WritableByOwner
}

// notes is what is noted of a directory that is written by w.
func (w Writable) notes() []Note {
	switch w {
	case WritableByOwner:
		return nil
	case WritableByOthers:
		return []Note{NoteProjectShared}
	}
	return []Note{NoteProjectNotJudged}
}
