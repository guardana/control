//go:build unix

package observelog

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/observe"
)

// logAround is a log of a 0.1 write, then mid, then a 1.0 report closing
// the write mid opens.
func logAround(t *testing.T, mid string) string {
	t.Helper()
	dir := logDir(t)
	rawLive(t, dir, string(observationLine(t, observation(spanA, "read_file", "2026-10-04T10:05:00Z")))+
		string(importReportLine(t, olderReport()))+
		mid+string(importReportLine(t, report("2026-10-04T11:00:00Z"))))
	return dir
}

// TestALineThatOnlyNamesALaterMinorIsDamage: each line names 1.1 to a
// reader that pulls the version out with encoding/json, and each fails a
// check this build applies to every line it reads, so it is damage to
// every reader and a malformed line to the export, never a later minor.
func TestALineThatOnlyNamesALaterMinorIsDamage(t *testing.T) {
	later := strings.TrimSuffix(laterLine(t, "1.1"), "\n")
	valid := strings.TrimSuffix(string(observationLine(t, at10(observation(spanB, "write_file", "2026-10-04T11:00:00Z")))), "\n")
	members := strings.TrimSuffix(strings.TrimPrefix(valid, `{"observation":{`), "}}")
	for name, mid := range map[string]string{
		"no body":                       `{"observation":{"schemaVersion":"1.1"}}`,
		"the version's proto name":      `{"observation":{"schema_version":"1.1"}}`,
		"a space outside a string":      strings.Replace(later, `{"observation":{`, `{"observation": {`, 1),
		"a carriage return":             later + "\r",
		"1.0 and a later version after": `{"observation":{` + members + `,"schemaVersion":"1.1"}}`,
		"1.0 and the proto name after":  `{"observation":{` + members + `,"schema_version":"1.1"}}`,
		"a second outer member":         valid[:len(valid)-1] + `,"observation":{"schemaVersion":"1.1"}}`,
		"a record kind not known":       strings.Replace(later, `{"observation":`, `{"laterRecord":`, 1),
		"a tenant its id is not of":     strings.Replace(later, `"tenantId":"tenant-a"`, `"tenantId":"tenant-b"`, 1),
	} {
		dir := logAround(t, mid+"\n")
		for what, err := range map[string]error{
			"ReadLog":       second(ReadLog(dir)),
			"ReadCommitted": second(ReadCommitted(livePath(dir))),
			"Open":          openLogAndClose(dir),
		} {
			if !errors.Is(err, ErrDamaged) || errors.Is(err, ErrVersion) {
				t.Errorf("%s: %s = %v; want ErrDamaged", name, what, err)
			}
		}
		if gaps, _ := exportGaps(t, dir); !reflect.DeepEqual(gaps, []string{gapMalformed}) {
			t.Errorf("%s: the export's gaps %v, want one %s", name, gaps, gapMalformed)
		}
	}
}

func second[T any](_ T, err error) error { return err }

// laterOf is laterLine of an observation of tenant and project, its id
// theirs.
func laterOf(t *testing.T, tenant, project string) string {
	t.Helper()
	o := observation(spanB, "write_file", "2026-10-04T11:00:00Z")
	o.TenantId, o.ProjectId = tenant, project
	o.ObservationId = observe.ObservationID(tenant, project, "agent-runtime", traceID, spanB)
	return strings.Replace(string(observationLine(t, o)), `"schemaVersion":"0.1"`, `"schemaVersion":"1.1","laterMember":1`, 1)
}

