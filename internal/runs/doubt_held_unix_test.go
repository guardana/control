//go:build unix

package runs_test

import (
	"errors"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// requireDoubtsNow requires p to hold now closes in doubt, of the ever it
// came to hold.
func requireDoubtsNow(t *testing.T, what string, p *runs.Plane, ever, now uint64) {
	t.Helper()
	if n := p.SignedCounts(); n["closes_in_doubt"] != ever || n["closes_in_doubt_now"] != now {
		t.Fatalf("%s: %d closes once in doubt and %d now, want %d and %d", what, n["closes_in_doubt"], n["closes_in_doubt_now"], ever, now)
	}
}

// TestACloseInDoubtThatIsHeldIsNoLongerInDoubt: a close in doubt is taken
// once the judge answers, while state/ takes no write, so the plane holds it.
// It is out of doubt from then on, and still once state/ has it.
func TestACloseInDoubtThatIsHeldIsNoLongerInDoubt(t *testing.T) {
	dir, a := newSigned(t)
	_, otherToken := openSignedRoot(t, a, "alice")
	closed, tokens := openClosed(t, a, 1)
	j := &silentJudge{silent: true}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	requireUnjudged(t, p, tokens[0], at)
	requireDoubtsNow(t, "the close nothing judged", p, 1, 1)
	j.silent = false
	allow := refuseWrites(t, dir)
	resolveClosed(t, p, tokens, at)
	if closeCarried(t, dir, closed[0]) {
		t.Fatal("state/ took the close, so nothing is held")
	}
	requireDoubtsNow(t, "the close held", p, 1, 0)
	allow()
	if _, err := p.Resolve(t.Context(), otherToken, alice, at); err != nil {
		t.Fatalf("Resolve of another run once state/ takes writes: %v", err)
	}
	if !closeCarried(t, dir, closed[0]) {
		t.Fatal("the held close is not in state/ after the next resolve")
	}
	requireDoubtsNow(t, "the close carried", p, 1, 0)
}

// TestACloseThatLeavesTheDoubtsHeldTakesOnePlace: of 63 closes in doubt one
// becomes held, so 62 and one count toward the bound of 64 and an open run
// resolves. One more in doubt reaches the bound, and the held one written
// makes room again.
func TestACloseThatLeavesTheDoubtsHeldTakesOnePlace(t *testing.T) {
	const bound = 64
	dir, a := newSigned(t)
	_, openToken := openSignedRoot(t, a, "alice")
	closed, tokens := openClosed(t, a, bound)
	j := &silentJudge{}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	if _, err := p.Resolve(t.Context(), openToken, alice, at); err != nil {
		t.Fatalf("the open run's call, which starts its state: %v", err)
	}
	j.silent = true
	for _, token := range tokens[:bound-1] {
		requireUnjudged(t, p, token, at)
	}
	j.silent = false
	allow := refuseWrites(t, dir)
	resolveClosed(t, p, tokens[:1], at)
	j.silent = true
	if _, err := p.Resolve(t.Context(), openToken, alice, at); err != nil {
		t.Fatalf("Resolve with %d closes in doubt and one held = %v, want the run", bound-2, err)
	}
	requireUnjudged(t, p, tokens[bound-1], at)
	if _, err := p.Resolve(t.Context(), openToken, alice, at); causeOf(t, err) != runs.CauseUnreadable || !errors.Is(err, runs.ErrUncarried) {
		t.Fatalf("Resolve with %d closes in doubt and one held = %v, want unreadable, ErrUncarried", bound-1, err)
	}
	allow()
	if _, err := p.Resolve(t.Context(), openToken, alice, at); err != nil {
		t.Fatalf("Resolve once state/ took the held close = %v, want the run", err)
	}
	if !closeCarried(t, dir, closed[0]) {
		t.Error("the held close is not in state/")
	}
	requireDoubtsNow(t, "the held close carried", p, bound, bound-1)
}
