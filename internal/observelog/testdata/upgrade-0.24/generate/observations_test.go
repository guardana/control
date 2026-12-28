// Writes the observation log the upgrade test reads, with this release's own
// importer. Run inside an export of v0.24.0, as ../README.md says.
package main

import (
	"os"
	"strings"
	"testing"
)

func TestWriteUpgradeObservations(t *testing.T) {
	out := os.Getenv("UPGRADE_OBSERVATIONS")
	if out == "" {
		t.Skip("UPGRADE_OBSERVATIONS names the directory the log is made in")
	}
	tr := newObserveTree(t)
	tr.log = out
	if code, _, stderr := invoke(t, tr.importArgs()...); code != exitOK {
		t.Fatalf("the first import: exit %d, %s", code, stderr)
	}
	// The command seals at 64 MiB alone, so the first write is sealed by the
	// log it opens, opened with a bound of one byte.
	sealFirstWrite(t, out)
	raw, err := os.ReadFile(tr.input)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, tr.input, strings.ReplaceAll(string(raw), "bf92f3577b34da6a3ce929d0e0e473", "cf92f3577b34da6a3ce929d0e0e473"))
	if code, _, stderr := invoke(t, tr.importArgs()...); code != exitOK {
		t.Fatalf("the second import: exit %d, %s", code, stderr)
	}
}
