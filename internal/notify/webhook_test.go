package notify

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// testCredential is an Authorization value no line a run prints may hold.
const testCredential = "Bearer test-credential-not-real-0042"

// fixedNow is the clock every webhook run reads.
var fixedNow = time.Unix(1765000000, 0)

// receiver records what reached one handler and answers from a script.
type receiver struct {
	mu      sync.Mutex
	bodies  []string
	headers []http.Header
	answer  func(n int, w http.ResponseWriter)
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	rc.bodies = append(rc.bodies, string(body))
	rc.headers = append(rc.headers, r.Header.Clone())
	n := len(rc.bodies)
	rc.mu.Unlock()
	if rc.answer != nil {
		rc.answer(n, w)
	}
}

func (rc *receiver) hits() int {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return len(rc.bodies)
}

// serve starts h on a loopback port and returns its port.
func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	mustDo(t, err)
	return u.Port()
}

// resolveAs answers lookupHost from names, one answer per call in turn, the
// last one repeated; a name it does not hold resolves to nothing.
func resolveAs(t *testing.T, names map[string][]string) {
	t.Helper()
	calls := map[string]int{}
	var mu sync.Mutex
	prior := lookupHost
	lookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		answers, ok := names[host]
		if !ok {
			return nil, fmt.Errorf("no such host %s", host)
		}
		a := answers[min(calls[host], len(answers)-1)]
		calls[host]++
		return []netip.Addr{netip.MustParseAddr(a)}, nil
	}
	t.Cleanup(func() { lookupHost = prior })
}

func fastRetries(t *testing.T) {
	t.Helper()
	prior := retryBackoff
	retryBackoff = time.Millisecond
	t.Cleanup(func() { retryBackoff = prior })
}

// webhookOptions are r's options posting notices of its findings to url.
func (r rig) webhookOptions(init bool, w Webhook) Options {
	return Options{
		FindingsDir: r.findings, StateDir: r.state, Init: init, Format: FormatNotice,
		Webhook: &w, Now: func() time.Time { return fixedNow }, Timeout: 5 * time.Second,
	}
}

func noCredentialIn(t *testing.T, s Summary) {
	t.Helper()
	for _, f := range s.Failures {
		if strings.Contains(f.Err.Error(), testCredential) || strings.Contains(f.Err.Error(), "test-credential") {
			t.Errorf("a failure carries the Authorization value: %v", f.Err)
		}
	}
}

// TestAProxyInTheEnvironmentIsNotUsed: with every proxy variable naming a
// proxy that would answer 200, the notice goes to the receiver itself.
// ProxyFromEnvironment reads the environment once per process, so this test
// comes before any other post of this package.
func TestAProxyInTheEnvironmentIsNotUsed(t *testing.T) {
	proxy := &receiver{}
	proxyPort := serve(t, proxy)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, "http://127.0.0.1:"+proxyPort)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	rc := &receiver{}
	resolveAs(t, map[string][]string{"receiver.test": {"127.0.0.1"}})
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	s := r.run(t, r.webhookOptions(true, Webhook{URL: "http://receiver.test:" + serve(t, rc) + "/hook", Authorization: testCredential}))
	wantSummary(t, s, 1, 0, 0, 0)
	if proxy.hits() != 0 || rc.hits() != 1 {
		t.Errorf("the proxy had %d request(s) and the receiver %d; want 0 and 1", proxy.hits(), rc.hits())
	}
}

