package docscheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"unicode"
	"unicode/utf8"
)

// runnerLanguage is what a runner of one language is held to: the tree it
// sits in, one whose suites make quality runs and whose runner fails on a
// required test it did not run, and its line comment, outside which a text
// runner names its suite. A Go runner may sit anywhere go test reaches and
// is read as Go.
type runnerLanguage struct{ name, tree, comment string }

// runnerLanguages names each language a runner may be written in by its
// file's extension; a runner of any other extension is refused, since the
// gate could not count its language.
var runnerLanguages = map[string]runnerLanguage{
	".go": {name: "Go"},
	".ts": {name: "TypeScript", tree: "clients/typescript/test/", comment: "//"},
	".py": {name: "Python", tree: "clients/python/tests/", comment: "#"},
}

// runnerProblems refuses a runner that is absent, of a language the gate
// does not know, or that runnerProblem refuses, and a published port whose
// runners are not of two languages.
func runnerProblems(fsys fs.FS, p processPort) []string {
	var problems []string
	languages := map[string]bool{}
	for _, rel := range p.runners {
		lang, known := runnerLanguages[path.Ext(rel)]
		src, err := fs.ReadFile(fsys, rel)
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("port %s: runner %s is absent: %v", p.name, rel, err))
		case !known:
			problems = append(problems, fmt.Sprintf("port %s: runner %s is of no language the gate knows", p.name, rel))
		default:
			if problem := runnerProblem(rel, src, lang, p.dir); problem != "" {
				problems = append(problems, fmt.Sprintf("port %s: %s", p.name, problem))
				continue
			}
			languages[lang.name] = true
		}
	}
	if p.published == "yes" && len(languages) < 2 {
		problems = append(problems, fmt.Sprintf("port %s is published with runners in %d language(s), want two at least", p.name, len(languages)))
	}
	return problems
}

// runnerProblem says why a runner would not run its suite, or returns "": it
// sits outside its language's tree, or does not name the suite's directory
// where code reads it rather than in a comment.
func runnerProblem(rel string, src []byte, lang runnerLanguage, dir string) string {
	switch {
	case lang.tree != "" && !strings.HasPrefix(rel, lang.tree):
		return fmt.Sprintf("runner %s sits outside %s, the tree whose %s tests make quality runs", rel, lang.tree, lang.name)
	case lang.tree == "":
		return goRunnerProblem(rel, src, dir)
	case !quotedInCode(src, dir+"/", lang.comment):
		return fmt.Sprintf("runner %s does not name its suite %s in a quoted string outside a comment", rel, dir)
	}
	return ""
}

// goRunnerProblem refuses a Go runner that does not parse, holds no test
// function go test would run, or names the suite's directory in no string
// literal.
func goRunnerProblem(rel string, src []byte, dir string) string {
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	switch {
	case err != nil:
		return fmt.Sprintf("runner %s does not parse as Go: %v", rel, err)
	case !holdsTestFunc(file):
		return fmt.Sprintf("runner %s holds no top-level func TestXxx(t *testing.T)", rel)
	case !literalNames(file, dir+"/"):
		return fmt.Sprintf("runner %s does not name its suite %s in a string literal", rel, dir)
	}
	return ""
}

// holdsTestFunc reports a top-level function go test runs as a test: named
// Test and then nothing or a rune that is not lower case, taking one
// *testing.T and returning nothing.
func holdsTestFunc(file *ast.File) bool {
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Type.Results != nil || !goTestName(fd.Name.Name) {
			continue
		}
		if params := fd.Type.Params.List; len(params) == 1 && len(params[0].Names) <= 1 && testingT(params[0].Type) {
			return true
		}
	}
	return false
}

func goTestName(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	if !ok || rest == "" {
		return ok
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return !unicode.IsLower(r)
}

func testingT(expr ast.Expr) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "testing" && sel.Sel.Name == "T"
}

// literalNames reports a string literal of file whose value holds want.
func literalNames(file *ast.File, want string) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if v, err := strconv.Unquote(lit.Value); err == nil && strings.Contains(v, want) {
				found = true
			}
		}
		return !found
	})
	return found
}

// quotedInCode reports a line of src that holds want inside a quoted string
// before any comment: a line comment, or a line that opens or continues a
// block comment.
func quotedInCode(src []byte, want, comment string) bool {
	for _, line := range strings.Split(string(src), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		for _, quoted := range quotedStrings(trimmed, comment) {
			if strings.Contains(quoted, want) {
				return true
			}
		}
	}
	return false
}

