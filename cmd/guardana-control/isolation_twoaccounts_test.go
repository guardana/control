//go:build twoaccounts && unix

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/guardana/control/internal/enforceclient"
	ondisk "github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/recovery"
	"github.com/guardana/control/internal/segmentlog"
)

// isoState is what became of one command of one account.
type isoState string

const (
	isoAccepted    isoState = "accepted"
	isoRefused     isoState = "refused"
	isoUnavailable isoState = "unavailable"
)

// isoUnmatched is what a hook says of a completion whose admit it holds
// nothing of.
const isoUnmatched = "no admit of this call is open"

// isoRefusals are the product's own answers that the file, the directory or
// the call is not this account's, or not the one that was written.
var isoRefusals = []string{
	ondisk.ErrOwner.Error(), policystate.ErrOwner.Error(), isoUnmatched, recovery.ErrTampered.Error(), recovery.ErrUnlisted.Error(),
}

// isoOutcome is what one command came to, and what it said.
type isoOutcome struct {
	state isoState
	said  string
}

// isoRun runs role over arg as a. denied is what the kernel's own refusal
// means: refused for an account reaching for another's files, unavailable
// for one that cannot open its own store. A failure for any other reason has
// no state, which fails the test that asked.
func isoRun(t *testing.T, a account, role string, arg any, denied isoState) isoOutcome {
	t.Helper()
	stdout, stderr, code := a.as(t, role, arg)
	o := isoOutcome{said: fmt.Sprintf("exit %d: %q %q", code, stdout, stderr)}
	switch {
	case code == exitOK:
		o.state = isoAccepted
	// Before the product's answers: a restore's refusal of a file it could
	// not read carries the system's reason beside the product's own words.
	case strings.Contains(stderr, fs.ErrPermission.Error()):
		o.state = denied
	case slices.ContainsFunc(isoRefusals, func(s string) bool { return strings.Contains(stderr, s) }):
		o.state = isoRefused
	}
	return o
}

// isoWant fails the test unless o is state and says every one of says.
func isoWant(t *testing.T, what string, o isoOutcome, state isoState, says ...string) {
	t.Helper()
	if o.state != state {
		t.Errorf("%s: %q, %s; want %s", what, o.state, o.said, state)
		return
	}
	for _, s := range says {
		if !strings.Contains(o.said, s) {
			t.Errorf("%s: %s, %s; want it to say %q", what, o.state, o.said, s)
		}
	}
}

// isoKernelRefused fails the test unless o names what the kernel refused
// first as path, by its whole name or its last element, or as an entry in it.
func isoKernelRefused(t *testing.T, what string, o isoOutcome, path string) {
	t.Helper()
	before, _, refused := strings.Cut(o.said, ": "+fs.ErrPermission.Error())
	named := filepath.Clean(before[strings.LastIndex(before, " ")+1:])
	if !refused || named != filepath.Base(path) && named != path && filepath.Dir(named) != path {
		t.Errorf("%s: %s, %s; want it to name %s as what it may not open", what, o.state, o.said, path)
	}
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
			sum = sha256.Sum256(fileBytesOf(t, p))
		}
		out += fmt.Sprintf("%s %v %d:%d %x\n", p, info.Mode(), st.Uid, st.Gid, sum[:8])
		return nil
	})
	noErr(t, err)
	return out
}

// isoHook is one event a runtime hands the hook command: the run token the
// process has, the event and the command's arguments.
type isoHook struct {
	Token, Event string
	Args         []string
}

func isoHookAs(t *testing.T, raw []byte) int {
	var h isoHook
	noErr(t, json.Unmarshal(raw, &h))
	t.Setenv(hookTokenVariable, h.Token)
	hookStdin = strings.NewReader(h.Event)
	return run(append([]string{"hook"}, h.Args...), os.Stdout, os.Stderr)
}

