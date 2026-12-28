package runs

import (
	"context"
	"fmt"
)

// judging is one closed record under judgement, which every call that meets
// the record meanwhile waits for. refused is why the record did not count and
// unwritten why the close of one that did was not carried; both are read only
// once ended is closed.
type judging struct {
	ended              chan struct{}
	refused, unwritten error
}

// meet judges a record a call read and returns why it does not count, and why
// the close of a closed one that does was not carried. Off a signed layout
// nothing judges a record.
func (p *Plane) meet(ctx context.Context, stored SignedRecord, carry func(id string) error) (refused, unwritten error) {
	switch {
	case !p.signed:
		return nil, nil
	case stored.Record.Closed():
		return p.meetClosed(ctx, stored, carry)
	}
	return p.judged(ctx, stored), nil
}

// meetClosed judges stored, a closed record a call read, and keeps what the
// answer says of its close: carried by carry, or as keepClose does. Calls that
// meet one record at once share the one judging. The first asks under a
// context its caller cannot end, or each call hung up would leave a close in
// doubt; the others are let go at the end of ctx. With no room left among the
// closes the plane counts, the record is refused with ErrUncarried and not
// judged. A caller may hold admitting, which no judging takes.
func (p *Plane) meetClosed(ctx context.Context, stored SignedRecord, carry func(id string) error) (refused, unwritten error) {
	k := stored.doubtKey()
	j, first, err := p.uncarried.place(k)
	switch {
	case err != nil:
		p.counts.refused(err)
		return err, nil
	case !first:
		select {
		case <-j.ended:
			return j.refused, j.unwritten
		case <-ctx.Done():
			return ctx.Err(), nil
		}
	}
	// The place goes last: until the close is kept, only the place refuses the
	// run's open record and keeps the room the close may take.
	defer p.uncarried.leave(k, j)
	if err := p.judged(context.WithoutCancel(ctx), stored); err != nil {
		j.refused = p.keepClose(stored, err, carry)
		return j.refused, nil
	}
	j.unwritten = carry(k.id)
	j.refused = nil
	return nil, j.unwritten
}

// place is the judging of the record k names and whether the caller is the
// first to meet it, who has to judge the record and leave. It is ErrUncarried
// where the closes held, those in doubt and the records under judgement reach
// maxUncarried. A record in doubt already takes a place of its own, since a
// settling pass may end that doubt meanwhile.
func (c *closeSet) place(k doubtKey) (j *judging, first bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if j := c.judging[k]; j != nil {
		return j, false, nil
	}
	if held := len(c.ids) + len(c.doubts); held+len(c.judging) >= maxUncarried {
		return nil, false, fmt.Errorf("%w: the closed record of %s was not judged: %d closes held and %d being judged",
			ErrUncarried, k.id, held, len(c.judging))
	}
	if c.judging == nil {
		c.judging = map[doubtKey]*judging{}
	}
	// A judge that panics leaves this refusal to the calls that wait.
	j = &judging{ended: make(chan struct{}), refused: ErrUnjudged}
	c.judging[k] = j
	return j, true, nil
}

// leave ends the judging j of the record k names.
func (c *closeSet) leave(k doubtKey, j *judging) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.judging, k)
	close(j.ended)
}

// places is how many closes the set holds, those in doubt among them, and how
// many closed records are under judgement.
func (c *closeSet) places() (held, judging int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.ids) + len(c.doubts), len(c.judging)
}
