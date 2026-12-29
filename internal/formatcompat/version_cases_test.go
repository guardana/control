package formatcompat

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/canon"
)

// majorJudge judges the members of one planted file.
type majorJudge func(m map[string]any) error

// errUnread is the planted readers' refusal of a version alone.
var errUnread = errors.New("planted: a version that is not read")

// readsVersions names the version of a file of none of versions before it
// judges a member.
func readsVersions(versions ...string) majorJudge {
	return func(m map[string]any) error {
		if v, _ := m["v"].(string); !slices.Contains(versions, v) {
			return fmt.Errorf("%w: %q", errUnread, v)
		}
		return knownMembers(m)
	}
}

// knownMembers refuses, naming it, a member a planted file does not have,
// and passes over the version and what name holds.
func knownMembers(m map[string]any) error {
	for name := range m {
		if name != "v" && name != "name" {
			return fmt.Errorf("planted: unknown member %q", name)
		}
	}
	return nil
}

func readsAnything(map[string]any) error { return nil }

// after is readsVersions of "1.0" behind a judge that comes first.
func after(first majorJudge) majorJudge {
	return func(m map[string]any) error {
		if err := first(m); err != nil {
			return err
		}
		return readsVersions("1.0")(m)
	}
}

// judged reads the planted file at path, a signed one's payload in place of
// it.
func judged(judge majorJudge) func(string) error {
	return func(path string) error {
		b, err := os.ReadFile(path) //nolint:gosec // G304: a file the test planted
		if err != nil {
			return err
		}
		var env struct{ Payload []byte }
		if json.Unmarshal(b, &env) == nil && env.Payload != nil {
			if c, err := canon.CanonicalizeJSON(env.Payload); err != nil || string(c) != string(env.Payload) {
				return errors.New("planted: the payload is not in its canonical form")
			}
			b = env.Payload
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return errors.New("planted: malformed")
		}
		return judge(m)
	}
}

