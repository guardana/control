//go:build unix

package main

import (
	"crypto/ed25519"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// operateT1P1 is alice's grant over t1/p1 in the roster newSignedRuns signs.
const operateT1P1 = `{"tenant":"t1","project":"p1","level":"operate"},`

// signRosterAt signs s's roster source again at serial, issued ago before
// now and without alice's grant over t1/p1 where withdraw, into out, and
// returns the document written. The source is left as it was.
func signRosterAt(t *testing.T, s signedRuns, out string, serial int64, ago time.Duration, withdraw bool) trust.Document {
	t.Helper()
	keyDir := filepath.Dir(s.root)
	tr := rosterTree{dir: filepath.Dir(keyDir), key: filepath.Join(keyDir, policykey.PrivateFile),
		source: filepath.Join(filepath.Dir(keyDir), "roster.json"), out: out}
	src, err := os.ReadFile(tr.source)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(src), `"serial":3`, fmt.Sprintf(`"serial":%d`, serial), 1)
	if withdraw {
		body = strings.Replace(body, operateT1P1, "", 1)
	}
	if strings.Count(string(src), `"serial":3`) != 1 || withdraw && strings.Count(string(src), operateT1P1) != 1 {
		t.Fatal("the roster source is not the one newSignedRuns writes")
	}
	writeFixture(t, tr.source, body)
	defer writeFixture(t, tr.source, string(src))
	if code, _, stderr := rosterSignAt(t, tr, trust.DefaultLifetime, time.Now().Add(-ago).Truncate(time.Second)); code != exitOK {
		t.Fatalf("roster sign answered %d: %q", code, stderr)
	}
	return readRosterFile(t, out)
}

