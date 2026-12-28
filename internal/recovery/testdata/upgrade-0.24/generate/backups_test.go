// Lays out two stopped planes with this release's own writers and has its
// binary back each up. Run inside an export of v0.24.0, as ../README.md says.
package recovery_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/policystate"
)

func TestWriteUpgradeBackups(t *testing.T) {
	out, binary := os.Getenv("UPGRADE_BACKUPS"), os.Getenv("CONTROL_BINARY")
	if out == "" || binary == "" {
		t.Skip("UPGRADE_BACKUPS names the directory the backups are made in and CONTROL_BINARY the release's command")
	}
	directory, _, _ := stopsPlane(t)
	directory.raiseFloor(t, 1, d1, t0)
	directory.addPause(t, "p1")
	directory.keepFloors(t, "plane_id: plane-a\n")
	directory.backUp(t, binary, filepath.Join(out, "directory"), "plane.yaml", "route/route.json", "route/route.pub")
	signed, _, _ := signedStops(t)
	signed.keepFloors(t, "")
	// A run record holds the digest of a token, which a secret scan reports.
	if err := os.RemoveAll(signed.path("runs")); err != nil {
		t.Fatal(err)
	}
	signed.backUp(t, binary, filepath.Join(out, "signed"), "plane.yaml")
}

// keepFloors gives p a route floor at serial 4 and a checkpoint floor at 5,
// its configuration naming the second and starting with top.
func (p *plane) keepFloors(t *testing.T, top string) {
	t.Helper()
	const spool = "evidence:\n  dir: spool\n"
	cfg := string(readOrFail(t, p.path("plane.yaml")))
	if strings.Count(cfg, spool) != 1 {
		t.Fatal("the configuration does not hold the block this edits")
	}
	writeFile(t, p.path("plane.yaml"), []byte(top+strings.Replace(cfg, spool,
		spool+"  checkpoint_key: checkpoint.key\n  checkpoint_floor_dir: checkpointfloor\n", 1)))
	p.putCheckpointFloor(t, 5)
	if err := policystate.InitRoute(t.Context(), p.path("routefloor"), "refunds"); err != nil {
		t.Fatal(err)
	}
	if _, err := policystate.RaiseRoute(t.Context(), p.path("routefloor"), "refunds", 4, d1); err != nil {
		t.Fatal(err)
	}
}

// backUp has binary back p up into dir/backup, and copies beside it each
// file of keep, which a restore of the backup reads and the backup leaves out.
func (p *plane) backUp(t *testing.T, binary, dir string, keep ...string) {
	t.Helper()
	for _, name := range keep {
		to := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, to, readOrFail(t, p.path(name)))
	}
	cmd := exec.Command(binary, "state", "backup", p.path("plane.yaml"), filepath.Join(dir, "backup"))
	cmd.Env = []string{}
	said, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	t.Logf("%s", said)
}
