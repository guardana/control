package teams

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/notice"
)

const (
	heldTitle    = "A tool call is held for approval"
	findingTitle = "A rule has a finding about an agent run"
)

func held() notice.Notice {
	return notice.Notice{
		Source: notice.SourceHeld, NoticeID: "ntc-2", TenantID: "tenant-1", ProjectID: "project-1",
		ApprovalID: "apr-1", ActionDigest: "sha256:00", ToolName: "delete_order", Principal: "agent-1",
		ExpiresAt: "2030-01-02T03:04:05Z",
	}
}

func finding() notice.Notice {
	return notice.Notice{
		Source: notice.SourceFinding, NoticeID: "ntc-1", TenantID: "tenant-1", ProjectID: "project-1",
		FindingID: "fnd-1", Verdict: "FINDING_VERDICT_CONFIRMED", RuleID: "rule-1", RuleVersion: "2",
		RunID: "run-1", ProcedureID: "procedure-1", ProcedureVersion: "3",
	}
}

func bodyOf(t testing.TB, n notice.Notice) []byte {
	t.Helper()
	m, err := notifier.NewMessage(n)
	if err != nil {
		t.Fatal(err)
	}
	body, err := Body(m)
	if err != nil {
		t.Fatalf("Body: %v", err)
	}
	return body
}

func decoded(t testing.TB, raw []byte) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return v
}

// placed is one string of a body and where it stands: the member names that
// lead to it, each element of an array under its own "type".
type placed struct{ at, text string }

// walk lists every string and every member name of v, at any depth.
func walk(v any, at string) (texts []placed, names []string) {
	switch v := v.(type) {
	case string:
		return []placed{{at, v}}, nil
	case []any:
		for _, e := range v {
			under := at
			if o, ok := e.(map[string]any); ok {
				if kind, ok := o["type"].(string); ok {
					under += "/" + kind
				}
			}
			t, n := walk(e, under)
			texts, names = append(texts, t...), append(names, n...)
		}
	case map[string]any:
		for name, e := range v {
			t, n := walk(e, at+"/"+name)
			texts, names = append(texts, t...), append(append(names, name), n...)
		}
	}
	return texts, names
}

const (
	inTextBlock = "/attachments/content/body/TextBlock/text"
	inTextRun   = "/attachments/content/body/RichTextBlock/inlines/TextRun/text"
)

// at is the texts of texts that stand at one place, in their order.
func at(texts []placed, place string) []string {
	var found []string
	for _, p := range texts {
		if p.at == place {
			found = append(found, p.text)
		}
	}
	return found
}

