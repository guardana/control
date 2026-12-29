package runs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// maxAncestry is the most ancestors a child's first admission reads before
// it finds one the plane admitted or the root.
const maxAncestry = 32

// parentStands refuses, with ErrParentClosed, an open child the plane never
// admitted below an ancestor whose close state/ holds or the handle failed to
// carry. A child admitted before keeps running, and so does every descendant
// of a run admitted before: closing a parent closes none of its children. The
// plane's own <id>.seen tells them apart, never a signed time, which two
// operators' clocks would skew. It is nil off a signed layout and for a root.
// carry writes the close of a closed ancestor the walk reads.
func (p *Plane) parentStands(ctx context.Context, rec Record, carry func(id string) error) error {
	if !p.signed || rec.Parent == "" {
		return nil
	}
	switch seen, err := p.marked(rec.ID + seenSuffix); {
	case err != nil:
		return fmt.Errorf("the first admission of %s: %w", rec.ID, err)
	case seen:
		return nil
	}
	return p.ancestorsStand(ctx, rec, carry)
}

// settleAbove has the closes in doubt judged of the ancestors ancestorsStand
// would meet, and returns the carries that failed. It takes their records at
// their word, since a wrong one only has another run's doubt judged early,
// and runs without admitting, which every child's call waits for.
func (p *Plane) settleAbove(ctx context.Context, rec Record) error {
	if doubts, _ := p.uncarried.doubtCounts(); doubts == 0 {
		return nil
	}
	var errs []error
	for range maxAncestry {
		if seen, err := p.marked(rec.ID + seenSuffix); err != nil || seen {
			break
		}
		id := rec.Parent
		errs = append(errs, p.settleDoubts(ctx, id))
		if closed, doubted, err := p.readClose(id); err != nil || closed || doubted || id == rec.Root {
			break
		}
		stored, err := p.d.readStored(id)
		if err != nil || stored.Record.Parent == "" {
			break
		}
		rec = stored.Record
	}
	return errors.Join(errs...)
}

// ancestorsStand walks up from rec's parent until it finds an ancestor the
// plane admitted, or the root, refusing at the first ancestor whose close is
// carried or in doubt. Between the two it reads each ancestor's record as
// Resolve reads one, so a run put back above a refused child cannot vouch for
// a grandchild.
func (p *Plane) ancestorsStand(ctx context.Context, rec Record, carry func(id string) error) error {
	id := rec.Parent
	for range maxAncestry {
		if err := p.refuseClosed(id, p.parentClosed, nil); err != nil {
			return err
		}
		if id == rec.Root {
			return nil
		}
		switch seen, err := p.marked(id + seenSuffix); {
		case err != nil:
			return fmt.Errorf("the first admission of %s: %w", id, err)
		case seen:
			return nil
		}
		next, err := p.ancestor(ctx, id, rec.Root, carry)
		if err != nil {
			return err
		}
		id = next
	}
	return fmt.Errorf("%w: %s has more than %d ancestors the plane never admitted", ErrTreeBound, rec.ID, maxAncestry)
}

// closeCarried reports whether the close of run id is held or in state/, read
// in that order, since a held close is dropped once state/ has it.
func (p *Plane) closeCarried(id string) (bool, error) {
	if p.uncarried.has(id) {
		return true, nil
	}
	closed, err := p.marked(id + closedSuffix)
	if err != nil {
		return false, fmt.Errorf("the close of %s: %w", id, err)
	}
	return closed, nil
}

// ancestor reads and judges the record of run id, an ancestor of a run of
// root that is not root, and returns its parent. A closed one it took is
// given to carry and refuses the walk, as does one signed by an operator who
// may no longer operate there; one the judge could not answer for is held in
// doubt.
func (p *Plane) ancestor(ctx context.Context, id, root string, carry func(id string) error) (string, error) {
	stored, err := p.d.readStored(id)
	if err != nil {
		p.counts.refused(err)
		return "", fmt.Errorf("the ancestor %s: %w", id, err)
	}
	refused, unwritten := p.meet(ctx, stored, carry)
	if refused != nil {
		return "", fmt.Errorf("the ancestor %s: %w", id, refused)
	}
	if rec := stored.Record; rec.Root != root || rec.Parent == "" {
		return "", fmt.Errorf("%w: %s is not under %s", ErrTreeBroken, id, root)
	}
	if stored.Record.Closed() {
		return "", errors.Join(p.parentClosed(id), unwritten)
	}
	return stored.Record.Parent, nil
}

// parentClosed counts and refuses a first admission below the ancestor id
// whose close is carried.
func (p *Plane) parentClosed(id string) error {
	p.counts.refused(ErrParentClosed)
	return fmt.Errorf("%w: %s was closed before this run was first admitted", ErrParentClosed, id)
}

// marked reports whether state/ holds the empty marker name, refusing one
// that is not a regular file of the plane's alone.
func (p *Plane) marked(name string) (bool, error) {
	f, err := p.st.openRegular(name, os.O_RDONLY)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, f.Close()
}
