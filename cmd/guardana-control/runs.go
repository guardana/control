package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/runs"
)

// The names these commands report themselves under, and how the help spells
// what follows them. The open form carries no value placeholders: with them
// the line is wider than a terminal, and runsAuthority says what each takes.
const (
	runsOpenName  = "runs open"
	runsCloseName = "runs close"
	runsListName  = "runs list"
	runsPruneName = "runs prune"
	runsOpenForm  = "--project --tenant --principal-type --principal --agent\n      --ttl [--parent] [--key --roster --root-key] <dir>"
	runsCloseForm = "--tenant <t> --project <p> [--key --roster --root-key] <dir> <run-id>"
	runsListForm  = "[--tenant <t> --project <p>] <dir>"
	runsPruneForm = "--tenant <t> --project <p> --expired-before <time> --archive <dir>\n      <dir>"
)

// runsAuthority is what the help and docs/reference/cli.md both say about who
// may open a run and what its token is worth.
const runsAuthority = "Write access to the runs directory is the authority to open and to close a run;\n" +
	"under approvals.authority signed, only a record an operator signed with --key counts.\n" +
	"A token acts as its run until it expires or is closed, and runs open prints it once."

// openRuns opens a runs directory with open, waiting at most runsLockWait for
// another operator command's lock.
func openRuns(open func(context.Context, string) (*runs.Admin, error), dir string) (*runs.Admin, error) {
	ctx, cancel := context.WithTimeout(context.Background(), runsLockWait)
	defer cancel()
	return open(ctx, dir)
}

// runsLockWait bounds how long a command waits for another operator command's
// lock on the directory. A plane never takes it.
const runsLockWait = 10 * time.Second

// openFlagValues is what runs open is told about the run to open.
type openFlagValues struct {
	who    runs.Identity
	parent string
	ttl    time.Duration
	sign   runSignFlags
}

// requiredOpenFlags are the flags runs open refuses to run without. An empty
// value given is not a missing flag: internal/runs refuses it as the identity
// it is.
var requiredOpenFlags = [...]string{"project", "tenant", "principal-type", "principal", "agent", "ttl"}

func runsOpenFlags(command string, out io.Writer) (*flag.FlagSet, *openFlagValues) {
	flags := commandFlags(command, out)
	var v openFlagValues
	flags.StringVar(&v.who.ProjectID, "project", "", "the project whose planes the token resolves on: their project_id")
	flags.StringVar(&v.who.TenantID, "tenant", "", "the tenant the run is for")
	flags.StringVar(&v.who.PrincipalType, "principal-type", "", "the type of the principal the run acts for")
	flags.StringVar(&v.who.PrincipalID, "principal", "", "the principal the run acts for")
	flags.StringVar(&v.who.AgentID, "agent", "", "the agent that presents the token")
	flags.DurationVar(&v.ttl, "ttl", 0, "how long the run lives, from one minute to 720 hours")
	flags.StringVar(&v.parent, "parent", "", "the open run of the same project and tenant to open this one under")
	v.sign = runsSignFlags(flags)
	return flags, &v
}

func runsOpenFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := runsOpenFlags(command, out)
	return flags
}

// runsScopeFlags declares --tenant and --project into scope, each saying what
// of the command it holds.
func runsScopeFlags(flags *flag.FlagSet, scope *runs.Scope, holds string) {
	flags.StringVar(&scope.TenantID, "tenant", "", "the tenant "+holds)
	flags.StringVar(&scope.ProjectID, "project", "", "the project "+holds)
}

// scopeProblem says what is wrong with the scope of a command that changes
// runs: each half is required, and an empty one is a missing one.
func scopeProblem(scope runs.Scope) string {
	if scope.TenantID == "" || scope.ProjectID == "" {
		return "--tenant and --project are both required: the command changes no run of another tenant or project"
	}
	return ""
}

// closeFlagValues is what runs close is told: the tenant and project the run
// has to be of, which under a signed close are the plane's, and the signing
// flags.
type closeFlagValues struct {
	scope runs.Scope
	sign  runSignFlags
}

// problem says whether the close is signed and what is wrong with the flags
// together.
func (v closeFlagValues) problem() (bool, string) {
	signed, problem := v.sign.given()
	if problem == "" {
		problem = scopeProblem(v.scope)
	}
	return signed, problem
}

func runsCloseFlags(command string, out io.Writer) (*flag.FlagSet, *closeFlagValues) {
	flags := commandFlags(command, out)
	v := closeFlagValues{sign: runsSignFlags(flags)}
	runsScopeFlags(flags, &v.scope, "the run closed has to be of; with --key, the plane's")
	return flags, &v
}

func runsCloseFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := runsCloseFlags(command, out)
	return flags
}

