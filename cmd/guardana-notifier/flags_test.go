package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// caFile is a PEM file of one self-signed authority, and that authority.
func caFile(t *testing.T) (string, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return written(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), 0o600), cert
}

func written(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pathmarker")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// mailArgs is a full command line for mail, with more after it.
func mailArgs(more ...string) []string {
	return append([]string{"mail", "--server", "mail.example.test:587", "--from", "a@example.test", "--to", "b@example.test"}, more...)
}

// TestAFlagRefusalNeverRepeatsAnArgument: every refusal of a command line
// exits 2 with the one line spelled here, though a URL or a password stands
// where it does not belong.
func TestAFlagRefusalNeverRepeatsAnArgument(t *testing.T) {
	url := written(t, hookURL, 0o600)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a flag of another program":      {[]string{"slack", "--url-file", url, "--server", hookURL}, "slack: --server is a flag of mail, not of slack"},
		"the same the other way":         {mailArgs("--tls", "starttls", "--url-file="+url), "mail: --url-file is a flag of slack, not of mail"},
		"teams and mail's login":         {[]string{"teams", "--password-file", url}, "teams: --password-file is a flag of mail, not of teams"},
		"an unknown flag":                {[]string{"slack", "--url-file", url, "--" + hookURL}, "slack: argument 3 is no flag slack takes; -h lists them"},
		"a URL given to --url":           {[]string{"teams", "--url=" + hookURL}, "teams: argument 1 is no flag teams takes; -h lists them"},
		"a bare argument":                {[]string{"slack", "--url-file", url, hookURL}, "slack: argument 3 is not a flag, and slack takes flags alone"},
		"an argument after --":           {[]string{"slack", "--url-file", url, "--", hookURL}, "slack: argument 3 is no flag slack takes; -h lists them"},
		"three dashes":                   {[]string{"slack", "---" + hookURL}, "slack: argument 1 is no flag slack takes; -h lists them"},
		"three dashes after a value":     {[]string{"slack", "--url-file", "server", "---" + hookURL}, "slack: argument 3 is no flag slack takes; -h lists them"},
		"no value":                       {[]string{"slack", "--url-file"}, "slack: --url-file takes a value"},
		"an empty value":                 {[]string{"slack", "--url-file", ""}, "slack: --url-file is empty"},
		"a flag twice":                   {[]string{"slack", "--url-file", url, "--url-file", hookURL}, "slack: --url-file is given once"},
		"no --url-file":                  {[]string{"slack"}, "slack: --url-file is required"},
		"no --url-file for teams":        {[]string{"teams"}, "teams: --url-file is required"},
		"no --from":                      {[]string{"mail", "--server", "s:25", "--to", "b@example.test", "--tls", "none"}, "mail: --from is required"},
		"no --to":                        {[]string{"mail", "--server", "s:25", "--from", "a@example.test", "--tls", "none"}, "mail: --to is required"},
		"no --server":                    {[]string{"mail", "--from", "a@example.test", "--to", "b@example.test", "--tls", "none"}, "mail: --server is required"},
		"no --tls, which has no default": {mailArgs(), "mail: --tls is required"},
		"another --tls":                  {mailArgs("--tls", hookURL), "mail: --tls is starttls, implicit or none"},
		"a user and no password":         {mailArgs("--tls", "starttls", "--username", "u"), "mail: --username and --password-file go together"},
		"a password and no user":         {mailArgs("--tls", "starttls", "--password-file", url), "mail: --username and --password-file go together"},
		"a login in clear": {mailArgs("--tls", "none", "--username", "u", "--password-file", url),
			"mail: --tls none sends in clear, so it takes no --username, to a loopback address too"},
	} {
		start(t, strings.NewReader(heldLine), c.args...).refusedAs(t, name, self+c.want)
	}
}

// TestAMessageGoesToTenAddressesAtMost: the tenth --to is taken and the
// eleventh refused.
func TestAMessageGoesToTenAddressesAtMost(t *testing.T) {
	flags := mailProgram.flagSet(nil)
	mailProgram.declare(flags)
	args := mailArgs("--tls", "none")[1:]
	for range 9 {
		args = append(args, "--to", "c@example.test")
	}
	if err := parse("mail", flags, args); err != nil {
		t.Errorf("ten recipients: %v", err)
	}
	start(t, strings.NewReader(heldLine), append(append([]string{"mail"}, args...), "--to", hookURL)...).refusedAs(t, "eleven recipients",
		self+"mail: --to is given at most 10 times")
}

// TestTheTimeLimitIsAboveZeroAndAtMostFiveMinutes for every program.
func TestTheTimeLimitIsAboveZeroAndAtMostFiveMinutes(t *testing.T) {
	for _, p := range programs {
		for _, value := range []string{"0", "0s", "-1ns", "5m0.000000001s", "300001ms", "1h", "20", "soon", hookURL} {
			start(t, strings.NewReader(heldLine), p.name, "--timeout", value).refusedAs(t, p.name+" "+value,
				self+p.name+": --timeout is a duration above 0 and at most 5m0s, such as 20s")
		}
	}
	for _, value := range []string{"1ns", "300s", "5m"} {
		if why := checkTimeout(value); why != nil {
			t.Errorf("--timeout %s: %v", value, why)
		}
	}
}

