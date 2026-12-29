package hookbridge_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/hookbridge"
)

type reader func(*hookbridge.Profile, []byte) (hookbridge.Event, error)

func readReference(p *hookbridge.Profile, raw []byte) (hookbridge.Event, error) {
	return hookbridge.ReadEvent(p, bytes.NewReader(raw))
}

// The event every refusal below changes in one place.
const plainAdmit = `{"event":"BeforeTool","session":"s-1","call":"c-1","tool":"refund","input":{"account":"acct-1", "amount":5}}`

type eventCase struct {
	name, raw string
	want      error
}

func eventRefusals() []eventCase {
	return []eventCase{
		{"a member named twice", `{"event":"BeforeTool","session":"s-1","call":"c-1","call":"c-2","tool":"refund","input":{}}`, hookbridge.ErrEventMalformed},
		{"a member named twice in another spelling", `{"event":"BeforeTool","session":"s-1","call":"c-1","tool":"refund","input":{},"input":{"a":1}}`, hookbridge.ErrEventMalformed},
		{"an input member named twice", strings.Replace(plainAdmit, `"amount":5`, `"amount":5,"amount":6`, 1), hookbridge.ErrEventMalformed},
		{"an input member named twice in another spelling", strings.Replace(plainAdmit, `"amount":5`, `"amount":5,"\u0061mount":6`, 1), hookbridge.ErrEventMalformed},
		{"a member named twice deep in the input", strings.Replace(plainAdmit, `"amount":5`, `"opts":{"items":[1,{"a":1,"a":2}]}`, 1), hookbridge.ErrEventMalformed},
		{"bytes after the object", plainAdmit + `{}`, hookbridge.ErrEventMalformed},
		{"text after the object", plainAdmit + ` x`, hookbridge.ErrEventMalformed},
		{"an array", `[` + plainAdmit + `]`, hookbridge.ErrEventMalformed},
		{"invalid UTF-8", strings.Replace(plainAdmit, "acct-1", "acct-\xff", 1), hookbridge.ErrEventEncoding},
		{"no event name", strings.Replace(plainAdmit, `"event":"BeforeTool",`, ``, 1), hookbridge.ErrEventMalformed},
		{"an event name the profile lacks", strings.Replace(plainAdmit, `BeforeTool`, `BeforeAnything`, 1), hookbridge.ErrUnknownEvent},
		{"no tool", strings.Replace(plainAdmit, `"tool":"refund",`, ``, 1), hookbridge.ErrEventMalformed},
		{"an empty tool", strings.Replace(plainAdmit, `"tool":"refund"`, `"tool":""`, 1), hookbridge.ErrEventMalformed},
		{"no call id", strings.Replace(plainAdmit, `"call":"c-1",`, ``, 1), hookbridge.ErrNoCallID},
		{"an empty call id", strings.Replace(plainAdmit, `"call":"c-1"`, `"call":""`, 1), hookbridge.ErrNoCallID},
		{"a call id that is a number", strings.Replace(plainAdmit, `"call":"c-1"`, `"call":7`, 1), hookbridge.ErrNoCallID},
		{"no session id", strings.Replace(plainAdmit, `"session":"s-1",`, ``, 1), hookbridge.ErrNoSession},
		{"no input on an admit", strings.Replace(plainAdmit, `,"input":{"account":"acct-1", "amount":5}`, ``, 1), hookbridge.ErrNoInput},
		{"a null input", strings.Replace(plainAdmit, `{"account":"acct-1", "amount":5}`, `null`, 1), hookbridge.ErrInputNotObject},
		{"a string input", strings.Replace(plainAdmit, `{"account":"acct-1", "amount":5}`, `"{\"account\":\"acct-1\"}"`, 1), hookbridge.ErrInputNotObject},
		{"an array input", strings.Replace(plainAdmit, `{"account":"acct-1", "amount":5}`, `[1]`, 1), hookbridge.ErrInputNotObject},
		{"a null input on a completion", `{"event":"AfterTool","session":"s-1","call":"c-1","tool":"refund","input":null}`, hookbridge.ErrInputNotObject},
	}
}