// inDir reads a planted directory's files, each by the judge of its name.
func inDir(judges map[string]majorJudge) func(string) error {
	return func(dir string) error {
		for _, name := range []string{"marker.json", "log.jsonl"} {
			if judge, ok := judges[name]; ok {
				if err := judged(judge)(filepath.Join(dir, name)); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func signedText(payload string) string {
	return `{"payloadType":"planted","payload":"` + base64.StdEncoding.EncodeToString([]byte(payload)) + `","signatures":[]}`
}

// The four plantings of a file whose one member beside its version is name.
const (
	wasAdded    = ", a member added: "
	wasDropped  = `, "name" dropped: `
	wasRetyped  = `, "name" retyped: `
	wasRevalued = `, "name" of another value: `
)

// everyPlanting is the problem of each planting in at's files, given the
// answer to a member added and the one to a change of name.
func everyPlanting(at, added, changed string) []string {
	return []string{at + wasAdded + added, at + wasDropped + changed, at + wasRetyped + changed, at + wasRevalued + changed}
}

// Each way a format may carry its version is one the check can ask of: the
// reader that names the version passes, and each that hides it is reported
// by the fixture, what was planted and what it answered.
func TestTheOtherMajorCheckReportsAReaderThatHidesTheVersion(t *testing.T) {
	const (
		minor, number = `{"name":"a","v":"1.0"}`, `{"name":"a","v":"5"}`
		minorAt       = "read-1.0.json: its .json files of another major"
		numberAt      = "read-5.json: its .json files of another major"
		unknown       = `refused by planted: unknown member "added_by_another_major", which is not "planted: a version that is not read"`
	)
	one := func(name, text string) map[string]string { return map[string]string{name: text} }
	dir := func(lock string) map[string]string {
		return map[string]string{"read-1.0/marker.json": minor, "read-1.0/log.jsonl": minor, "read-1.0/dir.lock": lock}
	}
	plain := versionRule{member: "v", refusal: errUnread}
	locked := versionRule{member: "v", refusal: errUnread, noVersion: map[string]string{"dir.lock": "nothing is written in it"}}
	named := func(members map[string]string) versionRule {
		return versionRule{member: "v", refusal: errUnread, identity: members}
	}
	text := versionRule{member: "v", says: "version 9.3 is not read"}
	says := func(form string) func(string) error {
		return judged(func(m map[string]any) error {
			if v, _ := m["v"].(string); v != "1.0" {
				return fmt.Errorf(form, v)
			}
			return nil
		})
	}
	both := inDir(map[string]majorJudge{"marker.json": readsVersions("1.0"), "log.jsonl": readsVersions("1.0")})
	for _, c := range []struct {
		name  string
		files map[string]string
		rule  versionRule
		read  func(string) error
		// want is one problem per element, in order, each holding its text.
		want []string
	}{
		{"MAJOR.MINOR, the version named", one("read-1.0.json", minor), plain, judged(readsVersions("1.0")), nil},
		{"MAJOR.MINOR, the member named", one("read-1.0.json", minor), plain, judged(knownMembers), everyPlanting(minorAt, unknown, "read")},
		{"MAJOR.MINOR, read", one("read-1.0.json", minor), plain, judged(readsAnything), everyPlanting(minorAt, "read", "read")},
		{"a dropped member judged first", one("read-1.0.json", minor), plain, judged(after(func(m map[string]any) error {
			if _, ok := m["name"]; !ok {
				return errors.New("planted: no name")
			}
			return nil
		})), []string{minorAt + wasDropped + "refused by planted: no name, which is not"}},
		{"a retyped member judged first", one("read-1.0.json", minor), plain, judged(after(func(m map[string]any) error {
			if _, ok := m["name"].(map[string]any); ok {
				return errors.New("planted: name is an object")
			}
			return nil
		})), []string{minorAt + wasRetyped + "refused by planted: name is an object, which is not"}},
		{"a member that names the format, judged first", one("read-1.0.json", minor), named(map[string]string{"name": "it names the format"}),
			judged(after(func(m map[string]any) error {
				if m["name"] != "a" {
					return errors.New("planted: another format")
				}
				return nil
			})), nil},
		{"a member said to name the format, for no reason", one("read-1.0.json", minor), named(map[string]string{"name": " "}), judged(readsVersions("1.0")),
			[]string{`"name" is said to name the format, and no reason is given`}},
		{"a member no fixture holds said to name the format", one("read-1.0.json", minor), named(map[string]string{"kind": "it names the format"}),
			judged(readsVersions("1.0")), []string{`"kind" is said to name the format, and no read- fixture holds it`}},
		{"the version's refusal beside the added member", one("read-1.0.json", minor), plain, judged(func(m map[string]any) error {
			return errors.Join(fmt.Errorf("%w: %q", errUnread, m["v"]), knownMembers(m))
		}), []string{minorAt + wasAdded + "refused by planted: a version that is not read: \"9.3\"\nplanted: unknown member \"added_by_another_major\", which names the member it added"}},
		{"another refusal that quotes the version", one("read-1.0.json", minor), plain, says("planted: malformed at %q"),
			everyPlanting(minorAt, "refused by planted: malformed", "refused by planted: malformed")},
		{"the refusal's text, where the reader keeps no error of its own", one("read-1.0.json", minor), text, says("planted: version %s is not read"), nil},
		{"the version in another text, where the reader keeps no error of its own", one("read-1.0.json", minor), text, says("planted: malformed at %s"),
			everyPlanting(minorAt, "refused by planted: malformed", "refused by planted: malformed")},
		{"a rule that knows no refusal", one("read-1.0.json", minor), versionRule{member: "v"}, judged(readsVersions("1.0")),
			[]string{"the rule needs the readers' refusal"}},
		{"a rule that knows its refusal twice", one("read-1.0.json", minor), versionRule{member: "v", refusal: errUnread, says: "x"}, judged(readsVersions("1.0")),
			[]string{"the rule needs the readers' refusal"}},
		{"a whole number, the version named", one("read-5.json", number), plain, judged(readsVersions("5")), nil},
		{"a whole number, the member named", one("read-5.json", number), plain, judged(knownMembers), everyPlanting(numberAt, unknown, "read")},
		{"a whole number, only another spelling refused", one("read-5.json", number), plain, judged(func(m map[string]any) error {
			if v, _ := m["v"].(string); strings.Contains(v, ".") {
				return fmt.Errorf("%w: %q", errUnread, v)
			}
			return nil
		}), everyPlanting(numberAt, "read", "read")},
		{"a whole number that is a size", one("read-5.json", number), plain, judged(func(m map[string]any) error {
			if m["v"] != "5" {
				return errors.New("planted: malformed, in a file of 93 bytes")
			}
			return nil
		}), everyPlanting(numberAt, "refused by planted: malformed", "refused by planted: malformed")},
		{"a whole number that is a size, beside the version's refusal", one("read-5.json", number), plain, judged(func(m map[string]any) error {
			if m["v"] != "5" {
				return fmt.Errorf("%w, in a file of 93 bytes", errUnread)
			}
			return nil
		}), everyPlanting(numberAt, "refused by planted: a version", "refused by planted: a version")},
		{"a signed payload, the version named", one("read-5.json", signedText(number)), plain, judged(readsVersions("5")), nil},
		{"a signed payload, the member named", one("read-5.json", signedText(number)), plain, judged(knownMembers), everyPlanting(numberAt, unknown, "read")},
		{"a signed payload, read", one("read-5.json", signedText(number)), plain, judged(readsAnything), everyPlanting(numberAt, "read", "read")},
		{"a signed payload with no version", one("read-5.json", signedText(`{"name":"a"}`)), plain, judged(readsVersions("5")),
			[]string{`read-5.json: read-5.json: no object holds a version under "v"`}},
		{"an empty file said to carry none", dir(""), locked, both, nil},
		{"an empty file nothing is said of", dir(""), plain, both, []string{`read-1.0: dir.lock: no object holds a version under "v"`}},
		{"a versioned file said to carry none", dir(minor), locked, both,
			[]string{"read-1.0: dir.lock is said to carry no version, and holds 22 bytes"}},
		{"another member's version said to be none", dir(`{"schema":"1.0"}`), locked, both,
			[]string{"read-1.0: dir.lock is said to carry no version, and holds 16 bytes"}},
		{"an empty file for no reason", dir(""), versionRule{member: "v", refusal: errUnread, noVersion: map[string]string{"dir.lock": " "}}, both,
			[]string{"dir.lock is said to carry no version, and no reason is given"}},
		{"a file no fixture holds", dir(""),
			versionRule{member: "v", refusal: errUnread, noVersion: map[string]string{"dir.lock": "empty", "gone.lock": "empty"}}, both,
			[]string{"gone.lock is said to carry no version, and no read- fixture holds it"}},
		{"every file said to carry none", one("read-1.0/dir.lock", ""), locked, both, []string{"no read- fixture was changed"}},
		{"one kind of file read whatever its version", dir(""), locked,
			inDir(map[string]majorJudge{"marker.json": readsVersions("1.0"), "log.jsonl": readsAnything}),
			everyPlanting("read-1.0: its .jsonl files of another major", "read", "read")},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := otherMajorProblems(plantedDir(t, c.files), c.rule, c.read)
			if len(got) != len(c.want) {
				t.Fatalf("reported %q, want %q", got, c.want)
			}
			for i, want := range c.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("reported %q, want %q", got[i], want)
				}
			}
		})
	}
}

