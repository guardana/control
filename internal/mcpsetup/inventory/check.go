package inventory

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// check refuses an inventory Discover would not make of its own roots.
func (inv Inventory) check() error {
	if inv.Kind != Kind {
		return ErrKind
	}
	if inv.System == "" || len(inv.System) > 32 || !only(inv.System, "abcdefghijklmnopqrstuvwxyz0123456789") {
		return malformed("the system")
	}
	if err := inv.checkRoots(); err != nil {
		return err
	}
	if err := inv.checkFiles(); err != nil {
		return err
	}
	if err := inv.checkLeftovers(); err != nil {
		return err
	}
	moved := func(k clients.Kind) bool {
		return slices.Contains(inv.Gaps, Gap{Code: GapMaybeMoved, FileKind: k})
	}
	if !slices.Equal(inv.Gaps, gapsFor(inv.System, inv.Home, inv.Projects, moved)) {
		return malformed("the gaps")
	}
	return nil
}

// checkFiles refuses files that are not, one for one, those the table has for
// the roots.
func (inv Inventory) checkFiles() error {
	wanted := filesFor(inv.System, inv.Home, inv.Projects)
	if len(inv.Files) != len(wanted) {
		return malformed("not one entry for each file")
	}
	for i, f := range inv.Files {
		w := wanted[i]
		if f.FileKind != w.table.Kind || f.Path != w.path || f.Project != w.project {
			return malformed("a file that is not the table's")
		}
		if err := f.check(w.table, inv.Projects); err != nil {
			return err
		}
	}
	return nil
}

// checkLeftovers refuses leftovers that are not, project by project and in
// order, temporary files in a project's own directory.
func (inv Inventory) checkLeftovers() error {
	rest := inv.Leftovers
	for _, project := range inv.Projects {
		beside, last := under(inv.System, project, ""), ""
		for n := 0; n < MaxLeftovers && len(rest) > 0; n++ {
			name, found := strings.CutPrefix(rest[0], beside)
			if !found || !files.IsTemp(name) || name <= last {
				break
			}
			rest, last = rest[1:], name
		}
	}
	if len(rest) > 0 {
		return malformed("a leftover")
	}
	return nil
}

func (inv Inventory) checkRoots() error {
	if inv.Home == "" && len(inv.Projects) == 0 {
		return malformed("no root")
	}
	if len(inv.Projects) > MaxProjects {
		return fmt.Errorf("%w: over %d", ErrTooManyProjects, MaxProjects)
	}
	for i, root := range inv.Projects {
		if root == "" || slices.Contains(inv.Projects[:i], root) {
			return malformed("a project named twice or not at all")
		}
	}
	for _, root := range append([]string{inv.Home}, inv.Projects...) {
		if len(root) > MaxPathBytes || !utf8.ValidString(root) {
			return malformed("a root's path")
		}
	}
	return nil
}

func (f File) check(table clients.File, projects []string) error {
	if err := f.checkState(); err != nil || f.State == StateAbsent {
		return err
	}
	if len(f.Detail) > maxDetailBytes || keytext.Printable(f.Detail) != f.Detail {
		return malformed("a refusal's detail")
	}
	if err := f.checkAccess(); err != nil {
		return err
	}
	return f.checkServers(table, projects)
}

// checkState refuses a file that holds what its state does not have.
func (f File) checkState() error {
	bare := File{FileKind: f.FileKind, Path: f.Path, Project: f.Project, State: f.State}
	switch f.State {
	case StateAbsent:
		if !reflect.DeepEqual(f, bare) {
			return malformed("an absent file with contents")
		}
	case StateRefused:
		bare.Refusal, bare.Detail, bare.Mode, bare.Owner = f.Refusal, f.Detail, f.Mode, f.Owner
		if !reflect.DeepEqual(f, bare) || !slices.Contains(refusals(), f.Refusal) {
			return malformed("a refused file with contents, or without a reason")
		}
	case StateRead:
		if f.Refusal != "" || f.Detail != "" || f.Servers == nil || f.Owner == "" {
			return malformed("a file that was read with a refusal, or without servers or an owner")
		}
	default:
		return malformed("a file's state")
	}
	return nil
}

