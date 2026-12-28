package notifiersuite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/guardana/control/internal/notice"
)

// ruleBuilt is the group of the cases built here: written out in the case
// file they would be hundreds of lines and one of a mebibyte.
const ruleBuilt = "built"

const maxValueBytes = 1024

// longLineBytes is the length, newline included, of a line no notice reaches.
const longLineBytes = 1 << 20

func sampleHeld() (line []byte, id string, err error) {
	return marshal(notice.Notice{Source: notice.SourceHeld, TenantID: "tenant-1", ProjectID: "proj-1",
		ApprovalID: "WAITING", ActionDigest: "sha256:" + strings.Repeat("a", 64),
		ToolName: "files.delete", Principal: "agent-1", ExpiresAt: "2030-01-02T15:04:05Z"})
}

func sampleFinding() (line []byte, id string, err error) {
	return marshal(notice.Notice{Source: notice.SourceFinding, TenantID: "tenant-1", ProjectID: "proj-1",
		FindingID: "fnd-" + strings.Repeat("0", 32), Verdict: "FINDING_VERDICT_CONFIRMED",
		RuleID: "REQUIRED_STEP_SKIPPED", RuleVersion: "1", RunID: "run-1", ProcedureID: "procedure-1", ProcedureVersion: "1"})
}

func marshal(n notice.Notice) ([]byte, string, error) {
	line, err := notice.MarshalNotice(n)
	if err != nil {
		return nil, "", badSuite("building a notice: %w", err)
	}
	read, err := notice.ReadNotice(line)
	if err != nil {
		return nil, "", badSuite("building a notice: %w", err)
	}
	return line, read.NoticeID, nil
}

// builtCases are the notices at the edge of what a reader takes and the
// input that must reach no service.
func builtCases() ([]planned, error) {
	held, _, err := sampleHeld()
	if err != nil {
		return nil, err
	}
	finding, _, err := sampleFinding()
	if err != nil {
		return nil, err
	}
	cases, err := largest()
	if err != nil {
		return nil, err
	}
	refuse := func(name string, input []byte) {
		cases = append(cases, planned{rule: ruleBuilt, name: name, input: input, want: wantRefused, does: doesTake})
	}
	refuse("no input", nil)
	refuse("two notices", slices.Concat(held, finding))
	for _, sample := range []struct {
		source, free string
		line         []byte
	}{{notice.SourceHeld, "tool_name", held}, {notice.SourceFinding, "rule_id", finding}} {
		members, err := membersOf(sample.line)
		if err != nil {
			return nil, err
		}
		refuse(fmt.Sprintf("a %s of 1025 bytes", sample.free), spell(members, sample.free, strings.Repeat("a", maxValueBytes+1), false))
		for _, m := range members {
			for _, ch := range unprintable {
				value := m.value[:1] + ch.text + m.value[1:]
				refuse(fmt.Sprintf("%s in %s of a %s notice", ch.name, m.name, sample.source), spell(members, m.name, value, false))
				refuse(fmt.Sprintf("%s written as an escape in %s of a %s notice", ch.name, m.name, sample.source), spell(members, m.name, value, true))
			}
		}
	}
	members, err := membersOf(held)
	if err != nil {
		return nil, err
	}
	rest := len(spell(members, "tool_name", "", false))
	refuse("a line of one mebibyte", spell(members, "tool_name", strings.Repeat("a", longLineBytes-rest), false))
	for _, c := range cases {
		if err := c.agree(); err != nil {
			return nil, badSuite("%s/%s: %w", c.rule, c.name, err)
		}
	}
	return cases, nil
}

// largest are the longest lines the port has: every value its emitter does
// not choose is as long as the port lets it be, in characters the line
// spells with two bytes.
func largest() ([]planned, error) {
	free := strings.Repeat(`"`, maxValueBytes)
	var cases []planned
	for _, n := range []notice.Notice{
		{Source: notice.SourceHeld, TenantID: free, ProjectID: free, ApprovalID: strings.Repeat("a", 128),
			ActionDigest: "sha256:" + strings.Repeat("a", 64), ToolName: free, Principal: free, ExpiresAt: "2030-01-02T15:04:05Z"},
		{Source: notice.SourceFinding, TenantID: free, ProjectID: free, FindingID: "fnd-" + strings.Repeat("0", 32),
			Verdict: "FINDING_VERDICT_CONFIRMED", RuleID: free, RuleVersion: free, RunID: free, ProcedureID: free, ProcedureVersion: free},
	} {
		line, id, err := marshal(n)
		if err != nil {
			return nil, err
		}
		cases = append(cases, planned{rule: ruleBuilt, name: "the largest " + n.Source + " notice", input: line,
			noticeID: id, want: wantTaken, does: doesTake})
	}
	return cases, nil
}

// unprintable are the characters that would end a line, move a terminal or
// turn a message's text around.
var unprintable = []struct{ name, text, escape string }{
	{"CR", "\r", `\r`},
	{"LF", "\n", `\n`},
	{"CRLF", "\r\n", `\r\n`},
	{"NUL", "\x00", `\u0000`},
	{"ESC", "\x1b", `\u001b`},
	{"U+202E", "\u202e", `\u202e`},
	{"U+2028", "\u2028", `\u2028`},
}

type memberValue struct{ name, value string }

// membersOf reads a line's members in the order it spells them.
func membersOf(line []byte) ([]memberValue, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	if _, err := dec.Token(); err != nil {
		return nil, badSuite("reading a built notice: %w", err)
	}
	var members []memberValue
	for dec.More() {
		var pair [2]string
		for i := range pair {
			token, err := dec.Token()
			if err != nil {
				return nil, badSuite("reading a built notice: %w", err)
			}
			text, ok := token.(string)
			if !ok {
				return nil, badSuite("a built notice holds %v", token)
			}
			pair[i] = text
		}
		members = append(members, memberValue{pair[0], pair[1]})
	}
	return members, nil
}

// spell writes the line with one member's value replaced. The notice id is
// the changed key's own, so a reader that checks only the id does not refuse
// the line for it.
func spell(members []memberValue, member, value string, escaped bool) []byte {
	changed := slices.Clone(members)
	values := map[string]string{}
	for i, m := range changed {
		if m.name == member {
			changed[i].value = value
		}
		values[m.name] = changed[i].value
	}
	n := notice.Notice{Source: notice.SourceFinding, FindingID: values["finding_id"], Verdict: values["verdict"]}
	if values["approval_id"] != "" {
		n = notice.Notice{Source: notice.SourceHeld, ApprovalID: values["approval_id"]}
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range changed {
		if m.name == "notice_id" && member != "notice_id" {
			m.value = notice.ID(values["tenant_id"], values["project_id"], values["source"], n.Key())
		}
		if escaped {
			for _, ch := range unprintable {
				m.value = strings.ReplaceAll(m.value, ch.text, ch.escape)
			}
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + m.name + `":"` + m.value + `"`)
	}
	b.WriteString("}\n")
	return b.Bytes()
}
