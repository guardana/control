package testreport

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

var (
	// ErrExpectedRuns is returned for a list of expected runs that is not one
	// entry per line, that names a test or a subtest twice, or that names none.
	ErrExpectedRuns = errors.New("testreport: a malformed list of expected runs")
	// ErrNotRun is returned when a test the expected runs name did not pass
	// in the stream: it skipped, failed, never started, or its package never
	// reached the stream.
	ErrNotRun = errors.New("testreport: a test the expected runs name did not pass")
	// ErrNotListed is returned when a test or a subtest that the expected runs
	// do not name is in the stream.
	ErrNotListed = errors.New("testreport: a test ran that the expected runs do not name")
	// ErrRanAgain is returned when a test the expected runs name started more
	// than once.
	ErrRanAgain = errors.New("testreport: a test the expected runs name ran more than once")
)

// Run names one test of one package: a top-level test, or a subtest by its
// full name, "<test name>/<subtest name>", as go test prints it.
type Run struct {
	Package, Test string
}

// ExpectedRuns is every test a run has to pass, in the order the list
// gives them.
type ExpectedRuns []Run

// TopLevel is the top-level test r is or belongs to.
func (r Run) TopLevel() Run {
	test, _, _ := strings.Cut(r.Test, "/")
	return Run{r.Package, test}
}

// ParseExpectedRuns reads one entry per line, "<import path> <test name>",
// with a single space between the two; the name may be a subtest's. A line
// that starts with "#" and a blank line are ignored. A line with an empty or a
// third field, white space inside a field, a test name go test does not give,
// an empty part before, between or after a name's slashes, a name given a
// second time, or a list that names no test at all is refused with
// ErrExpectedRuns: a list that names nothing would let a run that ran nothing
// pass.
func ParseExpectedRuns(text []byte) (ExpectedRuns, error) {
	var list ExpectedRuns
	seen := map[Run]bool{}
	n := 0
	for line := range strings.Lines(string(text)) {
		n++
		line = strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		pkg, test, _ := strings.Cut(line, " ")
		switch {
		case pkg == "" || test == "":
			return nil, fmt.Errorf("%w: line %d is not <import path> <test name>", ErrExpectedRuns, n)
		case strings.ContainsFunc(pkg+test, unicode.IsSpace):
			return nil, fmt.Errorf("%w: line %d holds white space in a field or a third field", ErrExpectedRuns, n)
		case !strings.HasPrefix(test, "Test"):
			return nil, fmt.Errorf("%w: line %d names %q, which is no test go test runs", ErrExpectedRuns, n, test)
		case slices.Contains(strings.Split(test, "/"), ""):
			return nil, fmt.Errorf("%w: line %d names %q, which has an empty part beside a slash", ErrExpectedRuns, n, test)
		}
		key := Run{pkg, test}
		if seen[key] {
			return nil, fmt.Errorf("%w: line %d names %s %s a second time", ErrExpectedRuns, n, pkg, test)
		}
		seen[key] = true
		list = append(list, key)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: it names no test", ErrExpectedRuns)
	}
	return list, nil
}

// SummarizeRuns judges a stream in which the tests of expected, and no other,
// have to run, each once, and pass. It writes what Summarize writes, then one
// line per expected test, "PASSED", "NOT PASSED" or "RAN AGAIN", and one
// "NOT LISTED" line per other test or subtest. Every rule of Summarize holds,
// with no generated package exempt and no skip admitted, so a skip anywhere in
// the stream fails it; on top of them, each expected test that did not pass is
// named with ErrNotRun, one that started again with ErrRanAgain, and a test
// expected does not name with ErrNotListed. An empty expected list is refused,
// never passed.
func SummarizeRuns(r io.Reader, w io.Writer, expected ExpectedRuns) (Summary, error) {
	if len(expected) == 0 {
		return Summary{}, fmt.Errorf("%w: it names no test", ErrExpectedRuns)
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return Summary{}, fmt.Errorf("testreport: reading the stream: %w", err)
	}
	sum, err := Summarize(bytes.NewReader(raw), w, "", nil)
	lines, verdict := judgeRuns(readRuns(raw), expected)
	if _, werr := io.WriteString(w, lines); werr != nil {
		err = errors.Join(err, fmt.Errorf("testreport: writing the transcript: %w", werr))
	}
	return sum, errors.Join(err, verdict)
}

// judgeRuns holds the tests of a stream to expected, both ways, and returns
// the transcript's lines beside the refusal.
func judgeRuns(ran streamRuns, expected ExpectedRuns) (string, error) {
	var lines strings.Builder
	var missing, again, unlisted []string
	say := func(verdict string, r Run) {
		fmt.Fprintf(&lines, "%s%s %s %s\n", label, verdict, r.Package, r.Test)
	}
	for _, want := range expected {
		name := want.Package + " " + want.Test
		switch {
		case !ran.passed(want):
			missing = append(missing, name)
			say("NOT PASSED", want)
		case ran.starts[want] > 1:
			again = append(again, name)
			say("RAN AGAIN", want)
		default:
			say("PASSED", want)
		}
	}
	for _, r := range ran.order {
		if !slices.Contains(expected, r) {
			unlisted = append(unlisted, r.Package+" "+r.Test)
			say("NOT LISTED", r)
		}
	}
	var errs []error
	for _, refusal := range []struct {
		err   error
		names []string
	}{{ErrNotRun, missing}, {ErrRanAgain, again}, {ErrNotListed, unlisted}} {
		if len(refusal.names) > 0 {
			errs = append(errs, fmt.Errorf("%w: %s", refusal.err, strings.Join(refusal.names, ", ")))
		}
	}
	return lines.String(), errors.Join(errs...)
}

// streamRuns is what a stream says of each test and subtest it holds.
type streamRuns struct {
	order  []Run          // each one with a run event or a result, as it first came
	starts map[Run]int    // its run events
	last   map[Run]string // its last result; "unstarted" for one no run event opened
}

// passed reports whether the last result of r is a pass that a run event of r
// opened.
func (ran streamRuns) passed(r Run) bool { return ran.last[r] == "pass" }

// passes is every test and subtest of the stream that passed.
func passes(raw []byte) map[Run]bool {
	ran := readRuns(raw)
	out := map[Run]bool{}
	for _, r := range ran.order {
		if ran.passed(r) {
			out[r] = true
		}
	}
	return out
}

// readRuns reads the stream with the parser Summarize uses, so a line it
// refuses counts for nothing. A result no run event opened is not a pass: the
// binary started no such test.
func readRuns(raw []byte) streamRuns {
	ran := streamRuns{starts: map[Run]int{}, last: map[Run]string{}}
	open := map[Run]bool{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, len(raw)+1)
	for sc.Scan() {
		e, ok := parse(sc.Text())
		if !ok || e.Test == "" {
			continue
		}
		key := Run{e.Package, e.Test}
		_, met := ran.last[key]
		met = met || ran.starts[key] > 0
		switch e.Action {
		case "run":
			ran.starts[key]++
			open[key] = true
		case "pass", "fail", "skip":
			ran.last[key] = "unstarted"
			if open[key] {
				ran.last[key] = e.Action
			}
			open[key] = false
		default:
			continue
		}
		if !met {
			ran.order = append(ran.order, key)
		}
	}
	return ran
}
