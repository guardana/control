package change

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// Request is what Apply and Undo act on.
type Request struct {
	// PlanFile is the file that holds the plan. The backup is named by the
	// digest of its bytes, so the same file is what undoes the plan.
	PlanFile string
	// State is the directory the backup is kept in. It has to be there.
	State string
	// DryRun makes every check that writes nothing, and writes nothing.
	DryRun bool

	// Now is the time a backup states, and LookupEnv the environment the
	// client's own is taken to be, as os.LookupEnv reads it. Undo uses neither.
	Now       time.Time
	LookupEnv func(string) (string, bool)
}

// Did is what became of the client's file.
type Did string

// What Apply and Undo did, or in a dry run would do. Already and Nothing wrote
// nothing in either.
const (
	DidApply   Did = "applied"
	WouldApply Did = "would-apply"
	// Already is a file that is as the plan leaves it.
	Already   Did = "already-applied"
	DidUndo   Did = "undone"
	WouldUndo Did = "would-undo"
	// Nothing is a file that is as it was before the plan.
	Nothing Did = "nothing-to-undo"
)

// Outcome is what was done, and holds nothing of the file.
type Outcome struct {
	Did  Did
	Path string
	// Backup is where the backup stands, or in a dry run would. It is empty
	// when there was no need of one, or none that can be used.
	Backup string
	// Notes is what the operator has to know of the project's directory as it
	// is now.
	Notes []Note
	// Leftovers is the files an exchange that was cut short left beside the
	// client's, which may hold what it held. Nothing here reads or moves them.
	Leftovers []string
	// MoreLeftovers counts those past the ones named.
	MoreLeftovers int
	// NoUndo is why a file that is as the plan leaves it cannot be restored.
	NoUndo error
}

// replaceWait bounds the wait for another writer of the client's file.
var replaceWait = 10 * time.Second

// beforeBackup runs just before a backup is written, afterBackup once one is
// kept, and beforeExchange just before the client's file is exchanged, where a
// test stops or interferes.
var beforeBackup, afterBackup, beforeExchange = func() {}, func() {}, func() {}

// afterPlanJudged runs between the judgement of the plan's file and its open,
// where a test puts another in its place.
var afterPlanJudged = func() {}

// Apply puts the plan's entry in the client's file. It changes the file only
// when a plan made now would be the same one, keeps the old file in a backup
// first, and exchanges the two in one step, so a crash leaves the old file or
// the new one. A file that is as the plan leaves it is left alone.
func Apply(ctx context.Context, r Request) (Outcome, error) {
	p, sum, err := readPlan(r.PlanFile)
	if err != nil {
		return Outcome{}, err
	}
	if !p.Applicable {
		return Outcome{}, ErrNotApplicable.of(join(p.Shadow.Because))
	}
	f, err := openFile(p, ErrChanged)
	if err != nil {
		return Outcome{}, err
	}
	defer f.close()
	out, err := f.applied(ctx, r, p, sum)
	if err != nil {
		return Outcome{}, f.naming(err)
	}
	out.Notes, out.Leftovers, out.MoreLeftovers = writableBy(f.dir).notes(), f.left, f.more
	return out, nil
}

func (o *opened) applied(ctx context.Context, r Request, p Plan, sum string) (Outcome, error) {
	changed, err := p.stands(o.raw, ErrChanged)
	if err != nil {
		return Outcome{}, err
	}
	if !changed {
		return o.apply(ctx, r, p, sum)
	}
	out := Outcome{Did: Already, Path: p.Path}
	_, out.Backup, out.NoUndo = o.backupOf(r.State, p, sum)
	return out, nil
}

// stands reports whether the file is as the plan leaves it, and not as it was
// before, and refuses with other one that is neither. The digests are the
// plan's own word, and it may have them the other way round, so the entry in
// the file has to say the same.
func (p Plan) stands(file []byte, other Error) (changed bool, err error) {
	changed = digest(file) == p.After
	if !changed && digest(file) != p.Before {
		return false, other
	}
	src, err := parse(file)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrNotOfFile, err)
	}
	holds := slices.ContainsFunc(src.servers, func(s mcpsetup.Server) bool {
		return s.Name == p.Server && bytes.Equal(s.Value, p.New.bytes())
	})
	if holds != changed {
		return false, ErrNotOfFile
	}
	return changed, nil
}

