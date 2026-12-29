package docscheck

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"
)

// maxConstDepth bounds how far one constant is followed into others, so a
// planted cycle is an error and not a hang.
const maxConstDepth = 16

// maxConstShift bounds a shift count: no size a page states needs more, and
// an unbounded one is a number of any length.
const maxConstShift = 62

var timeUnits = map[string]time.Duration{
	"Nanosecond": time.Nanosecond, "Microsecond": time.Microsecond, "Millisecond": time.Millisecond,
	"Second": time.Second, "Minute": time.Minute, "Hour": time.Hour,
}

// constValue is a constant's value; for a duration, in nanoseconds.
type constValue struct {
	n        constant.Value
	duration bool
}

// goConsts evaluates constants from the source of the module in fsys. What
// it cannot read is an error that names it.
type goConsts struct {
	fsys   fs.FS
	module string
}

// value evaluates what at names:
//
//	<file>.go#<Name>          a package-level constant
//	<file>.go#<name>.<field>  a field set by name, in a package-level variable's
//	                          composite literal or once in a function's body
//	<file>.go#<func>(<key>)   the default beside key in the one call of func with it
//	<file>.ts#<NAME>          an exported integer constant of a client
//	<glob>.json#<path>        the integer every matching file holds at a dotted path
//	len(<glob>)               how many files match
func (g goConsts) value(at string) (constValue, error) {
	if glob, ok := strings.CutPrefix(at, "len("); ok {
		return g.countOf(strings.TrimSuffix(glob, ")"))
	}
	file, name, ok := strings.Cut(at, "#")
	if !ok || name == "" {
		return constValue{}, fmt.Errorf("%q is not <file>#<Name>", at)
	}
	switch path.Ext(file) {
	case ".ts":
		return g.exportedInteger(file, name)
	case ".json":
		return g.jsonMember(file, name)
	}
	return g.goValue(file, name)
}

func (g goConsts) goValue(file, name string) (constValue, error) {
	f, err := g.parse(file)
	if err != nil {
		return constValue{}, err
	}
	if fn, key, ok := strings.Cut(strings.TrimSuffix(name, ")"), "("); ok {
		return defaultBeside(file, f, fn, key)
	}
	if name, field, ok := strings.Cut(name, "."); ok {
		e, err := fieldOf(f, name, field)
		if err != nil {
			return constValue{}, fmt.Errorf("%s: %w", file, err)
		}
		return g.eval(file, f, e, 0)
	}
	spec, i := declared(f, token.CONST, name)
	if spec == nil {
		return constValue{}, fmt.Errorf("%s declares no constant %s", file, name)
	}
	return g.declaredValue(file, f, spec, i, 0)
}

func (g goConsts) parse(file string) (*ast.File, error) {
	src, err := fs.ReadFile(g.fsys, file)
	if err != nil {
		return nil, err
	}
	return parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
}

// declared finds name among the file's package-level declarations of tok,
// and its place among its spec's names.
func declared(f *ast.File, tok token.Token, name string) (*ast.ValueSpec, int) {
	for _, decl := range f.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != tok {
			continue
		}
		for _, spec := range d.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, n := range vs.Names {
				if n.Name == name {
					return vs, i
				}
			}
		}
	}
	return nil, 0
}

func (g goConsts) declaredValue(file string, f *ast.File, spec *ast.ValueSpec, i, depth int) (constValue, error) {
	if i >= len(spec.Values) {
		return constValue{}, fmt.Errorf("%s: %s has no expression of its own", file, spec.Names[i].Name)
	}
	v, err := g.eval(file, f, spec.Values[i], depth)
	if sel, ok := spec.Type.(*ast.SelectorExpr); ok && err == nil {
		v.duration = v.duration || importedAs(f, sel) == "time" && sel.Sel.Name == "Duration"
	}
	return v, err
}

