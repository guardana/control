package docscheck

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// plantedFS is a tree with files of its own over base; without a base it
// holds those files alone.
type plantedFS struct {
	base  fs.FS
	files map[string]string
}

func (p plantedFS) Open(name string) (fs.File, error) {
	planted := fstest.MapFS{}
	for file, text := range p.files {
		planted[file] = fixtureFile(text)
	}
	if _, ok := p.files[name]; ok || p.base == nil {
		return planted.Open(name)
	}
	return p.base.Open(name)
}

const (
	numbersPage = `## Details

### held

A file is at most 64 KiB, a list at most
1,024 entries, and a reader waits ` + "`30s`" + `. The largest seen took 12 minutes.

Promotion checklist:

- bounds: ` + "`internal/a` `a name of 9 bytes`" + `

### later

A key lives 7 days.
`
	numbersCode = `package a

import "time"

const (
	maxFile = 64 << 10
	maxList = 1024
	maxWait = 30 * time.Second
	maxLife = 7 * 24 * time.Hour
)
`
	numbersGuide = "# Guide\n\nIt stops after ten seconds.\n\n<!-- It stops after 11 seconds. -->\n"
)

// numbersFixture is a page, its rows and the code behind it, with every
// number claimed. Each case below changes one of them.
type numbersFixture struct {
	page, code, guide string
	label             string
	ties              []numberTie
	apart             []numberApart
}

func newNumbersFixture() numbersFixture {
	return numbersFixture{
		page: numbersPage, code: numbersCode, guide: numbersGuide, label: "experimental",
		ties: []numberTie{
			{"held", "at most 64 KiB", "internal/a/a.go#maxFile", "KiB"},
			{"held", "at most 1,024 entries", "internal/a/a.go#maxList", "count"},
			{"held", "waits `30s`", "internal/a/a.go#maxWait", "seconds"},
			{"docs/guide.md", "after ten seconds", "internal/b/b.go#stop", "seconds"},
		},
		apart: []numberApart{{"held", "took 12 minutes", "a measured figure"}},
	}
}

func (f numbersFixture) problems() []string {
	return numberCheck{
		consts: goConsts{module: fixtureModule, fsys: plantedFS{files: map[string]string{
			"internal/a/a.go": f.code,
			"internal/b/b.go": "package b\n\nimport \"time\"\n\nconst stop = 10 * time.Second\n",
			"docs/guide.md":   f.guide,
		}}},
		status: strings.Split(f.page, "\n"),
		rows:   []componentRow{{id: "held", label: "implemented"}, {id: "later", label: f.label}},
		ties:   f.ties, apart: f.apart,
	}.problems()
}

