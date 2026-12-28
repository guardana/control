package healthanswer_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/healthanswer"
)

// planes024 is each plane of 0.24.0 that answered, in both shapes: counted,
// as GET /healthz gives it, and whole, as health.socket does.
var planes024 = []string{"stopped", "signed-stops", "signed-pause", "signed-runs", "enforce", "halted", "checkpoints", "unread"}

func answer024(t *testing.T, name string) (healthanswer.Answer, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "upgrade-0.24", name+".json")) //nolint:gosec // G304: a fixture beside this test
	if err != nil {
		t.Fatal(err)
	}
	a, err := healthanswer.Parse(raw)
	if err != nil {
		t.Fatalf("%s: Parse: %v", name, err)
	}
	return a, raw
}

// tree is raw decoded with its numbers as they are spelled.
func tree(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// held is v without its null members and the objects left with none, which
// is how a member an answer leaves out reads.
func held(v any) any {
	o, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := map[string]any{}
	for name, member := range o {
		before, object := member.(map[string]any)
		member = held(member)
		after, _ := member.(map[string]any)
		if member == nil || object && len(before) > 0 && len(after) == 0 {
			continue
		}
		out[name] = member
	}
	return out
}

// TestEveryMemberOfAnAnswer024WroteIsRead: what was read holds each member of
// the answer with its value, and nothing the answer left out.
func TestEveryMemberOfAnAnswer024WroteIsRead(t *testing.T) {
	for _, plane := range planes024 {
		for _, shape := range []string{"-counted", "-whole"} {
			a, raw := answer024(t, plane+shape)
			read, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := held(tree(t, read)), held(tree(t, raw)); !reflect.DeepEqual(got, want) {
				t.Errorf("%s%s reads as\n%v\nwant\n%v", plane, shape, got, want)
			}
		}
	}
}

// at is what p points to, and "absent" for a member left out.
func at[T any](p *T) any {
	if p == nil {
		return "absent"
	}
	return *p
}

// TestAnAnswer024WroteReadsIntoItsFields: the members that tell one plane
// from another are read into the field of their name, and what the counted
// shape leaves out, a run, a stop and a signer, is absent there.
func TestAnAnswer024WroteReadsIntoItsFields(t *testing.T) {
	for name, c := range map[string]struct {
		read func(healthanswer.Answer) []any
		want []any
	}{
		"stopped-whole": {func(a healthanswer.Answer) []any {
			return []any{at(a.Status), at(a.Mode), at(a.Adapter), at(a.Bundle.ID), at(a.Bundle.Serial), at(a.Policy.Freshness), at(a.Runs.Kind), at(a.Pause.State),
				at(a.Pause.Entries), a.Pause.Coverage["pause-own"], a.Pause.CoverageCauses["pause-other"], at(a.Stops.State), at(a.Stops.Active), at(a.Stops.Route.ID),
				len(a.Stops.Entries), at(a.Stops.Entries[0].FindingID), at(a.Stops.Entries[0].Scope), at(a.Stops.Unheld), len(a.Stops.UnheldEntries), at(a.Stops.Usage.Lines)}
		}, []any{"ok", "OBSERVE", "mcp", "gateway-fixture", int64(1), "confirmed", "opened", "paused",
			2, "some", "another project's run", "stopped", uint64(2), "refunds",
			2, "finding-1", "run", uint64(1), 1, uint64(3)}},
		"stopped-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Stops.Active), a.Stops.Entries == nil, a.Stops.UnheldEntries == nil, at(a.Stops.Unheld)}
		}, []any{uint64(2), true, true, uint64(1)}},
		"signed-stops-whole": {func(a healthanswer.Answer) []any {
			return []any{at(a.Approvals.Authority.Kind), at(a.Trust.PlaneID), at(a.Trust.RosterID), at(a.Operators.Authorizer.Kind), at(a.Stops.State),
				at(a.Stops.Signed.Serial), at(a.Stops.Signed.Subject), at(a.Stops.Signed.RouteSubject)}
		}, []any{"signed", "plane-a", "roster-a", "roster", "clear", int64(1), "alice", "dave"}},
		"signed-stops-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Trust.PlaneID), at(a.Stops.Signed.Serial), at(a.Stops.Signed.Subject), at(a.Stops.Signed.RouteSubject)}
		}, []any{"absent", int64(1), "absent", "absent"}},
		"signed-pause-whole": {func(a healthanswer.Answer) []any {
			return []any{at(a.Pause.State), at(a.Pause.Signed.Subject), at(a.Pause.Signed.Serial), at(a.Pause.Signed.Floor), at(a.Runs.Kind), at(a.Runs.Kept)}
		}, []any{"clear", "operator-a", int64(1), int64(1), "local", uint64(0)}},
		"signed-pause-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Pause.Signed.Subject), at(a.Pause.Signed.KeyID), at(a.Pause.Signed.Serial)}
		}, []any{"absent", "absent", int64(1)}},
		"signed-runs-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Runs.Signed.ClosesInDoubt), at(a.Runs.Signed.ClosesInDoubtNow), at(a.Runs.Signed.RefusedAuthority), at(a.Runs.Signed.Judged),
				at(a.Runs.Signed.ClosesSignerUnknownNow), at(a.Trust.State), at(a.Trust.Last), a.Trust.Counts["roster_below_floor"]}
		}, []any{uint64(1), uint64(1), uint64(1), uint64(0), "absent", "unavailable", "roster_below_floor", uint64(1)}},
		"enforce-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Mode), at(a.Adapter), at(a.Enforce.OpenHandles), at(a.Enforce.Executed), at(a.Enforce.Blocked), at(a.Enforce.Completed),
				a.Pipeline.Blocks["RULE_DENY"], at(a.Pipeline.Open), at(a.Pipeline.Admitted), at(a.Spool.Reserved), at(a.Spool.OpenTrails)}
		}, []any{"ENFORCE", "enforce", uint64(1), uint64(1), uint64(1), uint64(0), uint64(1), uint64(1), "absent", uint64(65536), uint64(1)}},
		"halted-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Status), at(a.Halted), at(a.Halt.ExecutedArgsMismatch), at(a.Halt.EvidenceUnwritable), at(a.Pipeline.Mismatches), at(a.Pipeline.Executed),
				at(a.Runs.Kept), at(a.Spool.Bytes), at(a.Exporter.Stopped), len(a.Problems), a.Problems[0]}
		}, []any{"halted", true, true, false, uint64(1), uint64(1), uint64(1), "absent", "spool: the spool is not open", 1, "spool: spool: the spool is not open"}},
		"checkpoints-counted": {func(a healthanswer.Answer) []any {
			c := a.Checkpoints
			return []any{at(a.Status), at(c.Integrity), strings.Join(c.Causes, " "), at(c.Sequence), at(c.Kept), at(c.SignFailures), at(c.AppendFailures),
				at(c.FloorFailures), at(c.Exported), at(c.ExportQuarantined), at(c.ExportRefused), at(a.Exporter.Acknowledged), at(a.Exporter.Stopped)}
		}, []any{"degraded", "unknown", "append_failed floor_unreadable", uint64(10), uint64(3), uint64(0), uint64(4),
			uint64(1), uint64(2), uint64(0), uint64(0), uint64(3), "absent"}},
		"unread-counted": {func(a healthanswer.Answer) []any {
			return []any{at(a.Status), at(a.Pause.State), at(a.Pause.Cause), a.Pause.Polls.Failed["malformed"], at(a.Stops.State), at(a.Stops.Cause),
				a.Stops.Polls.Failed["header changed"], len(a.Problems)}
		}, []any{"halted", "unknown", "malformed", uint64(1), "unknown", "header changed", uint64(1), 2}},
	} {
		a, _ := answer024(t, name)
		if a.Schema != "3" {
			t.Errorf("%s is of schema %q", name, a.Schema)
		}
		if got := c.read(a); !slices.Equal(got, c.want) {
			t.Errorf("%s reads as\n%v\nwant\n%v", name, got, c.want)
		}
	}
}

