package runs

import (
	"context"
	"errors"
	"fmt"
)

// unjudgedClose reports whether err leaves in doubt a record that says
// closed: the operator ports gave no answer, so it may be an operator's.
func unjudgedClose(rec Record, err error) bool {
	return rec.Closed() && errors.Is(err, ErrAuthority)
}

// keepClose keeps what a record the judge refused with err says of its run's
// close, and returns err with a carry that failed: a close closesAnyway names
// is given to carry, and one the judge could not answer for is held in doubt.
func (p *Plane) keepClose(rec Record, err error, carry func(id string) error) error {
	switch {
	case closesAnyway(rec, err):
		return errors.Join(err, carry(rec.ID))
	case unjudgedClose(rec, err):
		p.doubt(rec.ID)
	}
	return err
}

// doubt holds run id's close in doubt, in memory alone: state/ keeps only a
// close an operator's signature made, and writing this one would let whoever
// writes records/ close a run for good while the authority is away. The hold
// ends when the plane takes a closed record of the run, never on an open one,
// which may be the one put back. A close carried or held already needs none.
func (p *Plane) doubt(id string) {
	p.uncarried.writing.Lock()
	defer p.uncarried.writing.Unlock()
	if closed, err := p.closeCarried(id); err == nil && closed {
		return
	}
	if p.uncarried.addDoubt(id) {
		p.counts.add("closes_in_doubt")
	}
}

// closeAtStake is nil where state/ holds the close of run id, whose closed
// record the judge could not answer for with err. Otherwise it holds the
// close in doubt and returns the error a start refuses with, state/'s own
// where that close cannot be read.
func (p *Plane) closeAtStake(id string, err error) error {
	p.doubt(id)
	switch closed, stateErr := p.closeCarried(id); {
	case stateErr != nil:
		return stateErr
	case closed:
		return nil
	}
	return fmt.Errorf("the close of %s could not be judged: %w", id, err)
}

// inDoubt counts and refuses an open record of run id, or a child the plane
// never admitted below it, while its close is in doubt.
func (p *Plane) inDoubt(id string) error {
	p.counts.refused(ErrCloseInDoubt)
	return fmt.Errorf("%w: %s", ErrCloseInDoubt, id)
}

// settleDoubts reads again the record of each run whose close is in doubt
// and carries each closed one the judge takes, returning the carries that
// failed. It stops at the first the judge still cannot answer for, which it
// also does when ctx ends: the closes left stay in doubt.
func (p *Plane) settleDoubts(ctx context.Context) error {
	var errs []error
	for _, id := range p.uncarried.doubtList() {
		stored, err := p.d.readStored(id)
		if err != nil || !stored.Record.Closed() {
			continue
		}
		_, err = judgeRecord(ctx, stored, p.records, p.judge)
		switch {
		case err == nil, closesAnyway(stored.Record, err):
			errs = append(errs, p.carry(id))
		case unjudgedClose(stored.Record, err):
			return errors.Join(errs...)
		}
	}
	return errors.Join(errs...)
}

// addDoubt adds id to the closes in doubt and reports whether it is new.
func (c *closeSet) addDoubt(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.doubts[id] {
		return false
	}
	if c.doubts == nil {
		c.doubts = map[string]bool{}
	}
	c.doubts[id] = true
	return true
}

func (c *closeSet) doubted(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.doubts[id]
}

func (c *closeSet) settle(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.doubts, id)
}

func (c *closeSet) doubtList() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.doubts))
	for id := range c.doubts {
		out = append(out, id)
	}
	return out
}
