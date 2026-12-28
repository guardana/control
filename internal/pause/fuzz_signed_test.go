package pause

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/policy"
)

// FuzzParseSigned: no input panics the signed file's decoder; an envelope it
// reads holds no text the file does not spell, and a signed file it reads is
// of the pause payload type, under one signature of the key its body names,
// over a body that renders and reads back as itself. Each input is tried as a
// body too, since a change under the envelope's base64 seldom leaves one.
func FuzzParseSigned(f *testing.F) {
	const keyID = `"keyid":"`
	f.Add([]byte(plainEnvelope))
	for _, spelled := range []string{"\xff", `\ud800`, `\udc00`} {
		f.Add([]byte(strings.Replace(plainEnvelope, keyID, keyID+spelled, 1)))
	}
	for _, b := range formatseeds.Files(f, "signed-pause-envelope") {
		f.Add(b)
	}
	for _, b := range formatseeds.Payloads(f, "signed-pause-envelope") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if env, err := parseEnvelope(raw); err == nil {
			asSpelled(t, raw, env)
		}
		file, err := decodeFile(raw)
		switch {
		case err != nil:
			refusedByName(t, err)
		case file.signed != nil:
			env, body := file.signed.Envelope, file.signed.Body
			if env.PayloadType != "application/vnd.agent-pause+json" || len(env.Signatures) != 1 || env.Signatures[0].KeyID != body.KeyID {
				t.Fatalf("a file of type %q under %+v was read, its body naming key %q", env.PayloadType, env.Signatures, body.KeyID)
			}
			readsBack(t, body)
		}
		if body, err := ParseSigned(raw); err != nil {
			refusedByName(t, err)
		} else {
			readsBack(t, body)
		}
	})
}

// asSpelled fails an envelope read from bytes that are not UTF-8, or that
// holds a U+FFFD the file spells neither plainly nor as an escape.
func asSpelled(t *testing.T, raw []byte, env policy.StatementEnvelope) {
	t.Helper()
	if !utf8.Valid(raw) {
		t.Fatalf("an envelope that is not UTF-8 was read: %q", raw)
	}
	read := strings.Count(env.PayloadType, "\uFFFD")
	for _, s := range env.Signatures {
		read += strings.Count(s.KeyID, "\uFFFD")
	}
	if spelled := bytes.Count(raw, []byte("\uFFFD")) + bytes.Count(bytes.ToLower(raw), []byte(`\ufffd`)); read > spelled {
		t.Fatalf("an envelope was read with %d U+FFFD and spells %d: %q", read, spelled, raw)
	}
}

func refusedByName(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrVersion) && !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a refusal outside the three sentinels: %v", err)
	}
}

// readsBack holds a body that was read to its rendering, which may only be
// refused for its size.
func readsBack(t *testing.T, body SignedDocument) {
	t.Helper()
	out, err := MarshalSigned(body.Header, body.Document)
	if errors.Is(err, ErrTooLarge) {
		return
	}
	if err != nil {
		t.Fatalf("a signed body that was read does not render: %v", err)
	}
	back, err := ParseSigned(out)
	if err != nil || back.Header != body.Header || !slices.EqualFunc(back.Entries, body.Entries, sameEntry) {
		t.Fatalf("the rendering reads back as %+v, %v; want %+v", back, err, body)
	}
}
