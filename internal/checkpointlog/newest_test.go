package checkpointlog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	evidencev1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1"
	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/evidence/checkpoint"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/segmentlog"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var wide = NewestBounds{Planes: 64, Lines: 16, Bytes: 64 << 20}

// testKeys name plane-a and plane-b, both signed with testKey.
func testKeys() map[string]checkpoint.Key {
	pub, _ := testKey.Public().(ed25519.PublicKey)
	k := checkpoint.Key{ID: policykey.KeyID(pub), Public: pub}
	return map[string]checkpoint.Key{"plane-a": k, "plane-b": k}
}

func readNewestOf(t *testing.T, dir string, b NewestBounds) []Newest {
	t.Helper()
	out, skipped, err := ReadNewest(dir, b, testKeys())
	if err != nil {
		t.Fatalf("ReadNewest: %v", err)
	}
	if len(skipped.Unverified) != 0 || skipped.Unnamed != 0 {
		t.Fatalf("skipped %+v of a log every line of which verifies", skipped)
	}
	return out
}

func linesEqual(a, b [][]byte) bool { return slices.EqualFunc(a, b, bytes.Equal) }

// TestTheNewestOfEachPlaneIsItsHighestSequenceWithItsPruneMark: a log of
// A1 B1 A2 A3 with A1's segment pruned holds plane-a at 3 with the mark 1,
// and plane-b at 1 with no mark, in plane order.
func TestTheNewestOfEachPlaneIsItsHighestSequenceWithItsPruneMark(t *testing.T) {
	dir, a, b := prunableLog(t)
	pruneThrough(t, dir, 1)
	got := readNewestOf(t, dir, wide)
	if len(got) != 2 {
		t.Fatalf("%d planes, want 2: %+v", len(got), got)
	}
	for i, want := range []Newest{
		{Plane: "plane-a", Tenant: "acme", Project: "orders", Sequence: 3, Lines: [][]byte{a[2]}, PrunedThrough: 1, HasPruneMark: true},
		{Plane: "plane-b", Tenant: "acme", Project: "orders", Sequence: 1, Lines: [][]byte{b[0]}},
	} {
		if !sameNewest(got[i], want) {
			t.Errorf("%s: %+v, want %+v", want.Plane, got[i], want)
		}
	}
}

func sameNewest(a, b Newest) bool {
	return a.Plane == b.Plane && a.Tenant == b.Tenant && a.Project == b.Project && a.Sequence == b.Sequence &&
		linesEqual(a.Lines, b.Lines) && a.PrunedThrough == b.PrunedThrough && a.HasPruneMark == b.HasPruneMark
}

// TestAForkAtTheNewestIsKeptWholeAndAResendOnce: both envelopes of the
// highest sequence, in the order the log took them; a lower sequence read
// after it is dropped; the same envelope in another spelling counts once.
func TestAForkAtTheNewestIsKeptWholeAndAResendOnce(t *testing.T) {
	dir := spoolDir(t)
	a := chain(t, planeA, 3)
	fork := forkOf(t, planeA)
	l := openAt(t, dir, collectorOf(planeA))
	appendAll(t, l, [][]byte{a[0], a[1], fork})
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if got := readNewestOf(t, dir, wide); len(got) != 1 || got[0].Sequence != 2 || !linesEqual(got[0].Lines, [][]byte{a[1], fork}) {
		t.Errorf("newest %+v, want sequence 2 with both envelopes", got)
	}
	n := newestReader{b: wide, keys: testKeys(), planes: map[string]*newestOf{}, skipped: Skipped{Unverified: map[string]int{}}}
	for _, line := range [][]byte{a[0], a[1], fork, respelled(t, a[1]), a[0], a[2]} {
		if err := n.line(line); err != nil {
			t.Fatal(err)
		}
		if p := n.planes["plane-a"]; p.Sequence == 2 && len(p.Lines) > 2 {
			t.Fatalf("a resend in another spelling, or a lower sequence, kept beside sequence 2: %d lines", len(p.Lines))
		}
	}
	if p := n.planes["plane-a"]; p.Sequence != 3 || !linesEqual(p.Lines, [][]byte{a[2]}) || n.bytes != len(a[2]) {
		t.Errorf("after sequence 3: %+v, %d bytes kept", p.Newest, n.bytes)
	}
}

