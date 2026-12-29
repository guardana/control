package notifier

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/notice"
	"github.com/guardana/control/pkg/contract"
)

const (
	// maxValueBytes is as much of a free value as a message shows.
	maxValueBytes = 256
	// maxAboutBytes is as much of one as a subject line shows.
	maxAboutBytes = 64
)

const (
	titleFinding = "A rule has a finding about an agent run"
	titleHeld    = "A tool call is held for approval"
	closingHeld  = "Nothing in this message approves or denies the call. To review it, run `" + brand.CLI +
		" approvals list <approvals directory>` where the plane runs, or open the console page there."
)

// Value is one labelled value of a message.
type Value struct {
	// Label is this package's own words.
	Label string
	Text  string
}

// Message is what a program shows of one notice. No control or format
// character of the notice is in it as itself.
type Message struct {
	NoticeID string
	// Title is fixed words and holds nothing of the notice.
	Title string
	// Verdict is a finding's verdict, and empty for a held call.
	Verdict string
	// About is the tool's name or the rule's id, free text cut to 64 bytes.
	About string
	// Values are the notice's other members, at most nine, those a reader
	// needs first in front.
	Values []Value
	// Closing is fixed words that end a held call's message, and empty for a
	// finding. It holds a "<", which a service's markup would read.
	Closing string
}

// NewMessage words n, and refuses with ErrSource one of a source it has no
// words for. A free value over 256 bytes is cut; an id, a digest, a verdict
// and an expiry are whole.
func NewMessage(n notice.Notice) (Message, error) {
	switch n.Source {
	case notice.SourceFinding:
		return Message{
			NoticeID: escape(n.NoticeID), Title: titleFinding, Verdict: escape(n.Verdict), About: cut(n.RuleID, maxAboutBytes),
			Values: []Value{
				closed("Verdict", n.Verdict),
				free("Rule", n.RuleID),
				free("Rule version", n.RuleVersion),
				free("Run", n.RunID),
				free("Procedure", n.ProcedureID),
				free("Procedure version", n.ProcedureVersion),
				free("Tenant", n.TenantID),
				free("Project", n.ProjectID),
				closed("Finding", n.FindingID),
			},
		}, nil
	case notice.SourceHeld:
		return Message{
			NoticeID: escape(n.NoticeID), Title: titleHeld, About: cut(n.ToolName, maxAboutBytes), Closing: closingHeld,
			Values: []Value{
				free("Tool", n.ToolName),
				free("Principal", n.Principal),
				closed("Expires", n.ExpiresAt),
				free("Tenant", n.TenantID),
				free("Project", n.ProjectID),
				closed("Approval", n.ApprovalID),
				closed("Action digest", n.ActionDigest),
			},
		}, nil
	}
	return Message{}, ErrSource
}

func free(label, v string) Value { return Value{Label: label, Text: cut(v, maxValueBytes)} }

func closed(label, v string) Value { return Value{Label: label, Text: escape(v)} }

// cut is v escaped, when v is over limit bytes only its first whole
// characters within them, followed by how many bytes v has.
func cut(v string, limit int) string {
	if len(v) <= limit {
		return escape(v)
	}
	end := limit
	for end > 0 && !utf8.RuneStart(v[end]) {
		end--
	}
	return fmt.Sprintf("%s [cut, %d bytes]", escape(v[:end]), len(v))
}

// escape spells each character an identifier may not hold as \uXXXX or
// \UXXXXXXXX and each byte that is not UTF-8 as \xXX. The notice's reader
// refuses them all; a message does not lean on where its notice came from.
func escape(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); {
		r, size := utf8.DecodeRuneInString(v[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, v[i])
		// The rule refuses a space at either end, and one character is both.
		case r == ' ' || contract.CheckIdentifier(string(r)) == nil:
			b.WriteRune(r)
		case r > 0xffff:
			fmt.Fprintf(&b, `\U%08x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += size
	}
	return b.String()
}
