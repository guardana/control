package docscheck

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	onePerCase      = "testdata/qualify/good.json"
	withConfig      = "testdata/qualify/config/good.json"
	overTransports  = "testdata/qualify/transports/good.json"
	onePerCaseSet   = "testdata/qualify/cases.json"
	onePerCasePins  = "testdata/qualify/upstream.txt"
	overTransportsC = "testdata/qualify/transports/cases.json"
	collectorConfig = "testdata/qualify/config/collector.yaml"

	onePerCaseDigest = "1cfeff928f35321b71da51d2c86181d71b233445f7f86c2678f3277efadac5c2"
	configDigest     = "c2d1c6b84dff4d6c7d4165ca15b2f70016eab414f8276efb77ecf73fa7203740"
)

// qualificationTree holds a correct result of each form a harness writes: one
// entry a case, the same beside a second digest, and one entry a case and
// transport. The digests are written out, so the check's own hashing is held
// to a value it did not make.
var qualificationTree = fstest.MapFS{
	onePerCaseSet:  fixtureFile(`{"timeout": "2s", "cases": [{"id": "allow"}, {"id": "deny"}]}` + "\n"),
	onePerCasePins: fixtureFile("name=Upstream\nversion=1.2.3\n"),
	onePerCase: fixtureFile(`{"upstream": {"name": "Upstream", "version": "1.2.3"},
"cases": "testdata/qualify/cases.json",
"cases_digest": "` + onePerCaseDigest + `",
"tree": "0123456789abcdef0123456789abcdef01234567",
"results": [{"id": "allow", "verdict": "pass"}, {"id": "deny", "verdict": "pass"}]}`),

	"testdata/qualify/config/cases.json":   fixtureFile(`{"cases": [{"id": "accept"}, {"id": "too-large"}]}` + "\n"),
	"testdata/qualify/config/upstream.txt": fixtureFile("name=Collector\nversion=0.1.0\n"),
	collectorConfig:                        fixtureFile("endpoint: 127.0.0.1:0\n"),
	withConfig: fixtureFile(`{"upstream": {"name": "Collector", "version": "0.1.0"},
"cases": "testdata/qualify/config/cases.json",
"cases_digest": "7fbfb807f2843e551785ebfc9fcc2df9142f20509a3a33e47e12607718b292c5",
"collector_config": "testdata/qualify/config/collector.yaml",
"collector_config_digest": "` + configDigest + `",
"tree": "0123456789abcdef0123456789abcdef01234567",
"results": [{"id": "accept", "verdict": "pass"}, {"id": "too-large", "verdict": "pass"}]}`),

	overTransportsC: fixtureFile(`{"transports": ["http", "stdio"], "cases": [{"id": "list"}, {"id": "block"}]}` + "\n"),
	"testdata/qualify/transports/upstream.txt": fixtureFile("client_name=client\nclient_version=1.2.3\nserver_name=server\nserver_asset_integrity=sha512-Zm9v+w==\n"),
	overTransports: fixtureFile(`{"upstream": {"client_name": "client", "client_version": "1.2.3", "server_name": "server", "server_asset_integrity": "sha512-Zm9v+w=="},
"cases": "testdata/qualify/transports/cases.json",
"cases_digest": "ddf6d7b03b66ce016f08b68e571fbf92386f72e7c6ebfd7a1856c98d751507c2",
"tree": "0123456789abcdef0123456789abcdef01234567",
"transports": ["http", "stdio"],
"results": [{"id": "list", "transport": "http", "verdict": "pass"}, {"id": "block", "transport": "http", "verdict": "pass"},
 {"id": "list", "transport": "stdio", "verdict": "pass"}, {"id": "block", "transport": "stdio", "verdict": "pass"}]}`),
}

func TestQualificationAcceptsEachForm(t *testing.T) {
	for _, result := range []string{onePerCase, withConfig, overTransports} {
		if p := citing(t, result).problems(); len(p) > 0 {
			t.Errorf("%s was refused: %q", result, p)
		}
	}
	for _, exit := range []string{"0", "null"} {
		f := citing(t, onePerCase)
		planeExit(exit)(t, f)
		if p := f.problems(); len(p) > 0 {
			t.Errorf("a plane_exit of %s was refused: %q", exit, p)
		}
	}
}

