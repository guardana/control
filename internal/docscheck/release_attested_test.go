package docscheck

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// attestedJob is a job that takes files another job of the run built: the step
// that verifies their provenance, their directory below RUNNER_TEMP, and the
// step it has to come before.
type attestedJob struct{ step, dir, before string }

var attestedJobs = map[string]attestedJob{
	"index":      {"Verify the files", "python", "Check the gate again"},
	"npm":        {"Verify the archive", "npm", "Check the gate again"},
	"test-index": {"Verify the files", "python", "Upload"},
}

func isFetch(s *yamlNode) bool {
	return strings.HasPrefix(nodeValue(s, "uses"), "actions/download-artifact@")
}

// TestEveryJobThatTakesFilesIsHeldToTheirProvenance: a job of the release
// workflow that downloads an artifact is one of attestedJobs, so a new one
// cannot upload what nothing verified.
func TestEveryJobThatTakesFilesIsHeldToTheirProvenance(t *testing.T) {
	root, err := parseBlockYAML(readLines(t, repoFS(t), releaseWorkflowPath))
	if err != nil {
		t.Fatalf("%s: %v", releaseWorkflowPath, err)
	}
	var takes []string
	for _, job := range root.children("jobs")[0].kids {
		for _, steps := range job.children("steps") {
			if slices.ContainsFunc(steps.kids, isFetch) {
				takes = append(takes, job.key)
			}
		}
	}
	slices.Sort(takes)
	if want := slices.Sorted(maps.Keys(attestedJobs)); !slices.Equal(takes, want) {
		t.Errorf("%s: the jobs that download an artifact are %v, want %v", releaseWorkflowPath, takes, want)
	}
}

// TestTheProvenanceIsVerifiedBetweenTheFetchAndTheUpload: the verifying step
// stands after the job's one fetch and before what precedes the upload, can
// not be skipped or fail unnoticed, and holds the read token alone.
func TestTheProvenanceIsVerifiedBetweenTheFetchAndTheUpload(t *testing.T) {
	for job, want := range attestedJobs {
		t.Run(job, func(t *testing.T) {
			steps, _, inherited := uploadJob(t, job)
			var order []string
			var verify *yamlNode
			for _, s := range steps {
				name := nodeValue(s, "name")
				if isFetch(s) {
					name = "the fetch"
				}
				if name == want.step {
					verify = s
				}
				if slices.Contains([]string{"the fetch", want.step, want.before}, name) {
					order = append(order, name)
				}
			}
			if !slices.Equal(order, []string{"the fetch", want.step, want.before}) {
				t.Fatalf("%s: the steps run in the order %q, want the fetch, %q and %q, once each", releaseWorkflowPath, order, want.step, want.before)
			}
			for _, key := range []string{"if", "continue-on-error"} {
				if len(verify.children(key)) != 0 {
					t.Errorf("%s: %q sets %s, so the upload could run past a refusal", releaseWorkflowPath, want.step, key)
				}
			}
			if got := stepTokens(verify); !slices.Equal(got, []string{"GH_TOKEN"}) || len(inherited) != 0 {
				t.Errorf("%s: %q holds %v and inherits %v, want GH_TOKEN alone", releaseWorkflowPath, want.step, got, inherited)
			}
		})
	}
}

// TestEachFileIsVerifiedAgainstTheReleaseWorkflow runs the verifying step of
// each job: one call for each file, naming the repository, this workflow at
// the ref, the ref, the commit and GitHub's own runners. No file is a failure,
// and so is one file whose attestation does not verify, first or last.
func TestEachFileIsVerifiedAgainstTheReleaseWorkflow(t *testing.T) {
	for job, want := range attestedJobs {
		t.Run(job, func(t *testing.T) {
			verify := func(files []string, env ...string) (releaseRun, string) {
				runner := t.TempDir()
				dir := filepath.Join(runner, want.dir)
				if err := os.Mkdir(dir, 0o750); err != nil {
					t.Fatal(err)
				}
				var calls strings.Builder
				for _, name := range files {
					f := filepath.Join(dir, name)
					if err := os.WriteFile(f, []byte(name), 0o600); err != nil {
						t.Fatal(err)
					}
					fmt.Fprintf(&calls, "gh attestation verify %s --repo example/repo"+
						" --cert-identity https://git.example/example/repo/.github/workflows/release.yml@refs/tags/v1.0.0"+
						" --source-ref refs/tags/v1.0.0 --source-digest %s --deny-self-hosted-runners\n", f, strings.Repeat("a", 40))
				}
				env = append(env, "RUNNER_TEMP="+runner, "GITHUB_SERVER_URL=https://git.example", "GITHUB_REF=refs/tags/v1.0.0")
				return runReleaseStep(t, job, want.step, env...), calls.String()
			}
			files := []string{"a.tgz", "b.tgz"}
			if r, calls := verify(files); r.err != nil || r.calls != calls {
				t.Errorf("two files = %v with the calls:\n%s\nwant:\n%s\n%s", r.err, r.calls, calls, r.out)
			}
			for _, forged := range files {
				if r, _ := verify(files, "STUB_FORGED="+forged); r.err == nil {
					t.Errorf("%s with no attestation passed:\n%s", forged, r.out)
				}
			}
			if r, _ := verify(nil); r.err == nil || r.calls != "" {
				t.Errorf("an empty directory = %v with the calls %q, want a failure and none", r.err, r.calls)
			}
		})
	}
}

