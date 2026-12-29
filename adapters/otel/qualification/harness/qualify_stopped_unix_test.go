//go:build unix

package main

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// underWay starts the script on a case set whose first step waits its whole
// thirty seconds and returns once a collector of its run listens. running is
// every process of the run.
func underWay(t *testing.T) (cmd *exec.Cmd, output *bytes.Buffer, running func() string) {
	t.Helper()
	r := newRig(t)
	binary, _ := writeCollector(t)
	r.pin(r.read(binary))
	r.realHarness()
	changed := r.changedFile("cases.json", `"acknowledged": 3, "refused": 0`, `"acknowledged": 3, "refused": 1`)
	r.write(filepath.Join(r.repo, qualificationDir, "cases.json"), r.read(changed), 0o600)
	r.recommit()
	output = &bytes.Buffer{}
	cmd = r.command("bash", r.script, "--asset", r.asset, "--out", r.out)
	cmd.Stdout, cmd.Stderr = output, output
	// A process of the run that outlives the script holds these open.
	cmd.WaitDelay = 100 * time.Millisecond
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(r.repo))
	running = func() string { return processesNaming(t, root) }
	started := func() bool { return listens(running()) }
	if waitFor(started); !started() {
		t.Fatalf("no collector was seen listening:\n%s", output)
	}
	return cmd, output, running
}

// listens reports whether a collector among running takes a connection. The
// harness names the template, so the collector is known by its flag, and its
// command line stands before it is the stand-in: one that listens has read
// the harness as its parent.
func listens(running string) bool {
	for _, line := range strings.Split(running, "\n") {
		_, config, found := strings.Cut(line, " --config ")
		if !found {
			continue
		}
		raw, err := os.ReadFile(filepath.Clean(config))
		if err != nil {
			continue
		}
		var cfg standInConfig
		if decodeOne(raw, &cfg) != nil {
			continue
		}
		conn, err := net.DialTimeout("tcp", cfg.Receivers.OTLP.Protocols.HTTP.Endpoint, time.Second)
		if err != nil {
			continue
		}
		_ = conn.Close()
		return true
	}
	return false
}

// expectNothingLeft allows the processes of the run less time than the step
// under way still has.
func expectNothingLeft(t *testing.T, running func() string) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); running() != "" && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	if left := running(); left != "" {
		t.Errorf("a process of the run is left:\n%s", left)
	}
}

// TestAScriptThatIsStoppedLeavesNoCollector: the signal reaches the script
// alone, and the harness sees that the script is gone.
func TestAScriptThatIsStoppedLeavesNoCollector(t *testing.T) {
	for _, s := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGKILL} {
		t.Run(s.String(), func(t *testing.T) {
			cmd, _, running := underWay(t)
			if err := cmd.Process.Signal(s); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			expectNothingLeft(t, running)
		})
	}
}

// harnessOf is the process id of the harness among running.
func harnessOf(t *testing.T, running string) int {
	t.Helper()
	for _, line := range strings.Split(running, "\n") {
		if strings.Contains(line, " run -cases ") {
			pid, err := strconv.Atoi(strings.Fields(line)[0])
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatalf("no harness is running:\n%s", running)
	return 0
}

// TestAHarnessThatIsStoppedLeavesNoCollector: a terminal that closes, or a
// signal to the harness alone, ends its collector and the run. A harness that
// is killed can stop nothing, and there it is the stand-in that ends by itself.
func TestAHarnessThatIsStoppedLeavesNoCollector(t *testing.T) {
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGKILL} {
		t.Run(s.String(), func(t *testing.T) {
			cmd, output, running := underWay(t)
			if err := syscall.Kill(harnessOf(t, running()), s); err != nil {
				t.Fatal(err)
			}
			if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 2 || !strings.Contains(output.String(), "the cases did not run") {
				t.Errorf("exit %d; want 2 and that the cases did not run:\n%s", cmd.ProcessState.ExitCode(), output)
			}
			if ended := strings.Contains(output.String(), "harness run: context canceled"); ended != (s != syscall.SIGKILL) {
				t.Errorf("the harness ended its run itself: %v:\n%s", ended, output)
			}
			expectNothingLeft(t, running)
		})
	}
}
