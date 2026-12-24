//go:build unix

package notify

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// hookPath is a webhook URL's path no failure may quote.
const hookPath = "/hook/not-to-be-quoted-0042"

// closedPort is a loopback port that refuses every connection until the test
// ends: it is the near end of a connection held open, so nothing listens on it
// and no other socket is given it meanwhile.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	mustDo(t, err)
	t.Cleanup(func() { _ = l.Close() })
	c, err := net.Dial("tcp4", l.Addr().String())
	mustDo(t, err)
	t.Cleanup(func() { _ = c.Close() })
	_, port, err := net.SplitHostPort(c.LocalAddr().String())
	mustDo(t, err)
	return port
}

// wantUndelivered requires a run over two alerts to have failed on both, for
// want, after every attempt a run makes, and to have recorded no delivery;
// and the next run, whose webhook answers, to deliver both.
func wantUndelivered(t *testing.T, r rig, s Summary, want func(error) bool) {
	t.Helper()
	wantSummary(t, s, 0, 0, 2, 0)
	for i, f := range s.Failures {
		if wantKey := []string{idA, idB}[i] + ":FINDING_VERDICT_CONFIRMED"; f.Key != wantKey {
			t.Errorf("failure %d names %q, want %q", i, f.Key, wantKey)
		}
		if !want(f.Err) || !strings.Contains(f.Err.Error(), "attempt 3 of 3") {
			t.Errorf("%s failed with %v, want the cause after three attempts", f.Key, f.Err)
		}
		if strings.Contains(f.Err.Error(), hookPath) {
			t.Errorf("a failure quotes the webhook's path: %v", f.Err)
		}
	}
	noCredentialIn(t, s)
	if got := r.delivered(t); got != "" {
		t.Errorf("nothing was reached and %q is recorded delivered", got)
	}
	rc := &receiver{}
	resolveAs(t, map[string][]string{"receiver.test": {"127.0.0.1"}})
	o := r.webhookOptions(false, Webhook{URL: "http://receiver.test:" + serve(t, rc) + "/"})
	wantSummary(t, r.run(t, o), 2, 0, 0, 0)
	if rc.hits() != 2 {
		t.Errorf("the webhook that answers had %d request(s), want 2", rc.hits())
	}
}

// TestAWebhookThatRefusesTheConnectionLeavesTheAlertsUndelivered: nothing
// listens on the webhook's port, so each alert fails visibly and stays due.
func TestAWebhookThatRefusesTheConnectionLeavesTheAlertsUndelivered(t *testing.T) {
	fastRetries(t)
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert))
	o := r.webhookOptions(true, Webhook{URL: "http://127.0.0.1:" + closedPort(t) + hookPath, Authorization: testCredential})
	wantUndelivered(t, r, r.run(t, o), func(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) })
}

// TestAWebhookWhoseNameDoesNotResolveLeavesTheAlertsUndelivered: the resolver
// says the name does not exist, cannot be asked, or names no address. The
// receiver at the port is reached by nothing.
func TestAWebhookWhoseNameDoesNotResolveLeavesTheAlertsUndelivered(t *testing.T) {
	const host = "receiver.invalid"
	fastRetries(t)
	dnsError := func(err error) bool {
		var dns *net.DNSError
		return errors.As(err, &dns) && dns.Name == host
	}
	for name, tc := range map[string]struct {
		answer error
		want   func(error) bool
	}{
		"no such host":              {&net.DNSError{Err: "no such host", Name: host, IsNotFound: true}, dnsError},
		"a resolver out of reach":   {&net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}, dnsError},
		"a name without an address": {nil, func(err error) bool { return strings.Contains(err.Error(), "resolves to no address") }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.write(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert))
			var mu sync.Mutex
			var asked []string
			prior := lookupHost
			lookupHost = func(_ context.Context, name string) ([]netip.Addr, error) {
				mu.Lock()
				defer mu.Unlock()
				asked = append(asked, name)
				return nil, tc.answer
			}
			t.Cleanup(func() { lookupHost = prior })
			rc := &receiver{}
			o := r.webhookOptions(true, Webhook{URL: "http://" + host + ":" + serve(t, rc) + hookPath, Authorization: testCredential})
			s := r.run(t, o)
			if got := strings.Join(asked, " "); got != strings.TrimSpace(strings.Repeat(host+" ", 6)) {
				t.Errorf("the resolver was asked for %q, want the host once an attempt", got)
			}
			if rc.hits() != 0 {
				t.Errorf("a name that did not resolve reached a receiver %d time(s)", rc.hits())
			}
			wantUndelivered(t, r, s, tc.want)
		})
	}
}
