//go:build unix

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/approvals/inbox"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/runs"
)

// signedClose is runs close of run id as project's, signed by name.
func (tr *twoOperatorsTree) signedClose(name, project, dir, id string) []string {
	return slices.Concat([]string{"runs", "close"}, tr.as(name), []string{"--tenant", "acme", "--project", project, dir, id})
}

// expiredSignedRun is a run of orders alice signed that expired an hour ago.
func expiredSignedRun(t *testing.T, dir string) string {
	t.Helper()
	a, err := runs.OpenAdmin(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	key := signedKey("alice")
	signer := runs.Signer{KeyID: policykey.KeyID(publicHalf(key)), Sign: func(payloadType string, body []byte) ([]byte, error) {
		return bundle.SignBytesAs(payloadType, body, key)
	}}
	rec, _, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: ordersRun, TTL: time.Hour, Now: time.Now().Add(-2 * time.Hour)}, signer, anyRecord{})
	if err != nil {
		t.Fatal(err)
	}
	return rec.ID
}

func signedRecordOf(dir, id string) string {
	return filepath.Join(dir, runs.RecordsDir, id+".run.json")
}

// TestTwoOperatorsCloseAndPruneThroughTheCommands: alice and bob share a
// signed runs directory. Bob closes no run of alice's, under his own scope
// or hers, nor does a key in no roster, dave under billing, a command with no
// key, or any command while no roster can be read; each leaves the directory
// as it was and her token taken. A prune under billing leaves her trees, and
// one under orders, which signs nothing and names no operator, removes the
// expired one alone. Alice's close ends her run, and bob's his.
func TestTwoOperatorsCloseAndPruneThroughTheCommands(t *testing.T) {
	tr := newTwoOperators(t)
	dir := runsDir(t)
	hers := parseOpened(t, done(t, "alice's runs open", openArgs(dir, ordersRun, "1h", tr.as("alice")...)...))
	his := parseOpened(t, done(t, "bob's runs open", openArgs(dir, billingRun, "1h", tr.as("bob")...)...))
	expired := expiredSignedRun(t, dir)
	p := tr.runsPlane(t, dir)

	refusesAndLeaves(t, "bob's close under billing", dir, tr.signedClose("bob", "billing", dir, hers.runID)...)
	refusesAndLeaves(t, "bob's close under orders", dir, tr.signedClose("bob", "orders", dir, hers.runID)...)
	refusesAndLeaves(t, "mallory's close under orders", dir, tr.signedClose("mallory", "orders", dir, hers.runID)...)
	refusesAndLeaves(t, "dave's close under billing", dir, tr.signedClose("dave", "billing", dir, hers.runID)...)
	refusesAndLeaves(t, "a close under orders with no key", dir, closeArgs(dir, hers.runID, ordersRun)...)
	refusesAndLeaves(t, "alice's close of bob's run", dir, tr.signedClose("alice", "orders", dir, his.runID)...)
	presents(t, p, "alice's token after the closes refused", hers.token, actTaken)

	tr.withhold(t)
	refusesAndLeaves(t, "alice's close with no roster", dir, tr.signedClose("alice", "orders", dir, hers.runID)...)
	refusesAndLeaves(t, "bob's close with no roster", dir, tr.signedClose("bob", "orders", dir, hers.runID)...)
	presents(t, p, "alice's token with no roster", hers.token, actUnavailable)
	presents(t, p, "bob's token with no roster", his.token, actRefused)
	tr.enroll(t, bothOperators())

	done(t, "a prune under billing", pruneArgs(dir, filepath.Join(t.TempDir(), "archive"), billingRun)...)
	if _, err := os.Lstat(signedRecordOf(dir, expired)); err != nil {
		t.Errorf("a prune under billing took alice's expired run: %v", err)
	}
	done(t, "a prune under orders", pruneArgs(dir, filepath.Join(t.TempDir(), "archive"), ordersRun)...)
	if _, err := os.Lstat(signedRecordOf(dir, expired)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a prune under orders left the expired run: %v", err)
	}
	presents(t, p, "alice's token after both prunes", hers.token, actTaken)

	done(t, "alice's close", tr.signedClose("alice", "orders", dir, hers.runID)...)
	if _, err := p.Resolve(t.Context(), hers.token, ordersRun, time.Now()); causeOf(err) != runs.CauseClosed {
		t.Errorf("alice's token once she closed the run = %v; want it closed", err)
	}
	done(t, "bob's close of his own run", tr.signedClose("bob", "billing", dir, his.runID)...)
}

