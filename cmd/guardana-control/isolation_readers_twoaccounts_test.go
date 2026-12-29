//go:build twoaccounts && unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/console"
)

// isoReader is a command that reads a log of another account: log is the
// directory that account keeps it in, args the command, and says what it
// prints of the log it read.
type isoReader struct {
	log  string
	args []string
	says []string
}

// isoObserved is a supervise of a run that conforms at the plane, reading an
// observation log, closed and handed to owner, whose sealed segment holds a
// call of search_docs, then one of tool, then the report of their import.
// Everything else it reads and writes is reader's.
func isoObserved(t *testing.T, owner, reader account, tool string) isoReader {
	t.Helper()
	tr := newSupTree(t)
	writeFixture(t, tr.procedure, supProcedure02)
	descriptor, imported := tr.source(t)
	end := supBase.Add(5 * time.Second)
	tr.importSpans(t, descriptor, imported, spansLine(toolSpan("00f067aa0ba90001", "search_docs", tr.run, 1, end),
		toolSpan("00f067aa0ba90002", tool, tr.run, 1, end)), 0, 0)
	sealFirstWrite(t, imported)
	x := tr.export(t, tr.run, supBase, conformingCalls()...)
	tr.closeRun(t, tr.run)

	log := filepath.Join(isoTop(t), "log")
	noErr(t, os.Rename(imported, log))
	giveTree(t, log, owner)
	openToEveryAccount(t, filepath.Dir(tr.dir))
	giveTree(t, tr.dir, reader)
	return isoReader{log: log, args: tr.args("--evidence", x, "--source", descriptor, "--log", log),
		says: []string{"rule STEP_OUTSIDE_PROCEDURE checked"}}
}

// isoTop is a directory root owns and every account may search.
func isoTop(t *testing.T) string {
	t.Helper()
	top := t.TempDir()
	openToEveryAccount(t, top)
	return top
}

// isoGroupReads lets the group of dir's owner read dir and what it holds, as
// the owner of a log would.
func isoGroupReads(t *testing.T, dir string) {
	t.Helper()
	noErr(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0o750) //nolint:gosec // G302: a directory its group reads, in the test's own
		}
		return os.Chmod(path, 0o640) //nolint:gosec // G302: as its directory
	}))
}

// isoReaders makes each log and the command that reads it, keyed by the
// command.
var isoReaders = map[string]func(t *testing.T, owner, reader account) isoReader{
	"supervise": func(t *testing.T, owner, reader account) isoReader {
		return isoObserved(t, owner, reader, "search_docs")
	},
	// One export is of one segment, the first of which holds the first finding.
	"findings export": func(t *testing.T, owner, _ account) isoReader {
		log := ownerDir(t, filepath.Join(isoTop(t), "findings"))
		sealedFindings(t, log, finding(1, reviewRun, denial, suspectedVerdict), finding(2, reviewRun, outside, suspectedVerdict))
		giveTree(t, log, owner)
		return isoReader{log: log, args: []string{"findings", "export", "--findings", log}, says: []string{fid(1)}}
	},
}

