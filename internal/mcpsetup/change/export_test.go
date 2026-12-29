package change

import (
	"runtime"
	"time"
)

// SetAfterDigest has f run between the digest of a plane's configuration and
// its loading, until restore is called.
func SetAfterDigest(f func()) (restore func()) {
	afterDigest = f
	return func() { afterDigest = func() {} }
}

// System is the system ManagedFile looks on.
const System = runtime.GOOS

// ManagedUnder is ManagedFile on another system and under another root.
var ManagedUnder = managedUnder

// TestCleanup is a test for whose length a seam is set.
type TestCleanup interface{ Cleanup(func()) }

func set[T any](t TestCleanup, seam *T, to T) {
	saved := *seam
	*seam = to
	t.Cleanup(func() { *seam = saved })
}

// SetManagedRoot has ManagedFile look under root.
func SetManagedRoot(t TestCleanup, root string) { set(t, &managedRoot, root) }

// SetAccount names the account whose files are changed, each time it is asked.
func SetAccount(t TestCleanup, uid func() int) { set(t, &thisAccount, uid) }

// SetAfterWalk has f run between the walk to a directory and its open.
func SetAfterWalk(t TestCleanup, f func(path string)) { set(t, &afterWalk, f) }

// SetAfterJudged has f run between the judgement of a file and its
// open.
func SetAfterJudged(t TestCleanup, f func()) { set(t, &afterJudged, f) }

// SetBeforeBackup has f run just before a backup is written.
func SetBeforeBackup(t TestCleanup, f func()) { set(t, &beforeBackup, f) }

// SetAfterBackup has f run once the backup is kept.
func SetAfterBackup(t TestCleanup, f func()) { set(t, &afterBackup, f) }

// SetBeforeExchange has f run just before the client's file is exchanged.
func SetBeforeExchange(t TestCleanup, f func()) { set(t, &beforeExchange, f) }

// SetReplaceWait bounds the wait for another writer.
func SetReplaceWait(t TestCleanup, d time.Duration) { set(t, &replaceWait, d) }

// SetAfterPlanJudged has f run between the judgement of the plan's file and its
// open.
func SetAfterPlanJudged(t TestCleanup, f func()) { set(t, &afterPlanJudged, f) }
