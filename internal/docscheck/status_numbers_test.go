// Numbers a page states and the code behind them. A tie names a phrase of a
// page and what in the tree holds its number, and every number scanNumbers
// finds in the details of an implemented row is tied or set apart with a
// reason. A number the scan cannot tell from prose, such as a count in words
// or one in parentheses, is held only where a tie names it.
package docscheck

import (
	"fmt"
	"go/constant"
	"go/token"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// numberTie holds one number of a page to the constant behind it. where is a
// row of docs/status.md by its id, or another page by its path; phrase is the
// page's own words, wrapped lines joined, occurs there once and states one
// number; at names the constant as goConsts.value reads it; unit is what the
// phrase counts in.
type numberTie struct{ where, phrase, at, unit string }

func (n numberTie) String() string { return fmt.Sprintf("%s %q, tied to %s", n.where, n.phrase, n.at) }

// numberApart is a phrase whose number no constant holds, and why.
type numberApart struct{ row, phrase, reason string }

var numberTies = []numberTie{
	{"wire-contracts", "8 files", "len(api/proto/guardana/control/v1/*.proto)", "count"},
	{"wire-contracts", "2 files each", "len(api/proto/guardana/control/observe/v1/*.proto)", "count"},
	{"wire-contracts", "2 files each", "len(api/proto/guardana/control/finding/v1/*.proto)", "count"},
	{"decision-kernel", "25 fixtures", "len(testdata/policy/fixtures/*.json)", "count"},
	{"starter-packs", "`maxStaleSeconds` is 3600", "examples/starter-packs/*/policy.json#bundle.maxStaleSeconds", "count"},
	{"policy-floor", "8192 bytes", "internal/policystate/dir.go#maxFileBytes", "bytes"},
	{"policy-floor", "73728", "internal/policystate/marker.go#maxMarkerBytes", "bytes"},
	{"policy-floor", "32 bundle ids", "internal/policystate/marker.go#MaxBundleIDs", "count"},
	{"policy-floor", "32 roster ids", "internal/policystate/authority.go#MaxRosterIDs", "count"},
	{"policy-floor", "32 route ids", "internal/policystate/route.go#MaxRouteIDs", "count"},
	{"policy-floor", "256 bytes", "internal/policystate/format.go#MaxReasonBytes", "bytes"},
	{"policy-refresh", "2 MiB", "internal/policywatch/read.go#MaxBundleFileBytes", "MiB"},
	{"policy-refresh", "100 parts per million", "internal/policywatch/clock.go#markDriftPPM", "count"},
	{"external-pdp", "up to 64 KiB", "adapters/authzen/client.go#maxAnswerBytes", "KiB"},
	{"external-pdp", "past 64 KiB", "adapters/authzen/client.go#maxAnswerBytes", "KiB"},
	{"external-pdp", "the 64 KiB", "adapters/authzen/client.go#maxAnswerBytes", "KiB"},
	{"external-pdp", "32 bytes", "adapters/authzen/client.go#maxNamedEncodingBytes", "bytes"},
	{"external-pdp", "65,536 bytes", "adapters/authzen/client.go#maxHeaderBytes", "bytes"},
	{"external-pdp", "sixteen interim answers", "adapters/authzen/identity.go#maxInterim", "count"},
	{"external-pdp", "one second from its start", "adapters/authzen/connection.go#connectMargin", "seconds"},
	{"external-pdp", "90 seconds", "adapters/authzen/client.go#New.IdleConnTimeout", "seconds"},
	{"external-pdp", "one second; while", "adapters/authzen/connection.go#connectMargin", "seconds"},
	{"mcp-gateway", "at most 1 MiB", "internal/healthanswer/read.go#MaxBytes", "MiB"},
	{"mcp-gateway", "the answer's 1 MiB", "internal/healthanswer/read.go#MaxBytes", "MiB"},
	{"mcp-gateway", "5m", "internal/gatewayconfig/fields.go#durationField(upstream.list_refresh)", "minutes"},
	{"mcp-gateway", "10s", "internal/gatewayconfig/check.go#minListRefresh", "seconds"},
	{"mcp-gateway", "24h", "internal/gatewayconfig/check.go#maxListRefresh", "hours"},
	{"mcp-gateway", "tried three times", "adapters/mcp/watch.go#readTries", "count"},
	{"mcp-gateway", "1 second", "adapters/mcp/watch.go#steadyPace.first", "seconds"},
	{"mcp-gateway", "1 minute", "adapters/mcp/watch.go#steadyPace.most", "minutes"},
	{"mcp-gateway", "256 definitions", "adapters/mcp/manifest.go#handedAtOnce", "count"},
	{"mcp-gateway", "256 KiB", "adapters/mcp/manifest.go#handedBytes", "KiB"},
	{"credential-echo", "8 bytes", "internal/secretscan/secretscan.go#MinMaybeBytes", "bytes"},
	{"credential-echo", "8 characters", "internal/secretscan/spell.go#minBase64Core", "count"},
	{"credential-echo", "400 digits", "internal/secretscan/number.go#maxIntegerDigits", "count"},
	{"enforce-client", "262144 bytes", "internal/enforceclient/client.go#MaxAnswerBytes", "bytes"},
	{"enforce-client", "1024 errors", "internal/enforceclient/notsent.go#maxToolErrors", "count"},
	{"typescript-client", "32 bytes", "clients/typescript/src/webhook.ts#MIN_SECRET_BYTES", "bytes"},
	{"typescript-client", "300 s", "clients/typescript/src/webhook.ts#RECEIVER_WINDOW_SECONDS", "seconds"},
	{"trail-checkpoints", "100,000 checkpoints", "internal/evidence/checkpoint/report.go#MaxCheckpoints", "count"},
	{"trail-checkpoints", "1,000,000 events", "internal/evidence/checkpoint/report.go#MaxEvents", "count"},
	{"trail-collector", "10,000 sealed segments", "internal/segmentlog/manifest.go#MaxSegments", "count"},
	{"trail-collector", "ten seconds", "cmd/" + brand.Gateway + "/collect.go#collectShutdown", "seconds"},
	{"evidence-export", "100,000 records", "internal/trailfile/export.go#MaxExportLimit", "count"},
	{"trust-roster", "7 days", "internal/trust/format.go#MaxLifetime", "days"},
	{"trust-roster", "64 keys", "internal/trust/format.go#MaxKeys", "count"},
	{"trust-roster", "32 grants", "internal/trust/format.go#MaxGrants", "count"},
	{"trust-roster", "65536 bytes", "internal/trust/format.go#MaxBodyBytes", "bytes"},
	{"trust-roster", "98304", "internal/trust/format.go#MaxFileBytes", "bytes"},
	{"trust-roster", "20480 bytes", "internal/operators/authenticate.go#MaxStatementBytes", "bytes"},
	{"trust-roster", "30 seconds", "internal/operators/bound.go#MaxTimeout", "seconds"},
	{"trust-roster", "256 calls", "internal/operators/bound.go#MaxInFlight", "count"},

	{"docs/concepts/mcp-gateway.md", "after 10 seconds", "adapters/mcp/watch.go#steadyPace.opening", "seconds"},
	{"docs/reference/mcp-coverage.md", "gets 30 seconds", "adapters/mcp/config.go#DefaultBodyTimeout", "seconds"},
	{"docs/reference/mcp-coverage.md", "and 30 seconds", "adapters/mcp/config.go#DefaultBodyTimeout", "seconds"},
	{"docs/reference/mcp-coverage.md", "64 KiB slice", "adapters/mcp/listener.go#writeSlice", "KiB"},
	{"docs/reference/configuration.md", "own bound of `30s`", "adapters/mcp/list.go#DefaultListTimeout", "seconds"},
	{"docs/reference/configuration.md", "the adapter's own `30s`", "adapters/mcp/list.go#DefaultListTimeout", "seconds"},
	{"docs/guides/watch-a-plane-without-a-collector.md", "up to ten seconds",
		"cmd/" + brand.Gateway + "/collect.go#collectShutdown", "seconds"},
}

var numbersApart = []numberApart{
	{"decision-kernel", "10 000-case", "the size of a property's run, which the property's own test counts"},
	{"external-pdp", "320 bytes", "what the HTTP library adds to the bound it is given; no code of this module holds it"},
	{"external-pdp", "about 4 KiB", "the HTTP library's default read buffer, which the adapter does not set"},
	{"mcp-gateway", "15 MiB", "the size of the definition in one measurement, not a bound"},
	{"mcp-gateway", "0.6 seconds", "what one measurement took, not a bound; no test holds the figure"},
	{"quality-gate", "0 hides", "a process's exit status, not a count"},
	{"benchmarks", "1000 rules", "a size a benchmark is run at, not a bound"},
}

// numberUnit is a unit's size, in bytes, nanoseconds or ones, and whether it
// measures time.
type numberUnit struct {
	size     int64
	duration bool
}

var numberUnits = map[string]numberUnit{
	"count": {1, false}, "bytes": {1, false},
	"KiB": {1 << 10, false}, "MiB": {1 << 20, false}, "GiB": {1 << 30, false},
	"KB": {1e3, false}, "MB": {1e6, false}, "GB": {1e9, false},
	"milliseconds": {1e6, true}, "seconds": {1e9, true}, "minutes": {60e9, true},
	"hours": {3600e9, true}, "days": {86400e9, true},
}

// unitSpellings maps a lowercase spelling to the unit it writes.
var unitSpellings = map[string]string{
	"byte": "bytes", "bytes": "bytes", "kib": "KiB", "mib": "MiB", "gib": "GiB", "kb": "KB", "mb": "MB", "gb": "GB",
	"record": "count", "records": "count", "entry": "count", "entries": "count",
	"ms": "milliseconds", "millisecond": "milliseconds", "milliseconds": "milliseconds",
	"s": "seconds", "second": "seconds", "seconds": "seconds", "m": "minutes", "minute": "minutes", "minutes": "minutes",
	"h": "hours", "hour": "hours", "hours": "hours", "d": "days", "day": "days", "days": "days",
}

var numberWords = map[string]int64{"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6,
	"seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14,
	"fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19, "twenty": 20, "thirty": 30,
	"forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90}

var (
	digitsPattern = `(?:[0-9]{1,3}(?: [0-9]{3})+|[0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?)`
	unitPattern   = `(?:` + strings.Join(sortedKeys(unitSpellings), "|") + `)`
	// statedNumber is any number of a tie's phrase, in digits or in words,
	// and its unit where one follows.
	statedNumber = regexp.MustCompile(`(?i)\b(?:(` + digitsPattern + `)|(` + strings.Join(sortedKeys(numberWords), "|") + `)\b)(?:[ -]?(` + unitPattern + `))?\b`)
)

// numberCheck is what the check reads: the tree, its module path, the status
// page and its rows, the ties and the numbers set apart.
type numberCheck struct {
	consts goConsts
	status []string
	rows   []componentRow
	ties   []numberTie
	apart  []numberApart
}

func (c numberCheck) problems() []string {
	var problems []string
	claimed := map[string][][]int{}
	for _, tie := range c.ties {
		text, err := c.text(tie.where)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", tie, err))
			continue
		}
		at := occurrences(text, tie.phrase)
		switch {
		case len(at) == 0:
			problems = append(problems, fmt.Sprintf("%s: the phrase does not occur there", tie))
		case len(at) > 1:
			problems = append(problems, fmt.Sprintf("%s: the phrase occurs %d times there, want once", tie, len(at)))
		}
		claimed[tie.where] = append(claimed[tie.where], at...)
		if err := c.disagreement(tie); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", tie, err))
		}
	}
	for _, a := range c.apart {
		text := c.rowText(a.row)
		at := occurrences(text, a.phrase)
		if !slices.ContainsFunc(scanNumbers(text), within(at)) {
			problems = append(problems, fmt.Sprintf("%s %q is set apart and matches no number of the row", a.row, a.phrase))
		}
		if len(at) > 1 {
			problems = append(problems, fmt.Sprintf("%s %q is set apart and occurs %d times there, want once", a.row, a.phrase, len(at)))
		}
		if a.reason == "" {
			problems = append(problems, fmt.Sprintf("%s %q is set apart for no reason", a.row, a.phrase))
		}
		claimed[a.row] = append(claimed[a.row], at...)
	}
	return append(problems, c.unclaimed(claimed)...)
}

