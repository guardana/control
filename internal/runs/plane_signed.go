package runs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"time"
)

// judgeRecord takes a record read from a signed layout through what every
// reader checks: signed for the records/ at records, then taken by j.
func judgeRecord(ctx context.Context, sr SignedRecord, records string, j Judge) (SignedBy, error) {
	if sr.Records != records {
		return SignedBy{}, fmt.Errorf("%w: %s, not %s", ErrOtherDirectory, clip(sr.Records), clip(records))
	}
	if j == nil {
		return SignedBy{}, ErrUnjudged
	}
	return j.Judge(ctx, sr)
}

// judged judges a record of the signed layout under ctx and counts the answer.
// A call that keeps the close of a closed one goes through meetClosed.
func (p *Plane) judged(ctx context.Context, sr SignedRecord) error {
	if _, err := judgeRecord(ctx, sr, p.records, p.judge); err != nil {
		p.counts.refused(err)
		return err
	}
	p.counts.add("judged")
	return nil
}

// notReplayed refuses, with ErrReplayed, an open record of a run whose close
// state/ holds or the handle failed to carry, and with ErrCloseInDoubt one of
// a run whose close the handle holds in doubt once settle, nil for none, had
// the records kept of it judged. It is nil off a signed layout and for a
// closed record.
func (p *Plane) notReplayed(rec Record, settle func(id string) error) error {
	if !p.signed || rec.Closed() {
		return nil
	}
	return p.refuseClosed(rec.ID, p.replayed, settle)
}

func (p *Plane) replayed(id string) error {
	p.counts.refused(ErrReplayed)
	return fmt.Errorf("%w: %s", ErrReplayed, id)
}

// closesAnyway reports whether a closed record the judge refused still
// carries its close: one whose signature an operator key of the roster makes,
// for this directory and the plane's tenant and project, whose signer may no
// longer operate there. Carrying it errs toward closed, and leaving it would
// let the open record put back count again.
func closesAnyway(rec Record, err error) bool {
	return rec.Closed() && errors.Is(err, ErrUnauthorized)
}

// carry writes the close of run id into state/, where it outlives the closed
// record: a run once closed stays closed whatever records/ holds later. A
// close carried already is left as it is. A close it fails to write is held
// in the handle instead, so the run's open record put back is refused, until
// writeHeld writes it. Either way the run's close is no longer in doubt.
func (p *Plane) carry(id string) error {
	p.uncarried.writing.Lock()
	defer p.uncarried.writing.Unlock()
	made, err := p.st.makeEmpty(id + closedSuffix)
	if err == nil && !made && p.uncarried.has(id) {
		err = p.st.forceFound(id + closedSuffix)
	}
	if err != nil {
		p.uncarried.add(id)
		p.counts.add("carry_failed")
		return fmt.Errorf("the close of %s was not carried: %w", id, err)
	}
	p.uncarried.settle(id)
	p.counts.add("closes_carried")
	return nil
}

// maxUncarried is the most closes a plane holds that state/ did not take or
// that are in doubt. Holding one more could fail, and a close forgotten would
// let the run's open record count again, so at the bound the plane refuses
// every signed resolve. A closed record under judgement may add one, so with
// those counted too the bound refuses a further closed record, and no other.
const maxUncarried = 64

// writeHeld writes into state/ every close the handle holds, dropping each
// once written, and returns what still refused, each naming its run and
// counted as carry_failed. A signed resolve calls it first, as do the survey
// and Close, so a held close reaches state/ as soon as state/ takes it.
func (p *Plane) writeHeld() error {
	p.uncarried.writing.Lock()
	defer p.uncarried.writing.Unlock()
	var errs []error
	for _, id := range p.uncarried.list() {
		if err := p.st.forceEmpty(id + closedSuffix); err != nil {
			p.counts.add("carry_failed")
			errs = append(errs, fmt.Errorf("the close of %s was not carried: %w", id, err))
			continue
		}
		p.uncarried.remove(id)
		p.counts.add("closes_carried")
	}
	return errors.Join(errs...)
}

