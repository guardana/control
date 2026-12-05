package checkpoint

import (
	"crypto/ed25519"
	"fmt"
	"slices"

	evidencev1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1alpha1"
	"github.com/guardana/control/pkg/contract"
)

// Verify judges the exported trail against the checkpoints: one verdict per
// request, named by an event or by a seal of an accepted checkpoint, and the
// faults of each expected plane's chain. It refuses, with ErrInput or
// ErrBound, input it cannot judge whole, and then reports nothing.
//
// A checkpoint is accepted when its payload type is PayloadType, its payload
// decodes, its plane is expected, the key pinned to that plane verifies its
// signature, and it names the verified tenant and project. Only an accepted
// checkpoint's seals count.
func Verify(in Input) (Report, error) {
	if err := checkInput(in); err != nil {
		return Report{}, err
	}
	t, err := readTrail(in)
	if err != nil {
		return Report{}, err
	}
	acc, faults, planes := chains(in)
	seals, origin, err := sealsByRequest(acc)
	if err != nil {
		return Report{}, err
	}
	t.origin, t.lowest = origin, t.lowestPresent(acc)
	ids := make([]string, 0, len(t.requests)+len(seals))
	for id := range t.requests {
		ids = append(ids, id)
	}
	for id := range seals {
		if t.requests[id] == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) > MaxRequests {
		return Report{}, fmt.Errorf("%w: %d requests, the bound is %d", ErrBound, len(ids), MaxRequests)
	}
	slices.Sort(ids)
	rep := Report{Faults: faults, Planes: planes, Events: t.events, Gaps: t.gaps, Duplicates: t.dup}
	for _, id := range ids {
		r := t.requests[id]
		if r == nil {
			r = newRequest(id)
		}
		o := &outcome{covered: map[*line]bool{}}
		t.checkLines(r, o)
		t.checkSeals(r, seals[id], o)
		rep.Requests = append(rep.Requests, t.verdict(r, o, in.Tenant, in.Project))
	}
	return rep, nil
}

// checkInput refuses a tenant or project the identifier rule refuses, no
// expected plane or more than MaxPlanes, a plane id that is not an
// identifier or whose key is not an Ed25519 public key with an id, and more
// than MaxCheckpoints checkpoints.
func checkInput(in Input) error {
	if contract.CheckID(in.Tenant) != nil || contract.CheckID(in.Project) != nil {
		return fmt.Errorf("%w: the tenant or the project is not an identifier", ErrInput)
	}
	switch {
	case len(in.Planes) == 0:
		return fmt.Errorf("%w: no expected plane", ErrInput)
	case len(in.Planes) > MaxPlanes:
		return fmt.Errorf("%w: %d planes, the bound is %d", ErrBound, len(in.Planes), MaxPlanes)
	case len(in.Checkpoints) > MaxCheckpoints:
		return fmt.Errorf("%w: %d checkpoints, the bound is %d", ErrBound, len(in.Checkpoints), MaxCheckpoints)
	}
	for id, key := range in.Planes {
		if contract.CheckID(id) != nil || key.ID == "" || len(key.Public) != ed25519.PublicKeySize {
			return fmt.Errorf("%w: a plane id that is not an identifier, or a plane with no key", ErrInput)
		}
	}
	return nil
}

// sealsByRequest is every accepted checkpoint's seals by request id, and
// the checkpoint each came from.
func sealsByRequest(acc []accepted) (map[string][]*evidencev1alpha1.Seal, map[*evidencev1alpha1.Seal]*evidencev1alpha1.Checkpoint, error) {
	out := map[string][]*evidencev1alpha1.Seal{}
	origin := map[*evidencev1alpha1.Seal]*evidencev1alpha1.Checkpoint{}
	total := 0
	for _, a := range acc {
		for _, s := range a.cp.GetSeals() {
			if total++; total > MaxSeals {
				return nil, nil, fmt.Errorf("%w: more than %d seals", ErrBound, MaxSeals)
			}
			out[s.GetRequestId()] = append(out[s.GetRequestId()], s)
			origin[s] = a.cp
		}
	}
	return out, origin, nil
}
