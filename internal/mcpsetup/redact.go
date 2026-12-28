package mcpsetup

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/netname"
)

// Transport is how an entry says its server is reached.
type Transport string

// The transports. An entry's type is repeated only when it is one of these
// and agrees with the entry's other members.
const (
	// TransportStdio is a server the client starts as a command.
	TransportStdio Transport = "stdio"
	// TransportHTTP, TransportStreamable and TransportSSE are a server reached
	// at a URL, as the entry's type spells it.
	TransportHTTP       Transport = "http"
	TransportStreamable Transport = "streamable-http"
	TransportSSE        Transport = "sse"
	// TransportUnstated is a URL with no type, which clients read differently.
	TransportUnstated Transport = "unstated"
	// TransportUnknown is an entry with both a command and a URL or neither, or
	// with a type that is none of these or does not fit them.
	TransportUnknown Transport = "unknown"
)

// The bounds on what Redact repeats, past which a name is withheld.
const (
	maxCommandBytes = 64
	maxNameBytes    = 128
)

// Redacted is a server entry as it may be printed. It holds no argument, no
// value, no path, query or user information of a URL, and no name that is not
// plainly one; what is left out is counted or marked.
type Redacted struct {
	// Name is the server's name, and empty when it is withheld.
	Name      string
	Transport Transport
	// Command is the last element of the command's path. A command that is more
	// than a path is withheld whole.
	Command         string
	CommandWithheld bool
	// Arguments is how many arguments the entry gives.
	Arguments int
	// Endpoint is the URL's scheme, host and port.
	Endpoint         string
	EndpointWithheld bool
	// Variables and Headers are the names the entry sets, in its order.
	Variables []string
	Headers   []string
	// NamesWithheld counts the server's name, variables and headers left out.
	NamesWithheld int
	// OtherMembers counts the entry's members this package does not know.
	OtherMembers int
}

// Redact reads one server entry and keeps what may be printed. An entry that
// is not an object, or that gives a known member a value of another kind, is
// refused, and the refusal repeats nothing of it.
func Redact(s Server) (Redacted, error) {
	doc, err := ParseDocument(s.Value, MaxHomeFileBytes)
	if err != nil {
		return Redacted{}, fmt.Errorf("%w: %w", ErrEntry, err)
	}
	list, err := members(doc.raw, 0, len(doc.raw))
	if err != nil {
		return Redacted{}, fmt.Errorf("%w: %w", ErrEntry, err)
	}
	e := entry{values: map[string][]byte{}}
	for _, m := range list {
		e.values[m.name] = doc.raw[m.start:m.end]
	}
	r := e.redact(s.Name)
	if e.wrong != "" {
		return Redacted{}, fmt.Errorf("%w: its %s is not of the kind it takes", ErrEntry, e.wrong)
	}
	return r, nil
}

// entry is a server entry's members, and the first known one of another kind
// than it takes.
type entry struct {
	values map[string][]byte
	wrong  string
}

func (e *entry) redact(name string) Redacted {
	var r Redacted
	kind, typed := take[string](e, "type", '"')
	command, starts := take[string](e, "command", '"')
	address, remote := take[string](e, "url", '"')
	arguments, _ := take[[]json.RawMessage](e, "args", '[')

	r.Transport = transport(kind, typed, starts, remote)
	if starts {
		r.Command = commandName(command)
		r.CommandWithheld = r.Command == ""
	}
	if remote {
		r.Endpoint = endpoint(address)
		r.EndpointWithheld = r.Endpoint == ""
	}
	r.Arguments = len(arguments)
	r.Variables = r.keep(e.names("env"), isVariable)
	r.Headers = r.keep(e.names("headers"), isHeader)
	if kept := r.keep([]string{name}, isServerName); len(kept) == 1 {
		r.Name = kept[0]
	}
	r.OtherMembers = len(e.values)
	return r
}

// take removes the named member from e and decodes it. opens is the byte the
// kind it takes begins with: the decoder alone would read null as empty.
func take[T any](e *entry, name string, opens byte) (T, bool) {
	var v T
	raw, found := e.values[name]
	if !found {
		return v, false
	}
	delete(e.values, name)
	if (raw[0] != opens || json.Unmarshal(raw, &v) != nil) && e.wrong == "" {
		e.wrong = name
	}
	return v, true
}

