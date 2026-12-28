//go:build unix

package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// goEnvironment is what the stub go was given as it ran command, without the
// names a shell sets for itself.
func (r *rig) goEnvironment(command string) map[string]string {
	r.t.Helper()
	env := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(r.read(filepath.Join(r.ran, command))), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			r.t.Fatalf("go %s: %q is no variable", command, line)
		}
		if !slices.Contains([]string{"PWD", "OLDPWD", "SHLVL", "_"}, name) {
			env[name] = value
		}
	}
	return env
}

// TestGoRunsInTheNamedEnvironment: whatever the caller exports, the go that
// checks the modules and builds is given the named variables and no other, with
// a home and a build cache of this run's own that hold nothing yet.
func TestGoRunsInTheNamedEnvironment(t *testing.T) {
	r := newRig(t)
	// The stub looks before the real go could write to either.
	look := `for d in "$HOME" "$GOCACHE"; do [ -d "$d" ] && [ -z "$(ls -A "$d")" ] || { echo "$d is not an empty directory"; exit 9; }; done` + "\n"
	r.write(r.verify, look, 0o600)
	planted := []string{"CGO_CFLAGS=-DX", "CGO_ENABLED=1", "GOROOT=/nonexistent", "GOTOOLCHAIN=go1.1", "GOEXPERIMENT=x", "GOOS=plan9", "GOARCH=x",
		"CC=/nonexistent", "GOPROXY=https://proxy.invalid", "GOCACHE=/nonexistent", "GOFLAGS=-overlay=/nonexistent", "GOENV=/nonexistent",
		"GOWORK=/nonexistent", "GIT_CONFIG_COUNT=0", "GIT_NO_REPLACE_OBJECTS=", "LD_PRELOAD=", "AN_INVENTED_NAME=x"}
	r.expectTheCommit(r.qualify(planted...))
	for _, command := range []string{"mod", "build"} {
		if !exists(t, filepath.Join(r.ran, command)) {
			t.Errorf("go %s never ran", command)
			continue
		}
		env := r.goEnvironment(command)
		if env["HOME"] == env["GOCACHE"] {
			t.Errorf("go %s: the home is the build cache, %q", command, env["HOME"])
		}
		for _, own := range []string{"HOME", "GOCACHE"} {
			if !strings.Contains(env[own], "/qualify.") {
				t.Errorf("go %s: %s=%s is not in this run's work directory", command, own, env[own])
			}
			delete(env, own)
		}
		want := map[string]string{
			"PATH": r.path + ":" + os.Getenv("PATH"), "TMPDIR": env["TMPDIR"], "GOMODCACHE": r.cache,
			"GOENV": "off", "GOFLAGS": "", "GOWORK": "off", "GOPROXY": "off", "CGO_ENABLED": "0",
			"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1", "GIT_ATTR_NOSYSTEM": "1", "GIT_NO_REPLACE_OBJECTS": "1",
		}
		if env["TMPDIR"] == "" || !maps.Equal(env, want) {
			t.Errorf("go %s ran with %v, want %v", command, env, want)
		}
	}
}

// namedVariables is what the script's second half requires beside PATH and
// TMPDIR.
var namedVariables = []string{"GOMODCACHE=/nonexistent", "GOENV=off", "GOFLAGS=", "GOWORK=off", "GOPROXY=off", "CGO_ENABLED=0",
	"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1"}

