//go:build unix

package runs_test

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"github.com/guardana/control/internal/runs"
)

// moveUnder makes the signed record of run id name root as its root in place
// of from. The signature no longer holds, which the judges of these tests
// leave unread.
func moveUnder(t *testing.T, dir, id, from, root string) {
	t.Helper()
	rewrite(t, dir, "records/"+id+".run.json", func(m map[string]json.RawMessage) {
		var body []byte
		if err := json.Unmarshal(m["payload"], &body); err != nil {
			t.Fatal(err)
		}
		was := `"root":"` + from + `"`
		if n := strings.Count(string(body), was); n != 1 {
			t.Fatalf("the record of %s names the root %s %d times, want once", id, from, n)
		}
		moved := strings.Replace(string(body), was, `"root":"`+root+`"`, 1)
		m["payload"] = json.RawMessage(`"` + base64.StdEncoding.EncodeToString([]byte(moved)) + `"`)
	})
}

// TestAnAncestorsCloseInABrokenTreeIsCarried: a child's first call meets its
// parent's closed record, which is under another root than the child names. The
// child is refused as in a broken tree, and the close counts all the same: the
// parent's open record put back is refused.
func TestAnAncestorsCloseInABrokenTreeIsCarried(t *testing.T) {
	dir, a := newSigned(t)
	root, _ := openSignedRoot(t, a, "alice")
	other, _ := openSignedRoot(t, a, "alice")
	parent, parentToken := openSignedChild(t, a, root.ID, opened)
	child, childToken := openSignedChild(t, a, parent.ID, opened)
	open := readBytes(t, recordPath(dir, parent.ID))
	closeSigned(t, a, parent.ID, presentedAt)
	moveUnder(t, dir, child.ID, root.ID, other.ID)
	p := signedPlane(t, dir, alicesJudge)
	for id, want := range map[string]string{parent.ID: root.ID, child.ID: other.ID} {
		if rec, err := p.Lookup(t.Context(), id); err != nil || rec.Root != want || rec.Closed() != (id == parent.ID) {
			t.Fatalf("Lookup of %s = %+v, %v; want root %s and only the parent closed", id, rec, err, want)
		}
	}
	if closeCarried(t, dir, parent.ID) {
		t.Fatal("state/ holds the parent's close before the child's call")
	}

	_, err := p.Resolve(t.Context(), childToken, alice, presentedAt)
	requireTold(t, "the child", err, runs.CauseUnreadable, runs.ErrTreeBroken)
	requireSeen(t, dir, child.ID, false)
	if !closeCarried(t, dir, parent.ID) {
		t.Error("the parent's close is not in state/ after the child's call")
	}
	writeFile(t, recordPath(dir, parent.ID), open)
	_, err = p.Resolve(t.Context(), parentToken, alice, presentedAt)
	requireTold(t, "the parent's open record put back", err, runs.CauseClosed, runs.ErrReplayed)
}

// TestAChildIsToldItsParentsCloseWasNotWritten: a child's first call meets its
// parent's closed record while state/ takes no write. The one refusal says that
// the parent was closed and why its close was not written, and the close is
// held.
func TestAChildIsToldItsParentsCloseWasNotWritten(t *testing.T) {
	dir, a := newSigned(t)
	root, _ := openSignedRoot(t, a, "alice")
	parent, parentToken := openSignedChild(t, a, root.ID, opened)
	child, childToken := openSignedChild(t, a, parent.ID, opened)
	open := readBytes(t, recordPath(dir, parent.ID))
	closeSigned(t, a, parent.ID, presentedAt)
	p := signedPlane(t, dir, alicesJudge)
	refuseWrites(t, dir)

	_, err := p.Resolve(t.Context(), childToken, alice, presentedAt)
	requireTold(t, "the child", err, runs.CauseClosed, runs.ErrParentClosed)
	requireTold(t, "the child, of the write", err, runs.CauseClosed, fs.ErrPermission)
	requireSeen(t, dir, child.ID, false)
	if closeCarried(t, dir, parent.ID) {
		t.Error("state/ holds the parent's close, want its write refused")
	}
	requireCounted(t, "after the child's call", p, 1, 0, 0)
	writeFile(t, recordPath(dir, parent.ID), open)
	_, err = p.Resolve(t.Context(), parentToken, alice, presentedAt)
	requireTold(t, "the parent's open record put back", err, runs.CauseClosed, runs.ErrReplayed)
}