// TestTheNewestIsHeldToItsBounds: each bound at its value reads, one less
// refuses.
func TestTheNewestIsHeldToItsBounds(t *testing.T) {
	dir, a, b := prunableLog(t)
	dirFork := spoolDir(t)
	l := openAt(t, dirFork, collectorOf(planeA))
	two := chain(t, planeA, 2)
	appendAll(t, l, [][]byte{two[0], two[1], forkOf(t, planeA)})
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		dir  string
		at   NewestBounds
		less NewestBounds
	}{
		"planes":    {dir, NewestBounds{Planes: 2, Lines: 1, Bytes: 64 << 20}, NewestBounds{Planes: 1, Lines: 1, Bytes: 64 << 20}},
		"envelopes": {dirFork, NewestBounds{Planes: 1, Lines: 2, Bytes: 64 << 20}, NewestBounds{Planes: 1, Lines: 1, Bytes: 64 << 20}},
		"bytes":     {dir, NewestBounds{Planes: 2, Lines: 1, Bytes: maxKept(a, b)}, NewestBounds{Planes: 2, Lines: 1, Bytes: maxKept(a, b) - 1}},
	} {
		if _, _, err := ReadNewest(c.dir, c.at, testKeys()); err != nil {
			t.Errorf("%s at its bound: %v", name, err)
		}
		if _, _, err := ReadNewest(c.dir, c.less, testKeys()); !errors.Is(err, ErrNewestBound) {
			t.Errorf("%s one under: %v, want ErrNewestBound", name, err)
		}
	}
}

// maxKept is the most bytes a read of prunableLog's A1 B1 A2 A3 keeps at
// once: B1 beside each of plane-a's lines in turn.
func maxKept(a, b [][]byte) int {
	return len(b[0]) + max(len(a[0]), len(a[1]), len(a[2]))
}

// TestALogItCannotReadWholeIsRefused: lines of two tenants, an unreadable
// prune record and no log at all.
func TestALogItCannotReadWholeIsRefused(t *testing.T) {
	a := chain(t, planeA, 1)
	cp := &evidencev1.Checkpoint{PlaneId: "plane-a", TenantId: "other", ProjectId: "orders", Sequence: 2,
		PrevCheckpointDigest: "sha256:" + string(bytes.Repeat([]byte("0"), 64)), IssuedAt: timestamppb.New(t0)}
	other, _, err := checkpointfile.Sign(cp, testKey)
	if err != nil {
		t.Fatal(err)
	}
	n := newestReader{b: wide, keys: testKeys(), planes: map[string]*newestOf{}, skipped: Skipped{Unverified: map[string]int{}}}
	if err := n.line(a[0]); err != nil {
		t.Fatal(err)
	}
	if err := n.line(other); !errors.Is(err, ErrBinding) {
		t.Errorf("a line of another tenant: %v, want ErrBinding", err)
	}
	if err := n.line([]byte(`{"payloadType":"x"}`)); !errors.Is(err, ErrLine) {
		t.Errorf("a line that is no envelope: %v, want ErrLine", err)
	}
	dir, _, _ := prunableLog(t)
	if err := os.WriteFile(filepath.Join(DirOf(dir), segmentlog.SideFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadNewest(dir, wide, testKeys()); err == nil {
		t.Error("an unreadable prune record read")
	}
	if _, _, err := ReadNewest(filepath.Join(t.TempDir(), "absent"), wide, testKeys()); err == nil {
		t.Error("a directory with no log read")
	}
}

// otherKey is a key no plane's checkpoints are pinned to.
var otherKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))

// signedBy is n checkpoints of plane and tenant at sequence, each another
// payload, signed with key.
func signedBy(t *testing.T, key ed25519.PrivateKey, plane, tenant string, sequence uint64, n int) [][]byte {
	t.Helper()
	var out [][]byte
	for i := range n {
		cp := &evidencev1.Checkpoint{PlaneId: plane, TenantId: tenant, ProjectId: "orders", Sequence: sequence,
			PrevCheckpointDigest: checkpoint.Digest([]byte("a checkpoint the log does not hold")),
			IssuedAt:             timestamppb.New(t0.Add(time.Duration(i) * time.Second))}
		line, _, err := checkpointfile.Sign(cp, key)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, line)
	}
	return out
}

// TestTheNewestIsTheHighestSequenceItsKeyVerifies: plane-a's chain to 3,
// then 18 envelopes of plane-a at 2^40 signed with another key, and
// plane-b's chain, which no key names. The newest of plane-a is its 3; the
// 18 are counted unverified and plane-b's two unnamed. With plane-a pinned
// to the other key, the 18 are its newest, past the bound of a fork.
func TestTheNewestIsTheHighestSequenceItsKeyVerifies(t *testing.T) {
	dir := spoolDir(t)
	a, b := chain(t, planeA, 3), chain(t, planeB, 2)
	l := openAt(t, dir, collectorOf(planeA))
	appendAll(t, l, slices.Concat(a, signedBy(t, otherKey, "plane-a", "acme", 1<<40, 18), b))
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	keys := testKeys()
	delete(keys, "plane-b")
	got, skipped, err := ReadNewest(dir, wide, keys)
	if err != nil || len(got) != 1 || !sameNewest(got[0], Newest{Plane: "plane-a", Tenant: "acme", Project: "orders",
		Sequence: 3, Lines: [][]byte{a[2]}}) {
		t.Fatalf("newest %+v, %v; want plane-a at 3 alone", got, err)
	}
	if !maps.Equal(skipped.Unverified, map[string]int{"plane-a": 18}) || skipped.Unnamed != 2 {
		t.Errorf("skipped %+v, want 18 unverified of plane-a and 2 unnamed", skipped)
	}
	pub, _ := otherKey.Public().(ed25519.PublicKey)
	other := map[string]checkpoint.Key{"plane-a": {ID: policykey.KeyID(pub), Public: pub}}
	if _, _, err := ReadNewest(dir, wide, other); !errors.Is(err, ErrNewestBound) {
		t.Errorf("plane-a pinned to the other key: %v, want ErrNewestBound for 18 envelopes at 2^40", err)
	}
	if got, skipped, err := ReadNewest(dir, wide, map[string]checkpoint.Key{"plane-c": keys["plane-a"]}); err != nil ||
		len(got) != 0 || skipped.Unnamed != 23 {
		t.Errorf("no plane of the log named: %+v, %+v, %v; want nothing kept and 23 unnamed", got, skipped, err)
	}
}