// since024 is each member of the reader that no answer of 0.24.0 carries,
// with the release that added it.
var since024 = map[string]string{"runs.signed.closes_signer_unknown_now": "0.25"}

// membersOf adds to into the path of every member the reader has under of,
// the members of a list's elements by the list's path. What a map holds is
// named by its writer, so its path is the last.
func membersOf(of reflect.Type, under string, into map[string]bool) {
	for of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice {
		of = of.Elem()
	}
	if of.Kind() != reflect.Struct {
		return
	}
	for i := range of.NumField() {
		name := under + of.Field(i).Tag.Get("json")
		into[name] = true
		membersOf(of.Field(i).Type, name+".", into)
	}
}

// carriedIn adds to into the path of every member v holds that is not null,
// going no deeper than the reader does.
func carriedIn(v any, under string, reader, into map[string]bool) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			carriedIn(e, under, reader, into)
		}
	case map[string]any:
		for name, member := range v {
			name = under + name
			if member == nil {
				continue
			}
			into[name] = true
			if hasMembers(reader, name) {
				carriedIn(member, name+".", reader, into)
			}
		}
	}
}

func hasMembers(reader map[string]bool, name string) bool {
	for member := range reader {
		if strings.HasPrefix(member, name+".") {
			return true
		}
	}
	return false
}

// TestTheAnswers024WroteCarryEveryMemberTheReaderHas: a member the reader has
// under another name than its writer gave it reads as absent, which no single
// answer shows, so between them the answers carry each member but those a
// later release added, and none the reader has no name for.
func TestTheAnswers024WroteCarryEveryMemberTheReaderHas(t *testing.T) {
	reader, carried := map[string]bool{}, map[string]bool{}
	membersOf(reflect.TypeFor[healthanswer.Answer](), "", reader)
	for _, plane := range planes024 {
		for _, shape := range []string{"-counted", "-whole"} {
			_, raw := answer024(t, plane+shape)
			carriedIn(tree(t, raw), "", reader, carried)
		}
	}
	for name := range reader {
		if release, later := since024[name]; later == carried[name] {
			t.Errorf("%s: an answer carries it %v, and the release that added it is named %q", name, carried[name], release)
		}
	}
	for name := range carried {
		if !reader[name] {
			t.Errorf("%s: an answer carries it and the reader has no such member", name)
		}
	}
	for name := range since024 {
		if !reader[name] {
			t.Errorf("%s: named as added later and the reader has no such member", name)
		}
	}
}
