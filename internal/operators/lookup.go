package operators

import (
	"context"
	"crypto/ed25519"

	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/trust"
)

// KeyLookup is a roster's answer on whether it names one public key, under
// any role and with any grant. Only LookupKey builds one, bound to the id of
// the key it asked about; the zero KeyLookup is unavailable.
type KeyLookup struct {
	state trust.State
	cause Cause
	keyID string
}

// State is what the roster answered: trust.StateKey for a key it names,
// trust.StateUnknownKey for one it does not, and trust.StateUnavailable for
// no answer.
func (k KeyLookup) State() trust.State { return k.state }

// Cause is why the answer is unavailable.
func (k KeyLookup) Cause() Cause { return k.cause }

// KeyID is the id of the key asked about.
func (k KeyLookup) KeyID() string { return k.keyID }

// LookupKey asks roster whether it names pub, within the default bounds and
// the caller's context. A roster names a key only under the key's own id.
func LookupKey(ctx context.Context, roster trust.Roster, pub ed25519.PublicKey) KeyLookup {
	id := policykey.KeyID(pub)
	if roster == nil {
		return KeyLookup{cause: CauseRosterUnavailable, keyID: id}
	}
	c, err := newCaller(Bounds{})
	if err != nil {
		return KeyLookup{cause: CauseRosterUnavailable, keyID: id}
	}
	answer, cause := call(ctx, c, func(ctx context.Context) trust.Answer { return roster.Lookup(ctx, id) })
	if cause != CauseNone {
		return KeyLookup{cause: cause, keyID: id}
	}
	switch answer.State() {
	case trust.StateKey, trust.StateUnknownKey:
		return KeyLookup{state: answer.State(), keyID: id}
	}
	return KeyLookup{cause: CauseRosterUnavailable, keyID: id}
}