func (g goConsts) eval(file string, f *ast.File, e ast.Expr, depth int) (constValue, error) {
	unread := fmt.Errorf("%s: cannot read the expression %s", file, types.ExprString(e))
	if depth > maxConstDepth {
		return constValue{}, unread
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return g.eval(file, f, e.X, depth+1)
	case *ast.BasicLit:
		if e.Kind == token.INT {
			return constValue{n: constant.MakeFromLiteral(e.Value, token.INT, 0)}, nil
		}
	case *ast.BinaryExpr:
		return g.binary(file, f, e, depth, unread)
	case *ast.Ident:
		return g.inPackage(path.Dir(file), e.Name, depth, unread)
	case *ast.SelectorExpr:
		from := importedAs(f, e)
		if unit, ok := timeUnits[e.Sel.Name]; ok && from == "time" {
			return constValue{n: constant.MakeInt64(int64(unit)), duration: true}, nil
		}
		if dir, ok := strings.CutPrefix(from, g.module+"/"); ok {
			return g.inPackage(dir, e.Sel.Name, depth, unread)
		}
	}
	return constValue{}, unread
}

func (g goConsts) binary(file string, f *ast.File, e *ast.BinaryExpr, depth int, unread error) (constValue, error) {
	if e.Op != token.MUL && e.Op != token.SHL {
		return constValue{}, unread
	}
	x, err := g.eval(file, f, e.X, depth+1)
	if err != nil {
		return constValue{}, err
	}
	y, err := g.eval(file, f, e.Y, depth+1)
	if err != nil {
		return constValue{}, err
	}
	if e.Op == token.MUL {
		return constValue{n: constant.BinaryOp(x.n, token.MUL, y.n), duration: x.duration || y.duration}, nil
	}
	count, exact := constant.Uint64Val(y.n)
	if !exact || count > maxConstShift {
		return constValue{}, unread
	}
	return constValue{n: constant.Shift(x.n, token.SHL, uint(count)), duration: x.duration}, nil
}

// inPackage evaluates the constant name of the package in dir. One that two
// files declare, as platform files may, has no single value here.
func (g goConsts) inPackage(dir, name string, depth int, unread error) (constValue, error) {
	entries, err := fs.ReadDir(g.fsys, dir)
	if err != nil {
		return constValue{}, errors.Join(unread, err)
	}
	var v constValue
	found := ""
	for _, entry := range entries {
		file := path.Join(dir, entry.Name())
		if entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := g.parse(file)
		if err != nil {
			return constValue{}, errors.Join(unread, err)
		}
		spec, i := declared(f, token.CONST, name)
		if spec == nil {
			continue
		}
		if found != "" {
			return constValue{}, fmt.Errorf("%w: %s and %s both declare %s", unread, found, file, name)
		}
		if v, err = g.declaredValue(file, f, spec, i, depth+1); err != nil {
			return constValue{}, err
		}
		found = file
	}
	if found == "" {
		return constValue{}, fmt.Errorf("%w: %s declares no constant %s", unread, dir, name)
	}
	return v, nil
}

// importedAs is the path of the import a selector's left side names, or ""
// when it names none.
func importedAs(f *ast.File, sel *ast.SelectorExpr) string {
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == x.Name {
			return p
		}
	}
	return ""
}

// evalTree declares a constant of each shape the evaluator tells apart.
var evalTree = plantedFS{files: map[string]string{
	"a/a.go": `package a

import (
	"math"
	clock "time"

	"example.com/fx/b"
	"example.com/elsewhere/c"
)

const (
	Plain     = 8_192
	Shifted   = 64 << 10
	Grouped   = (2 << 20)
	Week      = 7 * 24 * clock.Hour
	Typed     clock.Duration = 5
	Alias     = b.Chained
	Beside    = besideIt
	Difference = 64<<10 - 1
	Converted = int64(5)
	Fraction  = 1.5
	Foreign   = c.Max
	Library   = math.MaxInt8
	Unknown   = nowhere
	Cycle     = cycle
	cycle     = Cycle
	TooFar    = 1 << 4096
	Twice     = perPlatform
	first     = 1 << iota
	Repeated
)

var Variable = 5

var pace = settings{first: clock.Second, opening: 10 * clock.Second}
`,
	"a/beside.go":      "package a\n\nconst besideIt = 3\n",
	"a/one_linux.go":   "package a\n\nconst perPlatform = 1\n",
	"a/one_windows.go": "package a\n\nconst perPlatform = 2\n",
	"a/a_test.go":      "package a\n\nconst besideIt = 4\n\nconst nowhere = 1\n",
	"b/b.go":           "package b\n\nconst Chained = inner\n\nconst inner = 262144\n",
}}

