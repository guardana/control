package formatcompat

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The version and the member of a major no reader here reads.
const (
	unreadVersion = "9.3"
	addedMember   = "added_by_another_major"
)

// memberFirst is why a stable numbered format's reader does not judge the
// version before the members, by the format's name.
var memberFirst = map[string]string{
	"Wire messages": "protojson decodes the whole message, and refuses a field it does not know, before any member can be judged",
}

// Another major may hold members this reader has never heard of. Each reader
// of a stable numbered format still names the version, in every file that
// carries one: a refusal of the member alone would hide the upgrade.
func TestAnotherMajorIsRefusedByItsVersionWhateverItHolds(t *testing.T) {
	root := repoRoot(t)
	reg := registry(t)
	judged := 0
	for _, r := range readPage(t, root) {
		f := reg[r.name]
		if r.stability != "`stable`" || planOf(r).class != classNumbered {
			if f.versionFirst != "" {
				t.Errorf("%s judges its version first, and its row is not stable and numbered", r.name)
			}
			continue
		}
		if why, exempt := memberFirst[r.name]; exempt == (f.versionFirst != "") {
			t.Errorf("%s: versionFirst %q, and the reason it judges its members first %q", r.name, f.versionFirst, why)
		}
		if f.versionFirst == "" {
			continue
		}
		judged++
		t.Run(slug(r.name), func(t *testing.T) {
			readers := map[string]func(string) error{"the format's reader": f.read}
			maps.Copy(readers, f.also)
			dir := filepath.Join(root, fixturesDir, slug(r.name))
			for name, read := range readers {
				for _, p := range otherMajorProblems(dir, f.versionFirst, read) {
					t.Errorf("%s: %s", name, p)
				}
			}
		})
	}
	if judged == 0 {
		t.Fatal("no format's reader was judged")
	}
}

// otherMajorProblems reads every read- fixture of dir as another major would
// write it. A fixture's files are changed one extension at a time, so that a
// refusal of one kind of file, a directory's marker, does not stand in for
// another's.
func otherMajorProblems(dir, member string, read func(string) error) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	ran := 0
	for _, e := range entries {
		if fx, ok := parseFixture(e.Name(), e.IsDir()); !ok || !fx.read {
			continue
		}
		exts, err := extensions(filepath.Join(dir, e.Name()))
		if err != nil {
			return append(problems, err.Error())
		}
		for _, ext := range exts {
			ran++
			if p := otherMajorProblem(filepath.Join(dir, e.Name()), ext, member, read); p != "" {
				problems = append(problems, e.Name()+": its "+ext+" files of another major: "+p)
			}
		}
	}
	if ran == 0 {
		problems = append(problems, "no read- fixture was changed")
	}
	return problems
}

func otherMajorProblem(src, ext, member string, read func(string) error) string {
	parent, err := os.MkdirTemp("", "formatcompat-")
	if err != nil {
		return err.Error()
	}
	defer func() { _ = os.RemoveAll(parent) }()
	dst := filepath.Join(parent, "fixture"+filepath.Ext(src))
	if err := copyTree(src, dst, ""); err != nil {
		return err.Error()
	}
	err = eachFile(dst, func(path string) error {
		if filepath.Ext(path) != ext {
			return nil
		}
		return toOtherMajor(path, member)
	})
	if err != nil {
		return err.Error()
	}
	refusal := read(dst)
	switch {
	case refusal == nil:
		return "read"
	case !names(refusal.Error(), unreadVersion) || strings.Contains(refusal.Error(), addedMember):
		return "refused by " + refusal.Error() + ", which does not name " + unreadVersion + " alone"
	}
	return ""
}

// toOtherMajor rewrites the first version the file at path names, and adds
// the member the other major brought before it.
func toOtherMajor(path, member string) error {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a fixture the test staged
	if err != nil {
		return err
	}
	at := regexp.MustCompile(`"` + member + `":\s*"[0-9]+\.[0-9]+"`).FindIndex(b)
	if at == nil {
		return &fs.PathError{Op: "find " + member + " in", Path: path, Err: fs.ErrInvalid}
	}
	changed := slices.Concat(b[:at[0]], []byte(`"`+addedMember+`":1,"`+member+`":"`+unreadVersion+`"`), b[at[1]:])
	return os.WriteFile(path, changed, 0o600)
}

// extensions is each extension of the files under path, once.
func extensions(path string) ([]string, error) {
	found := map[string]bool{}
	err := eachFile(path, func(p string) error { found[filepath.Ext(p)] = true; return nil })
	return slices.Sorted(maps.Keys(found)), err
}

func eachFile(root string, do func(path string) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return do(path)
	})
}
