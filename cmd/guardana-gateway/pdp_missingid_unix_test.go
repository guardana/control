//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	"github.com/guardana/control/internal/brand"
)

// TestAnEnforcementAPIPlaneCountsItsAsks: a plane that serves the enforcement
// API reports the questions it asked, and the answers it read without a
// request identifier, where an MCP plane does.
func TestAnEnforcementAPIPlaneCountsItsAsks(t *testing.T) {
	dp := silentPDP(t, `{"decision":true}`)
	tr := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
	bundle := filepath.Join(tr.dir, "policy.bundle")
	writeBundle(t, bundle, strings.Replace(vetoDocument, "gateway-fixture", "enforce-fixture", 1))
	writeStatement(t, filepath.Join(tr.dir, "policy.statement"), bundle, time.Now().Truncate(time.Second))
	withConfig(t, tree{config: tr.config}, "\npdp:\n  identifier: "+dp.url+"\n  allow_plaintext: true\n  timeout: 5s\n"+missingIDOn)
	p := servedEnforcer(t, tr)
	if _, body := operate(t, p, tr.openRun(t), enforce.PathAdmit, admitBody(enforceRead, `{"id":"1"}`, 0)); !strings.Contains(body, "OUTCOME_EXECUTE") {
		t.Fatalf("a read the decision point allows answered %s", body)
	}
	_, body := ask(t, p, "/healthz")
	pipeline, _ := body["pipeline"].(map[string]any)
	asks, ok := pipeline["asks"].(map[string]any)
	if !ok || asks["made"] != float64(1) || asks["allowed"] != float64(1) || asks["without_request_id"] != float64(1) {
		t.Errorf("pipeline.asks is %v, want one question made, allowed and read without an identifier", pipeline["asks"])
	}
}

// TestDevNamesAMissingRequestIDAsARisk: a plane dev starts with the key on
// says so in dev's own output, once, and one with the key off says nothing.
func TestDevNamesAMissingRequestIDAsARisk(t *testing.T) {
	t.Parallel()
	_, controlBin := builtBinaries(t)
	control, err := findSibling(context.Background(), brand.CLI, controlBin, childWait)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, extra string
		want        int
	}{{"on", missingIDOn, 1}, {"off", "", 0}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := writeDemo(t, newLiveUpstream(t).url, "5ms", "pdp:\n  identifier: http://127.0.0.1:1\n  allow_plaintext: true\n"+c.extra)
			in := devInputs{config: d.config, document: []byte(silentVetoDocument), control: control}
			var log syncBuffer
			dp, err := startDevPlane(context.Background(), in, filepath.Join(t.TempDir(), "state"), &log)
			if err != nil {
				t.Fatalf("startDevPlane: %v\n%s", err, log.String())
			}
			if _, err := dp.halt(); err != nil {
				t.Fatalf("halt: %v", err)
			}
			if n := strings.Count(log.String(), brand.Gateway+": dev: "+missingIDRisk); n != c.want {
				t.Errorf("dev names the risk %d time(s), want %d:\n%s", n, c.want, log.String())
			}
		})
	}
}

// warnedOf is every configuration warning in out, a command's output, in
// order: the text after prefix of each line that begins with it.
func warnedOf(out, prefix string) []string {
	texts := []string{}
	for _, line := range strings.Split(out, "\n") {
		if text, ok := strings.CutPrefix(line, prefix+"warning: "); ok {
			texts = append(texts, text)
		}
	}
	return texts
}

// devWarned is what dev warns of over in.
func devWarned(t *testing.T, in devInputs) []string {
	t.Helper()
	return warnedOf(devSaid(t, in), brand.Gateway+": dev: ")
}

// devSaid starts and halts a dev plane over in and returns what it printed.
func devSaid(t *testing.T, in devInputs) string {
	t.Helper()
	_, controlBin := builtBinaries(t)
	var err error
	if in.control, err = findSibling(context.Background(), brand.CLI, controlBin, childWait); err != nil {
		t.Fatal(err)
	}
	var log syncBuffer
	d, err := startDevPlane(context.Background(), in, filepath.Join(t.TempDir(), "state"), &log)
	if err != nil {
		t.Fatalf("startDevPlane: %v\n%s", err, log.String())
	}
	if _, err := d.halt(); err != nil {
		t.Fatalf("halt: %v", err)
	}
	return log.String()
}

