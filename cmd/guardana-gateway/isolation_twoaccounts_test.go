//go:build twoaccounts && unix

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/approvals/inbox"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/holdjournal"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stoplist"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// isoState is what became of one act of one account.
type isoState string

const (
	isoAccepted    isoState = "accepted"
	isoRefused     isoState = "refused"
	isoUnavailable isoState = "unavailable"
)

// isoOutcome is what one act of an account came to, and what it says of it.
type isoOutcome struct {
	State   isoState
	Detail  string
	Hold    string            `json:",omitempty"`
	Token   string            `json:",omitempty"`
	Answers map[string]uint64 `json:",omitempty"`
}

// isoRefusals are the product's own answers that another account, or an
// operator without the grant, may not do or own what it did or owns.
var isoRefusals = []error{
	files.ErrOwner, policystate.ErrOwner, runs.ErrOwner, runs.ErrUnauthorized, pause.ErrDirOwner, pause.ErrUnauthorized,
	stoplist.ErrDirOwner, reaction.ErrHeaderUnsigned, enforce.ErrSocketDir,
	approvals.ErrOwner, inbox.ErrInboxOwner, holdjournal.ErrOwner,
}

// isoOf is the outcome of an act that ended in err. denied is what the
// kernel's own refusal means: refused for an account reaching for another's
// files, unavailable for a plane that cannot open its store. An error it
// cannot place has no state, which fails the test that asked.
func isoOf(err error, denied isoState) isoOutcome {
	if err == nil {
		return isoOutcome{State: isoAccepted}
	}
	for _, refusal := range isoRefusals {
		// A poller carries its cause as text alone.
		if errors.Is(err, refusal) || strings.Contains(err.Error(), refusal.Error()) {
			return isoOutcome{State: isoRefused, Detail: err.Error()}
		}
	}
	if errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), fs.ErrPermission.Error()) {
		return isoOutcome{State: denied, Detail: err.Error()}
	}
	// A plane whose roster floor is unusable has no operator authority, and
	// says so of what the authority was asked to judge.
	if strings.Contains(err.Error(), pause.ErrAuthority.Error()) {
		return isoOutcome{State: isoUnavailable, Detail: err.Error()}
	}
	return isoOutcome{Detail: err.Error()}
}

// isoTell prints o for the starting test and returns the exit status.
func isoTell(o isoOutcome) int {
	raw, err := json.Marshal(o)
	if err != nil {
		return 2
	}
	return tellParent(string(raw))
}

// isoRead is the outcome one line of a child's output holds.
func isoRead(t *testing.T, what string, line []byte) isoOutcome {
	t.Helper()
	var o isoOutcome
	if err := json.Unmarshal(line, &o); err != nil {
		t.Fatalf("%s: the child printed %q: %v", what, line, err)
	}
	return o
}

// isoAs runs role as a over arg and returns the outcome it printed. A child
// that fails, prints anything else or outlives a minute fails the test.
func isoAs(t *testing.T, a account, role, arg string) isoOutcome {
	t.Helper()
	cmd := a.command(t, role, arg)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting %s as uid %d: %v", role, a.uid, err)
	}
	kill := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	err := cmd.Wait()
	kill.Stop()
	if err != nil {
		t.Fatalf("%s as uid %d over %s: %v: %q %q", role, a.uid, arg, err, stdout.String(), stderr.String())
	}
	return isoRead(t, role, stdout.Bytes())
}

func isoJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// isoWant fails the test unless o is state and its detail holds every one of
// says.
func isoWant(t *testing.T, what string, o isoOutcome, state isoState, says ...string) {
	t.Helper()
	if o.State != state {
		t.Errorf("%s: %q, %s; want %s", what, o.State, o.Detail, state)
		return
	}
	for _, s := range says {
		if !strings.Contains(o.Detail, s) {
			t.Errorf("%s: %s, %q; want it to say %q", what, o.State, o.Detail, s)
		}
	}
}

