//go:build unix

package main

import (
	"errors"
	"flag"
	"io"
	"slices"
	"strings"
	"testing"
)

// setupBase is a command line of the setup command that parses, and holds
// every flag the command needs.
func (r setupRig) setupBase(t *testing.T, name string) []string {
	t.Helper()
	lines := map[string]func(...string) []string{
		"discover": r.discoverArgs, "plan": r.planArgs, "apply": r.applyArgs, "undo": r.undoArgs, "verify": r.verifyArgs,
	}
	line, known := lines[name]
	if !known {
		t.Fatalf("no command line for setup %s", name)
	}
	return line()
}

// withoutFlag is the command line with the flag and its value taken out.
func withoutFlag(args []string, name string) []string {
	out := slices.Clone(args)
	for i := slices.Index(out, name); i >= 0; i = slices.Index(out, name) {
		out = slices.Delete(out, i, i+2)
	}
	return out
}

// setupFlagValue is given to a flag where it is refused, as a token may be.
const setupFlagValue = setupMarker + "Q7"

// refusals is every way a command line may give the flag a value its parsing
// refuses, and what is said of it. A flag of a kind not known here is taken to
// refuse any text.
func refusals(f *flag.Flag) (given map[string][]string, want string) {
	name, value := "--"+f.Name, setupFlagValue
	switch f.Value.(type) {
	case *valueList:
		// It takes any text, as often as it is given.
		return nil, ""
	case *onceString:
		return map[string][]string{
			"twice":                  {name, "PATH", name, value},
			"twice, the first":       {name, value, name, "PATH"},
			"twice, with a sign":     {name + "=PATH", name + "=" + value},
			"twice, with one hyphen": {name, "PATH", name[1:], value},
		}, name + " is given twice"
	case interface{ IsBoolFlag() bool }:
		return map[string][]string{
			"with a value":                 {name + "=" + value},
			"with a value, and one hyphen": {name[1:] + "=" + value},
		}, name + " is a switch and takes no value"
	}
	return map[string][]string{"after it": {name, value}, "with a sign": {name + "=" + value}}, name + " does not take the value it is given"
}

// refusesLine fails unless the command line is a usage error in one line that
// holds want and nothing of the value.
func refusesLine(t *testing.T, want string, args []string) {
	t.Helper()
	stdout, stderr := setupRun(t, exitUsage, args...)
	if stdout != "" || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, want) {
		t.Errorf("%q printed %q and %q, want one line with %q", args, stdout, stderr, want)
	}
}

// TestASetupFlagsValueIsNeverPrinted: each flag of each command is given one
// in every way its parsing refuses.
func TestASetupFlagsValueIsNeverPrinted(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	before := r.tree(t)
	var names []string
	for _, c := range commands {
		if c.group != "setup" {
			continue
		}
		names = append(names, c.name)
		c.flags("setup "+c.name, io.Discard).VisitAll(func(f *flag.Flag) {
			given, want := refusals(f)
			base := withoutFlag(r.setupBase(t, c.name), "--"+f.Name)
			for _, more := range given {
				refusesLine(t, ": setup "+c.name+": "+want+"; takes ", slices.Concat(base, more))
			}
		})
		for _, more := range [][]string{{"--=" + setupFlagValue}, {"---" + setupFlagValue}} {
			refusesLine(t, ": an argument is not spelled as a flag is; takes ", slices.Concat(r.setupBase(t, c.name), more))
		}
		for _, more := range [][]string{{setupFlagValue}, {"--", setupFlagValue}} {
			refusesLine(t, ": setup "+c.name+": takes ", slices.Concat(r.setupBase(t, c.name), more))
		}
	}
	if !slices.Contains(names, "plan") || !slices.Contains(names, "apply") {
		t.Errorf("the setup commands are %q", names)
	}
	r.untouched(t, before, "a refused command line")
}

// TestAFlagOfAnotherKindIsRefusedInFixedWords: no setup command has one yet.
func TestAFlagOfAnotherKindIsRefusedInFixedWords(t *testing.T) {
	declared := func() *flag.FlagSet {
		flags := commandFlags("setup plan", io.Discard)
		flags.Int("count", 0, "")
		flags.Func("ask", "", func(s string) error { return errors.New("no " + s) })
		return flags
	}
	declared().VisitAll(func(f *flag.Flag) {
		given, _ := refusals(f)
		want := "--" + f.Name + " does not take the value it is given"
		for how, args := range given {
			if err := parseSetup(declared(), args); err == nil || err.Error() != want {
				t.Errorf("--%s %s: %v, want %q", f.Name, how, err, want)
			}
		}
	})
}

// TestASetupUsageErrorNamesTheFlag that was given wrongly.
func TestASetupUsageErrorNamesTheFlag(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	for _, c := range []struct {
		want string
		args []string
	}{
		{"--token-env is given twice; ", r.planArgs("--token-env", "PATH", "--token-env", setupFlagValue)},
		{"--same-server is a switch and takes no value; ", r.planArgs("--same-server=" + setupFlagValue)},
		{"--dry-run is a switch and takes no value; ", r.applyArgs("--dry-run=" + setupFlagValue)},
		{"setup plan: takes --client", r.planArgs("--format", setupFlagValue)},
		{"--client is none of the ids", append(withoutFlag(r.planArgs(), "--client"), "--client", setupFlagValue)},
		{"flag provided but not defined: -token; ", r.planArgs("--token=" + setupFlagValue)},
		{"flag needs an argument: -token-env; ", r.planArgs("--token-env")},
	} {
		refusesLine(t, c.want, c.args)
	}
	setupRun(t, exitOK, r.undoArgs("--dry-run=true")...)
}
