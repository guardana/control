package change

import (
	"fmt"

	"github.com/guardana/control/internal/brand"
)

// Error is a refusal by this package, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// The refusals of a plane.
const (
	// ErrPlane is a plane's configuration that cannot be read, that its loader
	// refuses, or that holds what no plan can.
	ErrPlane Error = "change: not a plane's configuration a plan can be made from"
	// ErrPlaneChanged is a configuration written to while it was read.
	ErrPlaneChanged Error = "change: the plane's configuration changed while it was read"
	// ErrListener is a plane that does not listen for MCP clients over HTTP.
	ErrListener Error = "change: the plane's listener is not an MCP listener over HTTP"
	// ErrRunToken is a plane that takes a call only with a run's token, which
	// the entry a plan writes does not hold.
	ErrRunToken Error = "change: the plane's runs.dir is set, so it takes a call only with a run's token, and the entry setup writes holds none: " +
		"the plane would refuse every request of the client; such a plane is reached not through setup but by a program that opens a run (" +
		brand.CLI + " runs open) and presents its token; setup undo takes back an entry applied before runs.dir was set"
	// ErrNotLoopback is a listener on another address than a loopback one. A
	// name is refused too: what it resolves to is not the plane's to say.
	ErrNotLoopback Error = "change: the plane's listener.address is not a loopback IP address and a port"
	// ErrNoPort is a listener on port 0, whose port each start chooses.
	ErrNoPort Error = "change: the plane's listener.address has port 0, so no entry can name its port"
	// ErrMode is a mode a plane refuses to start in.
	ErrMode Error = "change: a plane refuses to start in this mode"
	// ErrUpstreams is a plane with other than one upstream: the entry would
	// hand the client the tools of the others.
	ErrUpstreams Error = "change: the plane has other than exactly one upstream"
)

// The refusals of a change. A refusal of the file's text, and of a server the
// file does not hold, is mcpsetup's own.
const (
	// ErrInventory is an inventory that is none, that does not hold the
	// project, or that was not made from the file as its bytes are.
	ErrInventory Error = "change: not an inventory of this project's file"
	// ErrServerName is a server whose name is withheld from what is printed, so
	// no plan can name it.
	ErrServerName Error = "change: the server's name is not one a plan can hold"
	// ErrMembers is an entry with a member the new one would lose.
	ErrMembers Error = "change: the entry has a member that is none of type, command, args, env, url and headers"
	// ErrTransport is an entry with both a command and a URL or neither, or
	// with a type that does not fit them.
	ErrTransport Error = "change: the entry does not state one way to reach its server"
	// ErrRouted is an entry whose URL is the plane's already, which a plan put
	// there or a hand did.
	ErrRouted Error = "change: the entry reaches this plane already; to plan it again, undo the plan that was applied or, where undo refuses, " +
		"make the file, by hand, a regular file that holds the server's entry as the backup holds it; " +
		"where no plan was applied, write the entry that reaches the server itself in its place; " +
		"then plan again, apply the new plan, make the calls and verify with the new plan"
	// ErrRoutedTwice is another entry of the file with the plane's URL.
	ErrRoutedTwice Error = "change: another entry of the file reaches this plane already"
	// ErrMayBeRouted and ErrMayBeRoutedTwice are the two of a URL that programs
	// read in more than one way, or that the client's environment completes.
	ErrMayBeRouted      Error = "change: the entry may reach this plane already: its URL can be read as the plane's, so it could not be told"
	ErrMayBeRoutedTwice Error = "change: another entry of the file may reach this plane already: its URL can be read as the plane's, so it could not be told"
	// ErrAnotherServer is an entry that is not, as it is spelled, the plane's
	// one upstream, without the operator's word that the two are one server.
	ErrAnotherServer Error = "change: the entry and the plane's upstream are not the same server as they are spelled"
	// ErrTokenNeeded is a plane that asks its callers for a token, without the
	// name of the variable that holds the client's.
	ErrTokenNeeded Error = "change: the plane asks for a token, and no variable that holds it is named"
	// ErrVariableUnused is a variable named for a plane that asks for no token.
	ErrVariableUnused Error = "change: a variable for a token is named, and the plane asks for none"
	// ErrTokenVariable is a name that is not one of upper-case letters, digits
	// and underscores: a token given in its place would be written to the file.
	ErrTokenVariable Error = "change: the variable's name is not upper-case letters, digits and underscores"
)

