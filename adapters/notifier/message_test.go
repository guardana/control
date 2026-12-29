package notifier

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/guardana/control/internal/notice"
)

func finding() notice.Notice {
	return notice.Notice{
		Source: notice.SourceFinding, NoticeID: "ntc-1", TenantID: "tenant-1", ProjectID: "project-1",
		FindingID: "fnd-1", Verdict: "FINDING_VERDICT_CONFIRMED", RuleID: "rule-1", RuleVersion: "2",
		RunID: "run-1", ProcedureID: "procedure-1", ProcedureVersion: "3",
	}
}

func held() notice.Notice {
	return notice.Notice{
		Source: notice.SourceHeld, NoticeID: "ntc-2", TenantID: "tenant-1", ProjectID: "project-1",
		ApprovalID: "apr-1", ActionDigest: "sha256:00", ToolName: "delete_order", Principal: "agent-1",
		ExpiresAt: "2030-01-02T03:04:05Z",
	}
}

func worded(t *testing.T, n notice.Notice) Message {
	t.Helper()
	m, err := NewMessage(n)
	if err != nil {
		t.Fatalf("NewMessage: %v", err)
	}
	return m
}

func text(t *testing.T, m Message, label string) string {
	t.Helper()
	for _, v := range m.Values {
		if v.Label == label {
			return v.Text
		}
	}
	t.Fatalf("no value is labelled %q", label)
	return ""
}

// TestANoticeIsWorded holds both sources to every member under its label.
func TestANoticeIsWorded(t *testing.T) {
	for name, c := range map[string]struct {
		n    notice.Notice
		want Message
	}{
		"a finding": {finding(), Message{
			NoticeID: "ntc-1", Title: "A rule has a finding about an agent run",
			Verdict: "FINDING_VERDICT_CONFIRMED", About: "rule-1",
			Values: []Value{
				{"Verdict", "FINDING_VERDICT_CONFIRMED"}, {"Rule", "rule-1"}, {"Rule version", "2"},
				{"Run", "run-1"}, {"Procedure", "procedure-1"}, {"Procedure version", "3"},
				{"Tenant", "tenant-1"}, {"Project", "project-1"}, {"Finding", "fnd-1"},
			},
		}},
		"a held call": {held(), Message{
			NoticeID: "ntc-2", Title: "A tool call is held for approval", About: "delete_order", Closing: closingHeld,
			Values: []Value{
				{"Tool", "delete_order"}, {"Principal", "agent-1"}, {"Expires", "2030-01-02T03:04:05Z"},
				{"Tenant", "tenant-1"}, {"Project", "project-1"}, {"Approval", "apr-1"},
				{"Action digest", "sha256:00"},
			},
		}},
	} {
		if got := worded(t, c.n); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
	}
}

// TestAHeldMessageLeadsToTheReviewAndHoldsNoLink: the closing words approve
// nothing and say where to look, and no fixed text of either source is a link.
func TestAHeldMessageLeadsToTheReviewAndHoldsNoLink(t *testing.T) {
	closing := worded(t, held()).Closing
	for _, want := range []string{"Nothing in this message approves or denies the call.", " approvals list <approvals directory>`", "open the console page there."} {
		if !strings.Contains(closing, want) {
			t.Errorf("the closing words %q lack %q", closing, want)
		}
	}
	for _, n := range []notice.Notice{finding(), held()} {
		m := worded(t, n)
		fixed := []string{m.Title, m.Closing}
		for _, v := range m.Values {
			fixed = append(fixed, v.Label)
		}
		if all := strings.Join(fixed, "\n"); strings.Contains(all, "://") || strings.Contains(all, "www.") {
			t.Errorf("a fixed text of a %s notice holds a link: %q", n.Source, all)
		}
	}
}

func TestANoticeOfAnotherSourceIsRefused(t *testing.T) {
	for _, source := range []string{"", "other", "Held"} {
		n := held()
		n.Source = source
		if m, err := NewMessage(n); !errors.Is(err, ErrSource) || !reflect.DeepEqual(m, Message{}) {
			t.Errorf("source %q: %+v, %v, want ErrSource and no message", source, m, err)
		}
	}
}

