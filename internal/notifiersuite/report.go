package notifiersuite

import (
	"fmt"
	"io"
	"strings"
)

// Result is one case that was run and judged; a case without a failure
// passed.
type Result struct {
	Rule, Case string
	Failures   []Failure
}

// Report is what one run of the suite found.
type Report struct {
	Service Service
	// Planned counts the cases of a program for this service.
	Planned int
	Results []Result
	// NotPrograms counts the suite's cases that concern a receiver of a
	// signed post. No program was held to them.
	NotPrograms int
}

// Passed reports whether every planned case was run and none failed.
func (r Report) Passed() bool {
	return r.Planned > 0 && len(r.Results) == r.Planned && r.failed() == 0
}

func (r Report) failed() int {
	n := 0
	for _, result := range r.Results {
		if len(result.Failures) > 0 {
			n++
		}
	}
	return n
}

// failuresShown bounds the failing cases printed for one group.
const failuresShown = 5

// Write prints one line for each group of cases, the first failures of a
// group under it, and a verdict.
func (r Report) Write(w io.Writer) error {
	var b strings.Builder
	var groups []string
	byRule := map[string][]Result{}
	for _, result := range r.Results {
		if byRule[result.Rule] == nil {
			groups = append(groups, result.Rule)
		}
		byRule[result.Rule] = append(byRule[result.Rule], result)
	}
	for _, rule := range groups {
		writeGroup(&b, rule, byRule[rule])
	}
	if r.NotPrograms > 0 {
		fmt.Fprintf(&b, "n/a   %-18s %d case(s), not a program's: not run and not passed\n", ruleSignature, r.NotPrograms)
	}
	if missing := r.Planned - len(r.Results); missing != 0 {
		fmt.Fprintf(&b, "%d case(s) not run\n", missing)
	}
	verdict := "FAIL"
	if r.Passed() {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "%s %s: %d of %d case(s) run, %d failed, %d not a program's\n",
		verdict, r.Service, len(r.Results), r.Planned, r.failed(), r.NotPrograms)
	_, err := io.WriteString(w, b.String())
	return err
}

func writeGroup(b *strings.Builder, rule string, results []Result) {
	var failures []string
	failed := 0
	for _, result := range results {
		if len(result.Failures) > 0 {
			failed++
		}
		for _, f := range result.Failures {
			failures = append(failures, fmt.Sprintf("      %s: %s: %s\n", result.Case, f.Reason, f.Detail))
		}
	}
	if failed == 0 {
		fmt.Fprintf(b, "pass  %-18s %d case(s)\n", rule, len(results))
		return
	}
	fmt.Fprintf(b, "FAIL  %-18s %d of %d case(s)\n", rule, failed, len(results))
	for i, line := range failures {
		if i == failuresShown {
			fmt.Fprintf(b, "      and %d more\n", len(failures)-i)
			return
		}
		b.WriteString(line)
	}
}
