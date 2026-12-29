package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fixtureCases is a case set of one kind each. Its sha256, taken with
// shasum over these bytes, is fixtureDigest.
const fixtureCases = `{
  "about": "fixture",
  "timeout": "1s",
  "gateway_policy": {"apiVersion": "agent-policy/v1alpha1"},
  "cases": [
    {"id": "allow", "phase": "live", "ask": {"subject": {"type": "service", "id": "a"}, "action": "read", "resource": {"type": "doc", "id": "d"}}, "expected": "allowed", "kernel": "runs"},
    {"id": "meta", "phase": "live", "discovery": true, "expected": "agrees", "kernel": "doctor"},
    {"id": "e2e", "phase": "gateway", "scenario": {"kind": "x"}, "expected": "passed", "kernel": "runs"}
  ]
}
`

const fixtureDigest = "7be91d907f8b50ee34a61cfbb30da64a4510c383fb10f4ae30d98ce624dec370"

// The binaries a fixture run ran, and their sha256 taken with shasum.
const (
	fixtureTopazd       = "topazd\n"
	fixtureTopaz        = "topaz\n"
	fixtureTopazdDigest = "1264b7146703ec7d49fa26ef3635b8d001707540c3c086f5f2e08e10a0a81f45"
	fixtureTopazDigest  = "278cd9b58382fd6493a1cc983a3f169eda4b3b708d490f092a102c7d38c5c5ef"
)

const fixtureTree = "0123456789abcdef0123456789abcdef01234567"

func fixtureSet(t *testing.T) (*caseSet, []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cases.json")
	if err := os.WriteFile(path, []byte(fixtureCases), 0o600); err != nil {
		t.Fatal(err)
	}
	set, raw, err := loadCases(path)
	if err != nil {
		t.Fatalf("the fixture does not load: %v", err)
	}
	return set, raw
}

func seen(id, outcome string) observation {
	o := observation{ID: id}
	o.Observed.Outcome = outcome
	return o
}

// TestReportDigestsTheCaseSetsBytes: the digest is of the file as read,
// which shasum computed apart from this code.
func TestReportDigestsTheCaseSetsBytes(t *testing.T) {
	set, raw := fixtureSet(t)
	res, _, err := report(set, raw, nil, result{Tree: fixtureTree})
	if err != nil {
		t.Fatal(err)
	}
	if res.CasesDigest != fixtureDigest {
		t.Errorf("cases_digest = %s, want %s", res.CasesDigest, fixtureDigest)
	}
}

// reportArgs lays out a run of the fixture whose one ask was observed and
// returns report's arguments, writing to out.
func reportArgs(t *testing.T, out string, more ...string) []string {
	t.Helper()
	dir, digest := t.TempDir(), strings.Repeat("ab", 32)
	for name, text := range map[string]string{
		"cases.json": fixtureCases,
		"live.jsonl": `{"id":"allow","observed":{"outcome":"allowed","control_setting_off":"answer refused"}}` + "\n",
		"upstream.txt": "name=n\nsource=s\nversion=1\ncommit=c\nlicence=l\nasset=a.zip\nasset_sha256=" + digest +
			"\ntopazd_sha256=" + fixtureTopazdDigest + "\ntopaz_sha256=" + fixtureTopazDigest + "\n",
		"topazd": fixtureTopazd, "topaz": fixtureTopaz,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return append([]string{"report", "-cases", filepath.Join(dir, "cases.json"), "-cases-name", "cases.json",
		"-observed", filepath.Join(dir, "live.jsonl"), "-upstream", filepath.Join(dir, "upstream.txt"),
		"-binaries", dir, "-tree", fixtureTree, "-os", "test", "-out", out}, more...)
}

// TestReportNeedsThePlanesExit: a caller that does not say how the plane
// exited, or says what is no exit status, writes nothing.
func TestReportNeedsThePlanesExit(t *testing.T) {
	for _, more := range [][]string{nil, {"-plane-exit", ""}, {"-plane-exit", "clean"}, {"-plane-exit", "-1"}, {"-plane-exit", "256"}} {
		out := filepath.Join(t.TempDir(), "result.json")
		var stdout, stderr bytes.Buffer
		if status := run(context.Background(), reportArgs(t, out, more...), &stdout, &stderr); status != 2 || stderr.Len() == 0 {
			t.Errorf("%q: status %d, stderr %q; want 2 and the refusal", more, status, stderr.String())
		}
		if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%q: a result was written: %v", more, err)
		}
	}
}

