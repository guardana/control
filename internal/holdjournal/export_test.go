package holdjournal

import (
	"io/fs"
	"os"
)

// SetOwnerWanted makes uid name the account each file or directory the
// journal judges has to belong to, until the returned function restores the
// real one.
func SetOwnerWanted(uid func(fs.FileInfo) int) (restore func()) {
	saved := ownerWanted
	ownerWanted = uid
	return func() { ownerWanted = saved }
}

// SetDirSync makes sync what forces the journal's directory to disk, until the
// returned function restores the real one.
func SetDirSync(sync func(*os.File) error) (restore func()) {
	saved := dirSync
	dirSync = sync
	return func() { dirSync = saved }
}

// SetStep makes run take each disk operation of a write in place of the plain
// call, with the directory's name, the operation's and the file's, until the
// returned function restores it.
func SetStep(run func(dir, op, name string, do func() error) error) (restore func()) {
	saved := step
	step = func(root *os.Root, op, name string, do func() error) error { return run(root.Name(), op, name, do) }
	return func() { step = saved }
}

// SetBeforeInspectMark runs before each mark InspectLedger reads, with the
// mark's name, until the returned function restores the plain read.
func SetBeforeInspectMark(before func(name string)) (restore func()) {
	saved := inspectMark
	inspectMark = func(l *Ledger, name string) (LedgerEntry, error) {
		before(name)
		return saved(l, name)
	}
	return func() { inspectMark = saved }
}
