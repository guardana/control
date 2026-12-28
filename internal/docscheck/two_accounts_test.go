package docscheck

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/guardana/control/internal/testreport"
)

const (
	expectedRunsPath  = "scripts/expected-runs.txt"
	expectedSkipsPath = "scripts/expected-skips.txt"
	twoAccountsTag    = "twoaccounts"
	// twoAccountsHelper is the test a tagged binary runs as in its child
	// processes; it skips on its own, so it is never listed.
	twoAccountsHelper = "TestHelperActsAsAnotherAccount"
	needsRootSkip     = "needs root"
)

// twoAccountSources is what the coverage of the "Two accounts" job is judged
// from: the module's path, its test files by repository-relative path, and
// the two lists.
type twoAccountSources struct {
	module string
	files  map[string][]byte
	skips  []byte
	runs   []byte
}

// twoAccountGaps names each top-level test of a file the twoaccounts tag
// brings in, and each test expected-skips.txt skips as needing root, that
// expected-runs.txt leaves out, since the job runs only what the list names;
// each listed test that calls t.Run and has no subtest line, since the job
// fails on a subtest the list does not name; and each list entry that names
// neither, a test no file declares, or a subtest without its test.
func twoAccountGaps(src twoAccountSources) ([]string, error) {
	listed, err := testreport.ParseExpectedRuns(src.runs)
	if err != nil {
		return nil, err
	}
	found, err := testsOfFiles(src.module, src.files)
	if err != nil {
		return nil, err
	}
	root, err := needsRootTests(src.skips)
	if err != nil {
		return nil, err
	}
	return slices.Concat(unlisted(listed, found.tagged, root), withoutSubtests(listed, found.parents), strays(listed, found, root)), nil
}

// unlisted names each test the job has to run that the list leaves out.
func unlisted(listed testreport.ExpectedRuns, tagged map[testreport.Run]string, root []testreport.Run) []string {
	var gaps []string
	for _, r := range sortedRuns(tagged) {
		if r.Test != twoAccountsHelper && !slices.Contains(listed, r) {
			gaps = append(gaps, fmt.Sprintf("%s %s, a test of %s, runs in no job: %s does not name it", r.Package, r.Test, tagged[r], expectedRunsPath))
		}
	}
	for _, r := range root {
		if !slices.Contains(listed, r) {
			gaps = append(gaps, fmt.Sprintf("%s %s, which %s skips as needing root, runs in no job: %s does not name it", r.Package, r.Test, expectedSkipsPath, expectedRunsPath))
		}
	}
	return gaps
}

// withoutSubtests names each listed test that calls t.Run and has no line for
// a subtest. Which subtests it runs is known only at run time, so the job holds
// the lines to them.
func withoutSubtests(listed testreport.ExpectedRuns, parents map[testreport.Run]bool) []string {
	var gaps []string
	for _, r := range listed {
		if parents[r] && !slices.ContainsFunc(listed, func(s testreport.Run) bool { return s != r && s.TopLevel() == r }) {
			gaps = append(gaps, fmt.Sprintf("%s %s calls t.Run, and %s names no subtest of it", r.Package, r.Test, expectedRunsPath))
		}
	}
	return gaps
}

// strays names each list entry that is the helper, names a test no file
// declares, one the job has no reason to run, or a subtest whose test has no
// entry of its own.
func strays(listed testreport.ExpectedRuns, found testInventory, root []testreport.Run) []string {
	var gaps []string
	for _, r := range listed {
		_, isTagged := found.tagged[r]
		switch {
		case r != r.TopLevel():
			if !slices.Contains(listed, r.TopLevel()) {
				gaps = append(gaps, fmt.Sprintf("%s names the subtest %s %s and not its test", expectedRunsPath, r.Package, r.Test))
			}
		case r.Test == twoAccountsHelper:
			gaps = append(gaps, fmt.Sprintf("%s names %s, which skips unless a test starts it", expectedRunsPath, twoAccountsHelper))
		case !found.declared[r]:
			gaps = append(gaps, fmt.Sprintf("%s names %s %s, which no test file declares", expectedRunsPath, r.Package, r.Test))
		case !isTagged && !slices.Contains(root, r):
			gaps = append(gaps, fmt.Sprintf("%s names %s %s, which is neither in a %s file nor skipped as needing root", expectedRunsPath, r.Package, r.Test, twoAccountsTag))
		}
	}
	return gaps
}

