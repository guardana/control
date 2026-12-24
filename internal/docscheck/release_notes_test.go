package docscheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runReleaseNotes runs scripts/release-notes.sh in a staged tree that holds
// the changelog, and returns its standard output, its standard error and its
// exit status.
func runReleaseNotes(t *testing.T, changelog, tag string, env ...string) (string, string, int) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "scripts", "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"scripts/release-notes.sh", "scripts/lib/repo-files.sh"} {
		raw, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(file))) //nolint:gosec // G304: this repository's own script
		if err != nil {
			t.Fatal(err)
		}
		writeExecutable(t, filepath.Join(root, filepath.FromSlash(file)), string(raw))
	}
	if err := os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte(changelog), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(settingsTool(t, "bash"), filepath.Join(root, "scripts", "release-notes.sh"), tag) //nolint:gosec // G204: bash from PATH running this repository's own script
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + root}, env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := fileOutput(t, cmd, false)
	return out, stderr.String(), exitCode(t, err)
}

func TestReleaseNotesPrintTheSectionOfTheTagAlone(t *testing.T) {
	t.Parallel()
	const links = "See [the guide](docs/guide.md), [a site](https://example.com/x) and [below](#below).\n"
	cases := map[string]struct {
		changelog, tag string
		env            []string
		want           string
	}{
		"between two sections, without the blank lines around it": {
			"# Changelog\n\n## [1.2.4] - 2026-02-02\n\nlater\n\n## [1.2.3] - 2026-01-01\n\n\n### Added\n\n- one\n\n\n## [1.2.2] - 2025-12-01\n\nearlier\n",
			"v1.2.3", nil, "### Added\n\n- one\n",
		},
		"the last section, up to the version link definitions": {
			"## [1.2.3] - 2026-01-01\n\n- one\n\n[1.2.3]: https://example.com/1.2.3\n\nnot notes\n",
			"v1.2.3", nil, "- one\n",
		},
		"the unreleased link definition ends it as well": {
			"## [1.2.3] - 2026-01-01\n\n- one\n\n[Unreleased]: https://example.com/head\n\nnot notes\n",
			"v1.2.3", nil, "- one\n",
		},
		"a link definition of another label stays": {
			"## [1.2.3] - 2026-01-01\n\n- [one][guide]\n\n[guide]: docs/guide.md\n[1.2]: docs/line.md\n\n- two\n\n[1.2.3]: https://example.com/1.2.3\n",
			"v1.2.3", nil, "- [one][guide]\n\n[guide]: docs/guide.md\n[1.2]: docs/line.md\n\n- two\n",
		},
		"version link definitions above the section do not end it": {
			"[1.2.3]: https://example.com/1.2.3\n\n## [1.2.3] - 2026-01-01\n\n- one\n",
			"v1.2.3", nil, "- one\n",
		},
		"the file ends without a newline": {
			"## [1.2.3] - 2026-01-01\n\n- one\n- two", "v1.2.3", nil, "- one\n- two\n",
		},
		"a pre-release with build metadata": {
			"## [1.2.3] - 2026-01-02\n\n- final\n\n## [1.2.3-rc.1+b.7] - 2026-01-01\n\n- candidate\n",
			"v1.2.3-rc.1+b.7", nil, "- candidate\n",
		},
		"links as written outside GitHub": {
			"## [1.2.3] - 2026-01-01\n\n" + links, "v1.2.3", nil, links,
		},
		"links into the tree are absolute at the tag on GitHub": {
			"## [1.2.3] - 2026-01-01\n\n" + links, "v1.2.3", []string{"GITHUB_REPOSITORY=acme/demo"},
			strings.Replace(links, "docs/guide.md", "https://github.com/acme/demo/blob/v1.2.3/docs/guide.md", 1),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, stderr, code := runReleaseNotes(t, tc.changelog, tc.tag, tc.env...)
			if code != 0 || out != tc.want || stderr != "" {
				t.Errorf("exit %d, standard error %q, notes:\n%q\nwant:\n%q", code, stderr, out, tc.want)
			}
		})
	}
}

// A tag with no notes of its own fails the release and prints none.
func TestReleaseNotesRefuseATagWithoutNotes(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ changelog, tag, says string }{
		"no section": {
			"## [1.2.4] - 2026-02-02\n\n- later\n", "v1.2.3", "has no section ## [1.2.3]",
		},
		"a heading the version matches only as a pattern": {
			"## [1x2y3] - 2026-01-01\n\n- another\n", "v1.2.3", "has no section ## [1.2.3]",
		},
		"only the pre-release of the version": {
			"## [1.2.3-rc.1] - 2026-01-01\n\n- candidate\n", "v1.2.3", "has no section ## [1.2.3]",
		},
		"a heading of another level": {
			"### [1.2.3] - 2026-01-01\n\n- one\n", "v1.2.3", "has no section ## [1.2.3]",
		},
		"no date": {
			"## [1.2.3]\n\n- one\n", "v1.2.3", "has no date: ## [1.2.3]",
		},
		"text after the date": {
			"## [1.2.3] - 2026-01-01 draft\n\n- one\n", "v1.2.3", "has no date: ## [1.2.3] - 2026-01-01 draft",
		},
		"nothing below the heading": {
			"## [1.2.3] - 2026-01-01", "v1.2.3", "the section for 1.2.3 is empty",
		},
		"only white space before the next section": {
			"## [1.2.3] - 2026-01-01\n\n \t\n\n## [1.2.2] - 2025-12-01\n\n- earlier\n", "v1.2.3", "the section for 1.2.3 is empty",
		},
		"only the version link definitions": {
			"## [1.2.3] - 2026-01-01\n\n[1.2.3]: https://example.com/1.2.3\n", "v1.2.3", "the section for 1.2.3 is empty",
		},
		"a tag that is no version": {
			"## [1.2.3] - 2026-01-01\n\n- one\n", "v1.2", "v1.2 is not v followed by a semantic version",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, stderr, code := runReleaseNotes(t, tc.changelog, tc.tag)
			if code != 1 || out != "" || !strings.Contains(stderr, tc.says) {
				t.Errorf("exit %d, notes %q, standard error %q; want exit 1, no notes and %q", code, out, stderr, tc.says)
			}
		})
	}
}
