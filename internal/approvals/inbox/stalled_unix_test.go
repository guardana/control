//go:build unix

package inbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/policy"
)

// envelopeOf is an answer file approving APPROVAL1 for reason. The inbox
// verifies no signature, so the bytes are a stand-in.
func envelopeOf(t *testing.T, reason string) []byte {
	t.Helper()
	body, err := approvals.MarshalAnswer(approvals.Answer{
		Alg: "ed25519", KeyID: "key-1", Tenant: "acme", Project: "orders", RequestID: "req-1", ApprovalID: "APPROVAL1",
		ActionDigest: "sha256:abababababababababababababababababababababababababababababababab",
		BundleDigest: "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		Decision:     approvals.DecisionApprove, DecidedAt: time.Date(2026, 3, 1, 12, 1, 0, 0, time.UTC), Reason: reason,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := MarshalAnswerFile(policy.StatementEnvelope{
		PayloadType: "application/vnd.agent-approval-answer+json", Payload: body,
		Signatures: []policy.StatementSignature{{KeyID: "key-1", Signature: bytes.Repeat([]byte{1}, 64)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// swap changes the files around a stalled writer's temporary name tmp; what it
// leaves at aside is linked under that name.
type swap func(t *testing.T, tmp, aside string)

// stalledFiling is what a stalled filing left: File's answer, the names in the
// inbox and the plane's read of the approval.
type stalledFiling struct {
	err    error
	listed []string
	batch  Batch
}

// fileStalled files filed under name by a writer that stalls before its link,
// where before runs, the plane prunes the writer's temporary name, after runs,
// and the file at aside is linked under that name.
func fileStalled(t *testing.T, name string, filed []byte, before, after swap) stalledFiling {
	t.Helper()
	top := t.TempDir()
	dir, aside := filepath.Join(top, "inbox"), filepath.Join(top, "aside")
	mustDo(t, os.Mkdir(dir, 0o700))
	writer, err := OpenInbox(dir)
	mustDo(t, err)
	plane, err := OpenPlaneInbox(dir)
	mustDo(t, err)
	t.Cleanup(func() { _ = errors.Join(writer.Close(), plane.Close()) })

	beforeLink = func(tmp string) {
		tmp = filepath.Join(dir, tmp)
		before(t, tmp, aside)
		pruned, err := plane.Prune(context.Background(), time.Now().Add(time.Hour), time.Minute, func(string) bool { return true })
		if err != nil || pruned != (Pruned{Removed: 1}) {
			t.Fatalf("the prune of the stalled writer's name: %+v, %v", pruned, err)
		}
		after(t, tmp, aside)
		mustDo(t, os.Link(aside, tmp))
	}
	t.Cleanup(func() { beforeLink = nil })

	out := stalledFiling{err: writer.File(name, filed)}
	entries, err := os.ReadDir(dir)
	mustDo(t, err)
	for _, e := range entries {
		out.listed = append(out.listed, e.Name())
	}
	out.batch, err = plane.Read(context.Background(), "APPROVAL1")
	mustDo(t, err)
	return out
}

const stalledName = "APPROVAL1.key-1-approve.answer"

func nothing(*testing.T, string, string) {}

// TestAStalledWriterReportsNoOtherFileAsItsAnswer: a writer stalls before its
// link, the plane prunes its temporary name and another file of the writer's
// own account is linked there, one the plane would take. File ends in
// ErrOutcomeUnknown, the answer's name is free again and the plane reads no
// envelope.
func TestAStalledWriterReportsNoOtherFileAsItsAnswer(t *testing.T) {
	filed, other := envelopeOf(t, "filed now"), envelopeOf(t, "filed earlier")
	plant := func(t *testing.T, _, aside string) { t.Helper(); mustDo(t, os.WriteFile(aside, other, 0o600)) }
	for what, c := range map[string]struct{ before, after swap }{
		"a file older than the filing":         {plant, nothing},
		"a file made once the name was pruned": {nothing, plant},
	} {
		t.Run(what, func(t *testing.T) {
			got := fileStalled(t, stalledName, filed, c.before, c.after)
			if !errors.Is(got.err, approvals.ErrOutcomeUnknown) || !strings.Contains(got.err.Error(), "another file stood under the temporary name") {
				t.Errorf("File = %v; want ErrOutcomeUnknown, naming the other file", got.err)
			}
			if len(got.listed) != 0 {
				t.Errorf("the inbox holds %q, want nothing under the answer's name", got.listed)
			}
			if b := got.batch; len(b.Envelopes) != 0 || b.Unjudged || b.Truncated {
				t.Errorf("the plane reads %d envelope(s), unjudged %t, truncated %t; want none, whole and judged", len(b.Envelopes), b.Unjudged, b.Truncated)
			}
		})
	}
}

// TestAStalledWritersOwnFileIsItsAnswer: the very file the writer wrote, linked
// back under the pruned name, is what File reports filed and the plane reads.
func TestAStalledWritersOwnFileIsItsAnswer(t *testing.T) {
	keep := func(t *testing.T, tmp, aside string) { t.Helper(); mustDo(t, os.Link(tmp, aside)) }
	got := fileStalled(t, stalledName, envelopeOf(t, "filed now"), keep, nothing)
	if got.err != nil || !slices.Equal(got.listed, []string{stalledName}) || len(got.batch.Envelopes) != 1 {
		t.Errorf("File = %v, the inbox holds %q and the plane reads %d envelope(s); want the answer filed", got.err, got.listed, len(got.batch.Envelopes))
	}
}
