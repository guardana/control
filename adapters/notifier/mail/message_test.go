package mail

import (
	"bytes"
	"errors"
	"io"
	"mime/quotedprintable"
	netmail "net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/internal/notice"
)

var at = time.Date(2030, 1, 2, 4, 4, 5, 0, time.FixedZone("", 3600))

func compose(t testing.TB, n notice.Notice) []byte {
	t.Helper()
	m, err := notifier.NewMessage(n)
	if err != nil {
		t.Fatal(err)
	}
	mail, err := Compose(m, address(t, "plane@mail.example.com"), []Address{address(t, "a@example.com"), address(t, "b@example.com")}, at)
	if err != nil {
		t.Fatal(err)
	}
	return mail
}

func held(v string) notice.Notice {
	return notice.Notice{
		Source: notice.SourceHeld, NoticeID: "ntc-0123456789abcdef0123456789abcdef", TenantID: v, ProjectID: v, ApprovalID: "apr-1",
		ActionDigest: "sha256:" + strings.Repeat("0", 64), ToolName: v, Principal: v, ExpiresAt: "2030-01-02T03:04:05Z",
	}
}

func finding(v string) notice.Notice {
	return notice.Notice{
		Source: notice.SourceFinding, NoticeID: "ntc-0123456789abcdef0123456789abcdef", TenantID: v, ProjectID: v,
		FindingID: "fnd-" + strings.Repeat("0", 32), Verdict: "FINDING_VERDICT_CONFIRMED",
		RuleID: v, RuleVersion: v, RunID: v, ProcedureID: v, ProcedureVersion: v,
	}
}

