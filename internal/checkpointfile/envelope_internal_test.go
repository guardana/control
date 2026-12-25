package checkpointfile

import (
	"errors"
	"testing"

	"github.com/guardana/control/internal/evidence/checkpoint"
)

// TestTheSignerWritesNoLineThatReadsBackAsAnotherEnvelope: the encoder writes
// a string that is not UTF-8 with U+FFFD in it, which is another string, and
// an empty key id as a line the reader refuses, so neither is written.
func TestTheSignerWritesNoLineThatReadsBackAsAnotherEnvelope(t *testing.T) {
	envelope := func(payloadType, keyID string) checkpoint.Envelope {
		return checkpoint.Envelope{PayloadType: payloadType, Payload: []byte("{}"), KeyID: keyID, Sig: []byte("sig")}
	}
	for _, env := range []checkpoint.Envelope{
		envelope(checkpoint.PayloadType, "k\xff"), envelope(checkpoint.PayloadType, "\xed\xa0\x80"),
		envelope(checkpoint.PayloadType, ""), envelope("t\xff", "k"),
	} {
		if line, err := marshalEnvelope(env); !errors.Is(err, ErrEnvelope) || line != nil {
			t.Errorf("payload type %q, key id %q: %s, %v; want ErrEnvelope", env.PayloadType, env.KeyID, line, err)
		}
	}
	for _, id := range []string{"k", "k\uFFFD", "k\U0001F600"} {
		if _, err := marshalEnvelope(envelope(checkpoint.PayloadType, id)); err != nil {
			t.Errorf("key id %q: %v", id, err)
		}
	}
}
