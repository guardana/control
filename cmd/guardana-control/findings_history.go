package main

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	"github.com/guardana/control/internal/reviewlog"
	"github.com/guardana/control/internal/reviewlog/review"
)

const (
	findingsHistoryName = "findings history"
	findingsHistoryForm = "--reviews <dir> --findings <dir>"
)

type findingsHistoryArgs struct {
	reviews  string
	findings valueList
}

func findingsHistoryFlags(command string, out io.Writer) (*flag.FlagSet, *findingsHistoryArgs) {
	flags := commandFlags(command, out)
	a := &findingsHistoryArgs{}
	flags.StringVar(&a.reviews, "reviews", "", "the reviews log `dir` to read, as it is now; nothing is written")
	flags.Var(&a.findings, "findings", "a findings log `dir` of the log's tenant and project, supervise's or a detector's, "+
		"each review judged against the findings it holds now; given once or twice")
	return flags, a
}

func findingsHistoryFlagSet(command string, out io.Writer) *flag.FlagSet {
	flags, _ := findingsHistoryFlags(command, out)
	return flags
}

// findingsHistoryCommand prints every review the reviews log holds, in log
// order, each against the findings as they are now: a verdict changed since
// the review, a group whose members changed, and a target the findings logs
// no longer hold. It exits 0 when every review was judged, 1 when one could
// not be, and 2 when the logs were refused or nothing was printed.
func findingsHistoryCommand(args []string, stdout, stderr io.Writer) int {
	flags, a := findingsHistoryFlags(findingsHistoryName, io.Discard)
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || a.reviews == "" || len(a.findings) < 1 || len(a.findings) > 2 {
		return usageError(stderr, findingsHistoryName, "takes --reviews and --findings once or twice, and no argument")
	}
	c, err := reviewlog.Read(a.reviews)
	if err != nil {
		return usageError(stderr, findingsHistoryName, fmt.Sprintf("--reviews %s: %v", logName(a.reviews), err))
	}
	findings, err := readReviewFindings(a.findings)
	if err != nil {
		return usageError(stderr, findingsHistoryName, err.Error())
	}
	if err := ofProject(findings, c.Tenant, c.Project); err != nil {
		return usageError(stderr, findingsHistoryName, err.Error())
	}
	lines, unjudged := historyText(a.reviews, c, findings)
	if _, err := io.WriteString(stdout, lines); err != nil {
		return usageError(stderr, findingsHistoryName, fmt.Sprintf("writing to standard output: %v", err))
	}
	if unjudged > 0 {
		return fail(stderr, findingsHistoryName, fmt.Errorf("%d review(s) name a target the findings logs given do not hold", unjudged))
	}
	return exitOK
}

// ofProject refuses findings holding one of another tenant or project.
func ofProject(findings []*findingv1alpha1.FindingRecord, tenant, project string) error {
	for _, f := range findings {
		if f.GetTenantId() != tenant || f.GetProjectId() != project {
			return fmt.Errorf("the findings logs given hold a finding of another tenant or project than the reviews log's, "+
				"tenant %s project %s", tenant, project)
		}
	}
	return nil
}

