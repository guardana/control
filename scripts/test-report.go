//go:build ignore

// Command test-report reads `go test -json` on standard input and writes each
// passing package's result line; for a failing one, its own lines and the
// output of each test that failed; then every skipped test and the skip count,
// so that a skip is visible in the gate's output.
//
//	go test -json ./... | go run scripts/test-report.go
//
// Run it from the root module's directory: the packages of that module under
// api/gen/, which is generated code, are the only ones that may have no test
// files, and its go.mod names them. A skipped test fails the run unless
// scripts/expected-skips.txt there names it.
//
//	go test -json ./... | go run scripts/test-report.go -evidence docs/status.md
//
// With -evidence, every test the promotion checklists of that page name has
// to pass in the stream: a skip, a failure or an absence fails the run, and so
// does a page whose checklists do not read or name no test. The tests of the
// clients' suites the page names are counted with the target that judges them.
//
//	go run scripts/test-report.go -client clients/python -runtime 3.0.1 -evidence docs/status.md < results
//
// With -client, standard input is the results file that client's runner wrote
// on that runtime instead: every test in it has to have passed, and every test
// of that suite the page names has to be in it once. A page that names none
// fails.
//
// Everything this program decides lives in internal/testreport, which the gate
// compiles, vets, lints and tests. It exits 1 on anything that does not prove a
// pass, an empty or unreadable stream or list of expected skips among them;
// the go test it reads from keeps its own exit status, which a pipeline under
// pipefail does not lose.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"github.com/guardana/control/internal/testreport"
)

const expectedSkips = "scripts/expected-skips.txt"

func main() {
	flags := flag.NewFlagSet("test-report", flag.ContinueOnError)
	page := flags.String("evidence", "", "a status page whose promotion checklists name tests that have to pass")
	client := flags.String("client", "", "the client whose suite's results standard input holds, instead of go test's")
	runtime := flags.String("runtime", "", "the version of the runtime that client's suite ran on")
	if err := flags.Parse(os.Args[1:]); err != nil {
		fail(err)
	}
	if flags.NArg() > 0 {
		fail(fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}
	if *client != "" || *runtime != "" {
		if err := judgeClient(*client, *runtime, *page); err != nil {
			fail(err)
		}
		return
	}
	if err := judgeGo(*page); err != nil {
		fail(err)
	}
}

// judgeGo judges the go test stream on standard input, and against the tests
// the promotion checklists of page name when page is not empty.
func judgeGo(page string) error {
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		return fmt.Errorf("reading the root module's go.mod: %w", err)
	}
	generated, err := testreport.GeneratedPrefix(gomod)
	if err != nil {
		return err
	}
	list, err := os.ReadFile(expectedSkips)
	if err != nil {
		return fmt.Errorf("reading the expected skips: %w", err)
	}
	expected, err := testreport.ParseExpectedSkips(list)
	if err != nil {
		return fmt.Errorf("%s: %w", expectedSkips, err)
	}
	if page == "" {
		_, err = testreport.Summarize(os.Stdin, os.Stdout, generated, expected)
		return explained(err)
	}
	data, err := readPage(page)
	if err != nil {
		return err
	}
	evidence, err := evidenceRuns(page, data, gomod)
	if err != nil {
		return err
	}
	_, err = testreport.SummarizeEvidence(os.Stdin, os.Stdout, generated, expected, evidence)
	return explained(errors.Join(err, testreport.NoteClientEvidence(os.Stdout, data)))
}

// explained adds to an unexpected skip where the gate allows one.
func explained(err error) error {
	if errors.Is(err, testreport.ErrUnexpectedSkip) {
		return fmt.Errorf("%w; a skip the gate allows is named in %s with text its skip line holds", err, expectedSkips)
	}
	return err
}

// judgeClient judges the results on standard input against the tests of the
// client's suite the promotion checklists of page name.
func judgeClient(client, runtime, page string) error {
	suite, ok := testreport.ClientSuiteOf(client)
	switch {
	case !ok:
		return fmt.Errorf("-client %q has no suite a checklist may name", client)
	case runtime == "" || page == "":
		return errors.New("-client needs -runtime and -evidence")
	}
	data, err := readPage(page)
	if err != nil {
		return err
	}
	evidence, err := testreport.ClientEvidence(suite, data)
	if err != nil {
		return fmt.Errorf("%s: %w", page, err)
	}
	return testreport.SummarizeClient(os.Stdin, os.Stdout, suite, runtime, evidence)
}

func readPage(page string) ([]byte, error) {
	data, err := fs.ReadFile(os.DirFS("."), page)
	if err != nil {
		return nil, fmt.Errorf("reading the evidence page: %w", err)
	}
	return data, nil
}

// evidenceRuns reads the tests the promotion checklists of page, whose text is
// data, name, as tests of the root module whose go.mod is given.
func evidenceRuns(page string, data, gomod []byte) (testreport.ExpectedRuns, error) {
	module, err := testreport.ModulePath(gomod)
	if err != nil {
		return nil, err
	}
	runs, err := testreport.EvidenceRuns(module, data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", page, err)
	}
	return runs, nil
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "test-report: %v\n", err)
	os.Exit(1)
}