func TestAConstantIsEvaluatedFromItsSource(t *testing.T) {
	g := goConsts{fsys: evalTree, module: fixtureModule}
	for at, want := range map[string]struct {
		n        int64
		duration bool
	}{
		"a/a.go#Plain":        {8192, false},
		"a/a.go#Shifted":      {65536, false},
		"a/a.go#Grouped":      {2097152, false},
		"a/a.go#Week":         {604800000000000, true},
		"a/a.go#Typed":        {5, true},
		"a/a.go#Alias":        {262144, false},
		"a/a.go#Beside":       {3, false},
		"a/a.go#pace.opening": {10000000000, true},
	} {
		got, err := g.value(at)
		if err != nil {
			t.Errorf("%s: %v", at, err)
			continue
		}
		if n, exact := constant.Int64Val(got.n); !exact || n != want.n || got.duration != want.duration {
			t.Errorf("%s is %v, duration %t; want %d, duration %t", at, got.n, got.duration, want.n, want.duration)
		}
	}
}

func TestAnUnreadableConstantIsAnErrorThatNamesIt(t *testing.T) {
	g := goConsts{fsys: evalTree, module: fixtureModule}
	for at, want := range map[string]string{
		"a/a.go#Difference":   "cannot read the expression 64 << 10 - 1",
		"a/a.go#Converted":    "cannot read the expression int64(5)",
		"a/a.go#Fraction":     "cannot read the expression 1.5",
		"a/a.go#Foreign":      "cannot read the expression c.Max",
		"a/a.go#Library":      "cannot read the expression math.MaxInt8",
		"a/a.go#Unknown":      "a declares no constant nowhere",
		"a/a.go#Cycle":        "cannot read the expression",
		"a/a.go#TooFar":       "cannot read the expression 1 << 4096",
		"a/a.go#Twice":        "a/one_linux.go and a/one_windows.go both declare perPlatform",
		"a/a.go#first":        "declares no constant iota",
		"a/a.go#Repeated":     "Repeated has no expression of its own",
		"a/a.go#Variable":     "a/a.go declares no constant Variable",
		"a/a.go#Gone":         "a/a.go declares no constant Gone",
		"a/a.go#pace.gone":    "pace sets no field gone by name",
		"a/a.go#Variable.x":   "Variable is no composite literal: 5",
		"a/a.go#gone.opening": "no variable with a value of its own and no function is named gone",
		"a/gone.go#Plain":     "a/gone.go",
		"a/a.go":              `"a/a.go" is not <file>#<Name>`,
	} {
		if got, err := g.value(at); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s is %v with error %v; want an error that says %q", at, got.n, err, want)
		}
	}
}

func TestTheWatchersOpeningBoundIsReadFromItsLiteral(t *testing.T) {
	g := goConsts{fsys: repoFS(t), module: moduleOf(t, repoRoot(t))}
	got, err := g.value("adapters/mcp/watch.go#steadyPace.opening")
	if err != nil {
		t.Fatal(err)
	}
	if n, exact := constant.Int64Val(got.n); !exact || time.Duration(n) != 10*time.Second || !got.duration {
		t.Errorf("the opening bound reads as %v, duration %t; want ten seconds", got.n, got.duration)
	}
}