func (f File) checkAccess() error {
	owners := []Owner{OwnerSelf, OwnerAnother, OwnerUnknown}
	if f.Owner == "" && f.Mode == "" && f.State == StateRefused {
		return nil
	}
	if !slices.Contains(owners, f.Owner) {
		return malformed("a file's owner")
	}
	if f.Mode != "" && (len(f.Mode) != 4 || f.Mode[0] != '0' || !only(f.Mode, "01234567")) {
		return malformed("a file's mode")
	}
	return nil
}

func (f File) checkServers(table clients.File, projects []string) error {
	if len(f.Servers) > MaxFileServers {
		return fmt.Errorf("%w: over %d in one file", mcpsetup.ErrTooManyServers, MaxFileServers)
	}
	if min(f.OtherProjects, f.OtherSpellings, f.UnjudgedProjects) < 0 ||
		table.Projects == "" && (f.OtherProjects > 0 || f.OtherSpellings > 0 || f.UnjudgedProjects > 0) {
		return malformed("a count of other projects")
	}
	for _, s := range f.Servers {
		if err := s.check(table, projects); err != nil {
			return err
		}
	}
	return nil
}

func (s Server) check(table clients.File, projects []string) error {
	wide := s.Scope == scopeOf(table) && s.Project == ""
	local := s.Scope == ScopeLocal && table.Projects != "" && slices.Contains(projects, s.Project)
	if !wide && !local {
		return malformed("a server's scope")
	}
	if s.Refused {
		bare := Entry{Name: s.Name, Transport: mcpsetup.TransportUnknown}
		if s.Name == "" {
			bare.NamesWithheld = 1
		}
		if !reflect.DeepEqual(s.Entry, bare) {
			return malformed("a refused entry with contents")
		}
	}
	return s.Entry.check()
}

// check redacts again an entry that says what e says, so that what the
// redaction withholds is refused here by the one rule that withholds it.
func (e Entry) check() error {
	if e.Arguments < 0 || e.NamesWithheld < 0 || e.OtherMembers < 0 || e.Name == "" && e.NamesWithheld == 0 {
		return malformed("an entry's count")
	}
	document, err := e.document()
	if err != nil {
		return malformed("an entry")
	}
	again, err := mcpsetup.Redact(mcpsetup.Server{Name: e.Name, Value: document})
	if err != nil {
		return malformed("an entry")
	}
	want := mcpsetup.Redacted(e)
	again.Arguments, again.NamesWithheld, again.OtherMembers = want.Arguments, want.NamesWithheld, want.OtherMembers
	if !reflect.DeepEqual(again, want) {
		return malformed("an entry the redaction does not make")
	}
	return nil
}

// document is a server entry with e's members, a withheld one as a value
// that is withheld, and no arguments.
func (e Entry) document() ([]byte, error) {
	kind := string(e.Transport)
	if e.Transport == mcpsetup.TransportUnknown {
		kind = "?"
	}
	members := []string{}
	var failed error
	add := func(to *[]string, name string, value any) {
		raw, err := json.Marshal(map[string]any{name: value})
		failed = errors.Join(failed, err)
		*to = append(*to, strings.TrimSuffix(strings.TrimPrefix(string(raw), "{"), "}"))
	}
	if e.Transport != mcpsetup.TransportUnstated {
		add(&members, "type", kind)
	}
	if e.Command != "" || e.CommandWithheld {
		add(&members, "command", e.Command)
	}
	if e.Endpoint != "" || e.EndpointWithheld {
		add(&members, "url", e.Endpoint)
	}
	for name, names := range map[string][]string{"env": e.Variables, "headers": e.Headers} {
		set := []string{}
		for _, n := range names {
			add(&set, n, "")
		}
		members = append(members, `"`+name+`":{`+strings.Join(set, ",")+"}")
	}
	return []byte("{" + strings.Join(members, ",") + "}"), failed
}

func malformed(what string) error { return fmt.Errorf("%w: %s", ErrMalformed, what) }

// only reports whether s is made of set's bytes.
func only(s, set string) bool { return strings.Trim(s, set) == "" }