// ready writes the held closes before a signed resolve and refuses it with
// ErrUncarried while the closes held and those in doubt reach maxUncarried.
// Once these and the records under judgement reach it together, it first has
// the ones in doubt settled, which no refused resolve could do, unless another
// call is at it.
func (p *Plane) ready(ctx context.Context) error {
	err := p.writeHeld()
	held, judging := p.uncarried.places()
	if held+judging >= maxUncarried {
		err = errors.Join(err, p.settleDoubts(ctx, ""))
		held, _ = p.uncarried.places()
	}
	if held >= maxUncarried {
		return errors.Join(fmt.Errorf("%w: %d held", ErrUncarried, held), err)
	}
	return nil
}

// closeSet is the run ids whose close state/ did not take and, apart, the
// closed records nothing could judge, each in doubt, and the runs of those
// since judged as of a signer the roster does not name, safe for concurrent
// use, with the closed records under judgement, each of which may add one. No
// run is in the first and in the second or the third.
type closeSet struct {
	mu      sync.Mutex
	ids     map[string]bool
	doubts  map[doubtKey]SignedRecord
	unowned map[string]bool
	judging map[doubtKey]*judging
	// forgot is set once unowned had no room for a run.
	forgot bool
	// writing makes a close's write and the set's change one step, so a
	// write that finds another's file half made never drops the id.
	writing sync.Mutex
}

func (c *closeSet) remove(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.ids, id)
}

func (c *closeSet) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.ids))
	for id := range c.ids {
		out = append(out, id)
	}
	return out
}

func (c *closeSet) add(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ids == nil {
		c.ids = map[string]bool{}
	}
	c.ids[id] = true
	c.endDoubts(id)
}

func (c *closeSet) has(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ids[id]
}

// createEmpty creates the empty file name and forces it and the directory to
// disk, and leaves a file already at name alone.
func (d *dir) createEmpty(name string) error {
	_, err := d.makeEmpty(name)
	return err
}

// createEmptyOrNone is createEmpty that removes the file it made when forcing
// it to disk fails, and forces the removal to disk, so that name stands only
// for a write that finished. A file found at name is left, and a removal
// that fails is in the error.
func (d *dir) createEmptyOrNone(name string) error {
	made, err := d.makeEmpty(name)
	if err == nil || !made {
		return err
	}
	removed := d.root.Remove(name)
	if removed == nil {
		removed = syncMade(d, name)
	}
	return errors.Join(err, removed)
}