// TestPlainHTTPGoesOnlyToALoopbackAddress: the name's address is judged,
// never the name: a loopback-looking name resolving elsewhere is refused at
// the dial, a plain name resolving to loopback is taken, and a name that
// resolves to loopback once and elsewhere next carries the credential once.
func TestPlainHTTPGoesOnlyToALoopbackAddress(t *testing.T) {
	rc := &receiver{}
	port := serve(t, rc)
	resolveAs(t, map[string][]string{
		"localhost":      {"192.0.2.1"},
		"receiver.test":  {"127.0.0.1"},
		"rebinding.test": {"127.0.0.1", "192.0.2.1"},
	})
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	s := r.run(t, r.webhookOptions(true, Webhook{URL: "http://localhost:" + port + "/", Authorization: testCredential}))
	wantSummary(t, s, 0, 0, 1, 0)
	if len(s.Failures) != 1 || !errors.Is(s.Failures[0].Err, ErrNotLoopback) {
		t.Errorf("a name resolving to 192.0.2.1 failed with %+v, want ErrNotLoopback", s.Failures)
	}
	noCredentialIn(t, s)

	s = r.run(t, r.webhookOptions(false, Webhook{URL: "http://receiver.test:" + port + "/", Authorization: testCredential}))
	wantSummary(t, s, 1, 0, 0, 0)

	r.write(t, finding(idB, confirmed, alert), finding(idC, confirmed, alert))
	s = r.run(t, r.webhookOptions(false, Webhook{URL: "http://rebinding.test:" + port + "/", Authorization: testCredential}))
	wantSummary(t, s, 1, 1, 1, 0)
	if len(s.Failures) != 1 || !errors.Is(s.Failures[0].Err, ErrNotLoopback) {
		t.Errorf("the rebound name failed with %+v, want ErrNotLoopback", s.Failures)
	}
	if rc.hits() != 2 {
		t.Errorf("the receiver had %d request(s), want 2", rc.hits())
	}
	for i, h := range rc.headers {
		if h.Get("Authorization") != testCredential {
			t.Errorf("request %d carried Authorization %q", i, h.Get("Authorization"))
		}
	}
}

// TestARedirectIsAFailureAndIsNotFollowed: the Location is never asked for,
// even when it would answer 200, and the notice stays undelivered.
func TestARedirectIsAFailureAndIsNotFollowed(t *testing.T) {
	elsewhere := &receiver{}
	mux := http.NewServeMux()
	mux.Handle("/elsewhere", elsewhere)
	mux.HandleFunc("/hook", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})
	resolveAs(t, map[string][]string{"receiver.test": {"127.0.0.1"}})
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	s := r.run(t, r.webhookOptions(true, Webhook{URL: "http://receiver.test:" + serve(t, mux) + "/hook", Authorization: testCredential}))
	wantSummary(t, s, 0, 0, 1, 0)
	if len(s.Failures) != 1 || !errors.Is(s.Failures[0].Err, ErrRedirect) {
		t.Errorf("the redirect failed with %+v, want ErrRedirect", s.Failures)
	}
	if elsewhere.hits() != 0 {
		t.Errorf("the Location had %d request(s)", elsewhere.hits())
	}
	if r.delivered(t) != "" {
		t.Errorf("a redirected notice was marked: %q", r.delivered(t))
	}
	noCredentialIn(t, s)
}

// TestOnlyA5xxIsTriedAgain: 500 then 200 delivers once in two attempts and
// the next run posts nothing; 400 fails at once and is left for the next
// run; three 503s give up after the third attempt.
func TestOnlyA5xxIsTriedAgain(t *testing.T) {
	fastRetries(t)
	resolveAs(t, map[string][]string{"receiver.test": {"127.0.0.1"}})
	statuses := map[string][]int{idA: {500, 200}, idB: {400, 200}, idC: {503, 503, 503, 200}}
	var mu sync.Mutex
	seen := map[string]int{}
	rc := &receiver{answer: func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }}
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		defer mu.Unlock()
		for id, script := range statuses {
			if strings.Contains(string(body), id) {
				w.WriteHeader(script[min(seen[id], len(script)-1)])
				seen[id]++
				return
			}
		}
		rc.ServeHTTP(w, req)
	})
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert), finding(idC, confirmed, alert))
	o := r.webhookOptions(true, Webhook{URL: "http://receiver.test:" + serve(t, h) + "/"})
	s := r.run(t, o)
	wantSummary(t, s, 1, 0, 2, 0)
	if seen[idA] != 2 || seen[idB] != 1 || seen[idC] != 3 {
		t.Errorf("attempts: %s %d, %s %d, %s %d; want 2, 1 and 3", idA, seen[idA], idB, seen[idB], idC, seen[idC])
	}
	for _, f := range s.Failures {
		if !errors.Is(f.Err, ErrStatus) {
			t.Errorf("%s failed with %v, want ErrStatus", f.Key, f.Err)
		}
	}
	if got := r.delivered(t); got != keyA {
		t.Errorf("delivered %q, want only %q", got, keyA)
	}
	o.Init = false
	s = r.run(t, o)
	wantSummary(t, s, 2, 1, 0, 0)
	if seen[idA] != 2 {
		t.Errorf("a delivered notice was posted again: %d attempts", seen[idA])
	}
}