// TestIsolationAHookStoreCompletesOnlyItsOwnAccountsCall: the other account's
// hook admits a call into its own state directory. No other account
// completes it there, the third by the directory's mode and root by its
// owner. A copy of the entry in a directory of the third account's own
// completes nothing under that account's token; under the other's token,
// which is the run's one credential, it does, so the copy itself was good.
// A copy still the other's inside root's own directory is refused by its
// owner. Nothing refused reaches the plane, and the other account completes
// its call.
func TestIsolationAHookStoreCompletesOnlyItsOwnAccountsCall(t *testing.T) {
	other, third := twoAccounts(t)
	r := &receiver{}
	socket := serveReceiver(t, r)
	noErr(t, os.Chmod(filepath.Dir(socket), 0o755)) //nolint:gosec // G302: every account may ask the receiver, so the store alone decides
	noErr(t, os.Chmod(socket, 0o666))               //nolint:gosec // G302: as its directory
	profile := filepath.Join(t.TempDir(), "profile.json")
	noErr(t, os.WriteFile(profile, fileBytesOf(t, neutralProfile), 0o600))
	noErr(t, os.Chmod(profile, 0o644)) //nolint:gosec // G302: a profile every account reads
	openToEveryAccount(t, filepath.Dir(profile))

	stateOf := func(a account) string {
		dir := stateDir(t)
		openToEveryAccount(t, filepath.Dir(dir))
		giveTree(t, dir, a)
		return dir
	}
	hook := func(a account, token, event, state string) isoOutcome {
		return isoRun(t, a, "iso-hook", isoHook{Token: token, Event: event,
			Args: []string{"--profile-file", profile, "--socket", socket, "--state-dir", state}}, isoRefused)
	}
	const others, thirds = "other-token", "third-token"
	admitted := []string{enforceclient.PathAdmit + " " + others}
	state := stateOf(other)
	isoWant(t, "the other account's admit", hook(other, others, admitEvent, state), isoAccepted)
	if got := r.requests(); !slices.Equal(got, admitted) {
		t.Fatalf("the plane was asked %v; want %v", got, admitted)
	}
	entry := isoEntries(t, state)
	if n := strings.Count(entry, "\n"); n != 2 {
		t.Fatalf("the admit left %d entries, its directory among them; want 2:\n%s", n, entry)
	}

	copied := func(a account) string {
		dir := stateOf(a)
		entries, err := os.ReadDir(state)
		noErr(t, err)
		for _, e := range entries {
			copyKeepingOwners(t, filepath.Join(state, e.Name()), filepath.Join(dir, e.Name()))
		}
		return dir
	}
	own := copied(third)
	giveTree(t, own, third)
	kept := isoEntries(t, own)
	isoWant(t, "the third account completing the other's call", hook(third, others, completeEvent, state), isoRefused, "permission denied")
	isoWant(t, "the third account admitting into the other's store", hook(third, thirds, admitEvent, state), isoRefused, "permission denied")
	isoWant(t, "root completing the other's call", hook(account{}, others, completeEvent, state), isoRefused, ondisk.ErrOwner.Error())
	isoWant(t, "root admitting into the other's store", hook(account{}, thirds, admitEvent, state), isoRefused, ondisk.ErrOwner.Error())
	isoWant(t, "the third account's copy under its own token", hook(third, thirds, completeEvent, own), isoRefused, isoUnmatched)
	isoWant(t, "the other's entry in root's directory", hook(account{}, others, completeEvent, copied(account{})), isoRefused, ondisk.ErrOwner.Error())
	if got := isoEntries(t, state); got != entry {
		t.Errorf("the refused hooks changed the other account's store:\n%s\nwas\n%s", got, entry)
	}
	if got := isoEntries(t, own); got != kept {
		t.Errorf("the unmatched completion changed the third account's store:\n%s\nwas\n%s", got, kept)
	}
	if got := r.requests(); !slices.Equal(got, admitted) {
		t.Errorf("the plane was asked %v; want nothing of a refused hook after %v", got, admitted)
	}

	isoWant(t, "the third account's copy under the other's token", hook(third, others, completeEvent, own), isoAccepted)
	isoWant(t, "the other account's own completion", hook(other, others, completeEvent, state), isoAccepted)
	completed := enforceclient.PathComplete + " " + others
	if got, want := r.requests(), append(admitted, completed, completed); !slices.Equal(got, want) {
		t.Errorf("the plane was asked %v; want %v", got, want)
	}
}

// isoStore is one store an account's command writes: dir, the directory
// handed to another account, and open, the command over it, which an account
// that owns everything under roots runs again and again.
type isoStore struct {
	dir   string
	roots []string
	open  func(t *testing.T, a account) isoOutcome
}

// layFor makes a the owner of everything the command over s reads or writes.
func (s isoStore) layFor(t *testing.T, a account) {
	t.Helper()
	for _, root := range s.roots {
		openToEveryAccount(t, filepath.Dir(root))
		giveTree(t, root, a)
	}
}

