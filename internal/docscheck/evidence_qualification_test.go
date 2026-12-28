package docscheck

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"regexp"
	"strings"
)

var (
	sha256Digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
	treeCommit   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// qualificationProblems says why the file at rel is no qualification result
// of this tree: every file it gives a digest of has to stand as it was, its
// upstream has to be what upstream.txt beside its case file pins, every case
// of that file has to have passed under a plane that exited 0. Its tree is
// held to its form alone, since an archive of the tree carries no history to
// resolve a commit in.
func qualificationProblems(fsys fs.FS, rel string) []string {
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return []string{"does not exist"}
	}
	var result map[string]any
	if json.Unmarshal(data, &result) != nil || result == nil {
		return []string{"is not a JSON object"}
	}
	if digest, _ := result["cases_digest"].(string); !sha256Digest.MatchString(digest) {
		return []string{"names no cases_digest of 64 lowercase hex digits"}
	}
	if tree, _ := result["tree"].(string); !treeCommit.MatchString(tree) {
		return []string{"names no tree of 40 lowercase hex digits"}
	}
	problems := append(digestProblems(fsys, result), exitProblems(result)...)
	cases, _ := result["cases"].(string)
	set, why := treeFile(fsys, cases)
	switch {
	case why != "":
		return problems
	case path.Dir(cases) != path.Dir(rel):
		return append(problems, "was run on "+cases+", which is not in its own directory")
	}
	problems = append(problems, upstreamProblems(fsys, path.Join(path.Dir(cases), "upstream.txt"), result["upstream"])...)
	return append(problems, caseProblems(cases, set, result)...)
}

// treeFile reads the file at rel, or says why rel names none: only a clean
// relative path that leads through no link stays inside the tree.
func treeFile(fsys fs.FS, rel string) ([]byte, string) {
	if !fs.ValidPath(rel) {
		return nil, "is no clean path relative to the root of this tree"
	}
	for p := rel; p != "."; p = path.Dir(p) {
		if info, err := fs.Lstat(fsys, p); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return nil, "leads through a link"
		}
	}
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return nil, "is no file of this tree"
	}
	return data, ""
}

// digestProblems holds each <key>_digest of result to the file <key> names.
func digestProblems(fsys fs.FS, result map[string]any) []string {
	var problems []string
	for _, digest := range sortedKeys(result) {
		key, ok := strings.CutSuffix(digest, "_digest")
		if !ok {
			continue
		}
		rel, _ := result[key].(string)
		if rel == "" {
			problems = append(problems, fmt.Sprintf("carries %s and names no file in %s", digest, key))
			continue
		}
		data, why := treeFile(fsys, rel)
		if why != "" {
			problems = append(problems, fmt.Sprintf("names %s %q, which %s", key, rel, why))
			continue
		}
		sum := sha256.Sum256(data)
		if stands := hex.EncodeToString(sum[:]); result[digest] != stands {
			problems = append(problems, fmt.Sprintf("names the %s %v, and %s has the sha256 %s", digest, result[digest], rel, stands))
		}
	}
	return problems
}

// exitProblems refuses a plane that did not exit 0, which fails a run whatever
// its cases say. The member is null where no plane ran, and a harness that
// starts none leaves it out.
func exitProblems(result map[string]any) []string {
	exit := result["plane_exit"]
	if exit == nil || exit == float64(0) {
		return nil
	}
	return []string{fmt.Sprintf("gives the plane_exit %#v, not 0 or null", exit)}
}

// upstreamProblems holds a result's upstream to the pins of the file at rel,
// key for key and both ways.
func upstreamProblems(fsys fs.FS, rel string, upstream any) []string {
	pins, why := readPins(fsys, rel)
	if why != "" {
		return []string{fmt.Sprintf("cannot be held to %s, %s", rel, why)}
	}
	named, ok := upstream.(map[string]any)
	if !ok {
		return []string{"names no upstream object"}
	}
	var problems []string
	for _, key := range sortedKeys(pins) {
		switch value, ok := named[key]; {
		case !ok:
			problems = append(problems, fmt.Sprintf("names no upstream %s, which %s pins", key, rel))
		case value != pins[key]:
			problems = append(problems, fmt.Sprintf("names the upstream %s %#v, and %s pins %q", key, value, rel, pins[key]))
		}
	}
	for _, key := range sortedKeys(named) {
		if _, ok := pins[key]; !ok {
			problems = append(problems, fmt.Sprintf("names an upstream %s, which %s does not pin", key, rel))
		}
	}
	return problems
}