// unclaimed is the reverse scan: every number found in an implemented row's
// details stands inside a phrase that claims it.
func (c numberCheck) unclaimed(claimed map[string][][]int) []string {
	var problems []string
	read := 0
	for _, r := range c.rows {
		if r.label != "implemented" {
			continue
		}
		text := c.rowText(r.id)
		for _, hit := range scanNumbers(text) {
			read++
			if !within(claimed[r.id])(hit) {
				problems = append(problems, fmt.Sprintf("%s states %q, which no tie and no exception claims: ...%s...",
					r.id, text[hit[0]:hit[1]], around(text, hit)))
			}
		}
	}
	if read == 0 {
		problems = append(problems, "the scan read no number in any implemented row")
	}
	return problems
}

// disagreement says how the phrase's number and the constant differ, or what
// kept either from being read.
func (c numberCheck) disagreement(tie numberTie) error {
	unit, ok := numberUnits[tie.unit]
	if !ok {
		return fmt.Errorf("%q is no unit", tie.unit)
	}
	n, err := numberIn(tie.phrase, tie.unit)
	if err != nil {
		return err
	}
	v, err := c.consts.value(tie.at)
	if err != nil {
		return err
	}
	if v.duration != unit.duration {
		return fmt.Errorf("the page counts %s and the constant is %v, duration %t", tie.unit, v.n, v.duration)
	}
	stated := constant.BinaryOp(constant.MakeInt64(n), token.MUL, constant.MakeInt64(unit.size))
	if !constant.Compare(stated, token.EQL, v.n) {
		return fmt.Errorf("the page states %d %s, which is %v, and the constant is %v", n, tie.unit, stated, v.n)
	}
	return nil
}

