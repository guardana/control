//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// betweenLines answers line twice in one helper run under a, running between
// before the second is read, and holds the answers to want and stderr to say
// says.
func betweenLines(t *testing.T, a checkTokenArgs, line string, between func(), want, says string) {
	t.Helper()
	var stdout, stderr strings.Builder
	in := &lineByLine{lines: []string{line, line}, between: between}
	if code := checkTokens(t.Context(), &a, in, time.Now, &stdout, &stderr); code != exitOK || stdout.String() != want ||
		!strings.Contains(stderr.String(), says) {
		t.Errorf("one helper answered %d %q, stderr %q; want %q and stderr saying %q", code, stdout.String(), stderr.String(), want, says)
	}
}

// raiseTo raises the floor for roster-a in dir to d, as the plane does.
func raiseTo(t *testing.T, dir string, d trust.Document) {
	t.Helper()
	if _, err := policystate.RaiseAuthority(t.Context(), dir, "roster-a", d.Serial(), d.Digest()); err != nil {
		t.Fatal(err)
	}
}

// TestCheckTokenReadsTheRosterForEachRequest: between two requests of one
// helper the roster is replaced by one the plane took that withdraws the
// signer's grant, or its file stops being readable. The first request is
// answered OK and the second BH: a roster is never answered from memory.
func TestCheckTokenReadsTheRosterForEachRequest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads a file whatever its mode")
	}
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	for name, c := range map[string]struct {
		between func(s signedRuns, floor string)
		says    string
	}{
		"the signer's grant withdrawn": {func(s signedRuns, floor string) {
			raiseTo(t, floor, signRosterAt(t, s, s.roster, 9, time.Minute, true))
		}, runs.ErrUnauthorized.Error()},
		"the roster unreadable": {func(s signedRuns, _ string) {
			if err := os.Chmod(s.roster, 0); err != nil {
				t.Fatal(err)
			}
		}, "--roster: the file cannot be read (roster_unreadable)"},
		"the roster gone": {func(s signedRuns, _ string) {
			if err := os.Remove(s.roster); err != nil {
				t.Fatal(err)
			}
		}, "--roster: the file cannot be read (roster_unreadable)"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignedRuns(t)
			line := helperLine(t, openSignedRun(t, s, tenantP1, "1h").token)
			floor := newFloor(t, "roster-a", s.doc)
			betweenLines(t, signedHelperArgs(s, floor), line, func() { c.between(s, floor) }, "OK\nBH\n", c.says)
		})
	}
}

// TestCheckTokenRefusesOnlyAnotherScopeWithoutARoster: a token with a wrong
// secret, refused with ERR under the roster the plane holds, is answered BH,
// never ERR, when the roster cannot be read and when the plane has not taken
// it. One of another project's run is ERR under each: no roster makes it this
// project's.
func TestCheckTokenRefusesOnlyAnotherScopeWithoutARoster(t *testing.T) {
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	s := newSignedRuns(t)
	p2 := tenantP1
	p2.ProjectID = "p2"
	own := openSignedRun(t, s, tenantP1, "1h")
	project := openSignedRun(t, s, p2, "1h")
	_, otherSecret, _ := strings.Cut(project.token, ".")
	wrong, other := helperLine(t, own.runID+"."+otherSecret), helperLine(t, project.token)
	held := signedHelperArgs(s, newFloor(t, "roster-a", s.doc))
	gone := held
	gone.roster = valueList{filepath.Join(t.TempDir(), "none")}
	two := signRosterAt(t, s, filepath.Join(t.TempDir(), "two.roster"), 2, 2*time.Minute, false)
	untaken := signedHelperArgs(s, newFloor(t, "roster-a", two))
	requireHelper(t, "a wrong secret, the roster held", held, wrong, "ERR\n", "unknown")
	requireHelper(t, "a wrong secret, no roster", gone, wrong, "BH\n", "roster_unreadable")
	requireHelper(t, "a wrong secret, a roster the plane has not taken", untaken, wrong, "BH\n", "serial 3 is not the floor's serial 2")
	for name, a := range map[string]checkTokenArgs{"the roster held": held, "no roster": gone, "a roster the plane has not taken": untaken} {
		requireHelper(t, "another project's run, "+name, a, other, "ERR\n", "identity")
	}
}

// meddledRoster is a roster port that runs afterKey once after it first
// answers for a key, and afterStatus once after it first reports its status.
type meddledRoster struct {
	trust.Roster
	afterKey, afterStatus func()
}

func (r *meddledRoster) Lookup(ctx context.Context, keyID string) trust.Answer {
	a := r.Roster.Lookup(ctx, keyID)
	once(&r.afterKey)
	return a
}

func (r *meddledRoster) Status(ctx context.Context) trust.Status {
	s := r.Roster.Status(ctx)
	once(&r.afterStatus)
	return s
}

func once(f *func()) {
	if g := *f; g != nil {
		*f = nil
		g()
	}
}

