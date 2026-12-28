package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/guardana/control/internal/mcpsetup/inventory"
)

const (
	setupDiscoverName  = "setup discover"
	setupDiscoverForm  = "[--home <dir>] [--project <dir>]... [--format text|json]"
	setupDiscoverUsage = "takes --home at most once, any --project, at least one of the two, and " + setupFormat
)

type setupDiscoverArgs struct {
	home, format string
	projects     valueList
}

func setupDiscoverFlags(command string, out io.Writer) (*flag.FlagSet, *setupDiscoverArgs) {
	flags := commandFlags(command, out)
	a := &setupDiscoverArgs{format: setupText}
	flags.Var(&onceString{dst: &a.home}, "home", "the home `dir` whose client files are looked for; without it none is")
	flags.Var(&a.projects, "project", "a project's root `dir` whose client files are looked for; repeatable")
	flags.Var(&onceString{dst: &a.format}, "format", "how the inventory is printed: text, or json, an "+inventory.Kind+" document")
	return flags, a
}

func setupDiscoverFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := setupDiscoverFlags(command, out)
	return flags
}

// setupDiscoverCommand prints the MCP servers in the files of the clients it
// knows, and what it did not look for. It exits 0 when each of those files is
// absent or was read, 1 when one that is there was not read, with the
// inventory printed, or when there is no inventory, and 2 on a usage error.
func setupDiscoverCommand(args []string, stdout, stderr io.Writer) int {
	flags, a := setupDiscoverFlags(setupDiscoverName, io.Discard)
	if err := parseSetup(flags, args); err != nil {
		return usageError(stderr, setupDiscoverName, err.Error()+"; "+setupDiscoverUsage)
	}
	if flags.NArg() != 0 || a.home == "" && len(a.projects) == 0 || !isSetupFormat(a.format) {
		return usageError(stderr, setupDiscoverName, setupDiscoverUsage)
	}
	inv, err := inventory.Discover(inventory.Options{Projects: a.projects, Home: a.home, LookupEnv: os.LookupEnv})
	if err != nil {
		return fail(stderr, setupDiscoverName, err)
	}
	var text setupLines
	text.inventory(inv)
	if err := printSetup(stdout, a.format, text.String(), func() ([]byte, error) { return inventory.Encode(inv) }); err != nil {
		return fail(stderr, setupDiscoverName, err)
	}
	refused := 0
	for _, f := range inv.Files {
		if f.State == inventory.StateRefused {
			refused++
		}
	}
	if refused > 0 {
		return fail(stderr, setupDiscoverName, fmt.Errorf("%d of the files that are there could not be read, so their servers are not listed", refused))
	}
	return exitOK
}