// names removes the named member, an object, from e and lists its members.
func (e *entry) names(name string) []string {
	raw, found := e.values[name]
	if !found {
		return nil
	}
	delete(e.values, name)
	list, err := members(raw, 0, len(raw))
	if err != nil && e.wrong == "" {
		e.wrong = name
	}
	var out []string
	for _, m := range list {
		out = append(out, m.name)
	}
	return out
}

// keep is the names that are plainly names, and counts the rest.
func (r *Redacted) keep(names []string, plain func(string) bool) []string {
	var kept []string
	for _, n := range names {
		if n == "" || len(n) > maxNameBytes || !plain(n) || keytext.Holds(n) {
			r.NamesWithheld++
			continue
		}
		kept = append(kept, n)
	}
	return kept
}

func transport(kind string, typed, starts, remote bool) Transport {
	t := Transport(kind)
	switch {
	case starts == remote:
		return TransportUnknown
	case starts && (!typed || t == TransportStdio):
		return TransportStdio
	case remote && !typed:
		return TransportUnstated
	case remote && (t == TransportHTTP || t == TransportStreamable || t == TransportSSE):
		return t
	}
	return TransportUnknown
}

// commandName is the last element of a command that is one path and nothing
// more, and empty for any other: the last element of a command line, an
// assignment or a URL may be a credential.
func commandName(command string) string {
	path := command
	if len(path) > 1 && isLetter(rune(path[0])) && path[1] == ':' {
		path = path[2:]
	}
	if !only(path, `._+-@~/\`) {
		return ""
	}
	base := path[strings.LastIndexAny(path, `/\`)+1:]
	if len(base) > maxCommandBytes || !only(base, "._+-") || keytext.Holds(base) {
		return ""
	}
	return base
}

// endpoint is the scheme, host and port of a URL a client connects to, and
// empty for text that is not plainly one.
func endpoint(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || keytext.Holds(u.Host) {
		return ""
	}
	host, port, ok := netname.Authority(u.Host)
	if !ok {
		return ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != 0 {
		return fmt.Sprintf("%s://%s:%d", u.Scheme, host, port)
	}
	return u.Scheme + "://" + host
}

func isServerName(s string) bool {
	return only(s, "._- ") && strings.TrimSpace(s) == s
}

func isVariable(s string) bool {
	return only(s, "_") && (s[0] < '0' || s[0] > '9')
}

func isHeader(s string) bool { return only(s, "-_") }

// only reports whether s is ASCII letters, digits and the bytes of others.
func only(s, others string) bool {
	for _, c := range s {
		if !isLetter(c) && (c < '0' || c > '9') && !strings.ContainsRune(others, c) {
			return false
		}
	}
	return true
}

func isLetter(c rune) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// String is r on one line.
func (r Redacted) String() string {
	name := r.Name
	if name == "" {
		name = "(name withheld)"
	}
	parts := []string{string(r.Transport)}
	parts = append(parts, shown("command", r.Command, r.CommandWithheld)...)
	if len(parts) > 1 || r.Arguments > 0 {
		parts = append(parts, counted(r.Arguments, "argument"))
	}
	parts = append(parts, shown("endpoint", r.Endpoint, r.EndpointWithheld)...)
	parts = append(parts, shown("variables", strings.Join(r.Variables, " "), false)...)
	parts = append(parts, shown("headers", strings.Join(r.Headers, " "), false)...)
	if r.NamesWithheld > 0 {
		parts = append(parts, counted(r.NamesWithheld, "name")+" withheld")
	}
	if r.OtherMembers > 0 {
		parts = append(parts, counted(r.OtherMembers, "other member"))
	}
	return name + ": " + strings.Join(parts, ", ")
}

// shown is what and its value, or that it is withheld, or nothing.
func shown(what, value string, withheld bool) []string {
	switch {
	case withheld:
		return []string{what + " withheld"}
	case value != "":
		return []string{what + " " + value}
	}
	return nil
}

func counted(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
