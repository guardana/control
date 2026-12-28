package signedruns_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

// TestAtTheBoundOnlyClosesTakenAreWritten: 64 closed records are in doubt
// when the authority answers again, one under a signature that is not alice's
// and one signed by bob, who may not operate A, and by then some files
// changed: 20 hold the open record put back, one a close alice signed for
// another directory, and one is gone. The next resolve judges the records it
// kept: it writes bob's close and every one of alice's, drops the forged one,
// and leaves none in doubt.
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
	forged, byBob, elsewhere, gone, putBack := all[0], all[1], all[2], all[3], all[4:24]
	write(t, recordFile(w, forged.id), withSignatureOf(t, readFile(t, recordFile(w, forged.id)), forged.open))
	write(t, recordFile(w, byBob.id), byBob.open)
	w.closeAs(t, "bob", byBob.id)
	end := outages["a floor that cannot be read"](t, a)
	for _, r := range all {
		wantRefused(t, "a closed record with no authority", p, r.token, runs.CauseUnreadable, runs.ErrAuthority)
	}
	end()
	write(t, recordFile(w, elsewhere.id), signedElsewhere(t, readFile(t, recordFile(w, elsewhere.id))))
	if err := os.Remove(recordFile(w, gone.id)); err != nil {
		t.Fatal(err)
	}
	for _, r := range putBack {
		write(t, recordFile(w, r.id), r.open)
	}

	wantResolved(t, "an open run at the bound", p, mineToken, mine.ID)
	wantCarried(t, "a forged close", w, forged.id, false)
	for _, r := range all[1:] {
		wantCarried(t, "a close an operator's key signed", w, r.id, true)
	}
	if n := p.SignedCounts(); n["closes_in_doubt"] != 64 || n["closes_in_doubt_now"] != 0 {
		t.Errorf("SignedCounts = %v, want 64 closes once in doubt and none now", n)
	}
	wantRefused(t, "the control, the record signed for another directory", p, elsewhere.token, runs.CauseUnreadable, runs.ErrOtherDirectory)
	wantRefused(t, "an open record put back", p, putBack[0].token, runs.CauseClosed, runs.ErrReplayed)
	write(t, recordFile(w, forged.id), forged.open)
	wantResolved(t, "the open record put back over the forged close", p, forged.token, forged.id)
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

// TestACallerThatHangsUpDoesNotEndThePass: 64 closes are in doubt when the
// authority answers again, and the next caller goes away as the second of
// them is judged. The pass goes on and carries all 64. The caller's own open
// record is judged under its ended context, so its call is refused.
func TestACallerThatHangsUpDoesNotEndThePass(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	mine, mineToken := w.open(t, "alice", "A")
	c := &caller{}
	j := &hangsUpAtNth{to: a.judge(t), c: c}
	p := planeOf(t, w.dir, j)
	tokens := map[string]string{}
	for range 64 {
		rec, token, _ := w.closed(t)
		tokens[rec.ID] = token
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
	if n := p.SignedCounts(); j.asked != 64 || n["closes_carried"] != 64 || n["closes_in_doubt"] != 64 || n["closes_in_doubt_now"] != 0 {
		t.Fatalf("%d closes judged and SignedCounts = %v; want 64 judged and carried, 64 once in doubt and none now", j.asked, n)
	}
	for id := range tokens {
		wantCarried(t, "a close the pass settled after the caller left", w, id, true)
	}
	wantResolved(t, "the open run for a caller that stays", p, mineToken, mine.ID)
}
