package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// plaintextWarning is the risk of an http decision point as every command words
// it.
const plaintextWarning = "warning: pdp.allow_plaintext is true: an http decision point is asked in the clear on its loopback address, " +
	"so whoever answers at that address, or sits on the path to it, can forge an answer\n"

// TestRunAndDoctorNameAPlaintextDecisionPointAsARisk: with the key on, set in
// the file or by its variable, run names the risk once before it starts and
// doctor once before its first check; with the key off neither does.
func TestRunAndDoctorNameAPlaintextDecisionPointAsARisk(t *testing.T) {
	for _, c := range []struct {
		name, identifier, block, variable string
		want                              int
	}{
		{"on", "http://127.0.0.1:1", "  allow_plaintext: true\n", "", 1},
		{"on by its variable", "http://127.0.0.1:1", "", "true", 1},
		{"off", "https://127.0.0.1:1", "", "", 0},
		{"off over the file", "https://127.0.0.1:1", "  allow_plaintext: true\n", "false", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := pdpTree(t, c.identifier, c.block)
			if c.variable != "" {
				setEnv(t, "pdp.allow_plaintext", c.variable)
			}
			stderr := runRefused(t, tr)
			if n := strings.Count(stderr, "\n"+runWarns+plaintextWarning); n != c.want {
				t.Errorf("run names the risk %d time(s), want %d:\n%s", n, c.want, stderr)
			}
			var stdout, errs bytes.Buffer
			if status := doctor(context.Background(), tr.config, &stdout, &errs); status != exitFail {
				t.Fatalf("doctor answered %d over an upstream nothing answers", status)
			}
			settings, _, found := strings.Cut(stdout.String(), "\nok      mode ")
			if !found {
				t.Fatalf("doctor has no mode line:\n%s", stdout.String())
			}
			for part, text := range map[string]string{"before the first check": settings + "\n", "in all": stdout.String()} {
				if n := strings.Count(text, "\n"+doctorWarns+plaintextWarning); n != c.want {
					t.Errorf("doctor names the risk %d time(s) %s, want %d:\n%s", n, part, c.want, stdout.String())
				}
			}
		})
	}
}

// TestAWarningLeavesARefusalStanding: a decision point the client refuses is
// refused with the setting on, off or useless, whatever was warned of.
func TestAWarningLeavesARefusalStanding(t *testing.T) {
	for _, c := range []struct {
		name, identifier, block, refusal string
		want                             int
	}{
		{"http, off", "http://127.0.0.1:1", "", "the identifier is plaintext and AllowPlaintext is not set", 0},
		{"http off loopback, on", "http://192.0.2.1:1", "  allow_plaintext: true\n", "a plaintext identifier has to be a loopback IP literal", 1},
		{"https, on", "https://127.0.0.1:1", "  allow_plaintext: true\n", "AllowPlaintext is set for an https identifier", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := pdpTree(t, c.identifier, c.block)
			stderr := runRefused(t, tr)
			if !strings.Contains(stderr, c.refusal) {
				t.Errorf("run does not refuse with %q:\n%s", c.refusal, stderr)
			}
			if n := strings.Count(stderr, runWarns+plaintextWarning); n != c.want {
				t.Errorf("run names the risk %d time(s), want %d:\n%s", n, c.want, stderr)
			}
			var stdout, errs bytes.Buffer
			if status := doctor(context.Background(), tr.config, &stdout, &errs); status != exitFail ||
				!strings.Contains(reportLine(stdout.String(), "seams"), c.refusal) {
				t.Errorf("doctor answered %d and its seams line does not refuse with %q:\n%s", status, c.refusal, stdout.String())
			}
		})
	}
}

// What stands before a warning on run's standard error and in doctor's
// report.
const (
	runWarns    = brand.Gateway + ": run: "
	doctorWarns = "       "
)

// pdpTree is the fixture tree under ENFORCE serving the veto bundle, with a
// decision point block that holds identifier and block alone.
func pdpTree(t *testing.T, identifier, block string) tree {
	t.Helper()
	tr := newTree(t)
	writeBundle(t, filepath.Join(tr.dir, "policy.bundle"), vetoDocument)
	tr.confirm(t)
	withConfig(t, tr, "\npdp:\n  identifier: "+identifier+"\n"+block)
	setEnv(t, "mode", "ENFORCE")
	return tr
}

// runRefused runs the tree's plane, which cannot start, and returns what it
// wrote to standard error after a line break, so a first line is found as any
// other.
func runRefused(t *testing.T, tr tree) string {
	t.Helper()
	setEnv(t, "listener.address", "127.0.0.1:0")
	setEnv(t, "health.address", "")
	var stdout, stderr bytes.Buffer
	if status := serve(context.Background(), tr.config, "", &stdout, &stderr); status != exitFail {
		t.Fatalf("run answered %d for a plane that cannot start", status)
	}
	return "\n" + stderr.String()
}
