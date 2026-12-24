//go:build unix

package runs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// silentJudge takes what alice's judge takes and gives no answer for a
// closed record while silent.
type silentJudge struct{ silent bool }

func (j *silentJudge) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	if j.silent && r.Record.Closed() {
		return runs.SignedBy{}, runs.ErrAuthority
	}
	return alicesJudge.Judge(ctx, r)
}

func requireUnjudged(t *testing.T, p *runs.Plane, token string, at time.Time) {
	t.Helper()
	if _, err := p.Resolve(t.Context(), token, alice, at); causeOf(t, err) != runs.CauseUnreadable || !errors.Is(err, runs.ErrAuthority) {
		t.Fatalf("Resolve over a closed record nothing judged = %v, want unreadable, ErrAuthority", err)
	}
}

// requireInDoubt requires a refusal as closed for a close in doubt, which is
// neither a replay nor a parent's close.
func requireInDoubt(t *testing.T, err error) {
	t.Helper()
	if causeOf(t, err) != runs.CauseClosed || !errors.Is(err, runs.ErrCloseInDoubt) || errors.Is(err, runs.ErrReplayed) || errors.Is(err, runs.ErrParentClosed) {
		t.Fatalf("Resolve = %v, want closed with ErrCloseInDoubt", err)
	}
}

// TestClosesInDoubtAreBounded: with 63 closes in doubt an open run resolves;
// with 64 every signed resolve is refused while the authority cannot judge
// them, and once it can the next resolve carries each and is answered.
func TestClosesInDoubtAreBounded(t *testing.T) {
	const bound = 64
	dir, a := newSigned(t)
	_, yToken := openSignedRoot(t, a, "alice")
	closed, tokens := openClosed(t, a, bound)
	j := &silentJudge{silent: true}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	for _, token := range tokens[:bound-1] {
		requireUnjudged(t, p, token, at)
	}
	if _, err := p.Resolve(t.Context(), yToken, alice, at); err != nil {
		t.Fatalf("Resolve of y with %d closes in doubt = %v, want it resolved", bound-1, err)
	}
	requireUnjudged(t, p, tokens[bound-1], at)
	for range 2 {
		if _, err := p.Resolve(t.Context(), yToken, alice, at); causeOf(t, err) != runs.CauseUnreadable || !errors.Is(err, runs.ErrUncarried) {
			t.Fatalf("Resolve of y with %d closes in doubt = %v, want unreadable, ErrUncarried", bound, err)
		}
	}
	j.silent = false
	if _, err := p.Resolve(t.Context(), yToken, alice, at); err != nil {
		t.Fatalf("Resolve of y once the closes can be judged: %v", err)
	}
	for _, id := range closed {
		if !closeCarried(t, dir, id) {
			t.Fatalf("the close of %s is not in state/", id)
		}
	}
}

// TestHeldClosesAndClosesInDoubtShareOneBound: 63 closes in doubt and one
// state/ did not take refuse every signed resolve.
func TestHeldClosesAndClosesInDoubtShareOneBound(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser writes a directory whatever its mode")
	}
	const bound = 64
	dir, a := newSigned(t)
	_, tokens := openClosed(t, a, bound)
	j := &silentJudge{silent: true}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	for _, token := range tokens[:bound-1] {
		requireUnjudged(t, p, token, at)
	}
	j.silent = false
	state := filepath.Join(dir, "state")
	if err := os.Chmod(state, 0o500); err != nil { //nolint:gosec // G302: read and search only, so no close can be carried
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(state, 0o700) }) //nolint:gosec // G302: as the layout made it
	resolveClosed(t, p, tokens[bound-1:], at)
	j.silent = true
	if _, err := p.Resolve(t.Context(), tokens[0], alice, at); !errors.Is(err, runs.ErrUncarried) {
		t.Fatalf("Resolve with %d closes in doubt and one held = %v, want ErrUncarried", bound-1, err)
	}
}

// TestACarriedCloseIsNeverInDoubt: a closed record nothing can judge, of a
// run whose close state/ holds, takes no room among the closes in doubt.
func TestACarriedCloseIsNeverInDoubt(t *testing.T) {
	dir, a := newSigned(t)
	_, tokens := openClosed(t, a, 1)
	j := &silentJudge{}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	resolveClosed(t, p, tokens, at)
	j.silent = true
	requireUnjudged(t, p, tokens[0], at)
	if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
		t.Fatalf("closes_in_doubt = %d, want 0: state/ holds the close", n)
	}
}

// TestAnAncestorsCloseByASignerNoLongerAuthorizedIsCarried: the grandchild's
// first call reads its parent closed by bob, who may no longer operate
// there; the parent's open record put back does not let the grandchild in.
func TestAnAncestorsCloseByASignerNoLongerAuthorizedIsCarried(t *testing.T) {
	dir, a := newSigned(t)
	root, _ := openSignedRoot(t, a, "alice")
	child, _ := openSignedChild(t, a, root.ID, opened)
	open := readBytes(t, recordPath(dir, child.ID))
	grand, grandToken := openSignedChild(t, a, child.ID, opened)
	if _, _, err := a.CloseSigned(t.Context(), child.ID, opened.Add(time.Minute), testSigner("bob"), takeKey("alice", "bob")); err != nil {
		t.Fatal(err)
	}
	p := signedPlane(t, dir, standingJudge)
	at := opened.Add(2 * time.Minute)
	if _, err := p.Resolve(t.Context(), grandToken, alice, at); causeOf(t, err) != runs.CauseUnreadable || !errors.Is(err, runs.ErrUnauthorized) {
		t.Fatalf("Resolve below a parent bob closed = %v, want unreadable, ErrUnauthorized", err)
	}
	writeFile(t, recordPath(dir, child.ID), open)
	_, err := p.Resolve(t.Context(), grandToken, alice, at)
	requireParentClosed(t, err)
	if !closeCarried(t, dir, child.ID) {
		t.Errorf("the close bob signed is not in state/")
	}
	requireSeen(t, dir, grand.ID, false)
}

// TestAnAncestorsCloseNothingJudgedIsHeldInDoubt: the grandchild's first
// call reads its parent's closed record while the authority gives no answer;
// the parent's open record put back lets in neither of them until the plane
// takes the closed record, which then refuses both as closed.
func TestAnAncestorsCloseNothingJudgedIsHeldInDoubt(t *testing.T) {
	dir, a := newSigned(t)
	root, _ := openSignedRoot(t, a, "alice")
	child, childToken := openSignedChild(t, a, root.ID, opened)
	open := readBytes(t, recordPath(dir, child.ID))
	grand, grandToken := openSignedChild(t, a, child.ID, opened)
	closeSigned(t, a, child.ID, opened.Add(time.Minute))
	closed := readBytes(t, recordPath(dir, child.ID))
	j := &silentJudge{silent: true}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	requireUnjudged(t, p, grandToken, at)
	j.silent = false
	writeFile(t, recordPath(dir, child.ID), open)
	for _, token := range []string{grandToken, childToken} {
		_, err := p.Resolve(t.Context(), token, alice, at)
		requireInDoubt(t, err)
	}
	if closeCarried(t, dir, child.ID) {
		t.Fatal("a close nothing judged is in state/")
	}
	writeFile(t, recordPath(dir, child.ID), closed)
	resolveClosed(t, p, []string{childToken}, at)
	writeFile(t, recordPath(dir, child.ID), open)
	_, err := p.Resolve(t.Context(), grandToken, alice, at)
	requireParentClosed(t, err)
	requireSeen(t, dir, grand.ID, false)
}