// TestAFreeValueIsCutPast256Bytes: 256 bytes are whole, 257 are cut and say
// how long the value is, and a cut that would fall inside a character leaves
// that character out.
func TestAFreeValueIsCutPast256Bytes(t *testing.T) {
	a := strings.Repeat("a", 256)
	for name, c := range map[string]struct{ value, want string }{
		"256 bytes":                    {a, a},
		"257 bytes":                    {a + "a", a + " [cut, 257 bytes]"},
		"1024 bytes":                   {strings.Repeat("a", 1024), a + " [cut, 1024 bytes]"},
		"a two-byte character ends it": {a[:254] + "ż", a[:254] + "ż"},
		"a two-byte character across":  {a[:255] + "ż", a[:255] + " [cut, 257 bytes]"},
		"a four-byte character across": {a[:253] + "😀", a[:253] + " [cut, 257 bytes]"},
		"a character whole before it":  {a[:254] + "żb", a[:254] + "ż [cut, 257 bytes]"},
	} {
		n := held()
		n.ToolName = c.value
		got := text(t, worded(t, n), "Tool")
		if got != c.want || !utf8.ValidString(got) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestEveryFreeValueIsCutAndNoOtherIs plants 300 bytes in every member.
func TestEveryFreeValueIsCutAndNoOtherIs(t *testing.T) {
	long := strings.Repeat("a", 300)
	whole := map[string]bool{"Verdict": true, "Finding": true, "Expires": true, "Approval": true, "Action digest": true}
	for _, source := range []string{notice.SourceFinding, notice.SourceHeld} {
		m := worded(t, filled(source, long))
		if m.NoticeID != long || (m.Verdict != "" && m.Verdict != long) {
			t.Errorf("%s: the notice id or the verdict was cut", source)
		}
		if want := long[:64] + " [cut, 300 bytes]"; m.About != want {
			t.Errorf("%s: About %q, want %q", source, m.About, want)
		}
		for _, v := range m.Values {
			want := long[:256] + " [cut, 300 bytes]"
			if whole[v.Label] {
				want = long
			}
			if v.Text != want {
				t.Errorf("%s: %s is %q, want %q", source, v.Label, v.Text, want)
			}
		}
	}
}

// filled is a notice of source with v in every other member.
func filled(source, v string) notice.Notice {
	var n notice.Notice
	fields := reflect.ValueOf(&n).Elem()
	for i := range fields.NumField() {
		fields.Field(i).SetString(v)
	}
	n.Source = source
	return n
}

// TestNoControlCharacterReachesAMessage plants each in every member: none
// reaches a text as itself, and what stands for it is one spelling.
func TestNoControlCharacterReachesAMessage(t *testing.T) {
	for bad, want := range map[string]string{
		"\n": `\u000a`, "\r": `\u000d`, "\x00": `\u0000`, "\x1b": `\u001b`, "\x7f": `\u007f`, "\u0085": `\u0085`,
		"\u202e": `\u202e`, "\u2028": `\u2028`, "\u2029": `\u2029`, "\u200b": `\u200b`, "\u00a0": `\u00a0`,
		"\U000e0001": `\U000e0001`, "\xff": `\xff`, "\xc5": `\xc5`,
	} {
		for _, source := range []string{notice.SourceFinding, notice.SourceHeld} {
			m := worded(t, filled(source, "a b"+bad+"żc"))
			texts := map[string]string{"the notice id": m.NoticeID, "About": m.About}
			if source == notice.SourceFinding {
				texts["the verdict"] = m.Verdict
			}
			for _, v := range m.Values {
				texts[v.Label] = v.Text
			}
			for where, got := range texts {
				if got != "a b"+want+"żc" {
					t.Errorf("%q in a %s notice: %s is %q", bad, source, where, got)
				}
			}
			if strings.Contains(m.Title+m.Closing, bad) {
				t.Errorf("%q in a %s notice reached the title or the closing words", bad, source)
			}
		}
	}
}

// TestACutIsMadeBeforeTheEscape: the length named is the notice's own, and no
// escape is cut in two.
func TestACutIsMadeBeforeTheEscape(t *testing.T) {
	n := held()
	n.ToolName = strings.Repeat("a", 255) + "\nb"
	if got, want := text(t, worded(t, n), "Tool"), strings.Repeat("a", 255)+`\u000a [cut, 257 bytes]`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestANoticeTheReaderTakesIsWordedAsItIs: a line the reader takes needs no
// escape, so a message shows its members as they are.
func TestANoticeTheReaderTakesIsWordedAsItIs(t *testing.T) {
	line, err := notice.MarshalNotice(notice.Notice{
		Source: notice.SourceHeld, TenantID: "tenant-ż", ProjectID: "project 1", ApprovalID: "apr-1",
		ActionDigest: "sha256:" + strings.Repeat("0", 64), ToolName: `<!channel> [a](https://x) "\`, Principal: "agent-1",
		ExpiresAt: "2030-01-02T03:04:05Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	n, err := notice.ReadNotice(line)
	if err != nil {
		t.Fatal(err)
	}
	m := worded(t, n)
	for label, want := range map[string]string{"Tool": `<!channel> [a](https://x) "\`, "Tenant": "tenant-ż", "Project": "project 1"} {
		if got := text(t, m, label); got != want {
			t.Errorf("%s is %q, want %q", label, got, want)
		}
	}
}

func FuzzMessage(f *testing.F) {
	for _, seed := range []string{"delete_order", "a\nb", "\xff\xfe", strings.Repeat("ż", 200), strings.Repeat("\x80", 300), "\u202e"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, source := range []string{notice.SourceFinding, notice.SourceHeld} {
			m, err := NewMessage(filled(source, v))
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range m.Values {
				if !utf8.ValidString(value.Text) || strings.ContainsAny(value.Text, "\n\r\x00\x1b\u202e\u2028") {
					t.Fatalf("%s is %q", value.Label, value.Text)
				}
			}
		}
	})
}
