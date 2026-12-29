package change_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// crashEnv names the step at which TestACrashedChild ends itself, and the
// others what it acts on.
const crashEnv, crashPlan, crashState, crashRoot = "CHANGE_CRASH_AT", "CHANGE_CRASH_PLAN", "CHANGE_CRASH_STATE", "CHANGE_CRASH_ROOT"

// TestACrashedChild is the process TestACrashLeavesOldOrNew kills. Alone it
// does nothing.
func TestACrashedChild(t *testing.T) {
	at := os.Getenv(crashEnv)
	if at == "" {
		t.Skip("run by TestACrashLeavesOldOrNew")
	}
	change.SetManagedRoot(t, os.Getenv(crashRoot))
	die := func() {
		if self, err := os.FindProcess(os.Getpid()); err == nil {
			_ = self.Kill()
		}
		select {}
	}
	r := change.Request{
		PlanFile: os.Getenv(crashPlan), State: os.Getenv(crashState), Now: made,
		LookupEnv: func(string) (string, bool) { return "", false },
	}
	do := change.Apply
	switch at {
	case "backup":
		change.SetAfterBackup(t, die)
	case "exchange":
		change.SetBeforeExchange(t, die)
	case "undo-exchange":
		change.SetBeforeExchange(t, die)
		do = change.Undo
	case "undone":
		do = change.Undo
	}
	if _, err := do(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if at != "sweep" {
		die()
	}
}

// child is the process that acts on the rig's plan and dies at the step.
func (r *rig) child(t *testing.T, at string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestACrashedChild$", "-test.count=1") //nolint:gosec // G204: the test's own binary
	cmd.Env = append(os.Environ(), crashEnv+"="+at, crashPlan+"="+r.PlanFile, crashState+"="+r.State, crashRoot+"="+t.TempDir())
	return cmd
}

func (r *rig) crashes(t *testing.T, at string) {
	t.Helper()
	out, err := r.child(t, at).CombinedOutput()
	if state := (*exec.ExitError)(nil); !asExit(err, &state) || state.ExitCode() != -1 {
		t.Fatalf("the child at %s was not killed: %v\n%s", at, err, out)
	}
}

func asExit(err error, to **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError) //nolint:errorlint // CombinedOutput wraps nothing
	*to = e
	return ok
}

// TestACrashLeavesOldOrNew kills a process at each step and holds the file to
// the old bytes or the new ones; what is left is then finished and undone.
func TestACrashLeavesOldOrNew(t *testing.T) {
	for _, c := range []struct {
		at      string
		applied bool
		want    string
		next    change.Did
	}{
		{"backup", false, file, change.DidApply},
		{"exchange", false, file, change.DidApply},
		{"applied", false, changed, change.Already},
		{"undo-exchange", true, changed, change.Already},
		{"undone", true, file, change.DidApply},
	} {
		t.Run(c.at, func(t *testing.T) {
			r := newRig(t)
			if c.applied {
				r.apply(t)
			}
			r.crashes(t, c.at)
			holds(t, r.client, c.want, 0o600)
			r.leaves(t, filepath.Base(r.backup(t)))
			r.finishes(t, c.next)
		})
	}
}

// finishes applies the plan and undoes it.
func (r *rig) finishes(t *testing.T, did change.Did) {
	t.Helper()
	if out := r.apply(t); out.Did != did || out.NoUndo != nil || out.Backup == "" {
		t.Errorf("the next apply: %+v, want %s", out, did)
	}
	holds(t, r.client, changed, 0o600)
	r.undo(t)
	holds(t, r.client, file, 0o600)
}

// TestACrashAtAnyMomentLeavesOldOrNew kills a process at a time of its own
// after the backup is there, so some die within the exchange.
func TestACrashAtAnyMomentLeavesOldOrNew(t *testing.T) {
	for i := range 10 {
		r := newRig(t)
		cmd := r.child(t, "sweep")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Microsecond) {
			if _, err := os.Lstat(r.backup(t)); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				t.Fatal("no backup within a minute")
			}
		}
		time.Sleep(time.Duration(i) * 400 * time.Microsecond)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		did := change.DidApply
		if read(t, r.client) != file {
			holds(t, r.client, changed, 0o600)
			did = change.Already
		}
		r.finishes(t, did)
	}
}

// TestWhatACrashLeftBesideTheFileIsLeftAlone: the exchange was made and the
// old file, under its temporary name, was not yet removed.
func TestWhatACrashLeftBesideTheFileIsLeftAlone(t *testing.T) {
	r := newRig(t)
	r.apply(t)
	left := filepath.Join(r.project, ".tmp-ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	write(t, left, file)
	r.finishes(t, change.Already)
	holds(t, left, file, 0o600)
}
