package holdjournal

import (
	"context"
	"errors"
	"io/fs"
)

// MaxUnreadableNamed is how many unreadable entries one inspection names; it
// counts the rest.
const MaxUnreadableNamed = 3

// UnreadableKind sorts why an entry cannot be read by what ends it. Its zero
// value is a cause none of the others covers.
type UnreadableKind uint8

const (
	// UnreadableOther is a cause that is none of those below, such as a disk
	// that failed the read.
	UnreadableOther UnreadableKind = iota
	// UnreadableAccess is an owner or a mode that is not the journal's.
	UnreadableAccess
	// UnreadableNewer is an entry of a version, or with a member or a value of
	// its approval, this build does not know.
	UnreadableNewer
	// UnreadableTooLarge is an entry past the bound the journal was opened
	// with.
	UnreadableTooLarge
	// UnreadableDamaged is an entry that is not one any build wrote whole
	// under that name.
	UnreadableDamaged
)

// UnreadableEntry is one entry of the journal that this build cannot read.
type UnreadableEntry struct {
	// Name is the entry's file name in the journal's directory.
	Name string
	Kind UnreadableKind
	// Cause is the refusal, bounded and safe to print. It quotes no value of
	// the entry but its schema version.
	Cause error
}

// Unreadable is one inspection of the journal's entries. Prune forgets no
// ledger mark while Total is above zero.
type Unreadable struct {
	// Total counts every entry the inspection read and could not decode.
	Total int
	// Named is the first of them by file name, at most MaxUnreadableNamed.
	Named []UnreadableEntry
	// Complete is false when the directory holds more entries than the bound
	// the journal was opened with, so that some were not read and Total is a
	// floor.
	Complete bool
}

// InspectUnreadable reads the entries of the journal, whoever owns them and in
// whatever state, and says which of them cannot be read. It writes, moves and
// repairs nothing, and holds no lock another plane waits for, so an entry a
// running plane forgot after the listing is passed as gone. It reads at most as
// many entries as the journal was opened to hold. A name in the directory that
// is not the journal's refuses the whole inspection, as it refuses a prune.
func (j *Journal) InspectUnreadable(ctx context.Context) (Unreadable, error) {
	if err := ctx.Err(); err != nil {
		return Unreadable{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.usable(); err != nil {
		return Unreadable{}, err
	}
	names, err := j.entryNames()
	if err != nil {
		return Unreadable{}, err
	}
	out := Unreadable{Complete: true}
	if len(names) > j.opts.maxEntries {
		names, out.Complete = names[:j.opts.maxEntries], false
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return Unreadable{}, err
		}
		_, err := j.readNamed(name)
		if err == nil || errors.Is(err, ErrNoEntry) {
			continue
		}
		out.Total++
		if len(out.Named) < MaxUnreadableNamed {
			kind := j.unreadableKind(name, err)
			if errors.Is(err, ErrNameMismatch) {
				// The refusal quotes the request id read out of the entry.
				err = ErrNameMismatch
			}
			out.Named = append(out.Named, UnreadableEntry{Name: name, Kind: kind, Cause: err})
		}
	}
	return out, nil
}

// unreadableKind sorts err, the refusal of the entry filed under name.
func (j *Journal) unreadableKind(name string, err error) UnreadableKind {
	switch {
	case errors.Is(err, ErrOwner), errors.Is(err, fs.ErrPermission), errors.Is(err, ErrForeignFile) && j.writableByOthers(name):
		return UnreadableAccess
	case errors.Is(err, ErrSchemaVersion), errors.Is(err, ErrUnknownField):
		return UnreadableNewer
	case errors.Is(err, ErrEntryTooLarge):
		return UnreadableTooLarge
	}
	for _, damage := range []error{ErrTruncated, ErrCorrupt, ErrMalformed, ErrFieldType, ErrNameMismatch, ErrEntry, ErrRequestName} {
		if errors.Is(err, damage) {
			return UnreadableDamaged
		}
	}
	return UnreadableOther
}

// writableByOthers reports whether name is a regular file a group or another
// account may write, which is refused with the same sentinel as a file that is
// not a regular one.
func (j *Journal) writableByOthers(name string) bool {
	info, err := j.root.Lstat(name)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o022 != 0
}
