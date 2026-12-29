package testreport

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// ErrClientResults is returned for a results file that is not one whole run
// of the suite and the runtime it is judged as.
var ErrClientResults = errors.New("testreport: the results are not a whole run of the client's suite")

// ClientSuite is the test suite of a client in another language. A checklist
// may name its tests; `go test` does not run them, so the target that runs
// the suite judges them.
type ClientSuite struct {
	Dir    string // the client's directory, which names the suite in its results
	Target string // the make target that runs the suite and judges it
	file   *regexp.Regexp
	name   *regexp.Regexp
}

// ClientSuites is every suite a checklist may name a test of.
var ClientSuites = []ClientSuite{
	{"clients/python", "check-python",
		regexp.MustCompile(`^clients/python/tests/(?:[A-Za-z0-9_]+/)*test[A-Za-z0-9_]*\.py$`),
		regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\.test[A-Za-z0-9_]*$`)},
	{"clients/typescript", "check-typescript",
		regexp.MustCompile(`^clients/typescript/test/[A-Za-z0-9_-]+\.test\.ts$`),
		regexp.MustCompile("^[^`\"\\\\]+$")},
}

// clientRef is one piece of evidence that may name a client's test.
var clientRef = regexp.MustCompile("^`(clients/[^`\\s]+)` `([^`]+)`$")

// ClientTest names one test of a client's suite: its file, relative to the
// repository's root, and its name, which for Python is its class, a dot and
// its method.
type ClientTest struct {
	File, Name string
}

// ClientSuiteOf returns the suite whose directory is dir.
func ClientSuiteOf(dir string) (ClientSuite, bool) {
	for _, s := range ClientSuites {
		if s.Dir == dir {
			return s, true
		}
	}
	return ClientSuite{}, false
}

// Holds reports whether t's file is one of the suite's.
func (s ClientSuite) Holds(t ClientTest) bool { return s.file.MatchString(t.File) }

// clientTest reads one piece of evidence as a test of a client's suite.
func clientTest(ev string) (ClientTest, bool) {
	m := clientRef.FindStringSubmatch(ev)
	if m == nil {
		return ClientTest{}, false
	}
	t := ClientTest{m[1], m[2]}
	for _, s := range ClientSuites {
		if s.Holds(t) {
			return t, s.name.MatchString(t.Name)
		}
	}
	return ClientTest{}, false
}

