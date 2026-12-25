package signedruns_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/runs"
)

// signedElsewhere is the record file raw signed again by alice, saying that
// it was signed for another records/.
func signedElsewhere(t *testing.T, raw []byte) []byte {
	t.Helper()
	var env struct {
		PayloadType string              `json:"payloadType"`
		Payload     string              `json:"payload"`
		Signatures  []map[string]string `json:"signatures"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatal(err)
	}
	body["records"] = filepath.Join(t.TempDir(), "records")
	if payload, err = canon.Canonicalize(body); err != nil {
		t.Fatal(err)
	}
	sig, err := bundle.SignBytesAs(env.PayloadType, payload, key("alice"))
	if err != nil {
		t.Fatal(err)
	}
	env.Payload = base64.StdEncoding.EncodeToString(payload)
	env.Signatures[0]["sig"] = base64.StdEncoding.EncodeToString(sig)
	out, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestAtTheBoundOnlyClosesTakenAreWritten: 64 closes are in doubt when the
// authority answers again, and by then some records changed: 20 are the open
// record put back, one a close mallory signs, one a close alice signed for
// another directory, and one a close by bob, who may not operate A. The next
// resolve writes bob's close and every genuine one, whatever it met before
// them, and none of the others, which stay in doubt.
func TestAtTheBoundOnlyClosesTakenAreWritten(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	mine, mineToken := w.open(t, "alice", "A")
	p := a.plane(t, w.dir)
	type closedRun struct {
		id, token string
		open      []byte
	}
	var all []closedRun
	for range 64 {
		rec, token, open := w.closed(t)
		all = append(all, closedRun{rec.ID, token, open})
	}
	end := outages["a floor that cannot be read"](t, a)
	for _, r := range all {
		wantRefused(t, "a closed record with no authority", p, r.token, runs.CauseUnreadable, runs.ErrAuthority)
	}
	end()
	forged, elsewhere, byBob, putBack, genuine := all[0], all[1], all[2], all[3:23], all[23:]
	for by, r := range map[string]closedRun{"mallory": forged, "bob": byBob} {
		write(t, recordFile(w, r.id), r.open)
		w.closeAs(t, by, r.id)
	}
	write(t, recordFile(w, elsewhere.id), signedElsewhere(t, readFile(t, recordFile(w, elsewhere.id))))
	for _, r := range putBack {
		write(t, recordFile(w, r.id), r.open)
	}

	wantResolved(t, "an open run at the bound", p, mineToken, mine.ID)
	wantCarried(t, "a forged close", w, forged.id, false)
	wantCarried(t, "a close signed for another directory", w, elsewhere.id, false)
	wantCarried(t, "a close by an operator who may not operate there", w, byBob.id, true)
	for _, r := range putBack {
		wantCarried(t, "an open record put back", w, r.id, false)
	}
	for _, r := range genuine {
		wantCarried(t, "a genuine close", w, r.id, true)
	}
	if n := p.SignedCounts(); n["closes_in_doubt"] != 64 || n["closes_in_doubt_now"] != 22 {
		t.Errorf("SignedCounts = %v, want 64 closes once in doubt and 22 now", n)
	}
	wantRefused(t, "the control, the record signed for another directory", p, elsewhere.token, runs.CauseUnreadable, runs.ErrOtherDirectory)
	wantRefused(t, "an open record put back", p, putBack[0].token, runs.CauseClosed, runs.ErrCloseInDoubt)
}

// hangsUpAtNth is a judge whose caller goes away as it is asked for the nth
// closed record since asked was last zero.
type hangsUpAtNth struct {
	to       runs.Judge
	c        *caller
	n, asked int
}

func (j *hangsUpAtNth) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	if r.Record.Closed() {
		if j.asked++; j.asked == j.n {
			j.c.hangUp()
		}
	}
	return j.to.Judge(ctx, r)
}

// TestACallerThatHangsUpEndsTheSettlingOfDoubts: 64 closes are in doubt when
// the authority answers again, and the next caller goes away as the second
// of them is judged. The pass ends there: the first is carried, the 63 left
// stay in doubt, and none is added.
func TestACallerThatHangsUpEndsTheSettlingOfDoubts(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	mine, mineToken := w.open(t, "alice", "A")
	c := &caller{}
	j := &hangsUpAtNth{to: a.judge(t), c: c}
	p := planeOf(t, w.dir, j)
	tokens, open := map[string]string{}, map[string][]byte{}
	for range 64 {
		rec, token, raw := w.closed(t)
		tokens[rec.ID], open[rec.ID] = token, raw
	}
	end := outages["a floor that cannot be read"](t, a)
	for _, token := range tokens {
		wantRefused(t, "a closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
	}
	end()
	j.n, j.asked = 2, 0
	if err := c.resolve(t, p, mineToken); !causeIs(err, runs.CauseUnreadable, runs.ErrAuthority) {
		t.Errorf("the call whose caller hung up = %v, want unreadable, ErrAuthority", err)
	}
	if n := p.SignedCounts(); j.asked != 2 || n["closes_carried"] != 1 || n["closes_in_doubt"] != 64 || n["closes_in_doubt_now"] != 63 {
		t.Fatalf("%d closes judged and SignedCounts = %v; want 2 judged, 1 carried, 64 once in doubt and 63 now", j.asked, n)
	}
	var left string
	for id := range tokens {
		if _, err := os.Lstat(filepath.Join(w.dir, runs.StateDir, id+".closed")); errors.Is(err, fs.ErrNotExist) {
			left = id
		}
	}
	write(t, recordFile(w, left), open[left])
	wantRefused(t, "the open record of a run left in doubt", p, tokens[left], runs.CauseClosed, runs.ErrCloseInDoubt)
	wantResolved(t, "an open run once the pass made room", p, mineToken, mine.ID)
}
