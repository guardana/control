//go:build twoaccounts && unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/checkpointlog"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/segmentlog"
	"github.com/guardana/control/internal/trailfile"
)

// isoCLIAs runs this command line as this account.
func isoCLIAs(t *testing.T, raw string) int {
	return run(context.Background(), isoArgs(t, raw), os.Stdout, os.Stderr)
}

func isoArgs(t *testing.T, raw string) []string {
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.Fatal(err)
	}
	return args
}

// isoCollectAs runs the collect command as this account until it answers a
// request on its socket, stops it, and prints accepted for a collector that
// answered and stopped cleanly.
func isoCollectAs(t *testing.T, raw string) int {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var stdout, stderr lockedBuffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, isoArgs(t, raw), &stdout, &stderr) }()
	for {
		select {
		case code := <-done:
			if code == exitOK {
				return isoTell(isoOutcome{Detail: "collect ended without listening: " + stdout.String()})
			}
			return isoTell(isoOf(errors.New(stderr.String()), isoRefused))
		case <-time.After(10 * time.Millisecond):
		}
		_, after, listening := strings.Cut(stdout.String(), "collect: listening on ")
		if !listening {
			continue
		}
		// An answer shows the collector serves its socket.
		endpoint, _, _ := strings.Cut(after, "\n")
		resp, err := unixClient(socketOf(endpoint)).Get("http://collector" + logsPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
		stop()
		if code := <-done; code != exitOK {
			return isoTell(isoOutcome{Detail: "stopping: " + stderr.String()})
		}
		return isoTell(isoOutcome{State: isoAccepted})
	}
}

