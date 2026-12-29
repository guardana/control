package change_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestAPlanSwappedAfterItsJudgementIsRefused: the backup is named by the
// plan's bytes, so the file read has to be the one that was judged.
func TestAPlanSwappedAfterItsJudgementIsRefused(t *testing.T) {
	another := func(t *testing.T, r *rig) string {
		t.Helper()
		other := filepath.Join(r.base, "other-plan.json")
		write(t, other, read(t, r.PlanFile)+"\n")
		return other
	}
	for name, swap := range map[string]func(*testing.T, *rig){
		"another plan renamed over it": func(t *testing.T, r *rig) { rename(t, another(t, r), r.PlanFile) },
		"a link to another plan": func(t *testing.T, r *rig) {
			other := another(t, r)
			remove(t, r.PlanFile)
			link(t, other, r.PlanFile)
		},
		"a link to the one that was judged": func(t *testing.T, r *rig) {
			moved := filepath.Join(r.base, "moved-plan.json")
			rename(t, r.PlanFile, moved)
			link(t, moved, r.PlanFile)
		},
		"a rewrite in place": func(t *testing.T, r *rig) {
			f, err := os.OpenFile(r.PlanFile, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString("\n"); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			for act, do := range map[string]act{"apply": change.Apply, "undo": change.Undo} {
				r := newRig(t)
				swapped := false
				change.SetAfterPlanJudged(t, func() {
					if !swapped {
						swapped = true
						swap(t, r)
					}
				})
				r.fails(t, do, change.ErrPlanFile, files.ErrNotJudged)
				if !swapped {
					t.Errorf("%s: the plan was not swapped", act)
				}
				holds(t, r.client, file, 0o600)
				r.leaves(t)
			}
		})
	}
}
