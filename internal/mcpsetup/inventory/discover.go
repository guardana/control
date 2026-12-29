package inventory

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// Options is where Discover looks.
type Options struct {
	// Projects are project roots, at most MaxProjects. One named twice is
	// looked in once.
	Projects []string
	// Spelled are more paths a project was reached by. A key of a home file that
	// is one of them may be a project's, whether or not it still leads there.
	Spelled []string
	// Home is a home directory. Its files are looked for only when it is given.
	Home string
	// LookupEnv reads the environment, as os.LookupEnv does. Only whether a
	// variable is set is read, and nil is an environment that is not known.
	LookupEnv func(string) (string, bool)
	// System is the operating system whose paths are looked at, as runtime.GOOS
	// names it, and runtime.GOOS itself when empty.
	System string
}

// Discover looks for every file of the clients' table under the roots given.
// It opens those files alone, each only when it and every directory between it
// and its root are no symbolic link and it is a regular file. An error is a
// root it could not look in; anything wrong with a file is in the inventory.
func Discover(o Options) (Inventory, error) {
	if o.System == "" {
		o.System = runtime.GOOS
	}
	if o.Home == "" && len(o.Projects) == 0 {
		return Inventory{}, ErrNoRoot
	}
	if len(o.Projects) > MaxProjects {
		return Inventory{}, fmt.Errorf("%w: over %d", ErrTooManyProjects, MaxProjects)
	}
	inv := Inventory{Kind: Kind, System: o.System}
	known, err := inv.roots(o)
	if err != nil {
		return Inventory{}, err
	}
	if err := inv.findLeftovers(); err != nil {
		return Inventory{}, err
	}
	for _, w := range filesFor(o.System, inv.Home, inv.Projects) {
		f, err := w.look(known)
		if err != nil {
			return Inventory{}, err
		}
		inv.Files = append(inv.Files, f)
	}
	inv.Gaps = gapsFor(o.System, inv.Home, inv.Projects, o.maybeMoved)
	return inv, nil
}

// maybeMoved reports whether the file of the kind may stand in another
// directory, which it may whenever that is not known.
func (o Options) maybeMoved(kind clients.Kind) bool {
	table, found := clients.Find(kind)
	if !found || o.LookupEnv == nil {
		return true
	}
	_, set := o.LookupEnv(table.MovedBy)
	return set
}

// roots resolves the roots given into inv, each project once, and returns what
// a key of a home file is held against.
func (inv *Inventory) roots(o Options) (asked, error) {
	known := asked{spelled: slices.Clone(o.Spelled)}
	for _, given := range o.Projects {
		root, asGiven, dir, err := resolve(given)
		if err != nil {
			return asked{}, err
		}
		if !slices.Contains(inv.Projects, root) {
			inv.Projects = append(inv.Projects, root)
			known.dirs = append(known.dirs, dir)
		}
		known.spelled = append(known.spelled, root, asGiven)
	}
	known.projects = inv.Projects
	if o.Home != "" {
		root, _, _, err := resolve(o.Home)
		if err != nil {
			return asked{}, err
		}
		inv.Home = root
	}
	return known, nil
}

// resolve is the directory given names, once with every link in its path
// resolved and once as it was spelled, both absolute.
func resolve(given string) (root, asGiven string, dir fs.FileInfo, err error) {
	if given == "" {
		return "", "", nil, fmt.Errorf("%w: its path is empty", ErrRoot)
	}
	root, err = filepath.EvalSymlinks(given)
	if err == nil {
		root, err = filepath.Abs(root)
	}
	if err == nil {
		asGiven, err = filepath.Abs(given)
	}
	if err == nil {
		dir, err = os.Stat(root)
	}
	if err != nil {
		return "", "", nil, fmt.Errorf("%w: %w", ErrRoot, err)
	}
	if len(root) > MaxPathBytes || !utf8.ValidString(root) {
		return "", "", nil, fmt.Errorf("%w: its path is over %d bytes or not UTF-8", ErrRoot, MaxPathBytes)
	}
	return root, asGiven, dir, nil
}

// wanted is one file of the table under one root.
type wanted struct {
	table         clients.File
	root, project string
	// rel is the file's path under root, with slashes, and path the whole of it
	// as the system spells it.
	rel, path string
}

// filesFor is every file the table has for the roots on system: the files of
// each project, then those of the home directory.
func filesFor(system, home string, projects []string) []wanted {
	var all []wanted
	add := func(root, project string, kind clients.Root) {
		for _, f := range clients.Files() {
			if rel, known := f.Path(system); known && f.Root == kind {
				all = append(all, wanted{table: f, root: root, project: project, rel: rel, path: under(system, root, rel)})
			}
		}
	}
	for _, p := range projects {
		add(p, p, clients.RootProject)
	}
	if home != "" {
		add(home, "", clients.RootHome)
	}
	return all
}