// quotedStrings returns the strings line quotes in ', " or ` before its
// line comment begins outside a string.
func quotedStrings(line, comment string) []string {
	var out []string
	var quote byte
	start := 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == 0 && strings.HasPrefix(line[i:], comment):
			return out
		case quote == 0 && (c == '\'' || c == '"' || c == '`'):
			quote, start = c, i+1
		case quote != 0 && c == '\\':
			i++
		case quote != 0 && c == quote:
			out, quote = append(out, line[start:i]), 0
		}
	}
	return out
}

// goRunnerNaming is the smallest Go runner the gate accepts: a test
// function and the suite's path in a string literal.
func goRunnerNaming(suite string) string {
	return "package planted\n\nimport \"testing\"\n\nconst suite = " + strconv.Quote(suite) + "\n\nfunc TestSuite(t *testing.T) { t.Log(suite) }\n"
}

// TestRunnerProblemsRefuseEachPlantedRunner adds one runner per case to the
// unpublished sensor line of a staged copy, or replaces its Go runner, and
// requires exactly one problem holding the words of its reason; a plant with
// no reason is a runner the gate accepts.
func TestRunnerProblemsRefuseEachPlantedRunner(t *testing.T) {
	const (
		goRunner = "internal/ingest/obsrecords/conformance_test.go"
		suiteTS  = "'../../../testdata/ports/sensor/cases.json'"
		testFunc = "\n\nimport \"testing\"\n\nfunc TestSuite(t *testing.T) {}\n"
	)
	clean := stageProcessPorts(t)
	sensorLine := strings.Join(readProcessPorts(clean[processPortsFile].Data)[0].fields, " ")
	for name, c := range map[string]struct {
		rel, content, want string
	}{
		"a Go runner that is a comment":                    {goRunner, "package obsrecords_test\n\n// testdata/ports/sensor/\n", "holds no top-level func TestXxx"},
		"a Go runner naming the suite in a comment":        {goRunner, "package obsrecords_test" + testFunc + "// \"testdata/ports/sensor/cases.json\"\n", "in a string literal"},
		"a Go runner with no test function":                {goRunner, "package obsrecords_test\n\nconst suite = \"../../../testdata/ports/sensor/cases.json\"\n", "holds no top-level func TestXxx"},
		"a Go test function of a benchmark":                {goRunner, strings.Replace(goRunnerNaming("testdata/ports/sensor/cases.json"), "t *testing.T", "t *testing.B", 1), "holds no top-level func TestXxx"},
		"a Go function go test does not run":               {goRunner, strings.Replace(goRunnerNaming("testdata/ports/sensor/cases.json"), "TestSuite", "Testsuite", 1), "holds no top-level func TestXxx"},
		"a Go runner that does not parse":                  {goRunner, "package obsrecords_test\n\nfunc TestSuite(t *testing.T) {\n", "does not parse as Go"},
		"a TypeScript runner outside its tree":             {"clients/typescript/src/sensor.ts", "const cases = " + suiteTS + ";\n", "sits outside clients/typescript/test/"},
		"a TypeScript runner naming it in a line comment":  {"clients/typescript/test/sensor.test.ts", "// const cases = " + suiteTS + ";\n", "in a quoted string outside a comment"},
		"a TypeScript runner naming it after code":         {"clients/typescript/test/sensor.test.ts", "run(); // " + suiteTS + "\n", "in a quoted string outside a comment"},
		"a TypeScript runner naming it in a block comment": {"clients/typescript/test/sensor.test.ts", "/**\n * " + suiteTS + "\n */\n", "in a quoted string outside a comment"},
		"a Python runner outside its tree":                 {"clients/python/src/sensor.py", "CASES = " + suiteTS + "\n", "sits outside clients/python/tests/"},
		"a Python runner naming it in a comment":           {"clients/python/tests/test_sensor.py", "# CASES = " + suiteTS + "\n", "in a quoted string outside a comment"},
		"control: a Go runner":                             {goRunner, goRunnerNaming("../../../testdata/ports/sensor/cases.json"), ""},
		"control: a TypeScript runner":                     {"clients/typescript/test/sensor.test.ts", "const cases = new URL(" + suiteTS + ", import.meta.url); // the suite\n", ""},
		"control: a Python runner":                         {"clients/python/tests/test_sensor.py", "CASES = ROOT / \"testdata/ports/sensor/cases.json\"  # the suite\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			stage := cloneStage(clean)
			if c.rel != goRunner {
				replaceIn(t, stage, processPortsFile, sensorLine, sensorLine+" "+c.rel)
			}
			stage[c.rel] = &fstest.MapFile{Data: []byte(c.content)}
			problems := processPortProblems(stage)
			switch {
			case c.want == "" && len(problems) != 0:
				t.Errorf("problems %q, want none", problems)
			case c.want != "" && (len(problems) != 1 || !strings.Contains(problems[0], c.want)):
				t.Errorf("problems %q, want exactly one holding %q", problems, c.want)
			}
		})
	}
}
