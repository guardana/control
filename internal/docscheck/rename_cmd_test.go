package docscheck

import (
	"os/exec"
	"strings"
	"testing"
)

// A cmd directory takes one new name, derived from its own: the slug's, the
// gateway's or the notifier's. Substituting either of the last two into the
// slug's result renames twice a slug that holds its old name, and substituting
// the slug first turns the gateway or the notifier of a one-segment slug into
// a binary nobody builds.
func TestACmdDirectoryIsRenamedOnce(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is not on PATH, so scripts/lib/cmd-names.sh cannot be run: %v", err)
	}
	for _, c := range []struct {
		dir, oldSlug, newSlug, oldGateway, newGateway, oldNotifier, newNotifier, want string
	}{
		{"acme-ctl", "acme-ctl", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-ctl"},
		{"acme-gateway", "acme-ctl", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-gateway"},
		{"acme-ctl", "acme-ctl", "zeta-acme-gateway", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-acme-gateway"},
		{"acme-gateway", "acme", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-gateway"},
		{"acme", "acme", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-ctl"},
		{"acme-notifier", "acme-ctl", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-notifier"},
		{"acme-notifier", "acme", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-notifier"},
		{"acme-ctl", "acme-ctl", "zeta-acme-notifier", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "zeta-acme-notifier"},
		{"tools", "acme-ctl", "zeta-ctl", "acme-gateway", "zeta-gateway", "acme-notifier", "zeta-notifier", "tools"},
	} {
		cmd := exec.Command(bash, "-c", `. scripts/lib/cmd-names.sh && renamed_cmd "$@"`, "bash", //nolint:gosec // G204: bash from PATH sourcing this repository's own script
			c.dir, c.oldSlug, c.newSlug, c.oldGateway, c.newGateway, c.oldNotifier, c.newNotifier)
		cmd.Dir = repoRoot(t)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("renamed_cmd %s: %v", c.dir, err)
		}
		if got := strings.TrimSuffix(string(out), "\n"); got != c.want {
			t.Errorf("cmd/%s with slug %s -> %s, gateway %s -> %s and notifier %s -> %s is renamed %q, want %q",
				c.dir, c.oldSlug, c.newSlug, c.oldGateway, c.newGateway, c.oldNotifier, c.newNotifier, got, c.want)
		}
	}
}
