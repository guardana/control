package docscheck

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

const (
	npmManifestPath = "scripts/typescript/manifest.json"
	npmToolsPath    = "scripts/typescript/package.json"
	npmLockPath     = "scripts/typescript/package-lock.json"
	npmSourceDir    = "clients/typescript/src/"
)

// npmEntry is one path the package's exports name: the source behind it and
// every name that source exports, types included.
type npmEntry struct {
	module string
	names  []string
}

// npmEntries is what a program that installs the package can import. Taking a
// path or a name away breaks that program and adding one is a promise, so
// either is an edit here; scripts/typescript/consumer.ts holds the values of
// the packed files to the same names.
var npmEntries = map[string]npmEntry{
	".": {"client", []string{
		"Admission", "CallError", "CallResult", "Client", "ClientConfig", "ConfigError", "ErrorKind", "Exec", "NotSentError", "ToolResult",
	}},
	"./detector": {"detector", []string{
		"BATCH_KIND", "BATCH_PAYLOAD_TYPE", "Batch", "BuiltBatch", "DESCRIPTOR_KIND", "DESCRIPTOR_PAYLOAD_TYPE", "DetectorDescriptor",
		"DetectorFinding", "DetectorRefusal", "FindingRef", "MAX_ANCHOR_FIELDS", "MAX_ANCHOR_FIELD_BYTES", "MAX_BATCH_FILE_BYTES",
		"MAX_BATCH_FINDINGS", "MAX_DESCRIPTOR_FILE_BYTES", "MAX_LINE_BYTES", "MAX_REFS", "MAX_SERIAL", "MAX_STRING_BYTES",
		"RECORD_SCHEMA", "RulePack", "buildBatch", "checkLineSizes", "findingId", "outsideId", "readDescriptorFile",
	}},
	"./digest": {"digest", []string{
		"ARGUMENTS_TAG", "ActionEnvelope", "BINDING_TAG", "DIGEST_TAG", "DigestError", "approvalBinding", "argumentsHashV1",
		"canonicalAction", "digestV1", "readEnvelope", "validDigest",
	}},
	"./incident": {"incident", []string{
		"COUNTED", "INCIDENT_KIND", "IncidentPackage", "IncidentRecord", "IncidentRefusal", "IncidentValue", "InputState",
		"MAX_PACKAGE_BYTES", "MAX_PACKAGE_RECORDS", "NEVER_STORED", "NOT_VERIFIED", "ORDER", "SHAPES", "STATE_COMPLETE",
		"STATE_GAPPED", "STATE_MISSING", "Shape", "Spec", "readIncidentPackage",
	}},
	"./notice": {"notice", []string{
		"FindingNotice", "HeldNotice", "MAX_VALUE_BYTES", "NOTICE_KIND", "Notice", "NoticeRefusal", "SOURCE_FINDING", "SOURCE_HELD",
		"identifierProblem", "noticeId", "noticeKey", "readNotice",
	}},
	"./sensor": {"sensor", []string{
		"DESCRIPTOR_VERSION", "DescriptorRefusal", "EndedSpan", "LineReason", "LineRefusal", "MAX_LINE_BYTES", "MAX_TEXT_BYTES",
		"OBSERVATION_RECORDS", "RECORD_VERSION", "SensorDescriptor", "SensorLine", "buildLine", "copyableText", "observationId",
		"readDescriptor",
	}},
	"./stoplist": {"stoplist", []string{
		"Entry", "Floor", "Judge", "List", "MAX_LIST_BYTES", "MAX_LIST_LINES", "active", "checkListFloor", "checkRouteFloor", "judge",
		"judgeFrom",
	}},
	"./webhook": {"webhook", []string{
		"HeaderValue", "MIN_SECRET_BYTES", "Post", "PostCheck", "RECEIVER_WINDOW_SECONDS", "Refused", "SIGNATURE_HEADER",
		"TIMESTAMP_HEADER", "checkPost",
	}},
}

// npmPinned is every member of the manifest but its version, which the build
// holds to the changelog, and its description. The registry's trusted
// publisher compares the repository's URL letter for letter, and npm rewrites
// one spelled another way as it publishes.
func npmPinned() map[string]any {
	exports := map[string]any{}
	for path, entry := range npmEntries {
		exports[path] = map[string]any{"types": "./dist/" + entry.module + ".d.ts", "default": "./dist/" + entry.module + ".js"}
	}
	return map[string]any{
		"name":          "@" + strings.TrimPrefix(brand.ModulePath, "github.com/"),
		"license":       "Apache-2.0",
		"homepage":      "https://control.guardana.dev",
		"repository":    map[string]any{"type": "git", "url": "git+https://" + brand.ModulePath + ".git", "directory": "clients/typescript"},
		"type":          "module",
		"engines":       map[string]any{"node": ">=24.19.0"},
		"sideEffects":   false,
		"files":         []any{"dist/"},
		"exports":       exports,
		"publishConfig": map[string]any{"access": "public"},
	}
}

