package runs

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// unjudgedClose reports whether err leaves in doubt a record that says
// closed: the operator ports gave no answer, so it may be an operator's.
func unjudgedClose(rec Record, err error) bool {
	return rec.Closed() && errors.Is(err, ErrAuthority)
}

// keepClose keeps what a record the judge refused with err says of its run's
// close, and returns err with a carry that failed: a close closesAnyway names
// is given to carry, one the judge could not answer for is held in doubt, and
// what one no operator signed says is left to answered.
func (p *Plane) keepClose(stored SignedRecord, err error, carry func(id string) error) error {
	switch {
	case closesAnyway(stored.Record, err):
		return errors.Join(err, carry(stored.Record.ID))
	case unjudgedClose(stored.Record, err):
		p.doubt(stored)
	default:
		p.answered(stored, err)
	}
	return err
}

// answered ends the doubt stored raised, if it raised one, where err, the
// judge's refusal of it, proves it forged. A signer the roster does not name
// may have left it since the doubt was raised, so that run stays refused.
func (p *Plane) answered(stored SignedRecord, err error) {
	switch {
	case errors.Is(err, ErrSignerUnknown):
		p.uncarried.disown(stored.doubtKey())
	case errors.Is(err, ErrForged):
		p.uncarried.drop(stored.doubtKey())
	}
}

// doubt holds the close stored tells of in doubt, in memory alone: state/
// keeps only a close an operator's signature made, and writing this one would
// let whoever writes records/ close a run for good while the authority is
// away. The record is kept, so the doubt can be settled whatever stands in
// its file later. It ends when the plane takes a closed record of the run, or
// as answered says, never on an open one, which may be the one put back. A
// close carried or held already needs none.
func (p *Plane) doubt(stored SignedRecord) {
	p.uncarried.writing.Lock()
	defer p.uncarried.writing.Unlock()
	if closed, err := p.closeCarried(stored.Record.ID); err == nil && closed {
		return
	}
	if p.uncarried.addDoubt(stored) {
		p.counts.add("closes_in_doubt")
	}
}

// closeAtStake is nil where state/ holds the close of the run stored, a
// closed record the judge could not answer for with err, names. Otherwise it
// holds the close in doubt and returns the error a start refuses with,
// state/'s own where that close cannot be read.
func (p *Plane) closeAtStake(stored SignedRecord, err error) error {
	id := stored.Record.ID
	p.doubt(stored)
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

// refuseClosed refuses run id with refusal where its close is carried or held,
// and with ErrCloseInDoubt while it is in doubt, once settle, where it is not
// nil, had its chance to end the doubt.
func (p *Plane) refuseClosed(id string, refusal, settle func(id string) error) error {
	closed, doubted, err := p.readClose(id)
	var unwritten error
	if err == nil && doubted && settle != nil {
		unwritten = settle(id)
		closed, doubted, err = p.readClose(id)
	}
	switch {
	case err != nil:
	case closed:
		err = refusal(id)
	case doubted:
		err = p.inDoubt(id)
	}
	return errors.Join(err, unwritten)
}

// readClose reports whether the close of run id is carried or held, or else in
// doubt, as one under judgement is. It reads the doubt, then the held closes,
// then state/, the way a close moves, so one that moves meanwhile is met at
// one of them. A run that is neither is ErrUncarried once the plane forgot
// which runs it has to refuse.
func (p *Plane) readClose(id string) (closed, doubted bool, err error) {
	doubted, forgot := p.uncarried.doubted(id)
	closed, err = p.closeCarried(id)
	if err == nil && !closed && !doubted && forgot {
		err = fmt.Errorf("%w: over %d runs whose close's signer the roster does not name", ErrUncarried, maxUnowned)
	}
	return closed, doubted && !closed, err
}

// defaultSettleBudget is how long one settling pass may take where the plane
// was opened with no time of its own: over what one record costs that each
// operator port answers just in time, so no pass settles nothing, and under
// the time a stopping gateway gives the calls it is answering.
const defaultSettleBudget = 5 * time.Second

// settleDoubts runs one pass of settle over the closes in doubt, of run id
// alone unless id is "", or nothing while another pass is under way. The end
// of ctx does not end the pass: callers that hang up would leave the plane
// refusing every resolve.
func (p *Plane) settleDoubts(ctx context.Context, id string) error {
	kept := p.uncarried.doubtList(id)
	if len(kept) == 0 {
		return nil
	}
	ctx, end, ok := p.pass.begin(ctx, p.budget)
	if !ok {
		return nil
	}
	defer end()
	return p.settle(ctx, kept)
}

// settle judges each record of kept that is still in doubt, and returns the
// carries that failed. It stops at the end of ctx and at the first record the
// judge still cannot answer for, which leaves the rest in doubt.
func (p *Plane) settle(ctx context.Context, kept []SignedRecord) error {
	var errs []error
	for _, stored := range kept {
		if ctx.Err() != nil {
			break
		}
		if !p.uncarried.holdsDoubt(stored.doubtKey()) {
			continue
		}
		switch _, err := judgeRecord(ctx, stored, p.records, p.judge); {
		case err == nil, closesAnyway(stored.Record, err):
			errs = append(errs, p.carry(stored.Record.ID))
		case unjudgedClose(stored.Record, err):
			return errors.Join(errs...)
		default:
			p.answered(stored, err)
		}
	}
	return errors.Join(errs...)
}

// settlingPass lets one settling pass run at a time. A plane that closes ends
// the one under way and runs the last. The zero value is ready.
type settlingPass struct {
	mu sync.Mutex
	// end ends the pass under way, which closes ended; both are nil where
	// none is.
	end    context.CancelFunc
	ended  chan struct{}
	closed bool
}

// begin starts a pass under a context that ctx does not end, and reports
// false while another is under way or once the plane closes.
func (s *settlingPass) begin(ctx context.Context, budget time.Duration) (context.Context, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.end != nil {
		return nil, nil, false
	}
	ctx, s.end = context.WithTimeout(context.WithoutCancel(ctx), budget)
	s.ended = make(chan struct{})
	return ctx, s.finish, true
}

func (s *settlingPass) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.end()
	close(s.ended)
	s.end, s.ended = nil, nil
}