// TestAReceiverThatNeverAnswersFailsAtTheTimeout: each attempt ends at the
// timeout, a connection that answered nothing is tried again, and the run
// ends with a failure.
func TestAReceiverThatNeverAnswersFailsAtTheTimeout(t *testing.T) {
	fastRetries(t)
	release := make(chan struct{})
	var mu sync.Mutex
	attempts := 0
	port := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()
		<-release
	}))
	t.Cleanup(func() { close(release) })
	resolveAs(t, map[string][]string{"receiver.test": {"127.0.0.1"}})
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	o := r.webhookOptions(true, Webhook{URL: "http://receiver.test:" + port + "/"})
	o.Timeout = 200 * time.Millisecond
	start := time.Now()
	s := r.run(t, o)
	wantSummary(t, s, 0, 0, 1, 0)
	mu.Lock()
	defer mu.Unlock()
	if attempts != maxAttempts || time.Since(start) > 10*time.Second {
		t.Errorf("%d attempt(s) in %s, want %d within the timeouts", attempts, time.Since(start), maxAttempts)
	}
}

// TestAnAnswersBodyIsReadOnlyToItsBound: a receiver writing 64 MiB after a
// 200 finds its connection closed long before the end, and the notice is
// delivered on the status alone.
func TestAnAnswersBodyIsReadOnlyToItsBound(t *testing.T) {
	done := make(chan error, 1)
	port := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		chunk := []byte(strings.Repeat(`{"delivered":false}`, 2048))
		var err error
		for written := 0; written < 64<<20 && err == nil; written += len(chunk) {
			_, err = w.Write(chunk)
		}
		done <- err
	}))
	resolveAs(t, map[string][]string{"receiver.test": {"127.0.0.1"}})
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	wantSummary(t, r.run(t, r.webhookOptions(true, Webhook{URL: "http://receiver.test:" + port + "/"})), 1, 0, 0, 0)
	select {
	case err := <-done:
		if err == nil {
			t.Error("the receiver wrote all 64 MiB: the answer was read past its bound")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the receiver is still writing")
	}
}

// TestAPostCarriesTheSignatureTheReceiverChecks: over https to a name, the
// body is the notice line, the timestamp the run's clock, and the signature
// the one the receiver computes; it does not verify over another body or
// timestamp.
func TestAPostCarriesTheSignatureTheReceiverChecks(t *testing.T) {
	fastRetries(t)
	rc := &receiver{}
	srv := httptest.NewTLSServer(rc)
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	prior := webhookRoots
	webhookRoots = pool
	t.Cleanup(func() { webhookRoots = prior })
	u, err := url.Parse(srv.URL)
	mustDo(t, err)
	resolveAs(t, map[string][]string{"example.com": {"127.0.0.1"}})
	key := []byte(strings.Repeat("s", MinHMACKeyBytes))
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	wantSummary(t, r.run(t, r.webhookOptions(true, Webhook{URL: "https://example.com:" + u.Port() + "/", HMACKey: key})), 1, 0, 0, 0)
	if rc.hits() != 1 {
		t.Fatalf("the receiver had %d request(s)", rc.hits())
	}
	body, h := rc.bodies[0], rc.headers[0]
	if body != findingLineA+"\n" || h.Get("Content-Type") != "application/json" {
		t.Errorf("posted %q as %q", body, h.Get("Content-Type"))
	}
	ts, sig := h.Get("X-Notice-Timestamp"), h.Get("X-Notice-Signature")
	if ts != "1765000000" || sig != independentSignature(key, ts, body) {
		t.Errorf("timestamp %q, signature %q", ts, sig)
	}
	if err := VerifySignature(key, ts, sig, []byte(body), fixedNow); err != nil {
		t.Errorf("the receiver's check: %v", err)
	}
	if err := VerifySignature(key, "1765000001", sig, []byte(body), fixedNow); !errors.Is(err, ErrSignature) {
		t.Errorf("another timestamp: %v", err)
	}
	if err := VerifySignature(key, ts, sig, []byte(strings.Replace(body, "project-a", "project-b", 1)), fixedNow); !errors.Is(err, ErrSignature) {
		t.Errorf("another body: %v", err)
	}

	webhookRoots = x509.NewCertPool()
	r.write(t, finding(idB, confirmed, alert))
	s := r.run(t, r.webhookOptions(false, Webhook{URL: "https://example.com:" + u.Port() + "/", HMACKey: key}))
	wantSummary(t, s, 0, 1, 1, 0)
	if rc.hits() != 1 {
		t.Errorf("a certificate the roots do not hold was posted to")
	}
}

