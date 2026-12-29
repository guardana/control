package formatcompat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/guardana/control/internal/canon"
)

// The version of a major no reader here reads, as a format of MAJOR.MINOR and
// one of whole numbers write it, and a member that major added.
const (
	unreadVersion = "9.3"
	unreadNumber  = "93"
	addedMember   = "added_by_another_major"
)

var writtenVersionRE = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// unreadOf is an unread version spelled as the version v is. One spelled
// otherwise would be refused as malformed, which says nothing of how its
// reader treats another major.
func unreadOf(v string) string {
	if strings.Contains(v, ".") {
		return unreadVersion
	}
	return unreadNumber
}

// planting is one thing another major did to a file's members beside its
// version.
type planting struct {
	what   string
	change func(document) document
}

// plantings is a member added and, for each of members that does not name
// the format, that member dropped, given another JSON type and given another
// value of its own type.
func plantings(members []string, rule versionRule) []planting {
	all := []planting{{"a member added", func(d document) document {
		return slices.Insert(slices.Clone(d), 0, jsonMember{addedMember, json.RawMessage("1")})
	}}}
	for _, name := range members {
		if _, kept := rule.identity[name]; kept {
			continue
		}
		all = append(all,
			planting{strconv.Quote(name) + " dropped", func(d document) document {
				return slices.DeleteFunc(slices.Clone(d), func(m jsonMember) bool { return m.name == name })
			}},
			planting{strconv.Quote(name) + " retyped", func(d document) document { return d.retyped(name) }},
			planting{strconv.Quote(name) + " of another value", func(d document) document { return d.revalued(name) }})
	}
	return all
}

// document is a JSON object's members in the order they are written.
type document []jsonMember

type jsonMember struct {
	name  string
	value json.RawMessage
}

func (d document) get(name string) json.RawMessage {
	for _, m := range d {
		if m.name == name {
			return m.value
		}
	}
	return nil
}

func (d document) with(name, value string) document {
	out := slices.Clone(d)
	for i := range out {
		if out[i].name == name {
			out[i].value = json.RawMessage(value)
		}
	}
	return out
}

// retyped is d with the member name, where it has it, an object if it was a
// string and a string otherwise.
func (d document) retyped(name string) document {
	if bytes.HasPrefix(d.get(name), []byte(`"`)) {
		return d.with(name, `{"retyped":1}`)
	}
	return d.with(name, `"retyped"`)
}

// revalued is d with the member name, where it has it, a value of its own JSON
// type that no reader knows. The string is of no enumeration and, by its
// spaces, no identifier, time, digest or path; no count or serial is below 0;
// a list or an object holds a member no format has. A boolean has only its
// other value, which a reader does know, and null has none, so it stays. A
// string that may be any text is judged by no reader.
func (d document) revalued(name string) document {
	old := string(d.get(name))
	switch {
	case old == "" || old == "null":
		return d
	case old == "true":
		return d.with(name, "false")
	case old == "false":
		return d.with(name, "true")
	case old[0] == '"':
		return d.with(name, `" of another major "`)
	case old[0] == '[':
		return d.with(name, `[{"of_another_major":-7}]`)
	case old[0] == '{':
		return d.with(name, `{"of_another_major":-7}`)
	}
	return d.with(name, "-7")
}

// version is the version d's member holds, empty where it holds none.
func (d document) version(member string) string {
	var v string
	if json.Unmarshal(d.get(member), &v) != nil || !writtenVersionRE.MatchString(v) {
		return ""
	}
	return v
}

// payload is what d signs, where d is a signed envelope.
func (d document) payload() []byte {
	var b []byte
	if json.Unmarshal(d.get("payload"), &b) != nil {
		return nil
	}
	return b
}

func (d document) text() []byte {
	var b bytes.Buffer
	for i, m := range d {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Quote(m.name) + ":")
		b.Write(m.value)
	}
	return slices.Concat([]byte("{"), b.Bytes(), []byte("}"))
}

// membersOf is raw's members, none where it is no object.
func membersOf(raw []byte) document {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var d document
	for dec.More() {
		tok, err := dec.Token()
		name, ok := tok.(string)
		var value json.RawMessage
		if err != nil || !ok || dec.Decode(&value) != nil {
			return nil
		}
		d = append(d, jsonMember{name, value})
	}
	return d
}

// firstObject is the first of the JSON values in text that is an object wanted
// takes, and where it stands.
func firstObject(text []byte, wanted func(document) bool) (d document, start, end int) {
	dec := json.NewDecoder(bytes.NewReader(text))
	for {
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return nil, 0, 0
		}
		if d := membersOf(raw); wanted(d) {
			end := int(dec.InputOffset())
			return d, end - len(raw), end
		}
	}
}

// rewritten is text with change made to its first object that holds a version
// under member, or to the one a signed envelope in text holds as its payload.
// That payload is spelled canonically, as a signer spells it. The envelope's
// own members, which are another format's, and its signature stay, so the
// signature is not the new payload's: a pass shows that the reader names the
// version before the payload's other members, and nothing of a reader that
// checks signatures. A plane's checks them after the same decoding, and
// cannot be called here: it refuses a file its own account wrote.
func rewritten(text []byte, member string, change func(document) document) ([]byte, error) {
	d, start, end := firstObject(text, func(d document) bool { return d.version(member) != "" })
	if d != nil {
		return slices.Concat(text[:start], change(d).text(), text[end:]), nil
	}
	env, start, end := firstObject(text, func(d document) bool { return d.payload() != nil })
	if env == nil {
		return nil, fmt.Errorf("no object holds a version under %q", member)
	}
	payload, err := rewritten(env.payload(), member, change)
	if err != nil {
		return nil, err
	}
	canonical, err := canon.CanonicalizeJSON(payload)
	if err != nil {
		return nil, err
	}
	env = env.with("payload", strconv.Quote(base64.StdEncoding.EncodeToString(canonical)))
	return slices.Concat(text[:start], env.text(), text[end:]), nil
}

// versionedDocument is the object of text that rewritten changes.
func versionedDocument(text []byte, member string) (document, error) {
	var found document
	_, err := rewritten(text, member, func(d document) document { found = d; return d })
	return found, err
}

func changeFile(path, member string, change func(document) document) error {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a fixture the test staged
	if err != nil {
		return err
	}
	changed, err := rewritten(b, member, change)
	if err != nil {
		return err
	}
	return os.WriteFile(path, changed, 0o600)
}
