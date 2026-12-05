package checkpoint

import (
	"fmt"
	"slices"

	evidencev1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1alpha1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
)

// line is one present evidence line: what the judgement reads of it.
type line struct {
	digest, eventID, prevID, link, request string
	proposed                               bool
	// first is whether the line is in the first exported segment.
	first bool
}

// requestLines is one request's present lines in the exports' order, by
// event id and by the link that names their predecessor.
type requestLines struct {
	id        string
	lines     []*line
	byEventID map[string]*line
	children  map[string][]*line
	// succeeded is every event id a line names as its predecessor.
	succeeded map[string]bool
	// twice is an event id two different lines carry.
	twice bool
}

// trail is every present line by its digest and by its request.
type trail struct {
	byDigest map[string]*line
	requests map[string]*requestLines
	query    Filters
	partial  bool
	pruned   bool
	// origin is the checkpoint each accepted seal came from, and lowest
	// each plane's lowest sequence with a seal naming a present line.
	origin    map[*evidencev1alpha1.Seal]*evidencev1alpha1.Checkpoint
	lowest    map[string]uint64
	events    int
	gaps, dup int
}

// checkExports refuses exports that do not chain: the first starts at the
// beginning, each next after the cursor the one before ended at, the last
// reached the end, and every one asked the same filters.
func checkExports(exports []Export) error {
	switch {
	case len(exports) == 0:
		return fmt.Errorf("%w: no evidence export", ErrInput)
	case len(exports) > MaxExports:
		return fmt.Errorf("%w: %d exports, the bound is %d", ErrBound, len(exports), MaxExports)
	case exports[0].After != "":
		return fmt.Errorf("%w: export 1 starts after a cursor", ErrInput)
	case !exports[len(exports)-1].EndReached:
		return fmt.Errorf("%w: the last export did not reach the end", ErrInput)
	}
	for i := 1; i < len(exports); i++ {
		prev, x := exports[i-1], exports[i]
		switch {
		case prev.EndReached || prev.NextCursor == "" || x.After != prev.NextCursor:
			return fmt.Errorf("%w: export %d does not start where export %d ended", ErrInput, i+1, i)
		case !sameFilters(prev.Filters, x.Filters):
			return fmt.Errorf("%w: export %d asks other filters than export %d", ErrInput, i+1, i)
		}
	}
	return nil
}

func sameFilters(a, b Filters) bool {
	return slices.Equal(a.Requests, b.Requests) && slices.Equal(a.Runs, b.Runs) && slices.Equal(a.Tenants, b.Tenants) &&
		slices.Equal(a.Projects, b.Projects) && slices.Equal(a.Kinds, b.Kinds)
}

// readTrail reads every event of the exports. A line the codec refuses, one
// with no event id or request id, one of another tenant or project, and one
// the query leaves out are refused: none is a line an export of the
// verified scope writes.
func readTrail(in Input) (*trail, error) {
	if err := checkExports(in.Exports); err != nil {
		return nil, err
	}
	q := in.Exports[0].Filters
	t := &trail{byDigest: map[string]*line{}, requests: map[string]*requestLines{}, query: q,
		partial: len(q.Runs) > 0 || len(q.Kinds) > 0, pruned: in.Exports[0].PrunedBefore > 0}
	first := true
	for xi, x := range in.Exports {
		t.gaps += x.Gaps
		t.dup += x.Duplicates
		first = first && x.Source == in.Exports[0].Source
		for ei, raw := range x.Events {
			if t.events++; t.events > MaxEvents {
				return nil, fmt.Errorf("%w: more than %d events", ErrBound, MaxEvents)
			}
			if err := t.add(in, raw, first); err != nil {
				return nil, fmt.Errorf("export %d, event %d: %w", xi+1, ei+1, err)
			}
		}
	}
	return t, nil
}

func (t *trail) add(in Input, raw []byte, first bool) error {
	l, err := evidence.ParseLine(raw)
	if err != nil {
		return fmt.Errorf("%w: the event is not an evidence line", ErrInput)
	}
	ev := l.Event()
	if err := t.admit(in, ev); err != nil {
		return err
	}
	if _, seen := t.byDigest[l.Digest()]; seen {
		return nil
	}
	ln := &line{digest: l.Digest(), eventID: ev.GetEventId(), prevID: ev.GetPrevEventId(), link: ev.GetPrevEventDigest(),
		request: ev.GetRequestId(), proposed: ev.GetKind() == controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED, first: first}
	r := t.requests[ln.request]
	if r == nil {
		if len(t.requests) >= MaxRequests {
			return fmt.Errorf("%w: more than %d requests", ErrBound, MaxRequests)
		}
		r = newRequest(ln.request)
		t.requests[ln.request] = r
	}
	t.byDigest[ln.digest] = ln
	r.place(ln)
	return nil
}

// admit refuses an event with no event id or request id, one of another
// tenant or project, and one the export's query leaves out.
func (t *trail) admit(in Input, ev *controlv1.Event) error {
	switch {
	case ev.GetEventId() == "" || ev.GetRequestId() == "":
		return fmt.Errorf("%w: an event with no event id or request id", ErrInput)
	case ev.GetTenantId() != in.Tenant || ev.GetProjectId() != in.Project:
		return fmt.Errorf("%w: an event of another tenant or project", ErrInput)
	case !t.matches(ev):
		return fmt.Errorf("%w: an event the export's query leaves out", ErrInput)
	}
	return nil
}

// place files ln among its request's lines.
func (r *requestLines) place(ln *line) {
	r.lines = append(r.lines, ln)
	if other, ok := r.byEventID[ln.eventID]; ok && other != ln {
		r.twice = true
	} else {
		r.byEventID[ln.eventID] = ln
	}
	if ln.link != "" {
		r.children[ln.link] = append(r.children[ln.link], ln)
	}
	if ln.prevID != "" {
		r.succeeded[ln.prevID] = true
	}
}

func newRequest(id string) *requestLines {
	return &requestLines{id: id, byEventID: map[string]*line{}, children: map[string][]*line{}, succeeded: map[string]bool{}}
}

// matches is the export's filters applied to one event.
func (t *trail) matches(ev *controlv1.Event) bool {
	in := func(set []string, v string) bool { return len(set) == 0 || slices.Contains(set, v) }
	return in(t.query.Requests, ev.GetRequestId()) && in(t.query.Runs, ev.GetRunId()) &&
		in(t.query.Tenants, ev.GetTenantId()) && in(t.query.Projects, ev.GetProjectId()) &&
		in(t.query.Kinds, ev.GetKind().String())
}

// excludes is whether the query leaves the whole of a request out: a
// request, tenant or project filter keeps a request whole or not at all.
func (t *trail) excludes(request, tenant, project string) bool {
	out := func(set []string, v string) bool { return len(set) > 0 && !slices.Contains(set, v) }
	return out(t.query.Requests, request) || out(t.query.Tenants, tenant) || out(t.query.Projects, project)
}