// TestTheResultNamesWhatRan: the file holds the digest, the commit,
// the setup, and each case's reading with its control.
func TestTheResultNamesWhatRan(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	var stdout, stderr bytes.Buffer
	if status := run(context.Background(), reportArgs(t, out, "-plane-exit", "none"), &stdout, &stderr); status != 3 {
		t.Fatalf("status %d, want 3 for the two cases nobody observed: %s", status, stderr.String())
	}
	raw, err := os.ReadFile(filepath.Clean(out))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		CasesDigest string `json:"cases_digest"`
		Tree        string `json:"tree"`
		Setup       string `json:"setup"`
		Results     []struct {
			Observed *struct {
				Control string `json:"control_setting_off"`
			} `json:"observed"`
			Verdict string `json:"verdict"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.CasesDigest != fixtureDigest || got.Tree != fixtureTree || got.Setup != "pdp.allow_missing_request_id setting on, loopback plaintext" {
		t.Errorf("the result names digest %q, tree %q, setup %q", got.CasesDigest, got.Tree, got.Setup)
	}
	if len(got.Results) != 3 || got.Results[0].Verdict != "pass" || got.Results[0].Observed == nil ||
		got.Results[0].Observed.Control != "answer refused" || got.Results[1].Verdict != "unknown" {
		t.Errorf("the result holds %+v", got.Results)
	}
}

// TestTheResultNamesTheGoAndTheBinaries: the digests are those of the files
// that ran.
func TestTheResultNamesTheGoAndTheBinaries(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	var stdout, stderr bytes.Buffer
	if status := run(context.Background(), reportArgs(t, out, "-plane-exit", "none"), &stdout, &stderr); status != 3 {
		t.Fatalf("status %d, want 3: %s", status, stderr.String())
	}
	raw, err := os.ReadFile(filepath.Clean(out))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Go  string            `json:"go"`
		Ran map[string]string `json:"ran"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"topazd_sha256": fixtureTopazdDigest, "topaz_sha256": fixtureTopazDigest}
	if got.Go != runtime.Version() || !maps.Equal(got.Ran, want) {
		t.Errorf("the result names go %q and binaries %v, want %q and %v", got.Go, got.Ran, runtime.Version(), want)
	}
}