func readPins(fsys fs.FS, rel string) (map[string]string, string) {
	data, why := treeFile(fsys, rel)
	if why != "" {
		return nil, "which " + why
	}
	pins := map[string]string{}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSuffix(line, "\n")
		key, value, _ := strings.Cut(line, "=")
		if _, twice := pins[key]; twice || key == "" || value == "" {
			return nil, fmt.Sprintf("whose line %q is not one key=value, once", line)
		}
		pins[key] = value
	}
	if len(pins) == 0 {
		return nil, "which pins nothing"
	}
	return pins, ""
}

// caseRun is one run of a case, over a transport where its case file names
// the transports each case is taken over.
type caseRun struct{ id, transport string }

func (r caseRun) String() string {
	if r.transport == "" {
		return fmt.Sprintf("case %q", r.id)
	}
	return fmt.Sprintf("case %q over %s", r.id, r.transport)
}

// caseProblems holds the results of result to the case file at rel, whose
// text is set: each run the file asks for once and passed, and no other.
func caseProblems(rel string, set []byte, result map[string]any) []string {
	var file map[string]any
	if json.Unmarshal(set, &file) != nil {
		return []string{"was run on " + rel + ", which is not a JSON object"}
	}
	runs := runsOf(file)
	if len(runs) == 0 {
		return []string{"was run on " + rel + ", which does not read as cases that each have an id of their own"}
	}
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
	if !reflect.DeepEqual(result["transports"], file["transports"]) {
		add("names the transports %v, and %s names %v", result["transports"], rel, file["transports"])
	}
	entries, ok := result["results"].([]any)
	if !ok {
		return append(problems, "holds no list in results")
	}
	judged := map[caseRun]int{}
	for _, run := range runs {
		judged[run] = 0
	}
	for _, entry := range entries {
		fields, _ := entry.(map[string]any)
		run := caseRun{id: fieldText(fields, "id"), transport: fieldText(fields, "transport")}
		_, asked := judged[run]
		switch verdict := fieldText(fields, "verdict"); {
		case run.id == "":
			add("holds an entry of results that names no case")
			continue
		case !asked:
			add("judges %s, which %s lacks", run, rel)
			continue
		case verdict != "pass":
			add("gives %s the verdict %q, not %q", run, verdict, "pass")
		}
		judged[run]++
	}
	return append(problems, countProblems(rel, runs, judged)...)
}

// countProblems says which of the case file's runs a result judged other than
// once.
func countProblems(rel string, runs []caseRun, judged map[caseRun]int) []string {
	var problems []string
	for _, run := range runs {
		switch n := judged[run]; {
		case n == 0:
			problems = append(problems, fmt.Sprintf("holds no verdict of %s of %s", run, rel))
		case n > 1:
			problems = append(problems, fmt.Sprintf("judges %s %d times", run, n))
		}
	}
	return problems
}

// runsOf is each run a case file asks for: every case, over every transport
// where the file names transports. A file with a case that has no id, or with
// one run twice, asks for none that can be told apart.
func runsOf(file map[string]any) []caseRun {
	transports := []any{""}
	if named, ok := file["transports"]; ok {
		transports, _ = named.([]any)
	}
	cases, _ := file["cases"].([]any)
	var runs []caseRun
	seen := map[caseRun]bool{}
	for _, transport := range transports {
		for _, c := range cases {
			fields, _ := c.(map[string]any)
			run := caseRun{id: fieldText(fields, "id"), transport: fmt.Sprint(transport)}
			if run.id == "" || seen[run] {
				return nil
			}
			seen[run] = true
			runs = append(runs, run)
		}
	}
	return runs
}

// fieldText is the value at key as text, "" where there is none. A null is
// not "", so a run whose transport is null is not one over no transport.
func fieldText(fields map[string]any, key string) string {
	value, ok := fields[key]
	if !ok {
		return ""
	}
	return fmt.Sprint(value)
}