// testInventory is what the test files declare: every top-level test, the file
// of each that the twoaccounts tag alone brings into a build, and those that
// call t.Run in their own body. A subtest a helper function starts is not
// seen here; the job refuses it unlisted all the same.
type testInventory struct {
	declared map[testreport.Run]bool
	tagged   map[testreport.Run]string
	parents  map[testreport.Run]bool
}

func testsOfFiles(module string, files map[string][]byte) (testInventory, error) {
	found := testInventory{map[testreport.Run]bool{}, map[testreport.Run]string{}, map[testreport.Run]bool{}}
	for rel, src := range files {
		f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			return testInventory{}, err
		}
		onlyTagged, err := needsTwoAccountsTag(src)
		if err != nil {
			return testInventory{}, fmt.Errorf("%s: %w", rel, err)
		}
		pkg := module
		if dir := path.Dir(rel); dir != "." {
			pkg += "/" + dir
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !isTestName(fn.Name.Name) {
				continue
			}
			r := testreport.Run{Package: pkg, Test: fn.Name.Name}
			found.declared[r] = true
			if onlyTagged {
				found.tagged[r] = rel
			}
			if callsRun(fn) {
				found.parents[r] = true
			}
		}
	}
	return found, nil
}

// callsRun reports whether fn names the Run of a *testing.T that it or a
// function literal in it takes, and not the Run of anything else.
func callsRun(fn *ast.FuncDecl) bool {
	takes := map[string]bool{}
	runs := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			if star, ok := n.Type.(*ast.StarExpr); ok {
				if sel, ok := star.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "T" {
					for _, name := range n.Names {
						takes[name.Name] = true
					}
				}
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && n.Sel.Name == "Run" && takes[x.Name] {
				runs = true
			}
		}
		return true
	})
	return runs
}

// jobToolTags are the tool tags this toolchain sets for linux/amd64, the
// two-accounts job's platform: its experiments and the amd64 level. The go
// command reports them, since an experiment can be on for one platform alone.
var jobToolTags = sync.OnceValues(func() ([]string, error) {
	cmd := exec.Command("go", "list", "-f", "{{context.ToolTags}}", "runtime")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "GOWORK=off", "GOFLAGS=")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("listing the tool tags for linux/amd64: %w", err)
	}
	text := strings.TrimSpace(string(out))
	if !strings.HasPrefix(text, "[") || !strings.HasSuffix(text, "]") {
		return nil, fmt.Errorf("go list answered %q for the tool tags of linux/amd64", text)
	}
	tags := strings.Fields(strings.Trim(text, "[]"))
	if !slices.Contains(tags, "amd64.v1") {
		return nil, fmt.Errorf("the tool tags go list answered for linux/amd64 lack amd64.v1: %q", text)
	}
	return tags, nil
})

// jobBuildTag reports whether the two-accounts job's build satisfies tag: it
// builds for linux/amd64 under gc with cgo on, and sets the release tags (go1.1
// to this toolchain's own) and the tool tags of that platform.
func jobBuildTag(tag string, tools []string) bool {
	switch tag {
	case "linux", "unix", "amd64", "gc", "cgo":
		return true
	}
	return slices.Contains(build.Default.ReleaseTags, tag) || slices.Contains(tools, tag)
}

// needsTwoAccountsTag reports whether the file's //go:build line holds in the
// two-accounts job's build with the twoaccounts tag and not without it.
func needsTwoAccountsTag(src []byte) (bool, error) {
	tools, err := jobToolTags()
	if err != nil {
		return false, err
	}
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return false, err
		}
		on := func(with bool) bool {
			return expr.Eval(func(tag string) bool {
				return jobBuildTag(tag, tools) || (with && tag == twoAccountsTag)
			})
		}
		return on(true) && !on(false), nil
	}
	return false, sc.Err()
}

// isTestName is go test's rule for a test function's name.
func isTestName(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	if !ok || name == "TestMain" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLower(r)
}

