package formatseeds

import (
	"strings"
	"testing"
	"testing/fstest"
)

// plantedSource is a package of two readers whose one target, in the file
// named, reads notes through a helper; seeding is what a case puts in the
// target.
func plantedSource(file, seeding string) fstest.MapFS {
	return fstest.MapFS{
		"internal/p/read.go": {Data: []byte("package p\n\nfunc readNote(raw []byte) {}\nfunc readMark(raw []byte) {}\n")},
		"internal/p/" + file: {Data: []byte("package p\n\nfunc FuzzNotes(f *testing.F) {\n" + seeding + "\n\tf.Fuzz(holds)\n}\n" +
			"func holds(t *testing.T, raw []byte) { readNote(raw) }\n")},
		"internal/q/read.go":      {Data: []byte("package q\n\nfunc Read(raw []byte) {}\n")},
		"internal/q/fuzz_test.go": {Data: []byte("package q\n\nfunc FuzzOther(f *testing.F) { f.Fuzz(func(t *testing.T, raw []byte) { q.Read(raw) }) }\n")},
	}
}

const (
	loopHead    = `for _, b := range formatseeds.Files(f, "notes"`
	seededNotes = loopHead + `) { f.Add(b) }`
	unseeded    = "is added by no fuzz target that calls internal/p.readNote"
)

// Each case is one way a fixture would go unseeded unseen, or a row of the
// table would stand for nothing; the ones that want nothing pass.
func TestTheInventoryRefusesAFixtureLeftOut(t *testing.T) {
	mark := reading{reader: "internal/p.readMark", untargeted: true}
	note := reading{files: "*.json", reader: "internal/p.readNote"}
	lock := reading{files: "*.lock", beside: "marks"}
	base := []reading{note, lock}
	for name, c := range map[string]struct {
		seeding string
		file    string
		notes   []reading
		marks   []reading
		want    string
	}{
		"the base":                     {seededNotes, "", base, []reading{mark}, ""},
		"a pattern that takes each":    {loopHead + `, "read-*", "refuse-*") { f.Add(b, true) }`, "", base, []reading{mark}, ""},
		"an inner loop over payloads":  {`for _, l := range formatseeds.Payloads(f, "notes") { for _, b := range split(l) { f.Add(b) } }`, "", base, []reading{mark}, ""},
		"no loop":                      {"", "", base, []reading{mark}, "notes: read-1.0.json " + unseeded},
		"a pattern of refusals alone":  {loopHead + `, "refuse-*") { f.Add(b) }`, "", base, []reading{mark}, "notes: read-1.0.json " + unseeded},
		"a pattern of no refusal":      {loopHead + `, "read-*") { f.Add(b) }`, "", base, []reading{mark}, "notes: refuse-major-2.0.json " + unseeded},
		"a loop under a condition":     {"if false { " + seededNotes + " }", "", base, []reading{mark}, unseeded},
		"an add under a condition":     {loopHead + `) { if false { f.Add(b) } }`, "", base, []reading{mark}, unseeded},
		"an add after a continue":      {loopHead + `) { continue; f.Add(b) }`, "", base, []reading{mark}, unseeded},
		"an add of something else":     {loopHead + `) { f.Add(nil) }`, "", base, []reading{mark}, unseeded},
		"an inner loop over another":   {loopHead + `) { for _, b := range others { f.Add(b) } }`, "", base, []reading{mark}, unseeded},
		"a loop that adds nothing":     {loopHead + `) { _ = b }`, "", base, []reading{mark}, unseeded},
		"a loop in a comment":          {"// " + seededNotes, "", base, []reading{mark}, unseeded},
		"a slug that is no literal":    {`for _, b := range formatseeds.Files(f, notes) { f.Add(b) }`, "", base, []reading{mark}, unseeded},
		"a pattern that is no literal": {loopHead + `, few) { f.Add(b) }`, "", base, []reading{mark}, unseeded},
		"another package's Files":      {`for _, b := range other.Files(f, "notes") { f.Add(b) }`, "", base, []reading{mark}, unseeded},
		"a file go test leaves out":    {seededNotes, "fuzz.go", base, []reading{mark}, unseeded},
		"another reader's target": {seededNotes, "", []reading{{reader: "internal/q.Read"}}, []reading{mark},
			"notes: read-1.0.json is added by no fuzz target that calls internal/q.Read"},
		"a second reader left out": {seededNotes, "", append([]reading{{reader: "internal/q.Read"}}, base...), []reading{mark},
			"notes: read-1.0.json is added by no fuzz target that calls internal/q.Read"},
		"seeds of a target that reads something else": {seededNotes + "\n" + `for _, b := range formatseeds.Files(f, "marks") { f.Add(b) }`, "", base, []reading{mark},
			"marks: internal/p.FuzzNotes adds its fixtures and calls no reader of them"},
		"a file no row names":           {seededNotes, "", []reading{note}, []reading{mark}, "notes/read.lock: no reader is named"},
		"a format no row names":         {seededNotes, "", base, nil, "marks/read.txt: no reader is named"},
		"a row of no file":              {seededNotes, "", append([]reading{{files: "*.yaml", beside: "marks"}}, base...), []reading{mark}, `notes: no fixture matches "*.yaml"`},
		"a file of no other format":     {seededNotes, "", []reading{note, {files: "*.lock", beside: "tags"}}, []reading{mark}, `notes: "tags" is no other format`},
		"a file of its own format":      {seededNotes, "", []reading{note, {files: "*.lock", beside: "notes"}}, []reading{mark}, `notes: "notes" is no other format`},
		"an untargeted reader a target": {seededNotes, "", base, []reading{{reader: "internal/p.readNote", untargeted: true}}, "marks: internal/p.FuzzNotes calls internal/p.readNote; seed it"},
		"a reader that is gone":         {seededNotes, "", base, []reading{{reader: "internal/p.readMarks", untargeted: true}}, "marks: internal/p.readMarks is not declared"},
		"a row with no reader":          {seededNotes, "", base, []reading{{untargeted: true}}, "marks:  is not declared"},
	} {
		file := c.file
		if file == "" {
			file = "fuzz_test.go"
		}
		src, err := parseTree(plantedSource(file, c.seeding), "internal")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		held := map[string]map[string]bool{
			"notes": {"read-1.0.json": true, "refuse-major-2.0.json": true, "read.lock": true, "read.pid": false},
			"marks": {"read.txt": true},
		}
		got := strings.Join(problems(held, src, map[string][]reading{"notes": c.notes, "marks": c.marks}), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: problems %q, want one saying %q", name, got, c.want)
		}
	}
}

