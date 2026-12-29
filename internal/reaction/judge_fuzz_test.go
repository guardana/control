package reaction_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/reaction"
)

// judgedUnder is a route FuzzJudge judges lists under, the plane's clock, and
// the version of the route's lists.
type judgedUnder struct {
	route   reaction.Route
	now     time.Time
	version string
}

// The routes of FuzzJudge, as a seed names the one it is judged under.
const (
	underBuilt byte = iota
	underV1Alpha4
	underV1Alpha3
)

// FuzzJudge: for any bytes, under a route of each format a plane serves,
// Judge returns a list or a refusal that matches exactly one of its
// sentinels, and never panics. A list it accepts ends its prefix at a newline
// within the bytes, is accepted again from its own prefix with nothing
// changed, and is the list its prefix alone gives; and JudgeFrom over the
// bytes in two reads answers as Judge over them at once.
func FuzzJudge(f *testing.F) {
	r := route4(f)
	routes := []judgedUnder{
		underBuilt:    {r, clock0, "4.0"},
		underV1Alpha4: {fixtureRoute4(f), fixtureNow, "4.0"},
		underV1Alpha3: {fixtureRoute3(f), fixtureNow, "3.0"},
	}
	b := newList(f, r)
	b.stop("fnd-a1", "run-a", clock0, time.Hour)
	b.covered("fnd-a2", "run-a", clock0)
	b.lift("run-a", 2)
	b.stop("fnd-a3", "run-a", clock0, time.Hour)
	f.Add(b.bytes(), underBuilt)
	f.Add(append(b.bytes(), `{"kind":"stop"`...), underBuilt)
	f.Add(newList(f, r).bytes(), underBuilt)
	f.Add([]byte(headerGolden+"\n"+stopGolden+"\n"+coveredGolden+"\n"), underBuilt)
	f.Add([]byte{}, underBuilt)
	f.Add(list4(header4(f, r), agentStop4(f, r4Project),
		liftLine4(f, liftKey(), lift4Body(f, r4List, r.Digest(), "agent", r4Agent, 2), "agent", r4Agent, 2)), underBuilt)
	f.Add(list4(header4(f, r), agentStop4(f, "billing")), underBuilt)
	f.Add(list4(header4(f, r), stop4(f, r4Tenant, r4Project, "refund-b", "principal", r4Principal, "fnd-p", 0)), underBuilt)
	f.Add(joinLines(signedStop(f, sProject)), underBuilt)
	f.Add(joinLines([]byte(strings.Replace(string(signedStop(f, sProject)), `"scope":"run"`, `"scope":"agent"`, 1))), underBuilt)
	for _, b := range formatseeds.Files(f, "stop-list", "read-4.0.jsonl") {
		f.Add(stopping(f, b, routes[underV1Alpha4].judge), underV1Alpha4)
	}
	for _, b := range formatseeds.Files(f, "stop-list", "read-3.0.jsonl") {
		f.Add(stopping(f, b, routes[underV1Alpha3].judge), underV1Alpha3)
	}
	for _, b := range formatseeds.Files(f, "stop-list", "read-2.0.jsonl") {
		f.Add(b, underV1Alpha3)
	}
	for _, b := range formatseeds.Files(f, "stop-list", "refuse-*") {
		f.Add(b, underV1Alpha4)
	}
	f.Fuzz(func(t *testing.T, content []byte, under byte) {
		u := routes[int(under)%len(routes)]
		held := bytes.Clone(content)
		l, err := u.judge(content)
		if !bytes.Equal(content, held) {
			t.Fatal("Judge changed its input")
		}
		checkInTwoReads(t, u, content, l, err)
		if err != nil {
			if matched := matching(err); matched != 1 {
				t.Fatalf("refusal %v matches %d sentinels", err, matched)
			}
			if errors.Is(err, reaction.ErrListVersion) && !namesOtherVersion(content, err, u.version) {
				t.Fatalf("refused for its version, and the line it names is not one of another version in its place: %v", err)
			}
			return
		}
		checkJudged(t, u, content, l)
	})
}

