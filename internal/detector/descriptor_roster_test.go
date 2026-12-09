package detector_test

import (
	"context"
	"testing"

	"github.com/guardana/control/internal/detector"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/trust"
)

// TestAPermissionIsOfTheRosterThatAuthenticated: alice's authentication
// under one roster, beside an admin's detector permission for her key that
// another roster, another subject or another serial of her roster minted,
// is refused; one roster's own pair is admitted.
func TestAPermissionIsOfTheRosterThatAuthenticated(t *testing.T) {
	aliceOperates := signedRoster(t, "roster-a", 2, rosterEntry("alice", "alice", "operate"))
	malloryAdmin := signedRoster(t, "roster-b", 1, rosterEntry("alice", "mallory", "admin"))
	aliceAdminB := signedRoster(t, "roster-b", 2, rosterEntry("alice", "alice", "admin"))
	malloryAdminA := signedRoster(t, "roster-a", 2, rosterEntry("alice", "mallory", "admin"))
	aliceAdminOlder := signedRoster(t, "roster-a", 1, rosterEntry("alice", "alice", "admin"))
	aliceAdmin := signedRoster(t, "roster-a", 2, rosterEntry("alice", "alice", "admin"))
	raw, env := operatorSigned(t, "alice", descriptorBody())
	who := operatorTrust(t, aliceOperates, operators.ActDetector, env).Operator
	if who.State() != operators.AuthAuthenticated || who.Issuer() != "roster/roster-a" || who.Subject() != "alice" {
		t.Fatalf("alice's authentication: %d %q %q", who.State(), who.Issuer(), who.Subject())
	}
	permits := map[string]trust.Roster{"roster-b's mallory": malloryAdmin, "roster-b's alice": aliceAdminB,
		"roster-a's mallory": malloryAdminA, "the older roster-a's alice": aliceAdminOlder, "roster-a's admin alice": aliceAdmin}
	perm := map[string]operators.Permission{}
	for name, r := range permits {
		own := operatorTrust(t, r, operators.ActDetector, env)
		if own.Permission.State() != operators.PermPermitted || own.Permission.Grant().Level != trust.LevelAdmin {
			t.Fatalf("%s permission is not an admin's: %d %q", name, own.Permission.State(), own.Permission.Cause())
		}
		if a := detector.Verify(raw, own, reader()); a.State() != detector.StateAdmitted {
			t.Fatalf("%s own pair: %s", name, a.State())
		}
		perm[name] = own.Permission
	}
	grantedToWho := detector.Trust{Operator: who, Permission: authorizeAs(t, aliceAdminB, who)}
	cases := []struct {
		name  string
		trust detector.Trust
		want  detector.State
	}{
		{"another roster's permission for another subject", detector.Trust{Operator: who, Permission: perm["roster-b's mallory"]}, detector.StateNotPermitted},
		{"another roster's permission for the same subject", detector.Trust{Operator: who, Permission: perm["roster-b's alice"]}, detector.StateNotPermitted},
		{"another roster's grant to this authentication", grantedToWho, detector.StateNotPermitted},
		{"the same roster's permission for another subject", detector.Trust{Operator: who, Permission: perm["roster-a's mallory"]}, detector.StateNotPermitted},
		{"a permission minted under an older serial", detector.Trust{Operator: who, Permission: perm["the older roster-a's alice"]}, detector.StateNotPermitted},
	}
	for _, c := range cases {
		c.trust.DetectorKey = detectorKeyOf(t, aliceOperates, env.Payload)
		if a := detector.Verify(raw, c.trust, reader()); a.State() != c.want {
			t.Errorf("%s: %s, want %s", c.name, a.State(), c.want)
		}
	}
	matched := operatorTrust(t, aliceAdmin, operators.ActDetector, env)
	if a := detector.Verify(raw, matched, reader()); a.State() != detector.StateAdmitted {
		t.Errorf("roster-a's own pair at its serial: %s, want admitted", a.State())
	}
}

// TestADetectorKeyIsNoKeyTheRosterNames: an administrator's descriptor
// naming as the detector's key the key of any operator the roster names, at
// any level, is malformed, and a key the roster names nowhere is admitted.
func TestADetectorKeyIsNoKeyTheRosterNames(t *testing.T) {
	r := signedRoster(t, "roster-a", 1, rosterEntry("carol", "carol", "admin"), rosterEntry("dave", "dave", "admin"),
		rosterEntry("alice", "alice", "operate"), rosterEntry("erin", "erin", "read"))
	for _, key := range []string{"dave", "alice", "erin"} {
		raw, env := operatorSigned(t, "carol", with(descriptorBody(), map[string]any{"public_key": formatPublic(key)}))
		tr := operatorTrust(t, r, operators.ActDetector, env)
		if tr.DetectorKey.State() != trust.StateKey {
			t.Fatalf("the roster's answer on %s's key: %d %q", key, tr.DetectorKey.State(), tr.DetectorKey.Cause())
		}
		if a := detector.Verify(raw, tr, reader()); a.State() != detector.StateMalformed {
			t.Errorf("%s's key as the detector's: %s, want malformed", key, a.State())
		}
	}
	raw, env := operatorSigned(t, "carol", descriptorBody())
	if a := detector.Verify(raw, operatorTrust(t, r, operators.ActDetector, env), reader()); a.State() != detector.StateAdmitted {
		t.Errorf("acme's key, which the roster does not name: %s, want admitted", a.State())
	}
}

// TestADetectorKeyNeedsTheRostersAnswerOnIt: beside a valid authentication
// and permission, no answer, an unavailable answer, or the answer on
// another key that the roster does not name is unknown, never admitted; so
// is a valid authentication and key answer beside no permission.
func TestADetectorKeyNeedsTheRostersAnswerOnIt(t *testing.T) {
	r := rosterOf(t)
	raw, env := operatorSigned(t, "carol", descriptorBody())
	tr := operatorTrust(t, r, operators.ActDetector, env)
	if a := detector.Verify(raw, tr, reader()); a.State() != detector.StateAdmitted {
		t.Fatalf("carol's descriptor: %s", a.State())
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	answers := map[string]operators.KeyLookup{
		"no answer":                    {},
		"a roster that did not answer": operators.LookupKey(ended, r, public("acme")),
		"no roster":                    operators.LookupKey(t.Context(), nil, public("acme")),
		"the answer on another key":    operators.LookupKey(t.Context(), r, public("zed")),
	}
	if answers["the answer on another key"].State() != trust.StateUnknownKey {
		t.Fatalf("zed's key: %d", answers["the answer on another key"].State())
	}
	for name, k := range answers {
		noAnswer := tr
		noAnswer.DetectorKey = k
		if a := detector.Verify(raw, noAnswer, reader()); a.State() != detector.StateUnknown {
			t.Errorf("%s: %s, want unknown", name, a.State())
		}
	}
	noPermission := tr
	noPermission.Permission = operators.Permission{}
	if a := detector.Verify(raw, noPermission, reader()); a.State() != detector.StateUnknown {
		t.Errorf("no permission: %s, want unknown", a.State())
	}
}

// authorizeAs is the detector act over t1/A authorized for who by an
// authorizer over r.
func authorizeAs(t *testing.T, r trust.Roster, who operators.Authentication) operators.Permission {
	t.Helper()
	authz, err := operators.NewAuthorizer("", r, operators.Bounds{})
	if err != nil {
		t.Fatal(err)
	}
	return authz.Authorize(t.Context(), who, operators.Request{Act: operators.ActDetector, Tenant: "t1", Project: "A"})
}