// needsRootTests is every entry of expected-skips.txt whose message says the
// test needs root, whatever else it says.
func needsRootTests(skips []byte) ([]testreport.Run, error) {
	var root []testreport.Run
	for _, line := range strings.Split(string(skips), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.SplitN(line, " ", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("%s: %q is not <import path> <test name> <message>", expectedSkipsPath, line)
		}
		if strings.Contains(fields[2], needsRootSkip) {
			root = append(root, testreport.Run{Package: fields[0], Test: fields[1]})
		}
	}
	return root, nil
}

func sortedRuns(m map[testreport.Run]string) []testreport.Run {
	runs := make([]testreport.Run, 0, len(m))
	for r := range m {
		runs = append(runs, r)
	}
	slices.SortFunc(runs, func(a, b testreport.Run) int {
		return strings.Compare(a.Package+" "+a.Test, b.Package+" "+b.Test)
	})
	return runs
}

// repositoryTestFiles reads every test file of the root module: none under
// a testdata directory or in a nested module.
func repositoryTestFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	all := repoFiles(t, root)
	var nested []string
	for _, rel := range all {
		if path.Base(rel) == "go.mod" && rel != "go.mod" {
			nested = append(nested, path.Dir(rel)+"/")
		}
	}
	fsys := os.DirFS(root)
	files := map[string][]byte{}
	for _, rel := range all {
		if !strings.HasSuffix(rel, "_test.go") || strings.Contains("/"+rel, "/testdata/") ||
			slices.ContainsFunc(nested, func(dir string) bool { return strings.HasPrefix(rel, dir) }) {
			continue
		}
		src, err := fs.ReadFile(fsys, rel)
		if err != nil {
			t.Fatal(err)
		}
		files[rel] = src
	}
	return files
}

func moduleOf(t *testing.T, root string) string {
	t.Helper()
	gomod, err := fs.ReadFile(os.DirFS(root), "go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(gomod), "\n") {
		if m, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(m)
		}
	}
	t.Fatal("go.mod names no module")
	return ""
}

