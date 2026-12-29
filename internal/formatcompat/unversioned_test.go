package formatcompat

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/guardana/control/adapters/otel"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/checkpointkey"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/spool"
	"github.com/guardana/control/internal/trust"
)

var update = flag.Bool("update", false, "rewrite the evidence spool's fixtures from what this tree's spool writes")

func unversionedFormats() map[string]format {
	return map[string]format{
		"Configuration file": {read: func(path string) error { _, err := gatewayconfig.Load(path, nil); return err }},
		"Policy test case":   {readIn: "cmd/" + brand.CLI + "/formats_test.go"},
		"Evidence spool frames": {
			read: readFrames,
			also: map[string]func(string) error{"spool.Drain": drainFrames},
		},
		"OTLP logs request": {
			read:     readLogsRequests,
			nameless: map[string]string{"key": "a refusal gives an unknown member's length and not its name, which is the sender's text"},
		},
		"Signed envelope": {names: map[string]error{"key": policykey.ErrEnvelopeMember}, read: bytesOf(func(b []byte) error {
			_, err := policykey.ParseEnvelope(b, trust.MaxFileBytes)
			return err
		})},
		"Private key file": {
			read:   readPrivateKey,
			names:  map[string]error{"form": policykey.ErrEC},
			noTwin: map[string]string{"form": "an EC key's PKCS#8 bytes are no Ed25519 key's with a token changed"},
		},
		"Public key line": {
			read: bytesOf(func(b []byte) error { _, err := policykey.ParsePublic(string(b)); return err }),
		},
		"Checkpoint key file": {
			read: bytesOf(func(b []byte) error { _, err := checkpointkey.ParseSeed(b); return err }),
		},
	}
}

// readFrames opens the spool at dir as a plane does and reads every record of
// its segments. Open cuts a torn tail and goes on, so a tail it cut is refused
// here: those bytes are a part of the fixture no reader read.
func readFrames(dir string) (err error) {
	s, err := spool.Open(spool.Options{Dir: dir, MaxBytes: 1 << 20, SegmentBytes: 1 << 16})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	st, err := s.Stats()
	switch {
	case err != nil:
		return err
	case st.Truncated != 0:
		return fmt.Errorf("a torn tail of %d bytes was cut", st.Truncated)
	}
	r, err := s.Reader(spool.Cursor{})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	// A reader whose context is done gives every record on disk and waits for
	// no other.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for records := 0; ; records++ {
		_, _, err := r.NextLine(ctx)
		switch {
		case errors.Is(err, context.Canceled) && records == 0:
			return errors.New("the segments hold no record")
		case errors.Is(err, context.Canceled):
			return nil
		case err != nil:
			return err
		}
	}
}

// drainFrames drains the quarantine of the spool at dir and reads the lines
// it held.
func drainFrames(dir string) error {
	out := filepath.Join(filepath.Dir(dir), "drained.jsonl")
	d, err := spool.Drain(dir, out)
	switch {
	case err != nil:
		return err
	case d.Torn != 0:
		return fmt.Errorf("a torn tail of %d bytes was cut from the quarantine", d.Torn)
	}
	b, err := os.ReadFile(out) //nolint:gosec // G304: the file the drain above made
	if err != nil {
		return err
	}
	events, err := evidence.DecodeJSONL(bytes.NewReader(b), fixtureLimit)
	switch {
	case err != nil:
		return err
	case len(events) == 0 || len(events) != d.Records:
		return fmt.Errorf("the quarantine's %d records drained to %d lines", d.Records, len(events))
	}
	return nil
}

// The spool of the fixtures: two segments, the second named by the number of
// its first record, and a quarantine.
const (
	firstSegment = "00000000000000000001.seg"
	lastSegment  = "00000000000000000003.seg"
	quarantined  = "quarantine.log"
)

