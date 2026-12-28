package docscheck

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	// numberWithUnit is a number and a unit of size, time or records, or a
	// duration of several units, such as 1h30m.
	numberWithUnit = regexp.MustCompile(`(?i)\b(?:(?:` + digitsPattern + `|(?:` + scannedWords() + `)\b)[ -]?` + unitPattern + `|(?:[0-9]+(?:ms|s|m|h)){2,})\b`)
	// countedNumber is a number in digits and the word after it, whatever it
	// counts.
	countedNumber = regexp.MustCompile(`(?i)\b` + digitsPattern + `[ -]([a-z]+)`)
	// boundedNumber is a number after words that make it a bound, with or
	// without a unit.
	boundedNumber = regexp.MustCompile("(?i)\\b(?:at most|at least|up to|more than|less than|fewer than|under|past) `?(" +
		digitsPattern + "|" + scannedWords() + ")\\b")
	// insideName is the text before digits that belong to a name, a path or a
	// version: ADR-0001, HTTP/2, 0.24.0. A range, such as 1-10, is none.
	insideName = regexp.MustCompile(`(?:[A-Za-z_][./:-]|[0-9][./:])$`)
	// countsNothing are words that can follow a number and name nothing it
	// counts.
	countsNothing = []string{"a", "an", "and", "of", "on", "or", "the", "to"}
)

// scannedWords is the pattern of the number words the scan reads: "one" is an
// article more often than a number.
func scannedWords() string {
	words := slices.DeleteFunc(sortedKeys(numberWords), func(w string) bool { return numberWords[w] < 2 })
	return strings.Join(words, "|")
}

// scanNumbers finds every number of text a page has to answer for, in order.
func scanNumbers(text string) [][]int {
	ends := map[int]int{}
	add := func(start, end int) { ends[start] = max(ends[start], end) }
	for _, m := range numberWithUnit.FindAllStringIndex(text, -1) {
		add(m[0], m[1])
	}
	for _, m := range boundedNumber.FindAllStringSubmatchIndex(text, -1) {
		add(m[2], m[3])
	}
	for _, m := range countedNumber.FindAllStringSubmatchIndex(text, -1) {
		if !insideName.MatchString(text[:m[0]]) && !slices.Contains(countsNothing, strings.ToLower(text[m[2]:m[3]])) {
			add(m[0], m[1])
		}
	}
	var found [][]int
	for _, start := range slices.Sorted(maps.Keys(ends)) {
		found = append(found, []int{start, ends[start]})
	}
	return found
}

func TestWhatTheNumbersScanReads(t *testing.T) {
	for text, want := range map[string][]string{
		"64 KiB, 2 MiB and 1 GiB":                  {"64 KiB", "2 MiB", "1 GiB"},
		"1 byte, 1,000,000 records, 3 entries":     {"1 byte", "1,000,000 records", "3 entries"},
		"30 seconds, 5 minutes, 2 hours, 7 days":   {"30 seconds", "5 minutes", "2 hours", "7 days"},
		"`30s`, `5m`, `24h`, `1h30m` and `250ms`":  {"30s", "5m", "24h", "1h30m", "250ms"},
		"within 300 s, a 30-second wait, 1KiB":     {"300 s", "30-second", "1KiB"},
		"1.5 MiB":                                  {"1.5 MiB"},
		"at 10,000 sealed segments":                {"10,000 sealed"},
		"1024 errors, a 10 000-case run, 1-10 ids": {"1024 errors", "10 000-case", "10 ids"},
		"10, 100 and 1000 rules":                   {"1000 rules"},
		"a marker at most 73728, up to `512`":      {"73728", "512"},
		"at most 5 of them, at least 6":            {"5", "6"},
		"waits ten seconds, a fifty-second wait":   {"ten seconds", "fifty-second"},
		"At most sixteen answers, up to one, tens": {"sixteen"},
		"ADR-0042 asked, HTTP/2 that, a/0017-an":   nil,
		"0.24.0 wrote, `v1beta1`, SHA-256 digests": nil,
		"1970 to 9999, version 1 of it, 401 a":     nil,
		"TestAtMost256Bytes, twelve cases (43)":    nil,
		"a rule over six trees, tried three times": nil,
	} {
		var got []string
		for _, hit := range scanNumbers(text) {
			got = append(got, text[hit[0]:hit[1]])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: read %q, want %q", text, got, want)
		}
	}
}
