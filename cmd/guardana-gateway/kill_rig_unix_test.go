//go:build unix

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// cutBound ends a wait that would never end. It is no measure of speed: a
// plane answers every wait here in a fraction of a second, so a machine
// hundreds of times slower still passes, and what runs out is a wait nothing
// will end.
const cutBound = 2 * time.Minute

// cutMargin is what a wait leaves of the test binary's own time, so that one
// that runs out fails its case, prints the plane's log and kills the plane
// before the binary's timeout ends them all with neither.
const cutMargin = 15 * time.Second

// begunWait is a wait that had time to begin: whose it was, and for what.
type begunWait struct {
	in, what string
	at       time.Time
}

// lastBegun is the latest of them, which a wait left with no time names.
var lastBegun atomic.Pointer[begunWait]

// waitBound is how long a wait of t for what may take. Where the binary's time
// is gone it fails t, saying so and naming the last wait that had some.
func waitBound(t *testing.T, what string) time.Duration {
	t.Helper()
	bound, now := cutBound, time.Now()
	if deadline, set := t.Deadline(); set {
		var err error
		if bound, err = boundWithin(deadline.Sub(now), what, lastBegun.Load(), now); err != nil {
			t.Fatal(err)
		}
	}
	lastBegun.Store(&begunWait{in: t.Name(), what: what, at: now})
	return bound
}

// boundWithin is how long a wait for what may take at now in a binary with left
// to run, and an error where that is no time at all. last is the wait begun
// before it, if there was one.
func boundWithin(left time.Duration, what string, last *begunWait, now time.Time) (time.Duration, error) {
	if left > cutMargin {
		return min(cutBound, left-cutMargin), nil
	}
	const says = "the test binary's time ran out before the wait for %s began"
	if last == nil {
		return 0, fmt.Errorf(says, what)
	}
	return 0, fmt.Errorf(says+"; the last wait to begin was %s's, for %s, %s ago",
		what, last.in, last.what, now.Sub(last.at).Round(time.Second))
}

// cutPlane is a gateway process and what it wrote, read off its pipe.
type cutPlane struct {
	cmd *exec.Cmd
	log *cutLog
	// ended takes the process's end once its pipe is drained.
	ended chan error
	dead  bool
}

// cutLog is the lines a process wrote so far.
type cutLog struct {
	mu    sync.Mutex
	lines []string
	// grew holds a token when lines were added since the last look.
	grew chan struct{}
}

func (l *cutLog) add(line string) {
	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()
	select {
	case l.grew <- struct{}{}:
	default:
	}
}

