//go:build twoaccounts && unix

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/approvals/inbox"
	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/holdjournal"
	"github.com/guardana/control/internal/pause"
)

// isoOpen is a plane to open, by its configuration, and the run its one call
// is made under.
type isoOpen struct {
	Config, Token string
}

// isoOpenAs opens the plane as this account, with the start checks a served
// plane makes, takes one call and prints what that came to.
func isoOpenAs(t *testing.T, raw string) int {
	var o isoOpen
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		t.Fatal(err)
	}
	p, err := isoBuild(o.Config)
	return isoTell(isoOpened(t, p, o.Token, err))
}

// isoOpened is what a plane whose build ended in err comes to once it reads
// the pause file and the stop list and takes one call, which has to be held
// for an answer: that call is on the spool and past every floor.
func isoOpened(t *testing.T, p *plane, token string, err error) isoOutcome {
	if err != nil {
		return isoOf(err, isoUnavailable)
	}
	o := isoPauseOf(p.poller.Poll())
	if o.State == isoAccepted {
		o = isoStopsOf(p.stops.poller.Poll())
	}
	if o.State == isoAccepted {
		if held := isoAdmit(t, p, token, "acct-1"); held.Hold == "" {
			o = isoOutcome{Detail: "the call was not held: " + held.Detail}
		}
	}
	if err := p.close(); err != nil {
		return isoOutcome{Detail: "closing the plane: " + err.Error()}
	}
	return o
}

// TestIsolationASpoolOrFloorOfAnotherAccountOpensNoPlane hands the spool and
// each floor directory whole to a third account, and then each file in it
// alone. A plane under its own account cannot read them and does not start,
// naming the one it could not open; one run as root reads past every mode and
// is refused by the owner. A roster floor either may not use leaves it no
// operator authority, so that start is refused as unavailable and says that
// instead. Each is left as it was, and the plane opens again once the
// directory is its own.
func TestIsolationASpoolOrFloorOfAnotherAccountOpensNoPlane(t *testing.T) {
	owner, third := twoAccounts(t)
	for name, c := range map[string]struct {
		opener account
		want   isoState
	}{
		"the plane's account": {owner, isoUnavailable},
		"root":                {account{}, isoRefused},
	} {
		t.Run(name, func(t *testing.T) {
			tr, open := isoOpener(t, c.opener)
			isoWant(t, "the plane over its own directories", open(t), isoAccepted)
			for _, store := range append([]string{"spool"}, isoFloors...) {
				dir, want := filepath.Join(tr.dir, store), c.want
				refused := func(what, path string) {
					t.Helper()
					o := open(t)
					switch {
					case store == "trust/floors":
						isoWant(t, what, o, isoUnavailable, pause.ErrAuthority.Error())
					case want == isoUnavailable:
						isoWant(t, what, o, want)
						isoKernelRefused(t, what, o, path)
					default:
						isoWant(t, what, o, want)
					}
				}
				giveFloor(t, dir, third)
				before := isoEntries(t, dir)
				refused(store+" a third account's", dir)
				if after := isoEntries(t, dir); after != before {
					t.Errorf("the refused open changed %s:\n%s\nwas\n%s", store, after, before)
				}
				giveFloor(t, dir, c.opener)

				files := 0
				for _, file := range isoFilesIn(t, dir) {
					files++
					chownTo(t, file, third)
					before := isoEntries(t, file)
					refused("a third account's "+filepath.Join(store, filepath.Base(file)), file)
					if after := isoEntries(t, file); after != before {
						t.Errorf("the refused open changed %s: %s, was %s", file, after, before)
					}
					chownTo(t, file, c.opener)
				}
				// The spool locks its directory, so a segment is its one file.
				least := 2
				if store == "spool" {
					least = 1
				}
				if files < least {
					t.Errorf("%s held %d files; want at least %d", store, files, least)
				}
				isoWant(t, store+" given back", open(t), isoAccepted)
			}
		})
	}
}

