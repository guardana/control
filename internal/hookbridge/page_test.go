package hookbridge_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/hookbridge"
	"github.com/guardana/control/internal/policy/strictjson"
)

// hookBlock is a runtime's hook settings as a page shows them. A handler
// keeps every member, so one the reader must not copy is seen.
type hookBlock map[string][]hookGroup

type hookGroup struct {
	Matcher *string          `json:"matcher,omitempty"`
	Hooks   []map[string]any `json:"hooks"`
}

var (
	// failSetting is a fail-closed claim written as one member of a handler.
	failSetting = regexp.MustCompile(`^(\w+): "([^"]*)"$`)
	// toolKey is one key of one entry of a tools table.
	toolKey = regexp.MustCompile(`^ *(- )?(\w+): (\S+)$`)
	// toolEntry is one whole entry of a tools table.
	toolEntry = regexp.MustCompile(`(?m)^ *- name: (\S+)\n(?: +\w+: .*\n)*`)
	// sourceMark is what a page says its mark for a source it read stands for.
	sourceMark = regexp.MustCompile(`(?m)^- \*\(source\)\*: (.*(?:\n  .*)*)`)
)

// hooksBlock reads the page's hook settings, each member by its exact name
// and named once: a runtime need not keep the same one of two as this test.
func hooksBlock(page []byte) (hookBlock, error) {
	settings, _, err := pageFences(page)
	if err != nil {
		return nil, err
	}
	top, err := strictjson.ReadObject(settings.text)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(top.Only("hooks"), top.Require("hooks")); err != nil {
		return nil, err
	}
	events, err := strictjson.ReadObject(top["hooks"])
	if err != nil {
		return nil, err
	}
	block := hookBlock{}
	for name, raw := range events {
		var groups []json.RawMessage
		if err := json.Unmarshal(raw, &groups); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, group := range groups {
			g, err := readGroup(group)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			block[name] = append(block[name], g)
		}
	}
	return block, nil
}

func readGroup(raw json.RawMessage) (hookGroup, error) {
	o, err := strictjson.ReadObject(raw)
	if err != nil {
		return hookGroup{}, err
	}
	if err := errors.Join(o.Only("matcher", "hooks"), o.Require("hooks")); err != nil {
		return hookGroup{}, err
	}
	var g hookGroup
	if m, ok := o["matcher"]; ok {
		pattern, isText := strictjson.String(m)
		if !isText {
			return hookGroup{}, errors.New("a matcher that is not a string")
		}
		g.Matcher = &pattern
	}
	var handlers []json.RawMessage
	if err := json.Unmarshal(o["hooks"], &handlers); err != nil {
		return hookGroup{}, err
	}
	for _, raw := range handlers {
		h, err := readHandler(raw)
		if err != nil {
			return hookGroup{}, err
		}
		g.Hooks = append(g.Hooks, h)
	}
	return g, nil
}

// readHandler keeps a number as it is written, so 30, 30.0 and "30" differ.
func readHandler(raw json.RawMessage) (map[string]any, error) {
	o, err := strictjson.ReadObject(raw)
	if err != nil {
		return nil, err
	}
	h := map[string]any{}
	for name, value := range o {
		dec := json.NewDecoder(bytes.NewReader(value))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		h[name] = v
	}
	return h, nil
}

// typed prints a handler with the type of each value.
func typed(handler map[string]any) string {
	var members []string
	for _, name := range slices.Sorted(maps.Keys(handler)) {
		members = append(members, fmt.Sprintf("%s=%T(%v)", name, handler[name], handler[name]))
	}
	return strings.Join(members, ", ")
}