// makeEmpty is createEmpty reporting whether it made the file.
func (d *dir) makeEmpty(name string) (bool, error) {
	f, err := d.createNew(name)
	switch {
	case errors.Is(err, fs.ErrExist):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, d.force(f, name)
}

// forceEmpty is createEmpty for a name an earlier try may have left without
// forcing it to disk: a file it finds there is forced as one it made is.
func (d *dir) forceEmpty(name string) error {
	made, err := d.makeEmpty(name)
	if made || err != nil {
		return err
	}
	return d.forceFound(name)
}

// forceFound forces the file at name to disk, and then the directory.
func (d *dir) forceFound(name string) error {
	f, err := d.openRegular(name, os.O_RDONLY)
	if err != nil {
		return err
	}
	return d.force(f, name)
}

// force closes f, the file at name, once it and then the directory are on
// disk.
func (d *dir) force(f *os.File, name string) error {
	if err := errors.Join(syncFile(f, name), f.Close()); err != nil {
		return err
	}
	return syncMade(d, name)
}

// syncFile forces the file at name to disk, and syncMade then the directory d.
// They are variables so that a test can fail either step for one name.
var (
	syncFile = func(f *os.File, _ string) error { return f.Sync() }
	syncMade = func(d *dir, _ string) error { return d.syncDir() }
)

// Survey is what a plane read of every record of a signed layout found.
type Survey struct {
	// Records is how many records were read, at most the bound asked for.
	Records int
	// Open, Closed and Expired count the records the judge took: open and
	// unexpired, closed, and open but expired at the reading.
	Open, Closed, Expired int
	// Refused counts the records that did not count, by cause.
	Refused map[string]int
	// Signers counts the records taken by the subject that signed them.
	Signers map[string]int
	// Carried is how many closes CarryCloses wrote into state/.
	Carried int
	// Complete is false when the bound stopped the read.
	Complete bool
}

// CarryCloses reads every record of a signed layout and writes into state/
// the close of each closed record its judge takes, so that the open record
// put back after a close the plane never resolved is refused all the same.
// A serving plane calls it at its start. A record that does not count is
// counted and left: it refuses only the calls it would cover. A close it
// cannot write, one the handle held among them, stops the read with an error
// naming the run, which a serving plane does not start past, and so does a
// closed record whose close state/ does not hold and whose judge could not
// answer for it. After the first record without an answer the ports are asked
// about none, and each of those counts as unanswered too. A layout holding more
// records than bound is ErrCarryBound once the first bound are carried.
func (p *Plane) CarryCloses(ctx context.Context, bound int, now time.Time) (Survey, error) {
	return p.survey(ctx, bound, now, true)
}

// Inspect is CarryCloses with nothing written: what a check that may not
// change the directory reports.
func (p *Plane) Inspect(ctx context.Context, bound int, now time.Time) (Survey, error) {
	return p.survey(ctx, bound, now, false)
}

func (p *Plane) survey(ctx context.Context, bound int, now time.Time, carry bool) (Survey, error) {
	if !p.Signed() {
		return Survey{}, fmt.Errorf("%w: an unsigned directory has no record to judge", ErrLayout)
	}
	if bound <= 0 {
		return Survey{}, fmt.Errorf("%w: %d", ErrBound, bound)
	}
	end, err := p.begin(ctx)
	if err != nil {
		return Survey{}, err
	}
	defer end()
	if carry {
		if err := p.writeHeld(); err != nil {
			return Survey{}, err
		}
	}
	ids, err := p.d.recordIDs()
	if err != nil {
		return Survey{}, err
	}
	out := Survey{Refused: map[string]int{}, Signers: map[string]int{}, Complete: len(ids) <= bound}
	if !out.Complete {
		ids = ids[:bound]
	}
	asking, stopAsking := context.WithCancel(ctx)
	defer stopAsking()
	for _, id := range ids {
		if err := p.surveyOne(asking, stopAsking, id, now, carry, &out); err != nil {
			return out, err
		}
	}
	if carry && !out.Complete {
		return out, fmt.Errorf("%w: more than %d", ErrCarryBound, bound)
	}
	return out, nil
}

// recordIDs is the id of every record d holds.
func (d *dir) recordIDs() ([]string, error) {
	entries, err := d.readDir()
	if err != nil {
		return nil, err
	}
	return d.scan(entries)
}

// surveyOne judges the record of id and counts it into out, carrying its
// close where carry; the error is a close it could not carry, or could not
// judge where state/ does not hold it. The first record without an answer
// calls stopAsking, which ends ctx: silent ports are waited for once, not for
// each record.
func (p *Plane) surveyOne(ctx context.Context, stopAsking func(), id string, now time.Time, carry bool, out *Survey) error {
	out.Records++
	stored, err := p.d.readStored(id)
	var by SignedBy
	if err == nil {
		by, err = judgeRecord(ctx, stored, p.records, p.judge)
	}
	if err == nil {
		err = p.notReplayed(stored.Record, nil)
	}
	if err != nil {
		out.Refused[recordCause(err)]++
		if Unanswered(err) {
			stopAsking()
		}
		if !carry {
			return nil
		}
		return p.surveyRefused(id, stored, err, out)
	}
	out.Signers[by.Subject]++
	rec := stored.Record
	switch {
	case rec.Closed():
		out.Closed++
		if carry {
			return p.carryCounted(id, out)
		}
	case now.IsZero() || !now.Before(rec.ExpiresAt):
		out.Expired++
	default:
		out.Open++
	}
	return nil
}

// surveyRefused does what a start does with the close of id that stored, a
// record refused with err and maybe not read, may tell of.
func (p *Plane) surveyRefused(id string, stored SignedRecord, err error, out *Survey) error {
	switch {
	case closesAnyway(stored.Record, err):
		return p.carryCounted(id, out)
	case unjudgedClose(stored.Record, err):
		return p.closeAtStake(stored, err)
	}
	return nil
}

// carryCounted carries the close of id and counts it into out.
func (p *Plane) carryCounted(id string, out *Survey) error {
	if err := p.carry(id); err != nil {
		return err
	}
	out.Carried++
	return nil
}

// RecordCauses is every label a record that did not count is counted under,
// in the order a counter lists them. None names a run.
func RecordCauses() []string {
	return []string{"unsigned", "malformed", "other_directory", "unauthenticated", "other_scope", "unauthorized",
		"authority", "unjudged", "replayed", "close_in_doubt", "parent_closed", "plane_owned", "unreadable"}
}

// recordCause is the label of a refusal of a record.
func recordCause(err error) string {
	for _, c := range []struct {
		err   error
		label string
	}{
		{ErrUnsigned, "unsigned"}, {ErrOtherDirectory, "other_directory"}, {ErrUnauthenticated, "unauthenticated"},
		{ErrOtherScope, "other_scope"}, {ErrUnauthorized, "unauthorized"}, {ErrAuthority, "authority"},
		{ErrUnjudged, "unjudged"}, {ErrReplayed, "replayed"}, {ErrCloseInDoubt, "close_in_doubt"},
		{ErrParentClosed, "parent_closed"}, {ErrPlaneOwned, "plane_owned"},
		{ErrMalformed, "malformed"}, {ErrSchemaVersion, "malformed"}, {ErrUnknownField, "malformed"},
		{ErrMissingField, "malformed"}, {ErrDuplicateField, "malformed"}, {ErrEncoding, "malformed"},
		{ErrNameMismatch, "malformed"},
	} {
		if errors.Is(err, c.err) {
			return c.label
		}
	}
	return "unreadable"
}

// signedCounts is what a plane of a signed layout counted since it opened.
type signedCounts struct {
	mu sync.Mutex
	n  map[string]uint64
}

func newSignedCounts() *signedCounts {
	n := map[string]uint64{"judged": 0, "closes_carried": 0, "carry_failed": 0, "closes_in_doubt": 0}
	for _, c := range RecordCauses() {
		n["refused_"+c] = 0
	}
	return &signedCounts{n: n}
}

func (c *signedCounts) add(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n[key]++
}

func (c *signedCounts) refused(err error) { c.add("refused_" + recordCause(err)) }

// SignedCounts is what the handle counted since it opened, every key present
// from zero: records judged and taken, refused by cause, closes carried,
// carries that failed and closes it came to hold in doubt, and beside them
// closes_in_doubt_now, how many of those are in doubt still, which count
// toward maxUncarried, and closes_signer_unknown_now, how many runs it refuses
// for a close that was in doubt and whose signer the roster does not name,
// which do not. Two closed records of one run count as two in doubt. It is nil
// off a signed layout.
func (p *Plane) SignedCounts() map[string]uint64 {
	if !p.Signed() || p.counts == nil {
		return nil
	}
	p.counts.mu.Lock()
	defer p.counts.mu.Unlock()
	out := make(map[string]uint64, len(p.counts.n)+2)
	for k, v := range p.counts.n {
		out[k] = v
	}
	out["closes_in_doubt_now"], out["closes_signer_unknown_now"] = p.uncarried.doubtCounts()
	return out
}