// runsOpenCommand opens one run and prints its token, which is the only copy:
// the directory keeps its hash. With --key the record is signed, and an
// empty directory becomes a signed layout once the roster and the key are
// read.
func runsOpenCommand(args []string, stdout, stderr io.Writer) int {
	flags, v := runsOpenFlags(runsOpenName, stderr)
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 1 {
		return usageError(stderr, runsOpenName, "takes the runs directory, with every flag before it")
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for _, name := range requiredOpenFlags {
		if !given[name] {
			return usageError(stderr, runsOpenName, "--"+name+" is missing; every flag but --parent is required")
		}
	}
	signed, problem := v.sign.given()
	if problem != "" {
		return usageError(stderr, runsOpenName, problem)
	}
	init := runs.InitAdmin
	var sw *signedWrite
	if signed {
		signer, judge, release, err := v.sign.authority(v.who.TenantID, v.who.ProjectID, &rosterNote{w: stderr, command: runsOpenName})
		if err != nil {
			return fail(stderr, runsOpenName, err)
		}
		defer release()
		init, sw = runs.InitSignedAdmin, &signedWrite{signer: signer, judge: judge}
	}
	admin, err := openRuns(init, flags.Arg(0))
	if err != nil {
		return fail(stderr, runsOpenName, err)
	}
	status := openAndPrint(admin, *v, sw, stdout, stderr)
	if err := admin.Close(); err != nil && status == exitOK {
		return fail(stderr, runsOpenName, err)
	}
	return status
}

// signedWrite is what a signed write signs with and holds the records it
// signs over to.
type signedWrite struct {
	signer runs.Signer
	judge  runs.Judge
}

// openAndPrint opens the run, signed with sw where it is not nil.
func openAndPrint(admin *runs.Admin, v openFlagValues, sw *signedWrite, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), runsLockWait)
	defer cancel()
	req := runs.OpenRequest{Who: v.who, Parent: v.parent, TTL: v.ttl, Now: time.Now()}
	var (
		rec   runs.Record
		token string
		err   error
	)
	if sw != nil {
		rec, token, err = admin.OpenSigned(ctx, req, sw.signer, sw.judge)
	} else {
		rec, token, err = admin.Open(ctx, req)
	}
	if err != nil {
		return fail(stderr, runsOpenName, runsHint(withheldRunID(err, "--parent")))
	}
	if sw != nil {
		writeSigned(stderr, runsOpenName, rec, admin.Binding(), sw.signer.KeyID)
	}
	out := fmt.Sprintf("run_id: %s\nroot: %s\nexpires_at: %s\ntoken: %s\n", rec.ID, rec.Root, stampOf(rec.ExpiresAt), token)
	if _, err := io.WriteString(stdout, out); err != nil {
		return fail(stderr, runsOpenName, fmt.Errorf("writing to standard output: %w; run %s is open and nobody holds its token, so close it", err, rec.ID))
	}
	return exitOK
}

func runsCloseCommand(args []string, stdout, stderr io.Writer) int {
	flags, v := runsCloseFlags(runsCloseName, stderr)
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 2 {
		return usageError(stderr, runsCloseName, "takes the runs directory and a run id")
	}
	signed, problem := v.problem()
	if problem != "" {
		return usageError(stderr, runsCloseName, problem)
	}
	admin, err := openRuns(runs.OpenAdmin, flags.Arg(0))
	if err != nil {
		return fail(stderr, runsCloseName, err)
	}
	var status int
	if signed {
		status = closeSignedAndPrint(admin, flags.Arg(1), *v, stdout, stderr)
	} else {
		status = closeAndPrint(admin, flags.Arg(1), v.scope, stdout, stderr)
	}
	if err := admin.Close(); err != nil && status == exitOK {
		return fail(stderr, runsCloseName, err)
	}
	return status
}

func closeAndPrint(admin *runs.Admin, id string, scope runs.Scope, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), runsLockWait)
	defer cancel()
	if err := admin.CloseRun(ctx, id, scope, time.Now()); err != nil {
		return fail(stderr, runsCloseName, runsHint(withheldRunID(err, "the argument")))
	}
	if _, err := io.WriteString(stdout, "closed "+id+"\n"); err != nil {
		return fail(stderr, runsCloseName, fmt.Errorf("writing to standard output: %w; the run was closed as asked", err))
	}
	return exitOK
}