// apply is Apply of a file that is as it was before the plan.
func (o *opened) apply(ctx context.Context, r Request, p Plan, sum string) (Outcome, error) {
	after, err := p.madeAgain(o.raw, r.LookupEnv)
	if err != nil {
		return Outcome{}, err
	}
	perm := o.info.Mode().Perm()
	b := Backup{
		Kind: BackupKind, PlanSHA256: sum, Path: p.Path, Before: p.Before, After: p.After,
		Mode: modeString(perm), CreatedAt: r.Now.Round(0).UTC(), File: o.raw,
	}
	s, err := openState(r.State, o.dir)
	if err != nil {
		return Outcome{}, err
	}
	defer s.close()
	out := Outcome{Did: DidApply, Path: p.Path, Backup: s.pathOf(sum)}
	if r.DryRun {
		out.Did = WouldApply
		if err := s.holds(b); err != nil && !errors.Is(err, ErrNoBackup) {
			return Outcome{}, err
		}
		return out, nil
	}
	if err := s.keep(b); err != nil {
		return Outcome{}, err
	}
	afterBackup()
	if err := o.exchange(ctx, after, perm); err != nil {
		return Outcome{}, fmt.Errorf("%w; the old file is kept in the backup %s", err, out.Backup)
	}
	return out, nil
}

// readPlan reads the plan and the digest of its file. A link is refused and
// not followed, and the file read is the very one that was judged.
func readPlan(path string) (Plan, string, error) {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		err = files.ErrLink
	}
	var raw []byte
	if err == nil {
		afterPlanJudged()
		raw, err = files.ReadOwnedOf(path, MaxBytes, 0o022, thisAccount(), info)
	}
	if err != nil {
		return Plan{}, "", fmt.Errorf("%w: %w", ErrPlanFile, err)
	}
	p, err := Read(raw)
	return p, digest(raw), err
}

// madeAgain is the client's file after the change, given only when a plan made
// of the file now is p. Where the inventory lists the rest of the client's
// files the two may differ, since the client writes to those as it runs.
func (p Plan) madeAgain(file []byte, env func(string) (string, bool)) ([]byte, error) {
	stale := func(err error) error { return fmt.Errorf("%w: %w", ErrStale, err) }
	plane, err := ReadPlane(p.Plane.Config)
	if err != nil {
		return nil, stale(err)
	}
	inv, err := p.discover(env)
	if err != nil {
		return nil, stale(err)
	}
	now, err := Build(Options{
		File: file, Inventory: inv, Project: p.Project, Given: p.Given, Server: p.Server, Plane: plane,
		TokenVariable: p.TokenVariable, AnotherServer: len(p.Differs) > 0, Managed: ManagedFile(),
		WritableBy: p.WritableBy,
	})
	if err != nil {
		return nil, stale(err)
	}
	if what := p.differsFrom(now); what != "" {
		return nil, ErrStale.of(what)
	}
	return p.Result(file)
}

// differsFrom names the first part of the plan that is not now's, past its
// inventory and the notes that follow from it.
func (p Plan) differsFrom(now Plan) string {
	p.Inventory, p.Notes, now.Inventory, now.Notes = inventory.Inventory{}, nil, inventory.Inventory{}, nil
	switch {
	case !reflect.DeepEqual(p.Plane, now.Plane):
		return "the plane's configuration"
	case !reflect.DeepEqual(p.Shadow, now.Shadow):
		return "what the client reads first: " + join(now.Shadow.Because)
	case !reflect.DeepEqual(p, now):
		return "an entry or a digest"
	}
	return ""
}

// exchange puts body in the place of the file that was judged, and of no
// other.
func (o *opened) exchange(ctx context.Context, body []byte, perm fs.FileMode) error {
	ctx, cancel := context.WithTimeout(ctx, replaceWait)
	defer cancel()
	beforeExchange()
	err := files.ReplaceJudgedIn(ctx, o.root, o.name, body, perm, o.info)
	switch {
	case errors.Is(err, files.ErrNotJudged):
		return fmt.Errorf("%w: %w", o.changed, err)
	case err != nil:
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}
