package supervise_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/incident"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// pack1Golden is the confirmed corpus as version 1 of the rule pack wrote
// it. It is evidence of records operators hold, so nothing rewrites it.
const pack1Golden = "testdata/confirmed-0.1-pack-1.golden"

const pack1Digest = "sha256:c94d925513cf923c3687ff5d0a411a90b268efd5ff4a19ef14d55420762d10ac"

func goldenLines(t *testing.T, path string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a golden of this package
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, l := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 4 {
			t.Fatalf("%s: a line of %d fields", path, len(f))
		}
		out = append(out, f)
	}
	return out
}

func recordOf(t *testing.T, line []string) *findingv1.FindingRecord {
	t.Helper()
	b, err := hex.DecodeString(line[3])
	if err != nil {
		t.Fatal(err)
	}
	r := &findingv1.FindingRecord{}
	if err := proto.Unmarshal(b, r); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestANewPackVersionMovesNoIDOfAnUnchangedRule: each finding of the corpus
// keeps the id it had under version 1 of the pack, and its record differs in
// the detector alone.
func TestANewPackVersionMovesNoIDOfAnUnchangedRule(t *testing.T) {
	older, now := goldenLines(t, pack1Golden), goldenLines(t, confirmedGolden)
	if len(older) != len(now) {
		t.Fatalf("%d findings under pack 1, %d now", len(older), len(now))
	}
	for i := range older {
		if !slices.Equal(older[i][:3], now[i][:3]) {
			t.Errorf("finding %d was %q, is %q", i, older[i][:3], now[i][:3])
		}
		was, is := recordOf(t, older[i]), recordOf(t, now[i])
		if p := was.GetDetector().GetRulePack(); was.GetDetector().GetVersion() != "1" || p.GetVersion() != "1" || p.GetDigest() != pack1Digest {
			t.Errorf("finding %d of the older golden names %v", i, was.GetDetector())
		}
		if !proto.Equal(is.GetDetector(), builtin()) {
			t.Errorf("finding %d names %v", i, is.GetDetector())
		}
		was.Detector, is.Detector = nil, nil
		if !proto.Equal(was, is) {
			t.Errorf("finding %d differs beyond its detector:\n was %s\n is  %s", i, protojson.Format(was), protojson.Format(is))
		}
	}
}

// TestARecordOfPackVersion1IsStillRead: a findings log holding records of
// version 1 opens, reads, exports and goes into an incident package with
// the pack each names. The same findings made again are not written twice,
// so none is delivered twice.
func TestARecordOfPackVersion1IsStillRead(t *testing.T) {
	const scenario = "a silent source"
	older := pack1Records(t, scenario)
	res := evaluate(t, confirmedCorpus(t)[scenario])
	if len(older) == 0 || len(older) != len(res.Findings) {
		t.Fatalf("%d older findings, %d now", len(older), len(res.Findings))
	}
	dir := filepath.Join(t.TempDir(), "log")
	writeLog(t, dir, older, res.Report, len(older))

	read, err := findinglog.ReadLog(dir)
	if err != nil {
		t.Fatalf("ReadLog: %v", err)
	}
	if got := findingsOf(read.Records); !slices.EqualFunc(got, older, func(a, b *findingv1.FindingRecord) bool { return proto.Equal(a, b) }) {
		t.Fatalf("read\n%s\nwant\n%s", dump(got), dump(older))
	}
	var exported bytes.Buffer
	if _, err := findinglog.ExportLog(dir, findinglog.ExportQuery{Limit: 100}, &exported); err != nil {
		t.Fatalf("ExportLog: %v", err)
	}
	for name, b := range map[string][]byte{"export": exported.Bytes(), "incident package": packageOf(t, read.Records)} {
		if n := bytes.Count(b, []byte(pack1Digest)); n != len(older) {
			t.Errorf("the %s names pack version 1 %d times, want %d", name, n, len(older))
		}
	}

	writeLog(t, dir, res.Findings, res.Report, 0)
}

// pack1Records are the records version 1 wrote of scenario.
func pack1Records(t *testing.T, scenario string) []*findingv1.FindingRecord {
	t.Helper()
	var out []*findingv1.FindingRecord
	for _, l := range goldenLines(t, pack1Golden) {
		if l[0] == scenario {
			out = append(out, recordOf(t, l))
		}
	}
	return out
}

func findingsOf(records []*findingv1.Record) []*findingv1.FindingRecord {
	var out []*findingv1.FindingRecord
	for _, r := range records {
		if f := r.GetFindingRecord(); f != nil {
			out = append(out, f)
		}
	}
	return out
}

// packageOf is the incident package of the run over records, read back by
// its own reader.
func packageOf(t *testing.T, records []*findingv1.Record) []byte {
	t.Helper()
	b, err := incident.Export(incident.Input{Tenant: tenant, Project: proj, Scope: incident.Scope{RunID: runID},
		Findings: []incident.FindingsLog{{Origin: incident.Origin{File: "log"}, Records: records}}}, incident.Limits{})
	if err != nil {
		t.Fatalf("incident.Export: %v", err)
	}
	if _, err := incident.Read(b); err != nil {
		t.Fatalf("incident.Read: %v", err)
	}
	return b
}

// writeLog writes findings and their report to the log in dir and holds the
// number written to want.
func writeLog(t *testing.T, dir string, findings []*findingv1.FindingRecord, report *findingv1.SuperviseReport, want int) {
	t.Helper()
	l, err := findinglog.Open(findinglog.Config{Dir: dir, Tenant: tenant, Project: proj, Now: func() time.Time { return t0 }})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := l.Write(context.Background(), findings, report)
	if err != nil || got.Written != want {
		t.Errorf("Write = %+v, %v; want %d written", got, err, want)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