// last lets no other pass begin, ends the one under way and, once it is over,
// starts the closing plane's own. It reports false where it was called before.
func (s *settlingPass) last(budget time.Duration) (context.Context, func(), bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, false
	}
	s.closed = true
	ended := s.ended
	if s.end != nil {
		s.end()
	}
	s.mu.Unlock()
	if ended != nil {
		<-ended
	}
	ctx, end := context.WithTimeout(context.Background(), budget)
	return ctx, end, true
}

// doubtKey tells one closed record in doubt from another of the same run, by
// its file's bytes: a forged record may repeat a genuine one's whole body.
type doubtKey struct {
	id     string
	digest [sha256.Size]byte
}

func (r SignedRecord) doubtKey() doubtKey { return doubtKey{r.Record.ID, r.digest} }

// addDoubt adds stored to the closes in doubt and reports whether it is new.
func (c *closeSet) addDoubt(stored SignedRecord) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := stored.doubtKey()
	if _, ok := c.doubts[k]; ok {
		return false
	}
	if c.doubts == nil {
		c.doubts = map[doubtKey]SignedRecord{}
	}
	c.doubts[k] = stored
	return true
}

// doubted reports whether any closed record of run id is in doubt or under
// judgement, or was in doubt until it was judged as of a signer the roster
// does not name, and whether the set had no room for some run of the last kind.
func (c *closeSet) doubted(id string) (doubted, forgot bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unowned[id] {
		return true, c.forgot
	}
	for k := range c.doubts {
		if k.id == id {
			return true, c.forgot
		}
	}
	for k := range c.judging {
		if k.id == id {
			return true, c.forgot
		}
	}
	return false, c.forgot
}

func (c *closeSet) holdsDoubt(k doubtKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.doubts[k]
	return ok
}

// maxUnowned is the most runs a plane refuses for a close that was in doubt
// and whose signer the roster does not name, as many as a start reads
// records. Past it the plane no longer knows which runs to refuse, so it
// refuses every open record. It is a variable so that a test can reach it.
var maxUnowned = 1 << 16

// disown has the run of k refused from now on in place of the doubt k, which
// frees its room among the closes in doubt. It does nothing where k is in no
// doubt.
func (c *closeSet) disown(k doubtKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.doubts[k]; !ok {
		return
	}
	delete(c.doubts, k)
	switch {
	case c.unowned[k.id]:
	case len(c.unowned) >= maxUnowned:
		c.forgot = true
	default:
		if c.unowned == nil {
			c.unowned = map[string]bool{}
		}
		c.unowned[k.id] = true
	}
}

// atStop is nil where the set holds no close and forgot none, and otherwise
// says how many a plane that stops now forgets, and of which runs.
func (c *closeSet) atStop() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.doubts) == 0 && len(c.unowned) == 0 && !c.forgot {
		return nil
	}
	inDoubt := map[string]bool{}
	for k := range c.doubts {
		inDoubt[k.id] = true
	}
	more := ""
	if c.forgot {
		more = "; and more it had no room for and cannot name"
	}
	return fmt.Errorf("%w: %d that nothing could judge%s and %d whose signer the roster does not name%s%s",
		ErrDoubtsForgotten, len(c.doubts), named(inDoubt, ";"), len(c.unowned), named(c.unowned, ""), more)
}

// maxNamed bounds how many runs one error names: every close in doubt a plane
// may hold.
const maxNamed = maxUncarried

// named lists the runs of ids, maxNamed at most, after a colon and before
// end, or is empty where there is none.
func named(ids map[string]bool, end string) string {
	if len(ids) == 0 {
		return ""
	}
	var out []string
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if len(out) == maxNamed {
			return fmt.Sprintf(": %s and %d more%s", strings.Join(out, ", "), len(ids)-maxNamed, end)
		}
		out = append(out, strconv.Quote(clip(id)))
	}
	return ": " + strings.Join(out, ", ") + end
}

// drop ends the doubt the one record k names raised.
func (c *closeSet) drop(k doubtKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.doubts, k)
}

// settle ends every doubt about run id, whose close is carried.
func (c *closeSet) settle(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.endDoubts(id)
}

// endDoubts is settle for a caller that holds mu.
func (c *closeSet) endDoubts(id string) {
	delete(c.unowned, id)
	maps.DeleteFunc(c.doubts, func(k doubtKey, _ SignedRecord) bool { return k.id == id })
}

// doubtList is every record in doubt, of run id alone unless id is "". It has
// no fixed order, or one record with no answer would keep the same others
// waiting at each pass.
func (c *closeSet) doubtList(id string) []SignedRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []SignedRecord
	for k, stored := range c.doubts {
		if id == "" || k.id == id {
			out = append(out, stored)
		}
	}
	return out
}

func (c *closeSet) doubtCounts() (doubts, unowned uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return uint64(len(c.doubts)), uint64(len(c.unowned))
}
