//go:build unix

package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// cutBound ends a wait that would never end. It is no measure of speed: every
// wait here is on a pipe or a channel, and one that runs out fails its case
// with what it waited for.
const cutBound = 10 * time.Minute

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
func await[T any](t *testing.T, ch <-chan T, what string, log *cutLog) (v T) {
	t.Helper()
	select {
	case v = <-ch:
	case <-time.After(cutBound):
		t.Fatalf("waited %s for %s; the plane wrote:\n%s", cutBound, what, log)
	}
	return v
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
	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$", "-test.timeout=1h") //nolint:gosec // G204: the test binary's own path and its own flags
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
	for {
		for _, line := range strings.Split(c.log.String(), "\n") {
			if strings.Contains(line, says) {
				return line
			}
		}
		select {
		case <-c.log.grew:
		case err := <-c.ended:
			c.dead = true
			t.Fatalf("the plane ended with %v before it wrote a line with %q:\n%s", err, says, c.log)
		case <-time.After(cutBound):
			t.Fatalf("waited %s for a line with %q; the plane wrote:\n%s", cutBound, says, c.log)
		}
	}
}

// agent is an agent connected to the address the plane says it listens on.
func (c *cutPlane) agent(t *testing.T) *sdk.ClientSession {
	t.Helper()
	const says = "listening for agents on "
	_, address, _ := strings.Cut(c.line(t, says), says)
	ctx, cancel := context.WithTimeout(context.Background(), cutBound)
	t.Cleanup(cancel)
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "agent-a", Version: "0"}, nil).Connect(ctx,
		&sdk.StreamableClientTransport{Endpoint: "http://" + strings.TrimSpace(address)},
		&sdk.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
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

// transferWithin makes that call and returns the plane's answer.
func transferWithin(t *testing.T, cs *sdk.ClientSession) *sdk.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cutBound)
	defer cancel()
	res, err := cs.CallTool(ctx, transferParams())
	if err != nil {
		t.Fatalf("the plane answered an error instead of a result: %v", err)
	}
	return res
}