// TestTheSecondHalfRefusesAnotherEnvironment: naming the script's second half
// by hand does not bring the caller's environment in: a name outside the list,
// and a listed one with another value, each end the run before anything is read.
func TestTheSecondHalfRefusesAnotherEnvironment(t *testing.T) {
	for name, c := range map[string]struct{ planted, says string }{
		"another name":         {"AN_INVENTED_NAME=x", "AN_INVENTED_NAME is exported"},
		"a home":               {"HOME=/nonexistent", "HOME is exported"},
		"a listed one changed": {"GOFLAGS=-overlay=/nonexistent", "GOFLAGS is not"},
		"the list itself":      {"GOENV=off", "usage:"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			cmd := r.command("/bin/bash", "-p", r.script, "--named-environment", "--topaz-dir")
			cmd.Env = append(append([]string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + t.TempDir()}, namedVariables...), c.planted)
			text, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(text), c.says) {
				t.Errorf("exit %d; want 2 and %q:\n%s", cmd.ProcessState.ExitCode(), c.says, text)
			}
		})
	}
}

// TestTheSecondHalfRefusesTheCallersFunctions: a shell started without -p reads
// the functions its caller exports, and lists none of them among its variables.
func TestTheSecondHalfRefusesTheCallersFunctions(t *testing.T) {
	r := newRig(t)
	cmd := r.command("/bin/bash", r.script, "--named-environment", "--topaz-dir", r.topaz, "--out", r.out)
	cmd.Env = append([]string{"PATH=" + r.path + ":" + os.Getenv("PATH"), "TMPDIR=" + t.TempDir(), "BASH_FUNC_tar%%=() {  exit 9\n}"}, namedVariables...)
	text, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(text), "runs without -p") {
		t.Errorf("exit %d; want 2 and the shell named:\n%s", cmd.ProcessState.ExitCode(), text)
	}
}

// TestNoWorkDirectoryIsNotAFailedCase: a run that cannot start ends with 2, for
// 1 says that a case failed.
func TestNoWorkDirectoryIsNotAFailedCase(t *testing.T) {
	r := newRig(t)
	r.refused("no work directory")(r.qualify("TMPDIR=/nonexistent"))
}

// TestAModuleCacheThatDoesNotVerifyBuildsNothing: go mod verify fails, so the
// cached sources are not what their recorded hashes say.
func TestAModuleCacheThatDoesNotVerifyBuildsNothing(t *testing.T) {
	r := newRig(t)
	r.write(r.verify, "exit 1\n", 0o600)
	r.refused("go mod verify exited 1")(r.qualify())
	if exists(t, r.built) {
		t.Error("the binaries were built from a module cache that does not verify")
	}
}

// TestTheUsersGitConfigurationDoesNotShapeTheExport: the user's attributes
// leave a file out of every archive.
func TestTheUsersGitConfigurationDoesNotShapeTheExport(t *testing.T) {
	r := newRig(t)
	home := t.TempDir()
	attributes := filepath.Join(home, "attributes")
	r.write(attributes, "objects.jsonl export-ignore\n", 0o600)
	r.write(filepath.Join(home, ".gitconfig"), fmt.Sprintf("[core]\n\tattributesFile = %s\n", attributes), 0o600)
	r.expectTheCommit(r.qualify("HOME=" + home))
}

// TestARelativeCallRunsItsOwnRepository: CDPATH names a clone at another
// commit, where the script's relative directory exists too.
func TestARelativeCallRunsItsOwnRepository(t *testing.T) {
	r := newRig(t)
	decoy := filepath.Join(filepath.Dir(r.repo), "decoy")
	r.git("clone", "-q", ".", decoy)
	r.git("-C", decoy, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "b")
	r.dir, r.script = r.repo, filepath.Join("adapters", "authzen", "qualification", "qualify.sh")
	r.expectTheCommit(r.qualify("CDPATH=" + decoy))
}

// TestTheResultNamesTheGoThatBuiltIt: the version is the harness's own, which
// the run's go built with the plane.
func TestTheResultNamesTheGoThatBuiltIt(t *testing.T) {
	r := newRig(t)
	r.expectTheCommit(r.qualify())
	if want := fmt.Sprintf("\"go\": %q,", runtime.Version()); !strings.Contains(r.read(r.out), want) {
		t.Errorf("the result does not hold %s:\n%.900s", want, r.read(r.out))
	}
}
