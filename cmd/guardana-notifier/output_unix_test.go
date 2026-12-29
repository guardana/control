//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/notice"
)

// brokenPipe is the end to write of a pipe whose reader is gone.
func brokenPipe(t *testing.T) *os.File {
	t.Helper()
	r, w := pipe(t)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return w
}

// fullPipe is the end to write of a pipe with no room, which stays open and
// which nobody reads.
func fullPipe(t *testing.T) *os.File {
	t.Helper()
	_, w := pipe(t)
	for _, chunk := range []int{1 << 20, 1} {
		if err := w.SetWriteDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(make([]byte, chunk)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("the pipe took %d byte(s) more: %v", chunk, err)
		}
	}
	return w
}

func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Close(), w.Close() })
	return r, w
}

// TestAnOutputNobodyReadsChangesNoStatus runs the built program, since only a
// process's own standard output can end it: notify hands a notice over again
// after any status but 0.
func TestAnOutputNobodyReadsChangesNoStatus(t *testing.T) {
	t.Parallel()
	binary := filepath.Join(t.TempDir(), "notifier")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".") //nolint:gosec // G204: a path of this test's own
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	const limit, guard = 3 * time.Second, time.Minute
	for name, c := range map[string]struct {
		status         int
		stdout, stderr func(*testing.T) *os.File
		limit          time.Duration
		want           int
	}{
		"taken, and the reader of standard output is gone":    {http.StatusOK, brokenPipe, nil, limit, 0},
		"taken, and nobody drains a full standard output":     {http.StatusOK, fullPipe, nil, limit, 0},
		"taken, and the limit is far above notify's own":      {http.StatusOK, fullPipe, nil, guard, 0},
		"not taken, and the reader of standard error is gone": {http.StatusInternalServerError, nil, brokenPipe, limit, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var answered atomic.Int64
			hook := newSlackHook(t, func(w http.ResponseWriter, r *http.Request) {
				answered.Store(time.Now().UnixNano())
				slackSays(c.status, "ok")(w, r)
			})
			urlFile := written(t, hook.URL+slackPath+"\n", 0o600)
			ctx, cancel := context.WithTimeout(t.Context(), guard)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "slack", "--url-file", urlFile, "--timeout", c.limit.String()) //nolint:gosec // G204: the binary built above
			cmd.Stdin = strings.NewReader(heldLine)
			if c.stdout != nil {
				cmd.Stdout = c.stdout(t)
			}
			if c.stderr != nil {
				cmd.Stderr = c.stderr(t)
			}
			if err := cmd.Run(); cmd.ProcessState == nil {
				t.Fatal(err)
			}
			if took := time.Since(time.Unix(0, answered.Load())); took > guard/4 {
				t.Errorf("it ended %s after its service answered, with %s for it all; %d post(s)", took, c.limit, hook.messages.Load())
			} else if cmd.ProcessState.ExitCode() != c.want || hook.messages.Load() != 1 {
				t.Errorf("%s, %d post(s); want exit status %d and one", cmd.ProcessState, hook.messages.Load(), c.want)
			}
		})
	}
}

// slowWriter takes a line only after a long while.
type slowWriter time.Duration

func (s slowWriter) Write([]byte) (int, error) {
	time.Sleep(time.Duration(s))
	return 0, errors.New("closed")
}

// TestTheTimeLimitCoversTheAcceptedLine: a writer that takes nothing is left
// at the limit, and a message taken only as the limit passes is still said.
func TestTheTimeLimitCoversTheAcceptedLine(t *testing.T) {
	p, _ := probe("accepted", nil)
	began := time.Now()
	if code := p.run(t.Context(), []string{"--timeout", "1s"}, strings.NewReader(heldLine), slowWriter(20*time.Second), io.Discard); code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
	if took := time.Since(began); took < time.Second || took > 15*time.Second {
		t.Errorf("a writer that takes nothing was left after %s, want 1s", took)
	}
	p = takenAtTheLimit()
	var stdout bytes.Buffer
	if code := p.run(t.Context(), []string{"--timeout", "50ms"}, strings.NewReader(heldLine), &stdout, io.Discard); code != 0 || stdout.String() != "accepted late\n" {
		t.Errorf("taken at the limit: exit %d, stdout %q", code, stdout.String())
	}
}

// TestTheAcceptedLineIsGivenUpSoon: a program left writing it for its whole
// limit is killed by a notify whose own is lower, and its message sent again.
func TestTheAcceptedLineIsGivenUpSoon(t *testing.T) {
	for name, c := range map[string]struct {
		limit         string
		answers, want time.Duration
	}{
		"a second after it was taken":      {"20s", 500 * time.Millisecond, 1600 * time.Millisecond},
		"at a limit that leaves no second": {"800ms", 500 * time.Millisecond, 900 * time.Millisecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			p := program{name: "probe", declare: func(*flag.FlagSet) prepareFunc {
				return func(common) (sendFunc, error) {
					return func(context.Context, notice.Notice) (string, error) {
						time.Sleep(c.answers)
						return "accepted", nil
					}, nil
				}
			}}
			began := time.Now()
			code := p.run(t.Context(), []string{"--timeout", c.limit}, strings.NewReader(heldLine), slowWriter(time.Minute), io.Discard)
			if took := time.Since(began); code != 0 || took != c.want {
				t.Errorf("%s: exit %d after %s, want 0 after %s", name, code, took, c.want)
			}
			// The bubble ends once the write that was given up returned.
			time.Sleep(time.Minute)
		})
	}
}

// takenAtTheLimit is a program whose service answers only once the time is
// up.
func takenAtTheLimit() program {
	return program{name: "probe", declare: func(*flag.FlagSet) prepareFunc {
		return func(common) (sendFunc, error) {
			return func(ctx context.Context, _ notice.Notice) (string, error) {
				<-ctx.Done()
				return "accepted late", nil
			}, nil
		}
	}}
}