// isoKernelRefused fails the test unless the detail of o names path as what
// the kernel refused to open, by its whole name or by its last element.
func isoKernelRefused(t *testing.T, what string, o isoOutcome, path string) {
	t.Helper()
	name := filepath.Base(path)
	for _, before := range []string{" ", "/"} {
		// A directory is opened by its name and a trailing ".".
		for _, after := range []string{"", "/."} {
			if strings.Contains(o.Detail, before+name+after+": "+fs.ErrPermission.Error()) {
				return
			}
		}
	}
	t.Errorf("%s: %s, %q; want it to name %s as what it may not open", what, o.State, o.Detail, path)
}

// isoNobody is a third account beside the job's two: the system's nobody,
// which has no file of its own and no grant.
func isoNobody(t *testing.T, groups ...uint32) account {
	t.Helper()
	u, err := user.Lookup("nobody")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	other, third := accountOf(t, otherUIDVar), accountOf(t, thirdUIDVar)
	a := account{uid: uint32(uid), gid: uint32(gid), groups: groups}
	if a.uid == 0 || a.uid == other.uid || a.uid == third.uid || a.gid == other.gid || a.gid == third.gid {
		t.Fatalf("nobody is uid %d, gid %d, which is root's or another account's of this test", a.uid, a.gid)
	}
	return a
}

