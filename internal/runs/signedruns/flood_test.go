package signedruns_test

import (
	"context"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
)

// TestAFloodOverClosedRunsRefusesNoOtherRun: callers present the tokens of
// closed runs without a pause, over one closed run or many, staying for the
// answer or gone after a millisecond. In every round another open root, a
// child admitted before and a child's first call resolve.
func TestAFloodOverClosedRunsRefusesNoOtherRun(t *testing.T) {
	const rounds = 10
	w, a := newWorld(t), newAuthority(t)
	root, rootToken := w.open(t, "alice", "A")
	_, admitted := w.childOf(t, root.ID)
	var closed []string
	for range 100 {
		_, token, _ := w.closed(t)
		closed = append(closed, token)
	}
	for _, c := range []struct {
		name     string
		callers  int
		patience time.Duration
	}{
		{"64 callers", 64, 0}, {"100 callers", 100, 0}, {"180 callers", 180, 0},
		{"180 callers that hang up", 180, time.Millisecond},
	} {
		for _, over := range []struct {
			name string
			runs int
		}{{"one closed run", 1}, {"20 closed runs", 20}, {"100 closed runs", 100}} {
			t.Run(c.name+" over "+over.name, func(t *testing.T) {
				var first []string
				for range rounds {
					_, token := w.childOf(t, root.ID)
					first = append(first, token)
				}
				roster := a.port(t, a.roster)
				p := planeOf(t, w.dir, judgeOver(t, roster, roster, operators.Bounds{Timeout: operators.MaxTimeout}))
				if _, err := p.Resolve(t.Context(), admitted, who("A"), later); err != nil {
					t.Fatalf("the child before the flood: %v", err)
				}
				stop := flood(p, closed[:over.runs], c.callers, c.patience)
				defer stop()
				resolved, slowest := map[string]int{}, time.Duration(0)
				var last error
				for i := range rounds {
					began := time.Now()
					for what, token := range map[string]string{"root": rootToken, "admitted child": admitted, "first call": first[i]} {
						if _, err := p.Resolve(context.Background(), token, who("A"), later); err != nil {
							last = err
							continue
						}
						resolved[what]++
					}
					slowest = max(slowest, time.Since(began))
				}
				stop()
				t.Logf("resolved in %d rounds: %v; slowest round %s", rounds, resolved, slowest.Round(time.Millisecond))
				if resolved["root"] != rounds || resolved["admitted child"] != rounds || resolved["first call"] != rounds {
					t.Errorf("resolved in %d rounds: %v, want every one; last refusal: %v", rounds, resolved, last)
				}
			})
		}
	}
}