// TestTwoOperatorsOpenThroughTheCommands: runs open signs no run of orders
// for bob, for a key in no roster or while no roster can be read, and the
// plane of orders takes no token of bob's own run. A promotion of his ends
// with the roster that made it: the run he opened under it is refused once
// he is revoked, and he opens no other.
func TestTwoOperatorsOpenThroughTheCommands(t *testing.T) {
	tr := newTwoOperators(t)
	dir := runsDir(t)
	open := func(name string, w runs.Identity) []string { return openArgs(dir, w, "1h", tr.as(name)...) }
	hers := parseOpened(t, done(t, "alice's runs open", open("alice", ordersRun)...))
	refusesAndLeaves(t, "bob's runs open for orders", dir, open("bob", ordersRun)...)
	refusesAndLeaves(t, "mallory's runs open for orders", dir, open("mallory", ordersRun)...)
	his := parseOpened(t, done(t, "bob's runs open for billing", open("bob", billingRun)...))
	p := tr.runsPlane(t, dir)
	presents(t, p, "alice's token", hers.token, actTaken)
	presents(t, p, "bob's token of his own run", his.token, actRefused)

	tr.enroll(t, promotedBob())
	under := parseOpened(t, done(t, "bob's runs open once promoted", open("bob", ordersRun)...))
	presents(t, p, "bob's run while he is promoted", under.token, actTaken)
	promotion := fileBytes(t, tr.judge[1])
	tr.enroll(t, bothOperators())
	presents(t, p, "bob's run once he is revoked", under.token, actRefused)
	refusesAndLeaves(t, "bob's runs open once revoked", dir, open("bob", ordersRun)...)
	refusesAndLeaves(t, "bob's close of alice's run once revoked", dir, tr.signedClose("bob", "orders", dir, hers.runID)...)
	writeFixture(t, tr.judge[1], promotion)
	presents(t, p, "bob's run with the roster of his promotion put back", under.token, actRefused)
	presents(t, p, "alice's token with that roster put back", hers.token, actTaken)

	tr.withhold(t)
	refusesAndLeaves(t, "alice's runs open with no roster", dir, open("alice", ordersRun)...)
	presents(t, p, "bob's run with no roster", under.token, actUnavailable)
}

// TestTwoOperatorsPresentTokensToTheHelper: runs check-token for orders
// takes alice's token and refuses bob's of billing whether or not a roster
// answers; with none it takes nobody's.
func TestTwoOperatorsPresentTokensToTheHelper(t *testing.T) {
	t.Cleanup(func() { checkTokenPlaneOwned = false })
	checkTokenPlaneOwned = true
	tr := newTwoOperators(t)
	dir := runsDir(t)
	hers := parseOpened(t, done(t, "alice's runs open", openArgs(dir, ordersRun, "1h", tr.as("alice")...)...))
	his := parseOpened(t, done(t, "bob's runs open", openArgs(dir, billingRun, "1h", tr.as("bob")...)...))
	// The helper takes only the roster the plane's floor holds.
	presents(t, tr.runsPlane(t, dir), "alice's token", hers.token, actTaken)
	a := helperArgs(dir, ordersRun)
	a.roster, a.rootKey, a.rosterID, a.floorDir = valueList{tr.judge[1]}, valueList{tr.judge[3]}, valueList{"roster-a"}, valueList{tr.floor}
	lines := helperLine(t, hers.token) + helperLine(t, his.token)
	for _, c := range []struct{ name, want string }{{"with the roster", "OK\nERR\n"}, {"with no roster", "BH\nERR\n"}} {
		if code, stdout, stderr := runHelper(t, a, lines, time.Now); code != exitOK || stdout != c.want {
			t.Errorf("%s: check-token of alice's token and bob's answered %d, %q, %q; want %q", c.name, code, stdout, stderr, c.want)
		}
		if c.want == "OK\nERR\n" {
			tr.withhold(t)
		}
	}
}