// TestACredentialFileIsRefusedWithoutItsPathOrContent: the path may be the
// credential itself, given where its file belongs.
func TestACredentialFileIsRefusedWithoutItsPathOrContent(t *testing.T) {
	link := filepath.Join(t.TempDir(), "linkmarker")
	if err := os.Symlink(written(t, hookURL, 0o600), link); err != nil {
		t.Fatal(err)
	}
	const wants = " has to name a regular file of this account, not a link, that the group and others cannot reach, not empty and at most 4096 bytes"
	for name, c := range map[string]struct{ path, why string }{
		"the URL as the path": {hookURL, " (no such file or directory)"},
		"a link":              {link, ""},
		"a readable file":     {written(t, hookURL, 0o640), " (the mode gives access the caller forbids)"},
		"a directory":         {t.TempDir(), " (not a regular file)"},
		"an empty file":       {written(t, "\n", 0o600), ""},
		"4097 bytes":          {written(t, strings.Repeat("s", 4097), 0o600), " (over the size bound)"},
	} {
		for flagName, args := range map[string][]string{
			"slack: --url-file":     {"slack", "--url-file", c.path},
			"teams: --url-file":     {"teams", "--url-file", c.path},
			"mail: --password-file": mailArgs("--tls", "implicit", "--username", "u", "--password-file", c.path),
		} {
			start(t, strings.NewReader(heldLine), args...).refusedAs(t, name, self+flagName+wants+c.why)
		}
	}
	whole := written(t, strings.Repeat("s", 4096), 0o600)
	if raw, err := credential(&option{name: "x", values: []string{whole}}); err != nil || len(raw) != 4096 {
		t.Errorf("4096 bytes: %d read, %v", len(raw), err)
	}
}

// TestACAFileHoldsCertificatesAlone: a block that is skipped would show only
// as a failed handshake.
func TestACAFileHoldsCertificatesAlone(t *testing.T) {
	good, _ := caFile(t)
	raw, err := os.ReadFile(good) //nolint:gosec // G304: the file written above
	if err != nil {
		t.Fatal(err)
	}
	cert := string(raw)
	url := secretFile(t)
	const wants = " has to name a regular file that the group and others cannot write, of at most 1048576 bytes"
	const notDecoded = " holds no certificate in PEM, or one that does not decode"
	for name, c := range map[string]struct{ path, why string }{
		"no such file":           {hookURL, wants + " (no such file or directory)"},
		"over the bound":         {written(t, cert+strings.Repeat("\n", 1<<20+1-len(cert)), 0o600), wants + " (over the size bound)"},
		"no certificate":         {written(t, "contentmarker", 0o644), notDecoded},
		"another block":          {written(t, cert+strings.ReplaceAll(cert, "CERTIFICATE", "OTHER"), 0o644), " holds a PEM block, number 2, that is not a certificate"},
		"a block cut short":      {written(t, cert+cert[:len(cert)/2], 0o644), notDecoded},
		"a certificate of bytes": {written(t, "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n", 0o644), " holds a PEM block, number 1, that is not a certificate"},
	} {
		start(t, strings.NewReader(heldLine), "slack", "--url-file", url, "--ca-file", c.path).refusedAs(t, name, self+"slack: --ca-file"+c.why)
	}
	atBound := "# a comment\n" + cert + cert
	atBound += strings.Repeat("\n", 1<<20-len(atBound))
	path := written(t, atBound, 0o644)
	if c, err := (commonFlags{caFile: &option{name: "ca-file", values: []string{path}}}).read(); err != nil || c.roots == nil {
		t.Errorf("two certificates in 1048576 bytes: %v", err)
	}
}

// TestACAFileOthersMayWriteIsRefusedBeforeAPost: whoever may write the file
// says which servers are trusted. A link is followed, as a system's own
// bundle is one, and the file it leads to is judged.
func TestACAFileOthersMayWriteIsRefusedBeforeAPost(t *testing.T) {
	authority, _ := caFile(t)
	raw, err := os.ReadFile(authority) //nolint:gosec // G304: the file written above
	if err != nil {
		t.Fatal(err)
	}
	for mode, refused := range map[os.FileMode]bool{0o666: true, 0o620: true, 0o602: true, 0o644: false, 0o755: false} {
		file := written(t, string(raw), mode)
		link := filepath.Join(t.TempDir(), "linkmarker")
		if err := os.Symlink(file, link); err != nil {
			t.Fatal(err)
		}
		for name, path := range map[string]string{"a file": file, "a link to a file": link} {
			hook := newSlackHook(t, slackSays(http.StatusOK, "ok"))
			got := start(t, strings.NewReader(heldLine), "slack", "--url-file", written(t, hook.URL+slackPath, 0o600), "--ca-file", path)
			want, posts := ran{0, "accepted by Slack: " + heldID + "\n", ""}, int64(1)
			if refused {
				want, posts = ran{2, "", self + "slack: --ca-file has to name a regular file that the group and others cannot write, " +
					"of at most 1048576 bytes (the mode gives access the caller forbids)\n"}, 0
			}
			if got != want || hook.messages.Load() != posts {
				t.Errorf("%s of mode %o: %+v, %d post(s)\nwant %+v and %d", name, mode, got, hook.messages.Load(), want, posts)
			}
		}
	}
}

// TestEveryFlagShowsInItsForm: the usage line of a program names each flag it
// parses, and no other.
func TestEveryFlagShowsInItsForm(t *testing.T) {
	for _, p := range programs {
		var declared, shown []string
		flags := p.flagSet(nil)
		declareCommon(flags)
		p.declare(flags)
		flags.VisitAll(func(f *flag.Flag) { declared = append(declared, "--"+f.Name) })
		for _, word := range strings.FieldsFunc(p.form+" "+commonForm, func(r rune) bool { return strings.ContainsRune(" \n[]", r) }) {
			if strings.HasPrefix(word, "--") {
				shown = append(shown, word)
			}
		}
		slices.Sort(shown)
		if len(declared) < 3 || !slices.Equal(declared, shown) {
			t.Errorf("%s parses %q and its form names %q", p.name, declared, shown)
		}
	}
}