// pageMisses returns every way the settings page tells a reader to write
// depart from p: its events, the timeout it assumes, the setting that blocks
// a call whose hook failed, on the admit alone, and the whole command: a shell
// operator after it can turn a deny into status 0, and an admit and a
// completion with different directories never meet.
func pageMisses(p *hookbridge.Profile, page []byte) []string {
	block, err := hooksBlock(page)
	if err != nil {
		return []string{err.Error()}
	}
	setting := failSetting.FindStringSubmatch(p.Claims.FailClosed.Setting)
	if setting == nil {
		return []string{"the fail-closed claim is not one member of a handler"}
	}
	command := "/path/to/" + brand.CLI + " hook --profile " + p.ID +
		" --socket /path/to/enforce.sock --state-dir /path/to/hook-state"
	var miss []string
	for name := range block {
		check(&miss, p.Events[name] == "", "configures %s, which the profile does not name", name)
	}
	matchers := map[string]bool{}
	for name, phase := range p.Events {
		groups := block[name]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			miss = append(miss, name+" does not start one command")
			continue
		}
		matcher := "none"
		if groups[0].Matcher != nil {
			matcher = "matcher " + *groups[0].Matcher
		}
		matchers[matcher] = true
		handler := groups[0].Hooks[0]
		want := map[string]any{"type": "command", "command": command, "timeout": json.Number(strconv.Itoa(int(p.HookTimeout / time.Second)))}
		if phase == hookbridge.PhaseAdmit {
			want[setting[1]] = setting[2]
		}
		check(&miss, !reflect.DeepEqual(handler, want), "%s: %s; want %s", name, typed(handler), typed(want))
	}
	check(&miss, len(matchers) > 1, "the events match different tools, so an admitted call may have no completion: %v", matchers)
	return miss
}

type profilePage struct {
	profile *hookbridge.Profile
	path    string
	raw     []byte
}

// profilePages returns every built-in profile with its page, and fails when
// there is none.
func profilePages(t *testing.T) []profilePage {
	t.Helper()
	paths, err := filepath.Glob("profiles/*/profile.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no built-in profile: %v", err)
	}
	var out []profilePage
	for _, path := range paths {
		p, err := hookbridge.LoadProfile(filepath.Base(filepath.Dir(path)))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(p.Claims.Page)))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, profilePage{p, p.Claims.Page, raw})
	}
	return out
}

