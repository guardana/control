package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	ondisk "github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

const (
	setupPlanName = "setup plan"
	setupPlanForm = "--client <id> --project <dir> --server <name> --plane <config>\n" +
		"      [--home <dir>] [--token-env <name>] [--same-server] [--format text|json]"
	setupPlanUsage = "takes --client, --project, --server and --plane, --home and --token-env, each once at most, " +
		"--same-server, and " + setupFormat

	setupApplyName = "setup apply"
	setupUndoName  = "setup undo"
	setupActForm   = "--plan <file> --state <dir> [--dry-run]"
	setupActUsage  = "takes --plan and --state once each, and --dry-run"
)

// plannedFile is the one file change.Build plans a change of.
const plannedFile = clients.ProjectMCPJSON

// managedRoot stands before each path an administrator's file is looked for
// at. No test can put a file where the client looks, so one names a directory
// of its own.
var managedRoot = ""

// afterListed runs between the judgement of a file the inventory read and its
// open, where a test puts another in its place.
var afterListed = func() {}

// errNoTokenVariable does not say what was given: it may be the token.
var errNoTokenVariable = errors.New("--token-env names no variable that is set here; " +
	"it takes the name of a variable, never a token, and the variable has to be set where the plan is made")

type setupPlanArgs struct {
	client, project, server, plane string
	home, tokenEnv, format         string
	sameServer                     bool
}

func setupPlanFlags(command string, out io.Writer) (*flag.FlagSet, *setupPlanArgs) {
	flags := commandFlags(command, out)
	a := &setupPlanArgs{format: setupText}
	flags.Var(&onceString{dst: &a.client}, "client", "the `id` of the client's file, as setup discover prints it")
	flags.Var(&onceString{dst: &a.project}, "project", "the root `dir` of the project whose file is changed")
	flags.Var(&onceString{dst: &a.server}, "server", "the `name` of the server in that file")
	flags.Var(&onceString{dst: &a.plane}, "plane", "the plane's configuration `file`, read without this shell's environment")
	flags.Var(&onceString{dst: &a.home}, "home", "the client's home `dir`; without it nobody knows what the client reads first, and the plan is not applicable")
	flags.Var(&onceString{dst: &a.tokenEnv}, "token-env", "the `name` of the variable of the client's environment that holds its token, for a plane that asks for one")
	flags.BoolVar(&a.sameServer, "same-server", false, "say that the entry and the plane's upstream are one server although they are spelled apart")
	flags.Var(&onceString{dst: &a.format}, "format", "how the plan is printed: text, or json, the document setup apply takes")
	return flags, a
}

func setupPlanFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := setupPlanFlags(command, out)
	return flags
}

func (a *setupPlanArgs) usable() bool {
	return a.client != "" && a.project != "" && a.server != "" && a.plane != "" && isSetupFormat(a.format)
}

// setupPlanCommand prints the change that sends one server's calls through a
// plane, and writes nothing. It exits 0 when the plan can be applied, 1 when
// it cannot, with the plan printed, or when there is no plan, and 2 on a
// usage error.
func setupPlanCommand(args []string, stdout, stderr io.Writer) int {
	flags, a := setupPlanFlags(setupPlanName, io.Discard)
	if err := parseSetup(flags, args); err != nil {
		return usageError(stderr, setupPlanName, err.Error()+"; "+setupPlanUsage)
	}
	if flags.NArg() != 0 || !a.usable() {
		return usageError(stderr, setupPlanName, setupPlanUsage)
	}
	if _, known := clients.Find(clients.Kind(a.client)); !known {
		return usageError(stderr, setupPlanName, "--client is none of the ids of the files setup discover looks for: "+clientIDs())
	}
	p, err := a.plan()
	if err != nil {
		return fail(stderr, setupPlanName, err)
	}
	if err := printSetup(stdout, a.format, planText(p), func() ([]byte, error) { return change.Encode(p) }); err != nil {
		return fail(stderr, setupPlanName, err)
	}
	if !p.Applicable {
		return fail(stderr, setupPlanName, fmt.Errorf("the plan cannot be applied: the shadow is %s: %s", p.Shadow.State, reasons(p.Shadow)))
	}
	return exitOK
}

