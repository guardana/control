package formatseeds

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/guardana/control/internal/brand"
)

// untargeted names, for each format no fuzz target reads, the reader that has
// none: its package's directory, then the function. An entry whose reader a
// target comes to call is refused, so the format is seeded then.
var untargeted = map[string]string{
	"approvals-directory":   "internal/approvals.readMarker",
	"checkpoint-export":     "internal/checkpointfile.ReadExport",
	"checkpoint-key-file":   "internal/checkpointkey.ParseSeed",
	"coverage-lines":        "internal/coverage.ReadJSONLines",
	"detector-descriptor":   "internal/detector.ReadDescriptor",
	"finding-review":        "internal/reviewlog/review.ParseLine",
	"incident-package":      "internal/incident.Read",
	"incident-preset":       "internal/incident.ReadPreset",
	"notifier":              "internal/notify.ReadNotice",
	"policy-test-case":      "cmd/" + brand.CLI + ".readCase",
	"procedure-test-cases":  "cmd/" + brand.CLI + ".readCasesFile",
	"public-key-line":       "internal/policykey.ParsePublic",
	"signed-pause-envelope": "internal/pause.decodeFile",
}

// Every format with fixtures seeds a fuzz target, or names the reader that
// has no target.
func TestEveryFormatSeedsATargetOrSaysWhyNot(t *testing.T) {
	slugs, err := formats(fixtures(t))
	if err != nil {
		t.Fatal(err)
	}
	src, err := parseTree(os.DirFS(repoRoot(t)), "adapters", "cmd", "internal", "pkg")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems(slugs, src, untargeted) {
		t.Error(p)
	}
}

// A package of two readers whose one target, in the file named, reads notes
// through a helper; seeding is the loop a case puts in the target.
func plantedSource(file, seeding string) fstest.MapFS {
	return fstest.MapFS{
		"internal/p/read.go": {Data: []byte("package p\n\nfunc readNote(raw []byte) {}\nfunc readMark(raw []byte) {}\n")},
		"internal/p/" + file: {Data: []byte("package p\n\nfunc FuzzNotes(f *testing.F) {\n" + seeding + "\n\tf.Fuzz(holds)\n}\n" +
			"func holds(t *testing.T, raw []byte) { readNote(raw) }\n")},
	}
}

const seededNotes = `for _, b := range formatseeds.Files(f, "notes", "*.json") { f.Add(b) }`

// Each case is one way a format would go unseeded unseen; the base is seeded.
func TestTheInventoryRefusesAFormatLeftOut(t *testing.T) {
	marks := map[string]string{"marks": "internal/p.readMark"}
	for name, c := range map[string]struct {
		seeding string
		file    string
		without map[string]string
		want    string
	}{
		"the base":                   {seededNotes, "", marks, ""},
		"payloads added in a branch": {`for _, b := range formatseeds.Payloads(f, "notes") { if len(b) > 0 { f.Add(b, true) } }`, "", marks, ""},
		"no reader named":            {seededNotes, "", nil, "marks: no fuzz target ranges over its fixtures"},
		"no loop":                    {"", "", marks, "notes: no fuzz target ranges over its fixtures"},
		"a loop that adds nothing":   {`for _, b := range formatseeds.Files(f, "notes") { _ = b }`, "", marks, "notes: no fuzz target"},
		"a loop in a comment":        {"// " + seededNotes, "", marks, "notes: no fuzz target"},
		"a slug that is no literal":  {`for _, b := range formatseeds.Files(f, notes) { f.Add(b) }`, "", marks, "notes: no fuzz target"},
		"another package's Files":    {`for _, b := range other.Files(f, "notes") { f.Add(b) }`, "", marks, "notes: no fuzz target"},
		"a file go test leaves out":  {seededNotes, "fuzz.go", marks, "notes: no fuzz target"},
		"a reader a target calls":    {"", "", map[string]string{"marks": "internal/p.readMark", "notes": "internal/p.readNote"}, "notes: internal/p.FuzzNotes calls internal/p.readNote"},
		"a reader that is gone":      {seededNotes, "", map[string]string{"marks": "internal/p.readMarks"}, "marks: internal/p.readMarks is not declared"},
		"a reader named beside":      {seededNotes, "", map[string]string{"marks": "internal/p.readMark", "notes": "internal/p.readMark"}, "notes: internal/p.readMark is named as having no target"},
		"a reader of no format":      {seededNotes, "", map[string]string{"marks": "internal/p.readMark", "tags": "internal/p.readMark"}, "tags: internal/p.readMark is named for a format with no fixtures"},
		"a reader with no package":   {seededNotes, "", map[string]string{"marks": "readMark"}, `marks: "readMark" names no function`},
	} {
		file := c.file
		if file == "" {
			file = "fuzz_test.go"
		}
		src, err := parseTree(plantedSource(file, c.seeding), "internal")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := problems([]string{"marks", "notes"}, src, c.without)
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: refused by %q", name, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: problems %q, want one saying %q", name, got, c.want)
		}
	}
}

