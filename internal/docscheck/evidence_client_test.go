// A checklist may name a test of a client's suite in another language. This
// check proves the test is declared where the page says; the target that runs
// the suite judges whether it ran and passed.
package docscheck

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/guardana/control/internal/testreport"
)

var (
	pythonClass  = regexp.MustCompile(`^class ([A-Za-z_][A-Za-z0-9_]*)\b`)
	pythonMethod = regexp.MustCompile(`^    def ([A-Za-z_][A-Za-z0-9_]*)\(self\b`)
	// pythonTopLevel is a line that ends the class above it.
	pythonTopLevel = regexp.MustCompile(`^[^\s#)]`)
	tsTest         = regexp.MustCompile(`^test\("([^"\\]+)",`)
)

// clientTestProblems says why t is no evidence: its file is missing or
// does not declare it exactly once, or the details cite neither the file nor
// a directory above it. Declarations are matched by the line, so a test made
// from a fixture has none.
func clientTestProblems(fsys fs.FS, cited []string, t testreport.ClientTest) []string {
	src, err := fs.ReadFile(fsys, t.File)
	if err != nil {
		return []string{"the file does not exist"}
	}
	var problems []string
	declared := clientDeclarations(t.File, string(src))[t.Name]
	if declared == 0 {
		problems = append(problems, "the file does not declare it")
	}
	if declared > 1 {
		problems = append(problems, fmt.Sprintf("the file declares it %d times", declared))
	}
	if !slices.ContainsFunc(cited, func(c string) bool { return admits(fsys, c, path.Dir(t.File), t.File) }) {
		problems = append(problems, fmt.Sprintf("the details cite neither its directory nor %s (they cite %s)", t.File, strings.Join(cited, ", ")))
	}
	return problems
}

// clientDeclarations counts the declarations of each test in a client's test
// file: a method of a top-level class in Python, a top-level call of test
// with a plain string in TypeScript.
func clientDeclarations(file, src string) map[string]int {
	declared := map[string]int{}
	class := ""
	for line := range strings.Lines(src) {
		if strings.HasSuffix(file, ".ts") {
			if m := tsTest.FindStringSubmatch(line); m != nil {
				declared[m[1]]++
			}
			continue
		}
		if m := pythonClass.FindStringSubmatch(line); m != nil {
			class = m[1]
		} else if pythonTopLevel.MatchString(line) {
			class = ""
		} else if m := pythonMethod.FindStringSubmatch(line); m != nil && class != "" {
			declared[class+"."+m[1]]++
		}
	}
	return declared
}

// clientJudges is the lines of each suite's script that build the judge, run
// it over the results of the run just made, and hold its count to the
// runner's verdict.
var clientJudges = map[string][]string{
	"check-python": {
		`(cd "${root}" && go build -o "${work}/test-report" scripts/test-report.go) || die "building the judge of the results failed"`,
		`judged="$(cd "${root}" && "${work}/test-report" -client clients/python -runtime "${version}" -evidence docs/status.md <"${results}")" || {`,
		`[[ "${judged}" =~ ${counted} ]] ||`,
	},
	"check-typescript": {
		`(cd "${root}" && go build -o "${work}/test-report" scripts/test-report.go) || die "building the judge of the results failed"`,
		`judged="$(cd "${root}" && "${work}/test-report" -client clients/typescript -runtime "${NODE_VERSION}" -evidence docs/status.md <"${results}")" || {`,
		`[[ "${judged}" =~ ${counted} ]] ||`,
	},
}

// clientJudgeProblems says why the suite's evidence would go unjudged: make
// quality does not run its target, the target does not run its script, or the
// script lacks a line that judges the results.
func clientJudgeProblems(fsys fs.FS, suite testreport.ClientSuite) []string {
	makefile, err := fs.ReadFile(fsys, "Makefile")
	if err != nil {
		return []string{err.Error()}
	}
	targets, err := qualityTargets(strings.Split(string(makefile), "\n"))
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	if !slices.Contains(targets, suite.Target) {
		problems = append(problems, fmt.Sprintf("make quality does not run %s, which judges the evidence of %s", suite.Target, suite.Dir))
	}
	rel := "scripts/" + suite.Target + ".sh"
	if !strings.Contains(string(makefile), "\n"+suite.Target+":\n\t$(CD) "+rel+"\n") {
		problems = append(problems, fmt.Sprintf("the target %s does not run %s", suite.Target, rel))
	}
	script, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return append(problems, err.Error())
	}
	if len(clientJudges[suite.Target]) == 0 {
		problems = append(problems, fmt.Sprintf("no judge is pinned for %s", suite.Target))
	}
	for _, want := range clientJudges[suite.Target] {
		if !slices.ContainsFunc(strings.Split(string(script), "\n"), func(line string) bool { return strings.TrimSpace(line) == want }) {
			problems = append(problems, fmt.Sprintf("%s holds no line %q", rel, want))
		}
	}
	return problems
}

func TestEachClientSuiteIsJudgedByItsCheck(t *testing.T) {
	fsys := repoFS(t)
	if len(testreport.ClientSuites) == 0 {
		t.Fatal("no client suite read")
	}
	for _, suite := range testreport.ClientSuites {
		report(t, suite.Dir, clientJudgeProblems(fsys, suite))
		// The negative control: without any one of its lines the check is refused.
		makefile, script := readText(t, fsys, "Makefile"), readText(t, fsys, "scripts/"+suite.Target+".sh")
		for name, c := range map[string]struct{ makefile, script, want string }{
			"a script lacking the judge":        {makefile, strings.ReplaceAll(script, clientJudges[suite.Target][1], ""), "holds no line \"judged="},
			"a judge commented out":             {makefile, strings.ReplaceAll(script, clientJudges[suite.Target][1], "# "+clientJudges[suite.Target][1]), "holds no line \"judged="},
			"a judge of another page":           {makefile, strings.ReplaceAll(script, "docs/status.md", "docs/other.md"), "holds no line \"judged="},
			"a script that takes any count":     {makefile, strings.ReplaceAll(script, clientJudges[suite.Target][2], ""), "holds no line \"[["},
			"a target that quality leaves out":  {strings.Replace(makefile, " "+suite.Target+" ", " ", 2), script, "make quality does not run " + suite.Target},
			"a target that runs something else": {strings.ReplaceAll(makefile, "$(CD) scripts/"+suite.Target+".sh\n", "@true\n"), script, "does not run scripts/" + suite.Target},
		} {
			staged := fstest.MapFS{"Makefile": fixtureFile(c.makefile), "scripts/" + suite.Target + ".sh": fixtureFile(c.script)}
			problems := clientJudgeProblems(staged, suite)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Errorf("%s: %s: problems %q hold no %q", suite.Dir, name, problems, c.want)
			}
		}
	}
}

func readText(t *testing.T, fsys fs.FS, rel string) string {
	t.Helper()
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