// meddleWithRoster has the first roster port a helper opens run afterKey and
// afterStatus, for the test's length.
func meddleWithRoster(t *testing.T, afterKey, afterStatus func()) {
	t.Helper()
	saved, first := openRoster, true
	t.Cleanup(func() { openRoster = saved })
	openRoster = func(ctx context.Context, c trust.Config) (trust.Roster, error) {
		r, err := saved(ctx, c)
		if err != nil || !first {
			return r, err
		}
		first = false
		return &meddledRoster{Roster: r, afterKey: afterKey, afterStatus: afterStatus}, nil
	}
}

// TestCheckTokenHoldsTheRosterThatDecidedToTheFloorAfterwards: during one
// request the plane takes another roster, which still grants the signer:
// between the two lookups that judge the record, or once the record was
// judged. No roster that decided is then the floor's, and the request is
// answered BH, as is one whose floor directory went away meanwhile. The next
// request, judged by one roster the plane holds, is answered as that says.
func TestCheckTokenHoldsTheRosterThatDecidedToTheFloorAfterwards(t *testing.T) {
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	for name, c := range map[string]struct {
		afterKey, afterStatus func(t *testing.T, s signedRuns, floor string)
		want, says            string
	}{
		"a later roster between the lookups": {afterKey: func(t *testing.T, s signedRuns, floor string) {
			raiseTo(t, floor, signRosterAt(t, s, s.roster, 9, time.Minute, false))
		}, want: "BH\nOK\n", says: "the roster changed while the request was judged"},
		"a later roster after the decision": {afterStatus: func(t *testing.T, s signedRuns, floor string) {
			raiseTo(t, floor, signRosterAt(t, s, s.roster, 9, time.Minute, false))
		}, want: "BH\nOK\n", says: "serial 3 is not the floor's serial 9"},
		"the serial forked off after the decision": {afterStatus: func(t *testing.T, s signedRuns, floor string) {
			forked := signRosterAt(t, s, filepath.Join(t.TempDir(), "forked.roster"), 3, 2*time.Minute, false)
			moveAside(t, floor, newFloor(t, "roster-a", forked))
		}, want: "BH\nBH\n", says: "serial 3 is the floor's serial 3 with another digest"},
		"the floor gone after the decision": {afterStatus: func(t *testing.T, _ signedRuns, floor string) {
			moveAside(t, floor, "")
		}, want: "BH\nBH\n", says: "--floor-dir: policystate: "},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignedRuns(t)
			line := helperLine(t, openSignedRun(t, s, tenantP1, "1h").token)
			floor := newFloor(t, "roster-a", s.doc)
			bind := func(f func(*testing.T, signedRuns, string)) func() {
				if f == nil {
					return nil
				}
				return func() { f(t, s, floor) }
			}
			meddleWithRoster(t, bind(c.afterKey), bind(c.afterStatus))
			requireHelper(t, name, signedHelperArgs(s, floor), line+line, c.want, c.says)
		})
	}
}

// moveAside renames the floor directory away and, where next names one, puts
// next in its place.
func moveAside(t *testing.T, floor, next string) {
	t.Helper()
	if err := os.Rename(floor, filepath.Join(t.TempDir(), "floor-before")); err != nil {
		t.Fatal(err)
	}
	if next == "" {
		return
	}
	if err := os.Rename(next, floor); err != nil {
		t.Fatal(err)
	}
}

// TestCheckTokenNamesWhyNoRosterAnswers: a roster file that is no roster of
// the root key, and one read before it was signed or once it expired, answer
// BH for a token of an open run, saying which.
func TestCheckTokenNamesWhyNoRosterAnswers(t *testing.T) {
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	s := newSignedRuns(t)
	line := helperLine(t, openSignedRun(t, s, tenantP1, "1h").token)
	a := signedHelperArgs(s, newFloor(t, "roster-a", s.doc))
	garbage := a
	garbage.roster = valueList{filepath.Join(t.TempDir(), "garbage")}
	writeFixture(t, garbage.roster[0], "not a roster\n")
	now := time.Now()
	for name, c := range map[string]struct {
		a    checkTokenArgs
		at   time.Time
		says string
	}{
		"not a roster":     {garbage, now, "--roster: the file is no roster --root-key vouches for (roster_refused)"},
		"before its issue": {a, now.Add(-time.Hour), "--roster: the roster is dated after the clock (roster_future)"},
		"at its expiry":    {a, s.doc.ExpiresAt(), "--roster: the roster has expired (roster_expired)"},
	} {
		code, stdout, stderr := runHelper(t, c.a, line, func() time.Time { return c.at })
		if code != exitOK || stdout != "BH\n" || !strings.Contains(stderr, c.says) {
			t.Errorf("%s: check-token answered %d %q, stderr %q; want BH saying %q", name, code, stdout, stderr, c.says)
		}
	}
}
