package recovery_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/holdjournal"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/pause/signedpause"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/signedstops"
	"github.com/guardana/control/internal/recovery"
	"github.com/guardana/control/internal/trust"
)

// The names 0.24.0 gives a floor file, after its bundle, route or roster id;
// the first two are of the bundles gateway-fixture and fixture.
const (
	gatewayFloor024 = "b4bf6e32f0439d2ae25145aa0216c6a26e7d29692dd1714abf93dfcb199ca334.floor.json"
	fixtureFloor024 = "f16d05ec6b29248d2c61adb1e9263f78e4f7bace1b955014a2d17872cfe4064d.floor.json"
	refundsFloor024 = "00753aaac662c25f055e2d12c5fc8bb641f2f5742e3993a10d15e9dcc79d95bd.route.json"
	rosterFloor024  = "aa9cf7aaa04327b2aa05802ffb6b7c66b3c037b162ff5640229b8cf7cec71d5b.authority.json"
)

// class024 is one class a backup of 0.24.0 holds: its key, where the plane
// kept it, and the files of it, by their names there.
type class024 struct {
	name, key, dir string
	files          []string
}

// backup024 is a backup 0.24.0's command wrote and what the plane it was of
// held.
type backup024 struct {
	authority, plane, taken string
	classes                 []class024
}

var backups024 = []backup024{
	{"directory", "", "2026-12-28T19:51:52Z", []class024{
		{"floor/plane", "policy.state_dir", "floors", []string{fixtureFloor024, "floors.meta"}},
		{"floor/route", "reaction.floor_dir", "routefloor", []string{refundsFloor024, "routes.meta"}},
		{"floor/checkpoint", "evidence.checkpoint_floor_dir", "checkpointfloor", []string{"checkpoint.floor.json", "checkpoint.meta"}},
		{"pause", "pause.file", "pause", []string{"pause.json"}},
		{"stops", "reaction.stops", "stops", []string{"stops.jsonl"}},
	}},
	{"signed", "plane-a", "2026-12-28T19:51:55Z", []class024{
		{"floor/plane", "policy.state_dir", "floors", []string{gatewayFloor024, "floors.meta"}},
		{"floor/route", "reaction.floor_dir", "routefloor", []string{refundsFloor024, "routes.meta"}},
		{"floor/authority", "trust.floor_dir", "trust/floors", []string{rosterFloor024, "authority.meta"}},
		{"floor/pause", "pause.floor_dir", "pausefloor", []string{"pause.floor.json", "pause.meta"}},
		{"floor/stops", "reaction.stops_floor_dir", "stopsfloor", []string{"stops.floor.json", "stops.meta"}},
		{"floor/checkpoint", "evidence.checkpoint_floor_dir", "cpfloor", []string{"checkpoint.floor.json", "checkpoint.meta"}},
		{"pause", "pause.file", "pause", []string{"pause.json"}},
		{"stops", "reaction.stops", "stops", []string{"stops.jsonl"}},
	}},
}

func (b backup024) dir() string { return filepath.Join("testdata", "upgrade-0.24", b.authority) }

func (b backup024) manifest(t *testing.T) (string, recovery.Manifest) {
	t.Helper()
	raw := readOrFail(t, filepath.Join(b.dir(), "backup", recovery.ManifestName))
	m, err := recovery.ParseManifest(raw)
	if err != nil {
		t.Fatalf("%s: ParseManifest: %v", b.authority, err)
	}
	return string(raw), m
}

// root is the directory of the plane b was taken of, as m names it.
func (b backup024) root(t *testing.T, m recovery.Manifest) string {
	t.Helper()
	for _, e := range m.Entries {
		if root, ok := strings.CutSuffix(e.Source, "/pause/pause.json"); ok && root != "" {
			return root
		}
	}
	t.Fatalf("%s: no entry names the plane's pause file", b.authority)
	return ""
}