// isoTrail makes dir a trail log, closed, of a sealed segment of the four
// events of req-1 and a live one of the three of req-2, beside a checkpoint
// log, and gives all of it to a at the modes a collector leaves.
func isoTrail(t *testing.T, dir string, a account) {
	t.Helper()
	l, err := trailfile.OpenLog(trailfile.LogConfig{Dir: dir, Tenant: tvTenant, Project: tvProject, SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []tvRequest{tvChain(t, "req-1", "a", 4, false), tvChain(t, "req-2", "b", 3, false)} {
		var lines []evidence.Line
		for _, raw := range r.lines {
			line, err := evidence.ParseLine(raw)
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		if err := l.Append(t.Context(), lines); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	keepLog(t, dir, signedCheckpoints(t, tvTenant, tvProject, 2))
	giveFloor(t, dir, a)
}

// isoTrailDir is a trail log of a in a directory root owns and every account
// may search.
func isoTrailDir(t *testing.T, a account) string {
	t.Helper()
	top := t.TempDir()
	openToEveryAccount(t, top)
	dir := filepath.Join(top, "trail")
	isoTrail(t, dir, a)
	return dir
}

// isoCollector is a collect over dir as a, whose socket directory and
// credential are its own.
func isoCollector(t *testing.T, a account, dir string) func(t *testing.T) isoOutcome {
	t.Helper()
	socket, credential := exportSocket(t), credentialFile(t, collectToken)
	openToEveryAccount(t, filepath.Dir(credential))
	chownTo(t, filepath.Dir(socket), a)
	chownTo(t, credential, a)
	args := isoJSON(t, []string{"collect", "--listen", "unix://" + socket, "--dir", dir,
		"--tenant", tvTenant, "--project", tvProject, "--credential-file", credential})
	return func(t *testing.T) isoOutcome {
		t.Helper()
		return isoAs(t, a, "iso-collect", args)
	}
}

// TestIsolationACollectWritesNoTrailOfAnotherAccount hands a collector's
// trail directory, its checkpoint directory and each file in either, the live
// and the sealed segment among them, to another account. The kernel stops a
// collector under its own account from what the mode keeps from it, and from a
// lock or a live segment, which it opens to write; the owner stops it from the
// rest, and as root, past every mode, from all of it. Everything is left as it
// was, and the collector listens again once it is its own.
func TestIsolationACollectWritesNoTrailOfAnotherAccount(t *testing.T) {
	owner, third := twoAccounts(t)
	for name, opener := range map[string]account{"a third account": third, "root": {}} {
		t.Run(name, func(t *testing.T) {
			dir := isoTrailDir(t, opener)
			collect := isoCollector(t, opener, dir)
			isoWant(t, "its own trail", collect(t), isoAccepted)
			checkpoints := checkpointlog.DirOf(dir)
			refused := func(what, path string, kernel bool) {
				t.Helper()
				before := isoEntries(t, dir)
				o := collect(t)
				if kernel && opener.uid != 0 {
					isoWant(t, what, o, isoRefused)
					isoKernelRefused(t, what, o, path)
				} else {
					isoWant(t, what, o, isoRefused, files.ErrOwner.Error())
				}
				if after := isoEntries(t, dir); after != before {
					t.Errorf("%s: the refused collect changed the trail:\n%s\nwas\n%s", what, after, before)
				}
			}

			giveFloor(t, dir, owner)
			refused("the trail another account has", dir, true)
			giveFloor(t, dir, opener)
			// The collector owns the directory above, so it reads whose this one
			// is without opening it.
			giveFloor(t, checkpoints, owner)
			refused("the checkpoint log another account has", checkpoints, false)
			giveFloor(t, checkpoints, opener)

			held := append(isoFilesIn(t, dir), isoFilesIn(t, checkpoints)...)
			for _, file := range held {
				chownTo(t, file, owner)
				name := filepath.Base(file)
				written := name == segmentlog.LockName || name == segmentlog.LiveName
				modes := []os.FileMode{0o600, 0o644}
				// A checkpoint log refuses its live segment at mode 0644 whoever
				// owns it.
				if file == filepath.Join(checkpoints, segmentlog.LiveName) {
					modes = modes[:1]
				}
				for _, mode := range modes {
					setMode(t, file, mode)
					refused(fmt.Sprintf("%s another account has at mode %04o", strings.TrimPrefix(file, dir+"/"), mode), file, written || mode == 0o600)
				}
				setMode(t, file, 0o600)
				chownTo(t, file, opener)
			}
			// Each log holds its lock, its manifest and its live segment, and the
			// trail its sealed one.
			if len(held) < 7 {
				t.Errorf("the logs held the files %q; want at least 7", held)
			}
			isoWant(t, "its own trail given back", collect(t), isoAccepted)
		})
	}
}

// TestIsolationARunsStateOfAnotherAccountStartsNoSignedPlane hands the state
// directory of a signed layout, which a plane alone writes, to a third
// account. At mode 0700 the kernel stops a plane under its own account; at
// 0755, and as root, the owner does. It is left as it was, and the plane opens
// again once the directory is its own.
func TestIsolationARunsStateOfAnotherAccountStartsNoSignedPlane(t *testing.T) {
	owner, third := twoAccounts(t)
	for name, opener := range map[string]account{"the plane's account": owner, "root": {}} {
		t.Run(name, func(t *testing.T) {
			tr, open := isoOpener(t, opener)
			isoWant(t, "the plane over its own state", open(t), isoAccepted)
			dir := filepath.Join(tr.dir, "runs", runs.StateDir)
			giveBack := isoLend(t, dir, third)
			for _, mode := range []os.FileMode{0o700, 0o755} {
				setMode(t, dir, mode)
				before := isoEntries(t, dir)
				what, o := fmt.Sprintf("a third account's state directory at mode %04o", mode), open(t)
				if mode == 0o700 && opener.uid != 0 {
					isoWant(t, what, o, isoUnavailable, "runs.dir: ")
					isoKernelRefused(t, what, o, dir)
				} else {
					isoWant(t, what, o, isoRefused, "runs.dir: ", runs.ErrOwner.Error())
				}
				if after := isoEntries(t, dir); after != before {
					t.Errorf("the refused open changed the state directory:\n%s\nwas\n%s", after, before)
				}
			}
			giveBack()
			isoWant(t, "the state directory given back", open(t), isoAccepted)
		})
	}
}

// isoTrailRead is what the trail command prints of dir as a, and its exit
// status.
func isoTrailRead(t *testing.T, a account, dir string) (string, string, int) {
	t.Helper()
	return a.as(t, "iso-cli", isoJSON(t, []string{"trail", dir}))
}

// isoGroupReads lets the group of dir's owner read the trail in it, as the
// owner of a log would.
func isoGroupReads(t *testing.T, dir string) {
	t.Helper()
	setMode(t, dir, 0o750)
	for _, file := range isoFilesIn(t, dir) {
		setMode(t, file, 0o640)
	}
}

// TestIsolationATrailIsReadByTheAccountsItsOwnerLetsIn: at the modes a
// collector leaves, no other account reads a trail, one in the owner's group
// included. Once the owner lets the group read it, an account in the group
// reads what the owner does and one outside it still nothing: a reader judges
// neither the owner nor the mode, the limit docs/concepts/threat-model.md
// states under "Another local account".
func TestIsolationATrailIsReadByTheAccountsItsOwnerLetsIn(t *testing.T) {
	owner, third := twoAccounts(t)
	dir := isoTrailDir(t, owner)
	grouped := third
	grouped.groups = []uint32{owner.gid}
	want, stderr, code := isoTrailRead(t, owner, dir)
	if code != exitOK || !strings.Contains(want, "request=req-1 ") || !strings.Contains(want, "request=req-2 ") {
		t.Fatalf("the owner's read exited %d: %q %q", code, want, stderr)
	}
	refused := func(what string, a account) {
		t.Helper()
		stdout, stderr, code := isoTrailRead(t, a, dir)
		if code != exitFail || stdout != "" {
			t.Errorf("%s: exit %d, %q %q; want %d and nothing read", what, code, stdout, stderr, exitFail)
		}
		isoKernelRefused(t, what, isoOutcome{Detail: stderr}, dir)
	}
	refused("a third account", third)
	refused("a third account in the owner's group", grouped)

	isoGroupReads(t, dir)
	before := isoEntries(t, dir)
	if stdout, stderr, code := isoTrailRead(t, grouped, dir); code != exitOK || stdout != want || stderr != "" {
		t.Errorf("a reader in the group: exit %d, %q %q; want the owner's\n%s", code, stdout, stderr, want)
	}
	refused("a third account outside the group", third)
	if after := isoEntries(t, dir); after != before {
		t.Errorf("reading changed the trail:\n%s\nwas\n%s", after, before)
	}
}

// isoRewrite puts to in the place of from, as long, which one line of file
// that is neither its first nor its last holds once.
func isoRewrite(t *testing.T, file, from, to string) {
	t.Helper()
	raw, err := os.ReadFile(file) //nolint:gosec // G304: a file of the test
	if err != nil {
		t.Fatal(err)
	}
	line := bytes.Count(raw[:max(bytes.Index(raw, []byte(from)), 0)], []byte("\n"))
	if len(from) != len(to) || bytes.Count(raw, []byte(from)) != 1 || line == 0 || line == bytes.Count(raw, []byte("\n"))-1 {
		t.Fatalf("%q is not one middle line's, or %q is not as long: %s", from, to, raw)
	}
	if err := os.WriteFile(file, bytes.Replace(raw, []byte(from), []byte(to), 1), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestIsolationAReaderTakesASealedTrailByItsShapeAlone: the owner of a trail
// changes bytes of a middle line of a sealed segment, whose manifest entry
// still matches. A reader in its group fails the trail whose event no longer
// follows the one before it, and takes one whose event only says another
// time, although the next event's link is to the digest of the line it was:
// the limit docs/concepts/threat-model.md states under "Evidence: what a
// trail proves".
func TestIsolationAReaderTakesASealedTrailByItsShapeAlone(t *testing.T) {
	owner, third := twoAccounts(t)
	third.groups = []uint32{owner.gid}
	for name, c := range map[string]struct {
		from, to string
		exit     int
		says     string
	}{
		"the link to the event before it": {`"prevEventId":"a-2"`, `"prevEventId":"a-9"`, exitFail, "request=req-1 project=orders tenant=acme last=EVENT_KIND_APPROVAL_DECIDED failed: "},
		"the time it says":                {`"occurredAt":"2026-12-01T10:00:03Z"`, `"occurredAt":"2026-12-01T10:00:00Z"`, exitOK, "failed 0, indeterminate 0"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := isoTrailDir(t, owner)
			isoGroupReads(t, dir)
			if stdout, stderr, code := isoTrailRead(t, third, dir); code != exitOK || !strings.Contains(stdout, "failed 0, indeterminate 0") {
				t.Fatalf("the trail as its collector left it: exit %d, %q %q", code, stdout, stderr)
			}
			isoRewrite(t, filepath.Join(dir, "segment-00000001.jsonl"), c.from, c.to)
			stdout, stderr, code := isoTrailRead(t, third, dir)
			if code != c.exit || !strings.Contains(stdout, c.says) || !strings.HasSuffix(stdout, shapeLine) || stderr != "" {
				t.Errorf("exit %d, %q %q; want %d saying %q", code, stdout, stderr, c.exit, c.says)
			}
		})
	}
}