// historyText is the reviews of c as findings judge them now, and how many
// name a target findings do not hold.
func historyText(dir string, c reviewlog.Committed, findings []*findingv1alpha1.FindingRecord) (string, int) {
	var b strings.Builder
	b.WriteString("reviews log " + oneLine(logName(dir)) + ": tenant " + oneLine(c.Tenant) + " project " + oneLine(c.Project) + ", " +
		strconv.Itoa(len(c.Lines)) + " review(s)")
	if c.Pruned > 0 {
		b.WriteString(", " + strconv.Itoa(c.Pruned) + " segment(s) pruned: the reviews they held are gone")
	}
	if c.Tail > 0 {
		b.WriteString(", " + strconv.FormatInt(c.Tail, 10) + " byte(s) after the last whole line not read")
	}
	b.WriteString("\n")
	heads := map[string]int64{}
	for _, l := range c.Lines {
		heads[l.Review.Target.ID()] = l.Review.Revision
	}
	j := judge{findings: findings, groups: map[review.By]map[string]review.Group{}}
	unjudged := 0
	for _, l := range c.Lines {
		r := l.Review
		latest := ""
		if heads[r.Target.ID()] == r.Revision {
			latest = " (latest)"
		}
		b.WriteString("review of " + targetText(r.Target) + " revision " + strconv.FormatInt(r.Revision, 10) + latest + ": " + stateText(r) + "\n")
		b.WriteString("  author   " + authorText(l) + "\n")
		b.WriteString("  at       " + r.ReviewedAt.UTC().Format("2006-01-02T15:04:05Z") + "\n")
		if r.Note != "" {
			b.WriteString("  note     " + strconv.Quote(r.Note) + "\n")
		}
		now, ok := j.now(r)
		if !ok {
			unjudged++
		}
		b.WriteString("  " + now + "\n")
	}
	return b.String(), unjudged
}

// judge holds the findings reviews are judged against, and their groups
// under each key once formed.
type judge struct {
	findings []*findingv1alpha1.FindingRecord
	groups   map[review.By]map[string]review.Group
}

// now says how r's target stands now, and false when the findings hold no
// such target.
func (j judge) now(r review.Review) (string, bool) {
	t := r.Target
	if t.Group.ID == "" {
		var last *findingv1alpha1.FindingRecord
		for _, f := range j.findings {
			if f.GetFinding().GetFindingId() == t.FindingID {
				last = f
			}
		}
		if last == nil {
			return "verdict  " + t.Verdict + " seen; the finding is not in the findings logs given, so its verdict now is unknown", false
		}
		v, ok := review.VerdictName(last.GetFinding().GetVerdict())
		switch {
		case !ok:
			return "verdict  " + t.Verdict + " seen; the finding's verdict now is none a review records", false
		case v != t.Verdict:
			return "verdict  " + t.Verdict + " seen, " + v + " now: verdict changed since review", true
		}
		return "verdict  " + t.Verdict + " seen, unchanged", true
	}
	g, ok, err := j.group(t.Group.By, r)
	switch {
	case err != nil:
		return "members  " + strconv.Itoa(len(t.Group.Members)) + " bound; the group now is unknown: " + oneLine(err.Error()), false
	case !ok:
		return "members  " + strconv.Itoa(len(t.Group.Members)) + " bound; the findings logs given hold none of the group now", false
	case g.Digest != t.Group.Digest:
		return "members  " + strconv.Itoa(len(t.Group.Members)) + " bound, " + strconv.Itoa(len(g.Members)) +
			" now: members changed since review, and the review covers only those it bound", true
	}
	if changed := verdictsChanged(t.Group.Members, g.Members); changed > 0 {
		return "members  " + strconv.Itoa(len(t.Group.Members)) + " bound, unchanged; " + strconv.Itoa(changed) + " verdict(s) changed since review", true
	}
	return "members  " + strconv.Itoa(len(t.Group.Members)) + " bound, unchanged", true
}

// group is the group r names as the findings form it now under by.
func (j judge) group(by review.By, r review.Review) (review.Group, bool, error) {
	if _, formed := j.groups[by]; !formed {
		g, err := review.GroupFindings(by, r.Tenant, r.Project, j.findings)
		if err != nil {
			return review.Group{}, false, err
		}
		j.groups[by] = map[string]review.Group{}
		for _, grp := range g.Groups {
			j.groups[by][grp.ID] = grp
		}
	}
	g, ok := j.groups[by][r.Target.Group.ID]
	return g, ok, nil
}

// verdictsChanged counts the members of then whose verdict is another in
// now; both hold the same findings in order.
func verdictsChanged(then, now []review.Member) int {
	n := 0
	for i := range then {
		if i < len(now) && then[i].Verdict != now[i].Verdict {
			n++
		}
	}
	return n
}
