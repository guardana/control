//go:build unix

package main

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"github.com/guardana/control/internal/policykey"
)

// TestACheckpointKeyTheTrustRosterOrItsRootHoldsRefusesTheStart: under the
// signed authority, an operator's key the roster names and the trust root's
// key each refuse the start naming the key by its id; a key neither holds
// starts.
func TestACheckpointKeyTheTrustRosterOrItsRootHoldsRefusesTheStart(t *testing.T) {
	for name, c := range map[string]struct {
		key  ed25519.PrivateKey
		want string
	}{
		"an operator the roster names": {signedTestKey("alice"), "the trust roster"},
		"the trust root":               {signedTestKey("root"), "trust.root_public_key"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := signedPlaneTree(t, "roster-a", []ed25519.PublicKey{signedTestPublic("alice")}, "roster-a")
			signCheckpointsInFile(t, tr, c.key)
			pub, _ := c.key.Public().(ed25519.PublicKey)
			_, err := buildOneAccount(t, tr)
			if err == nil || !strings.Contains(err.Error(), "evidence.checkpoint_key: key "+policykey.KeyID(pub)+" is the one "+c.want+" names") {
				t.Fatalf("build = %v, want a refusal naming %s and %s", err, policykey.KeyID(pub), c.want)
			}
		})
	}
	tr := signedPlaneTree(t, "roster-a", []ed25519.PublicKey{signedTestPublic("alice")}, "roster-a")
	signCheckpointsInFile(t, tr, testCheckpointKey)
	p, err := buildOneAccount(t, tr)
	if err != nil {
		t.Fatalf("a key no authority holds: build = %v", err)
	}
	if p.checkpoints == nil || p.checkpoints.signer == nil {
		t.Errorf("a key no authority holds signs nothing: %+v", p.checkpoints)
	}
	if err := p.close(); err != nil {
		t.Fatal(err)
	}
}
