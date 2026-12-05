package checkpoint

import (
	"cmp"
	"slices"

	evidencev1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1alpha1"
)

// outcome is what the checks found of one request.
type outcome struct {
	altered bool
	// missing is an event a link or a seal names that is not present and
	// no prune explains; pruned, one a prune explains.
	missing, pruned bool
	covered         map[*line]bool
}

// checkLines judges the present lines alone: an event id two lines carry,
// a link that does not name the line its predecessor id names, an empty
// link after a filled one, a link into another request, and a link naming a
// line not present.
func (t *trail) checkLines(r *requestLines, o *outcome) {
	if r.twice {
		o.altered = true
	}
	for _, y := range r.lines {
		if x := r.byEventID[y.prevID]; y.prevID != "" && x != nil {
			if (y.link != "" && y.link != x.digest) || (y.link == "" && x.link != "") {
				o.altered = true
			}
			continue
		}
		if y.link == "" {
			continue
		}
		if prev := t.byDigest[y.link]; prev != nil {
			o.altered = o.altered || prev.request != y.request
			continue
		}
		t.missingBefore(r, y, o)
	}
}

// missingBefore classes the events missing before y, whose link names a line
// not present: a prune explains them only when the export says segments
// before it were pruned, y is in the first exported segment, and no line of
// its request comes before it.
func (t *trail) missingBefore(r *requestLines, y *line, o *outcome) {
	if t.pruned && y.first && r.lines[0] == y {
		o.pruned = true
		return
	}
	o.missing = true
}

// checkSeals judges every seal naming the request, one chain at a time and
// within a chain from the longest seal down.
func (t *trail) checkSeals(r *requestLines, seals []*evidencev1alpha1.Seal, o *outcome) {
	byChain := map[string][]*evidencev1alpha1.Seal{}
	for _, s := range seals {
		byChain[s.GetChainStartDigest()] = append(byChain[s.GetChainStartDigest()], s)
	}
	starts := make([]string, 0, len(byChain))
	for start := range byChain {
		starts = append(starts, start)
	}
	slices.Sort(starts)
	for _, start := range starts {
		list := byChain[start]
		if t.byDigest[start] == nil && !slices.ContainsFunc(list, t.lastPresent) {
			t.absentChain(r, list, o)
			continue
		}
		slices.SortFunc(list, func(a, b *evidencev1alpha1.Seal) int {
			return cmp.Or(cmp.Compare(b.GetEventCount(), a.GetEventCount()), cmp.Compare(a.GetLastLineDigest(), b.GetLastLineDigest()))
		})
		w := &walker{t: t, r: r, o: o, start: start, known: map[uint64]*line{}}
		for _, s := range list {
			w.seal(s)
		}
	}
}

// walker places one chain's present lines at their positions, 1 being the
// chain's ACTION_PROPOSED, as its seals count them.
type walker struct {
	t     *trail
	r     *requestLines
	o     *outcome
	start string
	known map[uint64]*line
	// prefixEnd is the last position of the events missing before the
	// earliest line a walk back reached.
	prefixEnd uint64
}

// seal judges one seal: the line at its count must be the line it names.
func (w *walker) seal(s *evidencev1alpha1.Seal) {
	count := s.GetEventCount()
	last := w.t.byDigest[s.GetLastLineDigest()]
	if at, ok := w.known[count]; ok {
		w.o.altered = w.o.altered || at != last
		return
	}
	switch {
	case last != nil:
		w.back(last, count)
	case count <= w.prefixEnd:
		// Among the events a walk back found missing, and classed there.
	case w.t.byDigest[w.start] != nil:
		w.forward(count)
	default:
		w.o.missing = true
	}
}

// back walks the links from the sealed line at position pos to the chain's
// start, which must be an ACTION_PROPOSED with an empty link, the seal's
// chain start, at position 1.
func (w *walker) back(cur *line, pos uint64) {
	for steps := 0; ; steps++ {
		if prior, ok := w.known[pos]; ok {
			w.o.altered = w.o.altered || prior != cur
			return
		}
		if cur.request != w.r.id || steps > len(w.r.lines) {
			w.o.altered = true
			return
		}
		w.known[pos], w.o.covered[cur] = cur, true
		if cur.link == "" {
			w.o.altered = w.o.altered || pos != 1 || !cur.proposed || cur.digest != w.start
			return
		}
		if pos == 1 {
			w.o.altered = true
			return
		}
		prev := w.t.byDigest[cur.link]
		if prev == nil {
			w.prefixEnd = max(w.prefixEnd, pos-1)
			w.t.missingBefore(w.r, cur, w.o)
			return
		}
		cur, pos = prev, pos-1
	}
}

// forward walks from the chain's start along the one line linking to each
// toward a seal at count whose last line is not present: reaching count
// finds another line there, and stopping short finds events missing.
func (w *walker) forward(count uint64) {
	cur := w.t.byDigest[w.start]
	if cur.request != w.r.id || !cur.proposed || cur.link != "" {
		w.o.altered = true
		return
	}
	for pos := uint64(1); ; pos++ {
		if prior, ok := w.known[pos]; (ok && prior != cur) || pos > uint64(len(w.r.lines)) {
			w.o.altered = true
			return
		}
		w.known[pos], w.o.covered[cur] = cur, true
		if pos == count {
			w.o.altered = true
			return
		}
		next := w.r.children[cur.digest]
		switch {
		case len(next) == 1:
			cur = next[0]
		case len(next) > 1 || w.r.succeeded[cur.eventID]:
			w.o.altered = true
			return
		default:
			w.o.missing = true
			return
		}
	}
}

// verdict is the request's one verdict, by precedence: altered, filtered,
// truncated, unsealed, pruned, verified. Missing events the query explains
// are filtered: a request the query leaves out whole, or one present only in
// part under a run or kind filter.
func (t *trail) verdict(r *requestLines, o *outcome, tenant, project string) Request {
	req := Request{ID: r.id, Sealed: len(o.covered), Tail: len(r.lines) - len(o.covered)}
	switch {
	case o.altered:
		req.Verdict = Altered
	case t.excludes(r.id, tenant, project) || (t.partial && (o.missing || o.pruned)):
		req.Verdict = Filtered
	case o.missing:
		req.Verdict = Truncated
	case req.Tail > 0:
		req.Verdict = Unsealed
	case o.pruned:
		req.Verdict = Pruned
	default:
		req.Verdict = Verified
	}
	return req
}