// A reader that judges what a member holds before the version is reported for
// each JSON type a member may keep, by the planting of another value alone.
func TestTheOtherMajorCheckReportsAReaderThatJudgesAValueFirst(t *testing.T) {
	for held, unknown := range map[string]func(any) bool{
		`"a"`:     func(v any) bool { s, ok := v.(string); return ok && s != "a" },
		`3`:       func(v any) bool { n, ok := v.(float64); return ok && n < 0 },
		`true`:    func(v any) bool { b, ok := v.(bool); return ok && !b },
		`false`:   func(v any) bool { b, ok := v.(bool); return ok && b },
		`[]`:      func(v any) bool { l, ok := v.([]any); return ok && len(l) > 0 },
		`["a"]`:   func(v any) bool { l, ok := v.([]any); return ok && !slices.Contains(l, any("a")) },
		`{"a":1}`: func(v any) bool { m, ok := v.(map[string]any); return ok && m["a"] == nil },
	} {
		t.Run(held, func(t *testing.T) {
			dir := plantedDir(t, map[string]string{"read-1.0.json": `{"name":` + held + `,"v":"1.0"}`})
			got := otherMajorProblems(dir, versionRule{member: "v", refusal: errUnread}, judged(after(func(m map[string]any) error {
				if unknown(m["name"]) {
					return errors.New("planted: a value of name")
				}
				return nil
			})))
			want := "read-1.0.json: its .json files of another major" + wasRevalued + "refused by planted: a value of name, which is not"
			if len(got) != 1 || !strings.Contains(got[0], want) {
				t.Errorf("reported %q, want %q alone", got, want)
			}
		})
	}
}

// plantedDir is a directory holding files, by their slash-separated paths.
func plantedDir(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
