package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// budget is the byte bound on one upstream list, written out so a change of
// the constant is seen here.
const budget = 16 * 1024 * 1024

// listPages answers one page of items per call, in order.
func listPages[T any](pages ...[]T) func(context.Context, string) ([]T, string, error) {
	n := 0
	return func(context.Context, string) ([]T, string, error) {
		n++
		if n == len(pages) {
			return pages[n-1], "", nil
		}
		return pages[n-1], "more", nil
	}
}

// more is the size of the cursor listPages gives between two pages, which
// takes its own part of the budget.
const more = len(`"more"`)

// quoted is a string whose JSON is n bytes, quotes included.
func quoted(n int) string { return strings.Repeat("a", n-2) }

// TestReadAllBoundsBytes: the byte budget at the input where removing it, or
// counting another way, changes the answer.
func TestReadAllBoundsBytes(t *testing.T) {
	for name, tc := range map[string]struct {
		pages   [][]string
		refused bool
	}{
		"one item of exactly the budget":        {[][]string{{quoted(budget)}}, false},
		"one item a byte over":                  {[][]string{{quoted(budget + 1)}}, true},
		"two items of one page at the budget":   {[][]string{{quoted(budget / 2), quoted(budget / 2)}}, false},
		"two items of one page a byte over":     {[][]string{{quoted(budget / 2), quoted(budget/2 + 1)}}, true},
		"two pages at the budget":               {[][]string{{quoted(budget / 2)}, {quoted(budget/2 - more)}}, false},
		"two pages a byte over together":        {[][]string{{quoted(budget / 2)}, {quoted(budget/2 - more + 1)}}, true},
		"HTML at the budget":                    {[][]string{{strings.Repeat("<>&", (budget-2)/3)}}, false},
		"HTML over the budget":                  {[][]string{{strings.Repeat("<", budget-1)}}, true},
		"line separators at the budget":         {[][]string{{strings.Repeat("\u2028\u2029", (budget-2)/6)}}, false},
		"a backslash before the text of escape": {[][]string{{strings.Repeat(`\u003c`, (budget-2)/7)}}, false},
		"the same a character over":             {[][]string{{strings.Repeat(`\u003c`, (budget-2)/7+1)}}, true},
	} {
		got, err := readAll(context.Background(), listPages(tc.pages...))
		if tc.refused != errors.Is(err, ErrListBound) || !tc.refused && (err != nil || len(got) == 0) {
			t.Errorf("%s: %d items, %v; want refused %v", name, len(got), err, tc.refused)
		}
	}
}

// TestADefinitionsMarkupCountsAsSent: the library's own encoding of a tool's
// annotations escapes HTML whatever its caller asks, and a title full of it
// still counts one byte a character.
func TestADefinitionsMarkupCountsAsSent(t *testing.T) {
	tool := &mcp.Tool{
		Name: "t", Description: strings.Repeat("<", budget/2),
		Annotations: &mcp.ToolAnnotations{Title: strings.Repeat("<", budget/4)},
	}
	if _, err := readAll(context.Background(), listPages([]*mcp.Tool{tool})); err != nil {
		t.Errorf("a definition of three quarters of the budget in markup: %v", err)
	}
}

// TestAListThatCannotBeMeasuredIsRefused: an item with no JSON has no size,
// and is refused rather than counted as nothing.
func TestAListThatCannotBeMeasuredIsRefused(t *testing.T) {
	if got, err := readAll(context.Background(), listPages([]any{make(chan int)})); err == nil {
		t.Errorf("an item with no JSON was kept: %v", got)
	}
}
