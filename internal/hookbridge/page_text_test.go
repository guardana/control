package hookbridge_test

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/hookbridge"
)

// fence is one fenced block of a page: its info string, its text, and where
// the block stands in the page, its fence lines included.
type fence struct {
	info       string
	text       []byte
	start, end int
}

var (
	// fenceLine is a line that opens or closes a fenced block.
	fenceLine = regexp.MustCompile("^(`{3,}|~{3,})\\s*(.*)$")
	codeSpan  = regexp.MustCompile("`([^`]*)`")
	word      = regexp.MustCompile(`\w+`)
	// duration is a length of time a table cell gives.
	duration = regexp.MustCompile(`\d+[ -]?(?:ms|s|m|seconds?|minutes?)\b`)
	// openWords mark a sentence about the executions a run holds open.
	openWords = regexp.MustCompile(`(?i)\bopen\b|max_open|\d+\s+by\s+default`)
	number    = regexp.MustCompile(`^\d+$`)
	// tableLine, blockStart and sentenceEnd part a page into sentences.
	tableLine   = regexp.MustCompile(`(?m)^\s*\|.*$`)
	blockStart  = regexp.MustCompile(`\n\s*(?:\n|- |\d+\. )`)
	sentenceEnd = regexp.MustCompile(`\.\s`)
)

// fencesOf returns every fenced block of the page, whatever it is said to
// hold and however far it is indented.
func fencesOf(page []byte) ([]fence, error) {
	var out []fence
	mark, at := "", 0
	for _, line := range bytes.SplitAfter(page, []byte("\n")) {
		m := fenceLine.FindStringSubmatch(strings.TrimSpace(string(line)))
		at += len(line)
		switch {
		case mark == "" && m != nil:
			mark = m[1]
			out = append(out, fence{info: m[2], start: at - len(line)})
		case mark != "" && m != nil && m[2] == "" && strings.HasPrefix(m[1], mark):
			mark = ""
			out[len(out)-1].end = at
		case mark != "":
			last := &out[len(out)-1]
			last.text = append(last.text, line...)
		}
	}
	if mark != "" {
		return nil, errors.New("a fenced block that is not closed")
	}
	return out, nil
}

// pageFences returns the page's block of hook settings and its tools table,
// and refuses any other block and any other place that shows the hook's
// command: a reader could copy from it what no test compares.
func pageFences(page []byte) (settings, tools fence, err error) {
	all, err := fencesOf(page)
	if err != nil {
		return fence{}, fence{}, err
	}
	byInfo := map[string]fence{}
	for _, f := range all {
		if _, twice := byInfo[f.info]; twice || f.info != "json" && f.info != "yaml" {
			return fence{}, fence{}, fmt.Errorf("a %q block beside the hook settings and the tools table", f.info)
		}
		byInfo[f.info] = f
	}
	if len(byInfo) != 2 {
		return fence{}, fence{}, fmt.Errorf("%d fenced blocks, want the hook settings and the tools table", len(byInfo))
	}
	if strings.Contains(proseOf(page, all), "hook --profile ") {
		return fence{}, fence{}, errors.New("the hook's command outside the hook settings")
	}
	return byInfo["json"], byInfo["yaml"], nil
}

// proseOf is the page without the blocks fs.
func proseOf(page []byte, fs []fence) string {
	var b strings.Builder
	at := 0
	for _, f := range fs {
		b.Write(page[at:f.start])
		at = f.end
	}
	b.Write(page[at:])
	return b.String()
}

// prose is the page without its fenced blocks.
func prose(t *testing.T, page []byte) string {
	t.Helper()
	fs, err := fencesOf(page)
	if err != nil {
		t.Fatal(err)
	}
	return proseOf(page, fs)
}

// row is one row of a page's table, with the cells of the table's header.
type row struct{ header, cells []string }

