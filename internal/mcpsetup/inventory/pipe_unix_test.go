//go:build unix

package inventory_test

import (
	"syscall"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/clients"
)

// TestANamedPipeIsRefusedAndNotWaitedOn: nothing ever writes to the pipe.
func TestANamedPipeIsRefusedAndNotWaitedOn(t *testing.T) {
	project, _ := dirs(t)
	if err := syscall.Mkfifo(at(t, project, clients.ProjectMCPJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	inv := discover(t, "", project)
	if got := file(t, inv, clients.ProjectMCPJSON); got.State != "refused" || got.Refusal != "not-a-regular-file" || got.Servers != nil {
		t.Errorf("%+v, want it refused as no regular file", got)
	}
	readsBack(t, inv)
}