func TestQualificationRefusesAResultTheTreeDoesNotHold(t *testing.T) {
	const cases, pins = onePerCaseSet, onePerCasePins
	refusals := []struct {
		name, result string
		edit         func(*testing.T, *evidenceFixture)
		want         []string
	}{
		{"the case file changed by one byte", onePerCase, swap(cases, "2s", "3s"),
			[]string{"names the cases_digest " + onePerCaseDigest + ", and " + cases + " has the sha256 35b48520b84492f8c42d1d990ec9bd643b44253744981854c5474a4b8d37f541"}},
		{"no case file named", onePerCase, swap(onePerCase, `"cases": "testdata/qualify/cases.json",`, ""),
			[]string{"carries cases_digest and names no file in cases"}},
		{"a case file that is not there", onePerCase, remove(cases), []string{`names cases "` + cases + `", which is no file of this tree`}},
		{"a case file that is a directory", onePerCase, swap(onePerCase, `"cases": "testdata/qualify/cases.json"`, `"cases": "testdata/qualify/config"`),
			[]string{`names cases "testdata/qualify/config", which is no file of this tree`}},
		{"a case file above the tree", onePerCase, swap(onePerCase, `"cases": "testdata/qualify/cases.json"`, `"cases": "../../etc/hosts"`),
			[]string{`names cases "../../etc/hosts", which is no clean path relative to the root of this tree`}},
		{"a case file by an absolute path", onePerCase, swap(onePerCase, `"cases": "testdata/qualify/cases.json"`, `"cases": "/etc/hosts"`),
			[]string{`names cases "/etc/hosts", which is no clean path relative to the root of this tree`}},
		{"a case file that is a link", onePerCase, link(cases, "config/moved.json"),
			[]string{`names cases "` + cases + `", which leads through a link`}},
		{"a case file under a linked directory", overTransports, link("testdata/qualify/transports", "elsewhere"),
			[]string{`names cases "` + overTransportsC + `", which leads through a link`}},
		{"another harness's result", onePerCase, func(_ *testing.T, f *evidenceFixture) { f.files[onePerCase] = f.files[withConfig] },
			[]string{"was run on testdata/qualify/config/cases.json, which is not in its own directory"}},
		{"a second digested file that changed", withConfig, swap(collectorConfig, ":0", ":1"),
			[]string{"names the collector_config_digest " + configDigest + ", and " + collectorConfig +
				" has the sha256 d84cd99c8d317d01cdf80eb5c44bebf6b5eebffcaff9699dc73932eec03a48d2"}},
		{"a digest with no sibling", withConfig, swap(withConfig, `"collector_config": "testdata/qualify/config/collector.yaml",`, ""),
			[]string{"carries collector_config_digest and names no file in collector_config"}},
		{"a digest whose sibling is no path of the tree", withConfig, swap(withConfig, `"collector_config": "testdata/qualify/config/collector.yaml"`, `"collector_config": "a template"`),
			[]string{`names collector_config "a template", which is no file of this tree`}},

		{"no pins", onePerCase, remove(pins), []string{"cannot be held to " + pins + ", which is no file of this tree"}},
		{"empty pins", onePerCase, swap(pins, "name=Upstream\nversion=1.2.3\n", ""), []string{"cannot be held to " + pins + ", which pins nothing"}},
		{"empty pins and an empty upstream", onePerCase, both(swap(pins, "name=Upstream\nversion=1.2.3\n", ""),
			swap(onePerCase, `{"name": "Upstream", "version": "1.2.3"}`, "{}")), []string{"cannot be held to " + pins + ", which pins nothing"}},
		{"a pin that is no pair", onePerCase, swap(pins, "version=", "version "),
			[]string{"cannot be held to " + pins + `, whose line "version 1.2.3" is not one key=value, once`}},
		{"a pin given twice", onePerCase, swap(pins, "name=Upstream\n", "version=9\nname=Upstream\n"),
			[]string{"cannot be held to " + pins + `, whose line "version=1.2.3" is not one key=value, once`}},
		{"another version pinned", onePerCase, swap(pins, "1.2.3", "1.2.4"),
			[]string{`names the upstream version "1.2.3", and ` + pins + ` pins "1.2.4"`}},
		{"a pin the result lacks", onePerCase, swap(pins, "version=1.2.3\n", "version=1.2.3\nlicence=MIT\n"),
			[]string{"names no upstream licence, which " + pins + " pins"}},
		{"an upstream key nothing pins", onePerCase, swap(onePerCase, `"version": "1.2.3"`, `"version": "1.2.3", "licence": "MIT"`),
			[]string{"names an upstream licence, which " + pins + " does not pin"}},
		{"an upstream that is no object", onePerCase, swap(onePerCase, `{"name": "Upstream", "version": "1.2.3"}`, `"Upstream 1.2.3"`),
			[]string{"names no upstream object"}},
		{"another server beside the same client", overTransports, swap("testdata/qualify/transports/upstream.txt", "Zm9v", "YmFy"),
			[]string{`names the upstream server_asset_integrity "sha512-Zm9v+w==", and testdata/qualify/transports/upstream.txt pins "sha512-YmFy+w=="`}},

		{"a case the result lacks", onePerCase, swap(onePerCase, `, {"id": "deny", "verdict": "pass"}`, ""),
			[]string{`holds no verdict of case "deny" of ` + cases}},
		{"a case the file lacks", onePerCase, swap(onePerCase, `"results": [`, `"results": [{"id": "extra", "verdict": "pass"}, `),
			[]string{`judges case "extra", which ` + cases + " lacks"}},
		{"a failed case", onePerCase, swap(onePerCase, `"deny", "verdict": "pass"`, `"deny", "verdict": "fail"`),
			[]string{`gives case "deny" the verdict "fail", not "pass"`}},
		{"a case without a verdict", onePerCase, swap(onePerCase, `"deny", "verdict": "pass"`, `"deny"`),
			[]string{`gives case "deny" the verdict "", not "pass"`}},
		{"a case that ran twice", onePerCase, swap(onePerCase, `"results": [`, `"results": [{"id": "deny", "verdict": "pass"}, `),
			[]string{`judges case "deny" 2 times`}},
		{"results that are an object", onePerCase, swap(onePerCase, `[{"id": "allow", "verdict": "pass"}, {"id": "deny", "verdict": "pass"}]`, `{"allow": "pass", "deny": "pass"}`),
			[]string{"holds no list in results"}},
		{"an entry without an id", onePerCase, swap(onePerCase, `"results": [`, `"results": ["allow", `), []string{"holds an entry of results that names no case"}},
		{"a case set of no case", onePerCase, both(swap(cases, `{"timeout": "2s", "cases": [{"id": "allow"}, {"id": "deny"}]}`, `{"cases": []}`),
			swap(onePerCase, onePerCaseDigest, "f350390c79736fa5136f5876efe489b34a70f72aaf14d5b0a52451184e62e4d7")),
			[]string{"was run on " + cases + ", which does not read as cases that each have an id of their own"}},
		{"a case set of two cases with one id", onePerCase, both(swap(cases, `"deny"`, `"allow"`),
			swap(onePerCase, onePerCaseDigest, "765e097a6f55c2046dbd9ec6bf0a732ce4f1dcf27086bd9507b5a66313a212cf")),
			[]string{"was run on " + cases + ", which does not read as cases that each have an id of their own"}},

		{"a plane that exited 1", onePerCase, planeExit("1"), []string{"gives the plane_exit 1, not 0 or null"}},
		{"a plane that exited -1", onePerCase, planeExit("-1"), []string{"gives the plane_exit -1, not 0 or null"}},
		{"a plane's exit as a string", onePerCase, planeExit(`"0"`), []string{`gives the plane_exit "0", not 0 or null`}},
		{"a plane's exit that is true", onePerCase, planeExit("true"), []string{"gives the plane_exit true, not 0 or null"}},
		{"a plane's exit that is false", onePerCase, planeExit("false"), []string{"gives the plane_exit false, not 0 or null"}},
		{"a plane's exit that is an object", onePerCase, planeExit(`{"code": 0}`),
			[]string{`gives the plane_exit map[string]interface {}{"code":0}, not 0 or null`}},

		{"a case over one transport only", overTransports, swap(overTransports, `, {"id": "block", "transport": "stdio", "verdict": "pass"}`, ""),
			[]string{`holds no verdict of case "block" over stdio of ` + overTransportsC}},
		{"a case twice over one transport", overTransports, swap(overTransports, `"block", "transport": "stdio"`, `"block", "transport": "http"`),
			[]string{`holds no verdict of case "block" over stdio of ` + overTransportsC, `judges case "block" over http 2 times`}},
		{"a run that says it took one transport", overTransports, swap(overTransports, `["http", "stdio"]`, `["http"]`),
			[]string{"names the transports [http], and " + overTransportsC + " names [http stdio]"}},
		{"a case that names no transport", overTransports, swap(overTransports, `"block", "transport": "stdio"`, `"block"`),
			[]string{`judges case "block", which ` + overTransportsC + " lacks", `holds no verdict of case "block" over stdio of ` + overTransportsC}},
		{"a transport that is null where the case file names none", onePerCase, swap(onePerCase, `"deny", `, `"deny", "transport": null, `),
			[]string{`judges case "deny" over <nil>, which ` + cases + " lacks", `holds no verdict of case "deny" of ` + cases}},
		{"a transport where the case file names none", onePerCase, swap(onePerCase, `"deny", `, `"deny", "transport": "http", `),
			[]string{`judges case "deny" over http, which ` + cases + " lacks", `holds no verdict of case "deny" of ` + cases}},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			f := citing(t, tc.result)
			tc.edit(t, f)
			var got []string
			for _, p := range f.problems() {
				_, text, _ := strings.Cut(p, `"row-a" qualification: `+tc.result+" ")
				got = append(got, text)
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tc.want))
			if !slices.Equal(got, want) {
				t.Errorf("the problems are\n%q, want\n%q", got, want)
			}
		})
	}
}

