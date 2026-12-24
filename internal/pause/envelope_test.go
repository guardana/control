package pause

import (
	"errors"
	"strings"
	"testing"
)

const plainEnvelope = `{"payloadType":"` + PayloadType + `","payload":"e30=","signatures":[{"keyid":"k","sig":"c2ln"}]}`

// TestAnEnvelopeIsReadOnlyAsSpelled: the JSON decoder reads a byte that is
// not UTF-8 and the escape of half a surrogate pair as U+FFFD, so a key id, a
// payload type or a member name holding one is refused, and the file with it;
// a literal U+FFFD and a whole pair decode as spelled and are read.
func TestAnEnvelopeIsReadOnlyAsSpelled(t *testing.T) {
	const keyID, payloadType, name = `"keyid":"`, `"payloadType":"`, `"key`
	after := func(before, spelled string) []byte {
		return []byte(strings.Replace(plainEnvelope, before, before+spelled, 1))
	}
	for _, before := range []string{keyID, payloadType, name} {
		for _, bad := range []string{"\xff", `\ud800`, `\udc00`} {
			if env, err := parseEnvelope(after(before, bad)); err == nil {
				t.Errorf("%q after %s was read: %+v", bad, before, env)
			}
			if _, err := decodeFile(after(before, bad)); !errors.Is(err, ErrMalformed) {
				t.Errorf("a file with %q after %s: %v, want ErrMalformed", bad, before, err)
			}
		}
	}
	for spelled, want := range map[string]string{"\uFFFD": "\uFFFD", `\ufffd`: "\uFFFD", `\ud83d\ude00`: "\U0001F600"} {
		if env, err := parseEnvelope(after(keyID, spelled)); err != nil || env.Signatures[0].KeyID != want+"k" {
			t.Errorf("a key id led by %s: %+v, %v", spelled, env.Signatures, err)
		}
		if env, err := parseEnvelope(after(payloadType, spelled)); err != nil || env.PayloadType != want+PayloadType {
			t.Errorf("a payload type led by %s: %q, %v", spelled, env.PayloadType, err)
		}
		if _, err := parseEnvelope(after(name, spelled)); err == nil || !strings.Contains(err.Error(), "unknown member") {
			t.Errorf("%s in a member name: %v, want refused as an unknown member", spelled, err)
		}
	}
}
