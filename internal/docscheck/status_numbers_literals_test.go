package docscheck

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fieldOf is the expression a field is set to by name: in the composite
// literal of the package-level variable name, or in the body of the function
// name, which has to set such a field once.
func fieldOf(f *ast.File, name, field string) (ast.Expr, error) {
	spec, i := declared(f, token.VAR, name)
	if spec == nil || i >= len(spec.Values) {
		return fieldInFunc(f, name, field)
	}
	lit, ok := spec.Values[i].(*ast.CompositeLit)
	if !ok {
		return nil, fmt.Errorf("%s is no composite literal: %s", name, types.ExprString(spec.Values[i]))
	}
	for _, e := range lit.Elts {
		if v := setByName(e, field); v != nil {
			return v, nil
		}
	}
	return nil, fmt.Errorf("%s sets no field %s by name", name, field)
}

func fieldInFunc(f *ast.File, name, field string) (ast.Expr, error) {
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != name || fn.Body == nil {
			continue
		}
		var found []ast.Expr
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if v := setByName(n, field); v != nil {
				found = append(found, v)
			}
			return true
		})
		if len(found) != 1 {
			return nil, fmt.Errorf("%s sets a field %s by name %d times, want once", name, field, len(found))
		}
		return found[0], nil
	}
	return nil, fmt.Errorf("no variable with a value of its own and no function is named %s", name)
}

// setByName is the value n sets field to, or nil.
func setByName(n ast.Node, field string) ast.Expr {
	kv, ok := n.(*ast.KeyValueExpr)
	if !ok {
		return nil
	}
	if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != field {
		return nil
	}
	return kv.Value
}

// defaultBeside is the duration written as the second argument of the file's
// one call of fn whose first is key: a configuration key's default.
func defaultBeside(file string, f *ast.File, fn, key string) (constValue, error) {
	var found []*ast.CallExpr
	ast.Inspect(f, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) > 1 {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == fn {
				if first, ok := stringLiteral(call.Args[0]); ok && first == key {
					found = append(found, call)
				}
			}
		}
		return true
	})
	if len(found) != 1 {
		return constValue{}, fmt.Errorf("%s calls %s with %q %d times, want once", file, fn, key, len(found))
	}
	text, ok := stringLiteral(found[0].Args[1])
	d, err := time.ParseDuration(text)
	if !ok || err != nil {
		return constValue{}, fmt.Errorf("%s: the default of %q is no duration: %s", file, key, types.ExprString(found[0].Args[1]))
	}
	return constValue{n: constant.MakeInt64(int64(d)), duration: true}, nil
}

// integerExport is all of a TypeScript constant this package reads: a decimal
// literal on a line of its own.
var integerExport = regexp.MustCompile(`^export const [A-Za-z0-9_]+ = ([0-9]+);$`)

// exportedInteger reads `export const NAME = <integer>;`. A name that ends in
// _SECONDS holds a duration, since the language has no type that says so.
func (g goConsts) exportedInteger(file, name string) (constValue, error) {
	src, err := fs.ReadFile(g.fsys, file)
	if err != nil {
		return constValue{}, err
	}
	declares := regexp.MustCompile(`(?m)^export const ` + regexp.QuoteMeta(name) + `\b.*$`)
	lines := declares.FindAllString(string(src), -1)
	if len(lines) != 1 {
		return constValue{}, fmt.Errorf("%s exports the constant %s %d times, want once", file, name, len(lines))
	}
	m := integerExport.FindStringSubmatch(lines[0])
	if m == nil {
		return constValue{}, fmt.Errorf("%s: cannot read the declaration %s", file, lines[0])
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return constValue{}, fmt.Errorf("%s: %s: %w", file, name, err)
	}
	v := constValue{n: constant.MakeInt64(n)}
	if strings.HasSuffix(name, "_SECONDS") {
		v = constValue{n: constant.BinaryOp(v.n, token.MUL, constant.MakeInt64(int64(time.Second))), duration: true}
	}
	return v, nil
}

