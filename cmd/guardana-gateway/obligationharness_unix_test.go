//go:build unix

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
)

var updateHarness = flag.Bool("update", false, "rewrite the hook qualification's refused trail from what trail export prints")

// movedDocument allows a read of a file with an obligation that takes away
// the member naming the file, which the plane refuses to apply.
const movedDocument = `{"apiVersion":"agent-policy/v1alpha1",
  "bundle":{"id":"enforce-fixture","version":"1","serial":1,"maxStaleSeconds":600},
  "rules":[
    {"id":"redact-the-secret","effect":"ALLOW_WITH_OBLIGATIONS","when":{"action":{"name":["Read"]}},
     "obligations":[{"type":"redact_fields","params":{"fields":"file_path"}}]}
  ]}`

const readTool = `  - name: Read
    effect: READ
    provider: runtime
    resource_type: file
    resource_from: /file_path
`

// The hook qualification's judge reads trail export, and its own tests feed it
// this file, so the file is held to the event lines the command prints for a
// call a plane refused, with what changes between two runs fixed.
// In this directory, go test . -run TheHookQualificationReadsWhatAPlaneRecords -update makes it again.
func TestTheHookQualificationReadsWhatAPlaneRecords(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "hookbridge", "profiles", "*", "qualification", "tests", "refused-obligation.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%d refused trails under the hook profiles, %v; want 1", len(files), err)
	}
	const path = "/work/p/obligation/secret.txt"
	trail := refusedRead(t, path)
	status, stdout, stderr := exportCommand(t, trailFile(t, "", trail...))
	if status != exitOK {
		t.Fatalf("trail export: exit %d with %q", status, stderr)
	}
	printed := settled(trail, stdout)
	if *updateHarness {
		if err := os.WriteFile(files[0], []byte(printed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(kept) != printed {
		t.Errorf("%s holds\n%s\ntrail export prints\n%s", files[0], kept, printed)
	}
}

// refusedRead is the trail a plane under movedDocument records of one Read of
// path, which it answers with BLOCK.
func refusedRead(t *testing.T, path string) []*controlv1.Event {
	t.Helper()
	collector := newAcceptingCollector(t)
	tr := newEnforceTree(t, "1m", collector.url)
	bundle := filepath.Join(tr.dir, "policy.bundle")
	writeBundle(t, bundle, movedDocument)
	writeStatement(t, filepath.Join(tr.dir, "policy.statement"), bundle, time.Now().Truncate(time.Second))
	config, err := os.ReadFile(tr.config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tr.config, append(config, readTool...), 0o600); err != nil {
		t.Fatal(err)
	}
	token := tr.openRun(t)
	serveChecked(t, tr.config, "listening for tools on ")
	resp := newRawClient(t, tr.socket, token).admit("Read", []byte(`{"file_path":"`+path+`"}`))
	if resp.GetOutcome() != enforcev1.Outcome_OUTCOME_BLOCK {
		t.Fatalf("the plane answered %v, want BLOCK", resp)
	}
	collector.waitUntil(t, "the refused read's closed trail", allClosed(1))
	return trailOfTool(t, collector.events(t), "Read", path)
}

// unsettled are the members whose value changes between two runs. A latency
// under a microsecond is not written at all, so the member goes.
var unsettled = []struct {
	member *regexp.Regexp
	fixed  string
}{
	{regexp.MustCompile(`"decisionLatencyUs":"\d+",`), ``},
	{regexp.MustCompile(`"offset":\d+`), `"offset":0`},
	{regexp.MustCompile(`"cursor":"[^"]*"`), `"cursor":"cursor"`},
	{regexp.MustCompile(`"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z"`), `"2026-01-02T03:04:05Z"`},
}

// settled is the event lines of an export of trail, each identifier and
// digest that changes between two runs replaced by a name for it.
func settled(trail []*controlv1.Event, export string) string {
	var pairs []string
	name := func(value, as string) {
		if value != "" {
			pairs = append(pairs, value, as)
		}
	}
	for i, e := range trail {
		name(e.GetEventId(), fmt.Sprintf("event-%d", i))
		name(e.GetPrevEventDigest(), fmt.Sprintf("sha256:event-%d", i-1))
		name(e.GetDecision().GetDecisionId(), fmt.Sprintf("decision-%d", i))
		name(e.GetDecision().GetActionDigest(), "sha256:action")
		name(e.GetRequestId(), "request")
		name(e.GetRunId(), "run")
	}
	var events strings.Builder
	for line := range strings.Lines(strings.NewReplacer(pairs...).Replace(export)) {
		if !strings.HasPrefix(line, `{"type":"event",`) {
			continue
		}
		for _, u := range unsettled {
			line = u.member.ReplaceAllString(line, u.fixed)
		}
		events.WriteString(line)
	}
	return events.String()
}