// numberIn is the one number phrase states, which has to be written in unit;
// one with no unit after it counts bytes or things.
func numberIn(phrase, unit string) (int64, error) {
	found := statedNumber.FindAllStringSubmatch(phrase, -1)
	if len(found) != 1 {
		return 0, fmt.Errorf("the phrase states %d numbers, want one", len(found))
	}
	digits, word, spelled := found[0][1], found[0][2], strings.ToLower(found[0][3])
	written := unitSpellings[spelled]
	if written != unit && (spelled != "" || unit != "count" && unit != "bytes") {
		return 0, fmt.Errorf("the phrase writes the unit %q, and the tie says %s", spelled, unit)
	}
	if word != "" {
		return numberWords[strings.ToLower(word)], nil
	}
	return strconv.ParseInt(strings.NewReplacer(",", "", " ", "").Replace(digits), 10, 64)
}

// text is the prose of a tie's page: a row's details, or another page whole.
func (c numberCheck) text(where string) (string, error) {
	if !strings.Contains(where, "/") {
		if !slices.ContainsFunc(c.rows, func(r componentRow) bool { return r.id == where }) {
			return "", fmt.Errorf("docs/status.md has no row %s", where)
		}
		return c.rowText(where), nil
	}
	page, err := fs.ReadFile(c.consts.fsys, where)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(page), "\n")
	live := liveLines(lines)
	for i := range lines {
		if !live[i] {
			lines[i] = ""
		}
	}
	return joined(lines), nil
}

