package segmentlog

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/guardana/control/internal/recordlog"
)

// boundTo is a log whose manifest names it with tenant, project and kind.
func boundTo(t *testing.T, tenant, project, kind string) settings {
	t.Helper()
	cfg := config(logDir(t), 8, 64)
	_ = openLog(t, cfg).Close()
	writeIn(t, cfg.Dir, ManifestName, fmt.Sprintf(`{"format":"%s","version":"0.2","tenant_id":"%s","project_id":"%s",`+
		`"log_id":"log-1","kind":"%s","dropped":0,"segments":[]}`+"\n", ManifestFormat, tenant, project, kind))
	return cfg
}

// asked is one opener of a log and what it asks for.
type asked struct {
	writer                bool
	tenant, project, kind string
}

// refusal is what an opener asking for a is answered over the log in cfg.
func (a asked) refusal(t *testing.T, cfg settings) error {
	t.Helper()
	if a.writer {
		cfg.Tenant, cfg.Project, cfg.LogID, cfg.LogKind = a.tenant, a.project, "log-1", a.kind
		l, err := openKind(cfg)
		if l != nil {
			_ = l.Close()
		}
		return err
	}
	rc := readConfig(cfg.Dir)
	rc.Tenant, rc.Project, rc.LogKind = a.tenant, a.project, a.kind
	_, err := Inspect(rc)
	return err
}

// TestARefusalPrintsABoundedPartOfWhatALogIsBoundTo: a log bound to a
// tenant, a project or a kind of 1 MiB is refused as it was, by a reader and
// by a writer, in an error under 1 KiB that still names which it is and
// begins the value.
func TestARefusalPrintsABoundedPartOfWhatALogIsBoundTo(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	cut := `"` + strings.Repeat("a", 128) + `" (truncated, 1048448 more byte(s))`
	reader, writer := asked{tenant: "t1", project: "p1", kind: "notes"}, asked{writer: true, tenant: "t1", project: "p1", kind: "notes"}
	cases := map[string]struct {
		tenant, project, kind string
		by                    asked
		want                  error
		names                 string
	}{
		"a reader, the tenant":         {long, "p1", "notes", reader, ErrBinding, `tenant ` + cut + ` and project "p1"`},
		"a reader, the project":        {"t1", long, "notes", reader, ErrBinding, `tenant "t1" and project ` + cut},
		"a reader, the kind":           {"t1", "p1", long, reader, ErrLogKind, `a log of "notes" reads a log of ` + cut},
		"a reader asking no kind":      {"t1", "p1", long, asked{}, ErrLogKind, `named by a log id, of kind ` + cut},
		"a reader of a long kind":      {"t1", "p1", "notes", asked{kind: long}, ErrLogKind, `a log of ` + cut + ` reads a log of "notes"`},
		"a writer, the tenant":         {long, "p1", "notes", writer, ErrBinding, `tenant ` + cut + ` and project "p1"`},
		"a writer, the project":        {"t1", long, "notes", writer, ErrBinding, `tenant "t1" and project ` + cut},
		"a writer, the kind":           {"t1", "p1", long, writer, ErrLogKind, `a log of "notes" opens a log of ` + cut},
		"a writer of a long kind":      {"t1", "p1", "notes", asked{true, "t1", "p1", long}, ErrLogKind, `a log of ` + cut + ` opens a log of "notes"`},
		"a reader, tenant and project": {long, long, "notes", reader, ErrBinding, `tenant ` + cut + ` and project ` + cut},
	}
	for name, c := range cases {
		err := c.by.refusal(t, boundTo(t, c.tenant, c.project, c.kind))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: an error that is not %v: %.300v", name, c.want, err)
			continue
		}
		text := err.Error()
		if len(text) >= 1<<10 {
			t.Errorf("%s: an error of %d bytes, want under 1024", name, len(text))
		}
		if !strings.Contains(text, c.names) {
			t.Errorf("%s: the error does not hold %q: %.300s", name, c.names, text)
		}
	}
}

// TestARefusedBindingIsCutPastItsBoundAlone: a value of 128 bytes is printed
// whole and one of 129 cut, never through a character; one whose every
// character prints as its longest escape stays under 1 KiB; and a control
// character, which no manifest passes, would be printed escaped.
func TestARefusedBindingIsCutPastItsBoundAlone(t *testing.T) {
	a := strings.Repeat("a", 125)
	for name, c := range map[string]struct{ tenant, want string }{
		"128 bytes":                     {a + "aaa", `"` + a + `aaa" and`},
		"129 bytes":                     {a + "aaaa", `"` + a + `aaa" (truncated, 1 more byte(s)) and`},
		"a character ending at 128":     {a + "a\u00e9", `"` + a + "a\u00e9" + `" and`},
		"a character over the bound":    {a + "aa\u00e9", `"` + a + `aa" (truncated, 2 more byte(s)) and`},
		"a wide one one byte over":      {a + "\U0001f600", `"` + a + `" (truncated, 4 more byte(s)) and`},
		"characters printed as escapes": {strings.Repeat("\u0378", 100), `"` + strings.Repeat(`\u0378`, 64) + `" (truncated, 72 more byte(s)) and`},
	} {
		for _, writer := range []bool{false, true} {
			err := asked{writer, "t1", "p1", "notes"}.refusal(t, boundTo(t, c.tenant, c.tenant, "notes"))
			if !errors.Is(err, recordlog.ErrBinding) {
				t.Errorf("%s, writer %t: %v, want ErrBinding", name, writer, err)
				continue
			}
			if text := err.Error(); !strings.Contains(text, "tenant "+c.want+" project") || len(text) >= 1<<10 {
				t.Errorf("%s, writer %t: %d bytes: %s; want it to hold %s", name, writer, len(text), text, c.want)
			}
		}
	}
	if err := (settings{LogKind: "notes"}).readsNamed("log-1", "a\x1b[2Jb"); err == nil || !strings.Contains(err.Error(), `"a\x1b[2Jb"`) {
		t.Errorf("a control character in a kind: %q, want it escaped", err)
	}
}
