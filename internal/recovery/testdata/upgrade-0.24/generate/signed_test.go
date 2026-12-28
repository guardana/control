//go:build unix

// Lays out a plane of the signed authority with this release's own commands,
// has its gateway take what the operators signed and raise the floors, and
// has its binary back the stopped plane up. Run inside an export of v0.24.0,
// as ../README.md says.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stopwrite"
)

func TestWriteUpgradeSignedBackup(t *testing.T) {
	out, binary := os.Getenv("UPGRADE_BACKUPS"), os.Getenv("CONTROL_BINARY")
	if out == "" || binary == "" {
		t.Skip("UPGRADE_BACKUPS names the directory the backup is made in and CONTROL_BINARY the release's command")
	}
	tr, route := signedStopsTreeWith(t)
	in := func(name string) string { return filepath.Join(tr.dir, name) }
	alice := filepath.Join(t.TempDir(), "alice")
	if err := policykey.WriteKeyPair(alice, signedTestKey("alice")); err != nil {
		t.Fatal(err)
	}
	key := []string{"--key", filepath.Join(alice, policykey.PrivateFile)}
	signs := append([]string{"--roster", in("trust/roster.json"), "--root-key", in("trust/root.pub")}, key...)
	control := func(args ...string) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = []string{}
		said, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v: %s", args, err, said)
		}
		t.Logf("%s", said)
	}

	// A pause at serial 1, one entry added at serial 2.
	control("pause", "floor", "init", "--tenant", "acme", "--project", "orders", in("pausefloor"))
	if err := os.Mkdir(in("pause"), 0o700); err != nil {
		t.Fatal(err)
	}
	control(append(append([]string{"pause", "init", "--tenant", "acme", "--project", "orders", "--plane-id", "plane-a"}, key...), in("pause/pause.json"))...)
	control(append(append([]string{"pause", "add", "--provider", "orders", "--reason", "test"}, signs...), in("pause/pause.json"))...)

	// A list the operator started, two stops as react appends them, and one
	// of them lifted.
	if err := os.RemoveAll(in("stops")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(in("stops"), 0o700); err != nil {
		t.Fatal(err)
	}
	control(append(append([]string{"stops", "init", "--route", in("route.json")}, signs...), in("stops"))...)
	for _, id := range []string{"a", "b"} {
		stopAt := func(now time.Time) (reaction.Stop, error) { return stopOf("run-"+id, "f-"+id, now), nil }
		if _, _, covered, err := stopwrite.AppendFinding(t.Context(), in("stops"), route, time.Now, stopAt); err != nil || covered {
			t.Fatalf("the stop of run-%s: covered %v, %v", id, covered, err)
		}
	}
	control(append(append([]string{"stops", "lift", "--route", in("route.json"), "--run", "run-b"}, signs...), in("stops"))...)

	signCheckpointsInFile(t, tr, testCheckpointKey)
	cfg, err := os.ReadFile(tr.config)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, tr.config, append(cfg, []byte("pause:\n  file: pause/pause.json\n  floor_dir: pausefloor\n")...))
	p, err := buildOneAccount(t, tr)
	if err != nil {
		t.Fatal(err)
	}
	requireSigning(t, p.checkpoints)
	if ps, ss := p.poller.Current(), p.stops.poller.Current(); ps.State() != pause.Paused || ss.State() != reaction.Stopped {
		t.Fatalf("the plane reads the pause as %s and the stops as %s", ps.State(), ss.State())
	}
	p.checkpoints.stop()
	if err := p.close(); err != nil {
		t.Fatal(err)
	}
	// A run record holds the digest of a token, which a secret scan reports.
	if err := os.RemoveAll(in("runs")); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(out, "signed")
	for from, to := range map[string]string{fixtureConfig: "plane.yaml", "route.json": "route.json", "trust/roster.json": "trust/roster.json", "trust/root.pub": "trust/root.pub"} {
		raw, err := os.ReadFile(in(from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, to)), 0o700); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, to), raw)
	}
	control("state", "backup", tr.config, filepath.Join(dir, "backup"))
}
