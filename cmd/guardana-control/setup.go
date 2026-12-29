package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/internal/policykey"
)

// How a setup command prints what it made: lines for a person, or the
// document that setup apply and other programs read.
const (
	setupText   = "text"
	setupJSON   = "json"
	setupFormat = "--format text or json"
)

func isSetupFormat(s string) bool { return s == setupText || s == setupJSON }

// errDocumentHoldsKey refuses a document one of whose paths holds key text.
// The path cannot be left out of it and is not repeated.
var errDocumentHoldsKey = errors.New("a path in the document holds the text of a private key, so it is not printed")

// printSetup prints a document as the format says: as text, or as encode
// writes it.
func printSetup(stdout io.Writer, format, text string, encode func() ([]byte, error)) error {
	body := []byte(text)
	if format == setupJSON {
		document, err := encode()
		if err != nil {
			return err
		}
		if policykey.HoldsKeyText(string(document)) {
			return errDocumentHoldsKey
		}
		body = terminalSafe(document)
	}
	if _, err := stdout.Write(body); err != nil {
		return fmt.Errorf("writing to standard output: %w", err)
	}
	return nil
}

// terminalSafe is the JSON document with each character a terminal may obey
// spelled as an escape, which reads back as the same text. A path comes from
// the file system and may hold one.
func terminalSafe(document []byte) []byte {
	var out bytes.Buffer
	for _, r := range string(document) {
		if r < 0x7f || oneLine(string(r)) == string(r) {
			out.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&out, `\u%04x`, unit)
		}
	}
	return out.Bytes()
}

// setupLines is a setup command's text, each line of it as oneLine leaves it.
type setupLines struct{ text strings.Builder }

func (l *setupLines) String() string { return l.text.String() }

func (l *setupLines) add(format string, args ...any) {
	l.text.WriteString(oneLine(fmt.Sprintf(format, args...)) + "\n")
}

// clientFile is a file's kind, which is what --client takes, and the name of
// the client that reads it.
func clientFile(kind clients.Kind) string {
	table, _ := clients.Find(kind)
	return fmt.Sprintf("%s (%s)", kind, table.Client)
}

// shownEntry is a server entry on one line, as its package redacts it.
func shownEntry(e inventory.Entry) string { return mcpsetup.Redacted(e).String() }

// gapSentences says what an inventory does not show, for each code it has.
var gapSentences = map[inventory.GapCode]string{
	inventory.GapOtherClients:     "a client that is not in this list was not looked for",
	inventory.GapServersElsewhere: "servers a client takes from a plugin, an extension, an account, a command line or an administrator are not listed",
	inventory.GapNoProject:        "no project was given, so no project's file was looked for",
	inventory.GapNoHome:           "no home directory was given, so no file in one was looked for",
	inventory.GapNoPath:           "no path of this file is known on this system",
	inventory.GapMaybeMoved:       "the client may keep this file in another directory, since a variable that moves it is set:",
}

// shadowSentences says why an entry is shadowed, or may be.
var shadowSentences = map[change.Reason]string{
	change.ReasonLocalServer:         "the client's home file holds a server of the same name for this project, which the client reads first",
	change.ReasonNoHomeFile:          "the client's home file was not looked for; --home names the directory it is in",
	change.ReasonHomeFileRefused:     "the client's home file is there and could not be read",
	change.ReasonMaybeMoved:          "a variable that moves the client's home file is set",
	change.ReasonOtherSpelling:       "the client's home file names a project that may be this one, spelled another way",
	change.ReasonNotJudged:           "the client's home file names a project by a path that could not be looked at, so it may be this one",
	change.ReasonManagedFile:         "an administrator's file rules the client's servers",
	change.ReasonManagedNotLookedFor: "it is not known whether an administrator's file rules the client's servers",
}

func (l *setupLines) shadow(s change.Shadow) {
	l.add("shadow: %s", s.State)
	for _, r := range s.Because {
		l.add("  %s: %s", r, shadowSentences[r])
	}
}

// leftovers adds what an exchange that was cut short left beside a client's
// file, and that there is more past what it names.
func (l *setupLines) leftovers(paths []string, more int) {
	for _, path := range paths {
		l.add("left by an exchange: %s", path)
		l.add("  it may hold the old file, with any credential in it, until you delete it")
	}
	if more > 0 {
		l.add("left by an exchange: %d more, not named here", more)
	}
}

// notes adds each note with its sentence.
func (l *setupLines) notes(notes []change.Note) {
	for _, n := range notes {
		l.add("note: %s: %s", string(n), n)
	}
}

// inventory adds the files, the servers in each and what is not shown.
func (l *setupLines) inventory(inv inventory.Inventory) {
	for _, f := range inv.Files {
		l.file(f)
	}
	l.leftovers(inv.Leftovers, inv.MoreLeftovers())
	for _, g := range inv.Gaps {
		about, moved := "", ""
		if table, found := clients.Find(g.FileKind); found {
			about = " " + clientFile(g.FileKind)
			if g.Code == inventory.GapMaybeMoved {
				moved = " " + table.MovedBy
			}
		}
		l.add("gap: %s%s: %s%s", g.Code, about, gapSentences[g.Code], moved)
	}
}

func (l *setupLines) file(f inventory.File) {
	state := string(f.State)
	for _, more := range []string{string(f.Refusal), f.Detail} {
		if more != "" {
			state += ", " + more
		}
	}
	if f.Mode != "" {
		state += ", mode " + f.Mode
	}
	if f.Owner != "" {
		state += ", owner " + string(f.Owner)
	}
	l.add("file: %s %s: %s", clientFile(f.FileKind), f.Path, state)
	for _, s := range f.Servers {
		where := string(s.Scope)
		if s.Project != "" {
			where += " " + s.Project
		}
		l.add("  server %s (%s)", s, where)
	}
	if f.OtherProjects > 0 {
		l.add("  projects not asked about: %d", f.OtherProjects)
	}
	if f.OtherSpellings > 0 {
		l.add("  projects that may be one asked about, spelled another way: %d", f.OtherSpellings)
	}
	if f.UnjudgedProjects > 0 {
		l.add("  projects whose path could not be looked at: %d", f.UnjudgedProjects)
	}
}