func under(system, root, rel string) string {
	separator := "/"
	if system == "windows" {
		separator = `\`
	}
	return strings.TrimSuffix(root, separator) + separator + strings.ReplaceAll(rel, "/", separator)
}

// gapsFor is what an inventory of the roots does not show. moved is asked of
// each file looked for that a variable can move.
func gapsFor(system, home string, projects []string, moved func(clients.Kind) bool) []Gap {
	gaps := []Gap{{Code: GapOtherClients}, {Code: GapServersElsewhere}}
	if len(projects) == 0 {
		gaps = append(gaps, Gap{Code: GapNoProject})
	}
	if home == "" {
		gaps = append(gaps, Gap{Code: GapNoHome})
	}
	for _, f := range clients.Files() {
		if f.Root == clients.RootHome && home == "" || f.Root == clients.RootProject && len(projects) == 0 {
			continue
		}
		if _, known := f.Path(system); !known {
			gaps = append(gaps, Gap{Code: GapNoPath, FileKind: f.Kind})
		} else if f.MovedBy != "" && moved(f.Kind) {
			gaps = append(gaps, Gap{Code: GapMaybeMoved, FileKind: f.Kind})
		}
	}
	return gaps
}

// look is the file as it stands. An error is a root that no longer opens.
func (w wanted) look(known asked) (File, error) {
	f := File{FileKind: w.table.Kind, Path: w.path, Project: w.project}
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return File{}, fmt.Errorf("%w: %w", ErrRoot, err)
	}
	defer func() { _ = root.Close() }()
	info, err := judge(root, w.rel)
	if err != nil {
		return f.refused(err), nil
	}
	f.Mode, f.Owner = access(info)
	afterJudged()
	raw, err := files.ReadRegularInOf(root, w.rel, int64(w.table.MaxBytes), info)
	if err != nil {
		return f.refused(err), nil
	}
	found, err := f.list(raw, w.table, known)
	if err != nil {
		return f.refused(err), nil
	}
	found.State = StateRead
	return found, nil
}

// afterJudged runs between a file's judgement and its open, where a test puts
// another file in its place.
var afterJudged = func() {}

// judge describes the file at rel, and refuses it, before anything is opened,
// unless every directory on the way to it is one, it is a regular file, and
// none of them is a link.
func judge(root *os.Root, rel string) (fs.FileInfo, error) {
	at := ""
	for name := range strings.SplitSeq(path.Dir(rel), "/") {
		at = path.Join(at, name)
		info, err := root.Lstat(at)
		switch {
		case err != nil:
			return nil, err
		case info.Mode()&fs.ModeSymlink != 0:
			return nil, files.ErrLink
		case !info.IsDir():
			return nil, files.ErrNotDirectory
		}
	}
	info, err := root.Lstat(rel)
	switch {
	case err != nil:
		return nil, err
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, files.ErrLink
	case !info.Mode().IsRegular():
		return nil, files.ErrNotRegular
	}
	return info, nil
}

// access is the file's permission bits and whose it is.
func access(info fs.FileInfo) (mode string, owner Owner) {
	if files.PermissionBits {
		mode = fmt.Sprintf("%04o", info.Mode().Perm())
	}
	return mode, ownerFrom(files.CheckOwnedBy(info, os.Geteuid()))
}

// list is f with the servers raw holds: those that apply wherever the file
// does, then those of each project the file keeps servers for.
func (f File) list(raw []byte, table clients.File, known asked) (File, error) {
	doc, err := mcpsetup.ParseDocument(raw, table.MaxBytes)
	if err != nil {
		return f, err
	}
	servers, err := doc.Servers(table.Servers)
	if err != nil {
		return f, err
	}
	listed := []Server{}
	for _, s := range servers {
		listed = append(listed, entry(s, scopeOf(table), ""))
	}
	var keys counted
	if table.Projects != "" {
		names, err := doc.Names(table.Projects)
		if err != nil {
			return f, err
		}
		keys = known.count(names)
	}
	for _, p := range known.projects {
		at, holds := table.ServersOf(p)
		if !holds {
			break
		}
		if servers, err = doc.Servers(at); err != nil {
			return f, err
		}
		for _, s := range servers {
			listed = append(listed, entry(s, ScopeLocal, p))
		}
	}
	if len(listed) > MaxFileServers {
		return f, fmt.Errorf("%w: %d in the whole file", mcpsetup.ErrTooManyServers, len(listed))
	}
	f.Servers, f.OtherProjects, f.OtherSpellings, f.UnjudgedProjects = listed, keys.other, keys.spelled, keys.unjudged
	return f, nil
}

func scopeOf(table clients.File) Scope {
	if table.Root == clients.RootProject {
		return ScopeProject
	}
	return ScopeUser
}

// entry is one server as it is listed.
func entry(s mcpsetup.Server, scope Scope, project string) Server {
	out := Server{Scope: scope, Project: project}
	r, err := mcpsetup.Redact(s)
	if err != nil {
		// An empty entry keeps the one thing left to judge, the name.
		out.Refused = true
		r, err = mcpsetup.Redact(mcpsetup.Server{Name: s.Name, Value: []byte("{}")})
	}
	if err != nil {
		r = mcpsetup.Redacted{Transport: mcpsetup.TransportUnknown, NamesWithheld: 1}
	}
	out.Entry = Entry(r)
	return out
}
