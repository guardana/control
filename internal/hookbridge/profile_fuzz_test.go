package hookbridge_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/hookbridge"
)

func FuzzParseProfile(f *testing.F) {
	paths, err := filepath.Glob("profiles/*/profile.json")
	if err != nil || len(paths) == 0 {
		f.Fatalf("no built-in profile: %v", err)
	}
	for _, path := range append(paths, neutralProfile, neutralV1alpha2Profile) {
		raw, err := os.ReadFile(path) //nolint:gosec // G304: a profile this package keeps
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw)
	}
	f.Add([]byte(`{"kind":"hook-profile/v1alpha3"}`))
	for _, b := range formatseeds.Files(f, "hook-profile") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		p, err := hookbridge.ParseProfile(raw)
		if err == nil {
			if problem := profileProblem(raw, p); problem != "" {
				t.Fatal(problem)
			}
		}
	})
}

// profileProblem names what is wrong with a profile ParseProfile accepted
// from raw: a kind it does not name whole, a member or phase its kind does not
// have, a reply the bridge cannot give, a bound outside the format's, no admit,
// or two values read from one member.
func profileProblem(raw []byte, p *hookbridge.Profile) string {
	if problem := kindProblem(raw, p); problem != "" {
		return problem
	}
	members := membersRead(p.Members)
	switch {
	case !replyIsGiven(p.Reply):
		return "accepted a reply the bridge cannot give"
	case p.HookTimeout < time.Second || p.HookTimeout > 600*time.Second || p.MaxEventBytes < 1:
		return "accepted a bound outside the format's"
	case !slices.Contains(slices.Collect(maps.Values(p.Events)), hookbridge.PhaseAdmit):
		return "accepted a profile with no admit"
	case slices.Contains(members, "") || len(slices.Compact(slices.Sorted(slices.Values(members)))) != len(members):
		return "accepted a member read twice or not at all"
	}
	return ""
}

// membersRead is each member name m holds, the ones a profile may leave out
// only where it names them.
func membersRead(m hookbridge.Members) []string {
	names := []string{m.Event, m.Tool, m.Input, m.CallID, m.SessionID}
	for _, optional := range []string{m.Interrupt, m.Review} {
		if optional != "" {
			names = append(names, optional)
		}
	}
	return names
}

// kindProblem names what p holds that the kind raw names does not have.
func kindProblem(raw []byte, p *hookbridge.Profile) string {
	var doc struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "accepted a document that does not decode: " + err.Error()
	}
	switch doc.Kind {
	case "hook-profile/v1alpha1":
		if p.Members.Interrupt == "" || p.Members.Review != "" ||
			slices.Contains(slices.Collect(maps.Values(p.Events)), hookbridge.PhaseCompleteUnknown) {
			return "accepted a v1alpha1 document that uses what v1alpha2 adds"
		}
	case "hook-profile/v1alpha2":
	default:
		return "accepted a document that names no kind this package reads"
	}
	return ""
}

// replyIsGiven reports whether the bridge can give r: by exit code, with two
// statuses a process can exit with, apart from 0 and each other.
func replyIsGiven(r hookbridge.Reply) bool {
	return r.Strategy == hookbridge.StrategyExitCode && r.BlockExitCode != r.ProblemExitCode &&
		min(r.BlockExitCode, r.ProblemExitCode) >= 1 && max(r.BlockExitCode, r.ProblemExitCode) <= 125
}
