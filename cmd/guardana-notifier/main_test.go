package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/notice"
)

// self begins every line the program prints of its own.
const self = brand.Notifier + ": "

// The notice these tests hand over, spelled out; markers in its free values
// show whether an output repeats them.
const (
	heldID   = "ntc-a279c523cc6dfb79a0a58a2f962ba8e8"
	heldLine = `{"kind":"notifier/v1alpha1","notice_id":"` + heldID + `","source":"held",` +
		`"tenant_id":"tenant-1","project_id":"proj-1","approval_id":"WAITING",` +
		`"action_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",` +
		`"tool_name":"toolmarker","principal":"principalmarker","expires_at":"2026-12-09T10:00:00Z"}` + "\n"
	hookURL = "https://hooks.example.test/secretmarker"
)

// ran is what one run of the program came to.
type ran struct {
	code           int
	stdout, stderr string
}

func start(t *testing.T, stdin io.Reader, args ...string) ran {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(t.Context(), args, stdin, &stdout, &stderr)
	return ran{code, stdout.String(), stderr.String()}
}

// refusedAs holds r to exit 2, nothing on standard output and the one line
// want on standard error.
func (r ran) refusedAs(t *testing.T, name, want string) {
	t.Helper()
	if r.code != 2 || r.stdout != "" || r.stderr != want+"\n" {
		t.Errorf("%s: exit %d, stdout %q, stderr %q\nwant exit 2 and %q", name, r.code, r.stdout, r.stderr, want)
	}
}

