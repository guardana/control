package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

const (
	setupVerifyName  = "setup verify"
	setupVerifyForm  = "--plan <file> --state <dir> --evidence <export> [--format text|json]"
	setupVerifyUsage = "takes --plan, --state and --evidence once each, and " + setupFormat
)

type setupVerifyArgs struct{ plan, state, evidence, format string }

func setupVerifyFlags(command string, out io.Writer) (*flag.FlagSet, *setupVerifyArgs) {
	flags := commandFlags(command, out)
	a := &setupVerifyArgs{format: setupText}
	flags.Var(&onceString{dst: &a.plan}, "plan", "the `file` setup apply took")
	flags.Var(&onceString{dst: &a.state}, "state", "the `dir` setup apply kept the backup in")
	flags.Var(&onceString{dst: &a.evidence}, "evidence", "an evidence `export` of the plane's, as the gateway's trail export wrote it")
	flags.Var(&onceString{dst: &a.format}, "format", "how the report is printed: text, or json, an "+verify.Kind+" document")
	return flags, a
}

func setupVerifyFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := setupVerifyFlags(command, out)
	return flags
}

// setupVerifyCommand prints what an evidence export shows of an applied plan.
// It exits 0 when an allowed call and a refused or held one are both shown
// and the client's file still leads to the plane, 1 when they are not, with
// the report printed, or when there is no report, and 2 on a usage error.
func setupVerifyCommand(args []string, stdout, stderr io.Writer) int {
	flags, a := setupVerifyFlags(setupVerifyName, io.Discard)
	if err := parseSetup(flags, args); err != nil {
		return usageError(stderr, setupVerifyName, err.Error()+"; "+setupVerifyUsage)
	}
	if flags.NArg() != 0 || a.plan == "" || a.state == "" || a.evidence == "" || !isSetupFormat(a.format) {
		return usageError(stderr, setupVerifyName, setupVerifyUsage)
	}
	export, err := readExportFile(a.evidence)
	if err != nil {
		return fail(stderr, setupVerifyName, err)
	}
	r, err := verify.Build(verify.Request{PlanFile: a.plan, State: a.state, Export: export, LookupEnv: os.LookupEnv})
	if err != nil {
		return fail(stderr, setupVerifyName, err)
	}
	backup, err := a.backupNeeded(r)
	if err != nil {
		return fail(stderr, setupVerifyName, err)
	}
	if err := printSetup(stdout, a.format, reportText(r, backup), func() ([]byte, error) { return verify.Encode(r) }); err != nil {
		return fail(stderr, setupVerifyName, err)
	}
	if r.Result != verify.Shown {
		return fail(stderr, setupVerifyName, fmt.Errorf("%s: %s", r.Result, missing(r)))
	}
	return exitOK
}

func missing(r verify.Report) string {
	var out []string
	for _, m := range r.Because {
		out = append(out, string(m))
	}
	return strings.Join(out, ", ")
}

// backupNeeded is where the plan's backup stands, which the report does not
// say, and empty where none of its sentences sends the reader there.
func (a *setupVerifyArgs) backupNeeded(r verify.Report) (string, error) {
	if !slices.ContainsFunc(r.Because, verify.Missing.NeedsBackup) {
		return "", nil
	}
	return change.BackupPath(a.plan, a.state)
}

// reportText is the report for a person, with the backup where one is needed.
func reportText(r verify.Report, backup string) string {
	var l setupLines
	l.add("result: %s", r.Result)
	for _, m := range r.Because {
		l.add("  %s: %s", string(m), m)
	}
	if backup != "" {
		l.add("  the backup is %s; its file_base64 is the old file in base64, with any credential in it", backup)
	}
	l.add("server: %s of %s", r.Server, r.Path)
	l.add("first applied at: %s", r.AppliedAt.Format(time.RFC3339Nano))
	l.add("calls counted from: %s, %s", r.CountedFrom.Format(time.RFC3339Nano), r.CountedFromTimeOf)
	l.add("file: %s", r.File)
	l.shadow(r.Shadow)
	l.add("plane: %s", r.Plane.Config)
	l.add("  tenant %s, project %s, upstream %s", r.Plane.Tenant, r.Plane.Project, r.Plane.Upstream)
	l.add("  sha256 %s, and in the plan %s", r.Plane.SHA256, r.Plane.PlannedSHA256)
	l.add("export: %d events, sha256 %s", r.Export.Events, r.Export.SHA256)
	for _, c := range r.Chains {
		l.chain(c)
	}
	l.add("calls not listed: %d", r.NotListed)
	l.add("calls passed over: %d before the time counted from, %d of another plane, %d without a proposal",
		r.PassedOver.BeforeApplied, r.PassedOver.OtherPlane, r.PassedOver.NoProposal)
	for _, g := range r.Gaps {
		l.add("gap: %s: %s", string(g.Code), g.Code)
		if g.Detail != "" {
			l.add("  %s", g.Detail)
		}
	}
	l.add("%s", r.Caller)
	return l.String()
}

func (l *setupLines) chain(c verify.Chain) {
	tool := c.Tool
	if c.ToolWithheld {
		tool = "(name withheld)"
	}
	l.add("call %s: %s, tool %s, effect %s, mode %s", c.RequestID, c.State, tool, c.Effect, c.Mode)
	if c.Shows != "" {
		l.add("  shows: %s", c.Shows)
	} else {
		l.add("  shows nothing: %s: %s", string(c.Because), c.Because)
	}
	if !c.ProposedAt.IsZero() {
		l.add("  proposed at: %s", c.ProposedAt.Format(time.RFC3339Nano))
	}
	for _, e := range []struct{ what, id string }{
		{"proposed", c.Events.Proposed}, {"decided", c.Events.Decided}, {"held", c.Events.Held},
		{"started", c.Events.Started}, {"ended", c.Events.Ended},
	} {
		if e.id != "" {
			l.add("  event %s: %s", e.what, e.id)
		}
	}
	l.decision("decision", c.Decision)
	l.decision("block", c.Block)
	if c.Policy != nil {
		l.add("  policy %s %s", c.Policy.Digest, c.Policy.Version)
	}
	if c.Status != "" {
		l.add("  result status: %s", c.Status)
	}
	if c.Next != "" {
		l.add("  next: %s: %s", string(c.Next), c.Next)
	}
}

func (l *setupLines) decision(what string, d *verify.Decision) {
	if d == nil {
		return
	}
	l.add("  %s %s: %s, codes [%s], rules [%s]", what, d.ID, d.Verdict, strings.Join(d.Codes, " "), strings.Join(d.RuleIDs, " "))
}
