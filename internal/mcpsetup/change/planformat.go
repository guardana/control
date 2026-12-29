package change

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"unicode/utf8"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// Kind is the format a plan names.
const Kind = "mcp-setup-plan/v1alpha1"

// MaxBytes bounds a plan. A plan whose inventory of many projects takes it
// past that is made from an inventory of the one project.
const MaxBytes = 1 << 20

// Plan is the change of one server entry in one file. It is data: Read holds
// one to the same rules as Build, and nothing here writes a file. Its paths and
// names come from the file system and other programs' files, so a caller that
// prints one to a terminal passes it through keytext.Printable.
type Plan struct {
	Kind     string       `json:"kind"`
	FileKind clients.Kind `json:"file_kind"`
	Path     string       `json:"path"`
	Project  string       `json:"project"`
	// Given is the path the operator named the project by, where it is another
	// one: a client started there keeps its servers for the project under it.
	Given  string `json:"project_as_given,omitempty"`
	Server string `json:"server"`
	// Applicable is false whenever the shadow's state is not none.
	Applicable bool   `json:"applicable"`
	Shadow     Shadow `json:"shadow"`
	// Before is the digest of the bytes the plan was made from, and After of
	// the file once the entry is changed.
	Before string `json:"before_sha256"`
	After  string `json:"after_sha256"`
	// Old is the entry as it is, redacted, and New the one that replaces it.
	Old inventory.Entry `json:"old_entry"`
	New Routed          `json:"new_entry"`
	// TokenVariable names the variable the new entry takes the token from.
	TokenVariable string `json:"token_variable,omitempty"`
	Plane         Facts  `json:"plane"`
	// Differs is where the old entry and the plane's upstream are spelled
	// apart. A plan that has any was made on the operator's word that the two
	// are one server. What is spelled apart may be withheld from both sides.
	Differs []Difference `json:"differs,omitempty"`
	// NotPassed is the variables the old entry sets that the plane's upstream
	// is not handed.
	NotPassed []string `json:"variables_not_passed,omitempty"`
	Managed   Managed  `json:"managed_file"`
	// WritableBy is who may write the project's directory.
	WritableBy Writable `json:"project_writable_by"`
	Notes      []Note   `json:"notes"`
	// Inventory is the one the plan was made from: every other server it lists
	// stays outside the plane.
	Inventory inventory.Inventory `json:"inventory"`
}

// Routed is a server entry that sends a client to a plane.
type Routed struct {
	Type    string   `json:"type"`
	URL     string   `json:"url"`
	Headers *Headers `json:"headers,omitempty"`
}

// Headers is what the entry has the client send. The value names the token's
// variable and never holds a token.
type Headers struct {
	Authorization string `json:"Authorization"`
}

var planFormat = format{kind: Kind, maxBytes: MaxBytes, tooLarge: ErrTooLarge, otherKind: ErrKind, malformed: ErrMalformed}

// Encode is the plan as a document Read reads, refused when it is over
// MaxBytes or is not one Build makes.
func Encode(p Plan) ([]byte, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	return planFormat.write(p)
}

// Read reads one plan and refuses any that Encode would not write: a member
// it does not have, one named twice or in another case, one of another kind,
// a name or a URL the redaction withholds, and a shadow, a note or a new entry
// that does not follow from the rest. Whether its digests are those of a file
// is for Result to say.
func Read(raw []byte) (Plan, error) {
	var p Plan
	if err := planFormat.read(raw, &p); err != nil {
		return Plan{}, err
	}
	if err := p.check(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// check refuses a plan Build does not make.
func (p Plan) check() error {
	if p.Kind != Kind {
		return ErrKind
	}
	listed, err := listedIn(p.Inventory, p.Project)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := p.Plane.check(); err != nil {
		return err
	}
	old := p.Old
	if err := firstWrong([]part{
		{"a file that is not the project's", p.FileKind != target || p.Path != listed.Path},
		{"the project's path as it was given", !p.isGiven()},
		{"the old entry", old.Name == "" || old.Name != p.Server || !lists(listed, old)},
		{"an old entry no plan is made for", old.OtherMembers != 0 || old.Transport == mcpsetup.TransportUnknown},
		{"the file's digests", !isDigest(p.Before) || !isDigest(p.After) || p.Before == p.After},
		{"the plane's upstream", !p.redacted(p.Plane.Upstream)},
		{"the managed file", !slices.Contains([]Managed{ManagedAbsent, ManagedPresent, ManagedNotLookedFor}, p.Managed)},
		{"who may write the project's directory", !slices.Contains([]Writable{WritableByOwner, WritableByOthers, WritableNotJudged}, p.WritableBy)},
		{"the new entry, or the variable of its token", !p.routes()},
	}); err != nil {
		return err
	}
	if err := p.checkDiffers(); err != nil {
		return err
	}
	return firstWrong([]part{{"a shadow, a note or a variable that does not follow from the rest", !p.follows()}})
}

// isGiven reports whether the path the project was named by is one Build keeps.
func (p Plan) isGiven() bool {
	return p.Given == "" || filepath.IsAbs(p.Given) && filepath.Clean(p.Given) == p.Given && p.Given != p.Project &&
		len(p.Given) <= inventory.MaxPathBytes && utf8.ValidString(p.Given)
}

// follows reports whether what a plan derives is what it holds.
func (p Plan) follows() bool {
	derived := p
	derived.derive()
	return reflect.DeepEqual(derived, p)
}

// routes reports whether the new entry is the one that leads to the plane.
func (p Plan) routes() bool {
	entry, err := routedTo(p.Plane, p.TokenVariable)
	return err == nil && reflect.DeepEqual(entry, p.New)
}

// redacted reports whether e is an entry the redaction makes, by the rule an
// inventory holds its entries to.
func (p Plan) redacted(e inventory.Entry) bool {
	probe := p.Inventory
	probe.Files = slices.Clone(probe.Files)
	probe.Files[fileOf(probe, p.Project)].Servers = []inventory.Server{{Scope: inventory.ScopeProject, Entry: e}}
	_, err := inventory.Encode(probe)
	return err == nil
}

// checkDiffers refuses differences the two sides cannot have, and sides that
// are plainly apart where no difference is stated.
func (p Plan) checkDiffers() error {
	old, up := p.Old, p.Plane.Upstream
	starts, started := old.Transport == mcpsetup.TransportStdio, up.Transport == mcpsetup.TransportStdio
	var may, must []Difference
	when := func(d Difference, apart bool) {
		may = append(may, d)
		if apart {
			must = append(must, d)
		}
	}
	switch {
	case starts != started:
		when(DiffersTransport, true)
	case starts:
		when(DiffersCommand, old.Command != up.Command)
		when(DiffersArguments, old.Arguments != up.Arguments)
	default:
		if old.Transport == mcpsetup.TransportSSE {
			when(DiffersTransport, true)
		}
		when(DiffersEndpoint, old.Endpoint != up.Endpoint)
	}
	// Taking the stated ones out of may, in order, leaves nothing stated twice
	// or out of place.
	kept := slices.DeleteFunc(slices.Clone(may), func(d Difference) bool { return !slices.Contains(p.Differs, d) })
	missing := slices.ContainsFunc(must, func(d Difference) bool { return !slices.Contains(p.Differs, d) })
	if missing || !slices.Equal(kept, p.Differs) {
		return malformed("the differences between the old entry and the plane's upstream")
	}
	return nil
}