func (c numberCheck) rowText(row string) string { return joined(detailsProse(c.status, row)) }

// joined is the lines as a reader reads them on: a wrapped phrase is whole.
func joined(lines []string) string {
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// occurrences finds phrase in text where it is no part of a longer word or
// number: "4 KiB" does not occur in "64 KiB", nor "at most 8" in "at most 8,192".
func occurrences(text, phrase string) [][]int {
	var found [][]int
	if phrase == "" {
		return nil
	}
	for from := 0; ; {
		i := strings.Index(text[from:], phrase)
		if i < 0 {
			return found
		}
		start := from + i
		end := start + len(phrase)
		if !joins(text, start) && !joins(text, end) {
			found = append(found, []int{start, end})
		}
		from = start + 1
	}
}

var (
	endsInWord   = regexp.MustCompile(`(?:[0-9A-Za-z_]|[0-9][.,])$`)
	startsAsWord = regexp.MustCompile(`^(?:[0-9A-Za-z_]|[.,][0-9])`)
)

// joins reports whether the text runs on across at as one word or number.
func joins(text string, at int) bool {
	return endsInWord.MatchString(text[:at]) && startsAsWord.MatchString(text[at:])
}

func within(spans [][]int) func([]int) bool {
	return func(hit []int) bool {
		return slices.ContainsFunc(spans, func(s []int) bool { return s[0] <= hit[0] && hit[1] <= s[1] })
	}
}

// around is the hit with a little of the text either side of it.
func around(text string, hit []int) string {
	return strings.ToValidUTF8(text[max(0, hit[0]-40):min(len(text), hit[1]+40)], "")
}

func numbersOf(t *testing.T) numberCheck {
	t.Helper()
	fsys := repoFS(t)
	status := readLines(t, fsys, "docs/status.md")
	rows, problems := statusComponents(status, minComponentRows)
	report(t, "docs/status.md", problems)
	return numberCheck{consts: goConsts{fsys: fsys, module: moduleOf(t, repoRoot(t))},
		status: status, rows: rows, ties: numberTies, apart: numbersApart}
}

func TestANumberOnAPageIsTheCodesConstant(t *testing.T) {
	for _, p := range numbersOf(t).problems() {
		t.Error(p)
	}
}