func rowsOf(prose string) []row {
	var out []row
	var header []string
	for _, line := range strings.Split(prose, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			header = nil
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if header == nil {
			header = cells
		} else if strings.Trim(line, "|-: ") != "" {
			out = append(out, row{header, cells})
		}
	}
	return out
}

// timeoutMisses returns every length of time a table gives that is not the
// timeout p assumes, and a miss unless one row states that timeout.
func timeoutMisses(p *hookbridge.Profile, prose string) []string {
	want := strconv.Itoa(int(p.HookTimeout/time.Second)) + " seconds"
	var miss []string
	stated := 0
	for _, r := range rowsOf(prose) {
		if strings.HasPrefix(strings.ToLower(r.cells[0]), "hook timeout") {
			stated++
			check(&miss, len(r.cells) != 2 || r.cells[1] != want, "the timeout's row says %q, want %q", r.cells[1:], want)
		}
		for _, said := range duration.FindAllString(strings.Join(r.cells, " | "), -1) {
			check(&miss, said != want, "a table says %q of a hook that has %s", said, want)
		}
	}
	check(&miss, stated != 1, "%d rows state the hook's timeout, want one", stated)
	return miss
}

func TestEachBuiltInProfilesPageTabulatesItsTimeout(t *testing.T) {
	for _, pp := range profilePages(t) {
		text := prose(t, pp.raw)
		for _, m := range timeoutMisses(pp.profile, text) {
			t.Errorf("%s: %s", pp.path, m)
		}
		for name, planted := range map[string]string{
			"another timeout":       strings.ReplaceAll(text, "| 30 seconds |", "| 60 seconds |"),
			"no timeout":            strings.ReplaceAll(text, "| 30 seconds |", "| short |"),
			"a second row":          text + "\n| | |\n| --- | --- |\n| Hook timeout | 30 seconds |\n",
			"another in some table": text + "\n| | |\n| --- | --- |\n| A slow hook | ends after 60 seconds |\n",
		} {
			if len(timeoutMisses(pp.profile, planted)) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
	}
}

// classes reports whether the row gives what its first cell names an effect
// class: under a header that says so, or by a cell that opens with one.
func (r row) classes() bool {
	return slices.Contains(r.header, "Class") || slices.ContainsFunc(r.cells[1:], func(cell string) bool {
		_, ok := controlv1.EffectClass_value["EFFECT_CLASS_"+word.FindString(cell)]
		return ok && strings.HasPrefix(strings.Trim(cell, "`*"), word.FindString(cell))
	})
}

// rowClassMisses returns every tool a table of the page classes although the
// tools table, or another row, has classed it: a reader could take either.
func rowClassMisses(declared []suiteTool, prose string) []string {
	classed := map[string]bool{}
	for _, tool := range declared {
		classed[tool.Name] = true
	}
	var miss []string
	for _, r := range rowsOf(prose) {
		if !r.classes() {
			continue
		}
		var names []string
		for _, w := range word.FindAllString(r.cells[0], -1) {
			if classed[w] || strings.Contains(r.cells[0], "`"+w+"`") {
				names = append(names, w)
			}
		}
		for _, name := range names {
			check(&miss, classed[name], "a row classes %q, which is classed elsewhere: %q", name, r.cells)
			classed[name] = true
		}
	}
	return miss
}

func TestEachBuiltInProfilesPageClassesAToolOnce(t *testing.T) {
	for _, pp := range profilePages(t) {
		text := prose(t, pp.raw)
		declared, err := pageTools(pp.raw)
		if err != nil {
			t.Fatalf("%s: %v", pp.path, err)
		}
		for _, m := range rowClassMisses(declared, text) {
			t.Errorf("%s: %s", pp.path, m)
		}
		planted := map[string]string{
			"a new tool twice": "\n| Tool | Class |\n| --- | --- |\n| `new_tool` | `READ` |\n| `new_tool` | none fits |\n",
		}
		for _, tool := range declared {
			planted[tool.Name+" under Class"] = "\n| Tool | Class |\n| --- | --- |\n| `" + tool.Name + "` | see below |\n"
			planted[tool.Name+" under no header"] = "\n| | |\n| --- | --- |\n| " + tool.Name + ", always | `WRITE` |\n"
		}
		for name, table := range planted {
			if len(rowClassMisses(declared, text+table)) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
	}
}

// exampleMisses returns every way the page and the claims do not give the
// tools under a Class header as examples of those that start the hook, and
// the same ones: a reader who took the list for whole would declare too few.
func exampleMisses(p *hookbridge.Profile, prose string) []string {
	var tools []string
	for _, r := range rowsOf(prose) {
		if slices.Contains(r.header, "Class") {
			for _, m := range codeSpan.FindAllStringSubmatch(r.cells[0], -1) {
				tools = append(tools, m[1])
			}
		}
	}
	if len(tools) == 0 {
		return nil
	}
	var miss []string
	before, _, _ := strings.Cut(prose, "\n| Tool | Class |")
	lead := before[strings.LastIndex(strings.TrimSpace(before), "\n\n")+1:]
	check(&miss, !strings.Contains(strings.ToLower(lead), "among them"), "the tools under Class are not given as examples: %q", lead)
	at := slices.IndexFunc(p.Claims.Bypasses, func(c hookbridge.TextClaim) bool {
		return strings.Contains(c.Text, "any function tool") && strings.Contains(c.Text, "among them") &&
			!slices.ContainsFunc(tools, func(tool string) bool { return !slices.Contains(word.FindAllString(c.Text, -1), tool) })
	})
	check(&miss, at < 0, "no claim gives the tools %v as examples", tools)
	return miss
}

func TestEachBuiltInProfilesPageGivesItsOtherToolsAsExamples(t *testing.T) {
	judged := 0
	for _, pp := range profilePages(t) {
		text := prose(t, pp.raw)
		for _, m := range exampleMisses(pp.profile, text) {
			t.Errorf("%s: %s", pp.path, m)
		}
		if !strings.Contains(text, "| Tool | Class |") {
			continue
		}
		judged++
		for name, planted := range map[string]string{
			"a list given as whole": strings.Replace(text, "Among them", "They are these", 1),
			"a tool no claim names": strings.Replace(text, "| Tool | Class |\n| --- | --- |\n", "| Tool | Class |\n| --- | --- |\n| `new_tool` | none fits |\n", 1),
		} {
			if len(exampleMisses(pp.profile, planted)) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
	}
	if judged == 0 {
		t.Fatal("no page lists tools under Class, so none was checked")
	}
}

// openNumbers returns every whole number text gives in a sentence about open
// executions. A table's cell is read together with the first of its row.
func openNumbers(text string) []string {
	var sentences []string
	for _, r := range rowsOf(text) {
		for _, cell := range r.cells[1:] {
			sentences = append(sentences, r.cells[0]+" "+cell)
		}
	}
	for _, block := range blockStart.Split(tableLine.ReplaceAllString(text, ""), -1) {
		sentences = append(sentences, sentenceEnd.Split(block, -1)...)
	}
	var out []string
	for _, sentence := range sentences {
		if !openWords.MatchString(sentence) {
			continue
		}
		for _, w := range strings.Fields(sentence) {
			if w = strings.Trim(w, "`*.,;:()"); number.MatchString(w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// openBoundMisses returns every number text gives beside a run's open
// executions that is not the bound a run has by default.
func openBoundMisses(text string) []string {
	var miss []string
	for _, n := range openNumbers(text) {
		check(&miss, n != strconv.Itoa(enforce.DefaultMaxOpenPerRun), "says %s of the open executions, and a run may hold %d", n, enforce.DefaultMaxOpenPerRun)
	}
	return miss
}

func TestEachBuiltInProfilesPageStatesTheRunsOpenBound(t *testing.T) {
	for _, pp := range profilePages(t) {
		text := prose(t, pp.raw)
		if len(openNumbers(text)) == 0 {
			t.Errorf("%s: states no bound on open executions", pp.path)
		}
		for _, m := range openBoundMisses(text) {
			t.Errorf("%s: %s", pp.path, m)
		}
		for _, b := range pp.profile.Claims.Bypasses {
			for _, m := range openBoundMisses(b.Text) {
				t.Errorf("%s: a claim: %s", pp.profile.ID, m)
			}
		}
		for name, planted := range map[string]string{
			"another default":               strings.ReplaceAll(text, "16 by default", "17 by default"),
			"a number beside the right one": strings.Replace(text, "16 by default,", "16 by default, and may hold 64 open,", 1),
			"a sentence elsewhere":          text + "\n- A run may hold 64 open.\n",
			"a cell elsewhere":              text + "\n| | |\n| --- | --- |\n| Open executions | 64 |\n",
		} {
			if len(openBoundMisses(planted)) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
	}
}

// matchersIn returns every code span of prose that can only be a pattern: it
// holds a character no tool's name, path or command on a page does. A bare
// tool name given as a matcher reads as the tool, and is not found.
func matchersIn(prose string) []string {
	var out []string
	for _, m := range codeSpan.FindAllStringSubmatch(prose, -1) {
		if strings.ContainsAny(m[1], `^|*+?()\`) {
			out = append(out, m[1])
		}
	}
	return out
}

// matcherMisses returns every way pattern departs from "does not start with
// mcp__".
func matcherMisses(pattern string) []string {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return []string{err.Error()}
	}
	var miss []string
	for _, name := range namesAround("mcp__") {
		matched, want := re.MatchString(name), !strings.HasPrefix(name, "mcp__")
		check(&miss, matched != want, "the pattern %s matches %q: %v, want %v", pattern, name, matched, want)
	}
	return miss
}

// A page may offer a matcher that leaves the MCP tools to the gateway. It is
// written without lookahead, so it is easy to get wrong by one letter, and a
// tool it leaves out by mistake reaches no plane and no trail.
func TestTheMatcherThatLeavesOutMCPNamesNoOther(t *testing.T) {
	offered := 0
	for _, pp := range profilePages(t) {
		block, err := hooksBlock(pp.raw)
		if err != nil {
			t.Fatalf("%s: %v", pp.path, err)
		}
		for _, pattern := range matchersIn(prose(t, pp.raw)) {
			offered++
			for _, m := range matcherMisses(pattern) {
				t.Errorf("%s: %s", pp.path, m)
			}
			for event, groups := range block {
				if slices.ContainsFunc(groups, func(g hookGroup) bool { return g.Matcher != nil }) {
					t.Errorf("%s: %s has a matcher, and the page offers its pattern as the alternative to none", pp.path, event)
				}
			}
			for name, planted := range map[string]string{
				"no anchor":      strings.TrimPrefix(pattern, "^"),
				"another letter": strings.Replace(pattern, "[^m]", "[^mvs]", 1),
				"two names":      "Bash|apply_patch",
				"a lookahead":    "^(?!mcp__)",
			} {
				found := matchersIn(prose(t, slices.Concat(pp.raw, []byte("\n- Or set `"+planted+"`.\n"))))
				if !slices.Contains(found, planted) || len(matcherMisses(planted)) == 0 {
					t.Errorf("%s: a second pattern with %s is not reported", pp.path, name)
				}
			}
		}
	}
	if offered == 0 {
		t.Fatal("no page offers a pattern, so none was checked")
	}
}

// namesAround returns names that leave prefix at each of its letters: every
// start of it, the empty one and the whole among them, alone and followed by
// each character a tool's name holds, with and without more after that.
func namesAround(prefix string) []string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
	var names []string
	for n := range len(prefix) + 1 {
		if n > 0 {
			names = append(names, prefix[:n])
		}
		for _, c := range letters {
			names = append(names, prefix[:n]+string(c), prefix[:n]+string(c)+"_tool")
		}
	}
	return names
}