// isoRoster signs a roster of roster-a in which dave is admin and alice
// operates acme/orders, and bob operates acme/billing alone.
func isoRoster(t *testing.T, path string) {
	t.Helper()
	var keys []any
	for _, op := range []struct{ name, project, level string }{
		{"dave", "orders", "admin"}, {"alice", "orders", "operate"}, {"bob", "billing", "operate"},
	} {
		k := signedTestPublic(op.name)
		keys = append(keys, map[string]any{
			"keyId": policykey.KeyID(k), "alg": "ed25519", "role": "operator", "subject": op.name, "publicKey": policykey.FormatPublic(k),
			"grants": []any{map[string]any{"tenant": "acme", "project": op.project, "level": op.level}},
		})
	}
	now := time.Now().UTC().Truncate(time.Second)
	body, err := canon.Canonicalize(map[string]any{
		"kind": trust.DocumentKind, "rosterId": "roster-a", "serial": 1,
		"issuedAt": now.Add(-time.Hour).Format(time.RFC3339), "expiresAt": now.Add(time.Hour).Format(time.RFC3339), "keys": keys,
	})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := bundle.SignBytesAs(trust.PayloadType, body, signedTestKey("root"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := trust.MarshalFile(trust.Envelope{PayloadType: trust.PayloadType, Payload: body,
		Signatures: []trust.Signature{{KeyID: policykey.KeyID(signedTestPublic("root")), Signature: sig}}})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, raw)
}

// isoTree is a signed plane of acme/orders that holds every transfer for an
// answer, reads a pause file, runs and a stop list, and whose roster names
// bob an operator of another project.
func isoTree(t *testing.T) tree {
	t.Helper()
	tr := signedStopsTree(t)
	isoRoster(t, filepath.Join(tr.dir, "trust", "roster.json"))
	if err := os.Mkdir(filepath.Join(tr.dir, "pause"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := policystate.InitPause(t.Context(), filepath.Join(tr.dir, "pausefloor"), "acme", "orders"); err != nil {
		t.Fatal(err)
	}
	s := aliceSigner()
	if err := pause.InitSigned(t.Context(), filepath.Join(tr.dir, "pause", "pause.json"),
		pause.Header{KeyID: s.KeyID, PlaneID: "plane-a", Tenant: "acme", Project: "orders", Serial: 1}, s); err != nil {
		t.Fatal(err)
	}
	writeBundle(t, filepath.Join(tr.dir, "holding.bundle"), holdingDocument)
	writeStatement(t, filepath.Join(tr.dir, "policy.statement"), filepath.Join(tr.dir, "holding.bundle"), time.Now().Truncate(time.Second))
	raw, err := os.ReadFile(tr.config)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, c := range [][2]string{
		{"mode: OBSERVE", "mode: ENFORCE"},
		{"bundle_file: policy.bundle", "bundle_file: holding.bundle"},
		// A snapshot goes stale after a few intervals, and a loaded machine
		// may take longer than the fixture's between a poll and a call.
		{"  poll_interval: 100ms\n", "  poll_interval: 10s\npause:\n  file: pause/pause.json\n  floor_dir: pausefloor\n  poll_interval: 10s\n"},
	} {
		if strings.Count(doc, c[0]) != 1 {
			t.Fatalf("the fixture configuration holds %q %d times, want once", c[0], strings.Count(doc, c[0]))
		}
		doc = strings.Replace(doc, c[0], c[1], 1)
	}
	writeTestFile(t, tr.config, []byte(doc))
	return tr
}

// isoFloors are the floor directories of isoTree's plane.
var isoFloors = []string{"floors", "trust/floors", "pausefloor", "routefloor", "stopsfloor"}

// isoSigned is isoTree laid out as the operators' guide does: root owns the
// configuration and the trust files, the plane's account its own state, and
// alice's account the pause file, the runs and the stop list in the plane's
// group, with the approvals directory and the inbox in alice's group. Bob's
// account is in both groups, so what stops it is never a missing group.
type isoSigned struct {
	tr                tree
	plane, alice, bob account
	// token is of a run alice opened from her own account, which every call
	// of a test is made under.
	token string
}

func isoLaidOut(t *testing.T) isoSigned {
	t.Helper()
	plane, alice := twoAccounts(t)
	alice.groups = []uint32{plane.gid}
	r := isoSigned{tr: isoTree(t), plane: plane, alice: alice, bob: isoNobody(t, plane.gid, alice.gid)}
	openToEveryAccount(t, r.tr.dir)
	giveTree(t, r.tr.dir, account{})
	for _, own := range append(slices.Clone(isoFloors), "spool", holdsDir) {
		giveFloor(t, r.path(own), plane)
	}
	shared := account{uid: plane.uid, gid: alice.gid}
	chownTo(t, r.path(recordsDir), shared)
	setMode(t, r.path(recordsDir), 0o750|os.ModeSetgid)
	chownTo(t, r.path("inbox"), shared)
	setMode(t, r.path("inbox"), 0o770|os.ModeSticky)
	r.handOver(t, "pause", alice)
	r.handOver(t, "stops", alice)
	r.handOver(t, "runs", alice)
	opened := r.writes(t, alice, isoWrite{What: "run", Key: "alice"})
	if opened.State != isoAccepted {
		t.Fatalf("alice opening the run: %q, %s", opened.State, opened.Detail)
	}
	r.token = opened.Token
	return r
}

func (r isoSigned) path(name string) string { return filepath.Join(r.tr.dir, name) }

// handOver makes a the owner of everything under the operators' directory
// name, which stays in the plane's group; the runs directory's state/ is the
// plane's own.
func (r isoSigned) handOver(t *testing.T, name string, a account) {
	t.Helper()
	owner := account{uid: a.uid, gid: r.plane.gid}
	err := filepath.WalkDir(r.path(name), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		chownTo(t, path, owner)
		if d.IsDir() {
			setMode(t, path, 0o750|os.ModeSetgid)
			return nil
		}
		setMode(t, path, 0o640)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if name == "runs" {
		giveFloor(t, r.path(filepath.Join("runs", runs.StateDir)), r.plane)
	}
}

// admit asks for one transfer on resource within the run.
func (r isoSigned) admit(resource string) isoAsk {
	return isoAsk{Op: "admit", Resource: resource, Token: r.token}
}

// writes runs one operator act as a, signed with key.
func (r isoSigned) writes(t *testing.T, a account, w isoWrite) isoOutcome {
	t.Helper()
	w.Dir = r.tr.dir
	return isoAs(t, a, "iso-write", isoJSON(t, w))
}

// unfile takes the answer file name out of the inbox.
func (r isoSigned) unfile(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(r.path("inbox"), name)); err != nil {
		t.Fatal(err)
	}
}

// TestIsolationAnAnswerOfAnotherProjectsOperatorLeavesTheHold: bob, an
// operator of acme/billing, files an answer to alice's hold of acme/orders
// from his own account, in the inbox's group. The answer is filed and the
// plane, as its own account, keeps the hold and counts the answer
// unauthorized; alice's, filed from her account, runs the call.
func TestIsolationAnAnswerOfAnotherProjectsOperatorLeavesTheHold(t *testing.T) {
	r := isoLaidOut(t)
	p := isoStart(t, r.plane, r.tr.config)
	held := p.ask(t, r.admit("acct-1"))
	isoWant(t, "the first call", held, isoRefused, "AWAIT_APPROVAL")

	isoWant(t, "bob's account filing his answer", r.writes(t, r.bob, isoWrite{What: "answer", Key: "bob", Hold: held.Hold}), isoAccepted)
	again := p.ask(t, r.admit("acct-1"))
	isoWant(t, "the retry after bob's answer", again, isoRefused, "AWAIT_APPROVAL")
	if again.Hold != held.Hold || again.Answers[gateway.AnswerUnauthorized] == 0 {
		t.Errorf("the retry after bob's answer waits on %q with %v; want %q and bob's answer counted unauthorized", again.Hold, again.Answers, held.Hold)
	}

	isoWant(t, "alice's account filing her answer", r.writes(t, r.alice, isoWrite{What: "answer", Key: "alice", Hold: held.Hold}), isoAccepted)
	isoWant(t, "the retry after alice's answer", p.ask(t, r.admit("acct-1")), isoAccepted)
	p.stop(t)
}

// TestIsolationAnAccountWithoutAGrantAnswersNoHold: an account in the
// inbox's group files an answer signed by a key outside the roster, one
// signed by an operator of another project, and alice's answer to one hold
// under the id of another. None runs a hold: the first and the copy leave
// theirs unanswerable for as long as the file stands, since nobody can say
// what it hides, and the second is left out. Alice's own answers run each
// hold.
func TestIsolationAnAccountWithoutAGrantAnswersNoHold(t *testing.T) {
	r := isoLaidOut(t)
	p := isoStart(t, r.plane, r.tr.config)
	first := p.ask(t, r.admit("acct-1"))
	second := p.ask(t, r.admit("acct-2"))
	isoWant(t, "the first hold", first, isoRefused, "AWAIT_APPROVAL")
	isoWant(t, "the second hold", second, isoRefused, "AWAIT_APPROVAL")
	if first.Hold == second.Hold {
		t.Fatalf("both calls wait on %q; want two holds", first.Hold)
	}

	for _, c := range []struct {
		key, counted, says string
		want               isoState
	}{
		{"mallory", gateway.AnswerUnauthenticated, "BLOCK EVIDENCE_UNAVAILABLE", isoUnavailable},
		{"bob", gateway.AnswerUnauthorized, "AWAIT_APPROVAL", isoRefused},
	} {
		filed := r.writes(t, r.bob, isoWrite{What: "answer", Key: c.key, Hold: second.Hold})
		isoWant(t, c.key+"'s answer filed", filed, isoAccepted, second.Hold)
		got := p.ask(t, r.admit("acct-2"))
		isoWant(t, "the second hold after "+c.key+"'s answer", got, c.want, c.says)
		if got.Answers[c.counted] == 0 {
			t.Errorf("after %s's answer the plane counted %v; want it %s", c.key, got.Answers, c.counted)
		}
		r.unfile(t, filed.Detail)
		again := p.ask(t, r.admit("acct-2"))
		isoWant(t, "the second hold without "+c.key+"'s answer", again, isoRefused, "AWAIT_APPROVAL")
		if again.Hold != second.Hold {
			t.Errorf("without %s's answer the call waits on %q; want %q", c.key, again.Hold, second.Hold)
		}
	}

	filed := r.writes(t, r.alice, isoWrite{What: "answer", Key: "alice", Hold: first.Hold})
	isoWant(t, "alice's answer to the first hold", filed, isoAccepted, first.Hold)
	copied := r.writes(t, r.bob, isoWrite{What: "copy-answer", From: filed.Detail, Hold: second.Hold})
	isoWant(t, "alice's answer copied under the second hold", copied, isoAccepted, second.Hold)
	under := p.ask(t, r.admit("acct-2"))
	isoWant(t, "the second hold under the copy", under, isoUnavailable, "BLOCK EVIDENCE_UNAVAILABLE")
	if under.Answers[gateway.AnswerBatchUnjudged] == 0 {
		t.Errorf("under the copy the plane counted %v; want it %s", under.Answers, gateway.AnswerBatchUnjudged)
	}
	isoWant(t, "the first hold after alice's answer", p.ask(t, r.admit("acct-1")), isoAccepted)

	r.unfile(t, copied.Detail)
	isoWant(t, "the second hold without the copy", p.ask(t, r.admit("acct-2")), isoRefused, "AWAIT_APPROVAL")
	isoWant(t, "alice's answer to the second hold", r.writes(t, r.alice, isoWrite{What: "answer", Key: "alice", Hold: second.Hold}), isoAccepted)
	isoWant(t, "the second hold after alice's answer", p.ask(t, r.admit("acct-2")), isoAccepted)
	p.stop(t)
}

// TestIsolationAPauseOfAnotherProjectsOperatorTakesNoEffect: bob's account
// may not write alice's pause file, and once it owns the file and its
// directory, alice's signed pause still holds in it and the version bob
// signs to lift it is refused, so the plane runs no call. Alice's own pause
// and her own lift take effect.
func TestIsolationAPauseOfAnotherProjectsOperatorTakesNoEffect(t *testing.T) {
	r := isoLaidOut(t)
	p := isoStart(t, r.plane, r.tr.config)
	isoWant(t, "alice's file with no pause", p.ask(t, isoAsk{Op: "pause"}), isoAccepted, "clear by alice")

	isoWant(t, "bob's account writing alice's file", r.writes(t, r.bob, isoWrite{What: "pause", Key: "bob"}), isoRefused)
	isoWant(t, "alice's file after bob's write", p.ask(t, isoAsk{Op: "pause"}), isoAccepted, "clear by alice")
	isoWant(t, "alice's pause", r.writes(t, r.alice, isoWrite{What: "pause", Key: "alice"}), isoAccepted)
	isoWant(t, "the plane after alice's pause", p.ask(t, isoAsk{Op: "pause"}), isoAccepted, "paused by alice")
	isoWant(t, "a call under alice's pause", p.ask(t, r.admit("acct-1")), isoRefused, "BLOCK", "PAUSED")

	r.handOver(t, "pause", r.bob)
	isoWant(t, "alice's pause in a file bob's account owns", p.ask(t, isoAsk{Op: "pause"}), isoAccepted, "paused by alice")
	isoWant(t, "bob's account lifting the pause in the file it owns", r.writes(t, r.bob, isoWrite{What: "unpause", Key: "bob"}), isoAccepted)
	isoWant(t, "the plane over bob's lift", p.ask(t, isoAsk{Op: "pause"}), isoRefused, string(pause.CauseUnauthorized))
	isoWant(t, "a call over bob's lift", p.ask(t, r.admit("acct-1")), isoUnavailable, "BLOCK", "PAUSE_STATE_UNAVAILABLE")

	r.handOver(t, "pause", r.alice)
	isoWant(t, "alice's next version", r.writes(t, r.alice, isoWrite{What: "pause", Key: "alice"}), isoAccepted)
	isoWant(t, "the plane over alice's next version", p.ask(t, isoAsk{Op: "pause"}), isoAccepted, "paused by alice")
	isoWant(t, "alice's lift", r.writes(t, r.alice, isoWrite{What: "unpause", Key: "alice"}), isoAccepted)
	isoWant(t, "a call after alice's lift", p.ask(t, r.admit("acct-1")), isoRefused, "AWAIT_APPROVAL")
	p.stop(t)
}

// TestIsolationARunOfAnotherProjectsOperatorResolvesNoToken: bob's account
// may not write a run record beside alice's, and a record it signs once it
// owns the directory resolves no token at the plane, while the record alice
// signed still resolves hers.
func TestIsolationARunOfAnotherProjectsOperatorResolvesNoToken(t *testing.T) {
	r := isoLaidOut(t)
	alices := r.writes(t, r.alice, isoWrite{What: "run", Key: "alice"})
	isoWant(t, "alice opening a run", alices, isoAccepted)
	isoWant(t, "bob's account opening a run beside it", r.writes(t, r.bob, isoWrite{What: "run", Key: "bob"}), isoRefused)
	p := isoStart(t, r.plane, r.tr.config)
	isoWant(t, "alice's token", p.ask(t, isoAsk{Op: "run", Token: alices.Token}), isoAccepted)
	p.stop(t)

	r.handOver(t, "runs", r.bob)
	bobs := r.writes(t, r.bob, isoWrite{What: "run", Key: "bob"})
	isoWant(t, "bob's account opening a run in the directory it owns", bobs, isoAccepted)
	p = isoStart(t, r.plane, r.tr.config)
	isoWant(t, "bob's token", p.ask(t, isoAsk{Op: "run", Token: bobs.Token}), isoRefused, runs.ErrUnauthorized.Error())
	isoWant(t, "alice's token among bob's records", p.ask(t, isoAsk{Op: "run", Token: alices.Token}), isoAccepted)
	p.stop(t)
}

// TestIsolationAStopListOfAnotherProjectsOperatorStartsNoPlane: bob's
// account may not append to alice's stop list or put another in its place,
// and the list he signs once his account owns the directory, which no floor
// has seen another before, refuses the plane's start. Alice's own list
// starts it, and a stop her account appends blocks the run's call.
func TestIsolationAStopListOfAnotherProjectsOperatorStartsNoPlane(t *testing.T) {
	r := isoLaidOut(t)
	run, _, _ := strings.Cut(r.token, ".")
	isoWant(t, "bob's account appending to alice's list", r.writes(t, r.bob, isoWrite{What: "stop", Run: run}), isoRefused)
	isoWant(t, "bob's account replacing alice's list", r.writes(t, r.bob, isoWrite{What: "list", Key: "bob"}), isoRefused)

	r.handOver(t, "stops", r.bob)
	isoWant(t, "bob's account writing a list in the directory it owns", r.writes(t, r.bob, isoWrite{What: "list", Key: "bob"}), isoAccepted)
	isoWant(t, "the plane's start over bob's list", isoStarting(t, r.plane, r.tr.config, nil), isoRefused, "reaction.stops: ", reaction.ErrHeaderUnsigned.Error())

	r.handOver(t, "stops", r.alice)
	isoWant(t, "alice's account writing her list", r.writes(t, r.alice, isoWrite{What: "list", Key: "alice"}), isoAccepted)
	p := isoStart(t, r.plane, r.tr.config)
	isoWant(t, "alice's list", p.ask(t, isoAsk{Op: "stops"}), isoAccepted, "clear")
	isoWant(t, "a call under alice's list", p.ask(t, r.admit("acct-1")), isoRefused, "AWAIT_APPROVAL")
	isoWant(t, "alice's account appending a stop", r.writes(t, r.alice, isoWrite{What: "stop", Run: run}), isoAccepted)
	isoWant(t, "alice's list with the stop", p.ask(t, isoAsk{Op: "stops"}), isoAccepted, "stopped")
	isoWant(t, "the stopped run's call", p.ask(t, r.admit("acct-1")), isoRefused, "BLOCK", "RUN_STOPPED")
	p.stop(t)
}
