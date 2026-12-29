package coverage_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/guardana/control/internal/coverage"
)

// TestTheLinesReaderTakes100000LinesAndNoMore: the summary is one of them, so
// 99,999 rows are read back and one row more is refused, naming the bound.
func TestTheLinesReaderTakes100000LinesAndNoMore(t *testing.T) {
	const most = 100000
	const row = `{"kind":"coverage-lines/v1alpha1","row":"undeclared_paths","state":"unknown","gap":false}` + "\n"
	lines := func(rows int) string {
		return strings.Repeat(row, rows) +
			fmt.Sprintf(`{"kind":"coverage-lines/v1alpha1","row":"summary","rows":%d,"gaps":0,"exit_status":0,"gap":false}`+"\n", rows)
	}
	if rows, err := coverage.ReadJSONLines(strings.NewReader(lines(most - 1))); err != nil || len(rows) != most-1 {
		t.Errorf("%d lines: %d rows, %v; want every row", most, len(rows), err)
	}
	rows, err := coverage.ReadJSONLines(strings.NewReader(lines(most)))
	if !errors.Is(err, coverage.ErrLines) || !strings.Contains(fmt.Sprint(err), "more than 100000 lines") || rows != nil {
		t.Errorf("%d lines: %d rows, %v; want them refused, naming the bound", most+1, len(rows), err)
	}
}