// TestIsolationAnApprovalsInboxOrJournalDirectoryOfAnotherAccountOpensNoPlane
// hands the approvals, the inbox and the hold journal directory, each alone
// and with what it holds still the plane's, to a third account. A plane that
// can open the directory refuses its owner: root at mode 0700, and the
// plane's own account at 0755, which the mode check lets by; at 0700 the
// kernel stops that account first. Each is left as it was, and the plane
// opens again once the directory is its own.
func TestIsolationAnApprovalsInboxOrJournalDirectoryOfAnotherAccountOpensNoPlane(t *testing.T) {
	owner, third := twoAccounts(t)
	for name, opener := range map[string]account{"the plane's account": owner, "root": {}} {
		t.Run(name, func(t *testing.T) {
			tr, open := isoOpener(t, opener)
			isoWant(t, "the plane over its own directories", open(t), isoAccepted)
			for _, c := range []struct {
				dir, key string
				refusal  error
			}{
				{recordsDir, "approvals.dir", approvals.ErrOwner},
				{"inbox", "approvals.inbox_dir", inbox.ErrInboxOwner},
				{holdsDir, "approvals.hold_journal_dir", holdjournal.ErrOwner},
			} {
				dir := filepath.Join(tr.dir, c.dir)
				giveBack := isoLend(t, dir, third)
				for _, mode := range []os.FileMode{0o700, 0o755} {
					setMode(t, dir, mode)
					before := isoEntries(t, dir)
					what, o := fmt.Sprintf("%s a third account's at mode %04o", c.dir, mode), open(t)
					if mode == 0o700 && opener.uid != 0 {
						isoWant(t, what, o, isoUnavailable, c.key+": ")
						isoKernelRefused(t, what, o, dir)
					} else {
						isoWant(t, what, o, isoRefused, c.key+": "+c.refusal.Error())
					}
					if after := isoEntries(t, dir); after != before {
						t.Errorf("the refused open changed %s:\n%s\nwas\n%s", c.dir, after, before)
					}
				}
				giveBack()
				isoWant(t, c.dir+" given back", open(t), isoAccepted)
			}
		})
	}
}

// isoLend hands dir alone to a and returns what gives it back to the account
// and the group that had it, at the mode it had.
func isoLend(t *testing.T, dir string, a account) (giveBack func()) {
	t.Helper()
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s names no owner", dir)
	}
	chownTo(t, dir, a)
	return func() {
		t.Helper()
		chownTo(t, dir, account{uid: st.Uid, gid: st.Gid})
		setMode(t, dir, info.Mode())
	}
}