// Each plant changes one thing in the page's own settings, and each must be
// reported.
func TestEachBuiltInProfilesPageConfiguresItsEvents(t *testing.T) {
	for _, pp := range profilePages(t) {
		for _, m := range pageMisses(pp.profile, pp.raw) {
			t.Errorf("%s: %s", pp.path, m)
		}
		if t.Failed() {
			continue
		}
		var admit, completion string
		for name, phase := range pp.profile.Events {
			if phase == hookbridge.PhaseAdmit {
				admit = name
			} else {
				completion = name
			}
		}
		setting := failSetting.FindStringSubmatch(pp.profile.Claims.FailClosed.Setting)
		handler := func(b hookBlock, name string) map[string]any { return b[name][0].Hooks[0] }
		for name, plant := range map[string]func(hookBlock){
			"no completion event":          func(b hookBlock) { delete(b, completion) },
			"no admit event":               func(b hookBlock) { delete(b, admit) },
			"an event the profile lacks":   func(b hookBlock) { b["Elsewhere"] = b[completion] },
			"a longer timeout":             func(b hookBlock) { handler(b, completion)["timeout"] = pp.profile.HookTimeout.Seconds() + 1 },
			"no fail-closed setting":       func(b hookBlock) { delete(handler(b, admit), setting[1]) },
			"another fail-closed value":    func(b hookBlock) { handler(b, admit)[setting[1]] = "continue" },
			"the setting on a completion":  func(b hookBlock) { handler(b, completion)[setting[1]] = setting[2] },
			"a hook that does not wait":    func(b hookBlock) { handler(b, admit)["async"] = true },
			"a completion's matcher alone": func(b hookBlock) { b[completion][0].Matcher = new(string) },
			"another profile":              func(b hookBlock) { recommand(handler(b, completion), "--profile "+pp.profile.ID, "--profile another") },
			"a profile whose id starts so": func(b hookBlock) { recommand(handler(b, admit), pp.profile.ID, pp.profile.ID+"-2") },
			"a status the shell replaces":  func(b hookBlock) { recommand(handler(b, admit), "/hook-state", "/hook-state || true") },
			"an admit with no state":       func(b hookBlock) { recommand(handler(b, admit), " --state-dir /path/to/hook-state", "") },
			"a completion's own state":     func(b hookBlock) { recommand(handler(b, completion), "/hook-state", "/other-state") },
			"a completion's own socket":    func(b hookBlock) { recommand(handler(b, completion), "/enforce.sock", "/other.sock") },
			"a timeout as text":            func(b hookBlock) { handler(b, admit)["timeout"] = fmt.Sprint(handler(b, admit)["timeout"]) },
			"a completion's as text":       func(b hookBlock) { handler(b, completion)["timeout"] = fmt.Sprint(handler(b, completion)["timeout"]) },
			"a timeout with a fraction": func(b hookBlock) {
				handler(b, admit)["timeout"] = json.Number(fmt.Sprint(handler(b, admit)["timeout"], ".0"))
			},
			"a flag as text":                func(b hookBlock) { handler(b, admit)["async"] = "false" },
			"a second command on one event": func(b hookBlock) { b[admit][0].Hooks = append(b[admit][0].Hooks, handler(b, admit)) },
		} {
			block, err := hooksBlock(pp.raw)
			if err != nil {
				t.Fatal(err)
			}
			plant(block)
			settings, err := json.Marshal(map[string]any{"hooks": block})
			if err != nil {
				t.Fatal(err)
			}
			f, _, err := pageFences(pp.raw)
			if err != nil {
				t.Fatal(err)
			}
			page := slices.Concat(pp.raw[:f.start], []byte("```json\n"), settings, []byte("\n```\n"), pp.raw[f.end:])
			if len(pageMisses(pp.profile, page)) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
	}
}

// What a decoder drops, and every other place a page can show settings.
func TestAPageShowsItsSettingsOnce(t *testing.T) {
	for _, pp := range profilePages(t) {
		f, _, err := pageFences(pp.raw)
		if err != nil {
			t.Fatalf("%s: %v", pp.path, err)
		}
		settings := string(f.text)
		first := func(was, now string) string { return strings.Replace(settings, was, now, 1) }
		command := regexp.MustCompile(`"command": "/[^"]*"`).FindString(settings)
		if command == "" {
			t.Fatalf("%s: no handler has a command", pp.path)
		}
		for name, planted := range map[string]string{
			"a command twice, the right one last": first(command, `"command": "true", `+command),
			"an event twice":                      first(`"hooks": {`, `"hooks": {"PreToolUse": [], `),
			"a matcher in another case":           first(`"hooks": [`, `"Matcher": "^Bash$", "hooks": [`),
			"a word after the settings":           settings + "true\n",
		} {
			page := slices.Concat(pp.raw[:f.start], []byte("```json\n"+planted+"```\n"), pp.raw[f.end:])
			if planted == settings || len(pageMisses(pp.profile, page)) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
		for name, added := range map[string]string{
			"a second block":            "```json\n" + settings + "```\n",
			"a block in another format": "```toml\n[[hooks.PreToolUse.hooks]]\ncommand = 'true'\n```\n",
			"a block with no name":      "  ```\n  " + settings + "  ```\n",
			"a block fenced by tildes":  "~~~json\n" + settings + "~~~\n",
			"a command with no fence":   "    " + command + "\n",
			"a block left open":         "```json\n" + settings,
		} {
			if len(pageMisses(pp.profile, slices.Concat(pp.raw, []byte("\n"+added)))) == 0 {
				t.Errorf("%s: %s is not reported", pp.path, name)
			}
		}
	}
}

func recommand(handler map[string]any, was, now string) {
	command, _ := handler["command"].(string)
	handler["command"] = strings.Replace(command, was, now, 1)
}

// pageTools reads the page's one tools table, one tool per entry, and refuses
// a line it cannot read rather than leaving it unjudged.
func pageTools(page []byte) ([]suiteTool, error) {
	_, table, err := pageFences(page)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(table.text)), "\n")
	if lines[0] != "tools:" {
		return nil, fmt.Errorf("a tools table that opens with %q", lines[0])
	}
	var tools []suiteTool
	for _, line := range lines[1:] {
		m := toolKey.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("a line of the tools table that is not one key: %q", line)
		}
		if m[1] != "" {
			tools = append(tools, suiteTool{})
		}
		if len(tools) == 0 {
			return nil, fmt.Errorf("a key before the first tool: %q", line)
		}
		tool := &tools[len(tools)-1]
		field := map[string]*string{"name": &tool.Name, "effect": &tool.Effect, "resource_type": &tool.ResourceType, "resource_from": &tool.ResourceFrom}[m[2]]
		switch {
		case field != nil && *field != "":
			return nil, fmt.Errorf("a key given twice: %q", line)
		case field != nil:
			*field = m[3]
		case m[2] != "provider":
			return nil, fmt.Errorf("a key no tool of the cases has: %q", line)
		}
	}
	return tools, nil
}

