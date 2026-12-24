package checkpointfile_test

import (
	"strings"
	"testing"

	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/trailfile"
)

// TestARefusalNamesTheMemberTheFormatDoesNotHave: a reader refuses a member a
// later version adds, wherever it stands, and names it. A name an attacker
// chose is escaped and cut short.
func TestARefusalNamesTheMemberTheFormatDoesNotHave(t *testing.T) {
	trail, _ := trailOf(t, 2)
	evidence, export, d := exported(t, trail, trailfile.Query{Limit: 10}), checkpointExport(t), newAnchorDoc(t)
	readEvidence := func(s string) error {
		_, err := checkpointfile.ReadEvidenceExport(strings.NewReader(s), 10)
		return err
	}
	readExport := func(s string) error {
		_, _, _, err := checkpointfile.ReadExport(strings.NewReader(s), 2)
		return err
	}
	readAnchor := func(s string) error { _, err := checkpointfile.ReadAnchor([]byte(s)); return err }
	readEnvelope := func(s string) error { _, err := checkpointfile.ParseEnvelope([]byte(s)); return err }
	for name, c := range map[string]struct {
		read   func(string) error
		in, at string
	}{
		"an evidence export's header":   {read: readEvidence, in: evidence, at: `{"type":"header"`},
		"an evidence export's query":    {read: readEvidence, in: evidence, at: `"query":{"limit":10`},
		"an evidence event record":      {read: readEvidence, in: evidence, at: `{"type":"event"`},
		"an evidence export's counts":   {read: readEvidence, in: evidence, at: `"counts":{"event":2`},
		"a checkpoint export's header":  {read: readExport, in: export, at: `{"type":"header"`},
		"a checkpoint record":           {read: readExport, in: export, at: `{"type":"checkpoint"`},
		"a checkpoint's envelope":       {read: readExport, in: export, at: `"envelope":{"payloadType":"application/`},
		"a checkpoint export's trailer": {read: readExport, in: export, at: `{"type":"trailer"`},
		"an anchor":                     {read: readAnchor, in: d.doc("1.0", d.good), at: `{"format"`},
		"an anchor's plane":             {read: readAnchor, in: d.doc("1.0", d.good), at: `{"plane_id"`},
		"an envelope":                   {read: readEnvelope, in: d.line, at: `{"payloadType"`},
		"an envelope's signature":       {read: readEnvelope, in: d.line, at: `{"keyid"`},
	} {
		if err := c.read(c.in); err != nil {
			t.Fatalf("%s: the control: %v", name, err)
		}
		with := func(member string) string {
			open := strings.LastIndex(c.at, "{") + 1
			return strings.Replace(c.in, c.at, c.at[:open]+member+`,`+c.at[open:], 1)
		}
		if err := c.read(with(`"sealed_by":1`)); err == nil || !strings.Contains(err.Error(), `"sealed_by"`) {
			t.Errorf("%s with a member of a later version: %v, want the member named", name, err)
		}
		hostile := c.read(with(`"\u001b[2J` + strings.Repeat("n", 5000) + `":1`))
		if hostile == nil || strings.ContainsAny(hostile.Error(), "\x1b\n") || len(hostile.Error()) > 400 {
			t.Errorf("%s with a member named to disturb a terminal: refused by %.500q", name, hostile)
		}
	}
	// The trailer's own members on a checkpoint record, and the other way
	// round, are members of the format but not of that record.
	moved := strings.Replace(export, `{"type":"checkpoint"`, `{"next":1,"type":"checkpoint"`, 1)
	if err := readExport(moved); err == nil || !strings.Contains(err.Error(), `"next"`) {
		t.Errorf("a checkpoint record with a trailer's member: %v, want the member named", err)
	}
}