func clientIDs() string {
	var ids []string
	for _, f := range clients.Files() {
		ids = append(ids, clientFile(f.Kind))
	}
	return strings.Join(ids, ", ")
}

func reasons(s change.Shadow) string {
	var out []string
	for _, r := range s.Because {
		out = append(out, string(r))
	}
	return strings.Join(out, ", ")
}

// plan gathers what change.Build makes a plan from.
func (a *setupPlanArgs) plan() (change.Plan, error) {
	if kind := clients.Kind(a.client); kind != plannedFile {
		return change.Plan{}, fmt.Errorf("no plan changes the file %s; one changes %s", clientFile(kind), clientFile(plannedFile))
	}
	if _, set := os.LookupEnv(a.tokenEnv); a.tokenEnv != "" && !set {
		return change.Plan{}, errNoTokenVariable
	}
	plane, err := change.ReadPlane(a.plane)
	if err != nil {
		return change.Plan{}, err
	}
	given, err := filepath.Abs(a.project)
	if err != nil {
		return change.Plan{}, err
	}
	inv, err := inventory.Discover(inventory.Options{Projects: []string{a.project}, Home: a.home, LookupEnv: os.LookupEnv})
	if err != nil {
		return change.Plan{}, err
	}
	file := listedFile(inv)
	raw, err := readListed(file)
	if err != nil {
		return change.Plan{}, err
	}
	p, err := change.Build(change.Options{
		File: raw, Inventory: inv, Project: inv.Projects[0], Given: given, Server: a.server, Plane: plane,
		TokenVariable: a.tokenEnv, AnotherServer: a.sameServer, Managed: change.ManagedFileUnder(managedRoot),
		WritableBy: change.ProjectWritable(inv.Projects[0]),
	})
	return p, a.withFlag(err, file, plane.Facts())
}

// listedFile is the project's file as the inventory lists it.
func listedFile(inv inventory.Inventory) inventory.File {
	for _, f := range inv.Files {
		if f.FileKind == plannedFile {
			return f
		}
	}
	return inventory.File{}
}

// readListed is the bytes of a file the inventory read, and none of another,
// which change.Build refuses by the state the inventory gives it.
func readListed(f inventory.File) ([]byte, error) {
	if f.State != inventory.StateRead {
		return nil, nil
	}
	table, _ := clients.Find(f.FileKind)
	info, err := os.Lstat(f.Path)
	if err != nil {
		return nil, err
	}
	afterListed()
	return ondisk.ReadRegularOf(f.Path, int64(table.MaxBytes), info)
}

// withFlag is a refusal the operator can answer with a flag, naming the flag
// and what it speaks of.
func (a *setupPlanArgs) withFlag(err error, f inventory.File, plane change.Facts) error {
	switch {
	case errors.Is(err, change.ErrAnotherServer):
		for _, s := range f.Servers {
			if s.Name == a.server {
				err = fmt.Errorf("%w; the entry is %s", err, s)
			}
		}
		return fmt.Errorf("%w; the upstream is %s; --same-server says that the two are one server", err, shownEntry(plane.Upstream))
	case errors.Is(err, change.ErrTokenNeeded):
		return fmt.Errorf("%w; --token-env names it", err)
	}
	return err
}