// secretFile is a credential file as each program takes it.
func secretFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte(hookURL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// probe is a program whose send ends as told, and counts how often it ran.
func probe(accepted string, err error) (program, *int) {
	sent := new(int)
	return program{name: "probe", declare: func(*flag.FlagSet) prepareFunc {
		return func(common) (sendFunc, error) {
			return func(context.Context, notice.Notice) (string, error) {
				*sent++
				return accepted, err
			}, nil
		}
	}}, sent
}

func (p program) start(t *testing.T, stdin io.Reader, args ...string) ran {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := p.run(t.Context(), args, stdin, &stdout, &stderr)
	return ran{code, stdout.String(), stderr.String()}
}

// countingReader never ends and counts what was read of it.
type countingReader struct{ read int }

func (c *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	c.read += len(p)
	return len(p), nil
}

// TestInputOf32768BytesIsJudgedAnd32769IsRefusedUnread: the first is refused
// by the notice reader and the second by its length, though a notice stands
// at its start; an endless input is not read past the bound.
func TestInputOf32768BytesIsJudgedAnd32769IsRefusedUnread(t *testing.T) {
	const bound = self + "probe: standard input holds more than 32768 bytes, and one notice is shorter"
	p, sent := probe("", nil)
	padded := func(n int) io.Reader {
		return strings.NewReader(heldLine + strings.Repeat("x", n-len(heldLine)))
	}
	p.start(t, padded(32768)).refusedAs(t, "32768 bytes",
		self+"probe: standard input is not a notifier/v1alpha1 notice: not one canonical line")
	p.start(t, padded(32769)).refusedAs(t, "32769 bytes", bound)
	endless := &countingReader{}
	p.start(t, endless).refusedAs(t, "an endless input", bound)
	if endless.read > 32769 {
		t.Errorf("%d bytes of an endless input were read", endless.read)
	}
	if *sent != 0 {
		t.Errorf("a refused input was sent %d time(s)", *sent)
	}
}

// TestARefusedNoticeIsNotSentNorRepeated: each input is refused in fixed
// words that hold nothing of it, and nothing is sent.
func TestARefusedNoticeIsNotSentNorRepeated(t *testing.T) {
	const not = self + "probe: standard input is not a notifier/v1alpha1 notice: "
	for name, c := range map[string]struct{ in, why string }{
		"empty":                    {"", "not one canonical line"},
		"two notices":              {heldLine + heldLine, "not one canonical line"},
		"a value out of its shape": {strings.Replace(heldLine, `"principalmarker"`, `"principalmarker\u0007"`, 1), "refused over principal"},
		"a member of its own name": {strings.Replace(heldLine, `"principal":`, `"namemarker":"x","principal":`, 1), "it holds a member no notice has"},
		"another kind":             {strings.Replace(heldLine, "v1alpha1", "v1alpha2marker", 1), "refused over kind"},
		"no JSON":                  {"linemarker", "not one canonical line"},
	} {
		p, sent := probe("", nil)
		r := p.start(t, strings.NewReader(c.in))
		r.refusedAs(t, name, not+c.why)
		if strings.Contains(r.stderr, "marker") || *sent != 0 {
			t.Errorf("%s: stderr %q, sent %d time(s)", name, r.stderr, *sent)
		}
	}
	p, sent := probe("", nil)
	p.start(t, io.MultiReader(strings.NewReader(heldLine), failingReader{})).refusedAs(t, "an input that fails",
		self+"probe: standard input could not be read")
	if *sent != 0 {
		t.Error("a notice whose input failed was sent")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("readmarker") }

// TestTheExitStatusSaysWhatHappened: 0 only for a message the service took, 2
// for one that never left, and 1 for every other failure, each with one line.
func TestTheExitStatusSaysWhatHappened(t *testing.T) {
	for name, c := range map[string]struct {
		accepted string
		err      error
		want     ran
	}{
		"taken":        {"accepted by it: " + heldID, nil, ran{0, "accepted by it: " + heldID + "\n", ""}},
		"tried":        {"", errors.New("HTTP 500"), ran{1, "", self + "probe: HTTP 500\n"}},
		"nothing sent": {"", fmt.Errorf("%w: no route", errNothingSent), ran{2, "", self + "probe: nothing was sent: no route\n"}},
	} {
		p, sent := probe(c.accepted, c.err)
		if got := p.start(t, strings.NewReader(heldLine)); got != c.want || *sent != 1 {
			t.Errorf("%s: %+v, sent %d time(s)\nwant %+v, once", name, got, *sent, c.want)
		}
	}
}

// TestAMessageTakenExitsZeroThoughNobodyReadsTheOutput: any other status
// would have notify send the message again.
func TestAMessageTakenExitsZeroThoughNobodyReadsTheOutput(t *testing.T) {
	p, _ := probe("accepted", nil)
	if code := p.run(t.Context(), nil, strings.NewReader(heldLine), failingWriter{}, io.Discard); code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// TestAPrintedLineIsOneAndBounded: 1024 bytes are printed whole and one more
// is cut, on a character's boundary; a line break is quoted.
func TestAPrintedLineIsOneAndBounded(t *testing.T) {
	const head = self + "probe: "
	for name, c := range map[string]struct{ text, want string }{
		"1024 bytes":              {strings.Repeat("a", 1024-len(head)), head + strings.Repeat("a", 1024-len(head))},
		"1025 bytes":              {strings.Repeat("a", 1025-len(head)), head + strings.Repeat("a", 1021-len(head)) + "..."},
		"a cut inside a letter":   {strings.Repeat("a", 1020-len(head)) + "żżż", head + strings.Repeat("a", 1020-len(head)) + "..."},
		"a line break in the why": {"a\nb", `"` + head + `a\nb"`},
	} {
		p, _ := probe("", errors.New(c.text))
		if got := p.start(t, strings.NewReader(heldLine)); got.code != 1 || got.stderr != c.want+"\n" {
			t.Errorf("%s: exit %d, %d bytes %q", name, got.code, len(got.stderr), got.stderr)
		}
	}
}

// TestTheTimeLimitCoversTheWaitForTheNotice: an input nobody closes ends the
// program, and the limit reaches what sends.
func TestTheTimeLimitCoversTheWaitForTheNotice(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = w.Close(), r.Close() }()
	p, sent := probe("", nil)
	p.start(t, r, "--timeout", "50ms").refusedAs(t, "an input left open",
		self+"probe: standard input did not end before the program had to stop")
	if *sent != 0 {
		t.Error("a notice that never came was sent")
	}
	for _, c := range []struct {
		args []string
		want time.Duration
	}{{nil, 20 * time.Second}, {[]string{"--timeout", "5m"}, 5 * time.Minute}} {
		var left time.Duration
		p.declare = func(*flag.FlagSet) prepareFunc {
			return func(common) (sendFunc, error) {
				return func(ctx context.Context, _ notice.Notice) (string, error) {
					end, _ := ctx.Deadline()
					left = time.Until(end)
					return "", nil
				}, nil
			}
		}
		if got := p.start(t, strings.NewReader(heldLine), c.args...); got.code != 0 || left > c.want || left < c.want-15*time.Second {
			t.Errorf("%q: exit %d with %s left, want nearly %s", c.args, got.code, left, c.want)
		}
	}
}

// TestTheRootsReachWhatSends: --ca-file gives the pool, and without it the
// system's roots are kept.
func TestTheRootsReachWhatSends(t *testing.T) {
	var got *x509.CertPool
	p := program{name: "probe", declare: func(*flag.FlagSet) prepareFunc {
		return func(c common) (sendFunc, error) {
			got = c.roots
			return nil, errors.New("seen")
		}
	}}
	p.start(t, strings.NewReader(heldLine)).refusedAs(t, "no file", self+"probe: seen")
	if got != nil {
		t.Error("roots were given and no --ca-file was")
	}
	file, cert := caFile(t)
	p.start(t, strings.NewReader(heldLine), "--ca-file", file).refusedAs(t, "a file", self+"probe: seen")
	if got == nil {
		t.Fatal("--ca-file gave no roots")
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: got}); err != nil {
		t.Errorf("the certificate of --ca-file is no root: %v", err)
	}
}

// TestNoArgumentsPrintsTheVersionAndNeverSwallowsANotice: with nothing on
// standard input the version is printed. notify writes a notice to a pipe and
// reads exit 0 as its delivery, so there a missing program is refused.
func TestNoArgumentsPrintsTheVersionAndNeverSwallowsANotice(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	want := ran{0, brand.Notifier + " dev (" + brand.Name + ")\ndocs/status.md says what this build does and what it does not\n", ""}
	if got := start(t, null); got != want {
		t.Errorf("no arguments: %+v, want %+v", got, want)
	}
	if code := run(t.Context(), nil, null, failingWriter{}, io.Discard); code != 2 {
		t.Errorf("a version nobody can read: exit %d, want 2", code)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = w.Close(), r.Close() }()
	file, err := os.Open(secretFile(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	const refusal = self + "something is on standard input and no program is named: slack, teams or mail"
	start(t, r).refusedAs(t, "a pipe", refusal)
	start(t, file).refusedAs(t, "a file", refusal)
}

// TestHelpIsPrintedOnlyWhenAskedFor: the help goes to standard error with
// status 2, as the other binaries print theirs, and lists each program.
func TestHelpIsPrintedOnlyWhenAskedFor(t *testing.T) {
	for _, arg := range []string{"--help", "-h", "-help", "--version", "-version"} {
		got := start(t, strings.NewReader(heldLine), arg)
		if got.code != 2 || got.stdout != "" || !strings.HasPrefix(got.stderr, "usage:\n  "+brand.Notifier+" slack --url-file <file>") {
			t.Errorf("%s: %+v", arg, got)
		}
		for _, line := range []string{"  " + brand.Notifier + " teams --url-file <file> ", "  " + brand.Notifier + " mail --server <host:port> ", "\nslack\n", "\nteams\n", "\nmail\n"} {
			if !strings.Contains(got.stderr, line) {
				t.Errorf("%s: the help lacks %q", arg, line)
			}
		}
	}
	got := start(t, strings.NewReader(heldLine), "mail", "--server", "x", "-h")
	if got.code != 2 || !strings.HasPrefix(got.stderr, "Usage of "+brand.Notifier+" mail:\n") || !strings.Contains(got.stderr, "-username name") {
		t.Errorf("mail -h: %+v", got)
	}
	for _, arg := range []string{hookURL, "", "Slack", "--url-file", "help"} {
		start(t, strings.NewReader(heldLine), arg).refusedAs(t, arg,
			self+"the first argument is not slack, teams or mail; --help lists what each takes")
	}
}
