package mcpsetup

import (
	"bytes"
	"fmt"
	"unicode/utf8"
)

// Error is a refusal by this package, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// The refusals. None quotes the input: a refusal about a place in it gives
// the line and the column.
const (
	// ErrTooLarge is a file, or a file after the change, over its size bound.
	ErrTooLarge Error = "mcpsetup: the file is too large"
	// ErrByteOrderMark is a file that begins with a byte-order mark.
	ErrByteOrderMark Error = "mcpsetup: the file begins with a byte-order mark"
	// ErrNotUTF8 is a byte that is not UTF-8.
	ErrNotUTF8 Error = "mcpsetup: not UTF-8"
	// ErrComment is a comment, which JSON does not have.
	ErrComment Error = "mcpsetup: a comment, which JSON does not have"
	// ErrSyntax is text that is not JSON, or a document that is cut off.
	ErrSyntax Error = "mcpsetup: not JSON"
	// ErrTrailing is anything but white space after the document.
	ErrTrailing Error = "mcpsetup: text after the end of the document"
	// ErrTooDeep is more than MaxDepth objects and arrays inside one another.
	ErrTooDeep Error = "mcpsetup: nested too deep"
	// ErrSurrogate is an escaped surrogate without its pair.
	ErrSurrogate Error = "mcpsetup: an escaped surrogate without its pair"
	// ErrRepeated is a member named twice in one object, in whatever spelling.
	ErrRepeated Error = "mcpsetup: a member is named twice"
	// ErrNotObject is a document that is not an object.
	ErrNotObject Error = "mcpsetup: the document is not an object"
	// ErrNotServers is a servers member, or one on the way to it, that is not
	// an object.
	ErrNotServers Error = "mcpsetup: the servers member is not an object"
	// ErrTooManyServers is a servers member with more than MaxServers entries.
	ErrTooManyServers Error = "mcpsetup: too many servers"
	// ErrServerName is a server's name over MaxServerNameBytes.
	ErrServerName Error = "mcpsetup: a server's name is too long"
	// ErrNoServer is a change to a server the file does not hold.
	ErrNoServer Error = "mcpsetup: the file holds no server by that name"
	// ErrEntry is a server entry that is not one JSON object, or that holds a
	// known member of another kind than it takes.
	ErrEntry Error = "mcpsetup: not a server entry"
	// ErrSplice is a changed file that does not read back as the old one with
	// the one entry replaced.
	ErrSplice Error = "mcpsetup: the changed file does not read back as intended"
)

// refuse is kind with the place in raw of the byte at offset at: the line,
// and the column counted in characters, both from one.
func refuse(kind Error, raw []byte, at int) error {
	before := raw[:min(at, len(raw))]
	line := 1 + bytes.Count(before, []byte("\n"))
	column := 1 + utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:])
	return fmt.Errorf("%w at line %d, column %d", kind, line, column)
}
