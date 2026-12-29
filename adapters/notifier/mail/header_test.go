package mail

import (
	"bytes"
	"errors"
	"mime"
	netmail "net/mail"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/guardana/control/adapters/notifier"
)

// TestAnAddressIsABareASCIIOne: 254 bytes are taken and 255 refused, and a
// refusal never repeats what it was given.
func TestAnAddressIsABareASCIIOne(t *testing.T) {
	// 4 labels of 47 with their dots are 191 bytes, and 62 more with the "@".
	domain := strings.Repeat(strings.Repeat("d", 47)+".", 4) + "marker"
	long := strings.Repeat("l", 254-1-len(domain)) + "@" + domain
	for _, s := range []string{"a@example.com", "a.b+c=d@mail.example.com", "root@localhost", "a@my_host.example", long} {
		if a, err := ParseAddress(s); err != nil || a.String() != s {
			t.Errorf("%q: %v, %v", s, a, err)
		}
	}
	for name, s := range map[string]string{
		"255 bytes":            "l" + long,
		"empty":                "",
		"no domain":            "marker",
		"a display name":       "Marker <a@example.com>",
		"brackets":             "<marker@example.com>",
		"a comment":            "marker@example.com (marker)",
		"a quoted part":        `"marker"@example.com`,
		"a quoted space":       `"a marker"@example.com`,
		"a literal":            "marker@[127.0.0.1]",
		"two addresses":        "a@example.com, marker@example.com",
		"a group":              "marker: a@example.com;",
		"letters not ASCII":    "żmarker@example.com",
		"a domain not ASCII":   "marker@żexample.com",
		"a line break":         "a@example.com\r\nBcc: marker@example.com",
		"a line feed":          "a@example.com\nmarker",
		"a NUL":                "a\x00marker@example.com",
		"a space before":       " marker@example.com",
		"a parameter":          "a@example.com> SIZE=1",
		"an empty label":       "marker@example..com",
		"a last dot":           "marker@example.com.",
		"a dash at an end":     "marker@example-.com",
		"a dash at the start":  "marker@-example.com",
		"a label of 64":        "marker@" + strings.Repeat("d", 64) + ".com",
		"no DNS name's letter": "marker@exa!mple.com",
	} {
		a, err := ParseAddress(s)
		if !errors.Is(err, ErrAddress) || a != (Address{}) {
			t.Errorf("%s: %v, %v, want ErrAddress", name, a, err)
			continue
		}
		if strings.Contains(strings.ToLower(err.Error()), "marker") {
			t.Errorf("%s: %q repeats it", name, err)
		}
	}
	if _, err := ParseAddress("a@" + strings.Repeat("d", 63) + ".com"); err != nil {
		t.Errorf("a label of 63: %v", err)
	}
}

var headerNames = []string{"From", "To", "Subject", "Date", "Message-ID", "MIME-Version", "Content-Type", "Content-Transfer-Encoding", "Auto-Submitted"}

// TestNoHeaderValueEndsItsLine: CR, LF and NUL are refused in the value of
// each header, wherever they stand and though a subject could encode them.
func TestNoHeaderValueEndsItsLine(t *testing.T) {
	for _, name := range headerNames {
		for _, bad := range []string{"\r", "\n", "\x00", "\r\n"} {
			for _, value := range []string{bad + "a b", "a" + bad + "b", "a b" + bad, "a" + bad + " b"} {
				var b strings.Builder
				if err := writeHeader(&b, name, value); !errors.Is(err, ErrHeader) || b.Len() != 0 {
					t.Errorf("%s: %q: %v, wrote %q", name, value, err, b.String())
				}
			}
		}
		var b strings.Builder
		if err := writeHeader(&b, name, "a b"); err != nil || b.String() != name+": a b\r\n" {
			t.Errorf("%s: %q, %v", name, b.String(), err)
		}
	}
	from, to := address(t, "a@example.com"), []Address{address(t, "b@example.com")}
	for name, m := range map[string]notifier.Message{
		"the notice's id":  {NoticeID: "ntc-1>\r\nBcc: <c@example.com", Title: "t", About: "a"},
		"the subject":      {NoticeID: "ntc-1", Title: "t", About: "a\nBcc: c@example.com"},
		"the subject, NUL": {NoticeID: "ntc-1", Title: "t\x00", About: "a"},
	} {
		if mail, err := Compose(m, from, to, time.Now()); !errors.Is(err, ErrHeader) || mail != nil {
			t.Errorf("%s: %q, %v", name, mail, err)
		}
	}
}

