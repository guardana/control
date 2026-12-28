package verify

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/guardana/control/internal/coverage"
	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/pkg/contract"
)

// Request is what Build makes a report from.
type Request struct {
	// PlanFile and State are what the plan was applied with.
	PlanFile, State string
	// Export is an evidence export of the plane's, whole or not.
	Export []byte
	// LookupEnv is the environment the client's own is taken to be, as
	// os.LookupEnv reads it.
	LookupEnv func(string) (string, bool)
}

// ErrExport is an export that is not one. An export cut short is one.
const ErrExport Error = "verify: not an evidence export"

// betweenReads runs between the first read of the plane's configuration and
// the next, where a test changes the file.
var betweenReads = func() {}

// Build reads the plan, its backup, the client's file, the plane's
// configuration and the export, and reports what they show together. An error
// is something it could not look at, and is never a report.
func Build(r Request) (Report, error) {
	p, b, err := change.Recorded(r.PlanFile, r.State)
	if err != nil {
		return Report{}, err
	}
	x, events, err := coverage.ReadExportEvents(bytes.NewReader(r.Export))
	if err != nil {
		return Report{}, fmt.Errorf("%w: %w", ErrExport, err)
	}
	facts, cfg, configured, err := readPlane(p.Plane.Config)
	if err != nil {
		return Report{}, err
	}
	shadow, err := p.ShadowNow(r.LookupEnv)
	if err != nil {
		return Report{}, err
	}
	file, modified := fileNow(p)
	from, of := countedFrom(b.CreatedAt, modified, configured)
	w := wanted{tenant: cfg.TenantID, project: cfg.ProjectID, upstream: cfg.Upstreams[0].Name, from: from}
	chains, over := w.of(split(events))
	out := Report{
		Kind: Kind, PlanSHA256: b.PlanSHA256, Export: Export{SHA256: digest(r.Export), Events: x.Events},
		Path: text(p.Path), Server: text(p.Server), AppliedAt: b.CreatedAt,
		CountedFrom: from, CountedFromTimeOf: of,
		Plane: Plane{
			Config: text(p.Plane.Config), SHA256: facts.SHA256, PlannedSHA256: p.Plane.SHA256,
			Tenant: text(w.tenant), Project: text(w.project), Upstream: text(w.upstream),
		},
		File: file, Shadow: shadow, Caller: Caller, PassedOver: over,
		Gaps: []Gap{{Code: GapExportNotVerified}},
	}
	if out.Chains, out.NotListed, err = listed(chains); err != nil {
		return Report{}, err
	}
	if !x.Whole {
		out.Gaps = append(out.Gaps, Gap{Code: GapExportNotWhole, Detail: text(x.NotWhole)})
	}
	out.derive()
	if err := out.check(); err != nil {
		return Report{}, err
	}
	return out, nil
}

// readPlane is the plane's configuration as it is now, its facts as a plan
// states them, of one and the same file, and when that was last written to.
func readPlane(path string) (change.Facts, *gatewayconfig.Config, time.Time, error) {
	none := func(err error) (change.Facts, *gatewayconfig.Config, time.Time, error) {
		return change.Facts{}, nil, time.Time{}, err
	}
	before, err := change.ReadPlane(path)
	if err != nil {
		return none(err)
	}
	betweenReads()
	cfg, err := change.LoadPlane(path)
	if err != nil {
		return none(err)
	}
	after, err := change.ReadPlane(path)
	if err != nil {
		return none(err)
	}
	if before.Facts().SHA256 != after.Facts().SHA256 {
		return none(change.ErrPlaneChanged)
	}
	// Asked last, so a write during the reads is not missed.
	info, err := os.Stat(path)
	if err != nil {
		return none(fmt.Errorf("%w: %w", change.ErrPlane, err))
	}
	return after.Facts(), cfg, info.ModTime().UTC(), nil
}

// countedFrom is the time since which the apply in force and the plane's
// configuration have both stood, as far as the files say, and whose it is. The
// backup keeps the first apply's time through an undo and another apply. The
// exchange makes a new file, so the file's own time is no earlier than the
// apply that made it, and one written to later counts fewer calls. So does a
// configuration: until it was written it may have been another. The zero time
// is a file's that is not known.
func countedFrom(backup, file, config time.Time) (time.Time, TimeOf) {
	switch {
	case config.After(backup) && config.After(file):
		return config, TimeOfPlane
	case file.IsZero():
		return backup, TimeOfBackupAlone
	case file.After(backup):
		return file, TimeOfFile
	}
	return backup, TimeOfBackup
}

