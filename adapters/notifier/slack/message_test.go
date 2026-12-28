package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/internal/notice"
)

func finding(v string) notice.Notice {
	return notice.Notice{
		Source: notice.SourceFinding, TenantID: v, ProjectID: v, FindingID: "fnd-" + strings.Repeat("0", 32),
		Verdict: "FINDING_VERDICT_CONFIRMED", RuleID: v, RuleVersion: v, RunID: v, ProcedureID: v, ProcedureVersion: v,
	}
}

func held(v string) notice.Notice {
	return notice.Notice{
		Source: notice.SourceHeld, TenantID: v, ProjectID: v, ApprovalID: "apr-1",
		ActionDigest: "sha256:" + strings.Repeat("0", 64), ToolName: v, Principal: v, ExpiresAt: "2030-01-02T03:04:05Z",
	}
}

// read is n as the notice reader gives it, so that every message here is one
// a program could be asked for.
func read(t *testing.T, n notice.Notice) notice.Notice {
	t.Helper()
	line, err := notice.MarshalNotice(n)
	if err != nil {
		t.Fatal(err)
	}
	n, err = notice.ReadNotice(line)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func body(t *testing.T, n notice.Notice) []byte {
	t.Helper()
	m, err := notifier.NewMessage(n)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Body(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTheMessageIsSpelledOut pins each source's whole message.
func TestTheMessageIsSpelledOut(t *testing.T) {
	const heldWant = `{"text":"A tool call is held for approval. ntc-9","blocks":[` +
		`{"type":"header","text":{"type":"plain_text","text":"A tool call is held for approval"}},` +
		`{"type":"section","fields":[` +
		`{"type":"plain_text","text":"Tool: v"},{"type":"plain_text","text":"Principal: v"},` +
		`{"type":"plain_text","text":"Expires: 2030-01-02T03:04:05Z"},{"type":"plain_text","text":"Tenant: v"},` +
		`{"type":"plain_text","text":"Project: v"},{"type":"plain_text","text":"Approval: apr-1"},` +
		`{"type":"plain_text","text":"Action digest: sha256:0000000000000000000000000000000000000000000000000000000000000000"}]},` +
		`{"type":"context","elements":[{"type":"plain_text","text":"ntc-9"}]},` +
		`{"type":"section","text":{"type":"plain_text","text":"CLOSING"}}]}`
	const findingWant = `{"text":"A rule has a finding about an agent run. FINDING_VERDICT_CONFIRMED ntc-9","blocks":[` +
		`{"type":"header","text":{"type":"plain_text","text":"A rule has a finding about an agent run"}},` +
		`{"type":"section","fields":[` +
		`{"type":"plain_text","text":"Verdict: FINDING_VERDICT_CONFIRMED"},{"type":"plain_text","text":"Rule: v"},` +
		`{"type":"plain_text","text":"Rule version: v"},{"type":"plain_text","text":"Run: v"},` +
		`{"type":"plain_text","text":"Procedure: v"},{"type":"plain_text","text":"Procedure version: v"},` +
		`{"type":"plain_text","text":"Tenant: v"},{"type":"plain_text","text":"Project: v"},` +
		`{"type":"plain_text","text":"Finding: fnd-00000000000000000000000000000000"}]},` +
		`{"type":"context","elements":[{"type":"plain_text","text":"ntc-9"}]}]}`
	for name, c := range map[string]struct {
		n    notice.Notice
		want string
	}{"held": {held("v"), heldWant}, "finding": {finding("v"), findingWant}} {
		c.n.NoticeID = "ntc-9"
		m, err := notifier.NewMessage(c.n)
		if err != nil {
			t.Fatal(err)
		}
		if name == "held" {
			if !strings.HasPrefix(m.Closing, "Nothing in this message approves or denies the call.") {
				t.Errorf("a held message ends with %q", m.Closing)
			}
			m.Closing = "CLOSING"
		}
		if got, err := Body(m); err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n got %s\nwant %s", name, err, got, c.want)
		}
	}
}

// markupHolding lists each string of the message that holds what and stands
// anywhere but in the text of a plain_text object.
func markupHolding(t *testing.T, message []byte, what string) (markup []string, plain int) {
	t.Helper()
	var v any
	if err := json.Unmarshal(message, &v); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for name, member := range v {
				if s, ok := member.(string); ok && name == "text" && v["type"] == "plain_text" {
					plain += min(strings.Count(s, what), 1)
					continue
				}
				walk(path+" member", name)
				walk(path+"."+name, member)
			}
		case []any:
			for i, element := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), element)
			}
		case string:
			if strings.Contains(v, what) {
				markup = append(markup, path+": "+v)
			}
		}
	}
	walk("", v)
	return markup, plain
}

// TestTheCheckForMarkupFindsIt is the control of the tests below.
func TestTheCheckForMarkupFindsIt(t *testing.T) {
	for _, message := range []string{
		`{"text":"<!channel>"}`,
		`{"blocks":[{"type":"section","text":{"type":"mrkdwn","text":"a <!channel>"}}]}`,
		`{"blocks":[{"type":"section","text":{"type":"plain_text","text":"a","url":"<!channel>"}}]}`,
		`{"blocks":[{"<!channel>":1}]}`,
	} {
		if markup, _ := markupHolding(t, []byte(message), "<!channel>"); len(markup) != 1 {
			t.Errorf("%s: found %q", message, markup)
		}
	}
}

