package runs

import (
	"context"
	"io/fs"
	"os"
	"time"
)

// SetEffectiveUID makes uid the user a directory has to belong to until the
// returned function restores the real one.
func SetEffectiveUID(uid func() int) (restore func()) {
	saved := effectiveUID
	effectiveUID = uid
	return func() { effectiveUID = saved }
}

// PruneStoppedAfterArchive is Prune with archived called once each tree's
// copy is on disk and before anything of it is removed.
func (a *Admin) PruneStoppedAfterArchive(ctx context.Context, req PruneRequest, archived func() error) (Pruned, error) {
	return a.prune(ctx, req, archived)
}

// RecordsOwnedByAnother holds p's records/ to ownedByAnother from now on,
// as a plane opened without PlaneOwned holds it, whoever owns it.
func (p *Plane) RecordsOwnedByAnother() { p.d.owner = ownedByAnother }

// ChmodMade sets the mode of the directory name under top as a signed
// layout's two directories are set once made.
func ChmodMade(top *os.Root, name string, mode fs.FileMode) error { return chmodMade(top, name, mode) }

// BlockCloses keeps every read and change of the closes p holds in memory
// waiting until the returned function lets them go on, in the order they came.
func (p *Plane) BlockCloses() (release func()) {
	mu := &p.uncarried.mu
	mu.Lock()
	return func() {
		// A mutex is handed on in order only once a waiter woke after more
		// than a millisecond and found it taken again.
		mu.Unlock()
		mu.Lock()
		time.Sleep(2 * time.Millisecond)
		mu.Unlock()
	}
}

// CountedCloses is, at one instant, what p counts toward its bound: the
// closes it holds unwritten, those in doubt and the closed records under
// judgement whose close is not among the first two yet.
func (p *Plane) CountedCloses() (held, doubts, judging int) {
	c := &p.uncarried
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.judging {
		if _, doubted := c.doubts[k]; !doubted && !c.ids[k.id] {
			judging++
		}
	}
	return len(c.ids), len(c.doubts), judging
}

// BlockCarries keeps every change p makes to the closes it holds or carries
// waiting until the returned function lets them go on. Reading them goes on.
func (p *Plane) BlockCarries() (release func()) {
	p.uncarried.writing.Lock()
	return p.uncarried.writing.Unlock
}

// StopWaits reports whether a Close of p waits for the calls under way.
func (p *Plane) StopWaits() bool {
	if !p.d.mu.TryRLock() {
		return true
	}
	p.d.mu.RUnlock()
	return false
}

// BeginCall holds p open as a call does until the returned function ends it.
func (p *Plane) BeginCall(ctx context.Context) (end func(), err error) { return p.begin(ctx) }

// CarryClose carries the close of run id as a call that took it does.
func (p *Plane) CarryClose(id string) error { return p.carry(id) }

// EndHeldWrite does, under BlockCloses, what writeHeld does for run id: the
// close in state/ first, then the id dropped.
func (p *Plane) EndHeldWrite(id string) error {
	err := p.st.createEmpty(id + closedSuffix)
	delete(p.uncarried.ids, id)
	return err
}

// SettleBudget is how long one settling of the closes in doubt may take on a
// plane.
func (p *Plane) SettleBudget() time.Duration { return p.budget }

// SetSettleBudget makes d that time. No call may be under way.
func (p *Plane) SetSettleBudget(d time.Duration) { p.budget = d }

// SetMaxUnowned makes n the most runs a plane refuses for a close whose
// signer the roster does not name, until the returned function restores the
// real bound.
func SetMaxUnowned(n int) (restore func()) {
	saved := maxUnowned
	maxUnowned = n
	return func() { maxUnowned = saved }
}

// MaxAncestry is how many ancestors a child's first admission reads.
const MaxAncestry = maxAncestry

// FailSyncAfterMaking runs fail before each directory sync once a plane made
// or removed name, answering its error in place of the sync, until the
// returned function restores the real sync.
func FailSyncAfterMaking(name string, fail func() error) (restore func()) {
	saved := syncMade
	syncMade = func(d *dir, made string) error {
		if made == name {
			if err := fail(); err != nil {
				return err
			}
		}
		return saved(d, made)
	}
	return func() { syncMade = saved }
}

// FailFileSyncOf runs fail before each sync of a file a plane made at name,
// answering its error in place of the sync, until the returned function
// restores the real sync.
func FailFileSyncOf(name string, fail func() error) (restore func()) {
	saved := syncFile
	syncFile = func(f *os.File, made string) error {
		if made == name {
			if err := fail(); err != nil {
				return err
			}
		}
		return saved(f, made)
	}
	return func() { syncFile = saved }
}