// fileNow is the client's file against the one the plan leaves, and when it was
// last written to, which is the zero time where no regular file was seen.
// Recorded has opened its directory, to which no link leads.
func fileNow(p change.Plan) (FileState, time.Time) {
	table, _ := clients.Find(p.FileKind)
	info, err := os.Lstat(p.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist), err == nil && !info.Mode().IsRegular():
		return FileChanged, time.Time{}
	case err != nil:
		return FileNotRead, time.Time{}
	}
	modified := info.ModTime().UTC()
	raw, err := files.ReadRegularOf(p.Path, int64(table.MaxBytes), info)
	switch {
	case errors.Is(err, files.ErrTooLarge), errors.Is(err, files.ErrNotJudged), errors.Is(err, fs.ErrNotExist):
		return FileChanged, modified
	case err != nil:
		return FileNotRead, modified
	case digest(raw) != p.After:
		return FileChanged, modified
	}
	return FileAsApplied, modified
}

// listed is the chains a report lists, in order, and how many it only counts.
// The first that shows each thing is always among them, and one larger than
// maxChainBytes never is.
func listed(all []Chain) ([]Chain, int, error) {
	var fit []Chain
	for _, c := range all {
		n, err := c.size()
		if err != nil {
			return nil, 0, err
		}
		if n <= maxChainBytes {
			fit = append(fit, c)
		}
	}
	keep := map[int]bool{}
	for _, s := range []Shows{ShowsAllowed, ShowsStopped} {
		if i := slices.IndexFunc(fit, func(c Chain) bool { return c.Shows == s }); i >= 0 {
			keep[i] = true
		}
	}
	for i := 0; i < len(fit) && len(keep) < MaxChains; i++ {
		keep[i] = true
	}
	out := []Chain{}
	for i, c := range fit {
		if keep[i] {
			out = append(out, c)
		}
	}
	return out, len(all) - len(out), nil
}

// enforces reports whether a plane in the mode acts on what it decides.
func enforces(mode string) bool {
	return mode == gatewayconfig.ModeEnforce || mode == gatewayconfig.ModeApprove || mode == gatewayconfig.ModeLockdown
}

// derive fills what follows from the rest of the chain: what it shows, or why
// it shows nothing, and what to do next.
func (c *Chain) derive() {
	c.Shows, c.Because = c.shows()
	switch c.State {
	case StateWaiting:
		c.Next = NextApprovals
	case StateRefused:
		c.Next = NextRules
	case StateUncertain, StateFailed:
		c.Next = NextServer
	default:
		c.Next = ""
	}
}

func (c *Chain) shows() (Shows, Reason) {
	effect, err := contract.ParseEffect(c.Effect)
	switch {
	case c.State == StateBroken:
		return "", ReasonBroken
	case c.State == StateIndeterminate:
		return "", ReasonIndeterminate
	case err != nil:
		return "", ReasonUnclassified
	case !enforces(c.Mode):
		return "", ReasonNotEnforced
	case c.State == StateUncertain:
		return "", ReasonUncertain
	case c.State == StateRefused || c.Events.Held != "":
		if !contract.IsMaterial(effect) {
			return "", ReasonRead
		}
		return ShowsStopped, ""
	case c.State != StateRan:
		return "", ReasonNotRun
	case c.Decision == nil || c.Decision.Verdict != "ALLOW":
		return "", ReasonNotAllow
	}
	return ShowsAllowed, ""
}

// derive fills what follows from the rest of the report.
func (r *Report) derive() {
	shows := func(s Shows) bool { return slices.ContainsFunc(r.Chains, func(c Chain) bool { return c.Shows == s }) }
	r.Because = nil
	add := func(m Missing, holds bool) {
		if holds {
			r.Because = append(r.Because, m)
		}
	}
	add(MissingAllowed, !shows(ShowsAllowed))
	add(MissingStopped, !shows(ShowsStopped))
	add(MissingFileChanged, r.File == FileChanged)
	add(MissingFileNotRead, r.File == FileNotRead)
	add(MissingShadowed, r.Shadow.State == change.ShadowFound)
	add(MissingShadowUnknown, r.Shadow.State == change.ShadowUnknown)
	add(MissingPlaneChanged, r.Plane.SHA256 != r.Plane.PlannedSHA256)
	r.Result = Shown
	if len(r.Because) > 0 {
		r.Result = NotShown
	}
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func isUTC(t time.Time) bool {
	_, offset := t.Zone()
	return !t.IsZero() && offset == 0
}
