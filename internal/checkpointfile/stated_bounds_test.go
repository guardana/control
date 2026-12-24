package checkpointfile_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/guardana/control/internal/checkpointfile"
)

// statedEnvelopes is the bound docs/spec/trail-verification.md states on the
// envelopes one plane holds in an anchor.
const statedEnvelopes = 16

// TestTheFileBoundsAreTheNumbersStated: the bounds of this package as the
// specification's Bounds table states them.
func TestTheFileBoundsAreTheNumbersStated(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"MaxAnchorEnvelopes", checkpointfile.MaxAnchorEnvelopes, statedEnvelopes},
		{"MaxAnchorPlanes", checkpointfile.MaxAnchorPlanes, 64},
		{"MaxAnchorBytes", checkpointfile.MaxAnchorBytes, 4194304},
		{"MaxExportLineBytes", checkpointfile.MaxExportLineBytes, 790528},
		{"MaxEvidenceLineBytes", checkpointfile.MaxEvidenceLineBytes, 790528},
		{"MaxLogBytes", checkpointfile.MaxLogBytes, 4096},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

// TestAnAnchorPlaneHoldsAtMost16Envelopes: the writer and the reader each
// take a plane of 16 envelopes and refuse one of 17.
func TestAnAnchorPlaneHoldsAtMost16Envelopes(t *testing.T) {
	d := newAnchorDoc(t)
	past := slices.Repeat([][]byte{[]byte(d.line)}, statedEnvelopes+1)
	at := writeAnchor(t, anchorPlane("plane-a", 1, past[:statedEnvelopes]...))
	for name, raw := range map[string][]byte{"as written": at, "as another writer spells it": []byte(d.envelopes(statedEnvelopes))} {
		if a, err := checkpointfile.ReadAnchor(raw); err != nil || len(a.Planes) != 1 || len(a.Planes[0].Envelopes) != statedEnvelopes {
			t.Errorf("an anchor of 16 envelopes, %s: %v", name, err)
		}
	}
	var buf bytes.Buffer
	if err := checkpointfile.WriteAnchor(&buf, []checkpointfile.AnchorPlane{anchorPlane("plane-a", 1, past...)}); !errors.Is(err, checkpointfile.ErrAnchor) || buf.Len() != 0 {
		t.Errorf("writing 17 envelopes = %v, %d bytes written; want ErrAnchor and nothing", err, buf.Len())
	}
	if _, err := checkpointfile.ReadAnchor([]byte(d.envelopes(statedEnvelopes + 1))); !errors.Is(err, checkpointfile.ErrAnchor) {
		t.Errorf("reading 17 envelopes = %v, want ErrAnchor", err)
	}
}
