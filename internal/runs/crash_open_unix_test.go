//go:build unix

package runs_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/guardana/control/internal/runs"
)

// stopAt puts at path a directory no removal takes, whatever stood there
// moved aside, so that the operation that next removes path stops there with
// what came before it done and nothing after it. The function it returns
// puts back what stood there.
func stopAt(t *testing.T, path string) (restore func()) {
	t.Helper()
	aside := filepath.Join(t.TempDir(), "aside")
	stood := true
	if err := os.Rename(path, aside); os.IsNotExist(err) {
		stood = false
	} else if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(path, "in-the-way"), nil)
	return func() {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if !stood {
			return
		}
		if err := os.Rename(aside, path); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAnOpenWritesItsStateThenItsLockThenItsRecord: an open stopped at the
// state's temporary name leaves nothing, and one stopped at the record's
// leaves the state and the lock. The run id and the token are those the open
// would have answered, and the token names no run.
func TestAnOpenWritesItsStateThenItsLockThenItsRecord(t *testing.T) {
	for name, c := range map[string]struct {
		at   string
		left []string
	}{
		"at the state":  {".state.tmp", nil},
		"at the record": {".run.tmp", []string{".lock", ".state.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, a, _ := setup(t)
			twin := openAdmin(t, newDir(t))
			cryptotest.SetGlobalRandom(t, 1)
			rec, token := openRoot(t, twin)
			cryptotest.SetGlobalRandom(t, 1)
			restore := stopAt(t, filepath.Join(dir, rec.ID+c.at))
			if _, _, err := a.Open(t.Context(), runs.OpenRequest{Who: alice, TTL: time.Hour, Now: opened}); err == nil {
				t.Fatal("the open was not stopped")
			}
			restore()
			var want []string
			for _, suffix := range c.left {
				want = append(want, rec.ID+suffix)
			}
			if got := namesIn(t, dir); !slices.Equal(got, append(want, "runs.meta")) {
				t.Errorf("the stopped open left %v, want %v beside the marker", got, want)
			}
			if _, err := openPlane(t, dir).Resolve(t.Context(), token, alice, opened); causeOf(t, err) != runs.CauseUnknown {
				t.Errorf("Resolve of the token the open never answered = %v, want unknown", err)
			}
		})
	}
}

// openCut is a point an open is killed at after its state: whether its lock
// is made by then, and how much of its record stands at the temporary name.
type openCut struct {
	lock   bool
	record func(raw []byte) []byte
}

func whole(raw []byte) []byte { return raw }

func torn(raw []byte) []byte { return raw[:len(raw)/2] }

// killedOpen makes of the finished open of id in dir what one killed at c
// leaves, and returns the names of its files that stand.
func killedOpen(t *testing.T, dir, id string, c openCut) []string {
	t.Helper()
	record := filepath.Join(dir, id+".run.json")
	raw := readBytes(t, record)
	gone := []string{record}
	if !c.lock {
		gone = append(gone, filepath.Join(dir, id+".lock"))
	}
	for _, path := range gone {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if c.record != nil {
		writeFile(t, filepath.Join(dir, id+".run.tmp"), c.record(raw))
	}
	return slices.DeleteFunc(namesIn(t, dir), func(name string) bool { return name == "runs.meta" })
}

// requireNoRun holds a restart over a killed open to seeing no run: the
// token is unknown to the plane, and the operator lists and prunes nothing,
// so the files left stay where they are.
func requireNoRun(t *testing.T, a *runs.Admin, p *runs.Plane, token, dir string, left []string) {
	t.Helper()
	if _, err := p.Resolve(t.Context(), token, alice, opened); causeOf(t, err) != runs.CauseUnknown {
		t.Errorf("Resolve of the killed open's token = %v, want unknown", err)
	}
	if l, err := a.List(t.Context(), 10); err != nil || len(l.Records) != 0 || !l.Complete {
		t.Errorf("List = %+v, %v; want no run", l, err)
	}
	cut := opened.Add(2 * time.Hour)
	req := runs.PruneRequest{Scope: ofAlice, ExpiredBefore: cut, Archive: filepath.Join(t.TempDir(), "archive"), Now: cut}
	if got, err := a.Prune(t.Context(), req); err != nil || len(got.Trees)+len(got.Refused)+got.Foreign != 0 {
		t.Errorf("Prune = %+v, %v; want nothing found", got, err)
	}
	if got := namesIn(t, dir); !slices.Equal(got, append(slices.Clone(left), "runs.meta")) {
		t.Errorf("the directory holds %v, want %v and the marker", got, left)
	}
}

// TestAnOpenKilledBeforeItsRecordStandsOpensNoRun: killed after the state,
// after the lock, or with its record at the temporary name, whole or torn,
// an open leaves no run: a restarted plane and the operator see none, and
// the next open and its token work beside what was left.
func TestAnOpenKilledBeforeItsRecordStandsOpensNoRun(t *testing.T) {
	for name, c := range map[string]struct {
		cut  openCut
		left []string
	}{
		"after the state":        {openCut{}, []string{".state.json"}},
		"after the lock":         {openCut{lock: true}, []string{".lock", ".state.json"}},
		"with a torn temporary":  {openCut{lock: true, record: torn}, []string{".lock", ".run.tmp", ".state.json"}},
		"with a whole temporary": {openCut{lock: true, record: whole}, []string{".lock", ".run.tmp", ".state.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, a, _ := setup(t)
			rec, token := openRoot(t, a)
			left := killedOpen(t, dir, rec.ID, c.cut)
			for i, suffix := range c.left {
				if i >= len(left) || len(left) != len(c.left) || left[i] != rec.ID+suffix {
					t.Fatalf("the killed open left %v, want the files %v", left, c.left)
				}
			}
			p := openPlane(t, dir)
			requireNoRun(t, a, p, token, dir, left)
			next, nextToken := openRoot(t, a)
			if run, err := p.Resolve(t.Context(), nextToken, alice, opened); err != nil || run.ID != next.ID {
				t.Errorf("the next open's token = %+v, %v; want the run %s", run, err, next.ID)
			}
			expectPresent(t, dir, left)
		})
	}
}

// TestASignedOpenKilledBeforeItsRecordStandsOpensNoRun: a signed open writes
// its record alone. Killed with it at the temporary name, though whole and
// signed by alice, it leaves no run for a start to survey or a call to name.
func TestASignedOpenKilledBeforeItsRecordStandsOpensNoRun(t *testing.T) {
	for name, record := range map[string]func([]byte) []byte{"a torn temporary": torn, "a whole temporary": whole} {
		t.Run(name, func(t *testing.T) {
			dir, a := newSigned(t)
			rec, token := openSignedRoot(t, a, "alice")
			records := filepath.Join(dir, "records")
			left := killedOpen(t, records, rec.ID, openCut{lock: true, record: record})
			if !slices.Equal(left, []string{rec.ID + ".run.tmp"}) {
				t.Fatalf("the killed open left %v, want the record's temporary alone", left)
			}
			p := signedPlane(t, dir, alicesJudge)
			if s, err := p.CarryCloses(t.Context(), 10, opened); err != nil || s.Records != 0 {
				t.Errorf("CarryCloses = %+v, %v; want no record", s, err)
			}
			requireNoRun(t, a, p, token, records, left)
			if names := namesIn(t, filepath.Join(dir, "state")); len(names) != 0 {
				t.Errorf("state/ holds %v, want nothing", names)
			}
			next, nextToken := openSignedRoot(t, a, "alice")
			if run, err := p.Resolve(t.Context(), nextToken, alice, opened); err != nil || run.ID != next.ID {
				t.Errorf("the next open's token = %+v, %v; want the run %s", run, err, next.ID)
			}
		})
	}
}
