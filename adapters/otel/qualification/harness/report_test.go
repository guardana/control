package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	fixtureTree = "0123456789abcdef0123456789abcdef01234567"
	// The two files that ran and their digests, taken outside this program.
	fixtureAsset        = "asset\n"
	fixtureAssetDigest  = "38e2f84393baeb97ad9debdb0b096d4cceb12d9fc4204df0f351eb4fe919962f"
	fixtureBinary       = "binary\n"
	fixtureBinaryDigest = "58eaf5a78d580f5dbd49d31a5b733094169b31bfdf49055b74bcac2877d8f58c"
	fixtureCases        = `{"about": "x", "request_timeout": "1s", "step_timeout": "1s", "backoff": "1s", "max_backoff": "1s", "in_flight": 1, "cases": [` +
		`{"id": "one", "records": "evidence", "max_batch": 2, "stored": [1, 2], "quarantined": [], "exporter": "e", "steps": [` +
		`{"collector": {}, "append": [0, 0], "expect": {"acknowledged": 2, "refused": 0, "retried": ["auth"], "min_retries": 0, "statuses": [200], "failures": []}}]},` +
		`{"id": "two", "records": "evidence", "max_batch": 2, "stored": [1], "may_repeat": true, "quarantined": [2], "exporter": "e", "steps": [` +
		`{"collector": {}, "append": [0, 0], "expect": {"acknowledged": 2, "refused": 3, "min_retries": 1}}]}]}` + "\n"
	fixtureCasesDigest = "e043d17269d2cabb611790a510f948bc49c7d9df4f9913cbd18113921049005a"
)

// fixtureRan is the digests of the two files that ran.
var fixtureRan = digests{AssetSHA256: fixtureAssetDigest, BinarySHA256: fixtureBinaryDigest}

