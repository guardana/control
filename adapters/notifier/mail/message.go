package mail

import (
	"fmt"
	"mime/quotedprintable"
	"strings"
	"time"

	"github.com/guardana/control/adapters/notifier"
)

const (
	// ErrTooLarge is a mail over the size this package sends.
	ErrTooLarge notifier.Refusal = "the mail is over 16384 bytes"

	maxMailBytes = 16 << 10
)

// Compose is m as a mail of one text/plain part, its lines ended by CRLF. Its
// Message-ID is the notice's id at from's domain, so a repeat of one notice
// carries the same.
func Compose(m notifier.Message, from Address, to []Address, date time.Time) ([]byte, error) {
	recipients := make([]string, len(to))
	for i, a := range to {
		recipients[i] = a.String()
	}
	var b strings.Builder
	for _, h := range [][2]string{
		{"From", from.String()},
		{"To", strings.Join(recipients, ", ")},
		{"Subject", m.Title + ": " + m.About},
		{"Date", date.UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + m.NoticeID + "@" + from.domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
	} {
		if err := writeHeader(&b, h[0], h[1]); err != nil {
			return nil, err
		}
	}
	b.WriteString("\r\n")
	body := quotedprintable.NewWriter(&b)
	if _, err := body.Write([]byte(text(m))); err != nil {
		return nil, fmt.Errorf("encoding the mail's text: %w", err)
	}
	if err := body.Close(); err != nil {
		return nil, fmt.Errorf("encoding the mail's text: %w", err)
	}
	if b.Len() > maxMailBytes {
		return nil, ErrTooLarge
	}
	return []byte(b.String()), nil
}

// text is the mail's body: the title, a line for each value and the notice's
// id, then what ends a held call's message.
func text(m notifier.Message) string {
	var b strings.Builder
	b.WriteString(m.Title + "\n\n")
	for _, v := range m.Values {
		b.WriteString(v.Label + ": " + v.Text + "\n")
	}
	b.WriteString("Notice: " + m.NoticeID + "\n")
	if m.Closing != "" {
		b.WriteString("\n" + m.Closing + "\n")
	}
	return b.String()
}
