package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/observelog"
	"github.com/guardana/control/internal/segmentlog"
)

// TestObserveImportRefusesTheSingleFile: a --log directory holding the
// single-file log is refused, naming the directory a log of segments takes,
// and the file and the directory are left as they were.
func TestObserveImportRefusesTheSingleFile(t *testing.T) {
	tr := newObserveTree(t)
	single := filepath.Join(tr.log, observelog.FileName)
	if err := os.WriteFile(single, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := invoke(t, tr.importArgs()...)
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "give --log a new directory") {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2 naming the directory a log of segments takes", code, stdout, stderr)
	}
	names, err := os.ReadDir(tr.log)
	if err != nil || len(names) != 1 {
		t.Errorf("the refused import left %v, %v; want the single file alone", names, err)
	}
	if info, err := os.Stat(single); err != nil || info.Size() != 0 {
		t.Errorf("the single file after the refusal: %v, %v", info, err)
	}
}

// TestObserveImportRefusesAnotherProjectsSource: a log one project's source
// made is refused to another project's source, which writes nothing in it.
func TestObserveImportRefusesAnotherProjectsSource(t *testing.T) {
	tr := newObserveTree(t)
	if code, stdout, stderr := invoke(t, tr.importArgs()...); code != exitOK {
		t.Fatalf("the first import: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	live := filepath.Join(tr.log, segmentlog.LiveName)
	before, err := os.ReadFile(live) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(tr.source)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(tr.source), "other.json")
	writeFixture(t, other, strings.Replace(string(raw), `"project-a"`, `"project-b"`, 1))
	code, stdout, stderr := invoke(t, "observe", "import", "--source", other, "--log", tr.log, tr.input)
	const want = `the source's descriptor names tenant "tenant-a" and project "project-b"`
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2 saying %q", code, stdout, stderr, want)
	}
	after, err := os.ReadFile(live) //nolint:gosec // G304: the test's own temporary directory
	if err != nil || string(after) != string(before) {
		t.Errorf("the refused import changed the log: %v", err)
	}
}

// TestCoverageRefusesAPrunedLog: once a segment of the source's log is
// pruned, coverage refuses the log rather than judge the source on what is
// left of it.
func TestCoverageRefusesAPrunedLog(t *testing.T) {
	tr := newCoverageTree(t, "")
	tr.importFresh(t)
	if code, _, stderr := invoke(t, tr.args("--plane", tr.plane)...); code != exitOK {
		t.Fatalf("coverage before the prune: exit %d, stderr %q", code, stderr)
	}
	read, err := observelog.ReadDir(tr.log)
	if err != nil {
		t.Fatal(err)
	}
	last := read.Records[len(read.Records)-1].GetImportReport()
	log, err := observelog.Open(observelog.Config{Dir: tr.log, Tenant: last.GetTenantId(), Project: last.GetProjectId(),
		SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Write(context.Background(), nil, last); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := invoke(t, tr.args("--plane", tr.plane)...); code != exitOK {
		t.Fatalf("coverage with a segment sealed: exit %d, stderr %q", code, stderr)
	}
	if _, err := segmentlog.Prune(tr.log, 1, 1<<20, time.Now); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := invoke(t, tr.args("--plane", tr.plane)...)
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "1 segment(s) of the log were pruned") {
		t.Errorf("coverage of a pruned log: exit %d, stdout %q, stderr %q; want 2 naming the pruned segment", code, stdout, stderr)
	}
}