// TestIsolationALogIsReadByTheAccountsItsOwnerLetsIn: at the modes its
// writer leaves, no other account reads an observation or a findings log, one
// in the owner's group included. Once the owner lets the group read it, an
// account in the group reads it and one outside it still nothing: a reader
// judges neither the owner nor the mode, the limit
// docs/concepts/threat-model.md states under "Another local account".
func TestIsolationALogIsReadByTheAccountsItsOwnerLetsIn(t *testing.T) {
	owner, third := twoAccounts(t)
	grouped := third
	grouped.groups = []uint32{owner.gid}
	for name, build := range isoReaders {
		t.Run(name, func(t *testing.T) {
			r := build(t, owner, third)
			refused := func(what string, a account) {
				t.Helper()
				o := isoRun(t, a, "cli", r.args, isoRefused)
				isoWant(t, what, o, isoRefused)
				isoKernelRefused(t, what, o, r.log)
			}
			refused("a third account", third)
			refused("a third account in the owner's group", grouped)

			isoGroupReads(t, r.log)
			before := isoEntries(t, r.log)
			isoWant(t, "a reader in the group", isoRun(t, grouped, "cli", r.args, isoRefused), isoAccepted, r.says...)
			refused("a third account outside the group", third)
			if after := isoEntries(t, r.log); after != before {
				t.Errorf("reading changed the log:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// TestIsolationAReaderTakesAnObservationItsOwnerChanged: the owner of an
// observation log names another tool, as long, in a middle line of a sealed
// segment. The manifest holds the segment's counts and the digests of its
// first and last line, which still match, so supervise in its group reads the
// call that was outside the procedure as one inside it: the limit
// docs/concepts/threat-model.md states under "Another local account".
func TestIsolationAReaderTakesAnObservationItsOwnerChanged(t *testing.T) {
	owner, third := twoAccounts(t)
	third.groups = []uint32{owner.gid}
	const outsideCall, allowedCall = "drop_tables", "search_docs"
	r := isoObserved(t, owner, third, outsideCall)
	isoGroupReads(t, r.log)
	stdout, stderr, code := third.as(t, "cli", r.args)
	if code != exitFail || !strings.Contains(stdout, "finding ") || !strings.Contains(stdout, "STEP_OUTSIDE_PROCEDURE") || stderr != "" {
		t.Fatalf("the log as its owner imported it: exit %d, %q %q; want %d and the finding", code, stdout, stderr, exitFail)
	}

	isoRetool(t, filepath.Join(r.log, "segment-00000001.jsonl"), outsideCall, allowedCall)
	// The findings of the first read are in its own log.
	args := slices.Clone(r.args)
	again := slices.Index(args, "--findings") + 1
	args[again] = ownerDir(t, args[again]+"-again")
	giveTree(t, args[again], third)
	stdout, stderr, code = third.as(t, "cli", args)
	if code != exitOK || strings.Contains(stdout, "finding ") || !strings.Contains(stdout, r.says[0]) || stderr != "" {
		t.Errorf("the log as its owner changed it: exit %d, %q %q; want %d, no finding and the rule checked", code, stdout, stderr, exitOK)
	}
}

// isoRetool names the tool to in place of from, as long, in the sealed
// segment at path, whose second line of three alone names it.
func isoRetool(t *testing.T, path, from, to string) {
	t.Helper()
	raw := fileBytesOf(t, path)
	lines := bytes.SplitAfter(raw, []byte("\n"))
	old := []byte(`"` + from + `"`)
	if len(from) != len(to) || len(lines) != 4 || bytes.Count(raw, old) != 1 || !bytes.Contains(lines[1], old) {
		t.Fatalf("%s is not named once, in the second of three lines:\n%s", from, raw)
	}
	noErr(t, os.WriteFile(path, bytes.Replace(raw, old, []byte(`"`+to+`"`), 1), 0o600))
}

// isoPage is one request to a console page, as its script makes it: a GET,
// or a POST of Body, with Token when it is given.
type isoPage struct {
	Base, Path, Token, Body string
}

// isoPageAs makes the request as this account and prints the status and the
// body.
func isoPageAs(t *testing.T, raw []byte) int {
	var q isoPage
	noErr(t, json.Unmarshal(raw, &q))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	method := http.MethodGet
	if q.Body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, q.Base+q.Path, strings.NewReader(q.Body))
	noErr(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", q.Base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if q.Token != "" {
		req.Header.Set(console.TokenHeader, q.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	noErr(t, err)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	noErr(t, err)
	noErr(t, resp.Body.Close())
	return tellParent(fmt.Sprintf("%d %s", resp.StatusCode, body))
}

// TestIsolationAConsolePageAnswersNoAccountWithoutItsSession: a third account
// reaches an operator's page on its TCP address and is answered 401, whether it
// carries no token or the printed one the operator traded already, for the
// state, a second trade and an answer alike. The held call stays pending.
// The same answer from the same account under the session is taken, so the
// token alone refused it.
func TestIsolationAConsolePageAnswersNoAccountWithoutItsSession(t *testing.T) {
	_, third := twoAccounts(t)
	dir, plane := newStore(t)
	hold(t, plane, "HELD1", clockNow().Add(15*time.Minute))
	p := startPage(t.Context(), t, "--approvals", dir, "--approver-id", "page-approver")
	answer := answerBody(t, "HELD1", "")
	ask := func(path, token, body string) string {
		t.Helper()
		stdout, stderr, code := third.as(t, "iso-page", isoPage{Base: p.base, Path: path, Token: token, Body: body})
		if code != 0 {
			t.Fatalf("asking %s: exit %d, %q %q", path, code, stdout, stderr)
		}
		return stdout
	}
	state := func() string {
		t.Helper()
		code, listing, stderr := invoke(t, "approvals", "list", dir)
		if code != exitOK {
			t.Fatalf("approvals list: exit %d, %q", code, stderr)
		}
		return fieldOf(t, blockOf(t, listing, "HELD1"), "state")
	}
	for carrying, token := range map[string]string{"no token": "", "the used token": p.token} {
		for _, q := range [][2]string{{console.SessionPath, `{}`}, {"/api/state", ""}, {"/api/approve", answer}, {"/api/reject", answer}} {
			if got := ask(q[0], token, q[1]); !strings.HasPrefix(got, "401 ") {
				t.Errorf("a third account with %s at %s was answered %q; want 401", carrying, q[0], got)
			}
		}
	}
	if got := state(); got != "APPROVAL_STATE_PENDING" {
		t.Errorf("after the refusals the held call is %s; want it pending", got)
	}
	if got := ask("/api/approve", p.session, answer); !strings.HasPrefix(got, "200 ") {
		t.Errorf("the answer under the session was answered %q; want 200", got)
	}
	if got := state(); got == "APPROVAL_STATE_PENDING" {
		t.Error("the answer under the session left the held call pending")
	}
}