func TestAReaderOfNoFormatIsRefused(t *testing.T) {
	src, err := parseTree(plantedSource("fuzz_test.go", ""), "internal")
	if err != nil {
		t.Fatal(err)
	}
	got := problems(map[string]map[string]bool{}, src, map[string][]reading{"tags": {{reader: "internal/p.readMark", untargeted: true}}})
	if len(got) != 1 || got[0] != "tags: a reader is named for a format with no fixtures" {
		t.Errorf("problems %q", got)
	}
}

// A test's loop, and a target's helper, seed nothing by their own word.
func TestOnlyATargetSeeds(t *testing.T) {
	for _, head := range []string{"func TestNotes(f *testing.T)", "func seedNotes(f *testing.F)", "func (n note) FuzzNotes(f *testing.F)"} {
		src, err := parseTree(fstest.MapFS{"internal/p/p_test.go": {Data: []byte("package p\n\n" + head + " {\n" + seededNotes + "\n}\n")}}, "internal")
		if err != nil || len(src.seeds) != 0 {
			t.Errorf("%s: seeds %v, %v; want none", head, src, err)
		}
	}
}

func TestATreeThatCannotBeReadIsNoPass(t *testing.T) {
	if _, err := parseTree(fstest.MapFS{"internal/p/p_test.go": {Data: []byte("package")}}, "internal"); err == nil {
		t.Error("a file that does not parse was passed over")
	}
	if _, err := parseTree(fstest.MapFS{}, "internal"); err == nil {
		t.Error("a missing directory was passed over")
	}
	if got, err := formats(fstest.MapFS{"README.md": {}}); err == nil {
		t.Errorf("a tree of no format gave %v", got)
	}
}
