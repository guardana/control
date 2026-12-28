package main

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var updateHarness = flag.Bool("update", false, "rewrite the hook qualification's listing from what approvals list prints")

var printedTime = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z`)

// The hook qualification's judge reads approvals list, and its own tests feed
// it this file, so the file is held to the command's own output: one approval
// nobody has answered and one approved, with the directory and the times fixed.
// In this directory, go test . -run TheHookQualificationReadsWhatListPrints -update makes it again.
func TestTheHookQualificationReadsWhatListPrints(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "hookbridge", "profiles", "*", "qualification", "tests", "approvals.txt"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%d listings under the hook profiles, %v; want 1", len(files), err)
	}
	const waiting, approved = "A1B2C3D4E5F6G7H8J9K0L1M2N3", "D1B2C3D4E5F6G7H8J9K0L1M2N3"
	dir, plane := newStore(t)
	for _, id := range []string{waiting, approved} {
		hold(t, plane, id, clockNow().Add(15*time.Minute))
	}
	mustApprove(t, dir, approved, "duty-officer")
	code, stdout, stderr := invoke(t, "approvals", "list", dir)
	if code != exitOK || stderr != "" {
		t.Fatalf("approvals list: exit %d with %q", code, stderr)
	}
	printed := printedTime.ReplaceAllString(strings.ReplaceAll(stdout, dir, "/plane/approvals"), "2026-01-02T03:04:05Z")
	if *updateHarness {
		if err := os.WriteFile(files[0], []byte(printed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(kept) != printed {
		t.Errorf("%s holds\n%s\napprovals list prints\n%s", files[0], kept, printed)
	}
}