func (l *cutLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// await takes one value from ch, or fails naming what it waited for.
func await[T any](t *testing.T, ch <-chan T, what string, log *cutLog) T {
	t.Helper()
	v, err := awaitFor(waitBound(t, what), ch, what, log)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func awaitFor[T any](bound time.Duration, ch <-chan T, what string, log *cutLog) (v T, err error) {
	select {
	case v = <-ch:
		return v, nil
	case <-time.After(bound):
		return v, ranOut(bound, what, log)
	}
}

func ranOut(bound time.Duration, what string, log *cutLog) error {
	return fmt.Errorf("waited %s for %s; the plane wrote:\n%s", bound, what, log)
}

// startCutPlane starts a plane process that kills itself at the point at.
func (tr tree) startCutPlane(t *testing.T, at string) *cutPlane {
	t.Helper()
	return tr.startLogged(t, "TestAPlaneKilledInsideAResumeRunsItsCallAtMostOnce", planeCutAt+"="+at)
}

// startAfterCut starts the plane that comes back, which is `run` as it is.
func (tr tree) startAfterCut(t *testing.T) *cutPlane {
	t.Helper()
	return tr.startLogged(t, "TestHelperServesAPlane")
}

// startLogged runs the one test named as a plane process over tr.
func (tr tree) startLogged(t *testing.T, test string, env ...string) *cutPlane {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$", "-test.timeout=5m") //nolint:gosec // G204: the test binary's own path and its own flags
	cmd.Env = append(append(os.Environ(), helperConfig+"="+tr.config), env...)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the plane: %v", err)
	}
	_ = w.Close()
	c := &cutPlane{cmd: cmd, log: &cutLog{grew: make(chan struct{}, 1)}, ended: make(chan error, 1)}
	go func() {
		defer func() { _ = r.Close() }()
		for in := bufio.NewReader(r); ; {
			line, err := in.ReadString('\n')
			if line != "" {
				c.log.add(strings.TrimSuffix(line, "\n"))
			}
			if err != nil {
				c.ended <- cmd.Wait()
				return
			}
		}
	}()
	t.Cleanup(func() {
		if !c.dead {
			_ = cmd.Process.Kill()
			<-c.ended
		}
	})
	return c
}

// line waits for the first line the plane wrote holding says.
func (c *cutPlane) line(t *testing.T, says string) string {
	t.Helper()
	line, err := c.lineWithin(waitBound(t, lineWith(says)), says)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func lineWith(says string) string { return fmt.Sprintf("a line with %q", says) }

func (c *cutPlane) lineWithin(bound time.Duration, says string) (string, error) {
	late := time.After(bound)
	for {
		for _, line := range strings.Split(c.log.String(), "\n") {
			if strings.Contains(line, says) {
				return line, nil
			}
		}
		select {
		case <-c.log.grew:
		case err := <-c.ended:
			c.dead = true
			return "", fmt.Errorf("the plane ended with %s before it wrote a line with %q:\n%s", fmt.Sprint(err), says, c.log)
		case <-late:
			return "", ranOut(bound, lineWith(says), c.log)
		}
	}
}

// agent is an agent connected to the address the plane says it listens on.
func (c *cutPlane) agent(t *testing.T) *sdk.ClientSession {
	t.Helper()
	const says = "listening for agents on "
	_, address, _ := strings.Cut(c.line(t, says), says)
	// The session outlives the connect, so only the connect is bounded.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bound := waitBound(t, "an agent to connect")
	late := time.AfterFunc(bound, cancel)
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "agent-a", Version: "0"}, nil).Connect(ctx,
		&sdk.StreamableClientTransport{Endpoint: "http://" + strings.TrimSpace(address)},
		&sdk.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if !late.Stop() {
		t.Fatal(ranOut(bound, "an agent to connect", c.log))
	}
	if err != nil {
		t.Fatalf("connecting to the plane: %v\n%s", err, c.log)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// transferParams is the one call every case makes, so each is a retry of the
// one before it.
func transferParams() *sdk.CallToolParams {
	return &sdk.CallToolParams{Name: toolTransfer, Arguments: map[string]any{"account": accountArg, "tag": "a"}}
}

// transfer makes that call and returns the plane's answer.
func (c *cutPlane) transfer(t *testing.T, cs *sdk.ClientSession) *sdk.CallToolResult {
	t.Helper()
	bound := waitBound(t, "the plane to answer a call")
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	res, err := cs.CallTool(ctx, transferParams())
	if ctx.Err() != nil {
		t.Fatal(ranOut(bound, "the plane to answer a call", c.log))
	}
	if err != nil {
		t.Fatalf("the plane answered an error instead of a result: %v\n%s", err, c.log)
	}
	return res
}

// TestAWaitLeftWithNoTimeSaysSo: no wait outlasts the binary it runs in, and one
// left with no time says that and not that it waited, naming the last wait that
// began.
func TestAWaitLeftWithNoTimeSaysSo(t *testing.T) {
	began := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	now := began.Add(time.Minute + 400*time.Millisecond)
	for left, want := range map[time.Duration]time.Duration{
		10 * time.Minute: 2 * time.Minute, 45 * time.Second: 30 * time.Second, 16 * time.Second: time.Second,
	} {
		if got, err := boundWithin(left, "a line", nil, now); got != want || err != nil {
			t.Errorf("a wait in a binary with %s left takes %s, %v; want %s", left, got, err, want)
		}
	}
	for want, last := range map[string]*begunWait{
		"the test binary's time ran out before the wait for a line began":                                                                     nil,
		"the test binary's time ran out before the wait for a line began; the last wait to begin was TestSlow/one's, for an answer, 1m0s ago": {"TestSlow/one", "an answer", began},
	} {
		if bound, err := boundWithin(15*time.Second, "a line", last, now); err == nil || err.Error() != want {
			t.Errorf("a wait with no time left takes %s, %v; want the error %q", bound, err, want)
		}
	}
}

// TestAWaitThatNeverEndsFailsItsOwnCase: a wait on a running plane for what
// never comes runs out with an error naming it and carrying the plane's log,
// for a line and for a channel, and a case that ends then leaves no plane
// behind.
func TestAWaitThatNeverEndsFailsItsOwnCase(t *testing.T) {
	tr := newTree(t)
	tr.fileProvider(t)
	tr.approveConfiguration(t, newAcceptingCollector(t).url)
	var c *cutPlane
	if !t.Run("the waits", func(t *testing.T) {
		c = tr.startAfterCut(t)
		c.line(t, "listening for agents on ")
		_, line := c.lineWithin(time.Millisecond, "a line no plane writes")
		_, value := awaitFor(time.Millisecond, make(chan int), "a value nobody sends", c.log)
		for what, err := range map[string]error{"a line no plane writes": line, "a value nobody sends": value} {
			if err == nil || !strings.Contains(err.Error(), what) || !strings.Contains(err.Error(), "listening for agents on ") {
				t.Errorf("a wait for %s ended with %v, want an error naming it with the plane's log", what, err)
			}
		}
	}) {
		return
	}
	if c.cmd.ProcessState == nil {
		t.Error("the case ended and its plane is running still")
	}
}
