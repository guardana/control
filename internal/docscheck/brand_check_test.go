package docscheck

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// brandPatternNames is each brand constant the brand check looks for, with the
// shell variable its pattern carries it in.
var brandPatternNames = [][2]string{
	{"Name", "name"}, {"Slug", "slug"}, {"Gateway", "gateway"}, {"Notifier", "notifier"}, {"OTelNamespace", "otel"},
}

// brandPatternProblems names each constant the script does not read from the
// brand file, or reads and leaves out of its pattern.
func brandPatternProblems(script string) []string {
	var pattern strings.Builder
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, "pattern=") {
			pattern.WriteString(line)
		}
	}
	var problems []string
	for _, n := range brandPatternNames {
		read := regexp.MustCompile(`(?m)^` + n[1] + `="\$\(brand_const ` + n[0] + `\)"$`)
		if !read.MatchString(script) {
			problems = append(problems, fmt.Sprintf("the script does not read %s into %s", n[0], n[1]))
			continue
		}
		if !strings.Contains(pattern.String(), `$(ere_escape "${`+n[1]+`}")`) {
			problems = append(problems, fmt.Sprintf("the pattern lacks %s", n[0]))
		}
	}
	return problems
}

// TestTheBrandCheckLooksForEveryName: a name the pattern lacks survives a
// rename unseen. The first binary's name is the slug, so the slug carries it.
func TestTheBrandCheckLooksForEveryName(t *testing.T) {
	if brand.CLI != brand.Slug {
		t.Errorf("the first binary is %q and the slug %q: the pattern needs a name of its own for it", brand.CLI, brand.Slug)
	}
	script := strings.Join(readLines(t, repoFS(t), "scripts/check-brand.sh"), "\n")
	for _, p := range brandPatternProblems(script) {
		t.Errorf("scripts/check-brand.sh: %s", p)
	}

	for name, c := range map[string]struct{ old, replacement, want string }{
		"a name out of the pattern": {`|$(ere_escape "${notifier}")`, "", "the pattern lacks Notifier"},
		"a name never read":         {`notifier="$(brand_const Notifier)"`, `notifier="notifier"`, "does not read Notifier"},
	} {
		got := brandPatternProblems(replaceOnce(t, script, c.old, c.replacement))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
}

// makeVariable is the value of the one definition of name in the Makefile,
// its continued lines joined and its spaces folded.
func makeVariable(lines []string, name string) (string, error) {
	var values []string
	for i := 0; i < len(lines); i++ {
		value, ok := strings.CutPrefix(lines[i], name+" = ")
		if !ok {
			continue
		}
		for strings.HasSuffix(value, `\`) && i+1 < len(lines) {
			i++
			value = strings.TrimSuffix(value, `\`) + " " + lines[i]
		}
		values = append(values, strings.Join(strings.Fields(value), " "))
	}
	if len(values) != 1 {
		return "", fmt.Errorf("found %d definition(s) of %s, want 1", len(values), name)
	}
	return values[0], nil
}

// TestTheOfflineCheckBuildsWhatTheArchivesHold: the offline check runs the
// binaries it builds itself, so its build names each binary of an archive and
// the demo's server, without cgo and without local paths.
func TestTheOfflineCheckBuildsWhatTheArchivesHold(t *testing.T) {
	want := `CGO_ENABLED=0 $(GO) build -trimpath -o "$$tmp/bin/" ./cmd/` + brand.CLI + ` ./cmd/` + brand.Gateway +
		` ./cmd/` + brand.Notifier + ` ./examples/vulnerable-mcp-agent`
	lines := readLines(t, repoFS(t), "Makefile")
	got, err := makeVariable(lines, "OFFLINE_BUILD")
	if err != nil {
		t.Fatalf("Makefile: %v", err)
	}
	if got != want {
		t.Errorf("Makefile: OFFLINE_BUILD is\n%s\nwant\n%s", got, want)
	}
	if _, err := makeVariable(append(lines, "OFFLINE_BUILD = true"), "OFFLINE_BUILD"); err == nil {
		t.Error("a second definition of OFFLINE_BUILD is not refused")
	}
}
