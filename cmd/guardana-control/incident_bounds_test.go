package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/guardana/control/internal/segmentlog"
)

// refusedIncidentInput is what incident export prints when it refuses the
// file at path under flagName, which must be its only output, on one line.
func refusedIncidentInput(t *testing.T, flagName, path string) string {
	t.Helper()
	code, stdout, stderr := exportOf(t, 1, "--findings", filepath.Join(filepath.Dir(path), "absent"), "--"+flagName, path)
	if code != exitFail || stdout != "" || !strings.Contains(stderr, "--"+flagName+" ") {
		t.Fatalf("exit %d, %d bytes of a package, stderr %.600q; want 1, none and a refusal of --%s", code, len(stdout), stderr, flagName)
	}
	return stderr
}

// TestIncidentExportReadsCoverageOf64MiBAndNoMore: both files are sparse and
// hold no newline, so the one at the bound is refused for its first line,
// after the bound let it through.
func TestIncidentExportReadsCoverageOf64MiBAndNoMore(t *testing.T) {
	const overLine, overFile = "line 1 is over 1048576 bytes", "limit 67108864"
	for size, c := range map[int64]struct{ says, not string }{67108864: {overLine, overFile}, 67108865: {overFile, overLine}} {
		path := filepath.Join(t.TempDir(), "coverage.jsonl")
		writeFixture(t, path, "")
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		if got := refusedIncidentInput(t, "coverage", path); !strings.Contains(got, c.says) || strings.Contains(got, c.not) {
			t.Errorf("coverage of %d bytes: %.600q, want %q and not %q", size, got, c.says, c.not)
		}
	}
}

// TestIncidentExportCutsAndQuotesWhatAPresetRefusalRepeats: a member name, a
// kind and a record kind of 60,000 bytes are each cut in the refusal, and one
// of control characters is printed as escapes, never as it is.
func TestIncidentExportCutsAndQuotesWhatAPresetRefusalRepeats(t *testing.T) {
	const long = 60000
	plain, control := strings.Repeat("n", long), strings.Repeat(`\u001b\u009b\n\u202e`, long/20)
	plainCut := `"` + strings.Repeat("n", 64) + `..."`
	controlCut := `"` + strings.Repeat(`\x1b\u009b\n\u202e`, 9) + `\x1b..."`
	member := func(name string) string { return `{"kind":"incident-preset/v1alpha1","` + name + `":1}` }
	kind := func(kind string) string { return `{"kind":"` + kind + `","preset_id":"p","requirements":[]}` }
	record := func(kind string) string {
		return `{"kind":"incident-preset/v1alpha1","preset_id":"p","requirements":[{"requirement_id":"r","title":"T","records":["` + kind + `"]}]}`
	}
	for name, c := range map[string]struct{ preset, says string }{
		"a name the format could spell": {member(plain),
			`json: unknown field "` + strings.Repeat("n", 233) + "..." + strings.Repeat("n", 253) + `"; a preset names`},
		"a name of control characters":        {member(control), "the member " + controlCut + " is not one"},
		"a kind":                              {kind(plain), "kind " + plainCut + ", want incident-preset/v1alpha1"},
		"a kind of control characters":        {kind(control), "kind " + controlCut + ", want incident-preset/v1alpha1"},
		"a record kind":                       {record(plain), "record kind " + plainCut + " is not one"},
		"a record kind of control characters": {record(control), "record kind " + controlCut + " is not one"},
	} {
		path := filepath.Join(t.TempDir(), "preset.json")
		writeFixture(t, path, c.preset)
		got := refusedIncidentInput(t, "preset", path)
		if len(got) >= 1<<10+len(path) {
			t.Errorf("%s: a refusal of %d bytes, want under 1 KiB and the path", name, len(got))
		}
		if !strings.Contains(got, c.says) {
			t.Errorf("%s: %.900q does not say %q", name, got, c.says)
		}
		if i := strings.IndexFunc(strings.TrimSuffix(got, "\n"), func(r rune) bool { return !unicode.IsPrint(r) }); i >= 0 {
			t.Errorf("%s: %.900q holds a character that does not print at byte %d", name, got, i)
		}
	}
}

// TestAPresetsRefusalIsCutAsCoveragesIs: the decoder's text of one member
// name reads the same whichever of the two files holds it.
func TestAPresetsRefusalIsCutAsCoveragesIs(t *testing.T) {
	for _, n := range []int{490, 491, 60000} {
		member := `"` + strings.Repeat("n", n) + `":1`
		fault := func(flagName, body string) string {
			path := filepath.Join(t.TempDir(), flagName)
			writeFixture(t, path, body)
			_, after, found := strings.Cut(refusedIncidentInput(t, flagName, path), "json: ")
			if end := strings.LastIndex(after, `"`); found && end >= 0 {
				return after[:end+1]
			}
			t.Fatalf("--%s: a refusal without the decoder's text", flagName)
			return ""
		}
		preset := fault("preset", `{"kind":"incident-preset/v1alpha1",`+member+`}`)
		if lines := fault("coverage", `{"kind":"coverage-lines/v1alpha1",`+member+`}`+"\n"); preset != lines {
			t.Errorf("a name of %d bytes: --preset says %.600q, and --coverage %.600q", n, preset, lines)
		}
	}
}

// TestIncidentExportCutsTheKindAFindingsLogNames: a log whose manifest names
// a kind of 60,000 bytes is refused with 128 of them, quoted, and the count
// of the rest.
func TestIncidentExportCutsTheKindAFindingsLogNames(t *testing.T) {
	tr := newStopTree(t)
	dir := ownerDir(t, filepath.Join(tr.dir, "sealed"))
	sealedFindings(t, dir, finding(1, tr.open, denial, confirmed))
	manifest := filepath.Join(dir, segmentlog.ManifestName)
	held, err := os.ReadFile(manifest) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	const kind = `"kind":"findings"`
	if strings.Count(string(held), kind) != 1 {
		t.Fatalf("the manifest does not hold %s once: %s", kind, held)
	}
	writeFixture(t, manifest, strings.Replace(string(held), kind, `"kind":"`+strings.Repeat("n", 60000)+`"`, 1))
	code, stdout, stderr := exportOf(t, 1, "--findings", dir)
	if code != exitFail || stdout != "" {
		t.Errorf("exit %d and %d bytes of a package, want 1 and none", code, len(stdout))
	}
	if want := `reads a log of "` + strings.Repeat("n", 128) + `" (truncated, 59872 more byte(s))`; !strings.Contains(stderr, want) {
		t.Errorf("%.600q does not say %q", stderr, want)
	}
	if len(stderr) >= 1<<10+len(dir) {
		t.Errorf("a refusal of %d bytes, want under 1 KiB and the path", len(stderr))
	}
}
