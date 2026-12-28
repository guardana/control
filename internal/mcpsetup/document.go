package mcpsetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The bounds a configuration file is held to.
const (
	// MaxProjectFileBytes bounds a file that belongs to one project.
	MaxProjectFileBytes = 1 << 20
	// MaxHomeFileBytes bounds a file in a home directory, where a client may
	// keep more than its servers. No file is read past it.
	MaxHomeFileBytes = 16 << 20
	// MaxDepth bounds how many objects and arrays stand inside one another.
	MaxDepth = 64
	// MaxServers bounds the entries of one servers member.
	MaxServers = 256
	// MaxServerNameBytes bounds a server's name as decoded.
	MaxServerNameBytes = 128
)

// Document is a configuration file ParseDocument has accepted. The zero value
// is no document, and every read of it is refused.
type Document struct {
	raw      []byte
	maxBytes int
}

// Place is where a file keeps a set of servers: the member that holds them,
// and the members to go through from the top of the document to reach it.
// Names are compared as decoded, by their exact spelling.
type Place struct {
	Member string
	Under  []string
}

// Server is one entry of a servers member. Value is the entry as the file
// spells it and may hold credentials: Redact makes what may be printed.
type Server struct {
	Name  string
	Value []byte
}

// ParseDocument reads raw as one JSON object of at most maxBytes bytes, and
// refuses what two readers could read differently: a byte-order mark, bytes
// that are not UTF-8, a comment, an unpaired surrogate, a member named twice in
// one object, and anything after the document. A maxBytes over
// MaxHomeFileBytes is read as that bound. It keeps its own copy of raw.
func ParseDocument(raw []byte, maxBytes int) (Document, error) {
	maxBytes = min(maxBytes, MaxHomeFileBytes)
	if len(raw) > maxBytes {
		return Document{}, fmt.Errorf("%w: over %d bytes", ErrTooLarge, max(0, maxBytes))
	}
	raw = bytes.Clone(raw)
	if err := checkText(raw); err != nil {
		return Document{}, err
	}
	if at := skip(raw, 0, space); raw[at] != '{' {
		return Document{}, refuse(ErrNotObject, raw, at)
	}
	w := walker{raw: raw, dec: newDecoder(raw)}
	if err := w.value(); err != nil {
		return Document{}, err
	}
	return Document{raw: raw, maxBytes: maxBytes}, nil
}

// Servers is the entries at the place, in the file's order, and none when the
// file has no such member. A member on the way there that is not an object, or
// a servers member that is not one, is refused.
func (d Document) Servers(at Place) ([]Server, error) {
	entries, err := d.entries(at)
	if err != nil {
		return nil, err
	}
	var out []Server
	for _, e := range entries {
		out = append(out, Server{Name: e.name, Value: bytes.Clone(d.raw[e.start:e.end])})
	}
	return out, nil
}

// Names is the names of the members of the object reached from the top of the
// document through the members under names, in the file's order, and none when
// the file has no such object. A member on the way that is not an object is
// refused. A name is the file's own text: it may be a path or a credential.
func (d Document) Names(under ...string) ([]string, error) {
	list, err := d.object(under)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range list {
		out = append(out, m.name)
	}
	return out, nil
}

// object is the members of the object reached through names, and none when a
// member on the way is absent.
func (d Document) object(names []string) ([]member, error) {
	list, err := members(d.raw, 0, len(d.raw))
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		m, found := find(list, name)
		if !found {
			return nil, nil
		}
		if d.raw[m.start] != '{' {
			return nil, refuse(ErrNotServers, d.raw, m.start)
		}
		if list, err = members(d.raw, m.start, m.end); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// entries is the members of the servers member at the place, within bounds.
func (d Document) entries(at Place) ([]member, error) {
	list, err := d.object(append(at.Under[:len(at.Under):len(at.Under)], at.Member))
	if err != nil {
		return nil, err
	}
	if len(list) > MaxServers {
		return nil, refuse(ErrTooManyServers, d.raw, list[MaxServers].start)
	}
	for _, m := range list {
		if len(m.name) > MaxServerNameBytes {
			return nil, refuse(ErrServerName, d.raw, m.start)
		}
	}
	return list, nil
}

// member is one member of an object: its decoded name, and where its value
// begins and ends in the document.
type member struct {
	name       string
	start, end int
}

func find(list []member, name string) (member, bool) {
	for _, m := range list {
		if m.name == name {
			return m, true
		}
	}
	return member{}, false
}

// members reads the object at raw[from:to].
func members(raw []byte, from, to int) ([]member, error) {
	dec := newDecoder(raw[from:to])
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, refuse(ErrNotObject, raw, from)
	}
	var list []member
	for dec.More() {
		tok, err := dec.Token()
		name, isName := tok.(string)
		var value json.RawMessage
		if err != nil || !isName || dec.Decode(&value) != nil {
			return nil, refuse(ErrSyntax, raw, from+int(dec.InputOffset()))
		}
		end := from + int(dec.InputOffset())
		start := end - len(value)
		// The place is worked out from the decoder's offset, and a change is
		// cut at it: bytes that are not the value decoded are never cut.
		if start < from || !bytes.Equal(raw[start:end], value) {
			return nil, refuse(ErrSplice, raw, end)
		}
		list = append(list, member{name: name, start: start, end: end})
	}
	return list, nil
}