// warned is a configuration that draws the warning of key: the lines under
// policy, under export and at the end of the file, whether others may read the
// file, whether the export goes bare of a credential, and whether an access
// control list lets others write the file, for which only a system that is asked
// for one is warned. set is a text of the file run and doctor read and what
// stands there instead, and query what a demo's upstream carries. want is what
// run and doctor say, and dev what dev says, with %s for the file.
type warned struct {
	key, policy, export, block, query string
	set                               [2]string
	readable, bare, listed            bool
	want, dev                         []string
}

// forgedAnswer and unboundAnswer are the two risks of a decision point, and
// openRead the one of a read, in the words of every command that names them.
const (
	forgedAnswer = "pdp.allow_plaintext is true: an http decision point is asked in the clear on its loopback address, " +
		"so whoever answers at that address, or sits on the path to it, can forge an answer"
	unboundAnswer = "pdp.allow_missing_request_id is true: an answer that returns no X-Request-ID is read, " +
		"so only the connection each question opens for itself ties an answer to its question"
	openRead = "policy.fail_open_read is true: outside LOCKDOWN, a read the rules would allow runs while the policy is unavailable"
)

// readableFile is the risk of key in a file its group or others may read,
// where the file's mode answers it.
func readableFile(key string) string {
	return key + " is set in %s, which its group or others may read (mode 0644), so they may read any credential it holds; " +
		"give the file mode 0600 and the plane's account as its owner"
}

// everyWarning draws each warning a plane gives of its configuration, after
// one configuration that draws none.
var everyWarning = []warned{
	{key: ""},
	{key: "export.headers.", export: "  headers:\n    X-Scope: orders\n", readable: true, want: []string{
		"export.headers.X-Scope is set in %s, which its group or others may read (mode 0644), so they may read the credential; " +
			"put the collector's credential in export.authorization_file, a file of mode 0600 that the plane's account owns"},
		dev: []string{readableFile("export.headers.X-Scope")}},
	{key: "pdp.headers.", block: "pdp:\n  identifier: https://127.0.0.1:1\n  headers:\n    Authorization: Bearer " + fileCredential + "\n", readable: true,
		want: []string{readableFile("pdp.headers.Authorization")}, dev: []string{readableFile("pdp.headers.Authorization")}},
	{key: "pdp.proxy", block: "pdp:\n  identifier: https://127.0.0.1:1\n  proxy: http://plane:" + fileCredential + "@127.0.0.1:2\n", readable: true,
		want: []string{readableFile("pdp.proxy")}, dev: []string{readableFile("pdp.proxy")}},
	{key: "export.headers.Authorization", bare: true, want: []string{
		"export: no value in export.headers.Authorization and no export.authorization_file, so the export carries no credential and the collector may refuse it"}},
	{key: "policy.fail_open_read", policy: "  fail_open_read: true\n", dev: []string{openRead}},
	{key: "pdp.allow_plaintext", block: "pdp:\n  identifier: http://127.0.0.1:1\n  allow_plaintext: true\n",
		want: []string{forgedAnswer}, dev: []string{forgedAnswer}},
	{key: "pdp.allow_missing_request_id", block: "pdp:\n  identifier: https://127.0.0.1:1\n  allow_missing_request_id: true\n",
		want: []string{unboundAnswer}, dev: []string{unboundAnswer}},
	{key: "export.endpoint", readable: true, set: [2]string{"https://127.0.0.1:4318", "https://plane:" + fileCredential + "@127.0.0.1:4318"},
		want: []string{readableFile("export.endpoint")}},
	{key: "upstreams.", readable: true, set: [2]string{"http://127.0.0.1:1/mcp", "http://127.0.0.1:1/mcp?key=" + fileCredential}, query: "?key=" + fileCredential,
		want: []string{readableFile("upstreams.0.endpoint")}, dev: []string{readableFile("upstreams.0.endpoint")}},
	{key: "the configuration file", listed: true, want: []string{listedFile}},
	{key: "listener.address", set: [2]string{loopbackListener, "  address: 0.0.0.0:8080\n"}, want: []string{anyoneCalls}},
	{key: "upstreams.N.endpoint", set: [2]string{"http://127.0.0.1:1/mcp", "http://0.0.0.0:1/mcp"}, want: []string{clearUpstream("upstreams.0.endpoint")}},
}

// tree is a plane's configuration that draws the warning, for run and doctor.
func (c warned) tree(t *testing.T) tree {
	t.Helper()
	tr := newTree(t)
	if c.block != "" {
		writeBundle(t, filepath.Join(tr.dir, "policy.bundle"), vetoDocument)
		tr.confirm(t)
		setEnv(t, "mode", "ENFORCE")
		withConfig(t, tr, "\n"+c.block)
	}
	if !c.bare {
		setEnv(t, "export.headers.Authorization", "Bearer "+fileCredential)
	}
	if c.export != "" {
		exportLines(t, tr, c.export)
	}
	rewrite(t, tr.config, "\npolicy:\n", "\npolicy:\n"+c.policy)
	rewrite(t, tr.config, c.set[0], c.set[1])
	c.open(t, tr.config)
	return tr
}

