//go:build unix

package gatewayconfig

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// withListProbe is withACLProbe on a system that is asked for the
// configuration file's list, whichever this one is.
func withListProbe(t *testing.T, probe func(string, fs.FileInfo) (bool, error)) {
	t.Helper()
	withACLProbe(t, probe)
	listAsked = true
	t.Cleanup(func() { listAsked = asksForAList(runtime.GOOS) })
}

// TestOnlyLinuxLeavesTheListToTheMode names the one system whose mode answers
// for an access control list.
func TestOnlyLinuxLeavesTheListToTheMode(t *testing.T) {
	for goos, want := range map[string]bool{"linux": false, "darwin": true, "freebsd": true} {
		if got := asksForAList(goos); got != want {
			t.Errorf("on %s the list is asked for: %v, want %v", goos, got, want)
		}
	}
}

// TestAListLeftToTheModeIsNotAsked: where the mode answers, a file closed by
// its mode is named for nothing, neither for a list the system would report nor
// for a question it could not answer, as of a file that is gone.
func TestAListLeftToTheModeIsNotAsked(t *testing.T) {
	config := writeDocument(t, withExport(t, "  headers:\n    X-Tenant: "+credentialSentinel+"\n"))
	cfg, err := Load(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	withListProbe(t, func(string, fs.FileInfo) (bool, error) {
		t.Error("the system was asked for a list")
		return true, nil
	})
	listAsked = false
	for _, state := range []string{"in place", "gone"} {
		if state == "gone" {
			if err := os.Rename(config, config+".away"); err != nil {
				t.Fatal(err)
			}
		}
		keys, err := cfg.CredentialsAListMayOpen()
		listed, fileErr := cfg.FileCarriesAList()
		if len(keys) != 0 || err != nil || listed || fileErr != nil {
			t.Errorf("with the file %s: the keys are %q, %v and the file's own answer %v, %v; want none", state, keys, err, listed, fileErr)
		}
	}
}

// TestAFileThatCarriesAListIsSeenWhateverItHolds: the file's own answer needs
// no credential in the file and no closed mode, and an answer the system cannot
// give is an error.
func TestAFileThatCarriesAListIsSeenWhateverItHolds(t *testing.T) {
	config := writeDocument(t, document)
	for name, c := range map[string]struct {
		mode fs.FileMode
		acl  bool
		err  error
	}{
		"a list":                 {0o600, true, nil},
		"a list on an open file": {0o644, true, nil},
		"no list":                {0o600, false, nil},
		"not known":              {0o600, false, syscall.EIO},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.Chmod(config, c.mode); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			withListProbe(t, func(string, fs.FileInfo) (bool, error) { return c.acl, c.err })
			if got, err := cfg.FileCarriesAList(); got != c.acl || !errors.Is(err, c.err) {
				t.Errorf("the file carries a list: %v, %v; want %v, %v", got, err, c.acl, c.err)
			}
		})
	}
}

// TestAQueryPartAListMayOpenIsNamed: a query part with no "=" is a credential
// to the question of a list as it is to the mode's.
func TestAQueryPartAListMayOpenIsNamed(t *testing.T) {
	const plain = "https://127.0.0.1:4318/v1/logs"
	for query, want := range map[string]string{"?" + credentialSentinel: "export.endpoint", "?": "", "?&": "", "?key=": ""} {
		cfg, err := Load(writeDocument(t, strings.Replace(document, plain, "\""+plain+query+"\"", 1)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Export.Endpoint != plain+query {
			t.Fatalf("the endpoint read is %q, want %q", cfg.Export.Endpoint, plain+query)
		}
		withListProbe(t, func(string, fs.FileInfo) (bool, error) { return true, nil })
		if keys, err := cfg.CredentialsAListMayOpen(); strings.Join(keys, " ") != want || err != nil {
			t.Errorf("with the query %q the keys are %q, %v; want %q", query, keys, err, want)
		}
	}
}
