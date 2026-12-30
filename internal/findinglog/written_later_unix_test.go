//go:build unix

package findinglog

import (
	"strconv"
	"strings"
	"testing"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
)

// TestALaterMinorsLineIsHeldToTheWritersSpelling: a later minor's writer
// spells what this build can name as this build's does, so a line of one
// spelled otherwise is damage, not a later line.
func TestALaterMinorsLineIsHeldToTheWritersSpelling(t *testing.T) {
	found := laterFinding(t, "tenant-a", "project-a")
	counted := strings.TrimSuffix(strings.Replace(report10(t, 2), `"schemaVersion":"1.0"`, `"schemaVersion":"1.1"`, 1), "\n")
	timed := string(forge(t, reportRecord(reportAt(wholeSecondReport(), "1.1"))))
	for name, later := range map[string]string{"the finding": found, "the report": counted, "the report with a time": timed} {
		if u, ok := unreadVersionOf(kindFindings, []byte(later)); !ok || u.version != "1.1" || u.record == nil {
			t.Fatalf("%s as its writer spells it: %q, %t; want a line of 1.1", name, u.version, ok)
		}
	}
	// later says the line stays a later minor's: what this build cannot name
	// may stand anywhere.
	for name, c := range map[string]struct {
		line, old, with string
		later           bool
	}{
		"a time at an offset":            {timed, `T09:00:00Z"`, `T09:00:00+00:00"`, false},
		"an hour of one digit":           {timed, `T09:00:00Z"`, `T9:00:00Z"`, false},
		"a count as a number":            {counted, `"findingsWritten":"2"`, `"findingsWritten":2`, false},
		"a count with a fraction":        {counted, `"eventsTaken":"4"`, `"eventsTaken":"4.0"`, false},
		"a map's count as a number":      {counted, `{"another run":"2"}`, `{"another run":2}`, false},
		"a rule's state by its number":   {counted, `"state":"RULE_STATE_CHECKED"`, `"state":` + strconv.Itoa(int(findingv1.RuleState_RULE_STATE_CHECKED)), false},
		"a severity by its number":       {found, `"severity":"FINDING_SEVERITY_HIGH"`, `"severity":` + strconv.Itoa(int(controlv1.FindingSeverity_FINDING_SEVERITY_HIGH)), false},
		"the project before the tenant":  {found, `"tenantId":"tenant-a","projectId":"project-a"`, `"projectId":"project-a","tenantId":"tenant-a"`, false},
		"a rule's version before its id": {found, `"ruleId":"outside","ruleVersion":"1"`, `"ruleVersion":"1","ruleId":"outside"`, false},
		"the unnamed member moved":       {found, `"schemaVersion":"1.1","laterMember":1,"tenantId":"tenant-a"`, `"schemaVersion":"1.1","tenantId":"tenant-a","laterMember":1`, true},
	} {
		if strings.Count(c.line, c.old) != 1 {
			t.Fatalf("%s: the line holds %q %d times, want once", name, c.old, strings.Count(c.line, c.old))
		}
		u, ok := unreadVersionOf(kindFindings, []byte(strings.Replace(c.line, c.old, c.with, 1)))
		if ok != c.later {
			t.Errorf("%s: read as a line of %q, %t; want %t", name, u.version, ok, c.later)
		}
	}
}