// uncasedTools are the tools a page declares that no fixture calls.
var uncasedTools = []string{"Agent", "ToolSearch"}

// undeclaredTools are the tools of the cases a page's table, an example,
// leaves out.
var undeclaredTools = []string{"Edit", "AskUserQuestion"}

// toolMisses returns every tool the page's table declares otherwise than the
// cases that ran with it, every one that no case ran with, and every one of
// the cases it leaves out: a plane denies the calls of a tool it lacks.
func toolMisses(cased []suiteTool, page []byte) []string {
	declared, err := pageTools(page)
	if err != nil {
		return []string{err.Error()}
	}
	var miss []string
	compared := 0
	for _, tool := range declared {
		if slices.Contains(uncasedTools, tool.Name) {
			continue
		}
		at := slices.IndexFunc(cased, func(c suiteTool) bool { return c.Name == tool.Name })
		if at < 0 {
			miss = append(miss, fmt.Sprintf("declares %q, which no case runs with", tool.Name))
			continue
		}
		compared++
		check(&miss, tool != cased[at], "declares %+v, its cases run with %+v", tool, cased[at])
	}
	for _, c := range cased {
		listed := slices.ContainsFunc(declared, func(tool suiteTool) bool { return tool.Name == c.Name })
		check(&miss, !listed && !slices.Contains(undeclaredTools, c.Name), "does not declare %q, which its cases run with", c.Name)
	}
	check(&miss, compared == 0, "declares no tool of the cases")
	return miss
}

// A class the page gives a tool decides which rules see it, so a reader who
// copies the table must get the one the cases ran with.
func TestEachBuiltInProfilesPageDeclaresItsToolsAsItsCasesDo(t *testing.T) {
	cased := map[string][]suiteTool{}
	for _, s := range suites(t) {
		cased[s.profile.ID] = s.Tools
	}
	for _, pp := range profilePages(t) {
		tools := cased[pp.profile.ID]
		for _, m := range toolMisses(tools, pp.raw) {
			t.Errorf("%s: %s", pp.path, m)
		}
		_, f, err := pageFences(pp.raw)
		if err != nil {
			t.Fatalf("%s: %v", pp.path, err)
		}
		table := pp.raw[f.start:f.end]
		for _, plant := range []struct{ was, now string }{
			{"effect: EXECUTE", "effect: WRITE"},
			{"resource_type: command", "resource_type: file"},
			{"name: Bash", "name: Shell"},
			{"effect: EXECUTE", "effect:"},
			{"effect: EXECUTE", "effect: EXECUTE\n    effect: EXECUTE"},
		} {
			planted := bytes.Replace(table, []byte(plant.was), []byte(plant.now), 1)
			if bytes.Equal(planted, table) || len(toolMisses(tools, bytes.Replace(pp.raw, table, planted, 1))) == 0 {
				t.Errorf("%s: %q for %q is not reported", pp.path, plant.now, plant.was)
			}
		}
		removed := 0
		for _, entry := range toolEntry.FindAllSubmatch(table, -1) {
			if slices.Contains(uncasedTools, string(entry[1])) {
				continue
			}
			removed++
			if len(toolMisses(tools, bytes.Replace(pp.raw, entry[0], nil, 1))) == 0 {
				t.Errorf("%s: a table without %s is not reported", pp.path, entry[1])
			}
		}
		if removed == 0 {
			t.Errorf("%s: no entry of the tools table was left out", pp.path)
		}
	}
}