// TestReportRefusesABinaryThatIsNotThePinnedOne: what ran is hashed, not taken
// from upstream.txt, and one that differs or is missing leaves no result.
func TestReportRefusesABinaryThatIsNotThePinnedOne(t *testing.T) {
	for _, name := range []string{"topazd", "topaz"} {
		for _, missing := range []bool{false, true} {
			out := filepath.Join(t.TempDir(), "result.json")
			args := reportArgs(t, out, "-plane-exit", "none")
			path := filepath.Join(args[slices.Index(args, "-binaries")+1], name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if !missing {
				if err := os.WriteFile(path, []byte("another\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			if status := run(context.Background(), args, &stdout, &stderr); status != 2 || !strings.Contains(stderr.String(), name) {
				t.Errorf("%s, missing %v: status %d, stderr %q; want 2 and the binary named", name, missing, status, stderr.String())
			}
			if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s, missing %v: a result was written: %v", name, missing, err)
			}
		}
	}
}

// TestReportWritesNoResultItCannotPrint: a run whose verdicts reached nobody
// ends with 2, which says no result was left.
func TestReportWritesNoResultItCannotPrint(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	var stderr bytes.Buffer
	if status := run(context.Background(), reportArgs(t, out, "-plane-exit", "none"), noWriter{}, &stderr); status != 2 {
		t.Errorf("status %d, want 2", status)
	}
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a result was written: %v", err)
	}
}

type noWriter struct{}

func (noWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// TestAResultNeverReplacesAnything: a file at the path keeps its bytes, and a
// link is not followed, whether or not it leads anywhere.
func TestAResultNeverReplacesAnything(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	if err := os.WriteFile(path("file"), []byte("earlier"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"live": "file", "dangling": "absent"} {
		if err := os.Symlink(path(target), path(name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"file", "live", "dangling"} {
		var stdout, stderr bytes.Buffer
		if status := run(context.Background(), reportArgs(t, path(name), "-plane-exit", "none"), &stdout, &stderr); status != 2 || !strings.Contains(stderr.String(), "file exists") {
			t.Errorf("%s: status %d, stderr %q; want 2 and that something is there", name, status, stderr.String())
		}
	}
	if raw, err := os.ReadFile(path("file")); err != nil || string(raw) != "earlier" {
		t.Errorf("the earlier file holds %q, %v", raw, err)
	}
	if _, err := os.Lstat(path("absent")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the link was followed: %v", err)
	}
}

// openForReading is a new empty file at path that refuses a write.
func openForReading(t *testing.T, path string) *os.File {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestAResultThatCannotBeWrittenIsTakenAway: a write that fails leaves no part
// of a result.
func TestAResultThatCannotBeWrittenIsTakenAway(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := fillResult(openForReading(t, path), []byte("{}")); err == nil {
		t.Error("a write to a file open for reading succeeded")
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("part of a result is left: %v", err)
	}
}

// TestAFailedWriteTakesNoOtherFileAway: another file took the path before the
// write failed, and stays.
func TestAFailedWriteTakesNoOtherFileAway(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	f := openForReading(t, path)
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("another's"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fillResult(f, []byte("{}")); err == nil {
		t.Error("a write to a file open for reading succeeded")
	}
	if raw, err := os.ReadFile(filepath.Clean(path)); err != nil || string(raw) != "another's" {
		t.Errorf("the other file holds %q, %v", raw, err)
	}
}

// TestReportStatus: a failure outranks an unknown, an unknown outranks a
// pass, and a case nobody observed is unknown, never passed.
func TestReportStatus(t *testing.T) {
	set, raw := fixtureSet(t)
	for _, c := range []struct {
		name     string
		observed []observation
		status   int
		verdicts string
	}{
		{"every case passed", []observation{seen("allow", "allowed"), seen("meta", "agrees"), seen("e2e", "passed")}, 0, "pass pass pass"},
		{"one refused", []observation{seen("allow", "answer refused"), seen("meta", "agrees"), seen("e2e", "passed")}, 1, "fail pass pass"},
		{"one not observed", []observation{seen("allow", "allowed"), seen("meta", "agrees")}, 3, "pass pass unknown"},
		{"a failure beside an unknown", []observation{seen("allow", "denied"), seen("meta", "unknown")}, 1, "fail unknown unknown"},
		{"a scenario that could not run", []observation{seen("allow", "allowed"), seen("meta", "agrees"), seen("e2e", "could not run")}, 3, "pass pass unknown"},
		{"a scenario that failed", []observation{seen("allow", "allowed"), seen("meta", "agrees"), seen("e2e", "failed")}, 1, "pass pass fail"},
		{"metadata that disagrees", []observation{seen("allow", "allowed"), seen("meta", "disagrees"), seen("e2e", "passed")}, 1, "pass fail pass"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, status, err := report(set, raw, c.observed, result{Tree: fixtureTree})
			if err != nil {
				t.Fatal(err)
			}
			var verdicts []string
			for _, r := range res.Results {
				verdicts = append(verdicts, r.Verdict)
			}
			if got := strings.Join(verdicts, " "); got != c.verdicts || status != c.status {
				t.Errorf("verdicts %q status %d, want %q status %d", got, status, c.verdicts, c.status)
			}
		})
	}
}

// TestReportRefuses: an observation the set does not hold, two of one case,
// and a tree that is no commit are the harness's errors, status 2.
func TestReportRefuses(t *testing.T) {
	set, raw := fixtureSet(t)
	for _, c := range []struct {
		name     string
		observed []observation
		tree     string
	}{
		{"an unknown case", []observation{seen("other", "allowed")}, fixtureTree},
		{"a case twice", []observation{seen("allow", "allowed"), seen("allow", "denied")}, fixtureTree},
		{"a short tree", nil, fixtureTree[:39]},
		{"an upper-case tree", nil, strings.ToUpper(fixtureTree)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, status, err := report(set, raw, c.observed, result{Tree: c.tree}); err == nil || status != 2 {
				t.Errorf("status %d, error %v; want 2 and an error", status, err)
			}
		})
	}
}

// TestLoadCasesRefuses: every shape check refuses the one case that breaks it.
func TestLoadCasesRefuses(t *testing.T) {
	ask := `"ask": {"subject": {"type": "service", "id": "a"}, "action": "read", "resource": {"type": "doc", "id": "d"}}`
	set := func(cases string) string {
		return `{"about": "x", "timeout": "1s", "gateway_policy": {}, "cases": [` + cases + `]}`
	}
	for _, c := range []struct{ name, doc string }{
		{"an unknown member", set(`{"id": "a", "phase": "live", ` + ask + `, "expected": "allowed", "kernel": "k", "expect": "denied"}`)},
		{"a repeated id", set(`{"id": "a", "phase": "live", ` + ask + `, "expected": "allowed", "kernel": "k"}, {"id": "a", "phase": "live", ` + ask + `, "expected": "allowed", "kernel": "k"}`)},
		{"an id no file may carry", set(`{"id": "A/b", "phase": "live", ` + ask + `, "expected": "allowed", "kernel": "k"}`)},
		{"no kernel statement", set(`{"id": "a", "phase": "live", ` + ask + `, "expected": "allowed", "kernel": ""}`)},
		{"an ask expecting a scenario outcome", set(`{"id": "a", "phase": "live", ` + ask + `, "expected": "passed", "kernel": "k"}`)},
		{"an ask in the gateway phase", set(`{"id": "a", "phase": "gateway", ` + ask + `, "expected": "allowed", "kernel": "k"}`)},
		{"an ask and discovery at once", set(`{"id": "a", "phase": "live", ` + ask + `, "discovery": true, "expected": "allowed", "kernel": "k"}`)},
		{"discovery when stopped", set(`{"id": "a", "phase": "stopped", "discovery": true, "expected": "agrees", "kernel": "k"}`)},
		{"a scenario outside the gateway phase", set(`{"id": "a", "phase": "live", "scenario": {}, "expected": "passed", "kernel": "k"}`)},
		{"no case", set(``)},
		{"no timeout", `{"about": "x", "timeout": "0s", "cases": [{"id": "a", "phase": "live", ` + ask + `, "expected": "allowed", "kernel": "k"}]}`},
		{"a scenario without the policy", `{"about": "x", "timeout": "1s", "cases": [{"id": "a", "phase": "gateway", "scenario": {}, "expected": "passed", "kernel": "k"}]}`},
		{"two documents", set(`{"id": "a", "phase": "live", `+ask+`, "expected": "allowed", "kernel": "k"}`) + "{}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cases.json")
			if err := os.WriteFile(path, []byte(c.doc), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := loadCases(path); err == nil {
				t.Error("loaded")
			}
		})
	}
}

// TestReadUpstreamRefuses: the pinned file has every key once, nothing else,
// and digests of 64 lowercase hex digits.
func TestReadUpstreamRefuses(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	good := "name=n\nsource=s\nversion=1\ncommit=c\nlicence=l\nasset=a.zip\nasset_sha256=" + digest +
		"\ntopazd_sha256=" + digest + "\ntopaz_sha256=" + digest + "\n"
	write := func(t *testing.T, text string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "upstream.txt")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if u, err := readUpstream(write(t, good)); err != nil || u.TopazdSHA256 != digest || u.Version != "1" {
		t.Fatalf("the good file: %+v, %v", u, err)
	}
	for _, c := range []struct{ name, text string }{
		{"a key missing", strings.Replace(good, "commit=c\n", "", 1)},
		{"a key twice", good + "name=m\n"},
		{"an unknown key", good + "url=u\n"},
		{"an empty value", strings.Replace(good, "licence=l", "licence=", 1)},
		{"an upper-case digest", strings.Replace(good, "topaz_sha256="+digest, "topaz_sha256="+strings.ToUpper(digest), 1)},
		{"a short digest", strings.Replace(good, "asset_sha256="+digest, "asset_sha256="+digest[:62], 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := readUpstream(write(t, c.text)); err == nil {
				t.Error("read")
			}
		})
	}
}