// demo is a demo's configuration that takes the same setting, for dev.
func (c warned) demo(t *testing.T) devInputs {
	t.Helper()
	in := devInputs{document: []byte(liveDocument)}
	if c.block != "" {
		in.document = []byte(silentVetoDocument)
	}
	in.config = writeDemo(t, newLiveUpstream(t).url+c.query, "5ms", c.block).config
	rewrite(t, in.config, "export:\n", "export:\n"+c.export)
	rewrite(t, in.config, "\npolicy:\n", "\npolicy:\n"+c.policy)
	c.open(t, in.config)
	return in
}

// open lets others read the configuration at path, or write it through a list,
// where c asks for it.
func (c warned) open(t *testing.T, path string) {
	t.Helper()
	if c.listed && runtime.GOOS == "darwin" {
		if out, err := exec.Command("chmod", "+a", "everyone allow write,append", path).CombinedOutput(); err != nil { //nolint:gosec // G204: the test's own file
			t.Fatalf("chmod +a: %v: %s", err, out)
		}
	}
	if !c.readable {
		return
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: the mode a plane must warn of
		t.Fatal(err)
	}
}

// expect requires that command, over the configuration at path, warned of
// want and nothing else.
func (c warned) expect(t *testing.T, command, path string, got, want []string) {
	t.Helper()
	said := []string{}
	for _, line := range want {
		said = append(said, strings.Replace(line, "%s", path, 1))
	}
	if !slices.Equal(got, said) {
		t.Errorf("%s warns %q, want %q", command, got, said)
	}
}

// TestRunDevAndDoctorGiveTheSameWarnings: each warning of the list is given once,
// and with it no other, by run and doctor in the same words, and by dev in them
// too, but for its answer to a risk where a demo may not set theirs. A read
// that runs without the policy is dev's to warn of, since the other two print
// it elsewhere, and an export with no credential theirs, since dev sets it. An
// address off loopback and a credential in export.endpoint are theirs too,
// since dev refuses the one and owns the other, and so is a list on the file,
// which is the one a plane serves from. Off macOS no list is made, and that
// configuration draws nothing.
func TestRunDevAndDoctorGiveTheSameWarnings(t *testing.T) {
	for _, w := range configWarnings {
		if !slices.ContainsFunc(everyWarning, func(c warned) bool { return c.key == w.key }) {
			t.Errorf("no configuration here draws the warning of %s, so nothing shows a command print it", w.key)
		}
	}
	for _, c := range everyWarning {
		t.Run("warned of "+c.key, func(t *testing.T) {
			if c.listed && runtime.GOOS != "darwin" {
				c.want = nil
			}
			tr, in := c.tree(t), c.demo(t)
			run := refusedAsConfigured(t, tr)
			c.expect(t, "run", tr.config, warnedOf(run, runWarns), c.want)
			var stdout, stderr bytes.Buffer
			doctor(context.Background(), tr.config, &stdout, &stderr)
			c.expect(t, "doctor", tr.config, warnedOf(stdout.String(), doctorWarns), c.want)
			c.expect(t, "dev", in.config, devWarned(t, in), c.dev)
			if strings.Contains(run+stdout.String()+stderr.String(), fileCredential) {
				t.Errorf("a command printed the credential:\n%s%s%s", run, stdout.String(), stderr.String())
			}
		})
	}
}

// follow does to the configuration at path what warnings, one command's, tell
// its operator to do.
func (c warned) follow(t *testing.T, warnings []string, path string) {
	t.Helper()
	advice := strings.Join(warnings, "\n")
	switch {
	case strings.Contains(advice, "put the collector's credential in export.authorization_file, a file of mode 0600"):
		rewrite(t, path, c.export, "  authorization_file: collector.credential\n")
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), "collector.credential"), []byte("Bearer "+fileCredential+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	case strings.Contains(advice, "give the file mode 0600"):
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("no advice to follow in %q", warnings)
	}
}

