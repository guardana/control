package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	evidencev1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/evidence"
)

// awkward is text two JSON encoders are likely to spell in two ways.
const awkward = "\"quoted\" \\back\\ a/slash <b>&amp;</b> \t\u0001\u007f \u00e9 e\u0301 \u6f22 \U0001f600 \u2028\u2029 ${env:HOME} $$"

// evidenceLine is the n-th record of a case as a plane writes it: an event
// that has all seven identifiers the exporter sends as attributes, and a
// payload of awkward text and pad bytes more.
func evidenceLine(n, pad int) (evidence.Line, error) {
	at := timestamppb.New(time.Date(2026, time.March, 1, 12, 0, n, 123456789, time.UTC))
	ev := &controlv1.Event{
		EventId: fmt.Sprintf("evt-%d", n), Kind: controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED,
		RequestId: fmt.Sprintf("req-%d", n), RunId: "run-1", ProjectId: "orders", TenantId: "acme", OccurredAt: at,
		SchemaVersion: evidence.SchemaVersion, EnforcementMode: controlv1.EnforcementMode_ENFORCEMENT_MODE_ENFORCE,
		Payload: &controlv1.Event_Proposed{Proposed: &controlv1.ActionEnvelope{
			SchemaVersion: "1.0", RequestId: fmt.Sprintf("req-%d", n), OccurredAt: at, ProjectId: "orders", TenantId: "acme",
			Principal: &controlv1.Principal{Type: "service", Id: "demo-agent"},
			Action:    &controlv1.Action{Name: "export_orders", Effect: controlv1.EffectClass_EFFECT_CLASS_READ},
			Resource: &controlv1.Resource{Type: "customer", Id: "cust-1",
				Labels: map[string]string{"note": awkward, "pad": strings.Repeat("x", pad)}},
		}},
	}
	var b bytes.Buffer
	if err := evidence.EncodeJSONL(&b, []*controlv1.Event{ev}); err != nil {
		return evidence.Line{}, err
	}
	return evidence.ParseLine(bytes.TrimSuffix(b.Bytes(), []byte{'\n'}))
}

// checkpointChain signs checkpoints that follow one another, under a key of
// its own.
type checkpointChain struct {
	key      ed25519.PrivateKey
	sequence uint64
	previous string
}

func newCheckpointChain() (*checkpointChain, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	return &checkpointChain{key: key}, err
}

func (c *checkpointChain) next() ([]byte, error) {
	c.sequence++
	line, digest, err := checkpointfile.Sign(&evidencev1.Checkpoint{
		PlaneId: "plane-a", TenantId: "acme", ProjectId: "orders", Sequence: c.sequence, PrevCheckpointDigest: c.previous,
		IssuedAt: timestamppb.New(time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC).Add(time.Duration(c.sequence) * time.Minute)), //nolint:gosec // G115: a case holds a handful of checkpoints
	}, c.key)
	c.previous = digest
	return line, err
}