var (
	downloadCall = regexp.MustCompile(`\b(curl|wget)\b|\bgh\b.*\bdownload\b`)
	downloadedTo = regexp.MustCompile(` -o "([^"]+)"`)
	// An answer read by jq or thrown away leaves no file to unpack or run.
	keepsNoFile = regexp.MustCompile(`^(\w+="\$\(curl [^|;]* \| jq [^|;]*\)"|curl [^|;]* >/dev/null)$`)
	pinnedFetch = regexp.MustCompile(`^fetch \S+ "https://\S+" "\$\{[A-Z0-9_]+_SHA256\}"$`)
)

// commands is a script's lines with continuations joined, without comments.
func commands(script string) (lines []string) {
	for line := range strings.Lines(strings.ReplaceAll(script, "\\\n", " ")) {
		if line = strings.Join(strings.Fields(line), " "); line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	return lines
}

// unverifiedDownloads counts a script's downloads and names each whose file is
// not held to a digest before anything else reads it: by sha256sum -c in the
// very next command, against a pin or fetch's third argument, or, for the
// image's index, by the comparison with the digest that was verified.
func unverifiedDownloads(script string) (n int, problems []string) {
	lines := append(commands(script), "", "", "", "", "")
	for i, line := range lines {
		if strings.HasPrefix(line, "fetch ") && !pinnedFetch.MatchString(line) {
			problems = append(problems, "no pinned digest: "+line)
		}
		if !downloadCall.MatchString(line) || keepsNoFile.MatchString(line) {
			continue
		}
		n++
		to := downloadedTo.FindAllStringSubmatch(line, -1)
		if len(to) != 1 || strings.ContainsAny(line, ";|&") {
			problems = append(problems, "not one download to a file: "+line)
			continue
		}
		file := to[0][1]
		check := regexp.MustCompile(`^printf '%s %s\\n' "(\$\{[A-Z0-9_]+_SHA256\}|\$3)" "` + regexp.QuoteMeta(file) + `" \| sha256sum -c -$`)
		if !check.MatchString(lines[i+1]) && !comparedWithDigest(lines[i+1:], file) {
			problems = append(problems, "not verified: "+line)
		}
	}
	return n, problems
}

// comparedWithDigest reports whether the first command that names file takes
// its digest, and the next ones stop the step unless it is DIGEST.
func comparedWithDigest(lines []string, file string) bool {
	at := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, file) })
	return at >= 0 && lines[at] == `got="sha256:$(sha256sum "`+file+`" | cut -d' ' -f1)"` &&
		lines[at+1] == `if [[ "${got}" != "${DIGEST}" ]]; then` && lines[at+3] == "exit 1" && lines[at+4] == "fi"
}

// TestEveryDownloadIsVerifiedBeforeItsUse: every job of the release workflow
// downloads tools, and runs them beside a token or an identity.
func TestEveryDownloadIsVerifiedBeforeItsUse(t *testing.T) {
	for _, job := range []string{"snapshot", "release", "test-index", "index", "npm"} {
		downloads := 0
		for _, step := range releaseSteps(t, job) {
			n, problems := unverifiedDownloads(runScript(step))
			downloads += n
			for _, problem := range problems {
				t.Errorf("%s: the %s job's step %q: %s", releaseWorkflowPath, job, nodeValue(step, "name"), problem)
			}
			if n != 0 && len(step.children("continue-on-error")) != 0 {
				t.Errorf("%s: the %s job's step %q goes on past a refused download", releaseWorkflowPath, job, nodeValue(step, "name"))
			}
		}
		if downloads == 0 {
			t.Errorf("%s: no download was found in the %s job", releaseWorkflowPath, job)
		}
	}
}

func TestUnverifiedDownloadsAreNamed(t *testing.T) {
	const get, check, use = `curl -fsSL -o "${T}/a" "https://example.org/a"` + "\n", `printf '%s  %s\n' "${A_SHA256}" "${T}/a" | sha256sum -c -` + "\n", `tar -xf "${T}/a"` + "\n"
	if n, problems := unverifiedDownloads(get + check + use); n != 1 || len(problems) != 0 {
		t.Fatalf("a verified download reads as %d with %q", n, problems)
	}
	for name, script := range map[string]string{
		"no check":                  get + use,
		"a check after the use":     get + use + check,
		"a check of another file":   get + strings.Replace(check, "${T}/a", "${T}/b", 1) + use,
		"a check whose word is off": get + strings.TrimSuffix(check, "\n") + " || true\n" + use,
		"a digest of the download":  get + strings.Replace(check, "${A_SHA256}", "$(sha256sum <a)", 1) + use,
		"a check in a comment":      get + "# " + check + use,
		"a use on the same line":    strings.TrimSuffix(get, "\n") + " && " + use + check,
		"a pipe to a shell":         "curl -fsSL https://example.org/a | bash\n",
		"another tool":              "wget https://example.org/a\n",
		"a release's file":          "gh release download v1 -p a\n",
		"a fetch with no pin":       `fetch a "https://example.org/a" "$(cat a.sha256)"` + "\n",
		"a digest never compared":   get + `got="sha256:$(sha256sum "${T}/a" | cut -d' ' -f1)"` + "\n" + use,
	} {
		if _, problems := unverifiedDownloads(script); len(problems) == 0 {
			t.Errorf("%s: nothing is named in:\n%s", name, script)
		}
	}
}