// Each case is a disagreement the check must name, and the only one.
func TestTheNumbersCheckNamesWhatDisagrees(t *testing.T) {
	if p := newNumbersFixture().problems(); len(p) != 0 {
		t.Fatalf("the base the cases change does not pass: %q", p)
	}
	replace := func(s *string, from, to string) {
		if !strings.Contains(*s, from) {
			t.Fatalf("the case changes nothing: %q is not there", from)
		}
		*s = strings.Replace(*s, from, to, 1)
	}
	page := func(from, to string) func(*numbersFixture) {
		return func(f *numbersFixture) { replace(&f.page, from, to) }
	}
	code := func(from, to string) func(*numbersFixture) {
		return func(f *numbersFixture) { replace(&f.code, from, to) }
	}
	tie := func(n int, change func(*numberTie)) func(*numbersFixture) {
		return func(f *numbersFixture) { change(&f.ties[n]) }
	}
	const file = `held "at most 64 KiB", tied to internal/a/a.go#maxFile: `
	for name, c := range map[string]struct {
		change func(*numbersFixture)
		want   []string
	}{
		"the constant changed": {code("64 << 10", "65 << 10"),
			[]string{file + "the page states 64 KiB, which is 65536, and the constant is 66560"}},
		"a duration changed": {code("30 * time.Second", "30 * time.Minute"),
			[]string{"held \"waits `30s`\", tied to internal/a/a.go#maxWait: the page states 30 seconds, which is 30000000000, and the constant is 1800000000000"}},
		"the phrase changed": {page("at most 64 KiB", "at most 32 KiB"),
			[]string{file + "the phrase does not occur there", `held states "32 KiB", which no tie and no exception claims`}},
		"the phrase and the tie changed, not the constant": {func(f *numbersFixture) {
			replace(&f.page, "at most 64 KiB", "at most 32 KiB")
			f.ties[0].phrase = "at most 32 KiB"
		}, []string{"the page states 32 KiB, which is 32768, and the constant is 65536"}},
		"a new number in an implemented row": {page("The largest", "It keeps 5 days. The largest"),
			[]string{`held states "5 days", which no tie and no exception claims`}},
		"a new number in a code span": {page("The largest", "It keeps `1h30m`. The largest"),
			[]string{`held states "1h30m", which no tie and no exception claims`}},
		"a claimed number stated again elsewhere in the row": {page("The largest", "It keeps 64 KiB. The largest"),
			[]string{`held states "64 KiB", which no tie and no exception claims`}},
		"a tie's phrase stated twice": {page("The largest", "A reader waits `30s`. The largest"),
			[]string{"the phrase occurs 2 times there, want once"}},
		"a row turned implemented": {func(f *numbersFixture) { f.label = "implemented" },
			[]string{`later states "7 days", which no tie and no exception claims`}},
		"the constant gone": {code("maxFile", "maxBody"),
			[]string{file + "internal/a/a.go declares no constant maxFile"}},
		"an expression the evaluator cannot read": {code("64 << 10", "1<<16 + 0"),
			[]string{file + "internal/a/a.go: cannot read the expression 1 << 16 + 0"}},
		"an exception that matches nothing": {func(f *numbersFixture) {
			f.apart = append(f.apart, numberApart{"held", "took 13 minutes", "a measured figure"})
		}, []string{`held "took 13 minutes" is set apart and matches no number of the row`}},
		"an exception over words with no number": {func(f *numbersFixture) {
			f.apart = append(f.apart, numberApart{"held", "The largest seen", "a measured figure"})
		}, []string{`held "The largest seen" is set apart and matches no number of the row`}},
		"an exception's phrase stated twice": {page("The largest", "The first took 12 minutes. The largest"),
			[]string{`held "took 12 minutes" is set apart and occurs 2 times there, want once`}},
		"an exception without a reason": {func(f *numbersFixture) { f.apart[0].reason = "" },
			[]string{`held "took 12 minutes" is set apart for no reason`}},
		"a tie to a row the page lacks": {tie(0, func(n *numberTie) { n.where = "gone" }),
			[]string{"docs/status.md has no row gone", `held states "64 KiB", which no tie and no exception claims`}},
		"a tie to a page that is gone": {tie(3, func(n *numberTie) { n.where = "docs/gone.md" }),
			[]string{`docs/gone.md "after ten seconds", tied to internal/b/b.go#stop: `}},
		"another page's phrase changed": {func(f *numbersFixture) { replace(&f.guide, "ten", "nine") },
			[]string{`docs/guide.md "after ten seconds", tied to internal/b/b.go#stop: the phrase does not occur there`}},
		"another page's phrase only in a comment": {tie(3, func(n *numberTie) { n.phrase = "after 11 seconds" }),
			[]string{"the phrase does not occur there", "the page states 11 seconds"}},
		"a phrase with two numbers": {tie(0, func(n *numberTie) { n.phrase = "at most 64 KiB, a list at most 1,024 entries" }),
			[]string{"the phrase states 2 numbers, want one"}},
		"a tie in another unit than the page's": {tie(0, func(n *numberTie) { n.unit = "MiB" }),
			[]string{`the phrase writes the unit "kib", and the tie says MiB`}},
		"a tie in no unit": {tie(0, func(n *numberTie) { n.unit = "pages" }),
			[]string{`"pages" is no unit`}},
		"a size tied to a duration": {tie(0, func(n *numberTie) { n.at = "internal/a/a.go#maxWait" }),
			[]string{"the page counts KiB and the constant is 30000000000, duration true"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNumbersFixture()
			c.change(&f)
			got := f.problems()
			if len(got) != len(c.want) {
				t.Errorf("%d problems, want %d: %q", len(got), len(c.want), got)
			}
			for _, want := range c.want {
				if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, want) }) {
					t.Errorf("no problem says %q; got %q", want, got)
				}
			}
		})
	}
}

