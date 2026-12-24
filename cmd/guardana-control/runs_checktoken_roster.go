package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/runs/signedruns"
	"github.com/guardana/control/internal/trust"
)

// signedRefusal is what is wrong with the flags of a signed layout: the
// four are given together, each once, or none is.
func (a *checkTokenArgs) signedRefusal() string {
	signed := []valueList{a.roster, a.rootKey, a.rosterID, a.floorDir}
	switch {
	case !slices.ContainsFunc(signed, func(l valueList) bool { return len(l) != 0 }):
		return ""
	case slices.ContainsFunc(signed, func(l valueList) bool { return !givenOnce(l) }):
		return "--roster, --root-key, --roster-id and --floor-dir are given together, each once, or none of them"
	case !trust.ValidRosterID(a.rosterID[0]):
		return "--roster-id is not an id a roster may carry"
	}
	return ""
}

// takenRoster is the serial and digest of the last roster a helper took.
type takenRoster struct {
	serial int64
	digest string
}

// checkSigned judges token on a signed layout through the operator ports,
// over a roster port opened for this request alone: one held across requests
// would go on answering from memory once the roster file cannot be read.
// The roster that decided is held to the plane's floor after the decision,
// and where it is not the floor's the token is unjudged, whatever was
// answered, but for a run of another tenant or project: that is refused by
// its record alone, which no roster changes.
func (h *tokenHelper) checkSigned(ctx context.Context, token string, now time.Time) (runs.Answer, error) {
	roster, err := h.a.openRoster(ctx, now)
	if err != nil {
		return runs.AnswerUnknown, err
	}
	judge, err := h.a.judge(roster)
	if err != nil {
		return runs.AnswerUnknown, err
	}
	c, err := runs.OpenSignedChecker(h.a.dir, runs.SignedOptions{Judge: judge, PlaneOwned: checkTokenPlaneOwned})
	if err != nil {
		return runs.AnswerUnknown, err
	}
	answer, err := h.ask(ctx, c, token, now)
	if answer == runs.AnswerBad && otherScope(err) {
		return answer, err
	}
	if untaken := h.takenByPlane(ctx, roster); untaken != nil {
		return runs.AnswerUnknown, untaken
	}
	return answer, err
}

// otherScope reports whether err refuses a run of another tenant or project.
func otherScope(err error) bool {
	var r *runs.Refusal
	return errors.As(err, &r) && r.Cause == runs.CauseIdentity
}

// openRoster opens the port over the roster at now, which reads the floor
// under no lock and never raises it.
func (a *checkTokenArgs) openRoster(ctx context.Context, now time.Time) (*askedRoster, error) {
	root, err := readPublicKey("--root-key", a.rootKey[0])
	if err != nil {
		return nil, err
	}
	r, err := openRoster(ctx, trust.Config{Kind: trust.KindFile, Root: root, RosterID: a.rosterID[0], Path: a.roster[0],
		FloorDir: a.floorDir[0], FloorReadOnly: true, Clock: func() time.Time { return now }})
	if err != nil {
		return nil, fmt.Errorf("--roster: %w", err)
	}
	return &askedRoster{Roster: r}, nil
}

// judge is a plane's judge over r for the tenant and project asked.
func (a *checkTokenArgs) judge(r trust.Roster) (runs.Judge, error) {
	authn, err := operators.NewAuthenticator("", r, operators.Bounds{})
	if err != nil {
		return nil, err
	}
	authz, err := operators.NewAuthorizer("", r, operators.Bounds{})
	if err != nil {
		return nil, err
	}
	return signedruns.New(authn, authz, a.tenant[0], a.project[0])
}

// askedRoster is a roster port that keeps the digest of every roster it
// answered from, since the port may take a later one between two lookups.
type askedRoster struct {
	trust.Roster
	mu      sync.Mutex
	digests []string
}

// Lookup is the port's answer, its roster's digest kept.
func (r *askedRoster) Lookup(ctx context.Context, keyID string) trust.Answer {
	a := r.Roster.Lookup(ctx, keyID)
	if a.State() != trust.StateUnavailable {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.digests = append(r.digests, a.RosterDigest())
	}
	return a
}

// only reports whether every roster answered from has digest.
func (r *askedRoster) only(digest string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !slices.ContainsFunc(r.digests, func(d string) bool { return d != digest })
}

// takenByPlane refuses the roster r decided with unless the plane holds it:
// one roster, at the serial and digest its floor holds now, and not below
// the serial this helper took last, nor at it with another digest. The plane
// raises the floor before it takes a roster, so a roster the plane refused,
// or one it could not raise the floor to, is never taken here.
func (h *tokenHelper) takenByPlane(ctx context.Context, r *askedRoster) error {
	s := r.Status(ctx)
	switch {
	case s.Health != trust.HealthUsable:
		return untakenRoster(s.Last)
	case !r.only(s.Digest):
		return errors.New("--roster: the roster changed while the request was judged")
	}
	floor, err := policystate.ReadAuthority(h.a.floorDir[0], s.RosterID)
	switch {
	case err != nil:
		return fmt.Errorf("--floor-dir: %w", err)
	case s.Serial != floor.Serial:
		return fmt.Errorf("--roster: serial %d is not the floor's serial %d: the plane has not taken it", s.Serial, floor.Serial)
	case s.Digest != floor.Digest:
		return fmt.Errorf("--roster: serial %d is the floor's serial %d with another digest", s.Serial, floor.Serial)
	case s.Serial < h.taken.serial:
		return fmt.Errorf("--roster: serial %d is below this helper's last serial %d", s.Serial, h.taken.serial)
	case s.Serial == h.taken.serial && s.Digest != h.taken.digest:
		return fmt.Errorf("--roster: serial %d is this helper's last serial %d with another digest", s.Serial, h.taken.serial)
	}
	h.taken = takenRoster{serial: s.Serial, digest: s.Digest}
	h.note.taken(s)
	return nil
}

// rosterCauses says what each cause of a roster port that holds no roster
// means for this command's flags.
var rosterCauses = map[trust.Cause]string{
	trust.CauseUnreadable:    "--roster: the file cannot be read",
	trust.CauseRefused:       "--roster: the file is no roster --root-key vouches for",
	trust.CauseOtherRoster:   "--roster: the roster is not --roster-id's",
	trust.CauseFuture:        "--roster: the roster is dated after the clock",
	trust.CauseExpired:       "--roster: the roster has expired",
	trust.CauseBelowFloor:    "--roster: its serial is below the floor's",
	trust.CauseForked:        "--roster: its serial is the floor's with another digest",
	trust.CauseFloor:         "--floor-dir: the floor of --roster-id cannot be read",
	trust.CauseFloorNoSerial: "--floor-dir: the plane has not taken a roster yet: the floor holds no serial",
}

// untakenRoster is why the port holds no roster that may answer.
func untakenRoster(c trust.Cause) error {
	says, ok := rosterCauses[c]
	if !ok {
		says = "--roster: no roster may answer"
	}
	return fmt.Errorf("%s (%s)", says, c)
}

// taken is judged for the roster a port holds.
func (n *rosterNote) taken(s trust.Status) {
	line := fmt.Sprintf("%s: %s: judged with roster %s serial %d, expires %s", brand.CLI, n.command,
		oneLine(s.RosterID), s.Serial, s.ExpiresAt.UTC().Format(time.RFC3339))
	if line != n.said {
		n.said = line
		writeLine(n.w, line)
	}
}
