package formatcompat

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const plantedPage = "intro\n\n" + versionsHeader + "\n| --- | --- | --- | --- | --- | --- |\n" +
	"| Notes (`schema_version`) | `notes` | `1.1` | `1.x` | `experimental` | [x](x.md) |\n" +
	"| Marks (`kind`) | `notes` | `mark/v1alpha2` | `mark/v1alpha1`, `mark/v1alpha2` | `experimental` | [x](x.md) |\n" +
	"| Tags | `notes` | unversioned | unversioned | `experimental` | [x](x.md) |\n" +
	"| Report (`kind`) | `notes` | `report/v1alpha1` | — | `experimental` | [x](x.md) |\n\nafter\n"

// errPlanted is the refusal the planted reader answers with, naming what it
// refuses.
var errPlanted = errors.New("planted: refused")

// plantedReader reads a file whose text is "ok" and refuses any other,
// quoting the text.
func plantedReader(path string) error {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file the test planted
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(string(b)); s != "ok" {
		return errors.Join(errPlanted, errors.New(s))
	}
	return nil
}

func plantedRegistry() map[string]format {
	return map[string]format{
		"Notes":  {read: plantedReader},
		"Marks":  {read: plantedReader},
		"Tags":   {read: plantedReader},
		"Report": {writeOnly: "nothing reads it"},
	}
}

// plantedTree is a fixture tree the planted page and registry pass.
func plantedTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range map[string]string{
		"notes/read-1.1.json":             "ok",
		"notes/read-1.0.json":             "ok",
		"notes/refuse-major-2.0.json":     "version 2.0",
		"marks/read-v1alpha1.json":        "ok",
		"marks/read-v1alpha2.json":        "ok",
		"marks/refuse-kind-v1alpha9.json": "kind mark/v1alpha9",
		"tags/read.yaml":                  "ok",
		"tags/refuse-key-colour.yaml":     "key colour",
	} {
		plant(t, root, rel, text)
	}
	return root
}

func plant(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, fixturesDir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Each change below, to the page, the registry or the fixtures, is one the
// two checks must refuse; the planted base passes both.
func TestTheFixtureChecksRefuseWhatTheyMust(t *testing.T) {
	check := func(t *testing.T, page string, reg map[string]format, root string) []string {
		t.Helper()
		rows, err := pageRows(page)
		if err != nil {
			t.Fatal(err)
		}
		problems := coverageProblems(rows, reg, root)
		for _, r := range rows {
			if f := reg[r.name]; f.read != nil && f.gap == "" {
				problems = append(problems, runProblems(f, filepath.Join(root, fixturesDir, slug(r.name)))...)
			}
		}
		return problems
	}
	t.Run("the planted base", func(t *testing.T) {
		if p := check(t, plantedPage, plantedRegistry(), plantedTree(t)); len(p) != 0 {
			t.Fatalf("the base does not pass: %v", p)
		}
	})
	cases := map[string]struct {
		page   func(string) string
		reg    func(map[string]format)
		change func(t *testing.T, root string)
		want   string
	}{
		"a row with no fixtures": {
			page: func(p string) string {
				return strings.Replace(p, "\n\nafter", "\n| Pins (`version`) | `notes` | `1.0` | `1.x` | `experimental` | [x](x.md) |\n\nafter", 1)
			},
			reg:  func(r map[string]format) { r["Pins"] = format{read: plantedReader} },
			want: "Pins: no fixtures",
		},
		"a row with no reader": {
			reg:  func(r map[string]format) { delete(r, "Marks") },
			want: "Marks: the registry has no reader for it",
		},
		"a reader of no row": {
			reg:  func(r map[string]format) { r["Gone"] = format{read: plantedReader} },
			want: `the registry names "Gone"`,
		},
		"a version read with no fixture": {
			change: func(t *testing.T, root string) { remove(t, root, "marks/read-v1alpha1.json") },
			want:   `no read fixture of "v1alpha1"`,
		},
		"the written version of an any-minor row with no fixture": {
			change: func(t *testing.T, root string) { remove(t, root, "notes/read-1.1.json") },
			want:   `no read fixture of "1.1"`,
		},
		"a version the Read cell does not name": {
			change: func(t *testing.T, root string) { plant(t, root, "notes/read-2.0.json", "ok") },
			want:   `reads "2.0", which the Read cell does not name`,
		},
		"an unknown fixture name": {
			change: func(t *testing.T, root string) { plant(t, root, "tags/sample.yaml", "ok") },
			want:   "sample.yaml is not a fixture name",
		},
		"an unknown refusal case": {
			change: func(t *testing.T, root string) { plant(t, root, "tags/refuse-colour-red.yaml", "x") },
			want:   "refuse-colour-red.yaml is not a fixture name",
		},
		"a kind-named row with no unknown kind": {
			change: func(t *testing.T, root string) { remove(t, root, "marks/refuse-kind-v1alpha9.json") },
			want:   "Marks: no refuse- fixture",
		},
		"an unversioned row with no unknown key": {
			change: func(t *testing.T, root string) { remove(t, root, "tags/refuse-key-colour.yaml") },
			want:   "Tags: no refuse- fixture",
		},
		"a refuse- fixture the reader reads": {
			change: func(t *testing.T, root string) { plant(t, root, "notes/refuse-major-2.0.json", "ok") },
			want:   "refuse-major-2.0.json is read, and its reader must refuse it",
		},
		"a read- fixture the reader refuses": {
			change: func(t *testing.T, root string) { plant(t, root, "marks/read-v1alpha2.json", "broken") },
			want:   "read-v1alpha2.json is refused",
		},
		"a refusal that does not name what it refuses": {
			change: func(t *testing.T, root string) { plant(t, root, "tags/refuse-key-colour.yaml", "a member") },
			want:   `does not name "colour"`,
		},
		"a refusal that is not the sentinel the format names": {
			reg: func(r map[string]format) {
				r["Tags"] = format{read: plantedReader, names: map[string]error{"key": errors.New("other")}}
			},
			want: `does not name "colour"`,
		},
		"a nameless refusal of a fixture that is no read- fixture's twin": {
			reg: func(r map[string]format) {
				r["Marks"] = format{read: plantedReader, names: map[string]error{"kind": errPlanted}, twin: true}
			},
			want: `refuse-kind-v1alpha9.json is no read- fixture with only "v1alpha9" changed`,
		},
		"a fixture directory of no row": {
			change: func(t *testing.T, root string) { plant(t, root, "gone/read-1.0.json", "ok") },
			want:   "testdata/formats/gone is the fixtures of no row",
		},
		"the fixtures of a write-only row": {
			change: func(t *testing.T, root string) { plant(t, root, "report/read-v1alpha1.json", "ok") },
			want:   "testdata/formats/report is the fixtures of no row",
		},
		"a write-only row the page reads": {
			reg:  func(r map[string]format) { r["Notes"] = format{writeOnly: "nothing reads it"} },
			want: `Notes: read "`,
		},
		"a gap of a stable row": {
			page: func(p string) string {
				return strings.Replace(p, "| `1.x` | `experimental` |", "| `1.x` | `stable` |", 1)
			},
			reg:  func(r map[string]format) { r["Notes"] = format{gap: "none yet", gapRead: "`1.x`"} },
			want: `Notes: stable, and its gap "none yet"`,
		},
		"a gap the Read cell has moved past": {
			page: func(p string) string { return strings.Replace(p, "| `1.x` |", "| `1.x`, `2.x` |", 1) },
			reg:  func(r map[string]format) { r["Notes"] = format{gap: "none yet", gapRead: "`1.x`"} },
			want: `its gap "none yet" was stated for`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			page, reg, root := plantedPage, plantedRegistry(), plantedTree(t)
			if c.page != nil {
				page = c.page(page)
			}
			if c.reg != nil {
				c.reg(reg)
			}
			if c.change != nil {
				c.change(t, root)
			}
			problems := check(t, page, reg, root)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Errorf("no problem says %q; got %v", c.want, problems)
			}
		})
	}
}

