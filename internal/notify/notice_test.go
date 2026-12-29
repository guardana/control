package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

// The notices these tests read, spelled out. Their notice ids were computed
// apart from this package, as the suite's about member states.
const (
	findingLineA = `{"kind":"notifier/v1alpha1","notice_id":"ntc-501e5ce6fce7f9435ca58caa35a4ed3b","source":"finding",` +
		`"tenant_id":"tenant-a","project_id":"project-a","finding_id":"` + idA + `","verdict":"FINDING_VERDICT_CONFIRMED",` +
		`"rule_id":"repeated_denial","rule_version":"1","run_id":"` + runID + `","procedure_id":"refund","procedure_version":"1"}`
	heldLineWaiting = `{"kind":"notifier/v1alpha1","notice_id":"ntc-a279c523cc6dfb79a0a58a2f962ba8e8","source":"held",` +
		`"tenant_id":"tenant-1","project_id":"proj-1","approval_id":"WAITING",` +
		`"action_digest":"sha256:` + digestHex + `","tool_name":"refund","principal":"user-1","expires_at":"2026-12-09T10:00:00Z"}`
	digestHex = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

// TestHeldKeysNeverMeetFindingKeys: a held key is never a key the findings
// list holds, and a finding key never one the held list holds, even for an
// approval id spelled as a finding id; their notice ids differ by source.
func TestHeldKeysNeverMeetFindingKeys(t *testing.T) {
	findingKey := idA + ":FINDING_VERDICT_CONFIRMED"
	heldKey := HeldKey(idA)
	if heldKey != idA+":held" {
		t.Fatalf("HeldKey = %q", heldKey)
	}
	switch {
	case !findingKeys.valid(findingKey), !heldKeys.valid(heldKey):
		t.Errorf("a list refuses its own key")
	case findingKeys.valid(heldKey):
		t.Errorf("the findings list takes the held key %q", heldKey)
	case heldKeys.valid(findingKey):
		t.Errorf("the held list takes the finding key %q", findingKey)
	}
	if got := NoticeID("tenant-1", "proj-1", SourceHeld, heldKey); got != "ntc-dddfb1992cd4f5b50eae067a48bcb3a5" {
		t.Errorf("NoticeID(held, %s) = %s", heldKey, got)
	}
	held := NoticeID("tenant-1", "proj-1", SourceHeld, heldKey)
	for name, other := range map[string]string{
		"source":  NoticeID("tenant-1", "proj-1", SourceFinding, heldKey),
		"tenant":  NoticeID("tenant-2", "proj-1", SourceHeld, heldKey),
		"project": NoticeID("tenant-1", "proj-2", SourceHeld, heldKey),
		"length":  NoticeID("tenant-1p", "roj-1", SourceHeld, heldKey),
	} {
		if other == held {
			t.Errorf("the %s does not reach the notice id", name)
		}
	}
}

// independentSignature is the signature computed here, apart from the
// package: HMAC-SHA256 over "v1.", the timestamp, ".", and the body.
func independentSignature(key []byte, ts string, body string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("v1." + ts + "." + body))
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// TestASignatureVerifiesOnlyOverItsTimestampAndBodyInsideTheWindow: the
// package signs what the receiver computes; a changed body or timestamp
// fails; the window holds at 300 seconds either way and refuses at 301.
func TestASignatureVerifiesOnlyOverItsTimestampAndBodyInsideTheWindow(t *testing.T) {
	key := []byte(strings.Repeat("k", MinHMACKeyBytes))
	body := findingLineA + "\n"
	const ts = 1765000000
	sig := Signature(key, ts, []byte(body))
	if want := independentSignature(key, "1765000000", body); sig != want {
		t.Fatalf("Signature = %s, want %s", sig, want)
	}
	at := time.Unix(ts, 0)
	for _, c := range []struct {
		name, ts, sig, body string
		now                 time.Time
		want                error
	}{
		{"as sent", "1765000000", sig, body, at, nil},
		{"300 seconds later", "1765000000", sig, body, at.Add(300 * time.Second), nil},
		{"300 seconds earlier", "1765000000", sig, body, at.Add(-300 * time.Second), nil},
		{"301 seconds later", "1765000000", sig, body, at.Add(301 * time.Second), ErrWindow},
		{"301 seconds earlier", "1765000000", sig, body, at.Add(-301 * time.Second), ErrWindow},
		{"another body", "1765000000", sig, strings.Replace(body, "tenant-a", "tenant-b", 1), at, ErrSignature},
		{"another timestamp", "1765000001", sig, body, at, ErrSignature},
		{"a timestamp with a sign", "+1765000000", sig, body, at, ErrTimestamp},
		{"no prefix", "1765000000", strings.TrimPrefix(sig, "v1="), body, at, ErrSignature},
	} {
		err := VerifySignature(key, c.ts, c.sig, []byte(c.body), c.now)
		if !errors.Is(err, c.want) || (err == nil) != (c.want == nil) {
			t.Errorf("%s: VerifySignature = %v, want %v", c.name, err, c.want)
		}
	}
}
