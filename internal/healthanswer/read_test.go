package healthanswer_test

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/guardana/control/internal/healthanswer"
)

const fixtures = "../../testdata/formats/health-answer/"

// refused fails unless err is want and no other refusal of the package, and
// says each of says.
func refused(t *testing.T, err, want error, says ...string) {
	t.Helper()
	for _, s := range []error{healthanswer.ErrTooLarge, healthanswer.ErrNoSchema, healthanswer.ErrSchema, healthanswer.ErrMalformed} {
		if got := errors.Is(err, s); got != errors.Is(want, s) {
			t.Errorf("%v: errors.Is(%q) = %v, want the refusal %q", err, s, got, want)
		}
	}
	for _, s := range says {
		if err != nil && !strings.Contains(err.Error(), s) {
			t.Errorf("%v: does not say %q", err, s)
		}
	}
}

// A plane's answer is read member by member, and what it leaves out is nil.
func TestAnAnswerOfTheSchemaIsRead(t *testing.T) {
	raw, err := os.ReadFile(fixtures + "read-3.json")
	if err != nil {
		t.Fatal(err)
	}
	a, err := healthanswer.Read(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	got := []any{a.Schema, *a.Mode, *a.Bundle.ID, *a.Pipeline.Admitted, *a.Pause.Entries, len(a.Stops.Entries), *a.Stops.Entries[0].Scope, *a.Runs.Kind,
		*a.Runs.Signed.ClosesInDoubtNow, *a.Runs.Signed.ClosesSignerUnknownNow, *a.Runs.Signed.RefusedCloseInDoubt}
	if want := []any{"3", "OBSERVE", "gateway-fixture", uint64(0), 2, 2, "run", "opened", uint64(2), uint64(5), uint64(7)}; !slices.Equal(got, want) {
		t.Errorf("the fixture reads as %v, want %v", got, want)
	}
	if a.Enforce.Executed != nil || a.Runs.Kept != nil || a.Pause.Cause != nil {
		t.Errorf("a member the fixture leaves out is not nil: enforce.executed %v, runs.kept %v, pause.cause %v", a.Enforce.Executed, a.Runs.Kept, a.Pause.Cause)
	}
}

// An answer is of schema 3 by the member alone: another number, a spelling of
// 3 with a minor and an absent member are each refused by name, before any
// member another schema may have added.
func TestAnotherSchemaIsRefused(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want error
		says string
	}{
		{`{"schema":"4"}`, healthanswer.ErrSchema, `schema "4", this build reads "3"`},
		{`{"added":{"in":4},"schema":"4"}`, healthanswer.ErrSchema, `"4"`},
		{`{"schema":"2"}`, healthanswer.ErrSchema, `"2"`},
		{`{"schema":"3.0"}`, healthanswer.ErrSchema, `"3.0"`},
		{`{"schema":""}`, healthanswer.ErrSchema, `""`},
		{`{}`, healthanswer.ErrNoSchema, "names no schema"},
		{`{"status":"ok","Schema":"3"}`, healthanswer.ErrNoSchema, "names no schema"},
		{`{"schema":3}`, healthanswer.ErrMalformed, "schema is not a string"},
		{`{"schema":null}`, healthanswer.ErrMalformed, "schema is not a string"},
	} {
		_, err := healthanswer.Parse([]byte(c.raw))
		if err == nil {
			t.Errorf("%s was read", c.raw)
			continue
		}
		refused(t, err, c.want, c.says)
	}
	_, err := healthanswer.Parse([]byte(`{"schema":"` + strings.Repeat("9", 1000) + `"}`))
	if refused(t, err, healthanswer.ErrSchema, `schema "`+strings.Repeat("9", 32)+`", this`); err != nil && len(err.Error()) > 200 {
		t.Errorf("the refusal of a long schema is %d bytes", len(err.Error()))
	}
}

