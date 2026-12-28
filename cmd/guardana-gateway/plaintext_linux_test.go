package main

import (
	"os"
	"testing"
)

// TestAClosedFileIsNotWarnedOfForAList: on Linux the mode of a file answers for
// its access control list, so a file of mode 0600 that holds credentials draws
// no warning, not even once it is gone from its path, where a question about
// its list could not be answered.
func TestAClosedFileIsNotWarnedOfForAList(t *testing.T) {
	tr := credentialTree(t)
	expectSaid(t, tr)
	cfg := tr.load(t)
	if err := os.Rename(tr.config, tr.config+".away"); err != nil {
		t.Fatal(err)
	}
	if said := configWarningsOf(cfg); len(said) != 0 {
		t.Errorf("a file of mode 0600 draws %q, want no warning", said)
	}
}