// framesWritten is the files the spool leaves for three records, the first
// quarantined and acknowledged, with room for two in a segment.
func framesWritten(t *testing.T) map[string]string {
	t.Helper()
	lines := evidencetest.LinesOf(t, []*controlv1.Event{
		{EventId: "evt-1", Kind: controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED, RequestId: "req-1", TenantId: "tenant-a",
			ProjectId: "project-a", SchemaVersion: "1.0", OccurredAt: timestamppb.New(time.Unix(1_790_000_000, 0))},
		{EventId: "evt-2", Kind: controlv1.EventKind_EVENT_KIND_POLICY_DECIDED, RequestId: "req-1", TenantId: "tenant-a",
			ProjectId: "project-a", SchemaVersion: "1.0", OccurredAt: timestamppb.New(time.Unix(1_790_000_001, 0)), PrevEventId: "evt-1"},
		{EventId: "evt-3", Kind: controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED, RequestId: "req-2", TenantId: "tenant-a",
			ProjectId: "project-a", SchemaVersion: "1.0", OccurredAt: timestamppb.New(time.Unix(1_790_000_002, 0))},
	})
	dir := t.TempDir()
	s, err := spool.Open(spool.Options{Dir: dir, MaxBytes: 1 << 20, SegmentBytes: 512})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		if err := s.Append(t.Context(), line); err != nil {
			t.Fatal(err)
		}
	}
	r, err := s.Reader(spool.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	first, after, err := r.NextLine(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.Quarantine([]evidence.Line{first}); err != nil || n != 1 {
		t.Fatalf("quarantined %d records, %v", n, err)
	}
	if err := errors.Join(r.Ack(after), r.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	written, err := filesOf(dir)
	if err != nil {
		t.Fatal(err)
	}
	return written
}

// The spool's fixtures are the bytes this tree's spool writes, and the same
// with the last segment in another form, so a layout changed under its name
// fails here. go test ./internal/formatcompat -run TheSpoolWrites -update
// makes them again.
func TestTheFramesFixturesAreWhatTheSpoolWrites(t *testing.T) {
	read := framesWritten(t)
	if got, want := slices.Sorted(maps.Keys(read)), []string{firstSegment, lastSegment, quarantined}; !slices.Equal(got, want) {
		t.Fatalf("the spool left %q, want %q", got, want)
	}
	refused := maps.Clone(read)
	delete(refused, lastSegment)
	refused[lastSegment+"2"] = read[lastSegment]
	for name, want := range map[string]map[string]string{"read": read, "refuse-form-seg2": refused} {
		dir := filepath.Join(repoRoot(t), fixturesDir, "evidence-spool-frames", name)
		if *update {
			rewrite(t, dir, want)
		}
		got, err := filesOf(dir)
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("%s holds %q, %v; the spool writes %q", name, got, err, want)
		}
	}
}

func rewrite(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Neither reader takes a spool some byte of which it did not read, or one
// that holds nothing for it.
func TestTheFramesReadersRefuseWhatTheyDidNotRead(t *testing.T) {
	fixture := filepath.Join(repoRoot(t), fixturesDir, "evidence-spool-frames", "read")
	appended := func(name, tail string) func(map[string]string) {
		return func(f map[string]string) { f[name] += tail }
	}
	const torn = "a torn tail of 1 bytes was cut"
	for name, c := range map[string]struct {
		read   func(string) error
		change func(map[string]string)
		want   string
	}{
		"the segments as written":           {readFrames, func(map[string]string) {}, ""},
		"a torn byte in the last segment":   {readFrames, appended(lastSegment, "\x00"), torn},
		"a torn byte in the quarantine":     {readFrames, appended(quarantined, "\x00"), torn},
		"a torn byte before the last":       {readFrames, appended(firstSegment, "\x00"), "spool: the log is corrupt: segment 1 does not check"},
		"no segment":                        {readFrames, func(f map[string]string) { clear(f) }, "the segments hold no record"},
		"the quarantine as written":         {drainFrames, func(map[string]string) {}, ""},
		"a torn byte in the drained one":    {drainFrames, appended(quarantined, "\x00"), torn + " from the quarantine"},
		"a quarantine that holds no record": {drainFrames, func(f map[string]string) { f[quarantined] = "" }, "the quarantine's 0 records drained to 0 lines"},
	} {
		t.Run(name, func(t *testing.T) {
			files, err := filesOf(fixture)
			if err != nil {
				t.Fatal(err)
			}
			c.change(files)
			dir := filepath.Join(t.TempDir(), "spool")
			lay(t, dir, files)
			err = c.read(dir)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want)) {
				t.Errorf("read as %v, want %q", err, c.want)
			}
		})
	}
}

// readLogsRequests reads the evidence request and the checkpoint request
// under dir as a receiver reads each body.
func readLogsRequests(dir string) error {
	var read [2]otel.Records
	for i, name := range []string{"evidence.json", "checkpoints.json"} {
		body, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a fixture Run staged
		if err != nil {
			return err
		}
		if read[i], err = otel.ReadRecords(body); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if len(read[0].Evidence) == 0 || len(read[1].Checkpoints) == 0 {
		return fmt.Errorf("%d evidence lines and %d checkpoints read", len(read[0].Evidence), len(read[1].Checkpoints))
	}
	return nil
}

// readPrivateKey reads a key file as policy sign does. A read fixture holds
// the key's PKCS#8 bytes alone and gets the file's one PEM block around them
// here, since the secret scan refuses a private key's PEM text in the tree.
func readPrivateKey(path string) error {
	if strings.HasSuffix(path, ".der") {
		der, err := os.ReadFile(path) //nolint:gosec // G304: a fixture of this repository
		if err != nil {
			return err
		}
		path = strings.TrimSuffix(path, ".der") + ".pem"
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
			return err
		}
	}
	_, err := policykey.ReadPrivate(filepath.Clean(path))
	return err
}