// TestAWarningsAdviceIsOneItsCommandAccepts: what run and dev tell an operator
// to do about a file others may read, done, is taken by the command that said
// it and answers the warning. doctor speaks as run does, and attempts run as
// dev.
func TestAWarningsAdviceIsOneItsCommandAccepts(t *testing.T) {
	for _, c := range everyWarning {
		if !c.readable {
			continue
		}
		t.Run("run/"+c.key, func(t *testing.T) {
			tr := c.tree(t)
			c.follow(t, warnedOf(runRefused(t, tr), runWarns), tr.config)
			clearProductEnvironment(t)
			if c.block != "" {
				setEnv(t, "mode", "ENFORCE")
			}
			if c.export == "" {
				setEnv(t, "export.headers.Authorization", "Bearer "+fileCredential)
			}
			run := runRefused(t, tr)
			if got := warnedOf(run, runWarns); len(got) != 0 || strings.Contains(run, "authorization_file") {
				t.Errorf("run over the file as it advised says:\n%s", run)
			}
		})
		if len(c.dev) == 0 {
			continue
		}
		t.Run("dev/"+c.key, func(t *testing.T) {
			in := c.demo(t)
			c.follow(t, devWarned(t, in), in.config)
			if got := devWarned(t, in); len(got) != 0 {
				t.Errorf("dev over the file as it advised warns %q", got)
			}
		})
	}
}

// strange is a file name that breaks a line, forges a warning after the break
// and turns a terminal's text red. A manifest's path holds no colon, so
// neither does it.
const strange = "a\n" + brand.Gateway + " run warning forged\x1b[31m.yaml"

// quotedOnce requires that out, a command's output, names the header of the
// readable file at path in one line, the whole of it quoted, and that the name
// started no line and sent the terminal no escape.
func quotedOnce(t *testing.T, command, out, prefix, path string) {
	t.Helper()
	quoted := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, brand.Gateway+" run warning forged") {
			t.Errorf("%s let the file's name start a line: %q", command, line)
		}
		text, err := strconv.Unquote(line)
		if err == nil && strings.HasPrefix(text, prefix+"warning: export.headers.X-Scope is set in "+path+", which") {
			quoted++
		}
	}
	if quoted != 1 || strings.Contains(out, "\x1b") {
		t.Errorf("%s prints the warning as a quoted line %d time(s), want once and no escape sequence:\n%q", command, quoted, out)
	}
}

// TestAStrangeFileNameStaysOnTheWarningsLine: a configuration file whose name
// holds a line break, the text of another warning and an escape sequence is
// named in one quoted line by run, doctor, dev and attempts run.
func TestAStrangeFileNameStaysOnTheWarningsLine(t *testing.T) {
	c := warned{export: "  headers:\n    X-Scope: orders\n", readable: true}
	renamed := func(t *testing.T, path string) string {
		t.Helper()
		to := filepath.Join(filepath.Dir(path), strange)
		if err := os.Rename(path, to); err != nil {
			t.Fatal(err)
		}
		return to
	}
	tr := c.tree(t)
	tr.config = renamed(t, tr.config)
	quotedOnce(t, "run", runRefused(t, tr), runWarns, tr.config)
	var stdout, stderr bytes.Buffer
	doctor(context.Background(), tr.config, &stdout, &stderr)
	quotedOnce(t, "doctor", stdout.String()+stderr.String(), doctorWarns, tr.config)

	in := c.demo(t)
	in.config = renamed(t, in.config)
	quotedOnce(t, "dev", devSaid(t, in), brand.Gateway+": dev: ", in.config)

	clearProductEnvironment(t)
	demo := filepath.Join(demoDir(t), demoCopy(t, strange, ""))
	rewrite(t, demo, "export:\n", "export:\n"+c.export)
	c.open(t, demo)
	name, err := json.Marshal(strange)
	if err != nil {
		t.Fatal(err)
	}
	manifest := writeManifest(t, "strange.json", warningManifest(strings.Trim(string(name), `"`), "none"))
	run := runAttemptsCommand(t, 5*time.Minute, manifest, filepath.Join(t.TempDir(), "absent", "report.jsonl"), filepath.Join(t.TempDir(), "state"))
	for _, plane := range []string{"enforce", "observe"} {
		quotedOnce(t, "attempts run", run.stderr, brand.Gateway+": attempts: plane "+plane+": ", demo)
	}
}

// TestDevDoesNotWarnOfItsOwnDecisionPoint: a silent decision point is one dev
// binds and asks in the clear itself, so its plaintext is not the operator's
// risk to be told of.
func TestDevDoesNotWarnOfItsOwnDecisionPoint(t *testing.T) {
	t.Parallel()
	d := vetoDemo(t)
	if got := devWarned(t, devInputs{config: d.config, document: []byte(silentVetoDocument), silent: true}); len(got) != 0 {
		t.Errorf("dev warns %q of a decision point it bound itself", got)
	}
}
