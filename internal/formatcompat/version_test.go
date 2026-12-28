package formatcompat

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// memberFirst is why a stable numbered format's reader does not judge the
// version before the members, by the format's name.
var memberFirst = map[string]string{
	"Wire messages": "protojson decodes the whole message, and refuses a field it does not know, before any member can be judged",
}

// versionRule is how the readers of a numbered format refuse another major.
type versionRule struct {
	// member is the member that holds the version.
	member string
	// refusal is the error the readers wrap for a version they do not read.
	// Where they keep none, says is the whole of what their text says of
	// unreadVersion instead.
	refusal error
	says    string
	// identity holds each member that says the file is of this format at
	// all, and why: a file without it is no later major of the format.
	identity map[string]string
	// noVersion holds, by its slash-separated path below a fixture, each file
	// that carries no version, and why. Such a file is empty.
	noVersion map[string]string
}

// Another major may hold members this reader has never heard of, and lack or
// retype those it knows. Each reader of a stable numbered format still names
// the version, in every file that carries one: a refusal of a member alone
// would hide the upgrade.
func TestAnotherMajorIsRefusedByItsVersionWhateverItHolds(t *testing.T) {
	root := repoRoot(t)
	reg := registry(t)
	judged := 0
	for _, r := range readPage(t, root) {
		f := reg[r.name]
		if r.stability != "`stable`" || planOf(r).class != classNumbered {
			if f.versionFirst != nil {
				t.Errorf("%s judges its version first, and its row is not stable and numbered", r.name)
			}
			continue
		}
		if why, exempt := memberFirst[r.name]; exempt == (f.versionFirst != nil) {
			t.Errorf("%s: versionFirst %+v, and the reason it judges its members first %q", r.name, f.versionFirst, why)
		}
		if f.versionFirst == nil {
			continue
		}
		judged++
		t.Run(slug(r.name), func(t *testing.T) {
			readers := map[string]func(string) error{"the format's reader": f.read}
			maps.Copy(readers, f.also)
			dir := filepath.Join(root, fixturesDir, slug(r.name))
			for name, read := range readers {
				for _, p := range otherMajorProblems(dir, *f.versionFirst, read) {
					t.Errorf("%s: %s", name, p)
				}
			}
			for _, rel := range slices.Sorted(maps.Keys(f.versionFirst.noVersion)) {
				t.Logf("%s is empty and stands for no version: %s", rel, f.versionFirst.noVersion[rel])
			}
		})
	}
	if judged == 0 {
		t.Fatal("no format's reader was judged")
	}
}

// otherMajorProblems reads every read- fixture of dir as another major would
// write it, once for each planting. A fixture's files are changed one
// extension at a time, so that a refusal of one kind of file, a directory's
// marker, does not stand in for another's; files of one extension are
// changed together. A file noVersion names is left as it is.
func otherMajorProblems(dir string, rule versionRule, read func(string) error) []string {
	fixtures, err := readFixtures(dir)
	if err != nil {
		return []string{err.Error()}
	}
	problems := append(rule.problems(), noVersionProblems(dir, fixtures, rule.noVersion)...)
	held := map[string]bool{}
	ran := 0
	for _, name := range fixtures {
		src := filepath.Join(dir, name)
		exts, err := rule.membersByExt(src)
		if err != nil {
			return append(problems, name+": "+err.Error())
		}
		for _, ext := range slices.Sorted(maps.Keys(exts)) {
			for _, m := range exts[ext] {
				held[m] = true
			}
			for _, p := range plantings(exts[ext], rule) {
				ran++
				if s := otherMajorProblem(src, ext, rule, p, read); s != "" {
					problems = append(problems, fmt.Sprintf("%s: its %s files of another major, %s: %s", name, ext, p.what, s))
				}
			}
		}
	}
	if ran == 0 {
		problems = append(problems, "no read- fixture was changed")
	}
	for _, m := range slices.Sorted(maps.Keys(rule.identity)) {
		if !held[m] {
			problems = append(problems, fmt.Sprintf("%q is said to name the format, and no read- fixture holds it", m))
		}
	}
	return problems
}

// problems holds the rule to one way of knowing the refusal and to a reason
// for each member it leaves alone.
func (r versionRule) problems() []string {
	var problems []string
	if (r.refusal == nil) == (r.says == "") {
		problems = append(problems, "the rule needs the readers' refusal of a version or, where they keep none, its text")
	}
	for _, m := range slices.Sorted(maps.Keys(r.identity)) {
		if strings.TrimSpace(r.identity[m]) == "" {
			problems = append(problems, fmt.Sprintf("%q is said to name the format, and no reason is given", m))
		}
	}
	return problems
}