// TestALineSkippedBindsNothing: a line of another tenant the plane's key
// does not verify is skipped, not refused, beside a kept line of acme.
func TestALineSkippedBindsNothing(t *testing.T) {
	n := newestReader{b: wide, keys: testKeys(), planes: map[string]*newestOf{}, skipped: Skipped{Unverified: map[string]int{}}}
	if err := n.line(chain(t, planeA, 1)[0]); err != nil {
		t.Fatal(err)
	}
	if err := n.line(signedBy(t, otherKey, "plane-a", "other", 2, 1)[0]); err != nil || n.skipped.Unverified["plane-a"] != 1 {
		t.Errorf("an unverified line of tenant other: %v, %+v; want it skipped and counted", err, n.skipped)
	}
}

// littleEndian reads b as Ed25519 does, least significant byte first.
func littleEndian(b []byte) *big.Int {
	b = slices.Clone(b)
	slices.Reverse(b)
	return new(big.Int).SetBytes(b)
}

// secretScalar is the clamped scalar key signs with.
func secretScalar(key ed25519.PrivateKey) *big.Int {
	h := sha512.Sum512(key.Seed())
	h[0] &= 248
	h[31] = h[31]&127 | 64
	return littleEndian(h[:32])
}

// signedAgain is a valid signature of message by key under the scalar of
// nonce, where ed25519.Sign derives a nonce of its own.
func signedAgain(key, nonce ed25519.PrivateKey, message []byte) []byte {
	order, _ := new(big.Int).SetString("7237005577332262213973186563042994240857116359379907606001950938285454250989", 10)
	commitment, _ := nonce.Public().(ed25519.PublicKey)
	pub, _ := key.Public().(ed25519.PublicKey)
	k := sha512.Sum512(slices.Concat(commitment, pub, message))
	s := new(big.Int).Mul(littleEndian(k[:]), secretScalar(key))
	s.Add(s, secretScalar(nonce)).Mod(s, order)
	half := s.FillBytes(make([]byte, 32))
	slices.Reverse(half)
	return slices.Concat(commitment, half)
}

// TestAPayloadSignedTwiceIsKeptOnce: a line whose signature is another valid
// one by the plane's key over a payload already kept is not kept, and counted
// neither unverified nor in the bytes held; a line of another payload at the
// same sequence is kept beside the first.
func TestAPayloadSignedTwiceIsKeptOnce(t *testing.T) {
	line := chain(t, planeA, 2)[1]
	env, err := checkpointfile.ParseEnvelope(line)
	if err != nil {
		t.Fatal(err)
	}
	message := bundle.PAE(env.PayloadType, env.Payload)
	sig := signedAgain(testKey, otherKey, message)
	pub, _ := testKey.Public().(ed25519.PublicKey)
	if bytes.Equal(sig, env.Sig) || !ed25519.Verify(pub, message, sig) {
		t.Fatal("the second signature is the first, or does not verify")
	}
	was, now := base64.StdEncoding.EncodeToString(env.Sig), base64.StdEncoding.EncodeToString(sig)
	again := bytes.Replace(line, []byte(was), []byte(now), 1)
	n := newestReader{b: wide, keys: testKeys(), planes: map[string]*newestOf{}, skipped: Skipped{Unverified: map[string]int{}}}
	for _, l := range [][]byte{line, again} {
		if err := n.line(l); err != nil {
			t.Fatal(err)
		}
	}
	if got := n.planes["plane-a"].Lines; !linesEqual(got, [][]byte{line}) || n.bytes != len(line) || len(n.skipped.Unverified) != 0 {
		t.Errorf("%d lines and %d bytes kept, skipped %+v; want the first line alone and nothing skipped", len(got), n.bytes, n.skipped)
	}
	fork := forkOf(t, planeA)
	if err := n.line(fork); err != nil {
		t.Fatal(err)
	}
	if got := n.planes["plane-a"].Lines; !linesEqual(got, [][]byte{line, fork}) {
		t.Errorf("%d lines kept beside another payload of the sequence, want both", len(got))
	}
}
