package docscheck

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeNpmNode stands in for the pinned node of scripts/publish-typescript-dist.sh
// and the npm beside it, below the directory put in for DIR, since the script
// empties npm's environment. It logs every npm call with the variables that
// could steer it or carry the job's identity, and in the file settings what
// npmSettings reads; answers the n-th view with the file view.n, or the last
// there is, and publishes with the text and the status it was given.
const fakeNpmNode = `#!/usr/bin/env bash
dir='DIR'
case "$1" in
  --version) cat "${dir}/node-version"; exit 0 ;;
  -p) echo "${dir}/prefix"; exit 0 ;;
esac
shift
printf '%s |%s%s%s%s\n' "$*" "${npm_config_registry}" "${ACTIONS_ID_TOKEN_REQUEST_TOKEN:+ identity}" \
  "${NODE_AUTH_TOKEN:+ stored token}" "${npm_config_tag:+ tag}" >>"${dir}/npm"
there=no
if [[ -e "${npm_config_userconfig-}" || -e "${npm_config_globalconfig-}" ]]; then there=yes; fi
printf '%s|%s|%s|%s|%s|%s|%s\n' "$1" "${npm_config_fetch_retries-unset}" "${npm_config_fetch_timeout-unset}" \
  "${npm_config_userconfig-unset}" "${npm_config_globalconfig-unset}" "${there}" "$(pwd -P)" >>"${dir}/settings"
if [[ "$1" == publish ]]; then cat "${dir}/said"; exit "$(cat "${dir}/rc")"; fi
n="$(grep -c '^view ' "${dir}/npm")"
while [[ ! -f "${dir}/view.${n}" ]]; do n=$((n - 1)); done
cat "${dir}/view.${n}"
if [[ "$(cat "${dir}/view.${n}")" =~ \"code\":\ \"([A-Z0-9]+)\" ]]; then echo "npm error code ${BASH_REMATCH[1]}" >&2; exit 1; fi
`

const (
	npmName     = "@example/probe"
	npmFile     = "example-probe-1.2.3.tgz"
	npmAbsent   = `{"error": {"code": "E404", "summary": "not found"}}`
	npmDown     = `{"error": {"code": "E500", "summary": "down"}}`
	npmBusy     = `{"error": {"code": "E503", "summary": "busy"}}`
	npmTaken    = "npm error 403 You cannot publish over the previously published versions: 1.2.3.\n"
	npmNoTrust  = "ENEEDAUTH means it does not trust this job"
	npmTries    = 24
	npmRegistry = "https://registry.npmjs.org/"
)

type npmRun struct {
	version  string            // the manifest's and the one given; 1.2.3 when empty
	given    string            // the version given, when it is not the manifest's
	files    map[string]string // the directory handed over; the archive when nil
	built    string            // the building job's line; that of the archive when empty
	registry string            // npm when empty
	node     string            // the version node reports; the pinned one when empty
	noNpm    bool
	views    []string // the registry's answers in turn, the last one for good
	said     string   // what npm publish prints
	failed   bool     // npm publish fails
	fakes    map[string]string
}

func npmManifest(version string) string {
	return fmt.Sprintf("{\n  \"name\": %q,\n  \"version\": %q\n}\n", npmName, version)
}

