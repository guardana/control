package notify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/approvals"
)

// viewSuffix names the projection beside a record in an approvals
// directory, whose absence the entry itself reports.
const viewSuffix = ".view.json"

// writable judges an entry for this account; a test stands in for another
// account with its own.
var writable = writableHere

// readHeld refuses an approvals directory this account may write, or holding
// an entry it may write, then lists the directory read-only. Under the
// directory authority write access is the approval authority, which a
// notifier must not hold.
func readHeld(ctx context.Context, dir string) (approvals.Listing, error) {
	if err := checkNotWritable(dir); err != nil {
		return approvals.Listing{}, err
	}
	r, err := approvals.OpenReader(dir)
	if err != nil {
		return approvals.Listing{}, fmt.Errorf("the approvals directory %s: %w", dir, err)
	}
	l, err := r.List(ctx)
	if err = errors.Join(err, r.Close()); err != nil {
		return approvals.Listing{}, fmt.Errorf("the approvals directory %s: %w", dir, err)
	}
	return l, nil
}

// checkNotWritable refuses, naming the path, a directory this account may
// write or a regular file or directory in it this account may write.
func checkNotWritable(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("the approvals directory: %w", err)
	}
	if err := judgeNotWritable(dir, info); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("the approvals directory: %w", err)
	}
	for _, e := range entries {
		if !e.Type().IsRegular() && !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("the approvals directory: %w", err)
		}
		if err := judgeNotWritable(path, info); err != nil {
			return err
		}
	}
	return nil
}

func judgeNotWritable(path string, info os.FileInfo) error {
	can, err := writable(path, info)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %s: %w", ErrHeldWritable, path, err)
	case can:
		return fmt.Errorf("%w: %s", ErrHeldWritable, path)
	}
	return nil
}

// heldCalls delivers each pending, unexpired call of the listing that the
// held list has not marked. A name the listing could not read is a Failure,
// and so is a listing it could not finish; so is a pending call whose
// projection is missing or names another approval or digest, since the
// notice's tool and principal come from it.
func (d *deliveries) heldCalls(ctx context.Context, l approvals.Listing) error {
	records := 0
	for _, p := range l.Problems {
		if strings.HasSuffix(p.Name, viewSuffix) {
			continue
		}
		records++
		d.failed(p.Name, fmt.Errorf("%w: %w", ErrHeld, p.Err))
	}
	if !l.Complete && records == 0 {
		d.failed(d.o.HeldDir, fmt.Errorf("%w: the listing stopped before the last record", ErrHeld))
	}
	for _, e := range l.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.heldCall(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

func (d *deliveries) heldCall(ctx context.Context, e approvals.Entry) error {
	rec, a := e.Record, e.Record.Approval
	switch {
	case a.GetState() != controlv1.ApprovalState_APPROVAL_STATE_PENDING:
		d.sum.Answered++
		return nil
	case a.GetExpiresAt() == nil || !d.o.Now().Before(a.GetExpiresAt().AsTime()):
		d.sum.Expired++
		return nil
	}
	k := HeldKey(rec.ApprovalID)
	if d.s.held.keys[k] {
		d.sum.AlreadyDelivered++
		return nil
	}
	v := e.View
	if v == nil || v.ApprovalID != rec.ApprovalID || v.ActionDigest != a.GetActionDigest() {
		d.failed(k, fmt.Errorf("%w: its projection is missing or names another approval", ErrHeld))
		return nil
	}
	line, err := MarshalNotice(Notice{
		Source: SourceHeld, TenantID: rec.Tenant, ProjectID: rec.Project,
		ApprovalID: rec.ApprovalID, ActionDigest: a.GetActionDigest(), ToolName: v.Action, Principal: v.Principal,
		ExpiresAt: a.GetExpiresAt().AsTime().UTC().Format(expiresLayout),
	})
	if err != nil {
		d.failed(k, fmt.Errorf("%w: %w", ErrHeld, err))
		return nil
	}
	return d.send(ctx, d.s.held, k, line)
}
