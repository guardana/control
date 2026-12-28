package verify

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// part is one part of a report and whether it is one no report has.
type part struct {
	what  string
	wrong bool
}

func firstWrong(parts []part) error {
	for _, p := range parts {
		if p.wrong {
			return malformed(p.what)
		}
	}
	return nil
}

func malformed(what string) error { return fmt.Errorf("%w: %s", ErrMalformed, what) }

// check refuses a report Build does not make.
func (r Report) check() error {
	if r.Kind != Kind {
		return ErrKind
	}
	if err := firstWrong([]part{
		{"a digest", slices.ContainsFunc([]string{r.PlanSHA256, r.Export.SHA256, r.Plane.SHA256, r.Plane.PlannedSHA256},
			func(s string) bool { return !isDigest(s) })},
		{"a path", !isText(r.Path, maxPathBytes) || !isText(r.Plane.Config, maxPathBytes)},
		{"the server or the plane's names", !isText(r.Server, maxTextBytes) || !isText(r.Plane.Tenant, maxTextBytes) ||
			!isText(r.Plane.Project, maxTextBytes) || !isText(r.Plane.Upstream, maxTextBytes)},
		{"the time the plan was applied", !isUTC(r.AppliedAt)},
		{"the time the calls are counted from", !r.isCounted()},
		{"the state of the client's file", !slices.Contains([]FileState{FileAsApplied, FileChanged, FileNotRead}, r.File)},
		{"the shadow", !isShadow(r.Shadow)},
		{"the sentence on who called", r.Caller != Caller},
		{"chains", r.Chains == nil || len(r.Chains) > MaxChains},
		{"a count", min(r.Export.Events, r.NotListed, r.PassedOver.BeforeApplied, r.PassedOver.OtherPlane, r.PassedOver.NoProposal) < 0},
		{"the gaps", !areGaps(r.Gaps)},
	}); err != nil {
		return err
	}
	for i, c := range r.Chains {
		if err := c.check(r.CountedFrom); err != nil {
			return fmt.Errorf("%w (chain %d)", err, i)
		}
	}
	derived := r
	derived.derive()
	return firstWrong([]part{{"a result that does not follow from the rest", !reflect.DeepEqual(derived, r)}})
}

// isCounted reports whether the time the calls are counted from may be that of
// what it is said to be of.
func (r Report) isCounted() bool {
	if !isUTC(r.CountedFrom) {
		return false
	}
	switch r.CountedFromTimeOf {
	case TimeOfFile, TimeOfPlane:
		return r.CountedFrom.After(r.AppliedAt)
	case TimeOfBackup:
		return r.CountedFrom.Equal(r.AppliedAt)
	case TimeOfBackupAlone:
		return r.CountedFrom.Equal(r.AppliedAt) && r.File != FileAsApplied
	}
	return false
}

// check refuses a chain Build does not list.
func (c Chain) check(from time.Time) error {
	n, err := c.size()
	if err != nil {
		return err
	}
	derived := c
	derived.derive()
	broken := c.State == StateBroken || c.State == StateIndeterminate
	timed := isUTC(c.ProposedAt) && c.ProposedAt.After(from)
	return firstWrong([]part{
		{"a chain over its bound", n > maxChainBytes},
		{"a chain's state", !slices.Contains(states, c.State)},
		{"a chain's time", !timed && (!broken || !c.ProposedAt.IsZero())},
		{"a chain's tool", c.ToolWithheld != (c.Tool == "") || c.Tool != "" && !isToolName(c.Tool)},
		{"a chain's text", slices.ContainsFunc(c.texts(), func(s string) bool { return text(s) != s })},
		{"a chain's effect, mode, verdict or status", slices.ContainsFunc(c.words(), func(s string) bool { return !isWord(s) })},
		{"a chain whose events do not make its state", !broken && !c.happened()},
		{"what a chain shows", derived != c},
	})
}

