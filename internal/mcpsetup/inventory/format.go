package inventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// Kind is the format an inventory names.
const Kind = "mcp-setup-inventory/v1alpha1"

// The bounds of an inventory.
const (
	MaxBytes       = 1 << 20
	MaxProjects    = 16
	MaxFileServers = 256
	MaxPathBytes   = 4096
	// MaxLeftovers bounds the leftovers named in one directory.
	MaxLeftovers   = 16
	maxDetailBytes = 256
)

// Inventory is what Discover found. Its paths, and the names in it, come from
// the file system and from other programs' files: a caller that prints one to
// a terminal passes it through keytext.Printable.
type Inventory struct {
	Kind string `json:"kind"`
	// System is the operating system whose paths were looked at, as
	// runtime.GOOS names it.
	System string `json:"system"`
	// Home is the home directory looked in, with every link in it resolved. It
	// is empty when none was given.
	Home string `json:"home,omitempty"`
	// Projects are the project roots looked in, resolved as Home is.
	Projects []string `json:"projects,omitempty"`
	// Files is every file the table has for the roots given, found or not.
	Files []File `json:"files"`
	// Leftovers is the temporary files that stand in the projects' directories,
	// where an exchange of a project's file that was cut short leaves one.
	Leftovers []string `json:"leftovers,omitempty"`
	Gaps      []Gap    `json:"gaps"`

	moreLeftovers int
}

// MoreLeftovers counts the leftovers Discover found past those it names. The
// format has no member for it, so an inventory that was read has none.
func (inv Inventory) MoreLeftovers() int { return inv.moreLeftovers }

// State is what became of a file.
type State string

// The states.
const (
	StateRead    State = "read"
	StateAbsent  State = "absent"
	StateRefused State = "refused"
)

// Owner is whose file it is.
type Owner string

// The owners. A platform that names none is unknown.
const (
	OwnerSelf    Owner = "self"
	OwnerAnother Owner = "another"
	OwnerUnknown Owner = "unknown"
)

// File is one file of the table and what was found in it.
type File struct {
	FileKind clients.Kind `json:"file_kind"`
	Path     string       `json:"path"`
	// Project is the root the file belongs to, and empty for a file in the
	// home directory.
	Project string `json:"project,omitempty"`
	State   State  `json:"state"`
	// Refusal is why a refused file was not read, and Detail the parser's own
	// words where it has some: a place in the file, and never its text.
	Refusal Refusal `json:"refusal,omitempty"`
	Detail  string  `json:"detail,omitempty"`
	// Mode is a regular file's permission bits in octal, and empty where the
	// platform keeps none. An access control list is not looked at.
	Mode  string `json:"mode,omitempty"`
	Owner Owner  `json:"owner,omitempty"`
	// Servers is present, and possibly empty, exactly when the file was read.
	Servers []Server `json:"servers,omitzero"`
	// OtherProjects counts the projects the file names that were not asked
	// about, and OtherSpellings those that may be one that was, under another
	// spelling of its path: their servers are not listed. UnjudgedProjects
	// counts the names of which neither is known: one that is no absolute path
	// here, or one this account cannot look at.
	OtherProjects    int `json:"other_projects,omitempty"`
	OtherSpellings   int `json:"other_spellings,omitempty"`
	UnjudgedProjects int `json:"unjudged_projects,omitempty"`
}

// Scope is where a server applies.
type Scope string

// The scopes. A local server is one project's, kept in a home directory.
const (
	ScopeProject Scope = "project"
	ScopeUser    Scope = "user"
	ScopeLocal   Scope = "local"
)

// Server is one server entry.
type Server struct {
	Scope Scope `json:"scope"`
	// Project is the root a local server applies to, and empty for others.
	Project string `json:"project,omitempty"`
	// Refused is an entry that is not a server entry, of which at most the name
	// is listed.
	Refused bool `json:"refused,omitempty"`
	Entry
}

