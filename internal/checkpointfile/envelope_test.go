package checkpointfile_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	evidencev1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1"
	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/evidence/checkpoint"
	"github.com/guardana/control/internal/policy/bundle"
)

var key = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x5a}, ed25519.SeedSize))

func sample(seq uint64, prev string) *evidencev1.Checkpoint {
	return &evidencev1.Checkpoint{PlaneId: "plane-a", TenantId: "acme", ProjectId: "orders", Sequence: seq,
		PrevCheckpointDigest: prev, IssuedAt: timestamppb.New(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))}
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// TestSignWritesAnEnvelopeAnyDSSEReaderVerifies: the envelope names the
// payload type, carries the canonical payload, names the key by its id, and
// its signature verifies over the pre-authentication encoding; the digest is
// over the payload.
func TestSignWritesAnEnvelopeAnyDSSEReaderVerifies(t *testing.T) {
	line, digest, err := checkpointfile.Sign(sample(1, ""), key)
	if err != nil {
		t.Fatal(err)
	}
	env, err := checkpointfile.ParseEnvelope(line)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := checkpoint.Encode(sample(1, ""))
	pub, _ := key.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	wantID := "ed25519-" + hex.EncodeToString(sum[:8])
	if env.PayloadType != "application/vnd.agent-checkpoint+json" || !bytes.Equal(env.Payload, payload) || env.KeyID != wantID {
		t.Errorf("envelope %+v", env)
	}
	if err := bundle.VerifyBytesAs(env.PayloadType, env.Payload, env.Sig, env.KeyID, bundle.Keyring{wantID: pub}); err != nil {
		t.Errorf("the signature does not verify: %v", err)
	}
	if digest != sha(payload) {
		t.Errorf("digest %s, want the payload's %s", digest, sha(payload))
	}
	if bytes.ContainsAny(line, "\n\r") || !bytes.HasPrefix(line, []byte(`{"payloadType":"application/vnd.agent-checkpoint+json","payload":"`)) {
		t.Errorf("line %s", line)
	}
}

func TestSignRefusesACheckpointTheFormatRefuses(t *testing.T) {
	if _, _, err := checkpointfile.Sign(sample(0, ""), key); !errors.Is(err, checkpoint.ErrFormat) {
		t.Errorf("sequence 0: %v, want ErrFormat", err)
	}
}

func TestParseEnvelopeRefusesWhatIsNotOneEnvelope(t *testing.T) {
	line, _, err := checkpointfile.Sign(sample(1, ""), key)
	if err != nil {
		t.Fatal(err)
	}
	g := string(line)
	payload := g[strings.Index(g, `"payload":"`)+len(`"payload":"`) : strings.Index(g, `","signatures"`)]
	for name, bad := range map[string]string{
		"two signatures": strings.Replace(g, `}]}`, `},{"keyid":"k","sig":""}]}`, 1),
		"no signature":   g[:strings.Index(g, `[`)] + `[]}`,
		"extra member":   strings.Replace(g, `{"payloadType"`, `{"x":1,"payloadType"`, 1),
		"member twice":   strings.Replace(g, `{"payloadType"`, `{"payload":"","payloadType"`, 1),
		"padding bits":   strings.Replace(g, payload, payload[:len(payload)-1]+"_", 1),
		"url base64":     strings.Replace(g, payload, base64.URLEncoding.EncodeToString([]byte{0xfb, 0xff}), 1),
		"empty key id":   g[:strings.Index(g, `"keyid":"`)] + `"keyid":"","sig":"` + g[strings.Index(g, `"sig":"`)+len(`"sig":"`):],
		"long key id":    strings.Replace(g, `"keyid":"`, `"keyid":"`+strings.Repeat("k", checkpoint.MaxKeyIDBytes), 1),
		"null":           strings.Replace(g, `{"payloadType"`, `{"x":null,"payloadType"`, 1),
		"trailing":       g + "{}",
	} {
		if _, err := checkpointfile.ParseEnvelope([]byte(bad)); !errors.Is(err, checkpointfile.ErrEnvelope) {
			t.Errorf("%s: %v, want ErrEnvelope", name, err)
		}
	}
}

// TestANewEnvelopeIsReadOnlyAsSpelled: a key id or a payload type the JSON
// decoder would read with U+FFFD in place of what stands there is refused in
// a checkpoint entering a log and read in a stored one; a member name spelled
// so is refused. A literal U+FFFD and a surrogate pair decode as spelled and
// are read.
func TestANewEnvelopeIsReadOnlyAsSpelled(t *testing.T) {
	line, _, err := checkpointfile.Sign(sample(1, ""), key)
	if err != nil {
		t.Fatal(err)
	}
	after := func(before, spelled string) []byte {
		return []byte(strings.Replace(string(line), before, before+spelled, 1))
	}
	for _, spelled := range []string{"\xff", `\ud800`, `\udc00`} {
		for _, before := range []string{`"keyid":"`, `"payloadType":"`} {
			if _, err := checkpointfile.ParseNewEnvelope(after(before, spelled)); !errors.Is(err, checkpointfile.ErrEnvelope) {
				t.Errorf("%q after %s in a new envelope: %v, want ErrEnvelope", spelled, before, err)
			}
			if _, err := checkpointfile.ParseEnvelope(after(before, spelled)); err != nil {
				t.Errorf("%q after %s in a stored envelope: %v, want it read", spelled, before, err)
			}
		}
		if _, err := checkpointfile.ParseNewEnvelope(after(`"key`, spelled)); !errors.Is(err, checkpointfile.ErrEnvelope) {
			t.Errorf("%q in a member name: %v, want ErrEnvelope", spelled, err)
		}
	}
	for spelled, want := range map[string]string{"\uFFFD": "\uFFFD", `\ufffd`: "\uFFFD", `\ud83d\ude00`: "\U0001F600"} {
		if env, err := checkpointfile.ParseNewEnvelope(after(`"keyid":"`, spelled)); err != nil || !strings.HasPrefix(env.KeyID, want+"ed25519-") {
			t.Errorf("a key id led by %s: %q, %v", spelled, env.KeyID, err)
		}
	}
	if _, err := checkpointfile.ParseNewEnvelope(append(line, '}')); !errors.Is(err, checkpointfile.ErrEnvelope) {
		t.Errorf("a new envelope ParseEnvelope refuses: %v, want ErrEnvelope", err)
	}
}

// TestAStoredEnvelopeIsReadInItsExportAndAnchor: an envelope only a stored
// log may hold is written to, and read back from, the files made of the log.
func TestAStoredEnvelopeIsReadInItsExportAndAnchor(t *testing.T) {
	line, _, err := checkpointfile.Sign(sample(1, ""), key)
	if err != nil {
		t.Fatal(err)
	}
	stored := bytes.Replace(line, []byte(`"keyid":"`), []byte(`"keyid":"\ud800`), 1)
	var export bytes.Buffer
	if err := checkpointfile.WriteExport(&export, checkpointfile.ExportHeader{}, [][]byte{stored}, checkpointfile.ExportTrailer{EndReached: true, Next: 1}); err != nil {
		t.Fatalf("WriteExport: %v", err)
	}
	if _, envs, _, err := checkpointfile.ReadExport(&export, 10); err != nil || len(envs) != 1 {
		t.Errorf("ReadExport: %d envelopes, %v", len(envs), err)
	}
	if _, err := checkpointfile.ReadAnchor(writeAnchor(t, anchorPlane("plane-a", 1, stored))); err != nil {
		t.Errorf("ReadAnchor: %v", err)
	}
}
