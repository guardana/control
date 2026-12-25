package mcp

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/internal/secretscan"
)

// nestedSchema is an object schema of depth objects, one inside the other.
func nestedSchema(depth int) map[string]any {
	schema := map[string]any{"type": "object"}
	for range depth - 1 {
		schema = map[string]any{"type": "object", "not": schema}
	}
	return schema
}

// TestADefinitionThatCouldNotBeScannedIsWithheld: a definition the scan
// cannot read, nested past the depth JSON is read to or with no encoding at
// all, is withheld as unscanned and shown to no agent, even where every other
// unclassified tool is listed. The control is a definition the scan reads:
// unclassified, and listed.
func TestADefinitionThatCouldNotBeScannedIsWithheld(t *testing.T) {
	m := newManifest(nil, emptySecrets(t))
	list := &shaping{a: &Adapter{cfg: Config{Shaping: ShapeNone}}}
	for name, c := range map[string]struct {
		schema   any
		withheld bool
	}{
		"nested 10001 deep":  {nestedSchema(10_001), true},
		"with no encoding":   {make(chan int), true},
		"nested twenty deep": {nestedSchema(20), false},
	} {
		e := m.classify("up", &mcp.Tool{Name: "sample", InputSchema: c.schema})
		why, withheld := e.Withheld()
		if withheld != c.withheld || e.Classified {
			t.Errorf("%s: withheld %v, classified %v, because %q; want withheld %v and never classified", name, withheld, e.Classified, why, c.withheld)
		}
		if c.withheld && (e.verdict.State != secretscan.Unscanned || !strings.Contains(why, "could not be scanned")) {
			t.Errorf("%s: state %v because %q, want unscanned, saying so", name, e.verdict.State, why)
		}
		if listed := list.shape(e) != nil; listed == c.withheld {
			t.Errorf("%s: listed %v, want %v", name, listed, !c.withheld)
		}
	}
}
