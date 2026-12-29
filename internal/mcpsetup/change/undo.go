package change

import (
	"context"
	"errors"
	"fmt"
)

// Undo puts back the client's file as it was before the plan, from the backup
// Apply kept, and only while the file is as the plan left it. The backup
// stays. A file that is as it was before is left alone. The plane's
// configuration is not looked at, since a plan may be undone without it.
func Undo(ctx context.Context, r Request) (Outcome, error) {
	p, sum, err := readPlan(r.PlanFile)
	if err != nil {
		return Outcome{}, err
	}
	out, err := undo(ctx, r, p, sum)
	if errors.Is(err, ErrEdited) {
		err = byHand(err, p, sum, r.State)
	}
	return out, err
}

// byHand is the refusal of a file that was changed, with the way back that is
// left: nothing but a hand can tell the old entry from what was changed since.
func byHand(refusal error, p Plan, sum, state string) error {
	const anew = "; to call through the plane, plan again after that, apply the new plan, make the calls and verify with the new plan"
	_, at, err := recorded(p, sum, state)
	if err != nil {
		return fmt.Errorf("%w; undo leaves such a file alone: make it, by hand, a regular file that holds the server's entry as it was before the plan; "+
			"there is no backup to take it from: %w"+anew, refusal, err)
	}
	return fmt.Errorf("%w; undo leaves such a file alone: make it, by hand, a regular file that holds the server's entry as the backup %s holds it, "+
		"whose file_base64 is the old file in base64"+anew, refusal, at)
}

func undo(ctx context.Context, r Request, p Plan, sum string) (Outcome, error) {
	f, err := openFile(p, ErrEdited)
	if err != nil {
		return Outcome{}, err
	}
	defer f.close()
	out, err := f.undone(ctx, r, p, sum)
	if err != nil {
		return Outcome{}, f.naming(err)
	}
	out.Leftovers, out.MoreLeftovers = f.left, f.more
	return out, nil
}

func (o *opened) undone(ctx context.Context, r Request, p Plan, sum string) (Outcome, error) {
	changed, err := p.stands(o.raw, ErrEdited)
	if err != nil {
		return Outcome{}, err
	}
	if !changed {
		return Outcome{Did: Nothing, Path: p.Path}, nil
	}
	b, at, err := o.backupOf(r.State, p, sum)
	if err != nil {
		return Outcome{}, err
	}
	was, err := b.perm()
	if err != nil {
		return Outcome{}, err
	}
	if r.DryRun {
		return Outcome{Did: WouldUndo, Path: p.Path, Backup: at}, nil
	}
	// The old file may hold credentials the new one does not, so neither a
	// mode widened since nor one narrowed since lets anybody read more.
	if err := o.exchange(ctx, b.File, o.info.Mode().Perm()&was); err != nil {
		return Outcome{}, err
	}
	return Outcome{Did: DidUndo, Path: p.Path, Backup: at}, nil
}

// Recorded is the plan in the file and the backup Apply kept of it, held to
// what Undo holds them to. The project's directory has to be there and its
// file may be in any state.
func Recorded(planFile, state string) (Plan, Backup, error) {
	p, sum, err := readPlan(planFile)
	if err != nil {
		return Plan{}, Backup{}, err
	}
	b, _, err := recorded(p, sum, state)
	if err != nil {
		return Plan{}, Backup{}, err
	}
	return p, b, nil
}

// BackupPath is where the backup Recorded reads stands.
func BackupPath(planFile, state string) (string, error) {
	p, sum, err := readPlan(planFile)
	if err != nil {
		return "", err
	}
	_, at, err := recorded(p, sum, state)
	return at, err
}

// recorded is the backup of the plan, and where it stands, whatever became of
// the client's file.
func recorded(p Plan, sum, state string) (Backup, string, error) {
	root, dir, err := openProject(p)
	if err != nil {
		return Backup{}, "", err
	}
	defer func() { _ = root.Close() }()
	return (&opened{dir: dir}).backupOf(state, p, sum)
}

// backupOf is the backup of the plan, and where it stands. One that is not of
// this plan's change is refused.
func (o *opened) backupOf(state string, p Plan, sum string) (Backup, string, error) {
	s, err := openState(state, o.dir)
	if err != nil {
		return Backup{}, "", err
	}
	defer s.close()
	_, b, err := s.read(sum)
	if err != nil {
		return Backup{}, "", err
	}
	if b.PlanSHA256 != sum || b.Path != p.Path || b.Before != p.Before || b.After != p.After {
		return Backup{}, "", ErrOtherBackup
	}
	return b, s.pathOf(sum), nil
}