func readRosterFile(t *testing.T, path string) trust.Document {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's temp dir
	if err != nil {
		t.Fatal(err)
	}
	env, err := trust.ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := trust.VerifyDocument(env, seeded(0x72).Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// newFloor is an authority floor directory listing id, raised to each of
// docs in turn as the plane's refresh raises it.
func newFloor(t *testing.T, id string, docs ...trust.Document) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "authority")
	if err := policystate.InitAuthority(t.Context(), dir, id); err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if _, err := policystate.RaiseAuthority(t.Context(), dir, id, d.Serial(), d.Digest()); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// signedHelperArgs are the flags of a helper judging s's layout with its
// roster, as roster-a, against the floor in floorDir.
func signedHelperArgs(s signedRuns, floorDir string) checkTokenArgs {
	a := helperArgs(s.dir, tenantP1)
	a.roster, a.rootKey = valueList{s.roster}, valueList{s.root}
	a.rosterID, a.floorDir = valueList{"roster-a"}, valueList{floorDir}
	return a
}

func requireHelper(t *testing.T, name string, a checkTokenArgs, input, want, stderrSays string) {
	t.Helper()
	code, stdout, stderr := runHelper(t, a, input, time.Now)
	if code != exitOK || stdout != want || !strings.Contains(stderr, stderrSays) {
		t.Errorf("%s: check-token answered %d %q, stderr %q; want %q and stderr saying %q", name, code, stdout, stderr, want, stderrSays)
	}
}

// TestCheckTokenTakesNoRosterBelowTheFloor: a roster at the floor's serial is
// taken; once the plane took a later roster withdrawing alice's grant, that
// roster answers BH, and the older roster put back answers BH too, in a fresh
// helper below the floor. Nothing under the floor directory changes.
func TestCheckTokenTakesNoRosterBelowTheFloor(t *testing.T) {
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	s := newSignedRuns(t)
	line := helperLine(t, openSignedRun(t, s, tenantP1, "1h").token)
	old, err := os.ReadFile(s.roster)
	if err != nil {
		t.Fatal(err)
	}
	floor := newFloor(t, "roster-a", s.doc)
	requireHelper(t, "serial 3 at a floor of 3", signedHelperArgs(s, floor), line, "OK\n", "judged with roster roster-a serial 3")
	newer := signRosterAt(t, s, s.roster, 9, time.Minute, true)
	if _, err := policystate.RaiseAuthority(t.Context(), floor, "roster-a", newer.Serial(), newer.Digest()); err != nil {
		t.Fatal(err)
	}
	pinTrees(t, []string{floor})
	before := treesState(t, []string{floor})
	requireHelper(t, "serial 9 without the grant", signedHelperArgs(s, floor), line, "BH\n", runs.ErrUnauthorized.Error())
	writeFixture(t, s.roster, string(old))
	requireHelper(t, "serial 3 put back below a floor of 9", signedHelperArgs(s, floor), line+line, "BH\nBH\n",
		"serial 3 is below the floor's serial 9")
	if moved := treeChanges(before, treesState(t, []string{floor})); len(moved) > 0 {
		t.Errorf("check-token changed the floor directory:\n  %s", strings.Join(moved, "\n  "))
	}
}

// TestCheckTokenTakesNoRosterBelowOneItTook: in one helper, a roster rolled
// back between two requests to one below the serial it took answers BH,
// though the plane's floor, never raised past it, would let a fresh helper
// take it.
func TestCheckTokenTakesNoRosterBelowOneItTook(t *testing.T) {
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	s := newSignedRuns(t)
	line := helperLine(t, openSignedRun(t, s, tenantP1, "1h").token)
	old, err := os.ReadFile(s.roster)
	if err != nil {
		t.Fatal(err)
	}
	floor := newFloor(t, "roster-a", s.doc)
	signRosterAt(t, s, s.roster, 9, time.Minute, true)
	a := signedHelperArgs(s, floor)
	in := &lineByLine{lines: []string{line, line}, between: func() { writeFixture(t, s.roster, string(old)) }}
	var stdout, stderr strings.Builder
	if code := checkTokens(t.Context(), &a, in, time.Now, &stdout, &stderr); code != exitOK || stdout.String() != "BH\nBH\n" ||
		!strings.Contains(stderr.String(), "serial 3 is below this helper's last serial 9") {
		t.Errorf("serial 9 then serial 3 in one helper answered %d %q, stderr %q; want BH twice", code, stdout.String(), stderr.String())
	}
	requireHelper(t, "serial 3 in a fresh helper at a floor of 3", a, line, "OK\n", "judged with roster roster-a serial 3")
}

// lineByLine hands the reader one line at each read, calling between before
// every line but the first.
type lineByLine struct {
	lines   []string
	n       int
	between func()
}

func (r *lineByLine) Read(b []byte) (int, error) {
	if r.n >= len(r.lines) {
		return 0, io.EOF
	}
	if r.n > 0 {
		r.between()
	}
	k := copy(b, r.lines[r.n])
	r.n++
	return k, nil
}

// TestCheckTokenTakesOnlyTheRosterThePlaneTakes: a roster of another id than
// --roster-id, a floor directory missing, unreadable or not listing the id,
// and a floor at the roster's serial with another digest each answer BH; a
// floor at the roster's serial and digest, or holding no serial yet, OK.
func TestCheckTokenTakesOnlyTheRosterThePlaneTakes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads a directory whatever its mode")
	}
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	s := newSignedRuns(t)
	line := helperLine(t, openSignedRun(t, s, tenantP1, "1h").token)
	forked := signRosterAt(t, s, filepath.Join(t.TempDir(), "forked.roster"), 3, 2*time.Minute, false)
	if forked.Digest() == s.doc.Digest() {
		t.Fatal("the forked roster has the roster's digest")
	}
	unreadable := newFloor(t, "roster-a", s.doc)
	if err := os.Chmod(unreadable, 0o100); err != nil { //nolint:gosec // G302: a directory its owner may enter but not list
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) }) //nolint:gosec // G302: as InitAuthority made it
	rosterB := newFloor(t, "roster-b")
	for name, c := range map[string]struct {
		id, floor, answer, stderrSays string
	}{
		"the floor at the roster":        {"roster-a", newFloor(t, "roster-a", s.doc), "OK", "judged with roster roster-a serial 3"},
		"a floor holding no serial yet":  {"roster-a", newFloor(t, "roster-a"), "OK", "judged with roster roster-a serial 3"},
		"another --roster-id":            {"roster-b", rosterB, "BH", "roster roster-a is not --roster-id roster-b"},
		"a floor not listing the id":     {"roster-a", rosterB, "BH", "--floor-dir"},
		"a missing floor directory":      {"roster-a", filepath.Join(t.TempDir(), "none"), "BH", "--floor-dir"},
		"an unreadable floor directory":  {"roster-a", unreadable, "BH", "--floor-dir"},
		"the floor's serial, forked off": {"roster-a", newFloor(t, "roster-a", forked), "BH", "serial 3 is the floor's serial 3 with another digest"},
	} {
		a := signedHelperArgs(s, c.floor)
		a.rosterID = valueList{c.id}
		requireHelper(t, name, a, line, c.answer+"\n", c.stderrSays)
	}
}
