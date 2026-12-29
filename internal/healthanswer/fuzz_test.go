package healthanswer_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/healthanswer"
)

// FuzzParse: no input panics the reader; a refusal is one of the four it
// names, and an answer it reads is of schema 3 and reads back as itself.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		`{"schema":"3"}`, `{"schema":"3","schema":"4"}`, `{"schema":null}`, `{}`,
		`{"schema":"3","spool":null,"problems":[],"pipeline":{"blocks":{"X":1}}}`,
		`{"schema":"3","stops":{"entries":[{"scope":"run"}],"polls":{"failed":{}}}}`,
		`{"schema":"3","pause":{"coverage":{"a":"all"},"age_ms":-1}}`,
	} {
		f.Add([]byte(seed))
	}
	for _, b := range formatseeds.Files(f, "health-answer") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		a, err := healthanswer.Parse(raw)
		if err != nil {
			if !errors.Is(err, healthanswer.ErrTooLarge) && !errors.Is(err, healthanswer.ErrNoSchema) &&
				!errors.Is(err, healthanswer.ErrSchema) && !errors.Is(err, healthanswer.ErrMalformed) {
				t.Fatalf("a refusal outside the four sentinels: %v", err)
			}
			return
		}
		readsBack(t, a)
	})
}

// readsBack holds an answer that was read to its schema and its rendering,
// which may only be refused for its size.
func readsBack(t *testing.T, a healthanswer.Answer) {
	t.Helper()
	if a.Schema != "3" {
		t.Fatalf("an answer of schema %q was read", a.Schema)
	}
	out, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("an answer that was read does not render: %v", err)
	}
	back, err := healthanswer.Parse(out)
	if err != nil && !errors.Is(err, healthanswer.ErrTooLarge) || err == nil && !reflect.DeepEqual(a, back) {
		t.Fatalf("the rendering reads back as %+v, %v", back, err)
	}
}
