//go:build unix

package notify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/findinglog"
)

// wantWaiting requires s to know that want alerts of the log are undelivered.
func wantWaiting(t *testing.T, what string, s Summary, want int) {
	t.Helper()
	if !s.WaitingKnown || s.Waiting != want {
		t.Errorf("%s: %s; want %d waiting, and known", what, describe(s), want)
	}
}

// wantWaitingUnknown requires s to state no count.
func wantWaitingUnknown(t *testing.T, what string, s Summary) {
	t.Helper()
	if s.WaitingKnown || s.Waiting != 0 {
		t.Errorf("%s: %s; want the waiting count unknown", what, describe(s))
	}
}

// threeAlerts is a rig whose log holds A, B and C to deliver and an inform
// finding, which waits for nothing.
func threeAlerts(t *testing.T) rig {
	t.Helper()
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert), finding(idD, confirmed, inform), finding(idB, confirmed, alert), finding(idC, confirmed, alert))
	return r
}

// cancelAfterMark cancels once the nth mark is written.
func cancelAfterMark(n int, cancel func()) fileOps {
	ops, marks := osOps, 0
	ops.write = func(f *os.File, b []byte) (int, error) {
		w, err := f.Write(b)
		if marks++; marks == n {
			cancel()
		}
		return w, err
	}
	return ops
}

// TestAnInterruptedRunCountsTheAlertsItLeft: of three alerts, an interrupt
// after the first leaves two and one after the second leaves one; one after
// the last leaves none.
func TestAnInterruptedRunCountsTheAlertsItLeft(t *testing.T) {
	for after, want := range map[int]int{1: 2, 2: 1, 3: 0} {
		r := threeAlerts(t)
		ctx, cancel := context.WithCancel(t.Context())
		s, err := run(ctx, r.options(true), cancelAfterMark(after, cancel))
		cancel()
		wantIs(t, "an interrupted run", err, context.Canceled)
		if s.Delivered != after {
			t.Errorf("an interrupt after mark %d: %s", after, describe(s))
		}
		wantWaiting(t, "an interrupted run", s, want)
		if want == 2 {
			s = r.run(t, r.options(false))
			wantSummary(t, s, 2, 1, 0, 1)
			wantWaiting(t, "the run after it", s, 0)
		}
	}
}

// TestAFailedAlertWaitsUntilARunDeliversIt: an alert the program refused or
// did not finish in time waits; one an earlier run delivered does not.
func TestAFailedAlertWaitsUntilARunDeliversIt(t *testing.T) {
	r := threeAlerts(t)
	wantWaiting(t, "a program that refused B", r.run(t, r.options(true, "fail="+idB)), 1)
	o := r.options(false, "hang="+idB)
	o.Timeout = 3 * time.Second
	s := r.run(t, o)
	wantSummary(t, s, 0, 2, 1, 1)
	wantWaiting(t, "a program still running at the timeout", s, 1)
	wantChildGone(t, r)
	s = r.run(t, r.options(false))
	wantSummary(t, s, 1, 2, 0, 1)
	wantWaiting(t, "the run that delivered B", s, 0)
}

// TestAnAlertTriedTwiceWaitsOnce: a read that carries A twice makes two
// attempts at one alert; both failed, one alert waits, and once a second
// attempt is taken none does.
func TestAnAlertTriedTwiceWaitsOnce(t *testing.T) {
	twice := osOps
	twice.readLog = func(dir string) (findinglog.Committed, error) {
		c, err := osOps.readLog(dir)
		c.Records, c.Lines = append(c.Records, c.Records...), append(c.Lines, c.Lines...)
		return c, err
	}
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	s, err := run(t.Context(), r.options(true, "fail="+idA), twice)
	mustDo(t, err)
	wantSummary(t, s, 0, 0, 2, 0)
	wantWaiting(t, "two failed attempts at one alert", s, 1)

	o := r.options(false)
	o.Program = "/bin/sh"
	o.Args = []string{"-c", `cat >/dev/null; [ -e "$0" ] || { : >"$0"; exit 1; }`, filepath.Join(r.record, "tried")}
	s, err = run(t.Context(), o, twice)
	mustDo(t, err)
	wantSummary(t, s, 1, 0, 1, 0)
	wantWaiting(t, "a failed attempt and then a taken one", s, 0)
}

// TestAnAlertWhoseMarkFailedWaits: the program took B and its mark did not
// reach the disk, so the next run delivers B again: B and C wait.
func TestAnAlertWhoseMarkFailedWaits(t *testing.T) {
	for name, ops := range map[string]fileOps{
		"the write": {write: failingWrite(2), sync: osOps.sync, readLog: osOps.readLog},
		"the sync":  {write: osOps.write, sync: failingSync(2), readLog: osOps.readLog},
	} {
		r := threeAlerts(t)
		s, err := run(t.Context(), r.options(true), ops)
		wantIs(t, name, err, ErrMark)
		wantWaiting(t, name, s, 2)
		wantSummary(t, r.run(t, r.options(false)), 2, 1, 0, 1)
	}
}

