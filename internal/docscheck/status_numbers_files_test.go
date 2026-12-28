package docscheck

import (
	"encoding/json"
	"fmt"
	"go/constant"
	"io/fs"
	"strings"
	"testing"
)

// matching is the files pattern names; none is an error, since a count or a
// member of nothing shows nothing.
func (g goConsts) matching(pattern string) ([]string, error) {
	files, err := fs.Glob(g.fsys, pattern)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pattern, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no file matches %s", pattern)
	}
	return files, nil
}

func (g goConsts) countOf(pattern string) (constValue, error) {
	files, err := g.matching(pattern)
	if err != nil {
		return constValue{}, err
	}
	return constValue{n: constant.MakeInt64(int64(len(files)))}, nil
}

// jsonMember is the integer every file pattern names holds at the dotted
// path. A file without it, or with another value than the rest, is an error.
func (g goConsts) jsonMember(pattern, dotted string) (constValue, error) {
	files, err := g.matching(pattern)
	if err != nil {
		return constValue{}, err
	}
	var first int64
	for i, file := range files {
		n, err := g.integerAt(file, dotted)
		if err != nil {
			return constValue{}, fmt.Errorf("%s: %s: %w", file, dotted, err)
		}
		if i > 0 && n != first {
			return constValue{}, fmt.Errorf("%s holds %s %d and %s %d", files[0], dotted, first, file, n)
		}
		first = n
	}
	return constValue{n: constant.MakeInt64(first)}, nil
}

func (g goConsts) integerAt(file, dotted string) (int64, error) {
	data, err := fs.ReadFile(g.fsys, file)
	if err != nil {
		return 0, err
	}
	at := json.RawMessage(data)
	for _, key := range strings.Split(dotted, ".") {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(at, &object); err != nil {
			return 0, err
		}
		member, ok := object[key]
		if !ok {
			return 0, fmt.Errorf("no member %s", key)
		}
		at = member
	}
	var n *int64
	if err := json.Unmarshal(at, &n); err != nil {
		return 0, err
	}
	if n == nil {
		return 0, fmt.Errorf("the member is null")
	}
	return *n, nil
}

var filesTree = plantedFS{files: map[string]string{
	"packs/a/policy.json": `{"bundle": {"stale": 3600, "serial": 1, "text": "5", "none": null, "part": 1.5, "own": 1}}`,
	"packs/b/policy.json": `{"bundle": {"stale": 3600, "serial": 2, "text": "5", "none": null, "part": 1.5}}`,
	"packs/b/notes.txt":   "3600",
}}

func TestANumberIsReadFromTheFilesThatHoldIt(t *testing.T) {
	g := goConsts{fsys: filesTree, module: fixtureModule}
	for at, want := range map[string]int64{
		"packs/*/policy.json#bundle.stale": 3600,
		"len(packs/*/policy.json)":         2,
		"len(packs/b/*)":                   2,
	} {
		got, err := g.value(at)
		if err != nil {
			t.Errorf("%s: %v", at, err)
			continue
		}
		if n, exact := constant.Int64Val(got.n); !exact || n != want || got.duration {
			t.Errorf("%s is %v, duration %t; want %d", at, got.n, got.duration, want)
		}
	}
}

func TestANumberTheFilesDoNotHoldIsAnErrorThatNamesIt(t *testing.T) {
	g := goConsts{fsys: filesTree, module: fixtureModule}
	for at, want := range map[string]string{
		"packs/*/policy.json#bundle.serial":  "packs/a/policy.json holds bundle.serial 1 and packs/b/policy.json 2",
		"packs/*/policy.json#bundle.own":     "packs/b/policy.json: bundle.own: no member own",
		"packs/*/policy.json#gone.stale":     "packs/a/policy.json: gone.stale: no member gone",
		"packs/*/policy.json#bundle.text":    "bundle.text: json: cannot unmarshal string",
		"packs/*/policy.json#bundle.none":    "bundle.none: the member is null",
		"packs/*/policy.json#bundle.part":    "bundle.part: json: cannot unmarshal number 1.5",
		"packs/*/policy.json#bundle.stale.x": "bundle.stale.x: json: cannot unmarshal number",
		"packs/*/gone.json#bundle.stale":     "no file matches packs/*/gone.json",
		"len(packs/*/gone.json)":             "no file matches packs/*/gone.json",
		"len(packs/[)":                       "syntax error in pattern",
	} {
		if got, err := g.value(at); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s is %v with error %v; want an error that says %q", at, got.n, err, want)
		}
	}
}
