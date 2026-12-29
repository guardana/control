package change_test

import (
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestAPlanIsNotBelievedOverItsFile: the digests of a plan are its own word,
// and what the file holds under the server's name is not.
func TestAPlanIsNotBelievedOverItsFile(t *testing.T) {
	const want = "change: the plan is not one of this file"
	swapped := func(t *testing.T, r *rig) {
		t.Helper()
		p := r.plan
		p.Before, p.After = p.After, p.Before
		write(t, r.PlanFile, readsBack(t, p))
	}
	says := func(t *testing.T, r *rig, do act) {
		t.Helper()
		before := tree(t, r.base)
		out, err := do(t.Context(), r.Request)
		if err == nil || err.Error()[:min(len(err.Error()), len(want))] != want || out.Did != "" {
			t.Errorf("%+v with %v, want %q", out, err, want)
		}
		unchanged(t, r.base, before)
	}
	t.Run("on the file as it was", func(t *testing.T) {
		r := newRig(t)
		swapped(t, r)
		says(t, r, change.Apply)
		says(t, r, change.Undo)
	})
	t.Run("on the file as the plan left it", func(t *testing.T) {
		r := newRig(t)
		r.apply(t)
		swapped(t, r)
		says(t, r, change.Undo)
		says(t, r, change.Apply)
	})
	t.Run("whatever the plan calls the server", func(t *testing.T) {
		r := newRig(t)
		r.apply(t)
		p := r.plan
		p.Before = sum("another file")
		write(t, r.PlanFile, readsBack(t, p))
		if out := r.apply(t); out.Did != change.Already {
			t.Errorf("%+v for a file that holds the plan's entry", out)
		}
	})
}