// The refusals of a plan that was read.
const (
	// ErrTooLarge is a plan over MaxBytes.
	ErrTooLarge Error = "change: the plan is too large"
	// ErrKind is a document of another kind than Kind.
	ErrKind Error = "change: another kind of document than " + Kind
	// ErrMalformed is a document that is not a plan Build makes. It never
	// quotes it.
	ErrMalformed Error = "change: malformed plan"
	// ErrNotApplicable is a plan whose entry another one shadows, or may.
	ErrNotApplicable Error = "change: the plan is not applicable"
	// ErrChanged is a file whose bytes are not those the plan was made from.
	ErrChanged Error = "change: the file is not the one the plan was made from"
)

// The refusals of a backup that is read or written.
const (
	// ErrBackupTooLarge is a backup over MaxBackupBytes.
	ErrBackupTooLarge Error = "change: the backup is too large"
	// ErrBackupKind is a document of another kind than BackupKind.
	ErrBackupKind Error = "change: another kind of document than " + BackupKind
	// ErrBackupMalformed is a document that is not a backup Apply makes. It
	// never quotes it.
	ErrBackupMalformed Error = "change: malformed backup"
)

// The refusals of Apply and Undo. Each leaves the client's file as it was
// found, but for ErrWrite, which says what it left.
const (
	// ErrPlanFile is a plan's file that cannot be read, that is another
	// account's or that group or others may write.
	ErrPlanFile Error = "change: the plan's file is not one to act on"
	// ErrProject is a project's directory that is not where the plan says, or
	// that a link leads to.
	ErrProject Error = "change: the project's directory is not the one the plan names"
	// ErrFile is a client's file that is a link, no regular file, another
	// account's or one that cannot be read.
	ErrFile Error = "change: the project's file is not one that is changed"
	// ErrNames is a file with a second name, by which the old file would stay
	// in use, or one whose names cannot be counted.
	ErrNames Error = "change: the file has more than one name, or its names cannot be counted"
	// ErrFileMode is a file that group or others may write, or that the two may
	// use differently: the new file may belong to another group.
	ErrFileMode Error = "change: the file's mode lets group or others write it, or lets the two do different things"
	// ErrNotOfFile is a plan whose digests say one thing of the file and whose
	// entries another.
	ErrNotOfFile Error = "change: the plan is not one of this file: the server's entry in it is not the one the plan's digests stand for"
	// ErrEdited is a file that is neither as the plan left it nor as it was
	// before.
	ErrEdited Error = "change: the file was changed since the plan was applied"
	// ErrStale is a plan that would be another one if it were made now.
	ErrStale Error = "change: what the plan was made from is no longer so"
	// ErrState is a directory for backups that is a link, another account's or
	// open to anybody else.
	ErrState Error = "change: not a directory backups are kept in"
	// ErrStateInProject is one in the project, where a backup may be committed.
	ErrStateInProject Error = "change: the directory for backups is in the project"
	// ErrBackup is a backup that is a link, no regular file, another account's,
	// open to anybody else, or that cannot be read or written.
	ErrBackup Error = "change: the backup cannot be used"
	// ErrNoBackup is a plan with no backup in the directory.
	ErrNoBackup Error = "change: the directory holds no backup of this plan"
	// ErrOtherBackup is a backup under the plan's name of something else.
	ErrOtherBackup Error = "change: the backup under this plan's name is not of this change"
	// ErrWrite is an exchange of the file that did not end as intended. What it
	// wraps says what holds the name.
	ErrWrite Error = "change: the file was not exchanged as intended"
)

// of is the refusal with what it refuses.
func (e Error) of(what string) error { return fmt.Errorf("%w: %s", e, what) }

func malformed(what string) error { return ErrMalformed.of(what) }

// part is one part of a document and whether it is one no document has.
type part struct {
	what  string
	wrong bool
}

// firstWrong refuses the first of a plan's parts that is wrong.
func firstWrong(parts []part) error { return ErrMalformed.firstWrong(parts) }

// firstWrong refuses the first of the parts that is wrong.
func (e Error) firstWrong(parts []part) error {
	for _, p := range parts {
		if p.wrong {
			return e.of(p.what)
		}
	}
	return nil
}