// TestAManifest024WroteIsRead: a backup's manifest of 0.24.0, which is of
// version 0.2 under either authority and names a plane under signed alone,
// gives back whose state the backup holds and each file of it, with the
// digest and the size of the file that stands beside it.
func TestAManifest024WroteIsRead(t *testing.T) {
	for _, b := range backups024 {
		t.Run(b.authority, func(t *testing.T) {
			raw, m := b.manifest(t)
			if !strings.Contains(raw, `"schema_version": "0.2"`) {
				t.Error("the fixture is not of version 0.2, which 0.24.0 writes")
			}
			if m.Authority != b.authority || m.PlaneID != b.plane || m.Tenant != "acme" || m.Project != "orders" {
				t.Errorf("read authority %q, plane %q, tenant %q, project %q", m.Authority, m.PlaneID, m.Tenant, m.Project)
			}
			if got := m.TakenAt.Format(time.RFC3339); got != b.taken {
				t.Errorf("read taken at %s, want %s", got, b.taken)
			}
			root := b.root(t, m)
			var want []recovery.Entry
			for _, c := range b.classes {
				for _, f := range c.files {
					body := readOrFail(t, filepath.Join(b.dir(), "backup", filepath.FromSlash(c.name), filepath.FromSlash(f)))
					sum := sha256.Sum256(body)
					want = append(want, recovery.Entry{Class: c.name, Key: c.key, Source: path.Join(root, c.dir, f), Path: path.Join(c.name, f),
						SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(body))})
				}
			}
			if !slices.Equal(m.Entries, want) {
				t.Errorf("read the entries\n%+v\nwant\n%+v", m.Entries, want)
			}
		})
	}
}

