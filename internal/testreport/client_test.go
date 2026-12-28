package testreport_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/testreport"
)

// clientRun is a whole run of three tests of the Python suite, two of which
// the evidence names.
const clientRun = `{"suite": "clients/python", "runtime": "3.0.1"}
{"file": "clients/python/tests/test_a.py", "test": "A.test_one", "result": "pass"}
{"file": "clients/python/tests/test_a.py", "test": "A.test_two", "result": "pass"}
{"file": "clients/python/tests/test_b.py", "test": "B.test_other", "result": "pass"}
{"ran": 3}
`

var clientEvidence = []testreport.ClientTest{
	{File: "clients/python/tests/test_a.py", Name: "A.test_one"},
	{File: "clients/python/tests/test_a.py", Name: "A.test_two"},
}

func suiteOf(t *testing.T, dir string) testreport.ClientSuite {
	t.Helper()
	s, ok := testreport.ClientSuiteOf(dir)
	if !ok {
		t.Fatalf("no suite %s", dir)
	}
	return s
}

func judgeClient(t *testing.T, results string, evidence []testreport.ClientTest) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := testreport.SummarizeClient(strings.NewReader(results), &out, suiteOf(t, "clients/python"), "3.0.1", evidence)
	return out.String(), err
}

func TestSummarizeClientPassesAWholeRunThatHoldsItsEvidence(t *testing.T) {
	out, err := judgeClient(t, clientRun, clientEvidence)
	if err != nil {
		t.Fatalf("SummarizeClient: %v", err)
	}
	if want := "clients/python on 3.0.1: 2 of 2 evidence test(s) passed, among 3 tests\n"; out != want {
		t.Errorf("transcript = %q, want %q", out, want)
	}
}

// TestSummarizeClientRefusesWhatDidNotPass is the negative control: each case
// changes the whole run in one way that leaves the evidence unproved.
func TestSummarizeClientRefusesWhatDidNotPass(t *testing.T) {
	const (
		header = `{"suite": "clients/python", "runtime": "3.0.1"}` + "\n"
		one    = `{"file": "clients/python/tests/test_a.py", "test": "A.test_one", "result": "pass"}` + "\n"
		other  = `{"file": "clients/python/tests/test_b.py", "test": "B.test_other", "result": "pass"}` + "\n"
		end    = `{"ran": 3}` + "\n"
	)
	cases := map[string]struct {
		old, repl string
		want      error
		says      string
	}{
		"a skip":                         {one, strings.Replace(one, `"pass"`, `"skip"`, 1), testreport.ErrEvidenceNotPassed, "A.test_one: its result is skip"},
		"a failure":                      {one, strings.Replace(one, `"pass"`, `"fail"`, 1), testreport.ErrEvidenceNotPassed, "A.test_one: its result is fail"},
		"an absence":                     {one, strings.Replace(one, "A.test_one", "A.test_renamed", 1), testreport.ErrEvidenceNotPassed, "A.test_one: it did not run"},
		"the name in another file":       {one, strings.Replace(one, "test_a.py", "test_b.py", 1), testreport.ErrEvidenceNotPassed, "A.test_one: it did not run"},
		"a test named twice":             {other, one, testreport.ErrEvidenceNotPassed, "A.test_one: it is in the results 2 times"},
		"another test that failed":       {other, strings.Replace(other, `"pass"`, `"fail"`, 1), testreport.ErrFailed, "B.test_other: fail"},
		"no trailer":                     {end, "", testreport.ErrClientResults, "no trailer ends the file"},
		"a line after the trailer":       {end, end + other, testreport.ErrClientResults, "line 6: a line follows the trailer"},
		"a trailer one too high":         {end, `{"ran": 4}` + "\n", testreport.ErrClientResults, "the trailer counts 4 tests and the file holds 3"},
		"a trailer one too low":          {end, `{"ran": 2}` + "\n", testreport.ErrClientResults, "the trailer counts 2 tests and the file holds 3"},
		"no header":                      {header, "", testreport.ErrClientResults, `line 1: "{\"file\"`},
		"another runtime":                {`"3.0.1"`, `"3.0.10"`, testreport.ErrClientResults, "the run is of clients/python on 3.0.10, not of clients/python on 3.0.1"},
		"another suite":                  {`"clients/python"`, `"clients/typescript"`, testreport.ErrClientResults, "the run is of clients/typescript on 3.0.1"},
		"an unknown member":              {other, strings.Replace(other, `"result"`, `"note": "x", "result"`, 1), testreport.ErrClientResults, "line 4: "},
		"a member missing":               {other, strings.Replace(other, `, "result": "pass"`, "", 1), testreport.ErrClientResults, "line 4: "},
		"a member that is null":          {other, strings.Replace(other, `"pass"`, "null", 1), testreport.ErrClientResults, "line 4: "},
		"an unknown member of the end":   {end, `{"ran": 3, "note": 1}` + "\n", testreport.ErrClientResults, "line 5: "},
		"an unknown member of the head":  {header, `{"suite": "clients/python", "runtime": "3.0.1", "note": "x"}` + "\n", testreport.ErrClientResults, "line 1: "},
		"a line that is not JSON":        {other, "ok\n", testreport.ErrClientResults, `line 4: "ok"`},
		"a blank line":                   {other, "\n", testreport.ErrClientResults, `line 4: ""`},
		"a file of another suite's":      {other, strings.Replace(other, "clients/python/tests/test_b.py", "clients/typescript/test/b.test.ts", 1), testreport.ErrClientResults, `"clients/typescript/test/b.test.ts" is no test file of clients/python`},
		"a file that is no test file":    {other, strings.Replace(other, "test_b.py", "rules.py", 1), testreport.ErrClientResults, "is no test file of clients/python"},
		"a file named from another root": {other, strings.Replace(other, "clients/python/tests", "x/clients/python/tests", 1), testreport.ErrClientResults, "is no test file of clients/python"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if strings.Count(clientRun, tc.old) == 0 {
				t.Fatalf("the run holds no %q", tc.old)
			}
			out, err := judgeClient(t, strings.Replace(clientRun, tc.old, tc.repl, 1), clientEvidence)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if said := out + err.Error(); !strings.Contains(said, tc.says) {
				t.Errorf("nothing said %q: %s", tc.says, said)
			}
			if errors.Is(tc.want, testreport.ErrEvidenceNotPassed) {
				line := "clients/python on 3.0.1: EVIDENCE NOT PASSED clients/python/tests/test_a.py A.test_one: "
				if !strings.Contains(out, line) || !strings.Contains(out, "1 of 2 evidence test(s) passed") {
					t.Errorf("transcript %q does not name A.test_one alone", out)
				}
			}
		})
	}
}

