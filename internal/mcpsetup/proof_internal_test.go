package mcpsetup

import (
	"errors"
	"testing"
)

// No input reaches a splice that goes wrong, so the proof is handed results
// a wrong one would give.
func TestTheProofRefusesAWrongSplice(t *testing.T) {
	const raw = `{"mcpServers":{"a":{"n":1},"b":1e2}}`
	d, err := ParseDocument([]byte(raw), len(raw)+8)
	if err != nil {
		t.Fatal(err)
	}
	for out, want := range map[string]error{
		`{"mcpServers":{"a":{},"b":1e2}}`:                         nil,
		raw:                                                       ErrSplice,
		`{"mcpServers":{"a":{},"b":100}}`:                         ErrSplice,
		`{"mcpServers":{"b":1e2,"a":{}}}`:                         ErrSplice,
		`{"mcpServers":{"a":{}}}`:                                 ErrSplice,
		`{"mcpServers":{"a":{},"b":1e2,"c":1}}`:                   ErrSplice,
		`{"mcpServers":{"a":{},"\u0063":1e2}}`:                    ErrSplice,
		`{"x":{"a":{},"b":1e2}}`:                                  ErrSplice,
		`{"mcpServers":{"a":{},"b":1e2}`:                          ErrSyntax,
		`{"mcpServers":[]}`:                                       ErrNotServers,
		`{"mcpServers":{"a":{},"b":1e2}}` + "      " + "        ": ErrTooLarge,
	} {
		if err := d.provedBy([]byte(out), Place{Member: "mcpServers"}, "a", []byte("{}")); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", out, err, want)
		}
	}
}
