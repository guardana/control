//go:build unix

package notify

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The names and bodies a started state holds, spelled out rather than taken
// from the code under test.
const (
	stateList   = "delivered.jsonl"
	stateDigest = "log-first-line.sha256"
	stateMarker = "notify-state"
	stateBody   = "notify-state 1\n"
)

// TestAStartKilledBeforeItsMarkerStartsNothing: whatever a start killed before
// its marker leaves, a run without init refuses the directory, delivers
// nothing and changes nothing in it, and init starts it: each alert is then
// delivered once, and not again by the run after.
func TestAStartKilledBeforeItsMarkerStartsNothing(t *testing.T) {
	left := map[string]string{}
	for _, step := range []struct {
		name string
		make map[string]string
		gone string
	}{
		{name: "nothing made"},
		{name: "the lock made", make: map[string]string{"lock": ""}},
		{name: "the list's temporary file made", make: map[string]string{".tmp-LIST": ""}},
		{name: "the list made", make: map[string]string{stateList: ""}, gone: ".tmp-LIST"},
		{name: "the digest's temporary file made", make: map[string]string{".tmp-DIGEST": ""}},
		{name: "the digest made", make: map[string]string{stateDigest: ""}, gone: ".tmp-DIGEST"},
		{name: "the marker's temporary file torn", make: map[string]string{".tmp-MARKER": stateBody[:4]}},
		{name: "the marker's temporary file whole", make: map[string]string{".tmp-MARKER": stateBody}},
	} {
		delete(left, step.gone)
		for name, body := range step.make {
			left[name] = body
		}
		t.Run(step.name, func(t *testing.T) {
			r := newRig(t)
			r.write(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert))
			for name, body := range left {
				mustDo(t, os.WriteFile(filepath.Join(r.state, name), []byte(body), 0o600))
			}
			wantNotStarted(t, r, left)
			wantSummary(t, r.run(t, r.options(true)), 2, 0, 0, 0)
			wantSummary(t, r.run(t, r.options(false)), 0, 2, 0, 0)
			if got, want := r.received(t), r.logLine(t, idA, confirmed)+r.logLine(t, idB, confirmed); got != want {
				t.Errorf("the program received\n%s\nwant each alert once:\n%s", got, want)
			}
		})
	}
}

// wantNotStarted requires a run without init to refuse the rig's state,
// deliver nothing and leave exactly the files want in it.
func wantNotStarted(t *testing.T, r rig, want map[string]string) {
	t.Helper()
	s, err := Run(t.Context(), r.options(false))
	wantIs(t, "a run without init", err, ErrNotInitialised)
	wantSummary(t, s, 0, 0, 0, 0)
	if got := r.received(t); got != "" {
		t.Errorf("the refused run delivered %q", got)
	}
	entries, err := os.ReadDir(r.state)
	mustDo(t, err)
	for _, e := range entries {
		body, err := os.ReadFile(filepath.Join(r.state, e.Name()))
		mustDo(t, err)
		if wanted, ok := want[e.Name()]; !ok || string(body) != wanted {
			t.Errorf("the refused run left %s holding %q", e.Name(), body)
		}
	}
	if len(entries) != len(want) {
		t.Errorf("the refused run left %d entries, want %d", len(entries), len(want))
	}
}

// TestAStartThatStopsMidwayLeavesNoMarker: a directory at a name the start
// puts a file at stops it there, at each file it makes before the marker. The
// run delivers nothing and leaves no marker, so nothing takes the state for a
// started one, and init starts it once the way is clear.
func TestAStartThatStopsMidwayLeavesNoMarker(t *testing.T) {
	for _, tc := range []struct {
		blocked string
		// made is whether the list stands when the start stops.
		made bool
	}{
		{stateList, false},
		{stateDigest, true},
	} {
		t.Run(tc.blocked, func(t *testing.T) {
			r := newRig(t)
			r.write(t, finding(idA, confirmed, alert))
			block := filepath.Join(r.state, tc.blocked)
			mustDo(t, os.Mkdir(block, 0o700))
			s, err := Run(t.Context(), r.options(true))
			if err == nil {
				t.Fatal("a start that could not make its files went through")
			}
			wantSummary(t, s, 0, 0, 0, 0)
			if _, err := os.Lstat(filepath.Join(r.state, stateMarker)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the start stopped at %s and left a marker: %v", tc.blocked, err)
			}
			if info, err := os.Lstat(filepath.Join(r.state, stateList)); (err == nil && info.Mode().IsRegular()) != tc.made {
				t.Errorf("the start stopped at %s with the list %v, %v; want it made: %t", tc.blocked, info, err, tc.made)
			}
			mustDo(t, os.Remove(block))
			_, err = Run(t.Context(), r.options(false))
			wantIs(t, "a run without init", err, ErrNotInitialised)
			if got := r.received(t); got != "" {
				t.Errorf("a state never started delivered %q", got)
			}
			wantSummary(t, r.run(t, r.options(true)), 1, 0, 0, 0)
		})
	}
}