// planText is the plan for a person: what changes, what is relied on, and
// what stays outside the plane.
func planText(p change.Plan) string {
	var l setupLines
	l.add("plan: server %s of %s", p.Server, p.Path)
	l.add("applicable: %t", p.Applicable)
	l.shadow(p.Shadow)
	l.add("old entry: %s", shownEntry(p.Old))
	l.add("new entry: %s: %s, url %s", p.Server, p.New.Type, p.New.URL)
	if p.New.Headers != nil {
		l.add("  header Authorization: %s", p.New.Headers.Authorization)
	}
	l.add("file sha256 before: %s", p.Before)
	l.add("file sha256 after: %s", p.After)
	l.add("plane: %s", p.Plane.Config)
	l.add("  sha256 %s", p.Plane.SHA256)
	l.add("  mode %s, listener %s at %s, authenticator %s", p.Plane.Mode, p.Plane.Listener, p.Plane.Address, p.Plane.Authenticator)
	l.add("  principal %s, agent %s, tools classified %d", p.Plane.Principal, p.Plane.Agent, p.Plane.Overrides)
	l.add("  upstream %s", shownEntry(p.Plane.Upstream))
	for _, d := range p.Differs {
		l.add("differs from the upstream in: %s", d)
	}
	for _, name := range p.NotPassed {
		l.add("variable not passed by the plane: %s", name)
	}
	l.add("administrator's file: %s", p.Managed)
	for _, n := range p.Notes {
		l.notes([]change.Note{n})
		if n == change.NoteNoHomeFiles {
			l.add("  looked in: %s", p.Inventory.Home)
		}
	}
	l.inventory(p.Inventory)
	return l.String()
}

type setupActArgs struct {
	plan, state string
	dryRun      bool
}

func setupActFlags(command string, out io.Writer) (*flag.FlagSet, *setupActArgs) {
	flags := commandFlags(command, out)
	a := &setupActArgs{}
	flags.Var(&onceString{dst: &a.plan}, "plan", "the `file` holding what setup plan --format json printed, this account's and writable by nobody else")
	flags.Var(&onceString{dst: &a.state}, "state", "the `dir` backups are kept in, there already, this account's alone and outside the project")
	flags.BoolVar(&a.dryRun, "dry-run", false, "make the checks and write nothing")
	return flags, a
}

func setupActFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := setupActFlags(command, out)
	return flags
}

// setupApplyCommand puts a plan's entry in the client's file and keeps the
// old file in a backup. It exits 0 when the file is as the plan leaves it or,
// in a dry run, would be, 1 when it was refused, and 2 on a usage error.
func setupApplyCommand(args []string, stdout, stderr io.Writer) int {
	return setupAct(setupApplyName, change.Apply, args, stdout, stderr)
}

// setupUndoCommand puts back the file that setup apply changed. It exits 0
// when the file is as it was before the plan or, in a dry run, would be, 1
// when it was refused, and 2 on a usage error.
func setupUndoCommand(args []string, stdout, stderr io.Writer) int {
	return setupAct(setupUndoName, change.Undo, args, stdout, stderr)
}

func setupAct(name string, act func(context.Context, change.Request) (change.Outcome, error), args []string, stdout, stderr io.Writer) int {
	flags, a := setupActFlags(name, io.Discard)
	if err := parseSetup(flags, args); err != nil {
		return usageError(stderr, name, err.Error()+"; "+setupActUsage)
	}
	if flags.NArg() != 0 || a.plan == "" || a.state == "" {
		return usageError(stderr, name, setupActUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out, err := act(ctx, change.Request{
		PlanFile: a.plan, State: a.state, DryRun: a.dryRun, Now: time.Now(), LookupEnv: os.LookupEnv,
	})
	if err != nil {
		return fail(stderr, name, err)
	}
	if _, err := io.WriteString(stdout, outcomeText(out)); err != nil {
		return fail(stderr, name, fmt.Errorf("%s %s, and writing to standard output: %w", out.Did, out.Path, err))
	}
	return exitOK
}

func outcomeText(out change.Outcome) string {
	var l setupLines
	switch out.Did {
	case change.DidApply, change.DidUndo:
		l.add("%s: %s", out.Did, out.Path)
	case change.WouldApply, change.WouldUndo:
		l.add("%s: %s", out.Did, out.Path)
		l.add("nothing was written, and whether the file can be exchanged was not tried")
	default:
		l.add("%s: %s, and nothing was written", out.Did, out.Path)
	}
	switch {
	case out.NoUndo != nil:
		l.add("this plan cannot be undone: %s", out.NoUndo)
	case out.Did == change.WouldApply:
		l.add("backup would be: %s", out.Backup)
	case out.Backup != "":
		l.add("backup: %s", out.Backup)
		l.add("the backup holds the old file, with any credential in it, until you delete it")
	}
	l.notes(out.Notes)
	l.leftovers(out.Leftovers, out.MoreLeftovers)
	return l.String()
}