// TestTheTwoAccountsJobRunsEveryTestThatNeedsIt: scripts/expected-runs.txt,
// the "Two accounts" job's only source of what to run, names every
// top-level test of a twoaccounts file but the helper, and every test
// expected-skips.txt skips as needing root, with a line for a subtest of each
// that calls t.Run, and nothing else. The gate never
// builds the tag, so the files are parsed, not compiled.
func TestTheTwoAccountsJobRunsEveryTestThatNeedsIt(t *testing.T) {
	root := repoRoot(t)
	src := twoAccountSources{module: moduleOf(t, root), files: repositoryTestFiles(t, root)}
	var err error
	if src.skips, err = fs.ReadFile(repoFS(t), expectedSkipsPath); err != nil {
		t.Fatal(err)
	}
	if src.runs, err = fs.ReadFile(repoFS(t), expectedRunsPath); err != nil {
		t.Fatal(err)
	}
	found, err := testsOfFiles(src.module, src.files)
	if err != nil {
		t.Fatal(err)
	}
	if len(found.tagged) < 2 {
		t.Fatalf("%d top-level tests found in %s files; the parse examined nothing", len(found.tagged), twoAccountsTag)
	}
	if !slices.ContainsFunc(sortedRuns(found.tagged), func(r testreport.Run) bool { return found.parents[r] }) {
		t.Fatalf("no test of a %s file calls t.Run; the parse examined nothing", twoAccountsTag)
	}
	gaps, err := twoAccountGaps(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gaps {
		t.Error(g)
	}
}

// TestTwoAccountGapsRefusesWhatTheListMisses is the check's negative
// control over planted sources.
func TestTwoAccountGapsRefusesWhatTheListMisses(t *testing.T) {
	const (
		mod    = "example.com/m"
		tagged = "//go:build twoaccounts && unix\n\npackage p\n\nimport \"testing\"\n\n" +
			"func TestA(t *testing.T) {}\n\nfunc TestHelperActsAsAnotherAccount(t *testing.T) {}\n\nfunc helper() {}\n"
		ordinary = "//go:build unix\n\npackage p\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n\nfunc TestRoot(t *testing.T) {}\n"
		skips    = "# header\nexample.com/m/p TestRoot needs root\nexample.com/m/p TestB another reason\n"
		given    = "example.com/m/p TestRoot giving a file another owner needs root\nexample.com/m/p TestB another reason\n"
	)
	files := map[string][]byte{"p/a_twoaccounts_test.go": []byte(tagged), "p/b_test.go": []byte(ordinary)}
	complete := "example.com/m/p TestA\nexample.com/m/p TestRoot\n"
	for _, c := range []struct {
		name, runs, extra, want string
	}{
		{"a complete list", complete, "", ""},
		{"a tagged test missing", "example.com/m/p TestRoot\n", "", "example.com/m/p TestA, a test of p/a_twoaccounts_test.go, runs in no job"},
		{"a planted tagged test missing", complete, "func TestPlanted(t *testing.T) {}\n", "example.com/m/p TestPlanted, a test of p/a_twoaccounts_test.go, runs in no job"},
		{"a needs-root skip missing", "example.com/m/p TestA\n", "", "example.com/m/p TestRoot, which scripts/expected-skips.txt skips as needing root, runs in no job"},
		{"a line naming nothing", complete + "example.com/m/p TestNowhere\n", "", "names example.com/m/p TestNowhere, which no test file declares"},
		{"a line naming another package's test", complete + "example.com/m/q TestA\n", "", "names example.com/m/q TestA, which no test file declares"},
		{"a line naming an ordinary test", complete + "example.com/m/p TestB\n", "", "names example.com/m/p TestB, which is neither in a twoaccounts file nor skipped as needing root"},
		{"the helper listed", complete + "example.com/m/p TestHelperActsAsAnotherAccount\n", "", "names TestHelperActsAsAnotherAccount, which skips unless a test starts it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			planted := map[string][]byte{"p/b_test.go": files["p/b_test.go"], "p/a_twoaccounts_test.go": []byte(tagged + c.extra)}
			gaps, err := twoAccountGaps(twoAccountSources{module: mod, files: planted, skips: []byte(skips), runs: []byte(c.runs)})
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(gaps, "\n")
			if c.want == "" && len(gaps) != 0 || c.want != "" && (len(gaps) != 1 || !strings.Contains(joined, c.want)) {
				t.Errorf("gaps = %q; want only one holding %q", gaps, c.want)
			}
		})
	}
	const inNoJob = "example.com/m/p TestRoot, which scripts/expected-skips.txt skips as needing root, runs in no job"
	gaps, err := twoAccountGaps(twoAccountSources{module: mod, files: files, skips: []byte(given), runs: []byte("example.com/m/p TestA\n")})
	if err != nil || len(gaps) != 1 || !strings.Contains(gaps[0], inNoJob) {
		t.Errorf("a skip whose message says more than needs root: gaps = %q, %v; want only one holding %q", gaps, err, inNoJob)
	}
	if _, err := twoAccountGaps(twoAccountSources{module: mod, files: files, skips: []byte(skips), runs: []byte("# none\n")}); err == nil {
		t.Error("a list naming no test was taken")
	}
}

