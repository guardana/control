package hookbridge_test

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/hookbridge"
)

const (
	neutralProfile         = "testdata/neutral/profile.json"
	neutralV1alpha2Profile = "testdata/neutral-v1alpha2/profile.json"
)

func neutral(t testing.TB) *hookbridge.Profile {
	t.Helper()
	p, err := hookbridge.ReadProfileFile(neutralProfile)
	if err != nil {
		t.Fatalf("the neutral profile: %v", err)
	}
	return p
}

func neutralV1alpha2(t testing.TB) *hookbridge.Profile {
	t.Helper()
	p, err := hookbridge.ReadProfileFile(neutralV1alpha2Profile)
	if err != nil {
		t.Fatalf("the neutral v1alpha2 profile: %v", err)
	}
	return p
}

func TestTheNeutralProfileIsReadAsWritten(t *testing.T) {
	p := neutral(t)
	wantEvents := map[string]hookbridge.Phase{"BeforeTool": "admit", "AfterTool": "complete", "AfterToolFailed": "complete-failure"}
	switch {
	case p.ID != "neutral" || p.HookTimeout != 30*time.Second || p.MaxEventBytes != 4096:
		t.Fatalf("profile %+v", p)
	case len(p.Events) != len(wantEvents):
		t.Fatalf("events %v", p.Events)
	case p.Members != hookbridge.Members{Event: "event", Tool: "tool", Input: "input", CallID: "call", SessionID: "session", Interrupt: "interrupted"}:
		t.Fatalf("members %+v", p.Members)
	case p.Reply != hookbridge.Reply{Strategy: "exit-code", BlockExitCode: 2, ProblemExitCode: 1}:
		t.Fatalf("reply %+v", p.Reply)
	}
	for name, phase := range wantEvents {
		if p.Events[name] != phase {
			t.Errorf("event %s is %q, want %q", name, p.Events[name], phase)
		}
	}
}

func TestAV1alpha2ProfileIsReadAsWritten(t *testing.T) {
	p := neutralV1alpha2(t)
	wantEvents := map[string]hookbridge.Phase{"BeforeTool": "admit", "AfterTool": "complete-unknown"}
	switch {
	case p.ID != "neutral-v1alpha2" || p.HookTimeout != 30*time.Second || p.MaxEventBytes != 4096:
		t.Fatalf("profile %+v", p)
	case !maps.Equal(p.Events, wantEvents):
		t.Fatalf("events %v, want %v", p.Events, wantEvents)
	case p.Members != hookbridge.Members{Event: "event", Tool: "tool", Input: "input", CallID: "call", SessionID: "session", Review: "review_only"}:
		t.Fatalf("members %+v", p.Members)
	case p.Reply != hookbridge.Reply{Strategy: "exit-code", BlockExitCode: 2, ProblemExitCode: 1}:
		t.Fatalf("reply %+v", p.Reply)
	}
}

func TestTheNeutralProfilesClaimsAreReadAsWritten(t *testing.T) {
	want := hookbridge.Claims{
		Runtime:    hookbridge.RuntimeClaim{Name: "Neutral Runner", TestedVersions: []string{"1.0.0"}, BackedBy: []string{"admit-plain"}},
		FailClosed: hookbridge.FailClosedClaim{Setting: "on_hook_failure=block", MinVersion: "1.0.0", BackedBy: []string{}},
		Pending:    hookbridge.TextClaim{Text: "deny-with-reason", BackedBy: []string{"pending"}},
		CallID:     hookbridge.FlagClaim{Holds: true, BackedBy: []string{"admit-plain", "complete-plain"}},
		ToolsSeen:  hookbridge.ListClaim{Items: []string{"refund", "read_file"}, BackedBy: []string{}},
		Bypasses:   []hookbridge.TextClaim{{Text: "a process the tool starts is not seen", BackedBy: []string{}}},
		Page:       "docs/reference/neutral.md",
	}
	if got := neutral(t).Claims; !reflect.DeepEqual(got, want) {
		t.Fatalf("claims %+v, want %+v", got, want)
	}
}

// edit returns the neutral profile with was replaced by now, once.
func edit(t *testing.T, was, now string) []byte {
	t.Helper()
	return editFile(t, neutralProfile, was, now)
}