func npmManifestProblems(raw []byte) []string {
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		return []string{fmt.Sprintf("does not read as JSON: %v", err)}
	}
	var problems []string
	for _, member := range []string{"version", "description"} {
		if text, ok := got[member].(string); !ok || text == "" {
			problems = append(problems, fmt.Sprintf("%s is %v, want a text", member, got[member]))
		}
		delete(got, member)
	}
	want := npmPinned()
	for _, member := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[member]; !ok {
			problems = append(problems, fmt.Sprintf("holds %s, which the package does not publish", member))
		}
	}
	for _, member := range slices.Sorted(maps.Keys(want)) {
		if !reflect.DeepEqual(got[member], want[member]) {
			problems = append(problems, fmt.Sprintf("%s is %v, want %v", member, got[member], want[member]))
		}
	}
	return append(problems, npmConditionProblems(raw)...)
}

var npmConditions = regexp.MustCompile(`"default":[^{}]*"types":`)

// npmConditionProblems refuses an entry whose default comes before its types:
// the first condition that matches is taken, so its types would never be read.
func npmConditionProblems(raw []byte) []string {
	if npmConditions.Match(raw) {
		return []string{"an entry of exports names default before types"}
	}
	return nil
}

var (
	npmDeclared   = regexp.MustCompile(`^export (?:async )?(?:class|interface|type|const|let|function) ([A-Za-z_]\w*)\b`)
	npmReexported = regexp.MustCompile(`^export \{ ([^{}]+) \} from "\./\w+\.ts";$`)
	npmSpecifier  = regexp.MustCompile(`^(?:type )?([A-Za-z_]\w*)$`)
)

// npmExportedNames is every name a source exports, sorted. An export it cannot
// read is an error, never a name left out.
func npmExportedNames(lines []string) ([]string, error) {
	var names []string
	for i, line := range lines {
		if !strings.HasPrefix(line, "export") {
			continue
		}
		if m := npmDeclared.FindStringSubmatch(line); m != nil {
			names = append(names, m[1])
			continue
		}
		m := npmReexported.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d: %q is an export in a form this check does not read", i+1, line)
		}
		for part := range strings.SplitSeq(m[1], ", ") {
			name := npmSpecifier.FindStringSubmatch(part)
			if name == nil {
				return nil, fmt.Errorf("line %d: %q is a name this check does not read", i+1, part)
			}
			names = append(names, name[1])
		}
	}
	slices.Sort(names)
	return names, nil
}

func TestTheNpmManifestIsWhatAReleaseMayPublish(t *testing.T) {
	fsys := repoFS(t)
	raw, err := fs.ReadFile(fsys, npmManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range npmManifestProblems(raw) {
		t.Errorf("%s: %s", npmManifestPath, problem)
	}
	for path, entry := range npmEntries {
		source := npmSourceDir + entry.module + ".ts"
		names, err := npmExportedNames(readLines(t, fsys, source))
		if err != nil {
			t.Errorf("%s: %v", source, err)
			continue
		}
		if !slices.Equal(names, entry.names) {
			t.Errorf("the entry %q exports %q, want %q", path, names, entry.names)
		}
	}

	for name, c := range map[string]struct{ old, replacement, want string }{
		"an install script":        {`"type": "module",`, `"type": "module", "scripts": {"postinstall": "true"},`, "holds scripts,"},
		"a dependency":             {`"type": "module",`, `"type": "module", "dependencies": {"a": "1.0.0"},`, "holds dependencies,"},
		"a command":                {`"type": "module",`, `"type": "module", "bin": "./dist/client.js",`, "holds bin,"},
		"a private package":        {`"type": "module",`, `"type": "module", "private": true,`, "holds private,"},
		"another file":             {`"dist/"`, `"dist/", "src/"`, "files is"},
		"another name":             {`"name": "@`, `"name": "@other-`, "name is"},
		"restricted access":        {`"access": "public"`, `"access": "restricted"`, "publishConfig is"},
		"the repository's page":    {`"git+https://`, `"https://`, "repository is"},
		"an older engine":          {`>=24.19.0`, `>=22`, "engines is"},
		"an entry gone":            {`"./digest": {`, `"./hash": {`, "exports is"},
		"an entry of another file": {`"./dist/digest.js"`, `"./dist/canonical.js"`, "exports is"},
		"no version":               {`"version": "`, `"version": "", "was": "`, "version is"},
		"types that come second": {`"types": "./dist/digest.d.ts",
      "default": "./dist/digest.js"`, `"default": "./dist/digest.js",
      "types": "./dist/digest.d.ts"`, "default before types"},
	} {
		problems := npmManifestProblems([]byte(replaceOnce(t, string(raw), c.old, c.replacement)))
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.want) }) {
			t.Errorf("%s: problems %q, want one holding %q", name, problems, c.want)
		}
	}
}

