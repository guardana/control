package inventory

import (
	"errors"
	"io/fs"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup"
)

// Error is a refusal by this package, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// The refusals of a call. A file that is refused is no error: the inventory
// lists it with its Refusal.
const (
	// ErrNoRoot is neither a project nor a home directory to look in.
	ErrNoRoot Error = "inventory: no project and no home directory to look in"
	// ErrTooManyProjects is more than MaxProjects projects.
	ErrTooManyProjects Error = "inventory: too many projects"
	// ErrRoot is a project or a home directory that cannot be opened, or whose
	// path no inventory can hold.
	ErrRoot Error = "inventory: not a directory that can be looked in"
	// ErrTooLarge is an inventory over MaxBytes.
	ErrTooLarge Error = "inventory: too large"
	// ErrKind is a document of another kind than Kind.
	ErrKind Error = "inventory: another kind of document than " + Kind
	// ErrMalformed is a document that is not an inventory. It never quotes it.
	ErrMalformed Error = "inventory: malformed"
)

// Refusal is why a file was not read.
type Refusal string

// The refusals of a file. The first group is about the file and the second
// about its text.
const (
	RefusalLink         Refusal = "symbolic-link"
	RefusalNotRegular   Refusal = "not-a-regular-file"
	RefusalNotDirectory Refusal = "not-a-directory"
	RefusalTooLarge     Refusal = "too-large"
	// RefusalChanged is a file replaced or written to while it was looked at.
	RefusalChanged Refusal = "changed-while-read"
	// RefusalUnreadable is a file this account may not read, or one that a
	// read failed on.
	RefusalUnreadable Refusal = "unreadable"

	RefusalByteOrderMark  Refusal = "byte-order-mark"
	RefusalNotUTF8        Refusal = "not-utf-8"
	RefusalComment        Refusal = "comment"
	RefusalNotJSON        Refusal = "not-json"
	RefusalTrailing       Refusal = "text-after-the-document"
	RefusalTooDeep        Refusal = "nested-too-deep"
	RefusalSurrogate      Refusal = "unpaired-surrogate"
	RefusalRepeated       Refusal = "member-named-twice"
	RefusalNotObject      Refusal = "not-an-object"
	RefusalNotServers     Refusal = "servers-not-an-object"
	RefusalTooManyServers Refusal = "too-many-servers"
	RefusalServerName     Refusal = "server-name-too-long"
)

// reasons is the refusal each error stands for, in the order they are tried.
var reasons = []struct {
	err  error
	code Refusal
}{
	{files.ErrLink, RefusalLink},
	{files.ErrNotRegular, RefusalNotRegular},
	{files.ErrNotDirectory, RefusalNotDirectory},
	{files.ErrTooLarge, RefusalTooLarge},
	{files.ErrNotJudged, RefusalChanged},
	{mcpsetup.ErrTooLarge, RefusalTooLarge},
	{mcpsetup.ErrByteOrderMark, RefusalByteOrderMark},
	{mcpsetup.ErrNotUTF8, RefusalNotUTF8},
	{mcpsetup.ErrComment, RefusalComment},
	{mcpsetup.ErrSyntax, RefusalNotJSON},
	{mcpsetup.ErrTrailing, RefusalTrailing},
	{mcpsetup.ErrTooDeep, RefusalTooDeep},
	{mcpsetup.ErrSurrogate, RefusalSurrogate},
	{mcpsetup.ErrRepeated, RefusalRepeated},
	{mcpsetup.ErrNotObject, RefusalNotObject},
	{mcpsetup.ErrNotServers, RefusalNotServers},
	{mcpsetup.ErrTooManyServers, RefusalTooManyServers},
	{mcpsetup.ErrServerName, RefusalServerName},
	{nil, RefusalUnreadable},
}

func refusals() []Refusal {
	var all []Refusal
	for _, r := range reasons {
		all = append(all, r.code)
	}
	return all
}

// refused is f as err leaves it: absent, or refused for a reason. Only the
// parser's errors are repeated; one of the operating system's may name a path.
func (f File) refused(err error) File {
	if errors.Is(err, fs.ErrNotExist) {
		return File{FileKind: f.FileKind, Path: f.Path, Project: f.Project, State: StateAbsent}
	}
	f.State, f.Refusal = StateRefused, RefusalUnreadable
	for _, r := range reasons {
		if r.err != nil && errors.Is(err, r.err) {
			f.Refusal = r.code
			break
		}
	}
	var parser mcpsetup.Error
	if errors.As(err, &parser) {
		f.Detail = err.Error()
	}
	return f
}

// ownerFrom reads what files.CheckOwnedBy says of this account.
func ownerFrom(err error) Owner {
	switch {
	case err == nil:
		return OwnerSelf
	case errors.Is(err, files.ErrOwner):
		return OwnerAnother
	}
	return OwnerUnknown
}