// A test's loop, and a target's helper, seed nothing by their own word.
func TestOnlyATargetSeeds(t *testing.T) {
	for _, head := range []string{"func TestNotes(f *testing.T)", "func seedNotes(f *testing.F)", "func (n note) FuzzNotes(f *testing.F)"} {
		src, err := parseTree(fstest.MapFS{"internal/p/p_test.go": {Data: []byte("package p\n\n" + head + " {\n" + seededNotes + "\n}\n")}}, "internal")
		if err != nil || len(src.seeded) != 0 {
			t.Errorf("%s: seeds %v, %v; want none", head, src.seeded, err)
		}
	}
}

func TestATreeThatCannotBeReadIsNoPass(t *testing.T) {
	if _, err := parseTree(fstest.MapFS{"internal/p/p_test.go": {Data: []byte("package")}}, "internal"); err == nil {
		t.Error("a file that does not parse was passed over")
	}
	if _, err := parseTree(fstest.MapFS{}, "internal"); err == nil {
		t.Error("a missing directory was passed over")
	}
	if got, err := formats(fstest.MapFS{"README.md": {}}); err == nil {
		t.Errorf("a tree of no format gave %q", got)
	}
}

// formats names the directories of the fixture tree.
func formats(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no format has fixtures")
	}
	return out, nil
}

// source is what a tree declares: by directory, the functions of its test
// files and the names of every function, and the targets each slug seeds.
type source struct {
	tests    map[string]map[string][]*ast.FuncDecl
	declared map[string]bool
	seeded   map[string][]string
}

// parseTree reads the Go files under dirs of fsys, test files among them. A
// file that does not parse is an error: a target in it would go unseen.
func parseTree(fsys fs.FS, dirs ...string) (source, error) {
	src := source{tests: map[string]map[string][]*ast.FuncDecl{}, declared: map[string]bool{}, seeded: map[string][]string{}}
	for _, dir := range dirs {
		err := fs.WalkDir(fsys, dir, func(name string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && d.Name() == "testdata":
				return fs.SkipDir
			case d.IsDir() || path.Ext(name) != ".go":
				return nil
			}
			raw, err := fs.ReadFile(fsys, name)
			if err != nil {
				return err
			}
			return src.add(name, raw)
		})
		if err != nil {
			return source{}, err
		}
	}
	return src, nil
}

func (s source) add(name string, raw []byte) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, bytes.NewReader(raw), parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	dir := path.Dir(name)
	if s.tests[dir] == nil {
		s.tests[dir] = map[string][]*ast.FuncDecl{}
	}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if !strings.HasSuffix(name, "_test.go") {
			s.declared[dir+"."+fn.Name.Name] = true
			continue
		}
		s.tests[dir][fn.Name.Name] = append(s.tests[dir][fn.Name.Name], fn)
		for _, slug := range seeds(fn) {
			s.seeded[slug] = append(s.seeded[slug], dir+"."+fn.Name.Name)
		}
	}
	return nil
}