// isoOpener is a signed plane's tree laid out for opener's account to serve
// and the open of it as that account. Root serves it in this process past
// the start check, which refuses a plane run as root whatever it owns.
func isoOpener(t *testing.T, opener account) (tree, func(t *testing.T) isoOutcome) {
	t.Helper()
	if opener.uid != 0 {
		r := isoLaidOut(t)
		return r.tr, func(t *testing.T) isoOutcome {
			t.Helper()
			return isoAs(t, opener, "iso-open", isoJSON(t, isoOpen{Config: r.tr.config, Token: r.token}))
		}
	}
	tr := isoTree(t)
	token, err := isoOpenRun(t, isoWrite{Dir: tr.dir, Key: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	return tr, func(t *testing.T) isoOutcome {
		t.Helper()
		p, err := buildChecked(tr.load(t), slog.New(slog.DiscardHandler), time.Now(), roleServe, "",
			func(*gatewayconfig.Config) error { return nil })
		return isoOpened(t, p, token, err)
	}
}

// isoFilesIn is every regular file directly in dir.
func isoFilesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// isoEntries names every entry at and under path with its owner, its mode
// and what it holds.
func isoEntries(t *testing.T, path string) string {
	t.Helper()
	out := ""
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s names no owner", p)
		}
		var sum [sha256.Size]byte
		if d.Type().IsRegular() {
			raw, err := os.ReadFile(p) //nolint:gosec // G122: a test's own directory
			if err != nil {
				return err
			}
			sum = sha256.Sum256(raw)
		}
		out += fmt.Sprintf("%s %v %d:%d %x\n", p, info.Mode(), st.Uid, st.Gid, sum[:8])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// isoDial is one admit of a run's token on the enforcement socket at Socket.
type isoDial struct {
	Socket, Token string
}

// isoDialAs asks the plane at the socket to admit a read, and prints
// accepted when it allows it.
func isoDialAs(t *testing.T, raw string) int {
	var d isoDial
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("unix", d.Socket, 5*time.Second) //nolint:gosec // G704: the socket the starting test names
	if err != nil {
		return isoTell(isoOf(err, isoRefused))
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	resp := newRawClient(t, d.Socket, d.Token).admit(enforceRead, []byte(`{"id":"ord-1"}`))
	if resp.GetOutcome() != enforcev1.Outcome_OUTCOME_EXECUTE {
		return isoTell(isoOutcome{Detail: resp.String()})
	}
	return isoTell(isoOutcome{State: isoAccepted, Detail: resp.GetOutcome().String()})
}

// isoServeAs is the run command over the configuration at path. It serves
// until it is killed, saying so on standard error; a start it refuses it
// prints as an outcome.
func isoServeAs(path string) int {
	var stderr lockedBuffer
	if code := run(context.Background(), []string{"run", "--config", path}, os.Stderr, &stderr); code != exitFail {
		fmt.Fprintf(os.Stderr, "run answered %d: %s\n", code, stderr.String())
		return 2
	}
	return isoTell(isoOf(errors.New(stderr.String()), isoUnavailable))
}

// TestIsolationTheEnforcementSocketAdmitsItsOwnAccountAlone: a plane under
// its own account serves the enforcement socket. A third account holding the
// run's token connects neither through the 0700 directory nor, once every
// account may search that directory, to the 0600 socket; the plane's
// account, with the same token, is admitted. The socket's mode and
// its directory, which the kernel holds, are the whole barrier: the plane
// checks no peer.
func TestIsolationTheEnforcementSocketAdmitsItsOwnAccountAlone(t *testing.T) {
	owner, third := twoAccounts(t)
	tr, token := isoEnforcer(t, owner)
	owner.startAs(t, "iso-serve", tr.config, "listening for tools on "+tr.socket)
	info, err := os.Lstat(tr.socket)
	if err != nil || info.Mode().Type() != os.ModeSocket || info.Mode().Perm() != 0o600 {
		t.Fatalf("the socket is %v, %v; want a socket of mode 0600", info, err)
	}

	call := isoJSON(t, isoDial{Socket: tr.socket, Token: token})
	isoWant(t, "the plane's own account", isoAs(t, owner, "iso-dial", call), isoAccepted)
	isoWant(t, "a third account at the 0700 directory", isoAs(t, third, "iso-dial", call), isoRefused, "permission denied")
	setMode(t, filepath.Dir(tr.socket), 0o711)
	isoWant(t, "a third account at the 0600 socket", isoAs(t, third, "iso-dial", call), isoRefused, "permission denied")
	setMode(t, filepath.Dir(tr.socket), 0o700)
	isoWant(t, "the plane's own account again", isoAs(t, owner, "iso-dial", call), isoAccepted)
}

// TestIsolationNoEnforcementSocketInAnotherAccountsDirectory: a socket
// directory of a third account refuses the plane's start, and nothing is put
// in it. At mode 0700 its owner is all that is wrong with it; 0755 and 0777
// are refused by the mode whoever owns it, 0777 where the bind itself would
// succeed. The same directory as the plane's own serves.
func TestIsolationNoEnforcementSocketInAnotherAccountsDirectory(t *testing.T) {
	owner, third := twoAccounts(t)
	tr, token := isoEnforcer(t, owner)
	dir := filepath.Dir(tr.socket)
	for _, mode := range []os.FileMode{0o700, 0o755, 0o777} {
		chownTo(t, dir, third)
		setMode(t, dir, mode)
		isoWant(t, fmt.Sprintf("a third account's directory of mode %04o", mode), isoAs(t, owner, "iso-serve", tr.config),
			isoRefused, enforce.ErrSocketDir.Error())
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("the refused start left %v, %v in a third account's directory", left, err)
		}
	}
	chownTo(t, dir, owner)
	setMode(t, dir, 0o700)
	owner.startAs(t, "iso-serve", tr.config, "listening for tools on "+tr.socket)
	isoWant(t, "the plane's own directory", isoAs(t, owner, "iso-dial", isoJSON(t, isoDial{Socket: tr.socket, Token: token})), isoAccepted)
}

// isoEnforcer is an enforcement plane's tree and a run of it, all a's.
func isoEnforcer(t *testing.T, a account) (enforceTree, string) {
	t.Helper()
	tr := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
	token := tr.openRun(t)
	openToEveryAccount(t, tr.dir)
	giveFloor(t, tr.dir, a)
	giveFloor(t, filepath.Dir(tr.socket), a)
	return tr, token
}