// checkText refuses raw unless it is one JSON document in plain UTF-8, at the
// first byte that is wrong.
func checkText(raw []byte) error {
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		return refuse(ErrByteOrderMark, raw, 0)
	}
	for at := 0; at < len(raw); {
		r, size := utf8.DecodeRune(raw[at:])
		if r == utf8.RuneError && size == 1 {
			return refuse(ErrNotUTF8, raw, at)
		}
		at += size
	}
	kind, at := lex(raw)
	if syntax, wrong := parse(raw); wrong < at {
		kind, at = syntax, wrong
	}
	if kind != "" {
		return refuse(kind, raw, at)
	}
	return nil
}

// lex is the first comment, unpaired surrogate or container past MaxDepth in
// raw, and past the end of raw when it has none. It follows only strings and
// brackets, so up to the first syntax error it reads raw as a parser does.
func lex(raw []byte) (Error, int) {
	depth := 0
	for at := 0; at < len(raw); at++ {
		switch raw[at] {
		case '"':
			end, lone := lexString(raw, at)
			if lone {
				return ErrSurrogate, end
			}
			at = end
		case '/':
			if at+1 < len(raw) && (raw[at+1] == '/' || raw[at+1] == '*') {
				return ErrComment, at
			}
		case '{', '[':
			if depth++; depth > MaxDepth {
				return ErrTooDeep, at
			}
		case '}', ']':
			depth--
		}
	}
	return "", len(raw) + 1
}

// lexString is where the string that opens at offset at closes, or where an
// escaped surrogate in it stands without its pair.
func lexString(raw []byte, at int) (end int, lone bool) {
	for at++; at < len(raw) && raw[at] != '"'; at++ {
		if raw[at] != '\\' {
			continue
		}
		unit, ok := escapedUnit(raw, at)
		switch {
		case !ok:
			at++
		case !utf16.IsSurrogate(unit):
			at += 5
		default:
			low, _ := escapedUnit(raw, at+6)
			if utf16.DecodeRune(unit, low) == utf8.RuneError {
				return at, true
			}
			at += 11
		}
	}
	return at, false
}

// escapedUnit is the UTF-16 code unit escaped at offset at.
func escapedUnit(raw []byte, at int) (rune, bool) {
	if at+6 > len(raw) || raw[at] != '\\' || raw[at+1] != 'u' {
		return 0, false
	}
	unit, err := strconv.ParseUint(string(raw[at+2:at+6]), 16, 16)
	return rune(unit), err == nil
}

// parse is the first place where raw is not one JSON document, and past the
// end of raw when it is one.
func parse(raw []byte) (Error, int) {
	dec := newDecoder(raw)
	var document json.RawMessage
	if err := dec.Decode(&document); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return ErrSyntax, max(0, int(syntax.Offset)-1)
		}
		return ErrSyntax, len(raw)
	}
	if at := skip(raw, int(dec.InputOffset()), space); at < len(raw) {
		return ErrTrailing, at
	}
	return "", len(raw) + 1
}

// newDecoder reads numbers as they are written: one no float64 holds is still
// a number.
func newDecoder(raw []byte) *json.Decoder {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec
}

// What stands between two tokens: white space, and inside an object or an
// array the commas and colons too.
const (
	space   = " \t\r\n"
	between = space + ",:"
)

// skip is the first offset from at on whose byte is none of set.
func skip(raw []byte, at int, set string) int {
	for at < len(raw) && strings.IndexByte(set, raw[at]) >= 0 {
		at++
	}
	return at
}

// walker reads a document token by token to refuse a member named twice.
// Its recursion is bounded because lex has refused what is nested too deep.
type walker struct {
	raw []byte
	dec *json.Decoder
}

// token is the next token and where it begins.
func (w walker) token() (json.Token, int, error) {
	at := skip(w.raw, int(w.dec.InputOffset()), between)
	tok, err := w.dec.Token()
	if err != nil {
		return nil, at, refuse(ErrSyntax, w.raw, at)
	}
	return tok, at, nil
}

func (w walker) value() error {
	tok, _, err := w.token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		return w.object()
	case json.Delim('['):
		for w.dec.More() {
			if err := w.value(); err != nil {
				return err
			}
		}
		_, _, err = w.token()
	}
	return err
}

func (w walker) object() error {
	seen := map[string]bool{}
	for w.dec.More() {
		tok, at, err := w.token()
		if err != nil {
			return err
		}
		name, isName := tok.(string)
		if !isName {
			return refuse(ErrSyntax, w.raw, at)
		}
		if seen[name] {
			return refuse(ErrRepeated, w.raw, at)
		}
		seen[name] = true
		if err := w.value(); err != nil {
			return err
		}
	}
	_, _, err := w.token()
	return err
}