// subject is the Subject header written for s, and what a reader decodes.
func subject(t *testing.T, s string) (header, decoded string) {
	t.Helper()
	var b strings.Builder
	if err := writeHeader(&b, "Subject", s); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b.String(), decodedSubject(t, []byte(b.String()+"\r\n"))
}

func decodedSubject(t *testing.T, mail []byte) string {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(mail))
	if err != nil {
		t.Fatalf("%q: %v", mail, err)
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("%q: %v", mail, err)
	}
	return decoded
}

// TestASubjectFoldsAndReadsBackAsItIs: no line is over 78 characters, and a
// text that looks like an encoded word is not decoded into another.
func TestASubjectFoldsAndReadsBackAsItIs(t *testing.T) {
	for name, s := range map[string]string{
		"100 letters not ASCII": strings.Repeat("ż", 100),
		"four byte characters":  strings.Repeat("𝕏", 40),
		"words":                 strings.Repeat("word ", 60) + "word",
		"one long word":         strings.Repeat("w", 300),
		"an encoded word":       "tool =?utf-8?q?a=0Ab?=",
		"two encoded words":     "=?utf-8?q?a?= =?utf-8?q?b?=",
		"two spaces":            strings.Repeat("a  b ", 40) + "c",
		"spaces at the ends":    " a ",
		"specials":              `a?b=c_d ż "e"`,
	} {
		header, decoded := subject(t, s)
		if decoded != s {
			t.Errorf("%s: reads back as %q", name, decoded)
		}
		for line := range strings.SplitSeq(strings.TrimSuffix(header, "\r\n"), "\r\n") {
			if len(line) > 78 || strings.ContainsAny(line, "\r\n") || strings.TrimSpace(line) == "" {
				t.Errorf("%s: a line of %d characters: %q", name, len(line), line)
			}
			// RFC 2047 has each word decoded alone, so none may hold half a letter.
			if part, err := new(mime.WordDecoder).DecodeHeader(line); err != nil || !utf8.ValidString(part) {
				t.Errorf("%s: a line that reads as %q, %v", name, part, err)
			}
		}
	}
	for s, want := range map[string]string{
		"A title: files.delete": "Subject: A title: files.delete\r\n",
		// 78 characters are one line and 79 two.
		strings.Repeat("a", 60) + " " + strings.Repeat("b", 8): "Subject: " + strings.Repeat("a", 60) + " " + strings.Repeat("b", 8) + "\r\n",
		strings.Repeat("a", 60) + " " + strings.Repeat("b", 9): "Subject: " + strings.Repeat("a", 60) + "\r\n " + strings.Repeat("b", 9) + "\r\n",
		"ż a": "Subject: =?utf-8?q?=C5=BC_a?=\r\n",
	} {
		if got, _ := subject(t, s); got != want {
			t.Errorf("%q\n got %q\nwant %q", s, got, want)
		}
	}
}

// TestEachRecipientIsOneOfTheHeader: ten of the longest addresses each keep a
// line of their own, whole.
func TestEachRecipientIsOneOfTheHeader(t *testing.T) {
	var to []Address
	var want []string
	for _, c := range "0123456789" {
		s := string(c) + strings.Repeat("l", 243) + "@localhost"
		want = append(want, s)
		to = append(to, address(t, s))
	}
	mail, err := Compose(message, address(t, "a@example.com"), to, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := netmail.ReadMessage(bytes.NewReader(mail))
	if err != nil {
		t.Fatal(err)
	}
	list, err := parsed.Header.AddressList("To")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range list {
		got = append(got, a.Address)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the To header reads back as %q", got)
	}
	if !strings.Contains(string(mail), "\r\nTo: "+want[0]+",\r\n "+want[1]+",\r\n ") {
		t.Errorf("the To header is not folded between addresses: %q", mail)
	}
}