// texts is the chain's words of an export.
func (c Chain) texts() []string {
	e := c.Events
	out := []string{c.RequestID, e.Proposed, e.Decided, e.Held, e.Started, e.Ended}
	for _, d := range []*Decision{c.Decision, c.Block} {
		if d != nil {
			out = append(append(append(out, d.ID), d.Codes...), d.RuleIDs...)
		}
	}
	if c.Policy != nil {
		out = append(out, c.Policy.Digest, c.Policy.Version)
	}
	return out
}

// words is the names of the contract's values the chain has.
func (c Chain) words() []string {
	out := []string{c.Effect, c.Mode}
	for _, d := range []*Decision{c.Decision, c.Block} {
		if d != nil {
			out = append(out, d.Verdict)
		}
	}
	if c.Status != "" {
		out = append(out, c.Status)
	}
	return out
}

// happened reports whether the chain names the events its state is made of.
func (c Chain) happened() bool {
	e := c.Events
	started, ended := e.Started != "", e.Ended != ""
	decided := c.Decision != nil
	return c.identified() && decided == (e.Decided != "") &&
		(decided || !started && !ended && e.Held == "") &&
		(c.Status != "") == (started && ended) && (c.Block == nil || c.State == StateRefused) &&
		slices.Contains(c.states(), c.State)
}

// identified reports whether the chain names its request and its proposal, and
// has as many events as it names.
func (c Chain) identified() bool {
	e := c.Events
	named := slices.DeleteFunc([]string{e.Proposed, e.Decided, e.Held, e.Started, e.Ended}, func(id string) bool { return id == "" })
	return c.RequestID != "" && e.Proposed != "" && e.Count >= len(named)
}

// states is what the chain's events and status may add up to. An approval that
// was given or lapsed is not among the events named.
func (c Chain) states() []State {
	switch started := c.Events.Started != ""; {
	case started && c.Status == "SUCCESS":
		return []State{StateRan, StateFailed}
	case started && (c.Status == "FAILURE" || c.Status == "BLOCKED"):
		return []State{StateFailed}
	case started:
		return []State{StateUncertain}
	case c.Events.Ended != "":
		return []State{StateRefused}
	case c.Events.Held != "":
		return []State{StateWaiting, StateUnfinished}
	}
	return []State{StateUnfinished}
}

func isShadow(s change.Shadow) bool {
	known := []change.Reason{
		change.ReasonLocalServer, change.ReasonNoHomeFile, change.ReasonHomeFileRefused, change.ReasonMaybeMoved,
		change.ReasonOtherSpelling, change.ReasonNotJudged, change.ReasonManagedFile, change.ReasonManagedNotLookedFor,
	}
	// Taking the stated reasons out of the known ones, in order, leaves none
	// stated twice, out of place or unknown.
	in := slices.DeleteFunc(known, func(r change.Reason) bool { return !slices.Contains(s.Because, r) })
	if !slices.Equal(in, s.Because) {
		return false
	}
	switch {
	case len(in) == 0:
		return s.State == change.ShadowNone
	case in[0] == change.ReasonLocalServer:
		return s.State == change.ShadowFound
	}
	return s.State == change.ShadowUnknown
}

// areGaps reports whether each gap is a known one, stated once and in order,
// the standing one first.
func areGaps(gaps []Gap) bool {
	var codes []GapCode
	for _, g := range gaps {
		codes = append(codes, g.Code)
		if (g.Detail != "") != (g.Code == GapExportNotWhole) || g.Detail != "" && !isText(g.Detail, maxTextBytes) {
			return false
		}
	}
	return slices.Equal(codes, []GapCode{GapExportNotVerified}) || slices.Equal(codes, []GapCode{GapExportNotVerified, GapExportNotWhole})
}

// isText reports whether s is there, within limit and as text leaves it.
func isText(s string, limit int) bool { return s != "" && len(s) <= limit && text(s) == s }

func isWord(s string) bool {
	return s != "" && len(s) <= 32 && only(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")
}

func isDigest(s string) bool { return len(s) == 64 && only(s, "0123456789abcdef") }

// only reports whether s is made of set's bytes.
func only(s, set string) bool { return strings.Trim(s, set) == "" }