func TestNpmExportedNames(t *testing.T) {
	got, err := npmExportedNames([]string{
		"import { x } from \"./x.ts\";", "export async function b(): void {", "const hidden = 1;", "export interface C {",
		"export { E, type D } from \"./e.ts\";", "  export const indented = 1;", "export let a: string;",
	})
	if want := []string{"C", "D", "E", "a", "b"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("npmExportedNames = %q, %v; want %q", got, err, want)
	}
	for _, line := range []string{
		"export * from \"./x.ts\";", "export default 1;", "export const { a, b } = c;", "export {", "export { a as b } from \"./x.ts\";",
		"export { a };", "export enum E { A }",
	} {
		if got, err := npmExportedNames([]string{line}); err == nil {
			t.Errorf("%s: read as %q, want an error", line, got)
		}
	}
}

// npmLock is what the lockfile says of each package.
type npmLock struct {
	Packages map[string]struct {
		Version   string `json:"version"`
		Resolved  string `json:"resolved"`
		Integrity string `json:"integrity"`
		Dev       bool   `json:"dev"`
		Install   bool   `json:"hasInstallScript"`
	} `json:"packages"`
}

var npmIntegrity = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)

func npmLockProblems(raw []byte) []string {
	var lock npmLock
	if err := json.Unmarshal(raw, &lock); err != nil {
		return []string{fmt.Sprintf("does not read as JSON: %v", err)}
	}
	var problems []string
	locked := 0
	for _, path := range slices.Sorted(maps.Keys(lock.Packages)) {
		if path == "" {
			continue
		}
		locked++
		p := lock.Packages[path]
		if !npmIntegrity.MatchString(p.Integrity) {
			problems = append(problems, fmt.Sprintf("%s has no SHA-512 integrity: %q", path, p.Integrity))
		}
		if !strings.HasPrefix(p.Resolved, "https://registry.npmjs.org/") || !strings.HasSuffix(p.Resolved, "-"+p.Version+".tgz") {
			problems = append(problems, fmt.Sprintf("%s %s comes from %q, not its archive on the public registry", path, p.Version, p.Resolved))
		}
		if !p.Dev || p.Install {
			problems = append(problems, path+" is no build tool without an install script")
		}
	}
	if locked == 0 {
		problems = append(problems, "locks no package")
	}
	return problems
}

// TestTheNpmBuildToolsAreLocked: npm ci checks a hash only where the lockfile
// holds one, and takes a package from wherever the lockfile says.
func TestTheNpmBuildToolsAreLocked(t *testing.T) {
	fsys := repoFS(t)
	raw, err := fs.ReadFile(fsys, npmLockPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range npmLockProblems(raw) {
		t.Errorf("%s: %s", npmLockPath, problem)
	}
	tools, err := fs.ReadFile(fsys, npmToolsPath)
	if err != nil {
		t.Fatal(err)
	}
	var declared map[string]any
	if err := json.Unmarshal(tools, &declared); err != nil {
		t.Fatalf("%s: %v", npmToolsPath, err)
	}
	pinned, _ := declared["devDependencies"].(map[string]any)
	if got := slices.Sorted(maps.Keys(pinned)); !slices.Equal(got, []string{"@types/node", "typescript"}) || declared["dependencies"] != nil {
		t.Errorf("%s names the tools %q and the dependencies %v, want the compiler and Node's types alone", npmToolsPath, got, declared["dependencies"])
	}

	for name, c := range map[string]struct{ old, replacement, want string }{
		"no hash":            {`"integrity": "sha512-y2T`, `"was": "sha512-y2T`, "node_modules/typescript has no SHA-512 integrity"},
		"a weaker hash":      {`"integrity": "sha512-y2T`, `"integrity": "sha1-y2T`, "node_modules/typescript has no SHA-512 integrity"},
		"another registry":   {`"https://registry.npmjs.org/typescript/`, `"https://example.com/typescript/`, "comes from"},
		"another version":    {`typescript-6.0.3.tgz`, `typescript-6.0.2.tgz`, "comes from"},
		"an install script":  {`"license": "Apache-2.0",`, `"hasInstallScript": true,`, "without an install script"},
		"no package at all":  {`"packages": {`, `"packages": {}, "was": {`, "locks no package"},
		"a file cut in half": {`"lockfileVersion": 3,`, `"lockfileVersion": 3`, "does not read as JSON"},
	} {
		problems := npmLockProblems([]byte(replaceOnce(t, string(raw), c.old, c.replacement)))
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.want) }) {
			t.Errorf("%s: problems %q, want one holding %q", name, problems, c.want)
		}
	}
}