// refusalProblem says what is wrong with a reader's answer to files of the
// versions planted: anything but its refusal of a version, quoting one of
// them, and naming no member the other major added.
func (r versionRule) refusalProblem(got outcome, planted []string) string {
	quoted := func(v string) bool { return strings.Contains(got.text, strconv.Quote(v)) }
	switch {
	case got.err == nil:
		return "read"
	case r.refusal == nil && !strings.Contains(got.text, r.says):
		return fmt.Sprintf("refused by %s, which does not say %q", got.text, r.says)
	case r.refusal != nil && !errors.Is(got.err, r.refusal):
		return fmt.Sprintf("refused by %s, which is not %q", got.text, r.refusal)
	case r.refusal != nil && !slices.ContainsFunc(planted, quoted):
		return fmt.Sprintf("refused by %s, which does not quote %q", got.text, slices.Compact(planted))
	case strings.Contains(got.text, addedMember):
		return fmt.Sprintf("refused by %s, which names the member it added", got.text)
	}
	return ""
}

// readFixtures is the names of dir's read- fixtures.
func readFixtures(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	var found []string
	for _, e := range entries {
		if fx, ok := parseFixture(e.Name(), e.IsDir()); ok && fx.read {
			found = append(found, e.Name())
		}
	}
	return found, err
}

// noVersionProblems holds each file said to carry no version to being empty
// in every fixture that has it, so that no version can hide in one, under
// whatever member.
func noVersionProblems(dir string, fixtures []string, noVersion map[string]string) []string {
	var problems []string
	for _, rel := range slices.Sorted(maps.Keys(noVersion)) {
		if strings.TrimSpace(noVersion[rel]) == "" {
			problems = append(problems, rel+" is said to carry no version, and no reason is given")
		}
		held := false
		for _, name := range fixtures {
			files, err := filesOf(filepath.Join(dir, name))
			if err != nil {
				return append(problems, err.Error())
			}
			b, has := files[rel]
			held = held || has
			if b != "" {
				problems = append(problems, fmt.Sprintf("%s: %s is said to carry no version, and holds %d bytes", name, rel, len(b)))
			}
		}
		if !held {
			problems = append(problems, rel+" is said to carry no version, and no read- fixture holds it")
		}
	}
	return problems
}

// otherMajorProblem stages the fixture at src with p planted in its files of
// ext, and says what is wrong with the reader's answer.
func otherMajorProblem(src, ext string, rule versionRule, p planting, read func(string) error) string {
	parent, err := os.MkdirTemp("", "formatcompat-")
	if err != nil {
		return err.Error()
	}
	defer func() { _ = os.RemoveAll(parent) }()
	dst := filepath.Join(parent, "fixture"+filepath.Ext(src))
	if err := copyTree(src, dst, ""); err != nil {
		return err.Error()
	}
	var planted []string
	err = rule.eachVersioned(dst, func(path string) error {
		if filepath.Ext(path) != ext {
			return nil
		}
		return changeFile(path, rule.member, func(d document) document {
			unread := unreadOf(d.version(rule.member))
			planted = append(planted, unread)
			return p.change(d.with(rule.member, strconv.Quote(unread)))
		})
	})
	if err != nil {
		return err.Error()
	}
	got, err := readStaged(read, dst, "")
	if err != nil {
		return err.Error()
	}
	return rule.refusalProblem(got, planted)
}

// membersByExt is, by the extension of the files under path that carry a
// version, every member beside the version in them.
func (r versionRule) membersByExt(path string) (map[string][]string, error) {
	found := map[string][]string{}
	err := r.eachVersioned(path, func(p string) error {
		ext := filepath.Ext(p)
		b, err := os.ReadFile(p) //nolint:gosec // G304: a fixture the caller names
		if err != nil {
			return err
		}
		doc, err := versionedDocument(b, r.member)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		for _, m := range doc {
			if m.name != r.member && !slices.Contains(found[ext], m.name) {
				found[ext] = append(found[ext], m.name)
			}
		}
		return nil
	})
	return found, err
}

// eachVersioned is do of each file under root that noVersion does not name.
func (r versionRule) eachVersioned(root string, do func(path string) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if _, none := r.noVersion[filepath.ToSlash(rel)]; none {
			return nil
		}
		return do(path)
	})
}