// closeSignedAndPrint closes a run of a signed layout with the operator's key,
// once the roster vouched for the open record it signs over, and says on
// stderr what it signed and whose signature that record carried.
func closeSignedAndPrint(admin *runs.Admin, id string, v closeFlagValues, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), runsLockWait)
	defer cancel()
	signer, judge, release, err := v.sign.authority(v.scope.TenantID, v.scope.ProjectID, &rosterNote{w: stderr, command: runsCloseName})
	if err != nil {
		return fail(stderr, runsCloseName, err)
	}
	defer release()
	rec, by, err := admin.CloseSigned(ctx, id, time.Now(), signer, judge)
	if err != nil {
		return fail(stderr, runsCloseName, runsHint(withheldRunID(err, "the argument")))
	}
	writeSigned(stderr, runsCloseName, rec, admin.Binding(), signer.KeyID)
	writeLine(stderr, fmt.Sprintf("%s: %s: over the open record %s signed with key %s", brand.CLI, runsCloseName, oneLine(by.Subject), oneLine(by.KeyID)))
	if _, err := io.WriteString(stdout, "closed "+id+"\n"); err != nil {
		return fail(stderr, runsCloseName, fmt.Errorf("writing to standard output: %w; the run was closed as asked", err))
	}
	return exitOK
}

// withheldRunID replaces the refusal of a malformed run id, which repeats the
// value, with one that does not: a value that is no run id may be a token or
// its secret, pasted where the id belongs.
func withheldRunID(err error, what string) error {
	if errors.Is(err, runs.ErrRunID) {
		return fmt.Errorf(`%s is not a run id, "run-" and 32 lower-case hex digits; it is not repeated, since it may be a token`, what)
	}
	return err
}

// pruneFlagValues is what runs prune is told: whose trees go, the cutoff and
// the archive.
type pruneFlagValues struct {
	scope           runs.Scope
	cutoff, archive string
}

func runsPruneFlags(command string, out io.Writer) (*flag.FlagSet, *pruneFlagValues) {
	flags := commandFlags(command, out)
	var v pruneFlagValues
	runsScopeFlags(flags, &v.scope, "whose trees are removed; another's are left and counted")
	flags.StringVar(&v.cutoff, "expired-before", "", "remove the trees whose every run expired before this RFC 3339 `time`, which may not be in the future")
	flags.StringVar(&v.archive, "archive", "", "the new `dir` the removed trees' records and states are copied into first")
	return flags, &v
}

func runsPruneFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := runsPruneFlags(command, out)
	return flags
}

// runsPruneCommand archives and removes the expired trees of one tenant's
// project from a runs directory, and fails after it prints them when it
// refused any tree.
func runsPruneCommand(args []string, stdout, stderr io.Writer) int {
	flags, v := runsPruneFlags(runsPruneName, stderr)
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	switch {
	case flags.NArg() != 1:
		return usageError(stderr, runsPruneName, "takes the runs directory, with every flag before it")
	case scopeProblem(v.scope) != "":
		return usageError(stderr, runsPruneName, scopeProblem(v.scope))
	case v.cutoff == "" || v.archive == "":
		return usageError(stderr, runsPruneName, "--expired-before and --archive are both required")
	}
	before, err := time.Parse(time.RFC3339Nano, v.cutoff)
	if err != nil {
		return usageError(stderr, runsPruneName, "--expired-before is not an RFC 3339 time")
	}
	admin, err := openRuns(runs.OpenAdmin, flags.Arg(0))
	if err != nil {
		return fail(stderr, runsPruneName, err)
	}
	req := runs.PruneRequest{Scope: v.scope, ExpiredBefore: before, Archive: v.archive, Now: time.Now()}
	status := pruneAndPrint(admin, req, stdout, stderr)
	if err := admin.Close(); err != nil && status == exitOK {
		return fail(stderr, runsPruneName, err)
	}
	return status
}

func pruneAndPrint(admin *runs.Admin, req runs.PruneRequest, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), runsLockWait)
	defer cancel()
	p, err := admin.Prune(ctx, req)
	var b strings.Builder
	for _, root := range p.Trees {
		b.WriteString("pruned " + root + "\n")
	}
	fmt.Fprintf(&b, "%d tree(s), %d run(s), archived in %s\n", len(p.Trees), p.Runs, oneLine(req.Archive))
	if err == nil {
		// A prune that stopped did not judge every tree, so its count is not one.
		fmt.Fprintf(&b, "%d expired tree(s) of another tenant or project left in place\n", p.Foreign)
	}
	if _, werr := io.WriteString(stdout, b.String()); werr != nil && err == nil {
		err = fmt.Errorf("writing to standard output: %w; the trees above were pruned", werr)
	}
	for _, r := range p.Refused {
		writeLine(stderr, brand.CLI+": "+runsPruneName+": "+r.Root+" is kept: "+oneLine(r.Err.Error()))
	}
	if err != nil {
		return fail(stderr, runsPruneName, err)
	}
	if len(p.Refused) > 0 {
		return fail(stderr, runsPruneName, fmt.Errorf("%d tree(s) kept", len(p.Refused)))
	}
	return exitOK
}
