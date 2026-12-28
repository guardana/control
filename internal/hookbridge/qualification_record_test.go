package hookbridge_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// unnamedResults are the results files of runs made before a run named its
// cases and its tree, by the SHA-256 of their bytes. Nothing recorded those
// two then, so none is added to them: a run that replaces one of these files
// takes its line out.
var unnamedResults = map[string]string{
	"2.1.303-garbage.json": "10cdc24456caee540065eeea839a814349db457e21f11e0529468e5bea4a9d18",
	"2.1.303-rerun.json":   "52bd0577ab15433ec6f76c210ec4f8142d8cbdff766561e1efe9c3d7b97d0c6c",
	"2.1.303.json":         "e170d5a0c4de78fad2cc32fb1da1b93daa4247c76ce2f9d60b47ff8d9f3e0d3a",
	"2.1.310.json":         "6a5300b4db4f42764ef064f79bad837e693b204dbe9099ae5554253f1ed8a278",
}

// settingsTemplate is the one JSON file of a qualification that is no result.
const settingsTemplate = "settings.json"

var digestName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// recordMisses returns what is wrong with the results files under profiles:
// one that does not qualify a commit and is not listed, a listed one that is
// not the bytes it was, and a listed name that is not there exactly once.
func recordMisses(profiles string, listed map[string]string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(profiles, "*", "qualification", "*.json"))
	if err != nil {
		return nil, err
	}
	var miss []string
	seen, results := map[string]int{}, 0
	for _, path := range paths {
		name := filepath.Base(path)
		if name == settingsTemplate {
			continue
		}
		results++
		raw, err := os.ReadFile(path) //nolint:gosec // G304: a results file this package keeps
		if err != nil {
			return nil, err
		}
		want, isListed := listed[name]
		if !isListed {
			why := runGap(raw)
			check(&miss, why != "", "%s %s", path, why)
			continue
		}
		seen[name]++
		sum := sha256.Sum256(raw)
		check(&miss, hex.EncodeToString(sum[:]) != want, "%s is not the file it was; a new run takes its line out of the list", path)
	}
	for name := range listed {
		check(&miss, seen[name] != 1, "%s is listed and is there %d times", name, seen[name])
	}
	check(&miss, results == 0, "%s holds no results file", profiles)
	return miss, nil
}

// runGap returns why a results file is no qualification of a commit, or
// "": it names the digest of its cases and the commit of its tree, the tree
// had no changes, and the runtime's version was read before the first start
// and after the last and was the same.
func runGap(raw []byte) string {
	var r struct {
		CasesDigest  string `json:"cases_digest"`
		Tree         string `json:"tree"`
		TreeDirty    any    `json:"tree_dirty"`
		Version      string `json:"runtime_version"`
		VersionAfter string `json:"runtime_version_after"`
	}
	err := json.Unmarshal(raw, &r)
	switch {
	case err != nil || !digestName.MatchString(r.CasesDigest) || !commitName.MatchString(r.Tree):
		return "names no cases_digest of 64 and no tree of 40 lowercase hex digits"
	case r.TreeDirty != "false":
		return fmt.Sprintf(`tree_dirty is %#v, not "false"`, r.TreeDirty)
	case r.Version == "" || r.VersionAfter != r.Version:
		return fmt.Sprintf("names the runtime's version %q before the first start and %q after the last", r.Version, r.VersionAfter)
	}
	return ""
}

func TestAResultNamesItsCasesAndItsTree(t *testing.T) {
	miss, err := recordMisses("profiles", unnamedResults)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range miss {
		t.Error(m)
	}
}