// A page whose rows hold no number, or none the scan reads, proves nothing.
func TestANumbersScanThatReadsNothingIsAProblem(t *testing.T) {
	got := numberCheck{rows: []componentRow{{id: "held", label: "implemented"}}}.problems()
	if want := []string{"the scan read no number in any implemented row"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWhatTheNumbersScanReads(t *testing.T) {
	for text, want := range map[string][]string{
		"64 KiB, 2 MiB and 1 GiB":                     {"64 KiB", "2 MiB", "1 GiB"},
		"1 byte, 1,000,000 records, 3 entries":        {"1 byte", "1,000,000 records", "3 entries"},
		"30 seconds, 5 minutes, 2 hours, 7 days":      {"30 seconds", "5 minutes", "2 hours", "7 days"},
		"`30s`, `5m`, `24h`, `1h30m` and `250ms`":     {"30s", "5m", "24h", "1h30m", "250ms"},
		"within 300 s, a 30-second wait, 1KiB":        {"300 s", "30-second", "1KiB"},
		"1.5 MiB":                                     {"1.5 MiB"},
		"10, 100 and 1000 rules, ADR-0042, `v1beta1`": nil,
		"TestAtMost256Bytes, ten seconds":             nil,
	} {
		if got := scannedNumber.FindAllString(text, -1); !slices.Equal(got, want) {
			t.Errorf("%q: read %q, want %q", text, got, want)
		}
	}
}

func TestAPhraseOccursOnlyWhole(t *testing.T) {
	for _, c := range []struct {
		text, phrase string
		want         int
	}{
		{"at most 64 KiB", "64 KiB", 1},
		{"at most 64 KiB", "4 KiB", 0},
		{"at most 1.5 MiB", "5 MiB", 0},
		{"at most 8,192 of them", "at most 8", 0},
		{"at most 8, or fewer", "at most 8", 1},
		{"at most 98304", "at most 9830", 0},
		{"8 bytes and 8 bytes", "8 bytes", 2},
		{"8 bytes", "", 0},
	} {
		if got := len(occurrences(c.text, c.phrase)); got != c.want {
			t.Errorf("%q occurs %d times in %q, want %d", c.phrase, got, c.text, c.want)
		}
	}
}

// Every tie is held to its constant: with another number on the page and in
// the tie alike, the constant disagrees.
func TestEveryTieIsHeldToItsConstant(t *testing.T) {
	base := numbersOf(t)
	if len(base.ties) == 0 {
		t.Fatal("the table is empty")
	}
	for _, tie := range base.ties {
		other := tie
		other.phrase = statedNumber.ReplaceAllStringFunc(tie.phrase, anotherNumber)
		c := base
		c.ties = []numberTie{other}
		if strings.Contains(tie.where, "/") {
			page := joined(readLines(t, base.consts.fsys, tie.where))
			c.consts.fsys = plantedFS{base: base.consts.fsys, files: map[string]string{
				tie.where: strings.ReplaceAll(page, tie.phrase, other.phrase)}}
		} else {
			c.status = []string{"## Details", "### " + tie.where,
				strings.ReplaceAll(base.rowText(tie.where), tie.phrase, other.phrase)}
		}
		got := c.problems()
		if !slices.ContainsFunc(got, func(p string) bool {
			return strings.HasPrefix(p, other.String()+": the page states ") && strings.Contains(p, "and the constant is ")
		}) || slices.Contains(got, other.String()+": the phrase does not occur there") {
			t.Errorf("%s: no problem names the constant; got %q", other, got)
		}
	}
}

// anotherNumber is a stated number with a digit before it, or the word one
// below it.
func anotherNumber(number string) string {
	word, _, _ := strings.Cut(number, " ")
	if i := slices.Index(numberWords, word); i > 0 {
		return numberWords[i-1] + number[len(word):]
	}
	return "9" + number
}