var literalTree = plantedFS{files: map[string]string{
	"a/new.go": `package a

import "time"

const wait = 2 * time.Second

func New(n int) *transport {
	if n > 1 {
		return &transport{Twice: 1}
	}
	return &transport{Idle: 90 * time.Second, Wait: wait, Given: n + 1, Twice: 2, dialer: dialer{Inner: 7}}
}

func (transport) Method() { _ = dialer{Inner: 8} }
`,
	"a/fields.go": `package a

var fields = []field{
	durationField("list.refresh", "5m", get),
	durationField("list.twice", "1s", get),
	durationField("list.twice", "2s", get),
	durationField("list.words", "often", get),
	durationField("list.named", period, get),
	stringField("list.other", "7m", get),
}
`,
	"c/webhook.ts": `// export const COMMENTED = 1;
export const WINDOW_SECONDS = 300;
export const MIN_BYTES = 32;
export const SHIFTED = 4 << 20;
export const NAMED = MIN_BYTES;
export const GROUPED = 1_000;
export const BIG = 5n;
export const TYPED: number = 5;
export const TRAILED = 5; // five
export const HUGE = 99999999999999999999;
export const TWICE = 1;
export const TWICE = 2;
const PRIVATE = 9;
`,
}}

func TestANumberWithNoGoConstantIsReadWhereItIsWritten(t *testing.T) {
	g := goConsts{fsys: literalTree, module: fixtureModule}
	for at, want := range map[string]struct {
		n        int64
		duration bool
	}{
		"a/new.go#New.Idle":                       {90000000000, true},
		"a/new.go#New.Wait":                       {2000000000, true},
		"a/new.go#New.Inner":                      {7, false},
		"a/fields.go#durationField(list.refresh)": {300000000000, true},
		"c/webhook.ts#WINDOW_SECONDS":             {300000000000, true},
		"c/webhook.ts#MIN_BYTES":                  {32, false},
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

func TestANumberWrittenAnotherWayIsAnErrorThatNamesIt(t *testing.T) {
	g := goConsts{fsys: literalTree, module: fixtureModule}
	for at, want := range map[string]string{
		"a/new.go#New.Given":                    "cannot read the expression n + 1",
		"a/new.go#New.Twice":                    "New sets a field Twice by name 2 times, want once",
		"a/new.go#New.Gone":                     "New sets a field Gone by name 0 times, want once",
		"a/new.go#Method.Inner":                 "no function is named Method",
		"a/fields.go#durationField(list.gone)":  `a/fields.go calls durationField with "list.gone" 0 times, want once`,
		"a/fields.go#durationField(list.other)": `with "list.other" 0 times, want once`,
		"a/fields.go#durationField(list.twice)": `with "list.twice" 2 times, want once`,
		"a/fields.go#durationField(list.words)": `the default of "list.words" is no duration: "often"`,
		"a/fields.go#durationField(list.named)": `the default of "list.named" is no duration: period`,
		"c/webhook.ts#GONE":                     "exports the constant GONE 0 times, want once",
		"c/webhook.ts#COMMENTED":                "exports the constant COMMENTED 0 times, want once",
		"c/webhook.ts#PRIVATE":                  "exports the constant PRIVATE 0 times, want once",
		"c/webhook.ts#MIN":                      "exports the constant MIN 0 times, want once",
		"c/webhook.ts#TWICE":                    "exports the constant TWICE 2 times, want once",
		"c/webhook.ts#SHIFTED":                  "cannot read the declaration export const SHIFTED = 4 << 20;",
		"c/webhook.ts#NAMED":                    "cannot read the declaration export const NAMED = MIN_BYTES;",
		"c/webhook.ts#GROUPED":                  "cannot read the declaration",
		"c/webhook.ts#BIG":                      "cannot read the declaration",
		"c/webhook.ts#TYPED":                    "cannot read the declaration",
		"c/webhook.ts#TRAILED":                  "cannot read the declaration",
		"c/webhook.ts#HUGE":                     "value out of range",
		"c/gone.ts#MIN_BYTES":                   "c/gone.ts",
	} {
		if got, err := g.value(at); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s is %v with error %v; want an error that says %q", at, got.n, err, want)
		}
	}
}
