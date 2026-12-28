package change_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// TestTheShadowIsLookedAtAgainOnceApplied: the shadow is what stands now,
// whatever the plan says, and the file being as the plan leaves it is no
// refusal.
func TestTheShadowIsLookedAtAgainOnceApplied(t *testing.T) {
	home, _ := clients.Find(clients.HomeStateJSON)
	for name, c := range map[string]struct {
		spoil func(*testing.T, *rig, string)
		want  change.Shadow
	}{
		"nothing more": {func(*testing.T, *rig, string) {}, change.Shadow{State: "none"}},
		"a local server": {func(t *testing.T, r *rig, _ string) {
			write(t, r.path(t, r.home, clients.HomeStateJSON), `{"projects":{"`+r.project+`":{"mcpServers":{"files":{"command":"MARKER"}}}}}`)
		}, change.Shadow{State: "shadowed", Because: []change.Reason{"local-server"}}},
		"a home file that is moved": {func(_ *testing.T, r *rig, _ string) { r.env[home.MovedBy] = "/MARKER" },
			change.Shadow{State: "unknown", Because: []change.Reason{"home-file-maybe-moved"}}},
		"an administrator's file": {func(t *testing.T, _ *rig, root string) {
			write(t, managedAt(t, root, change.System), "{}")
		}, change.Shadow{State: "unknown", Because: []change.Reason{"managed-file"}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			root := t.TempDir()
			change.SetManagedRoot(t, root)
			r.apply(t)
			c.spoil(t, r, root)
			got, err := r.plan.ShadowNow(r.LookupEnv)
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("%+v with %v, want %+v", got, err, c.want)
			}
			if r.plan.Shadow.State != change.ShadowNone {
				t.Errorf("the plan's own shadow became %+v", r.plan.Shadow)
			}
		})
	}
}

// TestAShadowThatCannotBeLookedAtIsNotNone: an environment that is not known
// and a home directory that is gone.
func TestAShadowThatCannotBeLookedAtIsNotNone(t *testing.T) {
	r := newRig(t)
	if got, err := r.plan.ShadowNow(nil); err != nil || got.State != change.ShadowUnknown {
		t.Errorf("with no environment %+v with %v", got, err)
	}
	if err := os.RemoveAll(r.home); err != nil {
		t.Fatal(err)
	}
	got, err := r.plan.ShadowNow(r.LookupEnv)
	if !errors.Is(err, inventory.ErrRoot) || !reflect.DeepEqual(got, change.Shadow{}) || strings.Contains(string(got.State), "none") {
		t.Errorf("with no home directory %+v with %v", got, err)
	}
}

// TestAPlanOfAPlaneThatAsksForARunIsNotApplied although the configuration is,
// by its digest, the one the plan states.
func TestAPlanOfAPlaneThatAsksForARunIsNotApplied(t *testing.T) {
	for _, dry := range []bool{true, false} {
		r := newRig(t)
		r.DryRun = dry
		config := swap(t, planeYAML, "approvals:\n", runsDir+"approvals:\n")
		write(t, r.config, config)
		r.plan.Plane.SHA256 = sum(config)
		write(t, r.PlanFile, readsBack(t, r.plan))
		r.refuses(t, change.Apply, change.ErrStale, change.ErrRunToken)
	}
}
