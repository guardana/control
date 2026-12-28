//go:build twoaccounts && unix

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// notifierVar names the notifier's own binary, which the "Two accounts" job
// builds beside these tests: root has no Go tool on its path there.
const notifierVar = "GUARDANA_TEST_NOTIFIER"

func jobsNotifier(t *testing.T) string {
	t.Helper()
	binary := os.Getenv(notifierVar)
	if info, err := os.Stat(binary); err != nil || !filepath.IsAbs(binary) || !info.Mode().IsRegular() || info.Mode().Perm()&0o001 == 0 {
		t.Fatalf("%s=%q is not the absolute path of a program every account may run: %v", notifierVar, binary, err)
	}
	return binary
}

// TestANoticeOfAHeldCallApprovesNothing: the approvals directory is the
// plane's, 2750 in the operator's group, holding a call the running plane
// held. notify --held with each of the notifier's programs is refused as the
// plane's account, which may approve, and sends nothing. As the operator's it
// hands the call to the program and the service takes a message that names it;
// every entry of the directory keeps its bytes, mode and owner, and the call
// is still pending. A second run sends nothing.
func TestANoticeOfAHeldCallApprovesNothing(t *testing.T) {
	plane, operator := twoAccounts(t)
	binary := jobsNotifier(t)
	dir, p := signedStore(t)
	hold(t, p, waitingID, clockNow().Add(time.Hour))
	giveTree(t, dir, account{uid: plane.uid, gid: operator.gid})
	openToEveryAccount(t, filepath.Dir(dir))
	noErr(t, os.Chmod(dir, 0o750|os.ModeSetgid))
	before := isoEntries(t, dir)
	if !strings.Contains(before, waitingID) {
		t.Fatalf("the approvals directory holds no record of %s:\n%s", waitingID, before)
	}

	services := chatServices(t)
	for _, name := range []string{"slack", "teams", "mail"} {
		t.Run(name, func(t *testing.T) {
			service := services[name]
			refusedAsThePlane(t, plane, service, dir, heldNotices(t, plane, binary, service, dir))
			args := heldNotices(t, operator, binary, service, dir)
			announcedAsTheOperator(t, operator, service, args)
			if after := isoEntries(t, dir); after != before {
				t.Errorf("the approvals directory changed:\n%s\nwas\n%s", after, before)
			}
			stillPending(t, operator, dir)
			again := slices.DeleteFunc(args, func(arg string) bool { return arg == "--init" })
			stdout, stderr, code := operator.as(t, "cli", again)
			if code != exitOK || !strings.HasPrefix(stdout, "0 delivered, 2 already delivered, 0 failed") || len(service.messages()) != 2 {
				t.Errorf("the second run: %d: %q %q, %d message(s); want nothing sent", code, stdout, stderr, len(service.messages()))
			}
		})
	}
}

func refusedAsThePlane(t *testing.T, plane account, service *chatService, dir string, args []string) {
	t.Helper()
	stdout, stderr, code := plane.as(t, "cli", args)
	if n := len(service.messages()); code != exitUsage || stdout != "" || !strings.Contains(stderr, "this account may write the approvals directory: "+dir) || n != 0 {
		t.Errorf("as the plane's account: %d: %q %q, %d message(s); want it refused and nothing sent", code, stdout, stderr, n)
	}
}

// announcedAsTheOperator runs notify and holds what the service took to the
// finding and the held call, in that order.
func announcedAsTheOperator(t *testing.T, operator account, service *chatService, args []string) {
	t.Helper()
	const summary = "\n2 delivered, 0 already delivered, 0 failed, 1 inform left\nheld: 0 answered, 0 expired, 0 gone, left alone\n"
	stdout, stderr, code := operator.as(t, "cli", args)
	if code != exitOK || !strings.Contains(stdout, summary) || strings.Contains(stdout+stderr, "marker") {
		t.Errorf("as the operator: %d: %q %q; want both notices delivered and no credential printed", code, stdout, stderr)
	}
	taken := service.messages()
	if len(taken) != 2 {
		t.Fatalf("the service took %q, want the finding and the held call", taken)
	}
	for _, want := range []string{"A tool call is held for approval", "Approval", waitingID} {
		if !strings.Contains(taken[1], want) {
			t.Errorf("the held call's message lacks %q: %q", want, taken[1])
		}
	}
}

func stillPending(t *testing.T, operator account, dir string) {
	t.Helper()
	listed, stderr, code := operator.as(t, "cli", []string{"approvals", "list", dir})
	if code != exitOK {
		t.Fatalf("approvals list answered %d: %q", code, stderr)
	}
	if state := fieldOf(t, blockOf(t, listed, waitingID), "state"); state != "APPROVAL_STATE_PENDING" {
		t.Errorf("the call is %q, want it pending", state)
	}
}

// heldNotices is the command line of notify --held over dir with service's
// program, its findings, state and credential given to a.
func heldNotices(t *testing.T, a account, binary string, service *chatService, dir string) []string {
	t.Helper()
	r := newNotifyRig(t)
	own := []string{r.findings, r.state}
	if i := slices.Index(service.args, "--url-file"); i >= 0 {
		own = append(own, service.args[i+1])
	}
	for _, path := range own {
		giveTree(t, path, a)
		openToEveryAccount(t, filepath.Dir(path))
	}
	args := []string{"notify", "--findings", r.findings, "--state", r.state}
	return append(args, noticesTo(binary, service.args, "--init", "--held", dir)...)
}
