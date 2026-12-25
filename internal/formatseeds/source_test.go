package formatseeds

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// source is what a tree declares: every function, and by directory the
// functions of its test files, with the seeds its fuzz targets add.
type source struct {
	declared map[string]*ast.FuncDecl
	tests    map[string]map[string][]*ast.FuncDecl
	seeds    []seed
}

// seed is one loop in which target adds the fixtures of slug that patterns
// take, every one when there are none.
type seed struct {
	dir, target, slug string
	patterns          []string
}

// parseTree reads the Go files under dirs of fsys, test files among them. A
// file that does not parse is an error: a target in it would go unseen.
func parseTree(fsys fs.FS, dirs ...string) (*source, error) {
	src := &source{declared: map[string]*ast.FuncDecl{}, tests: map[string]map[string][]*ast.FuncDecl{}}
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
			return nil, err
		}
	}
	return src, nil
}

func (s *source) add(name string, raw []byte) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, raw, parser.SkipObjectResolution)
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
		s.declared[dir+"."+fn.Name.Name] = fn
		if strings.HasSuffix(name, "_test.go") {
			s.tests[dir][fn.Name.Name] = append(s.tests[dir][fn.Name.Name], fn)
			s.seeds = append(s.seeds, seedsOf(dir, fn)...)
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

// seedsOf is the seeds fn adds when it is a fuzz target: the loops over
// fixtures that are statements of its own body, so that no condition stands
// between a fixture and the corpus.
func seedsOf(dir string, fn *ast.FuncDecl) []seed {
	f := target(fn)
	if f == "" {
		return nil
	}
	var out []seed
	for _, stmt := range fn.Body.List {
		loop, ok := stmt.(*ast.RangeStmt)
		if !ok || !adds(loop, f) {
			continue
		}
		if args := fixtureArgs(loop.X); len(args) > 0 {
			out = append(out, seed{dir: dir, target: fn.Name.Name, slug: args[0], patterns: args[1:]})
		}
	}
	return out
}

// fixtureArgs is the slug and the patterns x reads the fixtures of when it is
// a call of Files or Payloads that spells each out, else nil.
func fixtureArgs(x ast.Expr) []string {
	call, ok := x.(*ast.CallExpr)
	if !ok || len(call.Args) < 2 {
		return nil
	}
	from, name := selected(call.Fun)
	if from != "formatseeds" || name != "Files" && name != "Payloads" {
		return nil
	}
	var out []string
	for _, arg := range call.Args[1:] {
		lit, ok := arg.(*ast.BasicLit)
		if !ok {
			return nil
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			return nil
		}
		out = append(out, text)
	}
	return out
}

// adds says whether all loop does with its value is to add it with f, or to
// range over what it holds and add that.
func adds(loop *ast.RangeStmt, f string) bool {
	value, ok := loop.Value.(*ast.Ident)
	if !ok || len(loop.Body.List) != 1 {
		return false
	}
	switch stmt := loop.Body.List[0].(type) {
	case *ast.RangeStmt:
		return names(stmt.X, value.Name) && adds(stmt, f)
	case *ast.ExprStmt:
		call, ok := stmt.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		from, name := selected(call.Fun)
		return from == f && name == "Add" && slices.ContainsFunc(call.Args, func(x ast.Expr) bool { return names(x, value.Name) })
	}
	return false
}

// names says whether name stands anywhere in n.
func names(n ast.Node, name string) bool {
	return slices.Contains(idents(n), name)
}

// idents is every identifier in n.
func idents(n ast.Node) []string {
	var out []string
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			out = append(out, id.Name)
		}
		return true
	})
	return out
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

// seeded says whether a target that calls reader adds file of slug.
func (s *source) seeded(slug, file, reader string) bool {
	return slices.ContainsFunc(s.seeds, func(x seed) bool {
		taken := len(x.patterns) == 0 || slices.ContainsFunc(x.patterns, func(p string) bool { return matches(p, file) })
		return x.slug == slug && taken && s.calls(x.dir, x.target, reader)
	})
}

// targetCalling is a fuzz target that calls reader, or "".
func (s *source) targetCalling(reader string) string {
	dir := reader[:max(strings.LastIndex(reader, "."), 0)]
	for _, name := range slices.Sorted(maps.Keys(s.tests[dir])) {
		if target(s.tests[dir][name][0]) != "" && s.calls(dir, name, reader) {
			return dir + "." + name
		}
	}
	return ""
}

// calls says whether the function name of dir's tests calls reader, a
// function of the same directory, or hands it to a call, itself or through
// the test functions it names.
func (s *source) calls(dir, name, reader string) bool {
	if s.declared[reader] == nil || !strings.HasPrefix(reader, dir+".") {
		return false
	}
	seen := map[string]bool{name: true}
	for next := []string{name}; len(next) > 0; next = next[1:] {
		for _, fn := range s.tests[dir][next[0]] {
			if s.callsItself(fn, dir, reader) {
				return true
			}
			for _, id := range idents(fn.Body) {
				if !seen[id] {
					seen[id] = true
					next = append(next, id)
				}
			}
		}
	}
	return false
}

// callsItself says whether a call in fn's own body is of reader, a function
// of dir, or takes it as an argument.
func (s *source) callsItself(fn *ast.FuncDecl, dir, reader string) bool {
	called := strings.TrimPrefix(reader, dir+".")
	isReader := func(x ast.Expr) bool {
		if id, ok := x.(*ast.Ident); ok {
			return id.Name == called
		}
		from, name := selected(x)
		return name == called && (from == path.Base(dir) || s.declared[reader].Recv != nil)
	}
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			found = found || isReader(call.Fun) || slices.ContainsFunc(call.Args, isReader)
		}
		return !found
	})
	return found
}