func remove(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, fixturesDir, rel)); err != nil {
		t.Fatal(err)
	}
}

// The page's cells read as the fixture names spell them.
func TestAReadCellPlansItsFixtures(t *testing.T) {
	cases := []struct {
		read, written string
		class         string
		want          []string
	}{
		{"`1.x`", "`1.0`, `1.1`", classNumbered, []string{"1.0", "1.1"}},
		{"`0.x`", "—", classNumbered, []string{"0.0"}},
		{"`2.0`, `3.0`", "`3.0`", classNumbered, []string{"2.0", "3.0"}},
		{"`reaction-lift/v1alpha2`, `reaction-lift/v1alpha3`", "—", classKind, []string{"v1alpha2", "v1alpha3"}},
		{"`v1alpha1`", "`v1alpha1`", classKind, []string{"v1alpha1"}},
		{"`json-lines` under the mapping", "—", classNamed, []string{"json-lines"}},
		{unversioned, unversioned, classUnversioned, []string{""}},
		{nothingReads, "`3`", classWriteOnly, nil},
	}
	for _, c := range cases {
		page := versionsHeader + "\n| --- |\n| F (`v`) | `o` | " + c.written + " | " + c.read + " | `experimental` | [x](x.md) |\n"
		rows, err := pageRows(page)
		if err != nil {
			t.Fatal(err)
		}
		if p := planOf(rows[0]); p.class != c.class || !slices.Equal(p.want, c.want) {
			t.Errorf("read %s, written %s: planned %s %q, want %s %q", c.read, c.written, p.class, p.want, c.class, c.want)
		}
	}
	if p := planOf(formatRow{read: "`1.x`", readValues: []string{"1.x"}}); !p.allows("1.7") || p.allows("2.0") || p.allows("1.7.1") {
		t.Errorf("an any-minor row allows %v", p)
	}
}

// A fixture's name says what it is; anything else is no fixture.
func TestAFixtureNameReadsAsItsParts(t *testing.T) {
	for name, want := range map[string]fixture{
		"read.yaml":                 {file: "read.yaml", read: true, tokens: []string{""}},
		"read-1.0.jsonl":            {file: "read-1.0.jsonl", read: true, tokens: []string{"1.0"}},
		"read-1.41.0+1.11.1":        {file: "read-1.41.0+1.11.1", read: true, tokens: []string{"1.41.0", "1.11.1"}},
		"refuse-major-2.0.json":     {file: "refuse-major-2.0.json", refusal: "major", names: "2.0"},
		"refuse-key-api-token.yaml": {file: "refuse-key-api-token.yaml", refusal: "key", names: "api-token"},
	} {
		got, ok := parseFixture(name, name == "read-1.41.0+1.11.1")
		if !ok || got.file != want.file || got.read != want.read || !slices.Equal(got.tokens, want.tokens) || got.refusal != want.refusal || got.names != want.names {
			t.Errorf("%s: read as %+v, %t; want %+v", name, got, ok, want)
		}
	}
	for _, name := range []string{"README.md", "read-.json", "refuse-major.json", "refuse-other-x.json", "notes", "read-1.0+.json"} {
		if f, ok := parseFixture(name, false); ok {
			t.Errorf("%s: read as %+v, want no fixture", name, f)
		}
	}
}
