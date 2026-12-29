package checkpointfile

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	evidencev1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/checkpoint"
	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/policy/strictjson"
)

// FuzzParseEnvelope: no input panics the reader. A line it refuses is
// ErrEnvelope and gives no envelope; one it accepts names each member of the
// format once and no other, holds what another decoder reads there, and
// written again reads back as the same envelope. ParseNewEnvelope reads
// nothing ParseEnvelope refuses, and what it reads it reads alike.
func FuzzParseEnvelope(f *testing.F) {
	for _, seed := range envelopeSeeds(f) {
		f.Add([]byte(seed))
	}
	for _, b := range formatseeds.Files(f, "checkpoint-envelope") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		held := bytes.Clone(line)
		env, err := ParseEnvelope(line)
		fresh, freshErr := ParseNewEnvelope(line)
		if !bytes.Equal(line, held) {
			t.Fatal("the reader changed its input")
		}
		if err != nil {
			if !errors.Is(err, ErrEnvelope) || !reflect.DeepEqual(env, checkpoint.Envelope{}) {
				t.Fatalf("refused with %v, and the envelope %+v", err, env)
			}
			if freshErr == nil {
				t.Fatalf("a new envelope is read where a stored one is refused: %v", err)
			}
			return
		}
		if freshErr == nil && !reflect.DeepEqual(fresh, env) {
			t.Fatalf("a new envelope reads as %+v, a stored one as %+v", fresh, env)
		}
		if freshErr != nil && !errors.Is(freshErr, ErrEnvelope) {
			t.Fatalf("a refusal that is not ErrEnvelope: %v", freshErr)
		}
		holdsEnvelope(t, line, env)
		writesAgain(t, env)
	})
}

// envelopeSeeds is a signed line, and it changed as the reader's own tests
// change it: in ways it refuses, and in the spellings only a stored line may
// hold.
func envelopeSeeds(f *testing.F) []string {
	f.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x5a}, ed25519.SeedSize))
	raw, _, err := Sign(&evidencev1.Checkpoint{PlaneId: "plane-a", TenantId: "acme", ProjectId: "orders", Sequence: 1,
		IssuedAt: timestamppb.New(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))}, key)
	if err != nil {
		f.Fatal(err)
	}
	line := string(raw)
	seeds := []string{line, "", "{}", "[]", "null", line + "\n", line + "{}", line[:strings.Index(line, `[`)] + `[]}`}
	for _, c := range [][2]string{
		{`}]}`, `},{"keyid":"k","sig":""}]}`},
		{`{"payloadType"`, `{"x":1,"payloadType"`},
		{`{"payloadType"`, `{"x":null,"payloadType"`},
		{`{"payloadType"`, `{"payload":"","payloadType"`},
		{`{"payloadType"`, `{"payloadType":null,"payloadType"`},
		{`{"keyid"`, `{"keyid":"k","keyid"`},
		{`"payload":"`, `"payload":"_`},
		{`"payload":"`, `"payload":"\n`},
		{`"keyid":"`, `"keyid":"","sig":"`},
		{`"keyid":"`, `"keyid":"` + strings.Repeat("k", checkpoint.MaxKeyIDBytes)},
		{`"keyid":"`, `"keyid":"` + "\xff"},
		{`"keyid":"`, `"keyid":"\ud800`},
		{`"keyid":"`, `"keyid":"\ud83d\ude00`},
		{`"payloadType":"`, `"payloadType":"\udc00`},
		{`"keyid"`, `"key` + "\xff" + `id"`},
	} {
		seeds = append(seeds, strings.Replace(line, c[0], c[1], 1))
	}
	return append(seeds,
		`{"payloadType":"t","payload":"","signatures":[{"keyid":"","sig":""}]}`,
		`{"payloadType":"t","payload":"AB==","signatures":[{"keyid":"k","sig":""}]}`,
		` {"signatures" : [ {"sig":"", "keyid":"k"} ], "payload":"AA==", "payloadType":""} `)
}

// holdsEnvelope holds an accepted line to the format's members and bounds,
// each value read here apart from the reader's own code.
func holdsEnvelope(t *testing.T, line []byte, env checkpoint.Envelope) {
	t.Helper()
	if len(line) > evidence.MaxLineBytes || env.KeyID == "" || len(env.KeyID) > checkpoint.MaxKeyIDBytes {
		t.Fatalf("accepted %d bytes with a key id of %d", len(line), len(env.KeyID))
	}
	top := exactly(t, line, "payloadType", "payload", "signatures")
	var sigs []json.RawMessage
	if err := json.Unmarshal(top["signatures"], &sigs); err != nil || len(sigs) != 1 {
		t.Fatalf("accepted %d signatures: %v", len(sigs), err)
	}
	sig := exactly(t, sigs[0], "keyid", "sig")
	for _, m := range []struct {
		name, got string
		raw       json.RawMessage
	}{
		{"payloadType", env.PayloadType, top["payloadType"]},
		{"payload", base64.StdEncoding.EncodeToString(env.Payload), top["payload"]},
		{"keyid", env.KeyID, sig["keyid"]},
		{"sig", base64.StdEncoding.EncodeToString(env.Sig), sig["sig"]},
	} {
		if want, ok := strictjson.String(m.raw); !ok || m.got != want {
			t.Fatalf("%s: read %q from %s", m.name, m.got, m.raw)
		}
	}
}

// exactly is raw's members, which must be names, each once.
func exactly(t *testing.T, raw []byte, names ...string) strictjson.Object {
	t.Helper()
	o, err := strictjson.ReadObject(raw)
	if err == nil {
		err = errors.Join(o.Only(names...), o.Require(names...))
	}
	if err != nil {
		t.Fatalf("accepted an object that does not hold %q alone: %v", names, err)
	}
	return o
}

// writesAgain holds env to its own line. Only the line bound may refuse it,
// since escaping can carry an envelope at the bound past it.
func writesAgain(t *testing.T, env checkpoint.Envelope) {
	t.Helper()
	line, err := marshalEnvelope(env)
	if err != nil && strings.Contains(err.Error(), "the bound is") {
		return
	}
	if err != nil {
		t.Fatalf("an accepted envelope does not write again: %v", err)
	}
	again, err := ParseEnvelope(line)
	if err != nil || !reflect.DeepEqual(again, env) {
		t.Fatalf("read %+v, written again and read %+v, %v", env, again, err)
	}
}
