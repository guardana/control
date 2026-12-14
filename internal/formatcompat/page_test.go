package formatcompat

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	versionsDoc    = "docs/reference/versions.md"
	versionsHeader = "| Format | Owner | Written | Read | Stability | Defined in |"
	fixturesDir    = "testdata/formats"
	fixturesReadme = "README.md"
	unversioned    = "unversioned"
	nothingReads   = "—"
)

// formatRow is one row of the page's format table.
type formatRow struct {
	line                 int
	name, owner, read    string
	written, readValues  []string
	stability, rawFormat string
}

var (
	backticked  = regexp.MustCompile("`([^`]+)`")
	anyMinor    = regexp.MustCompile(`^([0-9]+)\.x$`)
	numberRE    = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	kindTokenRE = regexp.MustCompile(`^v[0-9]+((alpha|beta)[0-9]+)?$`)
	notSlugRE   = regexp.MustCompile(`[^a-z0-9]+`)
)

// pageRows reads the format table: every line from the one after the header's
// separator up to the first line that is not a row.
func pageRows(page string) ([]formatRow, error) {
	lines := strings.Split(page, "\n")
	start := slices.Index(lines, versionsHeader)
	if start < 0 || start+1 >= len(lines) {
		return nil, fmt.Errorf("%s has no table headed %q", versionsDoc, versionsHeader)
	}
	var rows []formatRow
	for i := start + 2; i < len(lines) && strings.HasPrefix(lines[i], "| "); i++ {
		cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(lines[i], "| "), " |"), " | ")
		if len(cells) != 6 {
			return nil, fmt.Errorf("%s:%d: %d cells, want 6", versionsDoc, i+1, len(cells))
		}
		name, _, _ := strings.Cut(cells[0], " (")
		row := formatRow{line: i + 1, name: name, rawFormat: cells[0], read: cells[3], stability: cells[4]}
		if m := backticked.FindStringSubmatch(cells[1]); m != nil {
			row.owner = m[1]
		}
		row.written = values(cells[2])
		row.readValues = values(cells[3])
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%s: the table has no rows", versionsDoc)
	}
	return rows, nil
}

func values(cell string) []string {
	var out []string
	for _, m := range backticked.FindAllStringSubmatch(cell, -1) {
		out = append(out, m[1])
	}
	return out
}

// slug is the directory a format's fixtures live in, named after its row.
func slug(name string) string {
	return strings.Trim(notSlugRE.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// The classes a row's Read cell puts a format in, which decide the refusal
// its fixtures must include.
const (
	classWriteOnly   = "write-only"
	classUnversioned = "unversioned"
	classNumbered    = "numbered"
	classKind        = "kind-named"
	classNamed       = "named"
)

// readPlan is what a row's Read cell asks of its fixtures: a read- fixture
// for each token in want, read- fixtures also allowed for any version of
// anyMajor's major, and the class.
type readPlan struct {
	class    string
	want     []string
	anyMajor string
}

// planOf reads a row's Read cell. A token is the version, or a kind's part
// after its last slash; an unversioned format's one token is empty. A cell
// that reads any minor of a major wants a fixture of each version written in
// that major, or of its first minor where none is.
func planOf(r formatRow) readPlan {
	switch r.read {
	case unversioned:
		return readPlan{class: classUnversioned, want: []string{""}}
	case nothingReads:
		return readPlan{class: classWriteOnly}
	}
	if len(r.readValues) == 1 {
		if m := anyMinor.FindStringSubmatch(r.readValues[0]); m != nil {
			return anyMinorPlan(m[1], r.written)
		}
	}
	p := readPlan{}
	numbered, kinds := true, true
	for _, v := range r.readValues {
		tok := v[strings.LastIndex(v, "/")+1:]
		p.want = append(p.want, tok)
		numbered = numbered && numberRE.MatchString(tok)
		kinds = kinds && kindTokenRE.MatchString(tok)
	}
	switch {
	case len(p.want) == 0:
		p.class = classNamed
	case numbered:
		p.class = classNumbered
	case kinds:
		p.class = classKind
	default:
		p.class = classNamed
	}
	return p
}

// anyMinorPlan is the plan of a cell that reads any minor of major: a
// fixture of each version written in it, or of its first minor.
func anyMinorPlan(major string, written []string) readPlan {
	p := readPlan{class: classNumbered, anyMajor: major}
	for _, w := range written {
		if strings.HasPrefix(w, major+".") {
			p.want = append(p.want, w)
		}
	}
	if len(p.want) == 0 {
		p.want = []string{major + ".0"}
	}
	return p
}

// The refusal cases a refuse- fixture may be: refuse-<case>-<what>, where
// what is the version, kind token, key or other form the refusal names. A
// form is another format in the file's place, the refusal of a format that
// has no keys.
var refuseCases = []string{"major", "version", "kind", "retired", "key", "form"}

// requiredRefusal is the cases of which a class needs at least one fixture.
func requiredRefusal(class string) []string {
	switch class {
	case classNumbered:
		return []string{"major", "version"}
	case classKind:
		return []string{"kind"}
	case classUnversioned:
		return []string{"key", "form"}
	}
	return refuseCases
}

// fixture is one entry of a format's directory, as its name reads. A read-
// fixture of a file several versions describe at once, such as an input and
// its convention, names each, joined by "+".
type fixture struct {
	file   string
	read   bool
	tokens []string
	// refusal and names: the case of a refuse- fixture and what its
	// refusal must name.
	refusal, names string
}

// parseFixture reads an entry's name. A file's extension is left out; a
// directory has none.
func parseFixture(name string, dir bool) (fixture, bool) {
	base := name
	if !dir {
		i := strings.LastIndex(name, ".")
		if i <= 0 {
			return fixture{}, false
		}
		base = name[:i]
	}
	f := fixture{file: name}
	switch {
	case base == "read":
		f.read, f.tokens = true, []string{""}
		return f, true
	case strings.HasPrefix(base, "read-"):
		f.read, f.tokens = true, strings.Split(strings.TrimPrefix(base, "read-"), "+")
		return f, !slices.Contains(f.tokens, "")
	case strings.HasPrefix(base, "refuse-"):
		c, what, ok := strings.Cut(strings.TrimPrefix(base, "refuse-"), "-")
		f.refusal, f.names = c, what
		return f, ok && what != "" && slices.Contains(refuseCases, c)
	}
	return fixture{}, false
}

// allows says whether a read- fixture's token is one the plan names.
func (p readPlan) allows(token string) bool {
	if slices.Contains(p.want, token) {
		return true
	}
	if p.anyMajor == "" {
		return false
	}
	minor, ok := strings.CutPrefix(token, p.anyMajor+".")
	return ok && numberRE.MatchString(minor) && !strings.Contains(minor, ".")
}

// repoRoot is the repository root, two directories above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller to find the repository from")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(self)))
}

func readPage(t *testing.T, root string) []formatRow {
	t.Helper()
	page, err := os.ReadFile(filepath.Join(root, versionsDoc)) //nolint:gosec // G304: the versions page of this repository
	if err != nil {
		t.Fatalf("reading %s: %v", versionsDoc, err)
	}
	rows, err := pageRows(string(page))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