// TestTwoOperatorsPauseThroughTheCommands: alice paused orders. The pause
// commands sign with any key handed to them, so the file bob's or a
// stranger's key signs is written and the plane reads it as unknown, never
// clear: it lifts nothing. With no roster the commands write nothing and
// alice's file is unknown too. Her own lift, from her own file, is clear.
func TestTwoOperatorsPauseThroughTheCommands(t *testing.T) {
	tr := newTwoOperators(t)
	path := pauseDir(t)
	done(t, "alice's pause init", "pause", "init", "--key", tr.keys["alice"], "--plane-id", "plane-a", "--tenant", "acme", "--project", "orders", "--serial", "1", path)
	id := strings.TrimSpace(done(t, "alice's pause add", slices.Concat([]string{"pause", "add", "--global"}, tr.as("alice"), []string{path})...))
	paused := fileBytes(t, path)
	p := tr.pausePlane(t, path)
	remove := func(name string) []string {
		return slices.Concat([]string{"pause", "remove"}, tr.as(name), []string{path, id})
	}
	for _, name := range []string{"bob", "mallory"} {
		_, _, _ = invoke(t, remove(name)...)
		if fileBytes(t, path) == paused {
			t.Fatalf("%s's lift left the file as it was, so nothing here judges it", name)
		}
		reads(t, p, name+"'s lift", actRefused, pause.Unknown)
		writeFixture(t, path, paused)
		reads(t, p, "alice's pause put back", actTaken, pause.Paused)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	done(t, "bob's pause init for billing", "pause", "init", "--key", tr.keys["bob"], "--plane-id", "plane-a", "--tenant", "acme", "--project", "billing", "--serial", "9", path)
	reads(t, p, "bob's file of billing in the place of alice's", actRefused, pause.Unknown)
	writeFixture(t, path, paused)

	tr.withhold(t)
	refusesAndLeaves(t, "alice's lift with no roster", filepath.Dir(path), remove("alice")...)
	reads(t, p, "alice's pause with no roster", actUnavailable, pause.Unknown)
	tr.enroll(t, bothOperators())
	done(t, "alice's lift", remove("alice")...)
	reads(t, p, "alice's lift", actTaken, pause.Clear)
}

// TestTwoOperatorsLiftThroughTheCommands: neither bob nor a key in no roster
// starts orders' stop list or lifts the stop in it, alice does neither while
// no roster can be read, and each refusal leaves the list as it was. Alice
// starts the list and her lift ends the stop.
func TestTwoOperatorsLiftThroughTheCommands(t *testing.T) {
	tr := newTwoOperators(t)
	start := func(name, dir string) []string {
		return slices.Concat([]string{"stops", "init", "--route", tr.route}, tr.as(name), []string{dir})
	}
	lift := func(name string) []string {
		return slices.Concat([]string{"stops", "lift", "--route", tr.route}, tr.as(name), []string{"--run", "run-1", tr.stops})
	}
	for _, name := range []string{"bob", "mallory"} {
		refusesAndLeaves(t, name+"'s stops init", tr.stops, start(name, tr.stops)...)
	}
	done(t, "alice's stops init", start("alice", tr.stops)...)
	tr.appendRunStop(t)
	for _, name := range []string{"bob", "mallory"} {
		refusesAndLeaves(t, name+"'s stops lift", tr.stops, lift(name)...)
	}
	tr.withhold(t)
	refusesAndLeaves(t, "alice's stops lift with no roster", tr.stops, lift("alice")...)
	other := ownerDir(t, filepath.Join(tr.dir, "other-stops"))
	refusesAndLeaves(t, "alice's stops init with no roster", other, start("alice", other)...)
	tr.enroll(t, bothOperators())
	done(t, "alice's stops lift", lift("alice")...)
	list := done(t, "alice's stops list", slices.Concat([]string{"stops", "list", "--route", tr.route}, tr.judge, []string{tr.stops})...)
	if strings.Contains(list, "run run-1") || !strings.Contains(list, "lifts: 1") {
		t.Errorf("the list after alice's lift prints %q; want the stop of run-1 lifted", list)
	}
}

// TestTwoOperatorsAnswerThroughTheCommands: approvals approve signs with any
// key handed to it, naming the hold's own project, so bob's and a stranger's
// answers are filed like alice's; the ports the plane judges them by permit
// hers alone, and nobody's while no roster answers.
func TestTwoOperatorsAnswerThroughTheCommands(t *testing.T) {
	tr := newTwoOperators(t)
	dir, plane := signedStore(t)
	hold(t, plane, waitingID, clockNow().Add(15*time.Minute))
	answerOf := func(name string) actAnswer {
		at := ownerDir(t, filepath.Join(t.TempDir(), "inbox"))
		done(t, name+"'s approve", "approvals", "approve", "--key", tr.keys[name], "--inbox", at, dir, waitingID)
		box, err := inbox.OpenInbox(at)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = box.Close() }()
		batch, err := box.Read(t.Context(), waitingID)
		if err != nil || len(batch.Envelopes) != 1 {
			t.Fatalf("the inbox after %s's approve holds %+v, %v; want one answer", name, batch, err)
		}
		who := tr.authn.Authenticate(t.Context(), operators.ActApprove, batch.Envelopes[0])
		return portsAnswer(t.Context(), tr.authz, who, operators.Request{Act: operators.ActApprove, Tenant: "tenant-1", Project: "proj-1"})
	}
	for name, want := range map[string]actAnswer{"alice": actTaken, "bob": actRefused, "mallory": actRefused} {
		if got := answerOf(name); got != want {
			t.Errorf("%s's approve = %s; want %s", name, got, want)
		}
	}
	tr.withhold(t)
	for _, name := range []string{"alice", "bob", "mallory"} {
		if got := answerOf(name); got != actUnavailable {
			t.Errorf("%s's approve with no roster = %s; want %s", name, got, actUnavailable)
		}
	}
}

