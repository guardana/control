package mail

import (
	"fmt"
	netmail "net/mail"
	"strings"
	"unicode/utf8"

	"github.com/guardana/control/adapters/notifier"
)

const (
	// ErrAddress is an address this package does not write to a server.
	ErrAddress notifier.Refusal = "the address is not a bare ASCII address, such as name@example.com, of at most 254 bytes"
	// ErrHeader is a header value that would end its line.
	ErrHeader notifier.Refusal = "a header value holds a line break or a NUL"
)

const (
	// maxAddressBytes is the longest address an SMTP path has room for.
	maxAddressBytes = 254
	// maxLineChars is the line length RFC 5322 asks a header to keep to.
	maxLineChars = 78
	// maxWordChars is as much of a subject as one line holds beside its name,
	// and under the 75 of an encoded word.
	maxWordChars = maxLineChars - len("Subject: ")
)

// Address is a bare mail address ParseAddress took.
type Address struct{ local, domain string }

func (a Address) String() string { return a.local + "@" + a.domain }

// ParseAddress reads a bare address: ASCII, with no display name, comment,
// quoted part or address literal. It refuses with ErrAddress and does not
// quote what it was given.
func ParseAddress(s string) (Address, error) {
	parsed, err := netmail.ParseAddress(s)
	// What is not spelled as the parser reads it back held a name, a comment,
	// a quote or white space.
	if err != nil || parsed.Address != s || len(s) > maxAddressBytes {
		return Address{}, ErrAddress
	}
	local, domain, _ := strings.Cut(s, "@")
	if !printable(s) || !hostName(domain) {
		return Address{}, ErrAddress
	}
	return Address{local: local, domain: domain}, nil
}

const labelChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"

// hostName reports whether s is a DNS name, with the underscore that private
// names use.
func hostName(s string) bool {
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 || strings.Trim(label, "-") != label || strings.Trim(label, labelChars) != "" {
			return false
		}
	}
	return true
}

// printable reports whether s is printable ASCII and spaces.
func printable(s string) bool {
	for _, c := range []byte(s) {
		if c < ' ' || c > '~' {
			return false
		}
	}
	return true
}

// writeHeader adds one header, folded at its spaces to lines of at most 78
// characters where a word leaves room for that. It refuses with ErrHeader a
// value that holds a line break or a NUL.
func writeHeader(b *strings.Builder, name, value string) error {
	if strings.ContainsAny(value, "\r\n\x00") {
		return fmt.Errorf("%w: %s", ErrHeader, name)
	}
	words := strings.Split(value, " ")
	if name == "Subject" && !plainWords(value, words) {
		words = encodedWords(value)
	}
	line := name + ":"
	for i, word := range words {
		if i > 0 && len(line)+1+len(word) > maxLineChars {
			b.WriteString(line + "\r\n")
			line = ""
		}
		line += " " + word
	}
	b.WriteString(line + "\r\n")
	return nil
}

// plainWords reports whether a reader gets a subject back from its words as
// they are. An encoded word an outsider spelled would be decoded, and of two
// spaces at a fold one would be lost.
func plainWords(value string, words []string) bool {
	if !printable(value) || strings.Contains(value, "=?") {
		return false
	}
	for _, word := range words {
		if word == "" || len(word) > maxWordChars {
			return false
		}
	}
	return true
}

// encodedWords spells s as the encoded words of RFC 2047. mime.QEncoding is
// not used: it leaves an ASCII text that looks like an encoded word as it is
// and separates the words it makes with no line break.
func encodedWords(s string) []string {
	const start, end = "=?utf-8?q?", "?="
	var words []string
	word := start
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		char := encodedChar(s[i : i+size])
		if len(word)+len(char)+len(end) > maxWordChars {
			words = append(words, word+end)
			word = start
		}
		word += char
		i += size
	}
	return append(words, word+end)
}

// encodedChar is one character as an encoded word spells it. A character is
// never split over two words.
func encodedChar(char string) string {
	c := char[0]
	switch {
	case c == ' ':
		return "_"
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return char
	}
	var b strings.Builder
	for _, c := range []byte(char) {
		fmt.Fprintf(&b, "=%02X", c)
	}
	return b.String()
}
