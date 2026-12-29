package change

import (
	"slices"

	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// Difference is where an entry and the plane's upstream are spelled apart.
type Difference string

// The differences, in the order they are listed in.
const (
	// DiffersTransport is a command on one side and a URL on the other, or an
	// entry for a transport no upstream is called over.
	DiffersTransport Difference = "transport"
	DiffersCommand   Difference = "command"
	DiffersArguments Difference = "arguments"
	DiffersEndpoint  Difference = "endpoint"
)

// Managed is whether an administrator's file takes the client's servers over
// from every other file.
type Managed string

// What is known of that file. An inventory does not look for it, and
// ManagedFile does.
const (
	ManagedAbsent       Managed = "absent"
	ManagedPresent      Managed = "present"
	ManagedNotLookedFor Managed = "not-looked-for"
)

// ShadowState is whether the client reads the server from somewhere else than
// the file the plan changes, so that the change would reach nothing.
type ShadowState string

// The states. Unknown is never none.
const (
	ShadowNone    ShadowState = "none"
	ShadowFound   ShadowState = "shadowed"
	ShadowUnknown ShadowState = "unknown"
)

// Shadow is the state and why it is not none.
type Shadow struct {
	State   ShadowState `json:"state"`
	Because []Reason    `json:"because,omitempty"`
}

// Reason is why an entry is shadowed, or may be.
type Reason string

// The reasons. The first is that the entry is shadowed, and each other one
// that it is not known whether it is.
const (
	// ReasonLocalServer is a server of the same name kept for this project
	// alone in the client's home file, which the client reads first.
	ReasonLocalServer Reason = "local-server"
	// ReasonNoHomeFile is a home file that was not looked for: no home
	// directory was given, or the system has no known path for the file.
	ReasonNoHomeFile Reason = "home-file-not-looked-for"
	// ReasonHomeFileRefused is a home file that is there and was not read.
	ReasonHomeFileRefused Reason = "home-file-refused"
	// ReasonMaybeMoved is a home file that may stand in another directory.
	ReasonMaybeMoved Reason = "home-file-maybe-moved"
	// ReasonOtherSpelling is a project the home file names that may be this one
	// by another spelling of its path.
	ReasonOtherSpelling Reason = "project-spelled-another-way"
	// ReasonNotJudged is a project the home file names by what is no absolute
	// path here, or by one that cannot be looked at.
	ReasonNotJudged Reason = "project-path-not-judged"
	// ReasonManagedFile and ReasonManagedNotLookedFor are an administrator's
	// file that is there, whose servers are not read, and one not looked for.
	ReasonManagedFile         Reason = "managed-file"
	ReasonManagedNotLookedFor Reason = "managed-file-not-looked-for"
)

// shadowOf is what the plan's inventory and its word on a managed file say of
// a server that would stand before the plan's.
func (p Plan) shadowOf() Shadow {
	homes := p.homeFiles()
	some := func(is func(inventory.File) bool) bool { return slices.ContainsFunc(homes, is) }
	var because []Reason
	add := func(r Reason, holds bool) {
		if holds {
			because = append(because, r)
		}
	}
	add(ReasonLocalServer, some(func(f inventory.File) bool {
		return slices.ContainsFunc(f.Servers, func(s inventory.Server) bool {
			return s.Project == p.Project && s.Name == p.Server
		})
	}))
	add(ReasonNoHomeFile, len(homes) == 0)
	add(ReasonHomeFileRefused, some(func(f inventory.File) bool { return f.State == inventory.StateRefused }))
	add(ReasonMaybeMoved, some(func(f inventory.File) bool {
		return slices.Contains(p.Inventory.Gaps, inventory.Gap{Code: inventory.GapMaybeMoved, FileKind: f.FileKind})
	}))
	add(ReasonOtherSpelling, some(func(f inventory.File) bool { return f.OtherSpellings > 0 }))
	add(ReasonNotJudged, some(func(f inventory.File) bool { return f.UnjudgedProjects > 0 }))
	add(ReasonManagedFile, p.Managed == ManagedPresent)
	add(ReasonManagedNotLookedFor, p.Managed != ManagedPresent && p.Managed != ManagedAbsent)
	switch {
	case len(because) == 0:
		return Shadow{State: ShadowNone}
	case because[0] == ReasonLocalServer:
		return Shadow{State: ShadowFound, Because: because}
	}
	return Shadow{State: ShadowUnknown, Because: because}
}

// homeFiles is the inventory's files where a client keeps servers for one
// project alone.
func (p Plan) homeFiles() []inventory.File {
	var out []inventory.File
	for _, f := range p.Inventory.Files {
		if table, found := clients.Find(f.FileKind); found && table.Projects != "" {
			out = append(out, f)
		}
	}
	return out
}

// Note is something the operator has to know before the plan is applied. Its
// String is the sentence.
type Note string

// The notes, in the order they are listed in. The first four stand in every
// plan.
const (
	NoteCommitted   Note = "file-usually-committed"
	NoteEveryClient Note = "every-client-of-the-file"
	NoteOutside     Note = "outside-the-files"
	NoteEnvironment Note = "plane-environment-not-read"
	// NoteManagedSettings stands wherever the administrator's file is absent.
	NoteManagedSettings Note = "managed-settings-not-seen"
	NoteOtherServers    Note = "other-servers-not-routed"
	NoteOtherProject    Note = "other-project-paths"
	NoteNotBlocked      Note = "decided-not-blocked"
	NoteAnyProcess      Note = "any-local-process"
	NoteToken           Note = "token-from-the-clients-environment"
	NoteNoOverrides     Note = "no-tool-classified"
	NoteVariables       Note = "variables-not-passed"
	NoteValues          Note = "variable-values-not-compared"
	NoteHeaders         Note = "headers-not-sent"
	NoteAnother         Note = "another-server-accepted"
	// NoteRelative stands wherever the old entry starts a command: an argument
	// may name a path too, and none is judged for that.
	NoteRelative Note = "relative-paths-not-compared"
	// NoteNoHomeFiles is a home directory with none of the clients' files, which
	// is also what a mistyped one looks like.
	NoteNoHomeFiles Note = "home-holds-no-client-file"
	// NoteProjectShared and NoteProjectNotJudged are of who may write the
	// project's directory.
	NoteProjectShared    Note = "project-directory-writable-by-others"
	NoteProjectNotJudged Note = "project-directory-not-judged"
)

var sentences = map[Note]string{
	NoteCommitted: "The file is usually committed: a teammate's client will send the same entry to the same port of its own loopback address, " +
		"where that teammate's plane, another program or nothing listens.",
	NoteEveryClient: "The change reaches every client that reads this file.",
	NoteOutside: "The client's built-in tools, and servers it takes from a plugin, an extension, an account, a command line or an administrator, " +
		"do not go through the plane, and a server started or called by hand does not either.",
	NoteEnvironment: "The plane's own environment can set another address, mode or authenticator than its configuration file, and was not read.",
	NoteManagedSettings: "No administrator's file of servers stands where the client documents one. Settings an administrator pushes by device management or from the vendor's servers, " +
		"or keeps in another file, can name servers the client reads first, and were not seen.",
	NoteOtherServers: "The inventory lists other servers, which do not go through the plane by this change.",
	NoteOtherProject: "The client's home file keeps servers under other project paths. A link to this project, or a directory in it, may be one of them, " +
		"and a client started there reads those servers first.",
	NoteNotBlocked:  "In this mode the plane decides and records each call and blocks none for the policy's verdict.",
	NoteAnyProcess:  "The listener authenticates nobody: any process on this machine can call as the principal.",
	NoteToken:       "The client sends the token its own environment holds in the named variable. Without the variable its calls are refused.",
	NoteNoOverrides: "The plane's configuration classifies no tool. A call to an unclassified tool is blocked in every mode but OBSERVE.",
	NoteVariables:   "The old entry sets variables the plane does not pass to its server.",
	NoteValues:      "The old entry gives its server's variables values. The plane's server takes them from the plane's environment, and the two were not compared.",
	NoteHeaders:     "The old entry sends headers to its server. The plane does not send them.",
	NoteAnother:     "The old entry and the plane's upstream are spelled apart, or by a command that is no absolute path, and the operator said they are one server.",
	NoteRelative: "The client starts the server from its own working directory, and the plane from the plane's. The two directories, " +
		"and what a relative path in an argument leads to from each, were not compared.",
	NoteNoHomeFiles: "The home directory holds none of the files a client keeps there. If it is not the one the client uses, " +
		"nobody knows what the client reads first.",
	NoteProjectShared: "The project's directory lets group or others write it: another account that may can put another file in the place of the client's " +
		"after the change.",
	NoteProjectNotJudged: "It is not known who may write the project's directory. Another account that may can put another file in the place of the client's " +
		"after the change.",
}

// String is the note as a sentence.
func (n Note) String() string { return sentences[n] }

func (p Plan) notesFor() []Note {
	var out []Note
	add := func(n Note, holds bool) {
		if holds {
			out = append(out, n)
		}
	}
	servers := 0
	for _, f := range p.Inventory.Files {
		servers += len(f.Servers)
	}
	for _, n := range []Note{NoteCommitted, NoteEveryClient, NoteOutside, NoteEnvironment} {
		add(n, true)
	}
	add(NoteManagedSettings, p.Managed == ManagedAbsent)
	add(NoteOtherServers, servers > 1)
	add(NoteOtherProject, slices.ContainsFunc(p.homeFiles(), func(f inventory.File) bool { return f.OtherProjects > 0 }))
	add(NoteNotBlocked, p.Plane.Mode == gatewayconfig.ModeObserve)
	add(NoteAnyProcess, !p.Plane.asksForToken())
	add(NoteToken, p.Plane.asksForToken())
	add(NoteNoOverrides, p.Plane.Overrides == 0)
	// A name withheld is a variable's or a header's, by what the entry takes.
	starts, withheld := p.Old.Transport == mcpsetup.TransportStdio, p.Old.NamesWithheld > 0
	add(NoteVariables, len(p.NotPassed) > 0 || starts && withheld)
	add(NoteValues, len(p.Old.Variables) > 0)
	add(NoteHeaders, len(p.Old.Headers) > 0 || !starts && withheld)
	add(NoteAnother, len(p.Differs) > 0)
	add(NoteRelative, starts)
	add(NoteNoHomeFiles, p.homeIsBare())
	return append(out, p.WritableBy.notes()...)
}

// homeIsBare reports whether a home directory was looked in and none of the
// clients' files stands there.
func (p Plan) homeIsBare() bool {
	return p.Inventory.Home != "" && !slices.ContainsFunc(p.Inventory.Files, func(f inventory.File) bool {
		return f.Project == "" && f.State != inventory.StateAbsent
	})
}

// notPassed is the variables the old entry sets that the plane's upstream is
// not handed.
func (p Plan) notPassed() []string {
	var out []string
	for _, name := range p.Old.Variables {
		if !slices.Contains(p.Plane.Upstream.Variables, name) {
			out = append(out, name)
		}
	}
	return out
}

// derive fills what follows from the rest of the plan.
func (p *Plan) derive() {
	p.Shadow = p.shadowOf()
	p.Applicable = p.Shadow.State == ShadowNone
	p.NotPassed = p.notPassed()
	p.Notes = p.notesFor()
}