// restored restores b, whose plane stood in another directory, into an
// empty plane of its configuration: the sources of the manifest are moved to
// it, since a restore takes a file only from where the configuration puts it,
// and nothing else of the backup is changed.
func (b backup024) restored(t *testing.T, stands ...string) (*plane, recovery.Report, time.Time) {
	t.Helper()
	p := &plane{root: filepath.Join(t.TempDir(), "plane")}
	dir := filepath.Join(t.TempDir(), "backup")
	copyTree024(t, b.dir(), p.root, "backup")
	copyTree024(t, filepath.Join(b.dir(), "backup"), dir)
	raw, m := b.manifest(t)
	writeFile(t, filepath.Join(dir, recovery.ManifestName),
		[]byte(strings.ReplaceAll(raw, `"source": "`+b.root(t, m)+`/`, `"source": "`+filepath.ToSlash(p.root)+`/`)))
	for _, d := range append([]string{"spool", "holds", "pause"}, stands...) {
		if err := os.MkdirAll(p.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	j, err := holdjournal.Open(p.path("holds"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	p.load(t)
	at := m.TakenAt.Add(time.Hour)
	report, err := recovery.Restore(t.Context(), p.cfg, dir, at)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	return p, report, at
}

// copyTree024 copies the files under from to to, but those under skip, with
// the modes a plane's own files have.
func copyTree024(t *testing.T, from, to string, skip ...string) {
	t.Helper()
	for name, body := range tree(t, from, skip...) {
		at := filepath.Join(to, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, at, []byte(body))
	}
}

// TestADirectoryBackup024WroteIsRestored: into an empty layout, every floor
// is the backup's, the plane's stamped at the restore, its pause is in force
// and its two stops are carried.
func TestADirectoryBackup024WroteIsRestored(t *testing.T) {
	p, _, at := backups024[0].restored(t)
	p.requireFloors024(t, at)
	l, err := pause.List(p.path("pause/pause.json"))
	if err != nil || len(l.Entries) != 1 {
		t.Fatalf("the pause file = %+v, %v; want one entry", l, err)
	}
	if e := l.Entries[0]; e.ID != "p1" || e.Scope.Kind != pause.ScopeProvider || e.Scope.Provider != "orders" || e.Reason != "test" || !e.CreatedAt.Equal(t0) {
		t.Errorf("the pause is %+v", e)
	}
	p.requireStops024(t)
}

// requireFloors024 holds the floors of the directory plane to those its
// backup was made with.
func (p *plane) requireFloors024(t *testing.T, at time.Time) {
	t.Helper()
	if f := p.floor(t); f.BundleID() != "fixture" || f.Serial() != 1 || f.Digest() != d1 || !f.IssuedAt().Equal(at) {
		t.Errorf("plane floor = %s", describe(f))
	}
	if f, err := policystate.ReadRoute(p.path("routefloor"), "refunds"); err != nil || f.Serial != 4 || f.Digest != d1 {
		t.Errorf("route floor = %+v, %v; want serial 4", f, err)
	}
	if f, err := policystate.ReadCheckpoint(p.path("checkpointfloor"), checkpointScope); err != nil || f.Serial != 5 || f.Digest != digestOf(5) {
		t.Errorf("checkpoint floor = %+v, %v; want serial 5", f, err)
	}
}

// requireStops024 holds the carried stop list to the two stops the backup's
// list held.
func (p *plane) requireStops024(t *testing.T) {
	t.Helper()
	list, err := reaction.Judge(p.route024(t), reaction.Prefix{}, p.stopList(t), t0, 0)
	if err != nil {
		t.Fatalf("the carried stop list: %v", err)
	}
	var stopped []string
	for _, e := range list.Entries() {
		stopped = append(stopped, e.RunID+" for "+e.FindingID)
	}
	if want := []string{"run-a for f-a", "run-b for f-b"}; !slices.Equal(stopped, want) {
		t.Errorf("the carried list stops %q, want %q", stopped, want)
	}
}

// route024 is the route the plane's stop list is judged against.
func (p *plane) route024(t *testing.T) reaction.Route {
	t.Helper()
	env, err := reaction.ParseRouteFile(readOrFail(t, p.path("route/route.json")))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := policykey.ParsePublic(string(readOrFail(t, p.path("route/route.pub"))))
	if err != nil {
		t.Fatal(err)
	}
	r, err := reaction.VerifyRoute(env, pub)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestASignedBackup024WroteIsRestored: into an empty layout, the plane named
// by the manifest is checked, every floor is the backup's, and neither file an
// operator signed is put back. The operator's own copies of them are then
// judged by this build, under the roster and the paths they were signed for,
// and each stands at the floor restored.
func TestASignedBackup024WroteIsRestored(t *testing.T) {
	b := backups024[1]
	p, report, at := b.restored(t, "trust", "runs/records", "runs/state")
	if want := []string{"pause.file", "reaction.stops"}; !slices.Equal(report.PutBack, want) || report.PlaneNotChecked {
		t.Errorf("left to the operator %q, plane not checked %v; want %q and a plane checked", report.PutBack, report.PlaneNotChecked, want)
	}
	for _, signed := range []string{"pause/pause.json", "stops/stops.jsonl"} {
		if _, err := os.Lstat(p.path(signed)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stands in the restored plane: %v", signed, err)
		}
	}
	p.requireRaised024(t, b, at)

	_, m := b.manifest(t)
	doc := p.roster024(t)
	p.requirePause024(t, b, doc, b.root(t, m))
	p.requireSignedStops024(t, b, doc, b.root(t, m), m.TakenAt)
}

// raised024 is what a floor file of the backup states, read as plain JSON.
type raised024 struct {
	Serial int64  `json:"serial"`
	Digest string `json:"digest"`
}

func (b backup024) raised(t *testing.T, name string) raised024 {
	t.Helper()
	var f raised024
	if err := json.Unmarshal(readOrFail(t, filepath.Join(b.dir(), "backup", "floor", filepath.FromSlash(name))), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// requireRaised024 holds each floor of the signed plane to the serial its
// document had and to the digest the backup's file states, and the plane's
// stamped at the restore.
func (p *plane) requireRaised024(t *testing.T, b backup024, at time.Time) {
	t.Helper()
	s, err := policystate.Open(p.path("floors"), policystate.KindPlane)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	served, err := s.Floor(t.Context(), "gateway-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !served.IssuedAt().Equal(at) {
		t.Errorf("the plane floor is stamped %s, want %s", served.IssuedAt(), at)
	}
	route, err := policystate.ReadRoute(p.path("routefloor"), "refunds")
	if err != nil {
		t.Fatal(err)
	}
	roster, err := policystate.ReadAuthority(p.path("trust/floors"), "roster-a")
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := policystate.ReadCheckpoint(p.path("cpfloor"), checkpointScope)
	if err != nil {
		t.Fatal(err)
	}
	paused, err := policystate.ReadPause(p.path("pausefloor"), "acme", "orders")
	if err != nil {
		t.Fatal(err)
	}
	stops := p.stopsFloor(t)
	for _, c := range []struct {
		file   string
		got    raised024
		serial int64
	}{
		{"plane/" + gatewayFloor024, raised024{served.Serial(), served.Digest()}, 1},
		{"route/" + refundsFloor024, raised024{route.Serial, route.Digest}, 1},
		{"authority/" + rosterFloor024, raised024{roster.Serial, roster.Digest}, 1},
		{"checkpoint/checkpoint.floor.json", raised024{checkpoint.Serial, checkpoint.Digest}, 1},
		{"pause/pause.floor.json", raised024{paused.Serial, paused.Digest}, 2},
		{"stops/stops.floor.json", raised024{stops.Serial, stops.Digest}, 1},
	} {
		if want := b.raised(t, c.file); c.got != want || c.got.Serial != c.serial || want.Digest == "" {
			t.Errorf("%s is restored as %+v, want %+v at serial %d", c.file, c.got, want, c.serial)
		}
	}
}

// roster024 is the trust roster the plane's operators signed under.
func (p *plane) roster024(t *testing.T) trust.Document {
	t.Helper()
	root, err := policykey.ParsePublic(string(readOrFail(t, p.path("trust/root.pub"))))
	if err != nil {
		t.Fatal(err)
	}
	env, err := trust.ParseFile(readOrFail(t, p.path("trust/roster.json")))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := trust.VerifyDocument(env, root)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// putBack copies the backup's file name into the plane as an operator does,
// and returns its bytes.
func (p *plane) putBack(t *testing.T, b backup024, name string) []byte {
	t.Helper()
	raw := readOrFail(t, filepath.Join(b.dir(), "backup", filepath.FromSlash(name)))
	if err := os.MkdirAll(filepath.Dir(p.path(name)), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p.path(name), raw)
	return raw
}

// envelope024 is the one signature and the body a signed pause file holds,
// read as plain JSON.
func envelope024(t *testing.T, raw []byte) trust.Envelope {
	t.Helper()
	var env struct {
		PayloadType string `json:"payloadType"`
		Payload     []byte `json:"payload"`
		Signatures  []struct {
			KeyID string `json:"keyid"`
			Sig   []byte `json:"sig"`
		} `json:"signatures"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Signatures) != 1 {
		t.Fatalf("the file holds %d signatures, %v; want one", len(env.Signatures), err)
	}
	return trust.Envelope{PayloadType: env.PayloadType, Payload: env.Payload,
		Signatures: []policy.StatementSignature{{KeyID: env.Signatures[0].KeyID, Signature: env.Signatures[0].Sig}}}
}

// requirePause024 holds the pause file put back to the one entry alice signed
// at the restored floor, for the plane that stood in root.
func (p *plane) requirePause024(t *testing.T, b backup024, doc trust.Document, root string) {
	t.Helper()
	env := envelope024(t, p.putBack(t, b, "pause/pause.json"))
	l, err := pause.List(p.path("pause/pause.json"))
	if err != nil || l.Signed == nil || len(l.Entries) != 1 {
		t.Fatalf("the pause file = %+v, %v; want one entry, signed", l, err)
	}
	if e := l.Entries[0]; e.Scope.Kind != pause.ScopeProvider || e.Scope.Provider != "orders" || e.Reason != "test" {
		t.Errorf("the pause is %+v", e)
	}
	who, err := signedpause.Vouched(doc, pause.Signed{Envelope: env, Body: *l.Signed})
	if err != nil || who != "alice" {
		t.Errorf("the pause is vouched for by %q, %v; want alice", who, err)
	}
	want := pause.Header{KeyID: env.Signatures[0].KeyID, PlaneID: "plane-a", Tenant: "acme", Project: "orders", File: root + "/pause/pause.json", Serial: 2}
	if l.Signed.Header != want {
		t.Errorf("the pause is signed for %+v, want %+v", l.Signed.Header, want)
	}
	if f, err := policystate.ReadPause(p.path("pausefloor"), "acme", "orders"); err != nil || f.Digest != l.Signed.Digest {
		t.Errorf("pause floor = %+v, %v; want the digest %s of the file", f, err, l.Signed.Digest)
	}
}

// requireSignedStops024 holds the stop list put back to the one stop no lift
// ended, judged under dave's route for the plane that stood in root, and to
// the restored floor.
func (p *plane) requireSignedStops024(t *testing.T, b backup024, doc trust.Document, root string, taken time.Time) {
	t.Helper()
	v, err := signedstops.NewRoster(doc, reaction.Plane{ID: "plane-a", Tenant: "acme", Project: "orders",
		RouteFile: root + "/route.json", ListFile: root + "/stops/stops.jsonl"})
	if err != nil {
		t.Fatal(err)
	}
	env, err := reaction.ParseRouteFile(readOrFail(t, p.path("route.json")))
	if err != nil {
		t.Fatal(err)
	}
	route, err := reaction.VerifySignedRoute(env, v)
	if err != nil {
		t.Fatalf("the route: %v", err)
	}
	raw := p.putBack(t, b, "stops/stops.jsonl")
	list, err := reaction.Judge(route, reaction.Prefix{}, raw, taken, 0)
	if err != nil {
		t.Fatalf("the stop list: %v", err)
	}
	if e := list.Entries(); len(e) != 1 || e[0].RunID != "run-a" || e[0].FindingID != "f-a" || list.Usage().Lines != 4 || list.Signer().Subject != "alice" {
		t.Errorf("the list of %s holds %+v in %d lines; want alice's, run-a stopped, in 4", list.Signer().Subject, e, list.Usage().Lines)
	}
	f := p.stopsFloor(t)
	if err := signedstops.Hold(f, list, raw); err != nil || f.Length != int64(len(raw)) {
		t.Errorf("the list against the restored floor of %d bytes: %v; want its %d", f.Length, err, len(raw))
	}
}
