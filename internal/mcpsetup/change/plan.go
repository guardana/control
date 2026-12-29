package change

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// target is the one file of the clients' table a plan changes.
const target = clients.ProjectMCPJSON

// maxVariableBytes bounds the name of the token's variable.
const maxVariableBytes = 128

// Options is what Build makes a plan from.
type Options struct {
	// File is the bytes of the project's file, and Inventory what Discover
	// found with that file as it is, the project's root and the client's home
	// directory given.
	File      []byte
	Inventory inventory.Inventory
	// Project is the project's root as the inventory spells it, and Given the
	// absolute path the operator named it by. WritableBy is who may write it, as
	// ProjectWritable says, and left empty is not known.
	Project, Given string
	WritableBy     Writable
	// Server is the entry to change.
	Server string
	Plane  Plane
	// TokenVariable names the variable of the client's environment that holds
	// its token, for a plane that asks for one.
	TokenVariable string
	// AnotherServer is the operator's word that the entry and the plane's
	// upstream are one server although they are spelled apart.
	AnotherServer bool
	// Managed is whether an administrator's file rules the client's servers, as
	// ManagedFile says. Left empty, it is not known, and the plan is not applicable.
	Managed Managed
}

// Build plans the change of the one entry into the one that sends the client
// through the plane. It reads what it is handed and nothing else. An error
// repeats no argument, value or URL of the file or of the plane.
func Build(o Options) (Plan, error) {
	if err := o.Plane.facts.check(); err != nil {
		return Plan{}, fmt.Errorf("%w: %w", ErrPlane, err)
	}
	listed, err := listedIn(o.Inventory, o.Project)
	if err != nil {
		return Plan{}, err
	}
	src, err := parse(o.File)
	if err != nil {
		return Plan{}, err
	}
	old, spelled, err := entryToChange(src.servers, o.Server, listed)
	if err != nil {
		return Plan{}, err
	}
	differs, err := o.compare(src.servers, old, spelled)
	if err != nil {
		return Plan{}, err
	}
	facts := o.Plane.facts
	entry, err := routedTo(facts, o.TokenVariable)
	if err != nil {
		return Plan{}, err
	}
	after, err := src.doc.Replace(src.at, o.Server, entry.bytes())
	if err != nil {
		return Plan{}, err
	}
	p := Plan{
		Kind: Kind, FileKind: target, Path: listed.Path, Project: o.Project, Server: o.Server,
		Before: digest(o.File), After: digest(after),
		Old: old, New: entry, TokenVariable: o.TokenVariable,
		Plane: facts, Differs: differs, Managed: o.Managed, WritableBy: o.WritableBy, Inventory: o.Inventory,
	}
	if o.Given != o.Project {
		p.Given = o.Given
	}
	if p.Managed == "" {
		p.Managed = ManagedNotLookedFor
	}
	if p.WritableBy == "" {
		p.WritableBy = WritableNotJudged
	}
	p.derive()
	if err := p.check(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// compare is where the entry and the plane's upstream differ, refused unless
// the operator said they are one server. It refuses a file with an entry that
// reaches the plane already, or may.
func (o Options) compare(servers []mcpsetup.Server, old inventory.Entry, entry spelled) ([]Difference, error) {
	own := o.Plane.facts.reachedBy(entry.URL)
	switch most, by := mostReached(servers, o.Plane.facts); {
	case own == reaches:
		return nil, ErrRouted
	case most == reaches:
		return nil, ErrRoutedTwice
	case own == mayReach:
		return nil, fmt.Errorf("%w; the entry is %s", ErrMayBeRouted, old.Name)
	case most == mayReach:
		return nil, fmt.Errorf("%w; the entry is %s", ErrMayBeRoutedTwice, shownName(by))
	}
	differs := differences(old, entry, o.Plane.upstream)
	if len(differs) > 0 && !o.AnotherServer {
		err := fmt.Errorf("%w: they differ in %s", ErrAnotherServer, join(differs))
		if old.Transport == mcpsetup.TransportStdio && o.Plane.upstream.Command != "" &&
			(!filepath.IsAbs(entry.Command) || !filepath.IsAbs(o.Plane.upstream.Command)) {
			err = fmt.Errorf("%w; a command that is not an absolute path is never taken for the same one, since each side looks it up in its own place", err)
		}
		return nil, err
	}
	return differs, nil
}

// shownName is a server's name as a listing has it, or words for one that is
// withheld from it.
func shownName(name string) string {
	r, err := mcpsetup.Redact(mcpsetup.Server{Name: name, Value: []byte("{}")})
	if err != nil || r.Name == "" {
		return "one whose name is withheld"
	}
	return r.Name
}

// Result is the file after the change, for the bytes the plan was made from
// and no others, and only when the plan is applicable. It writes nothing.
func (p Plan) Result(file []byte) ([]byte, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	if !p.Applicable {
		return nil, fmt.Errorf("%w: %s", ErrNotApplicable, join(p.Shadow.Because))
	}
	if digest(file) != p.Before {
		return nil, ErrChanged
	}
	src, err := parse(file)
	if err != nil {
		return nil, err
	}
	after, err := src.doc.Replace(src.at, p.Server, p.New.bytes())
	if err != nil {
		return nil, err
	}
	if digest(after) != p.After {
		return nil, malformed("the digest of the file after the change")
	}
	return after, nil
}

// source is a project's file and the servers in it.
type source struct {
	doc     mcpsetup.Document
	at      mcpsetup.Place
	servers []mcpsetup.Server
}

func parse(file []byte) (source, error) {
	table, found := clients.Find(target)
	if !found {
		return source{}, ErrInventory
	}
	doc, err := mcpsetup.ParseDocument(file, table.MaxBytes)
	if err != nil {
		return source{}, err
	}
	servers, err := doc.Servers(table.Servers)
	return source{doc: doc, at: table.Servers, servers: servers}, err
}

// listedIn is the project's file as the inventory lists it, read.
func listedIn(inv inventory.Inventory, project string) (inventory.File, error) {
	if _, err := inventory.Encode(inv); err != nil {
		return inventory.File{}, fmt.Errorf("%w: %w", ErrInventory, err)
	}
	i := fileOf(inv, project)
	if i < 0 {
		return inventory.File{}, fmt.Errorf("%w: it was not made with this project", ErrInventory)
	}
	if f := inv.Files[i]; f.State != inventory.StateRead {
		return inventory.File{}, fmt.Errorf("%w: the file is %s", ErrInventory, strings.TrimSpace(string(f.State)+" "+string(f.Refusal)))
	}
	return inv.Files[i], nil
}

// fileOf is where the inventory lists the project's file, and -1 when it does
// not.
func fileOf(inv inventory.Inventory, project string) int {
	return slices.IndexFunc(inv.Files, func(f inventory.File) bool { return f.FileKind == target && f.Project == project })
}

// spelled is the members of an entry that say how its server is reached, as
// the file has them. They may hold credentials.
type spelled struct {
	Command string    `json:"command"`
	Args    []*string `json:"args"`
	URL     string    `json:"url"`
}

// entryToChange is the named entry, redacted and as it is spelled. It refuses
// one a new entry would lose something of, and one the inventory lists
// otherwise, which was then made from other bytes.
func entryToChange(servers []mcpsetup.Server, name string, listed inventory.File) (inventory.Entry, spelled, error) {
	i := slices.IndexFunc(servers, func(s mcpsetup.Server) bool { return s.Name == name })
	if i < 0 {
		return inventory.Entry{}, spelled{}, mcpsetup.ErrNoServer
	}
	r, err := mcpsetup.Redact(servers[i])
	if err != nil {
		return inventory.Entry{}, spelled{}, err
	}
	old := inventory.Entry(r)
	switch {
	case old.Name == "":
		return inventory.Entry{}, spelled{}, ErrServerName
	case old.OtherMembers > 0:
		return inventory.Entry{}, spelled{}, ErrMembers
	case old.Transport == mcpsetup.TransportUnknown:
		return inventory.Entry{}, spelled{}, ErrTransport
	case len(listed.Servers) != len(servers) || !lists(listed, old):
		return inventory.Entry{}, spelled{}, fmt.Errorf("%w: it lists other servers than the file holds", ErrInventory)
	}
	var s spelled
	// The members have been found to be of their kinds but for the arguments.
	if err := json.Unmarshal(servers[i].Value, &s); err != nil || slices.Contains(s.Args, nil) {
		return inventory.Entry{}, spelled{}, fmt.Errorf("%w: an argument is not a string", mcpsetup.ErrEntry)
	}
	return old, s, nil
}

// lists reports whether the inventory has the entry in the file, as it is.
func lists(f inventory.File, e inventory.Entry) bool {
	return slices.ContainsFunc(f.Servers, func(s inventory.Server) bool { return !s.Refused && reflect.DeepEqual(s.Entry, e) })
}

// differences is where the entry is not the upstream, by spelling: neither
// side is resolved, so two spellings of one server differ, and so does a
// command that is no absolute path, which each side looks up in its own place.
func differences(old inventory.Entry, entry spelled, up gatewayconfig.UpstreamConfig) []Difference {
	starts := old.Transport == mcpsetup.TransportStdio
	if starts != (up.Command != "") {
		return []Difference{DiffersTransport}
	}
	var out []Difference
	if starts {
		if !same(entry.Command, up.Command) || !filepath.IsAbs(entry.Command) {
			out = append(out, DiffersCommand)
		}
		if !slices.EqualFunc(entry.Args, up.Args, func(a *string, b string) bool { return same(*a, b) }) {
			out = append(out, DiffersArguments)
		}
		return out
	}
	if old.Transport == mcpsetup.TransportSSE {
		out = append(out, DiffersTransport)
	}
	if !same(entry.URL, up.Endpoint) {
		out = append(out, DiffersEndpoint)
	}
	return out
}

// same reports whether the client and the plane read one text the same way: a
// client replaces a variable in an entry, and a plane takes the text as it is.
func same(entry, upstream string) bool {
	return entry == upstream && !strings.Contains(entry, "${")
}

// routedTo is the entry that sends a client to the plane, with the token's
// variable where the plane asks for a token.
func routedTo(plane Facts, variable string) (Routed, error) {
	r := Routed{Type: string(mcpsetup.TransportHTTP), URL: "http://" + plane.Address + "/mcp"}
	switch {
	case !plane.asksForToken() && variable != "":
		return Routed{}, ErrVariableUnused
	case !plane.asksForToken():
		return r, nil
	case variable == "":
		return Routed{}, ErrTokenNeeded
	case !isTokenVariable(variable):
		return Routed{}, ErrTokenVariable
	}
	r.Headers = &Headers{Authorization: "Bearer ${" + variable + "}"}
	return r, nil
}

func isTokenVariable(name string) bool {
	return len(name) <= maxVariableBytes && (name[0] < '0' || name[0] > '9') &&
		only(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_")
}

// bytes is the entry as it is written to the file. Its members are strings, so
// encoding them does not fail; an entry it did fail on is empty, which no
// document takes.
func (r Routed) bytes() []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return nil
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func isDigest(s string) bool { return len(s) == 2*sha256.Size && only(s, "0123456789abcdef") }

// only reports whether s is made of set's bytes.
func only(s, set string) bool { return strings.Trim(s, set) == "" }

func join[T ~string](list []T) string {
	var words []string
	for _, w := range list {
		words = append(words, string(w))
	}
	return strings.Join(words, ", ")
}