// citing is the correct fixture whose one qualification item names result.
func citing(t *testing.T, result string) *evidenceFixture {
	t.Helper()
	f := newEvidenceFixture()
	f.replace(t, "`"+onePerCase+"`", "`"+result+"`")
	return f
}

// swap changes the one place of the file at rel that reads old.
func swap(rel, old, repl string) func(*testing.T, *evidenceFixture) {
	return func(t *testing.T, f *evidenceFixture) {
		t.Helper()
		text := string(f.files[rel].Data)
		if n := strings.Count(text, old); n != 1 {
			t.Fatalf("%s holds %q %d times, not once", rel, old, n)
		}
		f.files[rel] = fixtureFile(strings.Replace(text, old, repl, 1))
	}
}

// planeExit gives the result of one entry a case the plane_exit value.
func planeExit(value string) func(*testing.T, *evidenceFixture) {
	return swap(onePerCase, `"results": [`, `"plane_exit": `+value+`, "results": [`)
}

func remove(rel string) func(*testing.T, *evidenceFixture) {
	return func(_ *testing.T, f *evidenceFixture) { delete(f.files, rel) }
}

// link moves what lies at rel to target, relative to rel's directory, and
// leaves a link in its place, so every byte still reads through it.
func link(rel, target string) func(*testing.T, *evidenceFixture) {
	return func(_ *testing.T, f *evidenceFixture) {
		to := rel[:strings.LastIndex(rel, "/")+1] + target
		for _, name := range sortedKeys(f.files) {
			if name == rel || strings.HasPrefix(name, rel+"/") {
				f.files[to+strings.TrimPrefix(name, rel)] = f.files[name]
				delete(f.files, name)
			}
		}
		f.files[rel] = &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink}
	}
}

func both(first, second func(*testing.T, *evidenceFixture)) func(*testing.T, *evidenceFixture) {
	return func(t *testing.T, f *evidenceFixture) {
		t.Helper()
		first(t, f)
		second(t, f)
	}
}
