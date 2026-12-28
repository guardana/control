package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestAnUnansweredListIsSaidOfEachKey: once the file read is gone from its path
// whether it carries an access control list is not known, and the commands say
// that, once a key and once of the file, and never that it carries one.
func TestAnUnansweredListIsSaidOfEachKey(t *testing.T) {
	tr := credentialTree(t)
	cfg := tr.load(t)
	if err := os.Rename(tr.config, tr.config+".away"); err != nil {
		t.Fatal(err)
	}
	said := configWarningsOf(cfg)
	expect := func(t *testing.T, begins string) {
		t.Helper()
		n := 0
		for _, line := range said {
			if strings.HasPrefix(line, "warning: "+begins+" is not known (") && strings.Contains(line, "no such file or directory") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d warning(s) begin %q, want 1:\n%s", n, begins, strings.Join(said, "\n"))
		}
	}
	for _, key := range listedKeys {
		t.Run(key, func(t *testing.T) {
			expect(t, key+" is set in "+tr.config+", and whether the file carries an access control list")
		})
	}
	t.Run("the file", func(t *testing.T) {
		expect(t, "whether the configuration file "+tr.config+" carries an access control list")
	})
	if all := strings.Join(said, "\n"); len(said) != len(listedKeys)+1 || strings.Contains(all, "which carries") || strings.Contains(all, fileCredential) {
		t.Errorf("the warnings are\n%s\nwant one a key and one of the file, none that a list is there and no value", all)
	}
}

// TestAQueryPartAListOpensIsWarnedOf is TestAQueryPartOthersMayReadIsWarnedOf
// for a file of mode 0600 that carries an access control list.
func TestAQueryPartAListOpensIsWarnedOf(t *testing.T) {
	tr := queryPartTree(t)
	if out, err := exec.Command("chmod", "+a", "everyone allow read", tr.config).CombinedOutput(); err != nil { //nolint:gosec // G204: the test's own file
		t.Fatalf("chmod +a: %v: %s", err, out)
	}
	expectQueryPartsNamed(t, tr, func(key string) string { return listedKey(key, tr.config) })
}