// TestAFreeValueIsNeverMarkup plants markup in each free value alone, so one
// value in the wrong place is not hidden by the others.
func TestAFreeValueIsNeverMarkup(t *testing.T) {
	for _, planted := range []string{"<!channel>", "<@U1>", "<https://x|y>", "*bold* `code`", "https://x.example"} {
		sources := map[string]func(at int) notice.Notice{
			"held": func(at int) notice.Notice {
				n := held("v")
				*[]*string{&n.TenantID, &n.ProjectID, &n.ToolName, &n.Principal}[at] = planted
				return n
			},
			"finding": func(at int) notice.Notice {
				n := finding("v")
				*[]*string{&n.TenantID, &n.ProjectID, &n.RuleID, &n.RuleVersion, &n.RunID, &n.ProcedureID, &n.ProcedureVersion}[at] = planted
				return n
			},
		}
		for source, members := range map[string]int{"held": 4, "finding": 7} {
			for at := range members {
				markup, plain := markupHolding(t, body(t, read(t, sources[source](at))), planted)
				if len(markup) != 0 || plain != 1 {
					t.Errorf("%s in free value %d of a %s notice: markup %q, %d plain_text, want none and 1", planted, at, source, markup, plain)
				}
			}
		}
	}
}

// TestNoFixedTextIsMarkupOrALink: the closing words hold a "<" of their own,
// and no text of a message leads anywhere.
func TestNoFixedTextIsMarkupOrALink(t *testing.T) {
	for _, n := range []notice.Notice{held("v"), finding("v")} {
		b := body(t, read(t, n))
		want := map[string]int{notice.SourceHeld: 1}[n.Source]
		if markup, plain := markupHolding(t, b, "<"); len(markup) != 0 || plain != want {
			t.Errorf("a %s message holds a < as markup %q and in %d plain_text, want none and %d", n.Source, markup, plain, want)
		}
		for _, link := range []string{"://", "www.", `"url"`, `"mrkdwn"`} {
			if bytes.Contains(b, []byte(link)) {
				t.Errorf("a %s message holds %s: %s", n.Source, link, b)
			}
		}
	}
}

// TestTheMessageIsAtMost16KiB: 16384 bytes are built and 16385 refused as
// something never sent.
func TestTheMessageIsAtMost16KiB(t *testing.T) {
	message := func(n int) notifier.Message {
		return notifier.Message{NoticeID: "ntc-1", Title: "t", Values: []notifier.Value{{Label: "Tool", Text: strings.Repeat("a", n)}}}
	}
	empty, err := Body(message(0))
	if err != nil {
		t.Fatal(err)
	}
	rest := 16384 - len(empty)
	if b, err := Body(message(rest)); err != nil || len(b) != 16384 {
		t.Errorf("16384 bytes: %d built, %v", len(b), err)
	}
	if b, err := Body(message(rest + 1)); !errors.Is(err, ErrTooLarge) || b != nil || notifier.ExitStatus(err) != 2 {
		t.Errorf("16385 bytes: %d built, %v, want ErrTooLarge and exit 2", len(b), err)
	}
}

// TestEveryNoticeTheReaderTakesFits: with each free value as long as the
// reader takes and of the characters JSON spells longest, a message is within
// the size and within what the documentation allows of each part.
func TestEveryNoticeTheReaderTakesFits(t *testing.T) {
	for _, ch := range []string{"<", `"`, "ż", "😀"} {
		long := strings.Repeat(ch, 1024/len(ch))
		h := held(long)
		h.ApprovalID = strings.Repeat("a", 128)
		for _, n := range []notice.Notice{h, finding(long)} {
			b := body(t, read(t, n))
			var m struct {
				Blocks []struct {
					Type   string
					Text   struct{ Text string }
					Fields []struct{ Text string }
				}
			}
			if err := json.Unmarshal(b, &m); err != nil {
				t.Fatal(err)
			}
			fields := 0
			for _, block := range m.Blocks {
				fields += len(block.Fields)
				limit := map[string]int{"header": 150, "section": 3000}[block.Type]
				if len(block.Text.Text) > limit || len(block.Fields) > 10 {
					t.Errorf("%s of a %s message: %d bytes of text, %d fields", block.Type, n.Source, len(block.Text.Text), len(block.Fields))
				}
				for _, f := range block.Fields {
					if len(f.Text) > 2000 {
						t.Errorf("a field of a %s message holds %d bytes", n.Source, len(f.Text))
					}
				}
			}
			if want := map[string]int{notice.SourceHeld: 7, notice.SourceFinding: 9}[n.Source]; fields != want {
				t.Errorf("a %s message has %d fields, want %d", n.Source, fields, want)
			}
		}
	}
}

// FuzzBody puts any text in every free value: the message is JSON, and what
// it holds outside plain_text objects is what it holds for any other value.
func FuzzBody(f *testing.F) {
	for _, seed := range []string{"<!channel>", "<https://x|y>", `"},{"type":"mrkdwn"`, "a\nb", "\xff", "\u2028", strings.Repeat("ż", 600)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, c := range []struct {
			of    func(string) notice.Notice
			plain int
		}{{held, 10}, {finding, 11}} {
			got, plain := outsidePlainText(t, c.of(v))
			want, _ := outsidePlainText(t, c.of("v"))
			if !slices.Equal(got, want) || plain != c.plain {
				t.Fatalf("%q: outside plain_text %q, want %q; %d plain_text, want %d", v, got, want, plain, c.plain)
			}
		}
	})
}

// outsidePlainText is every string of n's message that no plain_text object
// holds, and how many of those objects there are.
func outsidePlainText(t *testing.T, n notice.Notice) ([]string, int) {
	t.Helper()
	markup, plain := markupHolding(t, body(t, n), "")
	slices.Sort(markup)
	return markup, plain
}