// A run of no test is refused for that, whatever its evidence says.
func TestSummarizeClientRefusesARunOfNoTest(t *testing.T) {
	for name, results := range map[string]string{
		"a trailer of zero": "{\"suite\": \"clients/python\", \"runtime\": \"3.0.1\"}\n{\"ran\": 0}\n",
		"a header alone":    "{\"suite\": \"clients/python\", \"runtime\": \"3.0.1\"}\n",
		"an empty file":     "",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := judgeClient(t, results, clientEvidence)
			if !errors.Is(err, testreport.ErrClientResults) || !errors.Is(err, testreport.ErrEvidenceNotPassed) {
				t.Fatalf("err = %v, want both %v and %v", err, testreport.ErrClientResults, testreport.ErrEvidenceNotPassed)
			}
			if !strings.Contains(out, "0 of 2 evidence test(s) passed, among 0 tests") {
				t.Errorf("transcript = %q", out)
			}
		})
	}
}

func TestSummarizeClientRefusesAnEmptyList(t *testing.T) {
	_, err := judgeClient(t, clientRun, nil)
	if !errors.Is(err, testreport.ErrEvidenceNotPassed) || !strings.Contains(err.Error(), "names no test of clients/python") {
		t.Fatalf("err = %v, want %v naming the suite", err, testreport.ErrEvidenceNotPassed)
	}
}

// mixedPage names a Go test and tests of both clients, one of them twice.
func mixedPage() []byte {
	items := slices.Clone(goodItems)
	items[0] = "- adversarial: `clients/python/tests/test_a.py` `A.test_one`; `internal/a` `TestRefusesA`"
	items[1] = "- bounds: `clients/typescript/test/a.test.ts` `a bound, held`; `clients/python/tests/test_a.py` `A.test_one`"
	items[2] = "- fail-closed: `clients/python/tests/sub/test_b.py` `B.test_two`"
	return []byte(strings.Join(page(items...), "\n"))
}

func TestEachSuiteIsHandedItsOwnEvidence(t *testing.T) {
	want := map[string][]testreport.ClientTest{
		"clients/python":     {{File: "clients/python/tests/test_a.py", Name: "A.test_one"}, {File: "clients/python/tests/sub/test_b.py", Name: "B.test_two"}},
		"clients/typescript": {{File: "clients/typescript/test/a.test.ts", Name: "a bound, held"}},
	}
	if len(testreport.ClientSuites) != len(want) {
		t.Fatalf("%d suites, want %d", len(testreport.ClientSuites), len(want))
	}
	for dir, tests := range want {
		got, err := testreport.ClientEvidence(suiteOf(t, dir), mixedPage())
		if err != nil || !slices.Equal(got, tests) {
			t.Errorf("%s: got %v, %v; want %v", dir, got, err, tests)
		}
	}
	runs, err := testreport.EvidenceRuns("example.com/m", mixedPage())
	if err != nil || !slices.Equal(runs, testreport.ExpectedRuns{{Package: "example.com/m/internal/a", Test: "TestRefusesA"}}) {
		t.Errorf("the Go tests are %v, %v; want TestRefusesA alone", runs, err)
	}
}

func TestClientEvidenceRefusesAPageThatDoesNotRead(t *testing.T) {
	text := []byte(strings.Join(page(goodItems[:6]...), "\n"))
	if _, err := testreport.ClientEvidence(suiteOf(t, "clients/python"), text); !errors.Is(err, testreport.ErrChecklist) {
		t.Errorf("ClientEvidence: err = %v, want %v", err, testreport.ErrChecklist)
	}
	if err := testreport.NoteClientEvidence(&bytes.Buffer{}, text); !errors.Is(err, testreport.ErrChecklist) {
		t.Errorf("NoteClientEvidence: err = %v, want %v", err, testreport.ErrChecklist)
	}
}

func TestTheGoRunNamesWhereClientEvidenceIsJudged(t *testing.T) {
	var out bytes.Buffer
	if err := testreport.NoteClientEvidence(&out, mixedPage()); err != nil {
		t.Fatal(err)
	}
	want := "test: 2 evidence test(s) of clients/python are not judged here; make check-python judges them\n" +
		"test: 1 evidence test(s) of clients/typescript are not judged here; make check-typescript judges them\n"
	if out.String() != want {
		t.Errorf("note = %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := testreport.NoteClientEvidence(&out, []byte(strings.Join(page(goodItems...), "\n"))); err != nil || out.Len() != 0 {
		t.Errorf("a page of Go tests alone gave %q, %v; want nothing", out.String(), err)
	}
}
