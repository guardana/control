//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package notifiersuite

import "os/exec"

// ownGroup keeps the program from starting: without process groups a program
// could go on sending after its case was judged.
func ownGroup(cmd *exec.Cmd) { cmd.Err = ErrUnsupported }

func endGroup(*exec.Cmd) error { return ErrUnsupported }
