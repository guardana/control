package notifiersuite

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Answer is what the HTTP service says when it takes a message.
type Answer struct {
	Status int
	Body   string
}

// ParseAnswer reads "<status>:<body>", such as "200:ok" or "202:".
func ParseAnswer(s string) (Answer, error) {
	status, body, ok := strings.Cut(s, ":")
	n, err := strconv.Atoi(status)
	if a := (Answer{Status: n, Body: body}); ok && err == nil && a.valid() {
		return a, nil
	}
	return Answer{}, fmt.Errorf("%w: answer %q is not a status from 200 to 299, a colon and a body of at most %d bytes", ErrOptions, s, maxAnswerBody)
}

const maxAnswerBody = 4 << 10

func (a Answer) valid() bool {
	return a.Status >= 200 && a.Status <= 299 && len(a.Body) <= maxAnswerBody
}

const (
	pouredChunk = 32 << 10
	pourPace    = 10 * time.Millisecond
)

// httpStandIn answers the first request on each connection, by hand so that
// it can answer in ways no HTTP server would, and counts those behind it.
type httpStandIn struct {
	*standIn
	target    string
	tls       *tls.Config
	does      behaviour
	status    int
	answer    Answer
	elsewhere string
}

func newHTTPStandIn(ctx context.Context, target string, config *tls.Config, c planned, answer Answer, stalled func()) (*httpStandIn, error) {
	s, err := newStandIn(ctx, stalled)
	if err != nil {
		return nil, err
	}
	return &httpStandIn{standIn: s, target: target, tls: config, does: c.does, status: c.status, answer: answer}, nil
}

func (h *httpStandIn) url() string { return "https://" + h.address() + h.target }

func (h *httpStandIn) take(raw net.Conn) {
	conn := tls.Server(raw, h.tls)
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(io.LimitReader(conn, maxReceived))
	addressed, whole := h.receive(r, conn)
	if !whole {
		return
	}
	var behind sync.WaitGroup
	behind.Go(func() {
		for more := true; more; {
			_, more = h.receive(r, io.Discard)
		}
	})
	if addressed {
		h.respond(conn)
	} else {
		h.reply(conn, http.StatusNotFound, "", "no such address")
	}
	// The program sees the connection close, and what it still sends is read
	// until it closes too or the stand-in stops.
	_ = conn.CloseWrite()
	if tcp, ok := raw.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
	behind.Wait()
}

// receive reads one request and reports whether it posted to the address the
// program was given and whether it came whole. One cut short is not counted
// as sent.
func (h *httpStandIn) receive(r *bufio.Reader, goOn io.Writer) (addressed, whole bool) {
	for {
		next, err := r.Peek(1)
		if err != nil {
			return false, false
		}
		// A server passes over an empty line in front of a request.
		if next[0] != '\r' && next[0] != '\n' {
			break
		}
		_, _ = r.Discard(1)
	}
	h.note(func(s *seen) { s.requests++ })
	req, err := http.ReadRequest(r)
	if err != nil {
		return false, false
	}
	if strings.EqualFold(req.Header.Get("Expect"), "100-continue") {
		if _, err := io.WriteString(goOn, "HTTP/1.1 100 Continue\r\n\r\n"); err != nil {
			return false, false
		}
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return false, false
	}
	addressed = req.Method == http.MethodPost && req.URL.RequestURI() == h.target
	h.note(func(s *seen) {
		s.sent++
		if addressed {
			s.messages = append(s.messages, body)
		}
	})
	return addressed, true
}

func (h *httpStandIn) respond(conn net.Conn) {
	switch h.does {
	case doesStatus:
		// The body is the one of a taken message, so a program that judges
		// the body alone is caught.
		h.reply(conn, h.status, "", h.answer.Body)
	case doesRedirect:
		h.reply(conn, h.status, "Location: "+h.elsewhere+"\r\n", h.answer.Body)
	case doesRetryLater:
		h.reply(conn, http.StatusTooManyRequests, "Retry-After: 3600\r\n", h.answer.Body)
	case doesSilent:
		h.silence()
	case doesDrip:
		h.stalled()
		h.drip(conn)
	case doesClose:
	case doesEndlessBody:
		h.write(conn, h.head("")+"\r\n"+h.answer.Body)
		h.pour(conn, bytes.Repeat([]byte("x"), pouredChunk), pourPace)
	case doesEndlessHeader:
		h.write(conn, h.head(""))
		h.pour(conn, bytes.Repeat([]byte("X-More: "+strings.Repeat("x", 54)+"\r\n"), pouredChunk/64), pourPace)
	default:
		h.reply(conn, h.answer.Status, "", h.answer.Body)
	}
}

func (h *httpStandIn) reply(conn net.Conn, status int, headers, body string) {
	h.write(conn, fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Type: text/plain\r\nConnection: close\r\n%sContent-Length: %d\r\n\r\n%s",
		status, http.StatusText(status), headers, len(body), body))
}

// head begins the answer of a taken message and does not end its headers.
func (h *httpStandIn) head(more string) string {
	return fmt.Sprintf("HTTP/1.1 %d %s\r\nConnection: close\r\n%s", h.answer.Status, http.StatusText(h.answer.Status), more)
}

// write drops its error: a program that went away before its answer is
// judged by what it did, not by what it missed.
func (h *httpStandIn) write(conn net.Conn, text string) { _, _ = io.WriteString(conn, text) }

// drip answers one byte a second, and never a whole head.
func (h *httpStandIn) drip(conn net.Conn) {
	head := h.head("X-Slow: ")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for i := 0; ; i++ {
		next := "x"
		if i < len(head) {
			next = head[i : i+1]
		}
		if _, err := io.WriteString(conn, next); err != nil {
			return
		}
		select {
		case <-h.done:
			return
		case <-tick.C:
		}
	}
}