// portsAnswer is the one answer of the two ports about an act.
func portsAnswer(ctx context.Context, authz operators.Authorizer, who operators.Authentication, r operators.Request) actAnswer {
	switch who.State() {
	case operators.AuthRefused:
		return actRefused
	case operators.AuthAuthenticated:
	default:
		return actUnavailable
	}
	switch authz.Authorize(ctx, who, r).State() {
	case operators.PermPermitted:
		return actTaken
	case operators.PermDenied:
		return actRefused
	}
	return actUnavailable
}

// TestUnderDirectoryTheCommandsTakeAScopeAtItsWord: on an unsigned runs
// directory bob's close and prune under billing leave alice's runs. Under
// orders his prune still spares her live run; his close under orders ends
// it, because no key says who runs the command.
func TestUnderDirectoryTheCommandsTakeAScopeAtItsWord(t *testing.T) {
	dir := runsDir(t)
	expired := expiredRun(t, dir)
	hers := openRun(t, dir, ordersRun, "1h")
	record := func(id string) string { return filepath.Join(dir, id+".run.json") }
	refusesAndLeaves(t, "a close under billing", dir, closeArgs(dir, hers.runID, billingRun)...)
	done(t, "a prune under billing", pruneArgs(dir, filepath.Join(t.TempDir(), "archive"), billingRun)...)
	if _, err := os.Lstat(record(expired.ID)); err != nil {
		t.Errorf("a prune under billing took alice's expired run: %v", err)
	}
	done(t, "a prune under orders", pruneArgs(dir, filepath.Join(t.TempDir(), "archive"), ordersRun)...)
	if _, err := os.Lstat(record(expired.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a prune under orders left the expired run: %v", err)
	}
	if _, err := resolve(t, dir, hers.token, ordersRun); err != nil {
		t.Errorf("alice's token after both prunes = %v; want it taken", err)
	}
	if _, err := resolve(t, dir, hers.token, billingRun); causeOf(err) != runs.CauseIdentity {
		t.Errorf("alice's token on the plane of billing = %v; want another identity's", err)
	}
	done(t, "a close under orders", closeArgs(dir, hers.runID, ordersRun)...)
	if _, err := resolve(t, dir, hers.token, ordersRun); causeOf(err) != runs.CauseClosed {
		t.Errorf("alice's token after a close under orders = %v; want it closed", err)
	}
}

// TestUnderDirectoryBobsLiftKeyEndsNoStop: under a route key the one key
// that lifts is the one the route names, so another operator's key is
// refused with the list as it was, and the route's own lifts.
func TestUnderDirectoryBobsLiftKeyEndsNoStop(t *testing.T) {
	tr := newStopTree(t)
	tr.appendRouteStop(t)
	bob := filepath.Join(t.TempDir(), "bob")
	if err := policykey.WriteKeyPair(bob, signedKey("bob")); err != nil {
		t.Fatal(err)
	}
	lift := func(key string) []string {
		return slices.Concat([]string{"stops", "lift"}, tr.routeArgs(), []string{"--key", key, "--run", tr.open, tr.stops})
	}
	refusesAndLeaves(t, "bob's lift", tr.stops, lift(filepath.Join(bob, policykey.PrivateFile))...)
	done(t, "the route's own lift", lift(tr.liftKey)...)
}