// TestALaterMinorOfAnotherTenantIsDamage: a 1.1 line holds to the log's
// binding as a 1.0 line does, for the reader, the writer and the export;
// the single-file reader, bound to nothing, counts it.
func TestALaterMinorOfAnotherTenantIsDamage(t *testing.T) {
	for name, line := range map[string]string{
		"another tenant":  laterOf(t, "tenant-b", "project-a"),
		"another project": laterOf(t, "tenant-a", "project-b"),
	} {
		dir := logAround(t, line)
		if _, err := ReadLog(dir); !errors.Is(err, ErrBinding) || !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: ReadLog = %v; want ErrDamaged of the binding", name, err)
		}
		if err := openLogAndClose(dir); !errors.Is(err, ErrBinding) || !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: Open = %v; want ErrDamaged of the binding", name, err)
		}
		if _, err := ExportLog(dir, Query{Limit: 100}, io.Discard); !errors.Is(err, ErrBinding) {
			t.Errorf("%s: ExportLog = %v; want it stopped by the binding", name, err)
		}
		if c, err := ReadCommitted(livePath(dir)); err != nil || c.Newer != 1 {
			t.Errorf("%s: ReadCommitted = newer %d, %v; want the line counted", name, c.Newer, err)
		}
		sealed := logDir(t)
		handSealed(t, sealed, string(importReportLine(t, olderReport()))+line+string(importReportLine(t, report("2026-10-04T11:00:00Z"))), "")
		if err := openLogAndClose(sealed); !errors.Is(err, ErrBinding) || !errors.Is(err, ErrDamaged) {
			t.Errorf("%s in a sealed segment: Open = %v; want ErrDamaged of the binding", name, err)
		}
	}
	own := logDir(t)
	handSealed(t, own, string(importReportLine(t, olderReport()))+laterLine(t, "1.1")+string(importReportLine(t, report("2026-10-04T11:00:00Z"))), "")
	refusedAsVersion(t, "the log's own 1.1 line in a sealed segment: Open", openLogAndClose(own), "1.1")
}

// TestTheWriterLeavesALaterWritersWholeLineAfterTheLastNewline: a whole
// line of a version this build does not read after the last newline is no
// line a crash cut, so the writer refuses the log naming the version and
// leaves every byte; a prefix of one, or a whole line that is damage, is
// still what it was.
func TestTheWriterLeavesALaterWritersWholeLineAfterTheLastNewline(t *testing.T) {
	head := string(observationLine(t, observation(spanA, "read_file", "2026-10-04T10:05:00Z"))) +
		string(importReportLine(t, olderReport()))
	for _, c := range []struct {
		name, tail, version string
		damaged             bool
	}{
		{"another major", `{"observation":{"schemaVersion":"2.0"}}`, "2.0", false},
		{"a later minor", strings.TrimSuffix(laterLine(t, "1.1"), "\n"), "1.1", false},
		{"a later minor's report", strings.TrimSuffix(strings.Replace(string(importReportLine(t, report("2026-10-04T11:00:00Z"))), `"schemaVersion":"1.0"`, `"schemaVersion":"1.1"`, 1), "\n"), "1.1", false},
		{"a later minor with no body", `{"observation":{"schemaVersion":"1.1"}}`, "", true},
		{"another major cut short", `{"observation":{"schemaVersion":"2.0"`, "", false},
	} {
		dir := logDir(t)
		rawLive(t, dir, head+c.tail)
		before := contents(t, livePath(dir))
		err := openLogAndClose(dir)
		after := contents(t, livePath(dir))
		switch {
		case c.version != "":
			refusedAsVersion(t, c.name+": Open", err, c.version)
			if !bytes.Equal(after, before) {
				t.Errorf("%s: the file went from %d to %d bytes", c.name, len(before), len(after))
			}
		case c.damaged:
			if !errors.Is(err, ErrDamaged) || !bytes.Equal(after, before) {
				t.Errorf("%s: Open = %v, %d to %d bytes; want ErrDamaged and the file as it was", c.name, err, len(before), len(after))
			}
		case err != nil || string(after) != head:
			t.Errorf("%s: Open = %v, %d bytes left; want the tail cut to %d", c.name, err, len(after), len(head))
		}
	}
}

// TestReadFileRefusesAFileItWouldReturnInPart: the records ReadFile returns
// are the whole log or an error, never all but the later minor's lines.
func TestReadFileRefusesAFileItWouldReturnInPart(t *testing.T) {
	dir := logWithLater(t, "1.1")
	if recs, err := ReadFile(livePath(dir)); !errors.Is(err, ErrVersion) || errors.Is(err, ErrDamaged) || recs != nil {
		t.Errorf("ReadFile = %d records, %v; want none and ErrVersion", len(recs), err)
	}
	read := logAround(t, string(observationLine(t, at10(observation(spanB, "write_file", "2026-10-04T11:00:00Z")))))
	if recs, err := ReadFile(livePath(read)); err != nil || len(recs) != 4 {
		t.Errorf("ReadFile of a 1.0 write = %d records, %v; want 4", len(recs), err)
	}
}