// refusalMisses returns every refusal read accepts or refuses for another
// reason.
func refusalMisses(p *hookbridge.Profile, read reader) []string {
	var miss []string
	for _, tc := range eventRefusals() {
		if _, err := read(p, []byte(tc.raw)); !errors.Is(err, tc.want) {
			miss = append(miss, tc.name+": "+errText(err)+", want "+tc.want.Error())
		}
	}
	return miss
}

func errText(err error) string {
	if err == nil {
		return "accepted"
	}
	return err.Error()
}

func TestEveryMalformedEventIsRefused(t *testing.T) {
	for _, m := range refusalMisses(neutral(t), readReference) {
		t.Error(m)
	}
}

// valueMisses returns every value read reads otherwise than the event wrote
// it.
func valueMisses(p *hookbridge.Profile, read reader) []string {
	var miss []string
	ev, err := read(p, []byte(plainAdmit))
	if err != nil {
		return []string{"the plain admit: " + err.Error()}
	}
	if ev.Name != "BeforeTool" || ev.Phase != hookbridge.PhaseAdmit || ev.Tool != "refund" || ev.CallID != "c-1" || ev.SessionID != "s-1" {
		miss = append(miss, "the plain admit read as "+ev.Name+" "+string(ev.Phase)+" "+ev.Tool+" "+ev.CallID+" "+ev.SessionID)
	}
	if string(ev.Input) != `{"account":"acct-1", "amount":5}` {
		miss = append(miss, "the input read as "+string(ev.Input))
	}
	ev, err = read(p, []byte(`{"event":"AfterTool","session":"s-1","call":"c-1","tool":"refund"}`))
	if err != nil || ev.Input != nil || ev.Phase != hookbridge.PhaseComplete {
		miss = append(miss, "a completion without input read as "+errText(err))
	}
	return append(miss, interruptMisses(p, read)...)
}

// interruptMisses returns every interrupt flag read reads otherwise than
// as true, false or unknown.
func interruptMisses(p *hookbridge.Profile, read reader) []string {
	var miss []string
	for _, tc := range []struct {
		flag string
		want hookbridge.Interrupt
	}{
		{``, hookbridge.InterruptUnknown},
		{`,"interrupted":"false"`, hookbridge.InterruptUnknown},
		{`,"interrupted":0`, hookbridge.InterruptUnknown},
		{`,"interrupted":null`, hookbridge.InterruptUnknown},
		{`,"interrupted":false`, hookbridge.InterruptNo},
		{`,"interrupted":true`, hookbridge.InterruptYes},
	} {
		raw := `{"event":"AfterToolFailed","session":"s-1","call":"c-1","tool":"refund","input":{"a":1}` + tc.flag + `}`
		ev, err := read(p, []byte(raw))
		if err != nil || ev.Interrupt != tc.want || ev.Phase != hookbridge.PhaseCompleteFailure {
			miss = append(miss, "interrupt flag "+tc.flag+" read as "+errText(err))
		}
	}
	return miss
}

// A name repeated in another object of the input, nested or beside it, is
// not a member named twice.
func TestANameInAnotherObjectOfTheInputIsNotRepeated(t *testing.T) {
	input := `{"a":{"a":1,"b":{"a":2}},"b":[{"a":1},{"a":2}],"c":{}}`
	ev, err := hookbridge.ReadEvent(neutral(t), strings.NewReader(strings.Replace(plainAdmit, `{"account":"acct-1", "amount":5}`, input, 1)))
	if err != nil || string(ev.Input) != input {
		t.Fatalf("ReadEvent = %q, %v; want the input as written", ev.Input, err)
	}
}

