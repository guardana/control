package checkpoint

import (
	"slices"

	evidencev1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1alpha1"
)

// lastPresent is whether the line a seal names as its last is present.
func (t *trail) lastPresent(s *evidencev1alpha1.Seal) bool {
	return t.byDigest[s.GetLastLineDigest()] != nil
}

// namesPresent is whether a seal names a present line as its chain's start
// or as its last line.
func (t *trail) namesPresent(s *evidencev1alpha1.Seal) bool {
	return t.byDigest[s.GetChainStartDigest()] != nil || t.lastPresent(s)
}

// lowestPresent is, per plane, the lowest sequence among its accepted
// checkpoints that hold a seal naming a present line. A plane with none is
// absent from it.
func (t *trail) lowestPresent(acc []accepted) map[string]uint64 {
	out := map[string]uint64{}
	for _, a := range acc {
		if !slices.ContainsFunc(a.cp.GetSeals(), t.namesPresent) {
			continue
		}
		plane, seq := a.cp.GetPlaneId(), a.cp.GetSequence()
		if low, ok := out[plane]; !ok || seq < low {
			out[plane] = seq
		}
	}
	return out
}

// absentChain classes the events of a chain no line of which is present:
// pruned only when the first export follows pruned segments, no present
// line of the request could be one of the chain's, and every seal naming
// the chain is in a checkpoint below the lowest of its plane's that seals a
// present line. Otherwise they are missing.
func (t *trail) absentChain(r *requestLines, list []*evidencev1alpha1.Seal, o *outcome) {
	if t.pruned && t.allBelowPresent(list) && !t.orphaned(r) {
		o.pruned = true
		return
	}
	o.missing = true
}

// allBelowPresent is whether every seal of list is in a checkpoint whose
// sequence is below its plane's lowest that seals a present line.
func (t *trail) allBelowPresent(list []*evidencev1alpha1.Seal) bool {
	for _, s := range list {
		cp := t.origin[s]
		low, ok := t.lowest[cp.GetPlaneId()]
		switch {
		case !ok:
			// The plane seals no present line, so nothing shows where the
			// prune ended.
			return false
		case cp.GetSequence() >= low:
			return false
		}
	}
	return true
}

// orphaned is whether a present line of r does not lead back, link by link
// through present lines of r, to a present ACTION_PROPOSED with an empty
// link: such a line could be one of a chain whose start is absent.
func (t *trail) orphaned(r *requestLines) bool {
	rooted := map[*line]bool{}
	for _, y := range r.lines {
		var path []*line
		cur, ok := y, false
		for {
			if v, seen := rooted[cur]; seen {
				ok = v
				break
			}
			path = append(path, cur)
			if cur.link == "" {
				ok = cur.proposed
				break
			}
			prev := t.byDigest[cur.link]
			if prev == nil || prev.request != r.id || len(path) > len(r.lines) {
				break
			}
			cur = prev
		}
		for _, p := range path {
			rooted[p] = ok
		}
		if !ok {
			return true
		}
	}
	return false
}