// TestTheMailIsSpelledOut pins each source's whole mail.
func TestTheMailIsSpelledOut(t *testing.T) {
	const heldWant = "From: plane@mail.example.com\r\n" +
		"To: a@example.com, b@example.com\r\n" +
		"Subject: A tool call is held for approval: v\r\n" +
		"Date: Wed, 02 Jan 2030 03:04:05 +0000\r\n" +
		"Message-ID: <ntc-0123456789abcdef0123456789abcdef@mail.example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"Auto-Submitted: auto-generated\r\n" +
		"\r\n" +
		"A tool call is held for approval\r\n" +
		"\r\n" +
		"Tool: v\r\n" +
		"Principal: v\r\n" +
		"Expires: 2030-01-02T03:04:05Z\r\n" +
		"Tenant: v\r\n" +
		"Project: v\r\n" +
		"Approval: apr-1\r\n" +
		"Action digest: sha256:00000000000000000000000000000000000000000000000000000=\r\n" +
		"00000000000\r\n" +
		"Notice: ntc-0123456789abcdef0123456789abcdef\r\n" +
		"\r\n" +
		"CLOSING\r\n"
	m, err := notifier.NewMessage(held("v"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(m.Closing, "Nothing in this message approves or denies the call.") {
		t.Errorf("a held message ends with %q", m.Closing)
	}
	m.Closing = "CLOSING"
	got, err := Compose(m, address(t, "plane@mail.example.com"), []Address{address(t, "a@example.com"), address(t, "b@example.com")}, at)
	if err != nil || string(got) != heldWant {
		t.Errorf("held: %v\n got %q\nwant %q", err, got, heldWant)
	}
	const findingWant = "A rule has a finding about an agent run\n\n" +
		"Verdict: FINDING_VERDICT_CONFIRMED\nRule: ż=20\nRule version: ż=20\nRun: ż=20\nProcedure: ż=20\nProcedure version: ż=20\n" +
		"Tenant: ż=20\nProject: ż=20\nFinding: fnd-00000000000000000000000000000000\nNotice: ntc-0123456789abcdef0123456789abcdef\n"
	mail := compose(t, finding("ż=20"))
	if got := body(t, mail); got != findingWant {
		t.Errorf("finding\n got %q\nwant %q", got, findingWant)
	}
	if got := decodedSubject(t, mail); got != "A rule has a finding about an agent run: ż=20" {
		t.Errorf("finding: the subject is %q", got)
	}
}

// body is the mail's text as a reader sees it.
func body(t testing.TB, mail []byte) string {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(mail))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(quotedprintable.NewReader(parsed.Body))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

// TestARepeatCarriesTheSameMessageID: two mails of one notice at different
// times differ in the date alone, and another notice has another id.
func TestARepeatCarriesTheSameMessageID(t *testing.T) {
	id := func(m notifier.Message, from string, date time.Time) string {
		mail, err := Compose(m, address(t, from), []Address{address(t, "b@example.com")}, date)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := netmail.ReadMessage(bytes.NewReader(mail))
		if err != nil {
			t.Fatal(err)
		}
		return parsed.Header.Get("Message-Id") + " " + parsed.Header.Get("Date")
	}
	other := message
	other.NoticeID = "ntc-2"
	for _, c := range []struct {
		m    notifier.Message
		from string
		date time.Time
		want string
	}{
		{message, "a@example.com", at, "<ntc-1@example.com> Wed, 02 Jan 2030 03:04:05 +0000"},
		{message, "a@example.com", at.Add(time.Hour), "<ntc-1@example.com> Wed, 02 Jan 2030 04:04:05 +0000"},
		{other, "a@other.example", at, "<ntc-2@other.example> Wed, 02 Jan 2030 03:04:05 +0000"},
	} {
		if got := id(c.m, c.from, c.date); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// TestAMailOf16384BytesIsSentAnd16385IsRefused, and the longest a notice
// gives, to ten of the longest addresses, is under that.
func TestAMailOf16384BytesIsSentAnd16385IsRefused(t *testing.T) {
	from, to := address(t, "a@example.com"), []Address{address(t, "b@example.com")}
	m := message
	m.Values = nil
	empty, err := Compose(m, from, to, at)
	if err != nil {
		t.Fatal(err)
	}
	// Lines of one character take three bytes each, and no soft break.
	fill := 16384 - len(empty)
	m.Closing = strings.Repeat("a\n", (fill-4)/3) + strings.Repeat("b", (fill-4)%3)
	if mail, err := Compose(m, from, to, at); err != nil || len(mail) != 16384 {
		t.Errorf("%d bytes, %v, want 16384", len(mail), err)
	}
	m.Closing += "b"
	if mail, err := Compose(m, from, to, at); !errors.Is(err, ErrTooLarge) || mail != nil || notifier.ExitStatus(err) != 2 {
		t.Errorf("one byte more: %d bytes, %v, want ErrTooLarge", len(mail), err)
	}
	long := address(t, strings.Repeat("l", 244)+"@localhost")
	for _, n := range []notice.Notice{held(strings.Repeat("ż", 512)), finding(strings.Repeat("ż", 512))} {
		m, err := notifier.NewMessage(n)
		if err != nil {
			t.Fatal(err)
		}
		if mail, err := Compose(m, long, slices.Repeat([]Address{long}, 10), at); err != nil {
			t.Errorf("the longest %s: %d bytes, %v", n.Source, len(mail), err)
		}
	}
}

// FuzzMessage: whatever a notice's free values hold, net/mail reads back the
// headers that were written and no other, each on lines of its own, and the
// text holds each value.
func FuzzMessage(f *testing.F) {
	for _, v := range []string{"files.delete", strings.Repeat("ż", 100), "=?utf-8?q?a?=", "a\r\nBcc: c@example.com", ".", "a  b", "\xff\x00\u202e", "=0D=0A.\r\n"} {
		f.Add(v, "agent-1")
		f.Add("tool", v)
	}
	f.Fuzz(func(t *testing.T, tool, principal string) {
		n := held("v")
		n.ToolName, n.Principal = tool, principal
		m, err := notifier.NewMessage(n)
		if err != nil {
			t.Fatal(err)
		}
		mail := compose(t, n)
		holdsTheHeaders(t, mail)
		if got := decodedSubject(t, mail); got != "A tool call is held for approval: "+m.About {
			t.Errorf("the subject reads back as %q, want %q at its end", got, m.About)
		}
		if got := body(t, mail); !strings.Contains(got, "\nTool: "+m.Values[0].Text+"\nPrincipal: "+m.Values[1].Text+"\nExpires: ") {
			t.Errorf("the text is %q", got)
		}
		for line := range strings.SplitSeq(string(mail), "\r\n") {
			if len(line) > 78 || strings.ContainsAny(line, "\r\n") {
				t.Errorf("a line of %d characters: %q", len(line), line)
			}
		}
	})
}

// holdsTheHeaders holds a mail of compose to the headers it always has, each
// once, and to no other but the subject.
func holdsTheHeaders(t *testing.T, mail []byte) {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(mail))
	if err != nil {
		t.Fatalf("%q: %v", mail, err)
	}
	want := map[string]string{
		"From": "plane@mail.example.com", "To": "a@example.com, b@example.com", "Date": "Wed, 02 Jan 2030 03:04:05 +0000",
		"Message-Id": "<ntc-0123456789abcdef0123456789abcdef@mail.example.com>", "Mime-Version": "1.0",
		"Content-Type": "text/plain; charset=utf-8", "Content-Transfer-Encoding": "quoted-printable", "Auto-Submitted": "auto-generated",
	}
	for name, value := range want {
		if got := parsed.Header[name]; len(got) != 1 || got[0] != value {
			t.Errorf("%s is %q, want %q", name, got, value)
		}
	}
	if len(parsed.Header) != len(want)+1 || len(parsed.Header["Subject"]) != 1 {
		t.Errorf("the headers are %q", parsed.Header)
	}
}
