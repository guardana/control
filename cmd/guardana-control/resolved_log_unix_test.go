//go:build unix

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/observelog"
	"github.com/guardana/control/internal/segmentlog"
)

// The bytes a writer of each log left after the live segment's last newline
// before it went away.
const (
	partialObservation = `{"observat`
	partialFinding     = `{"findingRe`
)

// plantPastLink ends the live segment of the log in log in partial and
// returns <parent>/b/link/../<name>, which the kernel follows to log while
// its text, cleaned, names <parent>/b/<name>, a directory holding only an
// empty manifest and no live segment, with the directory a reader of it
// should read: log, its links resolved.
func plantPastLink(t *testing.T, log, partial string) (past, read string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(log, segmentlog.LiveName), os.O_WRONLY|os.O_APPEND, 0) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(partial); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	parent, name := filepath.Dir(log), filepath.Base(log)
	planted := filepath.Join(parent, "b", name)
	if err := os.MkdirAll(planted, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(planted, segmentlog.ManifestName), "")
	if err := os.Symlink(log, filepath.Join(parent, "b", "link")); err != nil {
		t.Fatal(err)
	}
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	return parent + "/b/link/../" + name, filepath.Join(realParent, name)
}

// exportEnds is the file an export's header names and its trailer's gaps,
// tail bytes and writer_held.
func exportEnds(t *testing.T, stdout string) (file string, gaps, tail int, held bool) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	var header struct {
		File string `json:"file"`
	}
	var trailer struct {
		TailBytes  int            `json:"tail_bytes"`
		WriterHeld bool           `json:"writer_held"`
		Counts     map[string]int `json:"counts"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("the header %q: %v", lines[0], err)
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &trailer); err != nil {
		t.Fatalf("the trailer %q: %v", lines[len(lines)-1], err)
	}
	return header.File, trailer.Counts["gap"], trailer.TailBytes, trailer.WriterHeld
}

// TestObserveExportPastALinkReadsTheDirectoryItJudges: observe export of a
// log's directory spelled past a link and "..", where the text cleans to a
// directory holding only an empty manifest, reads the log the kernel
// reaches: its partial line no writer holds is a gap, exit 1, and the header
// names that log's live segment.
func TestObserveExportPastALinkReadsTheDirectoryItJudges(t *testing.T) {
	tr := newObserveTree(t)
	if code, stdout, stderr := invoke(t, tr.importArgs()...); code != exitOK {
		t.Fatalf("the import: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	past, read := plantPastLink(t, tr.log, partialObservation)
	code, stdout, stderr := invoke(t, "observe", "export", past)
	if code != exitFail || !strings.Contains(stderr, "holds 1 gap(s)") {
		t.Errorf("observe export %s: exit %d, stderr %q; want 1 naming one gap", past, code, stderr)
	}
	file, gaps, tail, held := exportEnds(t, stdout)
	if want := filepath.Join(read, segmentlog.LiveName); file != want || gaps != 1 || tail != len(partialObservation) || held {
		t.Errorf("observe export %s: file %q, %d gap(s), %d tail bytes, writer_held %v; want %q, 1 gap, %d bytes no writer holds",
			past, file, gaps, tail, held, want, len(partialObservation))
	}
}

// TestFindingsExportPastALinkReadsTheDirectoryItJudges: findings export of a
// log spelled past a link and "..", where the text cleans to a directory
// holding only an empty manifest, reads the log the kernel reaches: its
// partial line no writer holds is a gap, exit 1, and the header names that
// log's live segment.
func TestFindingsExportPastALinkReadsTheDirectoryItJudges(t *testing.T) {
	log := ownerDir(t, filepath.Join(t.TempDir(), "findings"))
	l, err := findinglog.Open(findinglog.Config{Dir: log, Tenant: "acme", Project: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	report := &findingv1alpha1.SuperviseReport{SchemaVersion: "0.1", TenantId: "acme", ProjectId: "orders",
		RunId: "run-" + strings.Repeat("0", 32), Procedure: &findingv1alpha1.ProcedureRef{
			ProcedureId: "refund", Version: "1", Digest: stopProcDigest},
		Read: &findingv1alpha1.ReadCounts{EventsTaken: 1}}
	if _, err := l.Write(context.Background(), nil, report); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	past, read := plantPastLink(t, log, partialFinding)
	code, stdout, stderr := invoke(t, "findings", "export", "--findings", past)
	if code != exitFail || !strings.Contains(stderr, "holds 1 gap(s)") {
		t.Errorf("findings export %s: exit %d, stderr %q; want 1 naming one gap", past, code, stderr)
	}
	file, gaps, tail, held := exportEnds(t, stdout)
	if want := filepath.Join(read, segmentlog.LiveName); file != want || gaps != 1 || tail != len(partialFinding) || held {
		t.Errorf("findings export %s: file %q, %d gap(s), %d tail bytes, writer_held %v; want %q, 1 gap, %d bytes no writer holds",
			past, file, gaps, tail, held, want, len(partialFinding))
	}
}

// TestCoveragePastALinkReadsTheDirectoryItJudges: coverage of a source
// whose --log is spelled past a link and "..", where the text cleans to a
// directory holding only an empty manifest, reads the log the kernel
// reaches: its partial line leaves a write unclosed, exit 1 with the row;
// and that log beside the single file is damage, exit 2.
func TestCoveragePastALinkReadsTheDirectoryItJudges(t *testing.T) {
	tr := newCoverageTree(t, "")
	tr.importFresh(t)
	past, _ := plantPastLink(t, tr.log, partialObservation)
	args := []string{"coverage", "--inventory", tr.inventory, "--source", tr.source, "--log", past, "--plane", tr.plane}
	code, stdout, stderr := invoke(t, args...)
	if row := "unclosed write by agent-runtime: "; code != exitFail || stderr != "" || !strings.Contains(stdout, row) {
		t.Errorf("coverage --log %s: exit %d, stderr %q, stdout\n%s\nwant 1 with the row %q", past, code, stderr, stdout, row)
	}
	writeFixture(t, filepath.Join(tr.log, observelog.FileName), "")
	code, stdout, stderr = invoke(t, args...)
	if why := "holds the single-file log and a log of segments"; code != exitUsage || !strings.Contains(stderr, why) {
		t.Errorf("coverage --log %s beside the single file: exit %d, stdout %q, stderr %q; want 2 saying %q", past, code, stdout, stderr, why)
	}
}