// Entry is mcpsetup.Redacted as the format spells it.
type Entry struct {
	Name             string             `json:"name,omitempty"`
	Transport        mcpsetup.Transport `json:"transport"`
	Command          string             `json:"command,omitempty"`
	CommandWithheld  bool               `json:"command_withheld,omitempty"`
	Arguments        int                `json:"arguments,omitempty"`
	Endpoint         string             `json:"endpoint,omitempty"`
	EndpointWithheld bool               `json:"endpoint_withheld,omitempty"`
	Variables        []string           `json:"variables,omitempty"`
	Headers          []string           `json:"headers,omitempty"`
	NamesWithheld    int                `json:"names_withheld,omitempty"`
	OtherMembers     int                `json:"other_members,omitempty"`
}

// GapCode is something an inventory does not show.
type GapCode string

// The gaps. The first two stand in every inventory.
const (
	// GapOtherClients is that a client outside the table was not looked for.
	GapOtherClients GapCode = "other-clients"
	// GapServersElsewhere is that a client also takes servers from places that
	// are none of its files here, such as a plugin, an extension, an account, a
	// command line or an administrator, who may also replace what is here.
	GapServersElsewhere GapCode = "servers-elsewhere"
	// GapNoProject and GapNoHome are a root that was not given, so none of its
	// files was looked for.
	GapNoProject GapCode = "no-project"
	GapNoHome    GapCode = "no-home"
	// GapNoPath is a file the table has no path for on this system.
	GapNoPath GapCode = "no-path-on-this-system"
	// GapMaybeMoved is a file the client may keep in another directory: the
	// variable that moves it is set, or the environment was not given.
	GapMaybeMoved GapCode = "maybe-moved"
)

// Gap is one of them, and the file it is about when it is about one.
type Gap struct {
	Code     GapCode      `json:"code"`
	FileKind clients.Kind `json:"file_kind,omitempty"`
}

// Encode is the inventory as a document Read reads, refused when it is over
// MaxBytes or is not one Discover makes.
func Encode(inv Inventory) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(inv); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if out.Len() > MaxBytes {
		return nil, fmt.Errorf("%w: over %d bytes", ErrTooLarge, MaxBytes)
	}
	if err := inv.check(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Read reads one inventory and refuses any that Encode would not write: a
// member it does not have, one named twice or in another case, one of another
// kind, a file or a gap missing, or a name an entry's redaction withholds.
func Read(raw []byte) (Inventory, error) {
	if len(raw) > MaxBytes {
		return Inventory{}, fmt.Errorf("%w: over %d bytes", ErrTooLarge, MaxBytes)
	}
	if _, err := mcpsetup.ParseDocument(raw, MaxBytes); err != nil {
		return Inventory{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := checkKind(raw); err != nil {
		return Inventory{}, err
	}
	var inv Inventory
	if err := json.Unmarshal(raw, &inv); err != nil {
		return Inventory{}, malformed("a value of another kind than its member takes")
	}
	if same, err := saysAll(raw, inv); err != nil || !same {
		return Inventory{}, malformed("a member the format does not have, or one missing, in another case or with no value")
	}
	if err := inv.check(); err != nil {
		return Inventory{}, err
	}
	return inv, nil
}

// checkKind refuses a document of another kind, naming the kind when it is
// spelled as one.
func checkKind(raw []byte) error {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(raw, &head); err != nil {
		return malformed("not an object")
	}
	var kind string
	if json.Unmarshal(head["kind"], &kind) != nil || kind == "" {
		return malformed("no kind")
	}
	switch {
	case kind == Kind:
		return nil
	case len(kind) > 64 || !only(kind, "abcdefghijklmnopqrstuvwxyz0123456789-/."):
		return ErrKind
	}
	return fmt.Errorf("%w: it is %s", ErrKind, kind)
}

// saysAll reports whether raw holds the members inv is written with and no
// other. The decoder alone passes over a member it does not know and takes a
// name in another case, null for any value and an absent member for an empty
// one.
func saysAll(raw []byte, inv Inventory) (bool, error) {
	written, err := json.Marshal(inv)
	if err != nil {
		return false, err
	}
	var given, own any
	if err := errors.Join(json.Unmarshal(raw, &given), json.Unmarshal(written, &own)); err != nil {
		return false, err
	}
	return reflect.DeepEqual(given, own), nil
}

// String is the entry on one line, in the words mcpsetup.Redacted has for it.
func (s Server) String() string {
	line := mcpsetup.Redacted(s.Entry).String()
	if s.Refused {
		name, _, _ := strings.Cut(line, ": ")
		return name + ": not a server entry"
	}
	return line
}
