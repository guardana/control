package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/pkg/contract"
)

// runsListBound is the most records runs list reads.
const runsListBound = 1000

func runsListFlags(command string, out io.Writer) (*flag.FlagSet, *runs.Scope) {
	flags := commandFlags(command, out)
	var scope runs.Scope
	runsScopeFlags(flags, &scope, "whose runs are listed, with every other left out and counted")
	return flags, &scope
}

func runsListFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := runsListFlags(command, out)
	return flags
}

// runsListCommand prints one line per run, never its secret or the secret's
// hash, and on standard error how many records it left out. A listing the
// bound stopped fails after the lines it printed: it is neither the whole
// directory nor an empty one.
func runsListCommand(args []string, stdout, stderr io.Writer) int {
	flags, scope := runsListFlags(runsListName, stderr)
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 1 {
		return usageError(stderr, runsListName, "takes the runs directory, with every flag before it")
	}
	filtered := false
	flags.Visit(func(*flag.Flag) { filtered = true })
	switch {
	case !filtered:
		scope = nil
	case scope.TenantID == "" || scope.ProjectID == "":
		return usageError(stderr, runsListName, "--tenant and --project filter together: give both, neither of them empty, or none")
	default:
		if err := listableScope(*scope); err != nil {
			return fail(stderr, runsListName, err)
		}
	}
	admin, err := openRuns(runs.OpenAdmin, flags.Arg(0))
	if err != nil {
		return fail(stderr, runsListName, err)
	}
	status := printRuns(admin, scope, stdout, stderr)
	if err := admin.Close(); err != nil && status == exitOK {
		return fail(stderr, runsListName, err)
	}
	return status
}

// listableScope refuses a tenant or project no record may hold, as runs close
// and runs prune do: a list of it would read as a project with no runs.
func listableScope(scope runs.Scope) error {
	for _, half := range [][2]string{{"tenant_id", scope.TenantID}, {"project_id", scope.ProjectID}} {
		name, v := half[0], half[1]
		if len(v) > runs.MaxIdentityBytes {
			return fmt.Errorf("%w: %s is %d bytes, bound %d", runs.ErrIdentity, name, len(v), runs.MaxIdentityBytes)
		}
		if err := contract.CheckIdentifier(v); err != nil {
			return fmt.Errorf("%w: %s: %w", runs.ErrIdentity, name, err)
		}
	}
	return nil
}

// printRuns prints the runs of scope, or every run where it is nil.
func printRuns(admin *runs.Admin, scope *runs.Scope, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), runsLockWait)
	defer cancel()
	l, err := admin.List(ctx, runsListBound)
	if err != nil {
		return fail(stderr, runsListName, err)
	}
	now := time.Now()
	var b strings.Builder
	foreign := 0
	for _, r := range l.Records {
		if scope != nil && !scope.Holds(r.Who) {
			foreign++
			continue
		}
		fmt.Fprintf(&b, "%s %s root %s project_id %s tenant_id %s principal_type %s principal_id %s agent_id %s opened_at %s expires_at %s\n",
			oneLine(r.ID), runState(r, now), oneLine(r.Root), oneLine(r.Who.ProjectID), oneLine(r.Who.TenantID), oneLine(r.Who.PrincipalType),
			oneLine(r.Who.PrincipalID), oneLine(r.Who.AgentID), stampOf(r.OpenedAt), stampOf(r.ExpiresAt))
	}
	if b.Len() == 0 && l.Complete {
		b.WriteString(noRuns(scope))
	}
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		return fail(stderr, runsListName, fmt.Errorf("writing to standard output: %w", err))
	}
	if !l.Complete {
		return fail(stderr, runsListName, cutListing(scope != nil, foreign, l.Unread))
	}
	writeLine(stderr, fmt.Sprintf("%s: %s: %d record(s) of another tenant or project left out", brand.CLI, runsListName, foreign))
	return exitOK
}

// noRuns is what a whole listing with no line says.
func noRuns(scope *runs.Scope) string {
	if scope == nil {
		return "no runs\n"
	}
	return fmt.Sprintf("no runs of tenant_id %s project_id %s\n", oneLine(scope.TenantID), oneLine(scope.ProjectID))
}

// cutListing is the refusal of a listing its bound stopped. The bound counts
// records before the filter sees one, so a run asked for may be among those
// not read, which a filtered listing says.
func cutListing(filtered bool, foreign, unread int) error {
	if !filtered {
		return fmt.Errorf("%w; it stops at %d runs, %d record(s) left out unread", errIncomplete, runsListBound, unread)
	}
	return fmt.Errorf("%w; it was cut at %d records before --tenant and --project applied: %d record(s) of another tenant or project left out, "+
		"and %d left out unread, which may be of the ones asked for", errIncomplete, runsListBound, foreign, unread)
}

// runState is the state a token for the run meets at now: a closed run stays
// closed whatever its expiry, and a run expires at its expiry, not after it.
func runState(r runs.Record, now time.Time) string {
	switch {
	case r.Closed():
		return "closed"
	case !now.Before(r.ExpiresAt):
		return "expired"
	}
	return "open"
}

// stampOf is a time as the runs directory records it, in UTC.
func stampOf(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
