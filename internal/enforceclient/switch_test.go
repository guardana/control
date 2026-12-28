package enforceclient_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	"github.com/guardana/control/internal/enforceclient"
)

// holding is a receiver that answers the nth request with raw[n] as it stands
// and then holds the connection open.
type holding struct {
	mu    sync.Mutex
	raw   []string
	paths []string
	conns []net.Conn
}

func hold(t *testing.T, raw ...string) (*holding, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ecl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	h := &holding{raw: raw}
	t.Cleanup(func() {
		_ = ln.Close()
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, c := range h.conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			h.mu.Lock()
			h.conns = append(h.conns, conn)
			h.mu.Unlock()
			go h.answer(conn)
		}
	}()
	return h, socket
}

func (h *holding) answer(conn net.Conn) {
	req, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil {
		return
	}
	if _, err := io.Copy(io.Discard, req.Body); err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.paths = append(h.paths, req.URL.Path)
	if n := len(h.paths); n <= len(h.raw) {
		_, _ = io.WriteString(conn, h.raw[n-1])
	}
}

func (h *holding) got() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.paths)
}

// within is what f returns, unless that takes 10 seconds.
func within(t *testing.T, f func() (enforceclient.Answer, error)) (enforceclient.Answer, error) {
	t.Helper()
	var a enforceclient.Answer
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		a, err = f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting 10 s after an answer that switched protocols")
	}
	return a, err
}

// The transport hands the connection of a 101 over and watches it no longer,
// so neither the timeout nor the caller's context ends a read of it.
func TestAnAnswerThatSwitchesProtocolsEndsTheWait(t *testing.T) {
	const (
		admit, complete, abort = enforceclient.PathAdmit, enforceclient.PathComplete, enforceclient.PathAbort
		blocked, executed      = enforcev1.Outcome_OUTCOME_BLOCK, enforcev1.Outcome_OUTCOME_EXECUTE
		bare                   = "HTTP/1.1 101 Switching Protocols\r\n\r\n"
		held                   = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: x\r\nConnection: Upgrade\r\n\r\n"
	)
	executes := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(execute), execute)
	ctx, args := context.Background(), []byte(`{"a":1}`)
	unsent := func(context.Context, []byte) (enforceclient.Result, error) {
		return enforceclient.Result{}, enforceclient.ErrNotSent
	}
	for _, tc := range []struct {
		name    string
		before  []string
		does    func(*testing.T, *enforceclient.Client) (enforceclient.Answer, error)
		paths   []string
		outcome enforcev1.Outcome
		ran     bool
		aborts  bool
	}{
		{"admit", nil, func(t *testing.T, c *enforceclient.Client) (enforceclient.Answer, error) {
			a, adm, cause, err := c.Admit(ctx, "t", args, "", enforceclient.CarryAuthorized)
			if adm.Handle != "" || adm.Authorized != nil || cause != noCause {
				t.Errorf("Admit handed out %+v, cause %s", adm, cause)
			}
			return a, err
		}, []string{admit}, blocked, false, false},
		{"complete", nil, func(_ *testing.T, c *enforceclient.Client) (enforceclient.Answer, error) {
			ending, err := c.Complete(ctx, "h-1", args, enforceclient.Result{Status: success}, nil)
			return enforceclient.Answer{Ending: ending}, err
		}, []string{complete}, 0, false, false},
		{"abort", nil, func(_ *testing.T, c *enforceclient.Client) (enforceclient.Answer, error) {
			ending, err := c.Abort(ctx, "h-1", notSentCause)
			return enforceclient.Answer{Ending: ending}, err
		}, []string{abort}, 0, false, false},
		{"a call as it admits", nil, func(t *testing.T, c *enforceclient.Client) (enforceclient.Answer, error) {
			return c.Call(ctx, "t", args, untouched(t))
		}, []string{admit}, blocked, false, false},
		{"a call as it completes", []string{executes}, func(_ *testing.T, c *enforceclient.Client) (enforceclient.Answer, error) {
			return c.Call(ctx, "t", args, succeed)
		}, []string{admit, complete}, executed, true, false},
		{"a call as it aborts", []string{executes}, func(_ *testing.T, c *enforceclient.Client) (enforceclient.Answer, error) {
			return c.Call(ctx, "t", args, unsent)
		}, []string{admit, abort}, executed, false, true},
	} {
		for name, raw := range map[string]string{
			"held":                     held,
			"with an EXECUTE after it": held + execute,
			"that names no protocol":   bare,
		} {
			t.Run(tc.name+" "+name, func(t *testing.T) {
				h, socket := hold(t, append(slices.Clone(tc.before), raw)...)
				c := client(t, socket, time.Minute)
				a, err := within(t, func() (enforceclient.Answer, error) { return tc.does(t, c) })
				if !errors.Is(err, enforceclient.ErrTransport) || errors.Is(err, enforceclient.ErrAborted) != tc.aborts {
					t.Fatalf("%v; want ErrTransport, and ErrAborted %v", err, tc.aborts)
				}
				if a.Ran != tc.ran || a.Ending != enforcev1.Ending_ENDING_UNSPECIFIED || a.Outcome != tc.outcome {
					t.Fatalf("%+v; want ran %v, outcome %s and no ending", a, tc.ran, tc.outcome)
				}
				if got := h.got(); !slices.Equal(got, tc.paths) {
					t.Fatalf("requests to %v, want %v and nothing sent again", got, tc.paths)
				}
			})
		}
	}
}