// digestOf is text's sha256, in hex.
func digestOf(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

// fixtureSet is fixtureCases as the harness reads it.
func fixtureSet(t *testing.T) *caseSet {
	t.Helper()
	set, err := loadCases([]byte(fixtureCases))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// goodOne and goodTwo are what a passing run of each fixture case saw.
func goodOne() *observed {
	return &observed{Steps: []observedStep{{Acknowledged: 2, Retried: map[string]uint64{}, Exchanges: []exchange{{Status: 200, Times: 1}}}},
		Stored: []int{1, 2}, Quarantined: []int{}}
}

func goodTwo() *observed {
	return &observed{Steps: []observedStep{{Acknowledged: 2, Refused: 3, Retried: map[string]uint64{"server": 1}, Exchanges: []exchange{{Status: 503, Times: 1}}}},
		Stored: []int{1, 1}, Repeated: 1, Quarantined: []int{2}}
}

// TestJudge: each fact a case can miss fails it by its own sentence, and what
// was not seen is unknown.
func TestJudge(t *testing.T) {
	set := fixtureSet(t)
	for _, c := range []struct {
		name, verdict, says string
		change              func(o *observed)
	}{
		{"as expected", verdictPass, "", func(*observed) {}},
		{"stored in another order", verdictPass, "", func(o *observed) { o.Stored = []int{2, 1} }},
		{"a class of retry it allows", verdictPass, "", func(o *observed) { o.Steps[0].Retried["auth"] = 4 }},
		{"one acknowledged less", verdictFail, "1 records acknowledged, want 2", func(o *observed) { o.Steps[0].Acknowledged = 1 }},
		{"one acknowledged more", verdictFail, "3 records acknowledged, want 2", func(o *observed) { o.Steps[0].Acknowledged = 3 }},
		{"one refused", verdictFail, "1 requests refused, want 0", func(o *observed) { o.Steps[0].Refused = 1 }},
		{"another class of retry", verdictFail, `1 requests sent again as "server"`, func(o *observed) { o.Steps[0].Retried["server"] = 1 }},
		{"another status too", verdictFail, "the collector answered [200 500], want [200]", func(o *observed) {
			o.Steps[0].Exchanges = append(o.Steps[0].Exchanges, exchange{Status: 500, Times: 1})
		}},
		{"no answer", verdictFail, "the collector answered [], want [200]", func(o *observed) { o.Steps[0].Exchanges = nil }},
		{"a request that failed", verdictFail, `requests failed as ["timeout"], want []`, func(o *observed) {
			o.Steps[0].Exchanges = append(o.Steps[0].Exchanges, exchange{Failure: failedTimeout, Times: 1})
		}},
		{"a record missing", verdictFail, "stored records [1], want [1 2]", func(o *observed) { o.Stored = []int{1} }},
		{"a record twice", verdictFail, "stored records [1 2 2], want [1 2]", func(o *observed) { o.Stored = []int{1, 2, 2} }},
		{"a record quarantined", verdictFail, "the quarantine holds records [2], want []", func(o *observed) { o.Quarantined = []int{2} }},
		{"a stranger", verdictFail, "a stored body of 3 bytes", func(o *observed) { o.Strangers = []string{"a stored body of 3 bytes"} }},
		{"an exporter that ended", verdictFail, "the exporter: ended", func(o *observed) { o.ExporterError = "ended" }},
		{"not run", verdictUnknown, "no port", func(o *observed) { o.NotRun = "no port" }},
		{"a step not seen", verdictUnknown, "0 of the case's 1 steps", func(o *observed) { o.Steps = nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := goodOne()
			c.change(o)
			verdict, why := judge(set.Cases[0], o)
			if verdict != c.verdict || !strings.Contains(strings.Join(why, "\n"), c.says) || (len(why) == 0) != (verdict == verdictPass) {
				t.Errorf("%s %q, want %s saying %q", verdict, why, c.verdict, c.says)
			}
		})
	}
}

// TestJudgeAnOutage: a case that may store twice still has to hold every
// record, and too few retries fail one that waits for them.
func TestJudgeAnOutage(t *testing.T) {
	c := fixtureSet(t).Cases[1]
	if verdict, why := judge(c, goodTwo()); verdict != verdictPass {
		t.Errorf("the good one is %s: %q", verdict, why)
	}
	for says, change := range map[string]func(o *observed){
		"stored records [], want [1]":              func(o *observed) { o.Stored = []int{} },
		"stored records [1 2], want [1]":           func(o *observed) { o.Stored = []int{1, 2} },
		"holds records [2 2], want [2]":            func(o *observed) { o.Quarantined = []int{2, 2} },
		"0 requests sent again, want at least 1":   func(o *observed) { o.Steps[0].Retried = nil },
		"2 requests refused, want 3":               func(o *observed) { o.Steps[0].Refused = 2 },
		"a quarantined line of 9 bytes, sha256 ab": func(o *observed) { o.Strangers = []string{"a quarantined line of 9 bytes, sha256 ab"} },
	} {
		o := goodTwo()
		change(o)
		if verdict, why := judge(c, o); verdict != verdictFail || !strings.Contains(strings.Join(why, "\n"), says) {
			t.Errorf("%s %q, want a failure saying %q", verdict, why, says)
		}
	}
}

// TestReportStatus: a failure outranks an unknown, an unknown outranks a pass,
// and a case nobody observed is unknown, never passed.
func TestReportStatus(t *testing.T) {
	set := fixtureSet(t)
	seen := func(id string, o *observed) observation { return observation{ID: id, Observed: *o} }
	failed, notRun := goodOne(), goodOne()
	failed.Stored, notRun.NotRun = []int{}, "no port"
	for _, c := range []struct {
		name     string
		seen     []observation
		status   int
		verdicts string
	}{
		{"every case passed", []observation{seen("one", goodOne()), seen("two", goodTwo())}, 0, "pass pass"},
		{"one failed", []observation{seen("one", failed), seen("two", goodTwo())}, 1, "fail pass"},
		{"one not observed", []observation{seen("one", goodOne())}, 3, "pass unknown"},
		{"one not run", []observation{seen("one", notRun), seen("two", goodTwo())}, 3, "unknown pass"},
		{"a failure before an unknown", []observation{seen("one", failed)}, 1, "fail unknown"},
		{"nothing observed", nil, 3, "unknown unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, status, err := report(set, nil, c.seen, result{Tree: fixtureTree, Ran: fixtureRan})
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
// a tree that is no commit and a file that ran named by no digest are the
// harness's errors, status 2, each saying which it is.
func TestReportRefuses(t *testing.T) {
	set := fixtureSet(t)
	one := observation{ID: "one", Observed: *goodOne()}
	for _, c := range []struct {
		name string
		seen []observation
		tree string
		ran  digests
		says string
	}{
		{"an unknown case", []observation{{ID: "other"}}, fixtureTree, fixtureRan, "an observation of other"},
		{"a case twice", []observation{one, one}, fixtureTree, fixtureRan, "case one observed twice"},
		{"a short tree", nil, fixtureTree[:39], fixtureRan, "is not a commit"},
		{"an upper-case tree", nil, strings.ToUpper(fixtureTree), fixtureRan, "is not a commit"},
		{"no digest of the binary", nil, fixtureTree, digests{AssetSHA256: fixtureAssetDigest}, `binary_sha256 "" is not`},
		{"a short digest of the binary", nil, fixtureTree, digests{fixtureAssetDigest, fixtureBinaryDigest[:63]}, "binary_sha256 "},
		{"no digest of the asset", nil, fixtureTree, digests{BinarySHA256: fixtureBinaryDigest}, `asset_sha256 "" is not`},
	} {
		if _, status, err := report(set, nil, c.seen, result{Tree: c.tree, Ran: c.ran}); err == nil || status != 2 || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: status %d, error %v; want 2 and an error saying %q", c.name, status, err, c.says)
		}
	}
}

// reportArgs lays down what report reads, with an observation of the first
// case alone, and returns its arguments.
func reportArgs(t *testing.T, out string) []string {
	t.Helper()
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	line, err := json.Marshal(observation{ID: "one", Observed: *goodOne()})
	if err != nil {
		t.Fatal(err)
	}
	pins := "name=n\nsource=s\nversion=1\ncommit=c\nlicence=l\nasset=a.tar.gz\nasset_sha256=" + fixtureAssetDigest +
		"\nbinary_sha256=" + fixtureBinaryDigest + "\n"
	for name, text := range map[string]string{
		"cases.json": fixtureCases, "seen.jsonl": string(line) + "\n", "template": "asset\n", "asset": fixtureAsset, "binary": fixtureBinary,
		"upstream.txt": pins,
	} {
		if err := os.WriteFile(path(name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"report", "-cases", path("cases.json"), "-cases-name", "c.json", "-template", path("template"), "-template-name", "t.tmpl",
		"-observed", path("seen.jsonl"), "-upstream", path("upstream.txt"), "-asset", path("asset"), "-collector", path("binary"),
		"-tree", fixtureTree, "-os", "test", "-out", out,
		"-cases-sha256", fixtureCasesDigest, "-template-sha256", fixtureAssetDigest, "-upstream-sha256", digestOf(pins)}
}

// TestTheResultNamesWhatRan: the file holds the digests of the files that ran,
// of the case set and of the configuration, the commit and what was not
// qualified, in the form a qualification result has to have.
func TestTheResultNamesWhatRan(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	var stdout, stderr bytes.Buffer
	if status := run(context.Background(), reportArgs(t, out), &stdout, &stderr); status != 3 {
		t.Fatalf("status %d, want 3 for the case nobody observed: %s", status, stderr.String())
	}
	raw, err := os.ReadFile(filepath.Clean(out))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for member, want := range map[string]string{
		"ran":   `{"asset_sha256":"` + fixtureAssetDigest + `","binary_sha256":"` + fixtureBinaryDigest + `"}`,
		"cases": `"c.json"`, "cases_digest": `"` + fixtureCasesDigest + `"`, "collector_config": `"t.tmpl"`,
		"collector_config_digest": `"` + fixtureAssetDigest + `"`, "tree": `"` + fixtureTree + `"`, "os": `"test"`, "go": `"` + runtime.Version() + `"`,
	} {
		var compact bytes.Buffer
		if err := json.Compact(&compact, got[member]); err != nil || compact.String() != want {
			t.Errorf("%s is %s, want %s", member, compact.String(), want)
		}
	}
	for member, says := range map[string]string{"setup": "no plane's configuration is qualified", "tls": "HTTPS on 127.0.0.1", "date": "Z"} {
		if !strings.Contains(string(got[member]), says) {
			t.Errorf("%s is %s, want it to hold %q", member, got[member], says)
		}
	}
	if !regexp.MustCompile(`(?s)"id": "one",.*"verdict": "pass".*"id": "two",.*"observed": null,.*"verdict": "unknown"`).Match(raw) {
		t.Errorf("the result does not hold a pass and an unknown:\n%s", raw)
	}
}

// refusedReport requires that report ends with 2, says says and leaves
// nothing at out.
func refusedReport(t *testing.T, args []string, stdout io.Writer, out, says string) {
	t.Helper()
	var stderr bytes.Buffer
	if status := run(context.Background(), args, stdout, &stderr); status != 2 || !strings.Contains(stderr.String(), says) {
		t.Errorf("status %d, stderr %q; want 2 and %q", status, stderr.String(), says)
	}
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a result was written: %v", err)
	}
}

// TestReportRefusesWhatIsNotThePinnedOne: what ran is hashed, not taken from
// upstream.txt, and one that differs or is missing leaves no result.
func TestReportRefusesWhatIsNotThePinnedOne(t *testing.T) {
	for flagName, what := range map[string]string{"-asset": "the asset that ran", "-collector": "the collector that ran"} {
		out := filepath.Join(t.TempDir(), "result.json")
		args := reportArgs(t, out)
		path := args[slices.Index(args, flagName)+1]
		if err := os.WriteFile(path, []byte("another\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		refusedReport(t, args, &bytes.Buffer{}, out, what)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		refusedReport(t, args, &bytes.Buffer{}, out, "no such file")
	}
}

// TestAFileThatIsNotTheHeldOneIsNotRead: each file that holds what the cases
// are judged by is refused by its digest, whichever command reads it.
func TestAFileThatIsNotTheHeldOneIsNotRead(t *testing.T) {
	for _, name := range []string{"-cases", "-template", "-upstream"} {
		out := filepath.Join(t.TempDir(), "result.json")
		args := reportArgs(t, out)
		path := args[slices.Index(args, name)+1]
		if err := os.WriteFile(path, []byte("another\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		refusedReport(t, args, &bytes.Buffer{}, out, path+" has sha256 "+digestOf("another\n"))
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		refusedReport(t, args, &bytes.Buffer{}, out, "no such file")
	}
}

// TestReportRefusesAPinOfNoBinaryDigest: a pinned file whose binary_sha256 is
// empty, absent or no digest leaves no result, and the refusal names the key.
func TestReportRefusesAPinOfNoBinaryDigest(t *testing.T) {
	const pin = "binary_sha256=" + fixtureBinaryDigest + "\n"
	for text, says := range map[string]string{
		"binary_sha256=\n": "upstream.txt: binary_sha256 is empty",
		"":                 "upstream.txt: names no binary_sha256",
		"binary_sha256=" + fixtureBinaryDigest[:63] + "\n": "upstream.txt: binary_sha256 ",
	} {
		out := filepath.Join(t.TempDir(), "result.json")
		args := reportArgs(t, out)
		path := args[slices.Index(args, "-upstream")+1]
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil || !strings.Contains(string(raw), pin) {
			t.Fatalf("the pinned file %q, %v holds no %q", raw, err, pin)
		}
		changed := strings.Replace(string(raw), pin, text, 1)
		if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
			t.Fatal(err)
		}
		args[slices.Index(args, "-upstream-sha256")+1] = digestOf(changed)
		refusedReport(t, args, &bytes.Buffer{}, out, says)
	}
}

// TestReportNeedsEveryFlag: a caller that leaves one out writes nothing.
func TestReportNeedsEveryFlag(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	args := reportArgs(t, out)
	for i := 1; i < len(args); i += 2 {
		refusedReport(t, slices.Delete(slices.Clone(args), i, i+2), &bytes.Buffer{}, out, args[i]+" is empty")
	}
}

type noWriter struct{}

func (noWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// TestReportWritesNoResultItCannotPrint: a run whose verdicts reached nobody
// ends with 2, which says no result was left.
func TestReportWritesNoResultItCannotPrint(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	refusedReport(t, reportArgs(t, out), noWriter{}, out, "closed")
}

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
		if status := run(context.Background(), reportArgs(t, path(name)), &stdout, &stderr); status != 2 || !strings.Contains(stderr.String(), "file exists") {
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

// TestAFailedWriteLeavesNoPartOfAResult: the part is taken away, and a file
// that took the path in the meantime is not.
func TestAFailedWriteLeavesNoPartOfAResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := fillResult(openForReading(t, path), []byte("{}")); err == nil {
		t.Error("a write to a file open for reading succeeded")
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("part of a result is left: %v", err)
	}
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

// TestReadUpstreamRefuses: the pinned file has every key once, nothing else,
// and digests of 64 lowercase hex digits.
func TestReadUpstreamRefuses(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	good := "name=n\nsource=s\nversion=1\ncommit=c\nlicence=l\nasset=a.tar.gz\nasset_sha256=" + digest + "\nbinary_sha256=" + digest + "\n"
	if u, err := readUpstream([]byte(good)); err != nil || u.BinarySHA256 != digest || u.Version != "1" {
		t.Fatalf("the good file: %+v, %v", u, err)
	}
	for name, text := range map[string]string{
		"a key missing":           strings.Replace(good, "commit=c\n", "", 1),
		"a key twice":             good + "name=m\n",
		"an unknown key":          good + "url=u\n",
		"an empty value":          strings.Replace(good, "licence=l", "licence=", 1),
		"no digest of the binary": strings.Replace(good, "binary_sha256="+digest, "binary_sha256=", 1),
		"an upper-case digest":    strings.Replace(good, "binary_sha256="+digest, "binary_sha256="+strings.ToUpper(digest), 1),
		"a short digest":          strings.Replace(good, "asset_sha256="+digest, "asset_sha256="+digest[:62], 1),
	} {
		if u, err := readUpstream([]byte(text)); err == nil {
			t.Errorf("%s: read as %+v", name, u)
		}
	}
}

// TestTheTrackedUpstreamPinsEveryKey: the file a run reads is whole as it is
// tracked, the binary's digest with it.
func TestTheTrackedUpstreamPinsEveryKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "upstream.txt"))
	if err != nil {
		t.Fatal(err)
	}
	u, err := readUpstream(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Version != "0.167.0" || !strings.Contains(u.Asset, u.Version) || !treeHex.MatchString(u.Commit) {
		t.Errorf("the tracked file pins %+v", u)
	}
}
