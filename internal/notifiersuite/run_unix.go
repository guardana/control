//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package notifiersuite

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// ownGroup starts cmd as the leader of a process group of its own and makes
// its cancellation kill the whole group.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// groupSettle bounds how long endGroup asks again: a loaded darwin kernel
// answers EPERM for a moment for a group whose leader was just reaped.
const groupSettle = time.Second

// endGroup kills what the program left in its group, so nothing of it still
// sends once the case is judged.
func endGroup(cmd *exec.Cmd) error {
	deadline := time.Now().Add(groupSettle)
	for pause := time.Millisecond; ; pause = min(2*pause, 100*time.Millisecond) {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		switch {
		case err == nil, errors.Is(err, syscall.ESRCH):
			return nil
		case !errors.Is(err, syscall.EPERM) || time.Now().After(deadline):
			return fmt.Errorf("killing the program's process group: %w", err)
		}
		time.Sleep(pause)
	}
}