// TestAWebhookIsRefusedBeforeAnyPost: a URL of another scheme, with a user
// or a fragment, a short signing secret, an Authorization value of two
// lines, and a program beside the webhook are each refused, posting nothing
// and quoting neither the URL nor the credential.
func TestAWebhookIsRefusedBeforeAnyPost(t *testing.T) {
	rc := &receiver{}
	port := serve(t, rc)
	base := "http://127.0.0.1:" + port + "/secret-path"
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	for name, w := range map[string]Webhook{
		"ftp":                     {URL: "ftp://127.0.0.1:" + port + "/secret-path"},
		"a user":                  {URL: "http://user:pw@127.0.0.1:" + port + "/secret-path"},
		"a fragment":              {URL: base + "#frag"},
		"no host":                 {URL: "http:///secret-path"},
		"a 31-byte secret":        {URL: base, HMACKey: []byte(strings.Repeat("s", MinHMACKeyBytes-1))},
		"two lines of credential": {URL: base, Authorization: testCredential + "\r\nX-Other: 1"},
	} {
		_, err := Run(t.Context(), r.webhookOptions(true, w))
		if !errors.Is(err, ErrOptions) || strings.Contains(err.Error(), "secret-path") || strings.Contains(err.Error(), "test-credential") {
			t.Errorf("%s: Run = %v, want ErrOptions quoting nothing", name, err)
		}
	}
	o := r.webhookOptions(true, Webhook{URL: base})
	o.Program = "/bin/true"
	if _, err := Run(t.Context(), o); !errors.Is(err, ErrOptions) {
		t.Errorf("a program beside the webhook: %v", err)
	}
	o = r.webhookOptions(true, Webhook{URL: base})
	o.Format = FormatRecord
	if _, err := Run(t.Context(), o); !errors.Is(err, ErrOptions) {
		t.Errorf("a webhook of record lines: %v", err)
	}
	if rc.hits() != 0 {
		t.Errorf("a refused webhook was posted to %d time(s)", rc.hits())
	}
}

// TestACredentialFileIsJudgedBeforeItIsRead: an owner-only file is read
// with one line ending off; a link to it, a file the group may read, an
// empty one and one past the bound are refused without their content.
func TestACredentialFileIsJudgedBeforeItIsRead(t *testing.T) {
	dir := ownerDir(t)
	write := func(name, body string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		mustDo(t, os.WriteFile(path, []byte(body), 0o600))
		mustDo(t, os.Chmod(path, mode))
		return path
	}
	good := write("good", testCredential+"\r\n", 0o600)
	if got, err := ReadCredential(good); err != nil || string(got) != testCredential {
		t.Fatalf("ReadCredential(owner-only) = %q, %v", got, err)
	}
	link := filepath.Join(dir, "link")
	mustDo(t, os.Symlink(good, link))
	if _, err := ReadCredential(link); !errors.Is(err, ErrCredential) || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("a link to the credential: %v, want it refused as a link", err)
	}
	atBound := write("at-bound", strings.Repeat("c", MaxCredentialBytes), 0o600)
	if _, err := ReadCredential(atBound); err != nil {
		t.Errorf("a credential of %d bytes: %v", MaxCredentialBytes, err)
	}
	for name, path := range map[string]string{
		"a link":                  link,
		"group-readable":          write("group", testCredential, 0o640),
		"empty":                   write("empty", "\n", 0o600),
		"one byte past the bound": write("past", strings.Repeat("c", MaxCredentialBytes+1), 0o600),
		"missing":                 filepath.Join(dir, "none"),
	} {
		_, err := ReadCredential(path)
		if !errors.Is(err, ErrCredential) || strings.Contains(err.Error(), "test-credential") {
			t.Errorf("%s: ReadCredential = %v, want ErrCredential without the content", name, err)
		}
	}
}
