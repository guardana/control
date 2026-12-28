package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// releasePlatforms are the systems a release builds the binaries for: a file
// only one of them compiles can import what another's listing never shows.
var releasePlatforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

// answerTrees file, sign or judge an approval's answer, or act on a plane.
var answerTrees = []string{
	"internal/approvals", "internal/operators", "internal/policykey", "internal/trust",
	"internal/gateway", "internal/pause", "internal/reaction",
}

// notifierTrees are what sends a notice or runs what does.
var notifierTrees = []string{"internal/notify", "internal/notifiersuite", "adapters/notifier"}

// reached is each of trees, named below the module, that deps hold a package
// of.
func reached(deps, trees []string) []string {
	var hit []string
	for _, tree := range trees {
		path := brand.ModulePath + "/" + tree
		if slices.ContainsFunc(deps, func(dep string) bool { return dep == path || strings.HasPrefix(dep, path+"/") }) {
			hit = append(hit, tree)
		}
	}
	return hit
}

// dependencies lists the non-test dependencies of a command of this module
// for one platform, as the release builds it. A listing without holds, a
// package the command is known to link, examined something else.
func dependencies(t *testing.T, platform, command, holds string) []string {
	t.Helper()
	goos, goarch, _ := strings.Cut(platform, "/")
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{.ImportPath}}", "../"+command) //nolint:gosec // G204: a command's name from internal/brand
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: go list -deps %s: %v", platform, command, err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, brand.ModulePath+"/"+holds) {
		t.Fatalf("%s: %s reaches %d package(s) and not %s; nothing was examined", platform, command, len(deps), holds)
	}
	return deps
}

// TestTheNotifierLinksNoCodeThatAnswersAnApproval: the process that holds a
// chat or mail credential can neither answer an approval nor sign, pause or
// stop anything, whatever its account may write.
func TestTheNotifierLinksNoCodeThatAnswersAnApproval(t *testing.T) {
	t.Parallel()
	for _, platform := range releasePlatforms {
		for _, tree := range reached(dependencies(t, platform, brand.Notifier, "internal/notice"), answerTrees) {
			t.Errorf("%s: this binary reaches %s", platform, tree)
		}
	}
}

// TestTheCheckFindsWhatTheOtherBinariesLink is the control of both checks:
// the same listing and the same trees report what the two binaries that
// answer approvals, run a plane and start a notifier do link.
func TestTheCheckFindsWhatTheOtherBinariesLink(t *testing.T) {
	t.Parallel()
	for _, platform := range releasePlatforms {
		cli := dependencies(t, platform, brand.CLI, "internal/approvals")
		if got, want := reached(cli, answerTrees), []string{"internal/approvals", "internal/operators", "internal/policykey",
			"internal/trust", "internal/pause", "internal/reaction"}; !slices.Equal(got, want) {
			t.Errorf("%s: %s is found to reach %q, want %q", platform, brand.CLI, got, want)
		}
		if got := reached(cli, notifierTrees); !slices.Equal(got, []string{"internal/notify"}) {
			t.Errorf("%s: %s is found to reach %q, want internal/notify", platform, brand.CLI, got)
		}
		gateway := dependencies(t, platform, brand.Gateway, "internal/gateway")
		if got := reached(gateway, answerTrees); !slices.Contains(got, "internal/gateway") {
			t.Errorf("%s: %s is found to reach %q and not internal/gateway", platform, brand.Gateway, got)
		}
	}
	below := []string{brand.ModulePath + "/adapters/notifier/slack", brand.ModulePath + "/internal/notifiersuite", brand.ModulePath + "/internal/approvalid"}
	if got := reached(below, slices.Concat(notifierTrees, answerTrees)); !slices.Equal(got, []string{"internal/notifiersuite", "adapters/notifier"}) {
		t.Errorf("a package below a tree, a tree and a name that only begins as one: %q", got)
	}
}

// TestTheGatewayLinksNoNotifier: no call a plane decides waits on, or is
// changed by, a program that sends notices.
func TestTheGatewayLinksNoNotifier(t *testing.T) {
	t.Parallel()
	for _, platform := range releasePlatforms {
		for _, tree := range reached(dependencies(t, platform, brand.Gateway, "internal/gateway"), notifierTrees) {
			t.Errorf("%s: the gateway reaches %s", platform, tree)
		}
	}
}