// ClientEvidence is every test of the suite the promotion checklists of the
// status page given name, each once. A page whose checklists do not read is
// refused with ErrChecklist.
func ClientEvidence(suite ClientSuite, page []byte) ([]ClientTest, error) {
	blocks, err := readChecklists(page)
	if err != nil {
		return nil, err
	}
	var out []ClientTest
	for _, t := range namedOnce(blocks, func(it ChecklistItem) []ClientTest { return it.ClientTests }) {
		if suite.Holds(t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// NoteClientEvidence writes, for each suite the page's checklists name tests
// of, how many and the target that judges them, so that a run of `go test`
// does not pass over them in silence.
func NoteClientEvidence(w io.Writer, page []byte) error {
	for _, s := range ClientSuites {
		tests, err := ClientEvidence(s, page)
		if err != nil {
			return err
		}
		if len(tests) == 0 {
			continue
		}
		if _, err := fmt.Fprintf(w, "%s%d evidence test(s) of %s are not judged here; make %s judges them\n", label, len(tests), s.Dir, s.Target); err != nil {
			return fmt.Errorf("testreport: writing the transcript: %w", err)
		}
	}
	return nil
}

// SummarizeClient judges the results file a client's runner wrote: JSON
// lines, a header naming the suite and the runtime, one line per test with
// its file, its name and its result, and a trailer with the number of tests
// that ran.
//
// The error is nil only when the header names the suite and the runtime
// given, the trailer ends the file and counts its tests, at least one test
// ran, every test passed, and each test of evidence is in the file exactly
// once. An empty evidence list is refused, never passed. It writes one line
// per evidence test that did not pass, then a count.
func SummarizeClient(r io.Reader, w io.Writer, suite ClientSuite, runtime string, evidence []ClientTest) error {
	if len(evidence) == 0 {
		return fmt.Errorf("%w: the evidence names no test of %s", ErrEvidenceNotPassed, suite.Dir)
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("testreport: reading the results: %w", err)
	}
	results, ran, err := clientResults(string(raw), suite, runtime)
	head := fmt.Sprintf("%s on %s: ", suite.Dir, runtime)
	var missing []string
	for _, t := range evidence {
		why := notPassed(results[t])
		if why == "" {
			continue
		}
		missing = append(missing, t.File+" "+t.Name)
		if _, werr := fmt.Fprintf(w, "%sEVIDENCE NOT PASSED %s %s: %s\n", head, t.File, t.Name, why); werr != nil {
			err = errors.Join(err, fmt.Errorf("testreport: writing the transcript: %w", werr))
		}
	}
	if _, werr := fmt.Fprintf(w, "%s%d of %d evidence test(s) passed, among %d tests\n", head, len(evidence)-len(missing), len(evidence), ran); werr != nil {
		err = errors.Join(err, fmt.Errorf("testreport: writing the transcript: %w", werr))
	}
	if len(missing) > 0 {
		err = errors.Join(err, fmt.Errorf("%w: %s", ErrEvidenceNotPassed, strings.Join(missing, ", ")))
	}
	return err
}

// notPassed says why the results a run gave one test are no single pass, or
// returns "".
func notPassed(results []string) string {
	switch {
	case len(results) == 0:
		return "it did not run"
	case len(results) > 1:
		return fmt.Sprintf("it is in the results %d times", len(results))
	case results[0] != "pass":
		return "its result is " + results[0]
	}
	return ""
}

// clientResults reads a results file into the results of each test and the
// number of its test lines. It returns what it read up to the first line that
// does not read, with the error that names the line.
func clientResults(text string, suite ClientSuite, runtime string) (map[ClientTest][]string, int, error) {
	results := map[ClientTest][]string{}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	head, ok := members[string](lines[0], "suite", "runtime")
	switch {
	case !ok:
		return results, 0, badLine(1, "%q is not {\"suite\", \"runtime\"}", lines[0])
	case head["suite"] != suite.Dir || head["runtime"] != runtime:
		return results, 0, badLine(1, "the run is of %s on %s, not of %s on %s", head["suite"], head["runtime"], suite.Dir, runtime)
	}
	ran := 0
	var failed []string
	for i, line := range lines[1:] {
		if end, ok := members[int](line, "ran"); ok {
			return results, ran, trailerProblem(i+2, len(lines), end["ran"], ran, failed)
		}
		test, ok := members[string](line, "file", "test", "result")
		if !ok {
			return results, ran, badLine(i+2, "%q is neither {\"file\", \"test\", \"result\"} nor {\"ran\"}", line)
		}
		t := ClientTest{test["file"], test["test"]}
		if !suite.Holds(t) {
			return results, ran, badLine(i+2, "%q is no test file of %s", t.File, suite.Dir)
		}
		ran++
		results[t] = append(results[t], test["result"])
		if test["result"] != "pass" {
			failed = append(failed, fmt.Sprintf("%s %s: %s", t.File, t.Name, test["result"]))
		}
	}
	return results, ran, badLine(len(lines), "no trailer ends the file")
}

// trailerProblem judges a run by its trailer, line n of lines, which counts
// counted tests where the file holds ran, those in failed without a pass.
func trailerProblem(n, lines, counted, ran int, failed []string) error {
	switch {
	case n != lines:
		return badLine(n+1, "a line follows the trailer")
	case counted != ran:
		return badLine(n, "the trailer counts %d tests and the file holds %d", counted, ran)
	case ran == 0:
		return badLine(n, "no test ran")
	case len(failed) > 0:
		return fmt.Errorf("%w: %s", ErrFailed, strings.Join(failed, ", "))
	}
	return nil
}

func badLine(n int, format string, a ...any) error {
	return fmt.Errorf("%w: line %d: %s", ErrClientResults, n, fmt.Sprintf(format, a...))
}

// members reads line as one JSON object that has exactly the members named,
// each of type V.
func members[V any](line string, names ...string) (map[string]V, bool) {
	var raw map[string]*V
	if json.Unmarshal([]byte(line), &raw) != nil || len(raw) != len(names) {
		return nil, false
	}
	out := map[string]V{}
	for _, name := range names {
		if raw[name] == nil {
			return nil, false
		}
		out[name] = *raw[name]
	}
	return out, true
}
