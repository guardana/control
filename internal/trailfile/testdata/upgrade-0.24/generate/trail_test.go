// Writes the trail the upgrade test reads, with this release's own collector.
// Run inside an export of v0.24.0, as ../README.md says.
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/checkpointer"
	"github.com/guardana/control/internal/evidence"
)

func TestWriteUpgradeTrail(t *testing.T) {
	out := os.Getenv("UPGRADE_TRAIL")
	if out == "" {
		t.Skip("UPGRADE_TRAIL names the directory the trail is made in")
	}
	events := bytes.SplitAfter(bytes.TrimSpace(otlpFixture(t, "events.jsonl")), []byte("\n"))
	if len(events) != 4 {
		t.Fatalf("the fixture holds %d events, want 4", len(events))
	}
	// collect takes no --segment-bytes below 12 MiB, so the segments are
	// sealed by the collector it runs, opened with a bound of one byte.
	cred, err := readCredential(credentialFile(t, collectToken))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", exportSocket(t))
	if err != nil {
		t.Fatal(err)
	}
	small, err := startCollector(ln, collectorConfig{dir: out, tenant: "tenant-1", project: "proj-1", cred: cred,
		segmentBytes: 1, maxBytes: 1 << 20}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range events[:3] {
		if status := (&collecting{url: small.url}).post(t, otlpRecords(t, "", bytes.TrimSpace(line))); status != http.StatusOK {
			t.Fatalf("event %d was answered %d", i+1, status)
		}
	}
	if err := small.stop(); err != nil {
		t.Fatal(err)
	}
	// The command itself opens the log that left and appends the last event.
	c := startCollect(t, out)
	if status := c.post(t, otlpRecords(t, "", events[3])); status != http.StatusOK {
		t.Fatalf("event 4 was answered %d", status)
	}
	sendSealed(t, c)
	c.stop(t)
}

// sendSealed sends c a chain of two lines as this release's evidence builder
// seals them, and after each the checkpoint its signer signs over the chain.
func sendSealed(t *testing.T, c *collecting) {
	t.Helper()
	at := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	ids := 4
	b, err := evidence.NewBuilder(evidence.IDs{RequestID: "req-3", TenantID: "tenant-1", ProjectID: "proj-1"},
		controlv1.EnforcementMode_ENFORCEMENT_MODE_OBSERVE, now, func() string { ids++; return fmt.Sprintf("evt-%d", ids) })
	if err != nil {
		t.Fatal(err)
	}
	notary := checkpointer.NewNotary()
	signer := checkpointer.NewSigner(checkpointer.Config{Plane: "plane-a", Tenant: "tenant-1", Project: "proj-1", Key: testCheckpointKey, Now: now},
		checkpointer.Mark{}, notary, sent{t, c}, noFloorKept{}, checkpointer.NewIntegrity())
	for _, next := range []func() *controlv1.Event{func() *controlv1.Event { return b.Proposed(nil) }, func() *controlv1.Event { return b.Decided(nil) }} {
		line, err := b.Seal(next())
		if err != nil {
			t.Fatal(err)
		}
		if status := c.post(t, otlpRecords(t, "", line.Bytes())); status != http.StatusOK {
			t.Fatalf("a sealed line was answered %d", status)
		}
		notary.Note(checkpointer.Seal{RequestID: "req-3", ChainStart: line.ChainStart(), Count: line.Position(), Last: line.Digest()})
		if err := signer.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
	}
}

// sent is the collector as the log a signer keeps its checkpoints in.
type sent struct {
	t *testing.T
	c *collecting
}

func (s sent) Append(_ context.Context, line []byte) (bool, error) {
	if status := s.c.post(s.t, otlpRecords(s.t, "checkpoint", line)); status != http.StatusOK {
		return false, fmt.Errorf("a checkpoint was answered %d", status)
	}
	return true, nil
}

type noFloorKept struct{}

func (noFloorKept) Raise(context.Context, uint64, string) error { return nil }