// npmArchive is an archive holding just the manifest.
func npmArchive(t *testing.T, manifest string) string {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	if err := w.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(manifest))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func integrityOf(content string) string {
	sum := sha512.Sum512([]byte(content))
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

func npmLine(name, content string) string {
	return name + " sha256:" + digest(content) + " " + integrityOf(content)
}

// npmDist is what npm view prints of a version with this integrity.
func npmDist(integrity string) string {
	return `{"integrity": "` + integrity + `", "attestations": {"url": "https://registry.npmjs.org/-/npm/v1/attestations/x", ` +
		`"provenance": {"predicateType": "https://slsa.dev/provenance/v1"}}}`
}

// stageNpm writes the script beside a manifest of its own, the fakes and the
// directory handed over, and returns the staged script, that directory and
// the PATH.
func stageNpm(t *testing.T, dir string, run npmRun, files map[string]string) (script, dist, path string) {
	t.Helper()
	bin, dist, scripts := filepath.Join(dir, "bin"), filepath.Join(dir, "dist"), filepath.Join(dir, "scripts")
	npm := filepath.Join(dir, "prefix/lib/node_modules/npm/bin")
	for _, d := range []string{bin, dist, npm, filepath.Join(scripts, "typescript")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	node := run.node
	if node == "" {
		m := regexp.MustCompile(`(?m)^NODE_VERSION=([0-9.]+)$`).FindStringSubmatch(ownScript(t, "tool-versions.env"))
		if m == nil {
			t.Fatal("scripts/tool-versions.env pins no Node.js version")
		}
		node = "v" + m[1]
	}
	rc := "0"
	if run.failed {
		rc = "1"
	}
	write := map[string]string{
		"scripts/publish-typescript-dist.sh": ownScript(t, "publish-typescript-dist.sh"),
		"scripts/tool-versions.env":          ownScript(t, "tool-versions.env"),
		"scripts/typescript/manifest.json":   npmManifest(run.version),
		"node-version":                       node + "\n", "said": run.said, "rc": rc, "npm": "",
		"bin/node": strings.ReplaceAll(fakeNpmNode, "DIR", dir), "bin/sleep": "#!/usr/bin/env bash\necho \"$*\" >>'" + dir + "/sleep'\n",
	}
	if !run.noNpm {
		write["prefix/lib/node_modules/npm/bin/npm-cli.js"] = ""
	}
	for i, answer := range run.views {
		write[fmt.Sprintf("view.%d", i+1)] = answer
	}
	for name, content := range files {
		write["dist/"+name] = content
	}
	for name, body := range run.fakes {
		write["bin/"+name] = body
	}
	for name, content := range write {
		writeExecutable(t, filepath.Join(dir, name), content)
	}
	linkNpmTools(t, bin, run.fakes)
	return filepath.Join(scripts, "publish-typescript-dist.sh"), dist, bin
}

func ownScript(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", name)) //nolint:gosec // G304: this repository's own script
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// linkNpmTools puts each real tool the script runs into bin, but the faked.
func linkNpmTools(t *testing.T, bin string, fakes map[string]string) {
	t.Helper()
	for _, tool := range []string{"bash", "env", "cat", "dirname", "basename", "find", "wc", "tr", "tail", "grep", "cmp", "tar", "gzip", "mktemp", "rm", "sha256sum", "openssl", "jq"} {
		if fakes[tool] != "" {
			continue
		}
		if err := os.Symlink(settingsTool(t, tool), filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
}

// runNpm runs the script in a directory of its own.
func runNpm(t *testing.T, run npmRun) (out string, code int, published, viewed []string) {
	t.Helper()
	return runNpmIn(t, t.TempDir(), run)
}

// runNpmIn runs the script and returns its output, its exit status and npm's
// publish and view calls; the fakes' logs stay in dir.
func runNpmIn(t *testing.T, dir string, run npmRun) (out string, code int, published, viewed []string) {
	t.Helper()
	if run.version == "" {
		run.version = "1.2.3"
	}
	name := "example-probe-" + run.version + ".tgz"
	archive := npmArchive(t, npmManifest(run.version))
	files := run.files
	if files == nil {
		files = map[string]string{name: archive}
	}
	if run.built == "" {
		run.built = npmLine(name, files[name])
	}
	if run.registry == "" {
		run.registry = "npm"
	}
	given := run.given
	if given == "" {
		given = run.version
	}
	script, dist, bin := stageNpm(t, dir, run, files)
	cmd := exec.Command(settingsTool(t, "bash"), script, dist, run.registry, given, run.built) //nolint:gosec // G204: bash from PATH running this repository's own script
	cmd.Env = []string{
		"PATH=" + bin, "HOME=" + dir, "TMPDIR=" + dir,
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN=x", "NODE_AUTH_TOKEN=x", "npm_config_tag=x", "npm_config_registry=https://example.org/",
		"npm_config_fetch_retries=9", "npm_config_fetch_timeout=9", "npm_config_userconfig=" + script, "npm_config_globalconfig=" + script,
	}
	out, err := fileOutput(t, cmd, true)
	for _, call := range strings.Split(strings.TrimSpace(readMaybe(t, filepath.Join(dir, "npm"))), "\n") {
		switch {
		case strings.HasPrefix(call, "publish "):
			published = append(published, strings.ReplaceAll(call, dist+"/", ""))
		case strings.HasPrefix(call, "view "):
			viewed = append(viewed, call)
		}
	}
	return out, exitCode(t, err), published, viewed
}

// npmExact is the answer of a registry that holds the archive of this version.
func npmExact(t *testing.T, version string) string {
	t.Helper()
	return npmDist(integrityOf(npmArchive(t, npmManifest(version))))
}

// TestNpmPublishSendsTheArchiveOnce: the archive goes to the public registry
// with provenance asked for, a pre-release under next, and npm is given the
// job's identity to publish and no other setting or token of the caller's.
// Both shapes npm prints an answer in are read.
func TestNpmPublishSendsTheArchiveOnce(t *testing.T) {
	for version, call := range map[string]string{
		"1.2.3":       "publish example-probe-1.2.3.tgz --provenance |" + npmRegistry + " identity",
		"1.2.3-rc.1":  "publish example-probe-1.2.3-rc.1.tgz --provenance --tag next |" + npmRegistry + " identity",
		"1.2.3-alpha": "publish example-probe-1.2.3-alpha.tgz --provenance --tag next |" + npmRegistry + " identity",
	} {
		for shape, answer := range map[string]string{"an object": npmExact(t, version), "an array": "[" + npmExact(t, version) + "]"} {
			t.Run(version+" "+shape, func(t *testing.T) {
				out, code, published, viewed := runNpm(t, npmRun{version: version, views: []string{npmAbsent, npmAbsent, answer}})
				if code != 0 || !slices.Equal(published, []string{call}) {
					t.Fatalf("exit %d with publish calls %q, want %q:\n%s", code, published, call, out)
				}
				if view := "view " + npmName + "@" + version + " dist --json |" + npmRegistry; !slices.Equal(viewed, []string{view, view, view}) {
					t.Fatalf("view calls %q, want %q three times", viewed, view)
				}
			})
		}
	}
}

// TestNpmPublishTakesAVersionAlreadyThere: a version the registry holds with
// this digest is done, whether it says so before the archive is sent or in
// answer to it; with another digest it is a failure.
func TestNpmPublishTakesAVersionAlreadyThere(t *testing.T) {
	exact, other := npmExact(t, "1.2.3"), npmDist(integrityOf("other bytes"))
	unattested := strings.Replace(exact, `"attestations"`, `"signatures"`, 1)
	for name, tc := range map[string]struct {
		run   npmRun
		code  int
		sends int
		says  string
	}{
		"listed before":              {npmRun{views: []string{exact}}, 0, 0, "holds this archive"},
		"attested only later":        {npmRun{views: []string{unattested, unattested, exact}}, 0, 0, "and its provenance"},
		"never attested":             {npmRun{views: []string{unattested}}, 1, 0, "the last answer: unattested"},
		"known by the answer":        {npmRun{views: []string{npmAbsent, npmAbsent, exact}, said: npmTaken, failed: true}, 0, 1, "says it holds"},
		"another digest before":      {npmRun{views: []string{other}}, 1, 0, "WITH ANOTHER DIGEST"},
		"another digest afterwards":  {npmRun{views: []string{npmAbsent, other}, said: npmTaken, failed: true}, 1, 1, "WITH ANOTHER DIGEST"},
		"taken and never listed":     {npmRun{views: []string{npmAbsent}, said: npmTaken, failed: true}, 1, 1, "does not list"},
		"no trust in the job":        {npmRun{views: []string{npmAbsent, exact}, said: "npm error code ENEEDAUTH\n", failed: true}, 1, 1, npmNoTrust},
		"any other error of npm's":   {npmRun{views: []string{npmAbsent, exact}, said: "npm error code EUSAGE\n", failed: true}, 1, 1, "the publication to"},
		"a registry that cannot say": {npmRun{views: []string{npmDown, exact}}, 1, 0, "nothing was sent"},
		"an answer that is no JSON":  {npmRun{views: []string{"<html>", exact}}, 1, 0, "nothing was sent"},
		"an answer of two versions":  {npmRun{views: []string{"[" + exact + "," + exact + "]", exact}}, 1, 0, "nothing was sent"},
	} {
		t.Run(name, func(t *testing.T) {
			out, code, published, _ := runNpm(t, tc.run)
			if code != tc.code || len(published) != tc.sends || !strings.Contains(out, tc.says) {
				t.Fatalf("exit %d after %d publication(s), want %d after %d and %q:\n%s", code, len(published), tc.code, tc.sends, tc.says, out)
			}
		})
	}
}

// TestNpmPublishReadsTheRegistryBackWithinABound: the last try may be the one
// that passes, and one later is a failure; so is a version the registry lists
// with no provenance.
func TestNpmPublishReadsTheRegistryBackWithinABound(t *testing.T) {
	exact := npmExact(t, "1.2.3")
	after := func(tries int, answer string) []string {
		return append(slices.Repeat([]string{npmAbsent}, 1+tries), answer)
	}
	for name, tc := range map[string]struct {
		views []string
		code  int
		says  string
	}{
		"listed at the last try": {after(npmTries-1, exact), 0, "and its provenance"},
		"listed one try later":   {after(npmTries, exact), 1, "the last answer: absent"},
		"no attestation":         {after(0, strings.Replace(exact, `"attestations"`, `"signatures"`, 1)), 1, "the last answer: unattested"},
		"no attestation address": {after(0, strings.Replace(exact, `"url": "https`, `"uri": "https`, 1)), 1, "the last answer: unattested"},
		"another attestation":    {after(0, strings.Replace(exact, "slsa.dev/provenance", "example.org/other", 1)), 1, "the last answer: unattested"},
		"attested late":          {[]string{npmAbsent, strings.Replace(exact, `"attestations"`, `"signatures"`, 1), exact}, 0, "and its provenance"},
	} {
		t.Run(name, func(t *testing.T) {
			out, code, published, viewed := runNpm(t, npmRun{views: tc.views})
			if code != tc.code || len(published) != 1 || !strings.Contains(out, tc.says) {
				t.Fatalf("exit %d after %d publication(s), want %d after one and %q:\n%s", code, len(published), tc.code, tc.says, out)
			}
			if code != 0 && len(viewed) != 1+npmTries {
				t.Fatalf("the registry was read %d time(s), want %d", len(viewed), 1+npmTries)
			}
		})
	}
}

// TestNpmPublishExplainsOnlyAMissingTrust: npm's own last lines are in the
// failure, and the explanation of a missing trust only beside npm's code for it.
func TestNpmPublishExplainsOnlyAMissingTrust(t *testing.T) {
	const said = "npm notice packed\nnpm error code EUSAGE\nnpm error provenance needs a public package\n"
	out, code, published, _ := runNpm(t, npmRun{views: []string{npmAbsent}, said: said, failed: true})
	const last = "failed; npm's last lines: npm notice packed npm error code EUSAGE npm error provenance needs a public package"
	if code != 1 || len(published) != 1 || !strings.Contains(out, last) {
		t.Errorf("exit %d after %d publication(s), want 1 after one and %q:\n%s", code, len(published), last, out)
	}
	if strings.Contains(out, "ENEEDAUTH") || strings.Contains(out, "trust") {
		t.Errorf("an EUSAGE is explained as a missing trust:\n%s", out)
	}
}

// npmSetting is what one npm call was given: how often it may repeat a request
// and wait for an answer, its two configuration files, whether either is
// there, and the directory it ran in.
type npmSetting struct{ verb, retries, timeout, user, global, there, dir string }

func npmSettings(t *testing.T, dir string) (calls []npmSetting) {
	t.Helper()
	for line := range strings.Lines(readMaybe(t, filepath.Join(dir, "settings"))) {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 7 {
			t.Fatalf("the stand-in node logged %q", line)
		}
		calls = append(calls, npmSetting{f[0], f[1], f[2], f[3], f[4], f[5], f[6]})
	}
	return calls
}

// TestNpmReadsNoConfigurationFile: a file could name another registry or hold
// a token, so every call names two that are not there, in the directory the
// script made for itself and removed.
func TestNpmReadsNoConfigurationFile(t *testing.T) {
	dir := t.TempDir()
	if out, code, _, _ := runNpmIn(t, dir, npmRun{views: []string{npmAbsent, npmExact(t, "1.2.3")}}); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	calls := npmSettings(t, dir)
	if len(calls) != 3 {
		t.Fatalf("%d npm call(s), want a view, a publish and a view", len(calls))
	}
	for _, c := range calls {
		if c.there != "no" || c.user == c.global {
			t.Errorf("npm %s is given the configuration files %q and %q, there: %s; want two that do not exist", c.verb, c.user, c.global, c.there)
		}
		for _, file := range []string{c.user, c.global} {
			work := filepath.Dir(file)
			parent, err := filepath.EvalSymlinks(filepath.Dir(work))
			if err != nil || filepath.Join(parent, filepath.Base(work)) != c.dir {
				t.Errorf("npm %s ran in %s with the configuration file %q, want one in that directory (%v)", c.verb, c.dir, file, err)
			}
		}
		if _, err := os.Stat(c.dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("npm %s ran in %s, which the script did not make and remove: %v", c.verb, c.dir, err)
		}
	}
}

// times is a count of a unit, as a script or a workflow writes it.
func times(t *testing.T, count string, unit time.Duration) time.Duration {
	t.Helper()
	n, err := strconv.Atoi(count)
	if err != nil || n <= 0 {
		t.Fatalf("%q is no number of %s", count, unit)
	}
	return time.Duration(n) * unit
}

// TestNpmReadsEndInsideTheJob: a registry that stops answering after the
// publication ends in the script's own last line, not in a job cut off without
// one. A read is asked once and waits a bounded time for the answer to start
// and as long again for its end; all of them and the waits between leave the
// job five minutes for its other steps. The publication keeps npm's settings.
func TestNpmReadsEndInsideTheJob(t *testing.T) {
	dir := t.TempDir()
	out, code, published, viewed := runNpmIn(t, dir, npmRun{views: []string{npmAbsent, npmBusy}})
	if code != 1 || len(published) != 1 || len(viewed) != 1+npmTries || !strings.Contains(out, "the last answer: unreadable: npm error code E503") {
		t.Fatalf("exit %d after %d publication(s) and %d read(s), want 1 after one, %d and the last answer:\n%s", code, len(published), len(viewed), 1+npmTries, out)
	}
	var spent time.Duration
	for _, c := range npmSettings(t, dir) {
		if c.verb != "publish" {
			if c.retries != "0" {
				t.Errorf("a read is given %s retries, want none", c.retries)
			}
			spent += 2 * times(t, c.timeout, time.Millisecond)
		} else if c.retries != "unset" || c.timeout != "unset" {
			t.Errorf("the publication is given %s retries and the timeout %s, want npm's own", c.retries, c.timeout)
		}
	}
	for _, wait := range strings.Fields(readMaybe(t, filepath.Join(dir, "sleep"))) {
		spent += times(t, wait, time.Second)
	}
	if limit := times(t, nodeValue(releaseJob(t, "npm"), "timeout-minutes"), time.Minute); spent+5*time.Minute > limit {
		t.Errorf("the reads can take %s, which leaves the job's %s less than five minutes for its other steps", spent, limit)
	}
}

func TestNpmPublishRefusesBeforeAskingTheRegistry(t *testing.T) {
	good := npmArchive(t, npmManifest("1.2.3"))
	renamed := npmArchive(t, strings.Replace(npmManifest("1.2.3"), npmName, "@example/other", 1))
	for name, tc := range map[string]struct {
		run  npmRun
		says string
	}{
		"an archive the build did not list": {npmRun{built: npmLine(npmFile, "other bytes")}, "not the archive the build listed"},
		"an empty line":                     {npmRun{built: " "}, "not the archive the build listed"},
		"another manifest":                  {npmRun{files: map[string]string{npmFile: renamed}}, "not the committed one"},
		"another version given":             {npmRun{given: "1.2.4"}, "not of version 1.2.4"},
		"a snapshot's version":              {npmRun{version: "1.2.3-dev.4"}, "not a version a release gives"},
		"a version with build metadata":     {npmRun{version: "1.2.3+local"}, "not a version a release gives"},
		"a second file":                     {npmRun{files: map[string]string{npmFile: good, "notes.txt": "n"}}, "more than the archive"},
		"a second archive":                  {npmRun{files: map[string]string{npmFile: good, "other.tgz": good}}, "no single archive"},
		"no archive":                        {npmRun{files: map[string]string{"notes.txt": "n"}, built: "x"}, "no single archive"},
		"a registry of another name":        {npmRun{registry: "https://example.org/"}, "no registry named"},
		"a registry past the loopback":      {npmRun{registry: "http://127.0.0.1.example.org:80/"}, "no registry named"},
		"another node":                      {npmRun{node: "v0.0.1"}, "have v0.0.1"},
		"a node with no npm beside it":      {npmRun{noNpm: true}, "npm is not beside node"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.run.views = []string{npmExact(t, "1.2.3")}
			out, code, published, viewed := runNpm(t, tc.run)
			if code == 0 || !strings.Contains(out, tc.says) {
				t.Fatalf("exit %d, want a refusal saying %q:\n%s", code, tc.says, out)
			}
			if len(published)+len(viewed) != 0 {
				t.Fatalf("npm was called %q %q before the refusal", published, viewed)
			}
		})
	}
}

// TestNpmPublishListsTheArchiveWithItsDigests: the line is computed here
// without the script's tools, and a tool that prints no digest is refused, so
// that no two jobs can agree on an empty one.
func TestNpmPublishListsTheArchiveWithItsDigests(t *testing.T) {
	list := func(t *testing.T, fakes map[string]string) (string, int) {
		t.Helper()
		dir := t.TempDir()
		script, dist, bin := stageNpm(t, dir, npmRun{version: "1.2.3", fakes: fakes}, map[string]string{npmFile: "archive bytes"})
		cmd := exec.Command(settingsTool(t, "bash"), script, "--list", dist) //nolint:gosec // G204: bash from PATH running this repository's own script
		cmd.Env = []string{"PATH=" + bin, "HOME=" + dir, "TMPDIR=" + dir}
		out, err := fileOutput(t, cmd, false)
		return out, exitCode(t, err)
	}
	if out, code := list(t, nil); code != 0 || out != npmLine(npmFile, "archive bytes")+"\n" {
		t.Fatalf("--list: exit %d, printed %q", code, out)
	}
	for name, fakes := range map[string]map[string]string{
		"a sha256sum that fails":        {"sha256sum": "#!/usr/bin/env bash\nexit 1\n"},
		"a sha256sum of another length": {"sha256sum": "#!/usr/bin/env bash\necho 'abc123  -'\n"},
		"an openssl that fails":         {"openssl": "#!/usr/bin/env bash\nexit 1\n"},
		"an openssl that says nothing":  {"openssl": "#!/usr/bin/env bash\nexit 0\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if out, code := list(t, fakes); code == 0 || out != "" {
				t.Fatalf("--list: exit %d, printed %q, want a refusal", code, out)
			}
		})
	}
}