// versionMisses returns every way the page names another first version of the
// fail-closed setting than p does: in the table that states it, and wherever
// the text says from which version the runtime has it. One release's source
// shows neither the version a setting began in nor what an older one did.
func versionMisses(p *hookbridge.Profile, page []byte) []string {
	name, claim := regexp.QuoteMeta(p.Claims.Runtime.Name), p.Claims.FailClosed
	var miss []string
	row := regexp.MustCompile("(?m)^\\| Fail-closed setting \\| `" + regexp.QuoteMeta(claim.Setting) + "`, from " + name + ` (\d+\.\d+\.\d+)[ |]`)
	check(&miss, len(row.FindAll(page, -1)) != 1, "no one row states the fail-closed setting and its first version")
	said := regexp.MustCompile(`(?:from ` + name + `|` + name + ` older than) (\d+\.\d+\.\d+)|` + name + ` (\d+\.\d+\.\d+) or later`)
	for _, m := range said.FindAllSubmatch(page, -1) {
		version := string(m[1]) + string(m[2])
		check(&miss, version != claim.MinVersion, "%q, and the profile's first version is %q", m[0], claim.MinVersion)
	}
	mark := sourceMark.FindSubmatch(page)
	check(&miss, mark == nil && len(claim.BackedBy) == 0, "no case backs the first version, and no source mark says how it was read")
	if mark != nil {
		check(&miss, !bytes.Contains(mark[1], []byte(claim.MinVersion)), "the source mark does not say how the first version was read: %q", mark[1])
	}
	older := regexp.MustCompile(`(?m)^\| ` + name + ` older than .*\*\(source\)\*`)
	check(&miss, older.Match(page), "what an older release does is marked as read in a source")
	return miss
}

func TestEachBuiltInProfilesPageNamesItsFirstVersion(t *testing.T) {
	for _, pp := range profilePages(t) {
		for _, m := range versionMisses(pp.profile, pp.raw) {
			t.Errorf("%s: %s", pp.path, m)
		}
		other := *pp.profile
		other.Claims.FailClosed.MinVersion = "0.0.1"
		if len(versionMisses(&other, pp.raw)) == 0 {
			t.Errorf("%s: a profile with another first version is not reported", pp.path)
		}
		if len(versionMisses(pp.profile, bytes.ReplaceAll(pp.raw, []byte("| Fail-closed setting |"), []byte("| Setting |")))) == 0 {
			t.Errorf("%s: a page with no row for the setting is not reported", pp.path)
		}
		marked := slices.Concat(pp.raw, []byte("\n| "+pp.profile.Claims.Runtime.Name+" older than "+pp.profile.Claims.FailClosed.MinVersion+" | **runs** *(source)* |\n"))
		if len(versionMisses(pp.profile, marked)) == 0 {
			t.Errorf("%s: an older release marked as read in a source is not reported", pp.path)
		}
		unbacked := *pp.profile
		unbacked.Claims.FailClosed.BackedBy = nil
		if len(versionMisses(&unbacked, sourceMark.ReplaceAll(pp.raw, []byte("- *(source)*, its source at a tag;")))) == 0 {
			t.Errorf("%s: a first version no case backs, with no word of how it was read, is not reported", pp.path)
		}
	}
}