// Each plant adds or changes one file beside a listed one, and must be the one
// thing reported; the listed one's digest is written here, not computed.
func TestAResultThatNamesNoRunIsCaught(t *testing.T) {
	const (
		listed = "1.2.3.json"
		body   = `{"cases": []}`
	)
	digest, tree := strings.Repeat("0a", 32), strings.Repeat("0b", 20)
	result := func(digest, tree string) string {
		return fmt.Sprintf(`{"cases_digest": %q, "tree": %q, "tree_dirty": "false", "runtime_version": "4 (R)", "runtime_version_after": "4 (R)"}`, digest, tree)
	}
	without := func(member string) string {
		return strings.Replace(result(digest, tree), member, "", 1)
	}
	instead := func(member, other string) string {
		return strings.Replace(result(digest, tree), member, other, 1)
	}
	for name, plant := range map[string]struct{ path, body, want string }{
		"nothing changed":                        {"one/qualification/" + listed, body, ""},
		"a new result that names both":           {"one/qualification/4.json", result(digest, tree), ""},
		"a new result that names neither":        {"one/qualification/4.json", body, "names no"},
		"no digest":                              {"one/qualification/4.json", result("", tree), "names no"},
		"no tree":                                {"one/qualification/4.json", result(digest, ""), "names no"},
		"a digest one digit short":               {"one/qualification/4.json", result(digest[1:], tree), "names no"},
		"a digest one digit long":                {"one/qualification/4.json", result(digest+"0", tree), "names no"},
		"a tree one digit short":                 {"one/qualification/4.json", result(digest, tree[1:]), "names no"},
		"a tree one digit long":                  {"one/qualification/4.json", result(digest, tree+"0"), "names no"},
		"a digest in capitals":                   {"one/qualification/4.json", result(strings.ToUpper(digest), tree), "names no"},
		"a tree in capitals":                     {"one/qualification/4.json", result(digest, strings.ToUpper(tree)), "names no"},
		"a result that is not JSON":              {"one/qualification/4.json", "not json", "names no"},
		"a tree with changes":                    {"one/qualification/4.json", instead(`"false"`, `"true"`), `tree_dirty is "true"`},
		"a tree whose changes are not known":     {"one/qualification/4.json", instead(`"false"`, `"unknown"`), `tree_dirty is "unknown"`},
		"a tree_dirty that is no string":         {"one/qualification/4.json", instead(`"false"`, `false`), `tree_dirty is false`},
		"no tree_dirty":                          {"one/qualification/4.json", without(`"tree_dirty": "false", `), `tree_dirty is <nil>`},
		"a changed tree under a letter's name":   {"one/qualification/rerun.json", instead(`"false"`, `"true"`), `tree_dirty is "true"`},
		"another version after the last start":   {"one/qualification/4.json", instead(`after": "4 (R)"`, `after": "5 (R)"`), `"4 (R)" before the first start and "5 (R)" after the last`},
		"a version read once":                    {"one/qualification/4.json", without(`, "runtime_version_after": "4 (R)"`), `"4 (R)" before the first start and "" after the last`},
		"no version at all":                      {"one/qualification/4.json", strings.ReplaceAll(result(digest, tree), "4 (R)", ""), `"" before the first start and "" after the last`},
		"a name that begins with a letter":       {"one/qualification/rerun.json", body, "names no"},
		"a new result under another profile":     {"two/qualification/4.json", body, "names no"},
		"a listed result with a byte more":       {"one/qualification/" + listed, body + "\n", "is not the file it was"},
		"a listed result given both by hand":     {"one/qualification/" + listed, result(digest, tree), "is not the file it was"},
		"a listed result under another profile":  {"two/qualification/" + listed, body, "is there 2 times"},
		"the settings template, which is no run": {"one/qualification/" + settingsTemplate, `{"hooks": {}}`, ""},
	} {
		profiles := t.TempDir()
		writeResult(t, profiles, "one/qualification/"+listed, body)
		writeResult(t, profiles, plant.path, plant.body)
		miss, err := recordMisses(profiles, map[string]string{listed: "4fb3f1e0285f669739cb084d8719889d3d0b0c0820ac80950226c2a0b57e42ec"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch {
		case plant.want == "" && len(miss) != 0:
			t.Errorf("%s: %v, want nothing reported", name, miss)
		case plant.want != "" && (len(miss) != 1 || !strings.Contains(miss[0], filepath.Base(plant.path)) || !strings.Contains(miss[0], plant.want)):
			t.Errorf("%s: %v, want one line on %s that says %q", name, miss, plant.path, plant.want)
		}
	}
}

// A listed file that is gone leaves a line that would excuse the next file of
// its name, and a directory with no results file examined nothing.
func TestAListOfResultsThatAreNotThereIsNoPass(t *testing.T) {
	profiles := t.TempDir()
	miss, err := recordMisses(profiles, nil)
	if err != nil || len(miss) != 1 || !strings.Contains(miss[0], "holds no results file") {
		t.Errorf("no results file at all: %v, %v", miss, err)
	}
	writeResult(t, profiles, "one/qualification/1.2.4.json", `{"cases": []}`)
	miss, err = recordMisses(profiles, map[string]string{
		"1.2.3.json": strings.Repeat("0", 64),
		"1.2.4.json": "4fb3f1e0285f669739cb084d8719889d3d0b0c0820ac80950226c2a0b57e42ec",
	})
	if err != nil || len(miss) != 1 || !strings.Contains(miss[0], "1.2.3.json is listed and is there 0 times") {
		t.Errorf("a listed result that is gone: %v, %v", miss, err)
	}
}

func writeResult(t *testing.T, profiles, path, body string) {
	t.Helper()
	full := filepath.Join(profiles, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