func editFile(t *testing.T, path, was, now string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a profile this package keeps
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), was) != 1 {
		t.Fatalf("%q is not in %s exactly once", was, path)
	}
	return []byte(strings.Replace(string(raw), was, now, 1))
}

func TestAProfileIsReadStrictly(t *testing.T) {
	for _, tc := range []struct {
		name, old, new string
		want           error
	}{
		{"another version of the format", `"hook-profile/v1alpha1"`, `"hook-profile/v2"`, hookbridge.ErrProfileVersion},
		{"a version that starts as one it reads", `"hook-profile/v1alpha1"`, `"hook-profile/v1alpha20"`, hookbridge.ErrProfileVersion},
		{"a version in another case", `"hook-profile/v1alpha1"`, `"hook-profile/V1ALPHA2"`, hookbridge.ErrProfileVersion},
		{"a version with a space after it", `"hook-profile/v1alpha1"`, `"hook-profile/v1alpha2 "`, hookbridge.ErrProfileVersion},
		{"another format", `"hook-profile/v1alpha1"`, `"agent-policy/v1alpha1"`, hookbridge.ErrProfile},
		{"an unknown member", `"id": "neutral",`, `"id": "neutral", "replace": "whole",`, hookbridge.ErrProfile},
		{"a member named twice", `"id": "neutral",`, `"id": "neutral", "id": "other",`, hookbridge.ErrProfile},
		{"no id", `"id": "neutral",`, ``, hookbridge.ErrProfile},
		{"an id with a path in it", `"id": "neutral",`, `"id": "../neutral",`, hookbridge.ErrProfile},
		{"a phase the format lacks", `"AfterTool": "complete",`, `"AfterTool": "observe",`, hookbridge.ErrProfile},
		{"no admitting event", `"BeforeTool": "admit",`, `"BeforeTool": "complete",`, hookbridge.ErrProfile},
		{"an unknown member of members", `"interrupted"`, `"interrupted", "agent": "agent"`, hookbridge.ErrProfile},
		{"two values in one member", `"call_id": "call"`, `"call_id": "tool"`, hookbridge.ErrProfile},
		{"no interrupt member", `,
    "interrupt": "interrupted"`, ``, hookbridge.ErrProfile},
		{"another reply strategy", `"exit-code"`, `"json"`, hookbridge.ErrProfile},
		{"one exit code for both", `"problem_exit_code": 1`, `"problem_exit_code": 2`, hookbridge.ErrProfile},
		{"exit code zero", `"block_exit_code": 2`, `"block_exit_code": 0`, hookbridge.ErrProfile},
		{"an exit code past 125", `"block_exit_code": 2`, `"block_exit_code": 126`, hookbridge.ErrProfile},
		{"an exit code as a string", `"block_exit_code": 2`, `"block_exit_code": "2"`, hookbridge.ErrProfile},
		{"a timeout as a fraction", `"hook_timeout_seconds": 30`, `"hook_timeout_seconds": 30.0`, hookbridge.ErrProfile},
		{"a timeout past its bound", `"hook_timeout_seconds": 30`, `"hook_timeout_seconds": 601`, hookbridge.ErrProfile},
		{"no event bound", `"max_event_bytes": 4096`, `"max_event_bytes": 0`, hookbridge.ErrProfile},
		{"an event bound past its cap", `"max_event_bytes": 4096`, `"max_event_bytes": 67108865`, hookbridge.ErrProfile},
		{"a pending way the format lacks", `"deny-with-reason"`, `"defer"`, hookbridge.ErrProfile},
		{"backed_by null", `"fail_closed": {"setting": "on_hook_failure=block", "min_version": "1.0.0", "backed_by": []}`, `"fail_closed": {"setting": "on_hook_failure=block", "min_version": "1.0.0", "backed_by": null}`, hookbridge.ErrProfile},
		{"a case id that is not a string", `"backed_by": ["pending"]`, `"backed_by": [7]`, hookbridge.ErrProfile},
		{"call_id as a string", `"call_id": {"value": true`, `"call_id": {"value": "true"`, hookbridge.ErrProfile},
		{"an unknown claim", `"page": "docs/reference/neutral.md"`, `"page": "docs/reference/neutral.md", "replace": {"value": "whole", "backed_by": []}`, hookbridge.ErrProfile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := hookbridge.ParseProfile(edit(t, tc.old, tc.new))
			if !errors.Is(err, tc.want) {
				t.Fatalf("ParseProfile = %v, want %v", err, tc.want)
			}
			if errors.Is(tc.want, hookbridge.ErrProfileVersion) && errors.Is(err, hookbridge.ErrProfile) {
				t.Fatalf("another version read as a malformed profile: %v", err)
			}
		})
	}
}