// A member schema 3 does not have is refused by its name and place at any
// depth, and so is what a decoder would pass over or read as zero.
func TestWhatTheSchemaDoesNotHaveIsRefused(t *testing.T) {
	for raw, says := range map[string]string{
		`{"schema":"3","nickname":1}`:                         `no member "nickname"`,
		`{"schema":"3","Status":"ok"}`:                        `no member "Status"`,
		`{"schema":"3","pipeline":{"asks":{"nickname":1}}}`:   `no member "nickname" in pipeline.asks`,
		`{"schema":"3","stops":{"entries":[{"nickname":1}]}}`: `no member "nickname" in stops.entries`,
		`{"schema":"3","runs":{"signed":{"nickname":1}}}`:     `no member "nickname" in runs.signed`,
		`{"schema":"3","schema":"3"}`:                         "named twice",
		`{"schema":"3","spool":{"bytes":1,"bytes":2}}`:        "malformed in spool",
		`{"schema":"3","pipeline":{"blocks":{"X":1,"X":2}}}`:  "malformed in pipeline.blocks",
		`{"schema":"3","pipeline":{"blocks":{"X":null}}}`:     "a null in pipeline.blocks",
		`{"schema":"3","problems":[null]}`:                    "a null in problems",
		`{"schema":"3","stops":{"entries":[null]}}`:           "a null in stops.entries",
		`{"schema":"3","problems":"none"}`:                    "problems is not a list",
		`{"schema":"3","pipeline":{"admitted":-1}}`:           "admitted",
		`{"schema":"3","halted":"false"}`:                     "halted",
		`{"schema":"3","spool":[]}`:                           "malformed in spool",
		`{"schema":"3"} {}`:                                   "more after the object",
		`[]`:                                                  "malformed",
		``:                                                    "malformed",
	} {
		if _, err := healthanswer.Parse([]byte(raw)); err == nil {
			t.Errorf("%s was read", raw)
		} else {
			refused(t, err, healthanswer.ErrMalformed, says)
		}
	}
}

// The refusal of a member the schema does not have repeats a name of 64
// characters whole and the first 64 of a longer one, so its length is bounded
// however long the name and however its characters are escaped.
func TestTheRefusalOfAMemberRepeatsABoundedName(t *testing.T) {
	name := strings.Repeat("n", 63) + "m"
	for _, c := range []struct{ name, says string }{
		{name, name},
		{name + "x", name},
		{name + strings.Repeat("x", 60_000-64), name},
		{strings.Repeat("\U0010ffff", 60_000), strings.Repeat(`\U0010ffff`, 64)},
	} {
		for place, raw := range map[string]string{"": `{"schema":"3","%s":1}`, " in stops.entries": `{"schema":"3","stops":{"entries":[{"%s":1}]}}`} {
			_, err := healthanswer.Parse([]byte(strings.Replace(raw, "%s", c.name, 1)))
			if err == nil {
				t.Errorf("a name of %d bytes%s was read", len(c.name), place)
				continue
			}
			refused(t, err, healthanswer.ErrMalformed)
			if says := `no member "` + c.says + `"` + place; !strings.HasSuffix(err.Error(), says) || len(err.Error()) > len(says)+64 {
				t.Errorf("a name of %d bytes%s: a refusal of %d bytes, %.200s; want it to end in %.200s", len(c.name), place, len(err.Error()), err, says)
			}
		}
	}
}

// A member that is null is absent, as a spool that cannot report is.
func TestANullMemberIsAbsent(t *testing.T) {
	a, err := healthanswer.Parse([]byte(`{"schema":"3","spool":null,"pipeline":{"admitted":null,"sent":0}}`))
	if err != nil || a.Spool.Bytes != nil || a.Pipeline.Admitted != nil || a.Pipeline.Sent == nil || *a.Pipeline.Sent != 0 {
		t.Errorf("read %+v, %v; want no spool, no admitted and 0 sent", a, err)
	}
}

// An answer of 1 MiB is read and one a byte longer refused, whichever way it
// comes; a reader is not read past that byte.
func TestTheBoundOfAnAnswer(t *testing.T) {
	const answer = `{"schema":"3"}`
	full := answer + strings.Repeat(" ", 1<<20-len(answer))
	for name, read := range map[string]func(string) error{
		"Parse": func(s string) error { _, err := healthanswer.Parse([]byte(s)); return err },
		"Read":  func(s string) error { _, err := healthanswer.Read(strings.NewReader(s)); return err },
	} {
		if err := read(full); err != nil {
			t.Errorf("%s: an answer of 1 MiB: %v", name, err)
		}
		if err := read(full + " "); err == nil {
			t.Errorf("%s: an answer of 1 MiB and a byte was read", name)
		} else {
			refused(t, err, healthanswer.ErrTooLarge, "1048576 bytes")
		}
	}
	long := strings.NewReader(full + strings.Repeat(" ", 1000))
	if _, err := healthanswer.Read(long); !errors.Is(err, healthanswer.ErrTooLarge) || long.Len() != 999 {
		t.Errorf("a longer answer: %v with %d bytes left, want 999", err, long.Len())
	}
}

// An answer cut off by its connection is no answer, though what came is one.
func TestAReadThatFailsIsNoAnswer(t *testing.T) {
	r := io.MultiReader(strings.NewReader(`{"schema":"3"}`), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := healthanswer.Read(r); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want the read's own", err)
	}
}
