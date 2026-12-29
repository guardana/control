package notifiersuite

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/notice"
)

// stageSuite copies the port's two case files to a directory after edit
// changed them.
func stageSuite(t *testing.T, file string, edit func(map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"cases.json", "program.json"} {
		raw, err := os.ReadFile(filepath.Join(suiteDir, name)) //nolint:gosec // G304: one of the two names above
		if err != nil {
			t.Fatal(err)
		}
		if name == file {
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			edit(doc)
			if raw, err = json.Marshal(doc); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func first(doc map[string]any) map[string]any {
	c, _ := doc["cases"].([]any)[0].(map[string]any)
	return c
}

// TestASuiteThisRunnerDoesNotReadWholeIsNotRun: each edit is one the runner
// must not pass over.
func TestASuiteThisRunnerDoesNotReadWholeIsNotRun(t *testing.T) {
	const notices, programs = "cases.json", "program.json"
	set := func(member string, value any) func(map[string]any) {
		return func(doc map[string]any) { first(doc)[member] = value }
	}
	for name, c := range map[string]struct {
		file, says string
		edit       func(map[string]any)
	}{
		"control: unchanged":                   {file: notices, edit: func(map[string]any) {}},
		"an unknown rule":                      {notices, `rule "planted" is not one`, set("rule", "planted")},
		"an unknown member of a case":          {notices, "unknown field", set("planted", true)},
		"no notice case":                       {notices, "0 case(s)", func(doc map[string]any) { doc["cases"] = []any{} }},
		"only cases of a receiver":             {notices, "no case a program", onlySignatures},
		"another port":                         {notices, `port "sensor"`, func(doc map[string]any) { doc["port"] = "sensor" }},
		"another format":                       {notices, `format "0.2"`, func(doc map[string]any) { doc["format"] = "0.2" }},
		"a case named twice":                   {notices, "two cases are named", twice},
		"a notice wanted refused that is read": {notices, "takes a line the case wants refused", set("want", map[string]any{"refused": "line"})},
		"a signed post under another rule":     {notices, "not one named notice", set("signature", map[string]any{})},
		"a notice id that is not the line's":   {notices, "the case wants", set("want", map[string]any{"key": "k", "notice_id": "ntc-0"})},
		"an unknown service":                   {programs, `service "ftp"`, set("service", "ftp")},
		"an unknown behaviour":                 {programs, `does "planted"`, set("does", "planted")},
		"a behaviour of the other service":     {programs, `does "no-starttls"`, set("does", "no-starttls")},
		"an unknown outcome":                   {programs, `wants "planted"`, set("want", "planted")},
		"a taken message wanted not taken":     {programs, "wants", set("want", "not-taken")},
		"a status where none belongs":          {programs, "status 404", set("status", 404)},
		"a rule of the other file":             {programs, "no name of its own", set("rule", "member-value")},
		"no service case":                      {programs, "0 case(s)", func(doc map[string]any) { doc["cases"] = []any{} }},
		"no case of the service":               {programs, `no case of service "http"`, onlyMail},
	} {
		_, _, err := plan(stageSuite(t, c.file, c.edit), HTTP)
		switch {
		case c.says == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.says != "" && (!errors.Is(err, ErrSuite) || !strings.Contains(err.Error(), c.says)):
			t.Errorf("%s: %v, want a refusal that says %q", name, err, c.says)
		}
	}
}

func onlySignatures(doc map[string]any) {
	doc["cases"] = slices.DeleteFunc(doc["cases"].([]any), func(c any) bool { return c.(map[string]any)["rule"] != "signature" })
}

func onlyMail(doc map[string]any) {
	doc["cases"] = slices.DeleteFunc(doc["cases"].([]any), func(c any) bool { return c.(map[string]any)["service"] != "smtp" })
}

func twice(doc map[string]any) {
	cases := doc["cases"].([]any)
	doc["cases"] = append(cases, cases[0])
}

// TestTheSuiteHoldsAProgramToThisManyCases: a report compares what was run
// with what was planned, so a case that is not planned is missed by no run.
func TestTheSuiteHoldsAProgramToThisManyCases(t *testing.T) {
	notices := map[string]int{
		"notice-shape": 7, "unknown-kind": 2, "unknown-source": 2, "no-arguments": 4, "held-approval-id": 3,
		"member-value": 22, "notice-id": 5, "delivery-key": 3, "built": 315,
	}
	for service, served := range map[Service]map[string]int{
		HTTP: {"answer": 5, "redirect": 2, "silence": 3, "endless": 2, "certificate": 3},
		SMTP: {"answer": 4, "clear": 1, "silence": 1, "endless": 1, "certificate": 3},
	} {
		cases, notPrograms, err := plan(suiteDir, service)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		for _, c := range cases {
			got[c.rule]++
		}
		want := maps.Clone(notices)
		maps.Copy(want, served)
		if !maps.Equal(got, want) || notPrograms != 7 {
			t.Errorf("%s: %v and %d of a receiver\nwant %v and 7", service, got, notPrograms, want)
		}
	}
}

// TestEveryBehaviourHasACase: a case taken out of the file is missed by no
// run, so the file is held to what the stand-ins can do.
func TestEveryBehaviourHasACase(t *testing.T) {
	for service, known := range behaviours {
		cases, err := programCases(filepath.Join(suiteDir, "program.json"), service)
		if err != nil {
			t.Fatal(err)
		}
		for does := range known {
			if !slices.ContainsFunc(cases, func(c planned) bool { return c.does == does }) {
				t.Errorf("no %s case has the service do %q", service, does)
			}
		}
	}
	cases, err := programCases(filepath.Join(suiteDir, "program.json"), HTTP)
	if err != nil {
		t.Fatal(err)
	}
	var statuses []int
	for _, c := range cases {
		if c.status != 0 {
			statuses = append(statuses, c.status)
		}
	}
	if want := []int{400, 404, 500, 302, 307}; !slices.Equal(statuses, want) {
		t.Errorf("statuses %d, want %d", statuses, want)
	}
}

// TestTheBuiltCases: 12 members of a finding and 10 of a held call, seven
// characters, raw and escaped; two lines of 1025 bytes, one of a mebibyte,
// two notices, no input, and the two largest notices.
func TestTheBuiltCases(t *testing.T) {
	cases, err := builtCases()
	if err != nil {
		t.Fatal(err)
	}
	if want := (12+10)*7*2 + 7; len(cases) != want {
		t.Errorf("%d built case(s), want %d", len(cases), want)
	}
	inputs := map[string][]byte{}
	for _, c := range cases {
		inputs[c.name] = c.input
	}
	if len(inputs) != len(cases) {
		t.Errorf("%d names for %d case(s)", len(inputs), len(cases))
	}
	for name, want := range map[string]string{
		"CRLF in tenant_id of a held notice":                               "\"tenant_id\":\"t\r\nenant-1\"",
		"U+202E in tool_name of a held notice":                             "\"tool_name\":\"f\u202eiles.delete\"",
		"NUL written as an escape in rule_id of a finding notice":          `"rule_id":"R\u0000EQUIRED_STEP_SKIPPED"`,
		"U+2028 written as an escape in verdict of a finding notice":       `"verdict":"F\u2028INDING_VERDICT_CONFIRMED"`,
		"LF written as an escape in procedure_version of a finding notice": `"procedure_version":"1\n"`,
		"a tool_name of 1025 bytes":                                        `"tool_name":"` + strings.Repeat("a", 1025) + `"`,
		"the largest finding notice":                                       `"run_id":"` + strings.Repeat(`\"`, 1024) + `"`,
	} {
		if !bytes.Contains(inputs[name], []byte(want)) {
			t.Errorf("%s: the line does not hold %.60q", name, want)
		}
	}
	if n := len(inputs["a line of one mebibyte"]); n != 1<<20 {
		t.Errorf("the long line is %d bytes", n)
	}
	if n := bytes.Count(inputs["two notices"], []byte("\n")); n != 2 {
		t.Errorf("two notices are %d line(s)", n)
	}
}

// TestABrokenValueIsAllThatIsWrong: with the character taken out again a
// line is read, so no reader refuses it over a stale notice id.
func TestABrokenValueIsAllThatIsWrong(t *testing.T) {
	held, _, err := sampleHeld()
	if err != nil {
		t.Fatal(err)
	}
	members, err := membersOf(held)
	if err != nil {
		t.Fatal(err)
	}
	line := spell(members, "tenant_id", "t\x00enant-1", false)
	if _, err := notice.ReadNotice(line); err == nil {
		t.Fatal("the line is read")
	}
	if bytes.Contains(line, []byte(members[1].value)) {
		t.Error("the notice id is still the one of the unchanged tenant")
	}
	if _, err := notice.ReadNotice(spell(members, "tenant_id", "another", false)); err != nil {
		t.Errorf("a line with another tenant and its own notice id: %v", err)
	}
}

func TestTheProgramGetsNotifysEnvironment(t *testing.T) {
	source, err := os.ReadFile("../notify/deliver.go")
	if err != nil {
		t.Fatal(err)
	}
	if want := `var baseEnv = []string{"` + strings.Join(baseEnv, `", "`) + `"}`; !bytes.Contains(source, []byte(want)) {
		t.Errorf("notify does not hand a program %q", baseEnv)
	}
	t.Setenv("LANG", "C")
	t.Setenv("PLANTED_VARIABLE", "x")
	env := programEnv()
	if !slices.Contains(env, "LANG=C") || slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, "PLANTED_VARIABLE=") }) {
		t.Errorf("the program gets %q", env)
	}
}