// isoStores makes each store new, keyed by what it is.
var isoStores = map[string]func(t *testing.T) isoStore{
	"the observation log": func(t *testing.T) isoStore {
		tr := newObserveTree(t)
		return isoStore{dir: tr.log, roots: []string{filepath.Dir(tr.log)}, open: func(t *testing.T, a account) isoOutcome {
			t.Helper()
			return isoRun(t, a, "cli", tr.importArgs(), isoUnavailable)
		}}
	},
	"the finding log": func(t *testing.T) isoStore {
		tr := newImportTree(t, nil)
		return isoStore{dir: tr.findings, roots: []string{tr.dir}, open: isoImports(tr)}
	},
	"the detector floor": func(t *testing.T) isoStore {
		tr := newImportTree(t, nil)
		return isoStore{dir: tr.state, roots: []string{tr.dir}, open: isoImports(tr)}
	},
	"the review log": func(t *testing.T) isoStore {
		tr := newReviewTree(t)
		base := 0
		return isoStore{dir: tr.reviews, roots: []string{tr.dir}, open: func(t *testing.T, a account) isoOutcome {
			t.Helper()
			o := isoRun(t, a, "cli", []string{"findings", "review", "--reviews", tr.reviews, "--findings", tr.findings, "--state", "open",
				"--base", strconv.Itoa(base), "--author", "alice", "--finding", fid(1)}, isoUnavailable)
			if o.state == isoAccepted {
				base++
			}
			return o
		}}
	},
	"the notify state": func(t *testing.T) isoStore {
		r := newNotifyRig(t)
		self, err := os.Executable()
		noErr(t, err)
		init := []string{"--init"}
		return isoStore{dir: r.state, roots: []string{r.findings, r.state, r.record}, open: func(t *testing.T, a account) isoOutcome {
			t.Helper()
			args := append([]string{"notify", "--findings", r.findings, "--state", r.state, "--format", "notice"}, init...)
			o := isoRun(t, a, "cli", append(args, "--", self, notifyHelperArg, "ok", r.record), isoUnavailable)
			if o.state == isoAccepted {
				init = nil
			}
			return o
		}}
	},
}

// isoImports imports one batch of tr's detector, the next in sequence at
// each run, whose file the account owns as it does the rest.
func isoImports(tr importTree) func(t *testing.T, a account) isoOutcome {
	seq := int64(0)
	return func(t *testing.T, a account) isoOutcome {
		t.Helper()
		seq++
		batch := tr.batch(t, seq, tr.heuristic("R"+strconv.FormatInt(seq, 10)))
		noErr(t, os.Chown(batch, int(a.uid), int(a.gid)))
		return isoRun(t, a, "cli", tr.importArgs(batch), isoUnavailable)
	}
}

// TestIsolationAStoreOfAnotherAccountIsNotWritten hands each log and state
// directory whole to a third account, and then each file in it alone, and
// runs the command that writes it. As its own account the command cannot
// open them and names the one it could not; as root, past every mode, it
// refuses the owner. Each is left as it was, and the command runs again once
// the directory is its own.
func TestIsolationAStoreOfAnotherAccountIsNotWritten(t *testing.T) {
	owner, third := twoAccounts(t)
	covered := []string{"the detector floor", "the finding log", "the notify state", "the observation log", "the review log"}
	if got := slices.Sorted(maps.Keys(isoStores)); !slices.Equal(got, covered) {
		t.Errorf("the test covers %q; want %q", got, covered)
	}
	for name, build := range isoStores {
		for as, c := range map[string]struct {
			opener account
			want   isoState
		}{
			"its own account": {owner, isoUnavailable},
			"root":            {account{}, isoRefused},
		} {
			t.Run(name+" as "+as, func(t *testing.T) {
				s := build(t)
				s.layFor(t, c.opener)
				isoWant(t, "its own store", s.open(t, c.opener), isoAccepted)

				isoHanded(t, "the directory", s, c.opener, third, s.dir, c.want)
				entries, err := os.ReadDir(s.dir)
				noErr(t, err)
				for _, e := range entries {
					isoHanded(t, "the file "+e.Name(), s, c.opener, third, filepath.Join(s.dir, e.Name()), c.want)
				}
				if len(entries) == 0 {
					t.Error("the store held no file to hand over")
				}
				isoWant(t, "its own store given back", s.open(t, c.opener), isoAccepted)
			})
		}
	}
}

// isoHanded hands path to third while opener's command runs over the store,
// and gives it back.
func isoHanded(t *testing.T, what string, s isoStore, opener, third account, path string, want isoState) {
	t.Helper()
	giveTree(t, path, third)
	before := isoEntries(t, path)
	o := s.open(t, opener)
	isoWant(t, what+" a third account's", o, want)
	if want == isoUnavailable {
		isoKernelRefused(t, what+" a third account's", o, path)
	}
	if after := isoEntries(t, path); after != before {
		t.Errorf("the refused command changed %s:\n%s\nwas\n%s", what, after, before)
	}
	giveTree(t, path, opener)
}