// FuzzJudgeCarrySource: for any bytes, JudgeCarrySource under a v1alpha2
// route returns a list or a refusal that matches exactly one of the judge's
// sentinels, and never panics. A list it accepts ends its prefix at a newline
// within the bytes and is the list its prefix alone gives.
func FuzzJudgeCarrySource(f *testing.F) {
	r := fixtureRoute2(f)
	judge := func(content []byte) (reaction.List, error) {
		return reaction.JudgeCarrySource(r, content, fixtureNow)
	}
	for _, b := range formatseeds.Files(f, "stop-list", "read-2.0.jsonl") {
		f.Add(stopping(f, b, judge))
	}
	for _, b := range formatseeds.Files(f, "stop-list", "read-3.0.jsonl") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, content []byte) {
		held := bytes.Clone(content)
		l, err := judge(content)
		if !bytes.Equal(content, held) {
			t.Fatal("JudgeCarrySource changed its input")
		}
		if err != nil {
			if matched := matching(err); matched != 1 {
				t.Fatalf("refusal %v matches %d sentinels", err, matched)
			}
			return
		}
		checkPrefixAlone(t, content, l, judge)
	})
}

// fixtureNow is a clock after every line of the stop list fixtures was
// written.
var fixtureNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func (u judgedUnder) judge(content []byte) (reaction.List, error) {
	return reaction.Judge(u.route, reaction.Prefix{}, content, u.now, poll)
}

// stopping is content, a list fixture, once judge has read it to its end:
// each holds one stop no lift of it ends, of run-1 on its second line.
func stopping(f *testing.F, content []byte, judge func([]byte) (reaction.List, error)) []byte {
	f.Helper()
	l, err := judge(content)
	if err != nil {
		f.Fatalf("a list fixture does not get past its header, or its lines: %v", err)
	}
	if got := entryRuns(l.Entries()); got != "run-1@2" {
		f.Fatalf("a list fixture stops %q, want run-1@2", got)
	}
	return content
}

// fixturePlane takes the signatures of keys, as the operators of plane.
type fixturePlane struct {
	*rosterVoucher
	plane reaction.Plane
}

func (p fixturePlane) Plane() reaction.Plane { return p.plane }

func newFixturePlane(dir string, keys ...ed25519.PrivateKey) fixturePlane {
	v := newRosterVoucher()
	for _, k := range keys {
		v.keys[keyIDOf(k)] = operator{keyIDOf(k), pubOf(k)}
	}
	return fixturePlane{v, reaction.Plane{ID: "plane-a", Tenant: "acme", Project: "orders",
		RouteFile: dir + "/route.json", ListFile: dir + "/stops/stops.jsonl"}}
}

func fixtureRouteFile(f *testing.F, name string) reaction.Envelope {
	f.Helper()
	env, err := reaction.ParseRouteFile(formatseeds.Files(f, "reaction-route", name)[0])
	if err != nil {
		f.Fatalf("%s: %v", name, err)
	}
	return env
}

// fixtureRoute4 is the route the 4.0 list fixture was written under.
func fixtureRoute4(f *testing.F) reaction.Route {
	f.Helper()
	r, err := reaction.ParseRoute(fixtureRouteFile(f, "read-v1alpha4.json").Payload)
	if err != nil {
		f.Fatal(err)
	}
	return r
}

// fixtureRoute3 is the route the 3.0 list fixture was written under, as its
// plane takes it.
func fixtureRoute3(f *testing.F) reaction.Route {
	f.Helper()
	r, err := reaction.VerifySignedRoute(fixtureRouteFile(f, "read-v1alpha3.json"), newFixturePlane("/plane", seededKey(0x61)))
	if err != nil {
		f.Fatal(err)
	}
	return r
}

// fixtureRoute2 is the route the 2.0 list fixture was written under, as a
// carry takes it.
func fixtureRoute2(f *testing.F) reaction.Route {
	f.Helper()
	r, err := reaction.VerifySignedCarrySource(fixtureRouteFile(f, "read-v1alpha2.json"),
		newFixturePlane("/srv/plane", seededKey(0x41), seededKey(0x44)))
	if err != nil {
		f.Fatal(err)
	}
	return r
}