// TestAHeldCallIsThisCard spells the whole body out.
func TestAHeldCallIsThisCard(t *testing.T) {
	value := func(label, text string) string {
		return `{"type":"RichTextBlock","inlines":[{"type":"TextRun","text":"` + label + `: ","weight":"Bolder"},{"type":"TextRun","text":"` + text + `"}]}`
	}
	want := `{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive","contentUrl":null,"content":{` +
		`"$schema":"http://adaptivecards.io/schemas/adaptive-card.json","type":"AdaptiveCard","version":"1.2","body":[` +
		strings.Join([]string{
			`{"type":"TextBlock","text":"A tool call is held for approval","weight":"Bolder","wrap":true}`,
			value("Tool", "delete_order"), value("Principal", "agent-1"), value("Expires", "2030-01-02T03:04:05Z"),
			value("Tenant", "tenant-1"), value("Project", "project-1"), value("Approval", "apr-1"),
			value("Action digest", "sha256:00"), value("Notice", "ntc-2"),
			`{"type":"RichTextBlock","inlines":[{"type":"TextRun","text":"Nothing in this message approves or denies the call. ` +
				"To review it, run `" + brand.CLI + " approvals list \\u003capprovals directory\\u003e` where the plane runs, or open the console page there.\"}]}",
		}, ",") + `]}}]}`
	if got := string(bodyOf(t, held())); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestAFindingHasOneRichTextBlockForEachValue, the notice id last and no
// closing words.
func TestAFindingHasOneRichTextBlockForEachValue(t *testing.T) {
	texts, _ := walk(decoded(t, bodyOf(t, finding())), "")
	if got := at(texts, inTextBlock); !slices.Equal(got, []string{findingTitle}) {
		t.Errorf("the TextBlocks hold %q", got)
	}
	want := []string{
		"Verdict: ", "FINDING_VERDICT_CONFIRMED", "Rule: ", "rule-1", "Rule version: ", "2", "Run: ", "run-1",
		"Procedure: ", "procedure-1", "Procedure version: ", "3", "Tenant: ", "tenant-1", "Project: ", "project-1",
		"Finding: ", "fnd-1", "Notice: ", "ntc-1",
	}
	if got := at(texts, inTextRun); !slices.Equal(got, want) {
		t.Errorf("the text runs hold %q\nwant %q", got, want)
	}
	var blocks int
	for _, p := range texts {
		if p.at == "/attachments/content/body/RichTextBlock/type" {
			blocks++
		}
	}
	if blocks != 10 {
		t.Errorf("%d RichTextBlocks for 9 values and the notice id", blocks)
	}
}

// TestTheEnvelopeIsTheDocumentedOne: around the card's own blocks, a body is
// the example at https://learn.microsoft.com/en-us/connectors/teams/ member
// for member. That page is all it was held to; no service has read it.
func TestTheEnvelopeIsTheDocumentedOne(t *testing.T) {
	raw, err := os.ReadFile("testdata/documented-message.json")
	if err != nil {
		t.Fatal(err)
	}
	envelope := func(body []byte) map[string]any {
		v := decoded(t, body)
		attachments, _ := v["attachments"].([]any)
		if len(attachments) != 1 {
			t.Fatalf("%d attachments in %s", len(attachments), body)
		}
		attachment, _ := attachments[0].(map[string]any)
		card, _ := attachment["content"].(map[string]any)
		if blocks, _ := card["body"].([]any); len(blocks) == 0 {
			t.Fatalf("no card with blocks in %s", body)
		}
		delete(card, "body")
		return v
	}
	want := envelope(raw)
	for _, n := range []notice.Notice{held(), finding()} {
		if got := envelope(bodyOf(t, n)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v\nwant %v", n.Source, got, want)
		}
	}
}

// freeMembers are the members whose text an outsider may have chosen.
var freeMembers = map[string][]string{
	notice.SourceHeld:    {"TenantID", "ProjectID", "ToolName", "Principal"},
	notice.SourceFinding: {"TenantID", "ProjectID", "RuleID", "RuleVersion", "RunID", "ProcedureID", "ProcedureVersion"},
}

// TestMarkupInAFreeValueStaysInATextRun: a TextBlock reads Markdown and a
// TextRun does not, so markup is found nowhere but in the one run of its
// value, as it was written.
func TestMarkupInAFreeValueStaysInATextRun(t *testing.T) {
	for _, n := range []notice.Notice{held(), finding()} {
		for _, member := range freeMembers[n.Source] {
			for _, markup := range []string{"[a](https://x)", "**b**", "- item"} {
				marked := n
				reflect.ValueOf(&marked).Elem().FieldByName(member).SetString(markup)
				texts, _ := walk(decoded(t, bodyOf(t, marked)), "")
				var hits []placed
				for _, p := range texts {
					if strings.Contains(p.text, markup) {
						hits = append(hits, p)
					}
				}
				if want := []placed{{inTextRun, markup}}; !slices.Equal(hits, want) {
					t.Errorf("%s in %s of a %s notice stands at %v, want %v", markup, member, n.Source, hits, want)
				}
				if got := at(texts, inTextBlock); len(got) != 1 || got[0] != heldTitle && got[0] != findingTitle {
					t.Errorf("%s in %s: the TextBlocks hold %q", markup, member, got)
				}
			}
		}
	}
}

// cardMembers are all the member names a body may have: none of them, as
// "actions", "selectAction" or "url" would, gives a reader something to press.
var cardMembers = []string{
	"$schema", "attachments", "body", "content", "contentType", "contentUrl", "inlines", "text", "type", "version", "weight", "wrap",
}

// TestACardOffersNothingToPress at any depth, for either source.
func TestACardOffersNothingToPress(t *testing.T) {
	for _, n := range []notice.Notice{held(), finding()} {
		_, names := walk(decoded(t, bodyOf(t, n)), "")
		slices.Sort(names)
		if names = slices.Compact(names); !slices.Equal(names, cardMembers) {
			t.Errorf("a %s card has the members %q, want %q", n.Source, names, cardMembers)
		}
	}
}

// TestABodyOf24576BytesIsMadeAnd24577Refused, the length made up by a value
// that is never cut.
func TestABodyOf24576BytesIsMadeAnd24577Refused(t *testing.T) {
	message := func(digest int) notifier.Message {
		n := held()
		n.ActionDigest = strings.Repeat("a", digest)
		m, err := notifier.NewMessage(n)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	short, err := Body(message(1))
	if err != nil {
		t.Fatal(err)
	}
	most := 24576 - len(short) + 1
	if body, err := Body(message(most)); err != nil || len(body) != 24576 {
		t.Errorf("a body to be of 24576 bytes: %d bytes, %v", len(body), err)
	}
	body, err := Body(message(most + 1))
	if !errors.Is(err, ErrTooLarge) || notifier.ExitStatus(err) != 2 || body != nil {
		t.Errorf("a body to be of 24577 bytes: %d bytes, %v (exit %d)", len(body), err, notifier.ExitStatus(err))
	}
}

// TestTheLargestNoticeMakesABodyUnderTheBound: every free value is as long as
// a notice may hold it, whichever characters fill it.
func TestTheLargestNoticeMakesABodyUnderTheBound(t *testing.T) {
	for _, fill := range []string{`"`, `\`, "<", "&", "ż", "\U0001f600", "a"} {
		v := strings.Repeat(fill, 1024/len(fill))
		for _, n := range []notice.Notice{
			{Source: notice.SourceHeld, TenantID: v, ProjectID: v, ToolName: v, Principal: v, ApprovalID: strings.Repeat("a", 128),
				ActionDigest: "sha256:" + strings.Repeat("a", 64), ExpiresAt: "2030-01-02T03:04:05Z"},
			{Source: notice.SourceFinding, TenantID: v, ProjectID: v, RuleID: v, RuleVersion: v, RunID: v, ProcedureID: v, ProcedureVersion: v,
				FindingID: "fnd-" + strings.Repeat("0", 32), Verdict: "FINDING_VERDICT_INDETERMINATE"},
		} {
			line, err := notice.MarshalNotice(n)
			if err != nil {
				t.Fatalf("%q: %v", fill, err)
			}
			read, err := notice.ReadNotice(line)
			if err != nil {
				t.Fatalf("%q is no value a notice may hold: %v", fill, err)
			}
			body := bodyOf(t, read)
			if len(body) >= 24576 || !strings.Contains(string(body), read.NoticeID) {
				t.Errorf("a %s notice of %q makes a body of %d bytes", n.Source, fill, len(body))
			}
			t.Logf("%s, %q: %d bytes", n.Source, fill, len(body))
		}
	}
}

// TestAnyTwoHundredIsTaken and nothing else is; a refusal does not repeat the
// answer.
func TestAnyTwoHundredIsTaken(t *testing.T) {
	for status, taken := range map[int]bool{
		199: false, 200: true, 202: true, 204: true, 299: true, 300: false, 302: false, 400: false, 429: false, 500: false,
	} {
		err := Taken(notifier.Answer{Status: status, Body: []byte("bodymarker"), Whole: true})
		if (err == nil) != taken {
			t.Errorf("status %d: %v, want taken %v", status, err, taken)
		}
		if err != nil && (notifier.ExitStatus(err) != 1 || strings.Contains(err.Error(), "bodymarker") ||
			!strings.HasSuffix(err.Error(), "; the message may have been taken")) {
			t.Errorf("status %d: %v (exit %d)", status, err, notifier.ExitStatus(err))
		}
	}
	if err := Taken(notifier.Answer{Status: 202}); err != nil {
		t.Errorf("a 202 whose body was cut short: %v", err)
	}
}

// FuzzBody holds a value in every member to the card's shape: the title alone
// stands in a TextBlock, no member is added, and the value's run is what the
// message says.
func FuzzBody(f *testing.F) {
	for _, seed := range []string{"delete_order", "[a](https://x)", "**b**", "- item", `","actions":[{"type":"Action.OpenUrl"}],"x":"`, "a\nb", "\xff", "\u2028", "</script>"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if len(v) > 1024 {
			return
		}
		n := notice.Notice{Source: notice.SourceHeld, NoticeID: v, TenantID: v, ProjectID: v, ApprovalID: v,
			ActionDigest: v, ToolName: v, Principal: v, ExpiresAt: v}
		m, err := notifier.NewMessage(n)
		if err != nil {
			t.Fatal(err)
		}
		body, err := Body(m)
		if errors.Is(err, ErrTooLarge) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		texts, names := walk(decoded(t, body), "")
		if got := at(texts, inTextBlock); !slices.Equal(got, []string{heldTitle}) {
			t.Fatalf("the TextBlocks hold %q", got)
		}
		slices.Sort(names)
		if names = slices.Compact(names); !slices.Equal(names, cardMembers) {
			t.Fatalf("the members are %q", names)
		}
		if runs := at(texts, inTextRun); len(runs) != 17 || runs[1] != m.Values[0].Text {
			t.Fatalf("the runs are %q, want the tool as %q", runs, m.Values[0].Text)
		}
	})
}