// TestAFullDeliveredListLeavesItsAlertsWaiting: a list with room for one
// more mark takes A and stops the run before B.
func TestAFullDeliveredListLeavesItsAlertsWaiting(t *testing.T) {
	r := threeAlerts(t)
	s, err := openState(r.state, true, osOps)
	mustDo(t, err)
	mustDo(t, s.close())
	short := `"` + idD + `:FINDING_VERDICT_CONFIRMED"` + "\n"
	long := `"` + idD + `:FINDING_VERDICT_INDETERMINATE"` + "\n"
	body := listOf(t, MaxDeliveredBytes-len(keyA), short, long)
	mustDo(t, os.WriteFile(filepath.Join(r.state, "delivered.jsonl"), []byte(body), 0o600))
	sum, err := Run(t.Context(), r.options(false))
	wantIs(t, "a run whose list filled", err, ErrTooLarge)
	wantSummary(t, sum, 1, 0, 0, 1)
	wantWaiting(t, "a run whose list filled", sum, 2)
}

// TestAHeldCallIsNoAlertOfTheLog: a held call that failed is in the failed
// count and never among the alerts waiting.
func TestAHeldCallIsNoAlertOfTheLog(t *testing.T) {
	asAnotherAccount(t)
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	dir := heldDir(t, "WAITING")
	o := r.heldOptions(true, dir, heldAt.Add(time.Minute))
	o.Args = append(o.Args, "fail=WAITING")
	s := r.run(t, o)
	wantSummary(t, s, 1, 0, 1, 0)
	wantWaiting(t, "a failed held call", s, 0)
}

// TestTheWaitingCountIsUnknownWhereTheLogWasNotJudged: a run that did not
// read the log, was refused it, met a line changed under it, or stopped
// before the log was held to the state's, states no count.
func TestTheWaitingCountIsUnknownWhereTheLogWasNotJudged(t *testing.T) {
	r := threeAlerts(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s, err := Run(ctx, r.options(true))
	wantIs(t, "an interrupt before the read", err, context.Canceled)
	wantWaitingUnknown(t, "an interrupt before the read", s)

	broken, unread := osOps, errors.New("injected read failure")
	broken.readLog = func(string) (findinglog.Committed, error) { return findinglog.Committed{}, unread }
	s, err = run(t.Context(), r.options(false), broken)
	wantIs(t, "a log that cannot be read", err, unread)
	wantWaitingUnknown(t, "a log that cannot be read", s)

	changed := osOps
	changed.readLog = func(dir string) (findinglog.Committed, error) {
		c, err := osOps.readLog(dir)
		c.Lines[2] = []byte(strings.Replace(string(c.Lines[2]), "repeated_denial", "repeated_denials", 1))
		return c, err
	}
	s, err = run(t.Context(), r.options(false), changed)
	wantIs(t, "a changed line", err, ErrChanged)
	wantSummary(t, s, 1, 0, 0, 1)
	wantWaitingUnknown(t, "a changed line", s)

	o := r.options(false)
	o.FindingsDir = threeAlerts(t).findings
	s, err = Run(t.Context(), o)
	wantIs(t, "another log", err, ErrOtherLog)
	wantWaitingUnknown(t, "another log", s)
}

// TestAnInterruptBeforeASingleFileIsHeldToTheStateKnowsNoCount: only a
// single file's first line names it, so a run stopped before that line may
// be over another log, whose alerts this state's list says nothing of.
func TestAnInterruptBeforeASingleFileIsHeldToTheStateKnowsNoCount(t *testing.T) {
	r := rig{findings: ownerDir(t), state: ownerDir(t), record: t.TempDir()}
	writeSingle(t, r.findings, idA)
	wantWaiting(t, "a run of the single file", r.run(t, r.options(true)), 0)
	other := ownerDir(t)
	writeSingle(t, other, idB)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ops := osOps
	ops.readLog = func(dir string) (findinglog.Committed, error) {
		cancel()
		return osOps.readLog(dir)
	}
	o := r.options(false)
	o.FindingsDir = other
	s, err := run(ctx, o, ops)
	wantIs(t, "an interrupt as another single file is read", err, context.Canceled)
	wantWaitingUnknown(t, "an interrupt as another single file is read", s)
}

// TestAnEmptyLogHasNothingWaiting: a log that holds no record was read
// whole, so its count is known, and zero.
func TestAnEmptyLogHasNothingWaiting(t *testing.T) {
	r := newRig(t)
	wantWaiting(t, "an empty log", r.run(t, r.options(true)), 0)
}