// An event may hold a member named "", which a profile that names no
// interrupt or review member must not read for either.
func TestAProfileWithNoInterruptReadsNone(t *testing.T) {
	ev, err := hookbridge.ReadEvent(neutralV1alpha2(t), strings.NewReader(
		`{"event":"AfterTool","session":"s-1","call":"c-1","tool":"refund","input":{"a":1},"":true}`))
	if err != nil || ev.Interrupt != hookbridge.InterruptUnknown || ev.Phase != hookbridge.PhaseCompleteUnknown {
		t.Fatalf("ReadEvent = %+v, %v; want an unknown interrupt", ev, err)
	}
}

func TestAProfileWithNoReviewReadsNone(t *testing.T) {
	bare, err := hookbridge.ParseProfile(editFile(t, neutralV1alpha2Profile, `,
    "review": "review_only"`, ``))
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]*hookbridge.Profile{"v1alpha1": neutral(t), "v1alpha2": bare} {
		for _, member := range []string{`"":true`, `"review_only":true`} {
			raw := strings.Replace(plainAdmit, `"tool"`, member+`,"tool"`, 1)
			if ev, err := hookbridge.ReadEvent(p, strings.NewReader(raw)); err != nil || ev.Phase != hookbridge.PhaseAdmit {
				t.Errorf("%s, an admit holding %s: %+v, %v", name, member, ev, err)
			}
		}
	}
}

// The plane allows every call here, so a review the bridge let through would
// open an execution.
func TestAReviewIsNeverAdmitted(t *testing.T) {
	for _, tc := range []struct {
		name, member string
		refused      bool
	}{
		{"true", `,"review_only":true`, true},
		{"true under an escaped name", `,"review\u005fonly":true`, true},
		{"the string false", `,"review_only":"false"`, true},
		{"zero", `,"review_only":0`, true},
		{"null", `,"review_only":null`, true},
		{"an empty string", `,"review_only":""`, true},
		{"an object", `,"review_only":{}`, true},
		{"an array", `,"review_only":[]`, true},
		{"false", `,"review_only":false`, false},
		{"absent", ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t, reference(), planeOptions{rules: []string{allowRefunds}})
			e.p = neutralV1alpha2(t)
			out, err := e.pre(strings.TrimSuffix(admitEvent("c-1", refundInput), "}") + tc.member + "}")
			admits, completes, aborts := e.c.sent()
			if tc.refused {
				if !errors.Is(err, hookbridge.ErrReviewOnly) || out.Allow || admits+completes+len(aborts) != 0 || e.entries() != 0 || len(e.pl.kinds()) != 0 {
					t.Fatalf("%+v, %v, %d admits, %d entries, trail %v; want a refusal before anything is sent", out, err, admits, e.entries(), e.pl.kinds())
				}
				return
			}
			if err != nil || !out.Allow || admits != 1 || e.entries() != 1 {
				t.Fatalf("%+v, %v, %d admits, %d entries; want the call admitted", out, err, admits, e.entries())
			}
		})
	}
}

// The flag is judged on an admit alone: a completion is of a call that was
// admitted, and refusing it would lose what ran.
func TestACompletionIsRecordedWhateverItsReviewMemberSays(t *testing.T) {
	e := setup(t, reference(), planeOptions{rules: []string{allowRefunds}})
	e.p = neutralV1alpha2(t)
	for _, m := range admitted(e) {
		t.Fatal(m)
	}
	out, err := e.post(postEvent("AfterTool", "c-1", refundInput, `,"review_only":true`))
	if err != nil || out.Result != hookbridge.PostRecorded || e.entries() != 0 {
		t.Fatalf("%+v, %v, %d entries; want one recorded completion", out, err, e.entries())
	}
}

func TestAnEventIsReadAsWritten(t *testing.T) {
	for _, m := range valueMisses(neutral(t), readReference) {
		t.Error(m)
	}
}