// TestTwoAccountGapsReadsSubtestLines: a test the job runs that calls t.Run has
// a line for a subtest, and a subtest line has its test's line beside it.
func TestTwoAccountGapsReadsSubtestLines(t *testing.T) {
	const (
		tagged = "//go:build twoaccounts && unix\n\npackage p\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n)\n\n" +
			"func TestA(t *testing.T) {\n\tfor _, name := range []string{\"one\"} {\n\t\tt.Run(name, func(t *testing.T) {})\n\t}\n}\n\n" +
			"func TestPlain(t *testing.T) {\n\tcmd := exec.Command(\"true\")\n\tif err := cmd.Run(); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n"
		ordinary = "//go:build unix\n\npackage p\n\nimport \"testing\"\n\n" +
			"func TestRoot(tt *testing.T) {\n\tfunc() { tt.Run(\"one\", func(*testing.T) {}) }()\n}\n\n" +
			"func TestElsewhere(t *testing.T) {\n\tt.Run(\"one\", func(*testing.T) {})\n}\n"
		tops = "example.com/m/p TestA\nexample.com/m/p TestPlain\nexample.com/m/p TestRoot\n"
		subA = "example.com/m/p TestA/one\n"
		subR = "example.com/m/p TestRoot/one\n"

		noneOfA  = "example.com/m/p TestA calls t.Run, and scripts/expected-runs.txt names no subtest of it"
		noneOfR  = "example.com/m/p TestRoot calls t.Run, and scripts/expected-runs.txt names no subtest of it"
		noJobOfA = "example.com/m/p TestA, a test of p/a_twoaccounts_test.go, runs in no job"
	)
	for _, c := range []struct {
		name, runs string
		want       []string
	}{
		{"every subtest line there", tops + subA + subR, nil},
		{"no subtest line of a tagged test", tops + subR, []string{noneOfA}},
		{"no subtest line of a needs-root test", tops + subA, []string{noneOfR}},
		{"a line for another package's test alone", tops + subR + "example.com/m/q TestA/one\n", []string{noneOfA, "names the subtest example.com/m/q TestA/one and not its test"}},
		{"a line for a test whose name begins alike", tops + subR + "example.com/m/p TestAB/one\n", []string{noneOfA, "names the subtest example.com/m/p TestAB/one and not its test"}},
		{"a subtest of a test nothing declares", tops + subA + subR + "example.com/m/p TestNowhere/one\n", []string{"names the subtest example.com/m/p TestNowhere/one and not its test"}},
		{"a subtest of an ordinary test", tops + subA + subR + "example.com/m/p TestElsewhere/one\n", []string{"names the subtest example.com/m/p TestElsewhere/one and not its test"}},
		{"a subtest of the helper", tops + subA + subR + "example.com/m/p TestHelperActsAsAnotherAccount/one\n", []string{"names the subtest example.com/m/p TestHelperActsAsAnotherAccount/one and not its test"}},
		{"a subtest line in place of its test's", strings.Replace(tops, "example.com/m/p TestA\n", "", 1) + subA + subR, []string{noJobOfA, "names the subtest example.com/m/p TestA/one and not its test"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			gaps, err := twoAccountGaps(twoAccountSources{
				module: "example.com/m",
				files:  map[string][]byte{"p/a_twoaccounts_test.go": []byte(tagged), "p/b_test.go": []byte(ordinary)},
				skips:  []byte("example.com/m/p TestRoot needs root\n"),
				runs:   []byte(c.runs),
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(gaps, c.want, strings.Contains) {
				t.Errorf("gaps = %q; want one holding each of %q", gaps, c.want)
			}
		})
	}
}

// TestOnlyTheTwoAccountsTagMarksATaggedFile: a file is the job's when the tag
// alone brings it into the job's build, linux/amd64 with cgo on.
func TestOnlyTheTwoAccountsTagMarksATaggedFile(t *testing.T) {
	cases := map[string]bool{
		"//go:build twoaccounts && unix\n\npackage p\n":       true,
		"//go:build twoaccounts\n\npackage p\n":               true,
		"//go:build unix\n\npackage p\n":                      false,
		"package p\n":                                         false,
		"//go:build twoaccounts || unix\n\npackage p\n":       false,
		"//go:build twoaccounts && windows\n\npackage p\n":    false,
		"//go:build !twoaccounts\n\npackage p\n":              false,
		"//go:build twoaccounts && go1.1\n\npackage p\n":      true,
		"//go:build twoaccounts && !go1.1\n\npackage p\n":     false,
		"//go:build twoaccounts && go1.9999\n\npackage p\n":   false,
		"//go:build twoaccounts && cgo\n\npackage p\n":        true,
		"//go:build twoaccounts && !cgo\n\npackage p\n":       false,
		"//go:build twoaccounts && amd64.v1\n\npackage p\n":   true,
		"//go:build twoaccounts && arm64.v8.0\n\npackage p\n": false,
		"//go:build twoaccounts && darwin\n\npackage p\n":     false,
	}
	tools, err := jobToolTags()
	if err != nil {
		t.Fatal(err)
	}
	experiments := 0
	for _, tag := range tools {
		if strings.HasPrefix(tag, "goexperiment.") {
			cases["//go:build twoaccounts && "+tag+"\n\npackage p\n"] = true
			experiments++
		}
	}
	if experiments == 0 {
		t.Fatalf("this toolchain sets no goexperiment tag for linux/amd64: %v", tools)
	}
	for src, want := range cases {
		got, err := needsTwoAccountsTag([]byte(src))
		if err != nil || got != want {
			t.Errorf("%q: %v, %v; want %v", src, got, err, want)
		}
	}
}