// target is the name of fn's *testing.F, or "" for a function go test does
// not take for a fuzz target.
func target(fn *ast.FuncDecl) string {
	if fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Fuzz") || len(fn.Type.Params.List) != 1 {
		return ""
	}
	if names := fn.Type.Params.List[0].Names; len(names) == 1 {
		return names[0].Name
	}
	return ""
}

// seeds names each slug whose fixtures fn, a fuzz target, ranges over with
// its own Add in the loop.
func seeds(fn *ast.FuncDecl) []string {
	f := target(fn)
	if f == "" {
		return nil
	}
	var out []string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		loop, ok := n.(*ast.RangeStmt)
		if !ok {
			return true
		}
		if slug := fixturesOf(loop.X); slug != "" && adds(loop.Body, f) {
			out = append(out, slug)
		}
		return true
	})
	return out
}

// fixturesOf is the slug x reads the fixtures of when it is a call of Files
// or Payloads with a literal slug, else "".
func fixturesOf(x ast.Expr) string {
	call, ok := x.(*ast.CallExpr)
	if !ok || len(call.Args) < 2 {
		return ""
	}
	from, name := selected(call.Fun)
	if from != "formatseeds" || name != "Files" && name != "Payloads" {
		return ""
	}
	lit, ok := call.Args[1].(*ast.BasicLit)
	if !ok {
		return ""
	}
	slug, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return slug
}

func adds(body *ast.BlockStmt, f string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			from, name := selected(call.Fun)
			found = found || from == f && name == "Add"
		}
		return !found
	})
	return found
}

// selected is the two names of a selector on a plain identifier.
func selected(x ast.Expr) (from, name string) {
	if sel, ok := x.(*ast.SelectorExpr); ok {
		if id, ok := sel.X.(*ast.Ident); ok {
			return id.Name, sel.Sel.Name
		}
	}
	return "", ""
}

// targetCalling is a fuzz target of dir that names reader itself or through
// the helpers of its tests, or "".
func (s source) targetCalling(dir, reader string) string {
	tests := s.tests[dir]
	for _, name := range slices.Sorted(maps.Keys(tests)) {
		if target(tests[name][0]) == "" {
			continue
		}
		seen := map[string]bool{name: true}
		for next := []string{name}; len(next) > 0; {
			fns := tests[next[0]]
			next = next[1:]
			for _, id := range idents(fns) {
				if !seen[id] {
					seen[id] = true
					next = append(next, id)
				}
			}
		}
		if seen[reader] {
			return name
		}
	}
	return ""
}

// idents is every identifier in the bodies of fns.
func idents(fns []*ast.FuncDecl) []string {
	var out []string
	for _, fn := range fns {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				out = append(out, id.Name)
			}
			return true
		})
	}
	return out
}

// problems is what is wrong between the formats with fixtures, the targets
// src seeds and the readers without says have none.
func problems(slugs []string, src source, without map[string]string) []string {
	var out []string
	say := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	for _, slug := range slugs {
		if len(src.seeded[slug]) == 0 && without[slug] == "" {
			say("%s: no fuzz target ranges over its fixtures and adds them, and no reader without a target is named", slug)
		}
	}
	for _, slug := range slices.Sorted(maps.Keys(without)) {
		reader := without[slug]
		cut := strings.LastIndex(reader, ".")
		if cut < 0 {
			say("%s: %q names no function of a package", slug, reader)
			continue
		}
		dir, name := reader[:cut], reader[cut+1:]
		switch {
		case !slices.Contains(slugs, slug):
			say("%s: %s is named for a format with no fixtures", slug, reader)
		case len(src.seeded[slug]) > 0:
			say("%s: %s is named as having no target, and %s is seeded", slug, reader, src.seeded[slug][0])
		case !src.declared[reader]:
			say("%s: %s is not declared", slug, reader)
		default:
			if fuzz := src.targetCalling(dir, name); fuzz != "" {
				say("%s: %s.%s calls %s; seed it", slug, dir, fuzz, reader)
			}
		}
	}
	return out
}