// A tool's response fills the event up to its bound and is read past, kept
// nowhere in what ReadEvent returns.
func TestAnEventIsBoundedAndItsResponseIsDropped(t *testing.T) {
	p := neutral(t)
	head := `{"event":"AfterTool","session":"s-1","call":"c-1","tool":"refund","input":{"a":1},"response":"`
	marker := strings.Repeat("R", int(p.MaxEventBytes)-len(head)-len(`"}`))
	at := head + marker + `"}`
	if len(at) != 4096 {
		t.Fatalf("the event is %d bytes, want 4096", len(at))
	}
	ev, err := hookbridge.ReadEvent(p, strings.NewReader(at))
	if err != nil {
		t.Fatalf("an event of exactly max_event_bytes: %v", err)
	}
	for _, field := range []string{ev.Name, ev.Tool, ev.CallID, ev.SessionID, string(ev.Input)} {
		if strings.Contains(field, "RRRR") {
			t.Fatalf("the response is kept in %q", field)
		}
	}
	over := strings.Replace(at, `"response":"`, `"response":"R`, 1)
	if _, err := hookbridge.ReadEvent(p, strings.NewReader(over)); !errors.Is(err, hookbridge.ErrEventTooLarge) {
		t.Fatalf("one byte more = %v", err)
	}
	if _, err := hookbridge.ReadEvent(nil, strings.NewReader(plainAdmit)); !errors.Is(err, hookbridge.ErrNoProfile) {
		t.Fatalf("no profile = %v", err)
	}
}

func TestNoRefusalQuotesTheEvent(t *testing.T) {
	p := neutral(t)
	for _, tc := range eventRefusals() {
		_, err := readReference(p, []byte(tc.raw))
		if err != nil && (strings.Contains(err.Error(), "acct-1") || strings.Contains(err.Error(), "refund")) {
			t.Errorf("%s: the refusal quotes the event: %v", tc.name, err)
		}
	}
}

func FuzzReadEvent(f *testing.F) {
	seedEvents(f)
	profiles := []*hookbridge.Profile{neutral(f), neutralV1alpha2(f)}
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, p := range profiles {
			ev, err := hookbridge.ReadEvent(p, bytes.NewReader(raw))
			if err != nil {
				continue
			}
			if problem := eventProblem(p, raw, ev); problem != "" {
				t.Fatal(p.ID + ": " + problem)
			}
			if p.Members.Review != "" && ev.Phase == hookbridge.PhaseAdmit && mayBeReview(raw, p.Members.Review) {
				t.Fatal(p.ID + ": admitted an event of a review")
			}
		}
	})
}

// eventProblem names what is wrong with an event ReadEvent accepted from raw.
func eventProblem(p *hookbridge.Profile, raw []byte, ev hookbridge.Event) string {
	switch {
	case ev.Tool == "" || ev.CallID == "" || ev.SessionID == "":
		return "accepted an event with an empty value"
	case p.Events[ev.Name] != ev.Phase:
		return "event " + ev.Name + " read as phase " + string(ev.Phase)
	case ev.Phase == hookbridge.PhaseAdmit && ev.Input == nil:
		return "an admit without input"
	case ev.Input != nil && (ev.Input[0] != '{' || !bytes.Contains(raw, ev.Input)):
		return "input " + string(ev.Input) + " is not an object the event wrote"
	}
	return ""
}

// mayBeReview reports whether raw holds the member review with any value but
// false.
func mayBeReview(raw []byte, review string) bool {
	var o map[string]json.RawMessage
	if json.Unmarshal(raw, &o) != nil {
		return true
	}
	v, present := o[review]
	return present && string(v) != "false"
}

func seedEvents(f *testing.F) {
	names, err := filepath.Glob("testdata/neutral/fixtures/*.json")
	if err != nil || len(names) == 0 {
		f.Fatalf("no fixtures: %v", err)
	}
	for _, name := range names {
		raw, err := os.ReadFile(name) //nolint:gosec // G304: a fixture this package keeps
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw)
	}
	for _, tc := range eventRefusals() {
		f.Add([]byte(tc.raw))
	}
	for _, flag := range []string{"true", "false", "null"} {
		f.Add([]byte(strings.Replace(plainAdmit, `"tool"`, `"review_only":`+flag+`,"tool"`, 1)))
	}
}