// TestIsolationAReadableManifestOfAnotherAccountStopsItsLogsWriter hands the
// manifest of each segmented log, at a mode every account reads, to a third
// account. The kernel lets the log's own account open it, so the writer's
// check of who owns it is what refuses the command. The log is left as it
// was, and the command runs again once the manifest is its own.
func TestIsolationAReadableManifestOfAnotherAccountStopsItsLogsWriter(t *testing.T) {
	owner, third := twoAccounts(t)
	for _, name := range []string{"the observation log", "the finding log", "the review log"} {
		t.Run(name, func(t *testing.T) {
			s := isoStores[name](t)
			s.layFor(t, owner)
			isoWant(t, "its own log", s.open(t, owner), isoAccepted)

			manifest := filepath.Join(s.dir, segmentlog.ManifestName)
			info, err := os.Lstat(manifest)
			noErr(t, err)
			giveTree(t, manifest, third)
			noErr(t, os.Chmod(manifest, 0o644)) //nolint:gosec // G302: a manifest every account reads, which is the case
			before := isoEntries(t, s.dir)
			isoWant(t, "the manifest a third account's at mode 0644", s.open(t, owner), isoRefused,
				segmentlog.ManifestName+": "+ondisk.ErrOwner.Error())
			if after := isoEntries(t, s.dir); after != before {
				t.Errorf("the refused command changed the log:\n%s\nwas\n%s", after, before)
			}

			giveTree(t, manifest, owner)
			noErr(t, os.Chmod(manifest, info.Mode()))
			isoWant(t, "the manifest given back", s.open(t, owner), isoAccepted)
		})
	}
}

// isoAppend is bytes an account puts at the end of the file at Path, which
// it makes when nothing is there.
type isoAppend struct {
	Path, Bytes string
}

func isoAppendAs(t *testing.T, raw []byte) int {
	var a isoAppend
	noErr(t, json.Unmarshal(raw, &a))
	f, err := os.OpenFile(a.Path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644) //nolint:gosec // G302,G304: a file of the test every account reads
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitFail
	}
	if _, err := f.WriteString(a.Bytes); err != nil {
		t.Fatal(err)
	}
	noErr(t, f.Close())
	return exitOK
}

// TestIsolationABackupAnotherAccountHoldsRestoresOnlyWhatItsManifestNames: a
// third account's backup directory, or one file of it, that the plane's
// account cannot read restores nothing, and neither does a backup in which
// the third account changed a listed file or added one and left the manifest
// as it was. A backup it holds and left whole restores, as root too. The
// manifest is unsigned, so nothing here refuses a file changed together with
// its hash in it: who may write a backup is the operator's to keep.
func TestIsolationABackupAnotherAccountHoldsRestoresOnlyWhatItsManifestNames(t *testing.T) {
	owner, third := twoAccounts(t)
	for name, opener := range map[string]account{"the plane's account": owner, "root": {}} {
		t.Run(name, func(t *testing.T) {
			root, config := stoppedPlane(t)
			openToEveryAccount(t, filepath.Dir(root))
			giveTree(t, root, opener)
			top := t.TempDir()
			openToEveryAccount(t, top)
			noErr(t, os.Chown(top, int(opener.uid), int(opener.gid)))
			backup := filepath.Join(top, "backup")
			state := func(command, dir string) isoOutcome {
				t.Helper()
				return isoRun(t, opener, "cli", []string{"state", command, config, dir}, isoUnavailable)
			}
			isoWant(t, "the backup", state("backup", backup), isoAccepted)
			isoWant(t, "its own backup restored", state("restore", backup), isoAccepted)

			var listed string
			noErr(t, filepath.WalkDir(backup, func(path string, d fs.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() && d.Name() != recovery.ManifestName {
					listed = path
				}
				return err
			}))
			if listed == "" {
				t.Fatal("the backup holds no file beside its manifest")
			}

			unread := isoUnavailable
			if opener.uid == 0 {
				unread = isoAccepted
			}
			before := isoEntries(t, root)
			giveTree(t, listed, third)
			isoWant(t, "one file the third account's alone", state("restore", backup), unread)
			giveTree(t, backup, third)
			isoWant(t, "the backup the third account's alone", state("restore", backup), unread)
			isoReadable(t, backup)
			isoWant(t, "the third account's backup every account reads", state("restore", backup), isoAccepted)

			extra := filepath.Join(filepath.Dir(listed), "extra")
			isoWant(t, "the third account adding a file", isoRun(t, third, "iso-append", isoAppend{Path: extra, Bytes: "x"}, isoRefused), isoAccepted)
			isoWant(t, "the backup with a file added", state("restore", backup), isoRefused, recovery.ErrUnlisted.Error())
			noErr(t, os.Remove(extra))
			isoWant(t, "the third account changing a file", isoRun(t, third, "iso-append", isoAppend{Path: listed, Bytes: " "}, isoRefused), isoAccepted)
			isoWant(t, "the backup with a file changed", state("restore", backup), isoRefused, recovery.ErrTampered.Error())
			if after := isoEntries(t, root); after != before {
				t.Errorf("the restores changed the plane's state:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// isoReadable lets every account read dir and everything under it.
func isoReadable(t *testing.T, dir string) {
	t.Helper()
	noErr(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0o755) //nolint:gosec // G302: a directory every account reads, in the test's own
		}
		return os.Chmod(path, 0o644) //nolint:gosec // G302: as its directory
	}))
}