// Each document is read once it names the later kind, so the kind alone is
// what refuses it.
func TestAV1alpha1ProfileTakesNoV1alpha2Member(t *testing.T) {
	for _, tc := range []struct{ name, old, new string }{
		{"the phase complete-unknown", `"AfterTool": "complete",`, `"AfterTool": "complete-unknown",`},
		{"no interrupt member", `,
    "interrupt": "interrupted"`, ``},
		{"a review member", `"interrupt": "interrupted"`, `"interrupt": "interrupted", "review": "review_only"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := edit(t, tc.old, tc.new)
			if _, err := hookbridge.ParseProfile(raw); !errors.Is(err, hookbridge.ErrProfile) {
				t.Errorf("ParseProfile = %v, want %v", err, hookbridge.ErrProfile)
			}
			later := bytes.Replace(raw, []byte("hook-profile/v1alpha1"), []byte("hook-profile/v1alpha2"), 1)
			if _, err := hookbridge.ParseProfile(later); err != nil {
				t.Errorf("the same document of kind v1alpha2: %v", err)
			}
		})
	}
}

func TestTheOptionalMembersOfAV1alpha2ProfileAreRead(t *testing.T) {
	for _, tc := range []struct {
		name, old, new    string
		interrupt, review string
	}{
		{"both", `"review": "review_only"`, `"review": "review_only", "interrupt": "interrupted"`, "interrupted", "review_only"},
		{"interrupt alone", `"review": "review_only"`, `"interrupt": "interrupted"`, "interrupted", ""},
		{"neither", `,
    "review": "review_only"`, ``, "", ""},
	} {
		p, err := hookbridge.ParseProfile(editFile(t, neutralV1alpha2Profile, tc.old, tc.new))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if p.Members.Interrupt != tc.interrupt || p.Members.Review != tc.review {
			t.Errorf("%s: members %+v", tc.name, p.Members)
		}
	}
}

func TestAV1alpha2ProfileIsReadStrictly(t *testing.T) {
	for _, tc := range []struct{ name, old, new string }{
		{"a phase the format lacks", `"complete-unknown"`, `"unknown"`},
		{"no admitting event", `"BeforeTool": "admit"`, `"BeforeTool": "complete-unknown"`},
		{"an unknown member", `"id": "neutral-v1alpha2",`, `"id": "neutral-v1alpha2", "replace": "whole",`},
		{"an unknown member of members", `"review": "review_only"`, `"review": "review_only", "agent": "agent"`},
		{"no call id member", `"call_id": "call",`, ``},
		{"no session id member", `"session_id": "session",`, ``},
		{"an empty review member", `"review_only"`, `""`},
		{"a null review member", `"review_only"`, `null`},
		{"a review member read as the tool too", `"review_only"`, `"tool"`},
		{"an empty interrupt member", `"review": "review_only"`, `"interrupt": ""`},
		{"a null interrupt member", `"review": "review_only"`, `"interrupt": null`},
		{"one member for interrupt and review", `"review": "review_only"`, `"review": "flag", "interrupt": "flag"`},
	} {
		if _, err := hookbridge.ParseProfile(editFile(t, neutralV1alpha2Profile, tc.old, tc.new)); !errors.Is(err, hookbridge.ErrProfile) {
			t.Errorf("%s: ParseProfile = %v, want %v", tc.name, err, hookbridge.ErrProfile)
		}
	}
}

// Every place a name, a claim's text or a claim's list stands in is filled to
// its bound, which is read, and once more by one, which is refused.
func TestTheNamesAndClaimsOfAProfileAreBounded(t *testing.T) {
	text := func(n int) string { return `"` + strings.Repeat("a", n) + `"` }
	texts := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat(`"a",`, n), ",") + "]" }
	bypasses := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(`{"text": "a", "backed_by": []},`, n), ",") + "]"
	}
	for _, tc := range []struct {
		name, path, old, before string
		fill                    func(int) string
		most                    int
	}{
		{"id", neutralProfile, `"id": "neutral"`, `"id": `, text, 64},
		{"an event name", neutralProfile, `"AfterTool"`, ``, text, 256},
		{"members.tool", neutralProfile, `"tool": "tool"`, `"tool": `, text, 256},
		{"members.interrupt", neutralProfile, `"interrupt": "interrupted"`, `"interrupt": `, text, 256},
		{"members.review", neutralV1alpha2Profile, `"review": "review_only"`, `"review": `, text, 256},
		{"runtime.name", neutralProfile, `"name": "Neutral Runner"`, `"name": `, text, 1024},
		{"fail_closed.setting", neutralProfile, `"setting": "on_hook_failure=block"`, `"setting": `, text, 1024},
		{"fail_closed.min_version", neutralProfile, `"min_version": "1.0.0"`, `"min_version": `, text, 1024},
		{"a bypass's text", neutralProfile, `"text": "a process the tool starts is not seen"`, `"text": `, text, 1024},
		{"page", neutralProfile, `"page": "docs/reference/neutral.md"`, `"page": `, text, 1024},
		{"a tool seen", neutralProfile, `"read_file"`, ``, text, 1024},
		{"tools_seen", neutralProfile, `["refund", "read_file"]`, ``, texts, 64},
		{"a claim's backed_by", neutralProfile, `["pending"]`, ``, texts, 64},
		{"bypasses", neutralProfile, `[{"text": "a process the tool starts is not seen", "backed_by": []}]`, ``, bypasses, 64},
	} {
		if _, err := hookbridge.ParseProfile(editFile(t, tc.path, tc.old, tc.before+tc.fill(tc.most))); err != nil {
			t.Errorf("%s at %d: %v", tc.name, tc.most, err)
		}
		if _, err := hookbridge.ParseProfile(editFile(t, tc.path, tc.old, tc.before+tc.fill(tc.most+1))); !errors.Is(err, hookbridge.ErrProfile) {
			t.Errorf("%s at %d: %v, want %v", tc.name, tc.most+1, err, hookbridge.ErrProfile)
		}
	}
}

func TestTheBoundsOfAProfileAreInclusive(t *testing.T) {
	for _, tc := range []struct{ old, new string }{
		{`"hook_timeout_seconds": 30`, `"hook_timeout_seconds": 600`},
		{`"max_event_bytes": 4096`, `"max_event_bytes": 67108864`},
		{`"block_exit_code": 2`, `"block_exit_code": 125`},
	} {
		if _, err := hookbridge.ParseProfile(edit(t, tc.old, tc.new)); err != nil {
			t.Errorf("%s refused: %v", tc.new, err)
		}
	}
}

// A profile is padded with white space after its object, which nothing else
// bounds, to land exactly on its 64 KiB bound and one byte past it.
func TestAProfileIsBoundedAt64KiB(t *testing.T) {
	raw, err := os.ReadFile(neutralProfile)
	if err != nil {
		t.Fatal(err)
	}
	at := append(raw, []byte(strings.Repeat(" ", 64<<10-len(raw)))...)
	over := append(slices.Clone(at), ' ')
	if _, err := hookbridge.ParseProfile(at); err != nil {
		t.Fatalf("a profile of exactly 64 KiB: %v", err)
	}
	if _, err := hookbridge.ParseProfile(over); !errors.Is(err, hookbridge.ErrProfile) {
		t.Fatalf("ParseProfile of one byte more = %v", err)
	}
	dir := t.TempDir()
	for name, body := range map[string][]byte{"at.json": at, "over.json": over} {
		if err := os.WriteFile(dir+"/"+name, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hookbridge.ReadProfileFile(dir + "/at.json"); err != nil {
		t.Fatalf("a file of exactly 64 KiB: %v", err)
	}
	if _, err := hookbridge.ReadProfileFile(dir + "/over.json"); !errors.Is(err, hookbridge.ErrProfile) {
		t.Fatalf("ReadProfileFile of one byte more = %v", err)
	}
}

func TestAnIDNoBuiltInProfileHasIsRefused(t *testing.T) {
	for _, id := range []string{"neutral", "../testdata/neutral", "", "Neutral"} {
		if _, err := hookbridge.LoadProfile(id); !errors.Is(err, hookbridge.ErrUnknownProfile) {
			t.Errorf("LoadProfile(%q) = %v, want ErrUnknownProfile", id, err)
		}
	}
}