// namesOtherVersion says whether the line err names is one a list refuses for
// its version alone: a header if and only if it is line 1, after a header
// line, and of another version than want, the one of the route's lists.
func namesOtherVersion(content []byte, err error, want string) bool {
	var at *reaction.LineError
	lines := bytes.Split(content, []byte("\n"))
	if !errors.As(err, &at) || at.Line < 1 || at.Line > int64(len(lines)) {
		return false
	}
	type head struct{ Kind, Version string }
	var first, named head
	if json.Unmarshal(lines[0], &first) != nil || json.Unmarshal(lines[at.Line-1], &named) != nil {
		return false
	}
	return first.Kind == "header" && (named.Kind == "header") == (at.Line == 1) && named.Version != want
}

// signedJudgeRefusals is every sentinel a refusal of a signed list can match
// of its own besides judgeRefusals.
func signedJudgeRefusals() []error {
	return []error{
		reaction.ErrListUpgrade, reaction.ErrLiftUpgrade, reaction.ErrHeaderOther, reaction.ErrHeaderUnsigned,
		reaction.ErrSignedLiftMismatch, reaction.ErrSignedLiftUnvouched,
	}
}

func matching(err error) int {
	matched := 0
	for _, s := range append(judgeRefusals(), signedJudgeRefusals()...) {
		if errors.Is(err, s) {
			matched++
		}
	}
	return matched
}

// checkJudged holds an accepted list to its prefix: a newline within the
// bytes ends it, it is accepted again from itself, and alone.
func checkJudged(t *testing.T, u judgedUnder, content []byte, l reaction.List) {
	t.Helper()
	checkPrefixAlone(t, content, l, u.judge)
	again, err := reaction.Judge(u.route, l.Prefix(), content, u.now, poll)
	if err != nil || again.Prefix() != l.Prefix() || entryRuns(again.Entries()) != entryRuns(l.Entries()) {
		t.Fatalf("judged again from its own prefix: %v", err)
	}
}

// checkPrefixAlone holds an accepted list's prefix to end at the last
// newline of content, and to be judged alone as the same list.
func checkPrefixAlone(t *testing.T, content []byte, l reaction.List, judge func([]byte) (reaction.List, error)) {
	t.Helper()
	n := l.Prefix().Length()
	if n <= 0 || n > int64(len(content)) || content[n-1] != '\n' || bytes.IndexByte(content[n:], '\n') >= 0 {
		t.Fatalf("prefix of %d bytes in %d", n, len(content))
	}
	alone, err := judge(content[:n])
	if err != nil || alone.Prefix() != l.Prefix() || alone.Usage() != l.Usage() {
		t.Fatalf("its prefix alone: %v", err)
	}
}

// checkInTwoReads judges content's first half of lines, then all of it from
// there, and holds the answer to whole's, the answer of Judge at once.
func checkInTwoReads(t *testing.T, u judgedUnder, content []byte, whole reaction.List, wholeErr error) {
	t.Helper()
	cut := 0
	for i := (bytes.Count(content, []byte{'\n'}) + 1) / 2; i > 0; i-- {
		cut += bytes.IndexByte(content[cut:], '\n') + 1
	}
	first, err := reaction.JudgeFrom(u.route, reaction.List{}, content[:cut], u.now, poll)
	if err != nil {
		if wholeErr == nil || wholeErr.Error() != err.Error() {
			t.Fatalf("the first %d bytes: %v; at once: %v", cut, err, wholeErr)
		}
		return
	}
	both, err := reaction.JudgeFrom(u.route, first, content, u.now, poll)
	if (err == nil) != (wholeErr == nil) || err != nil && err.Error() != wholeErr.Error() {
		t.Fatalf("in two reads: %v; at once: %v", err, wholeErr)
	}
	if err == nil && (both.Prefix() != whole.Prefix() || both.Usage() != whole.Usage() || entryRuns(both.Entries()) != entryRuns(whole.Entries())) {
		t.Fatalf("in two reads %s, at once %s", entryRuns(both.Entries()), entryRuns(whole.Entries()))
	}
}
