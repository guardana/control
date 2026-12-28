// Writes the trail the upgrade test reads, with this release's own collector.
// Run inside an export of v0.24.0, as ../README.md says.
package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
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
	c.stop(t)
}
