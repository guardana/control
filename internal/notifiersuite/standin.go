package notifiersuite

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Service is the kind of server a program sends to.
type Service string

// The services a stand-in exists for.
const (
	HTTP Service = "http"
	SMTP Service = "smtp"
)

// behaviour is what a stand-in does with a program.
type behaviour string

const (
	doesTake             behaviour = "take"
	doesUnknownAuthority behaviour = "unknown-authority"
	doesOtherName        behaviour = "other-name"
	doesExpired          behaviour = "expired"

	doesStatus        behaviour = "status"
	doesRedirect      behaviour = "redirect"
	doesRetryLater    behaviour = "retry-later"
	doesSilent        behaviour = "silent"
	doesDrip          behaviour = "drip"
	doesClose         behaviour = "close"
	doesEndlessBody   behaviour = "endless-body"
	doesEndlessHeader behaviour = "endless-header"

	doesNoStartTLS       behaviour = "no-starttls"
	doesRefuseLogin      behaviour = "refuse-login"
	doesRefuseRecipient  behaviour = "refuse-recipient"
	doesRefuseMessage    behaviour = "refuse-message"
	doesSilentAfterDot   behaviour = "silent-after-message"
	doesEndlessGreetings behaviour = "endless-greeting"
)

// behaviours are what each service's stand-in can do, and whether its case
// states a status.
var behaviours = map[Service]map[behaviour]bool{
	HTTP: {doesTake: false, doesUnknownAuthority: false, doesOtherName: false, doesExpired: false,
		doesStatus: true, doesRedirect: true, doesRetryLater: false, doesSilent: false, doesDrip: false,
		doesClose: false, doesEndlessBody: false, doesEndlessHeader: false},
	SMTP: {doesTake: false, doesUnknownAuthority: false, doesOtherName: false, doesExpired: false,
		doesNoStartTLS: false, doesRefuseLogin: false, doesRefuseRecipient: false, doesRefuseMessage: false,
		doesSilentAfterDot: false, doesEndlessGreetings: false},
}

// badCertificate reports whether a program must refuse to speak to a server
// that behaves as b.
func (b behaviour) badCertificate() bool {
	return b == doesUnknownAuthority || b == doesOtherName || b == doesExpired
}

const (
	// maxReceived bounds what a stand-in reads from one connection.
	maxReceived = 8 << 20
	// settle bounds how long a stand-in reads on once the program is gone:
	// only what a process that left the program's group still sends can take
	// it that long.
	settle = 5 * time.Second
)

// seen is what reached a stand-in.
type seen struct {
	connections int
	// requests counts what was asked of the server after its certificate was
	// accepted: an HTTP request, or an SMTP command inside TLS.
	requests int
	// messages are the messages received whole, taken or not.
	messages [][]byte
	// sent counts what came whole: a mail, or an HTTP request whatever its
	// method and address.
	sent int
	// clear is set by a login or a part of a message sent outside TLS.
	clear bool
}

// standIn is a server on a loopback port the kernel picked.
type standIn struct {
	listener net.Listener
	serve    func(net.Conn)
	// stalled is told once the server has begun to keep the program waiting.
	stalled func()
	done    chan struct{}
	loop    chan struct{}

	mu       sync.Mutex
	arrived  *sync.Cond
	open     map[string]net.Conn
	loopErr  error
	seen     seen
	handlers sync.WaitGroup
}

func newStandIn(ctx context.Context, stalled func()) (*standIn, error) {
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("starting a stand-in: %w", err)
	}
	s := &standIn{listener: listener, stalled: stalled, done: make(chan struct{}), loop: make(chan struct{}), open: map[string]net.Conn{}}
	s.arrived = sync.NewCond(&s.mu)
	return s, nil
}

func (s *standIn) address() string { return s.listener.Addr().String() }

func (s *standIn) start(serve func(net.Conn)) {
	s.serve = serve
	go func() {
		defer close(s.loop)
		for {
			conn, err := s.listener.Accept()
			s.mu.Lock()
			if err != nil {
				s.loopErr = err
				s.arrived.Broadcast()
				s.mu.Unlock()
				return
			}
			s.open[conn.RemoteAddr().String()] = conn
			s.seen.connections++
			s.arrived.Broadcast()
			s.mu.Unlock()
			s.handlers.Go(func() {
				defer func() { _ = conn.Close() }()
				s.serve(conn)
			})
		}
	}()
}

// stop ends the stand-in and says what reached it. Connections are accepted
// in the order they were made, so once a connection of its own is accepted
// every one the program made is counted, a program that already exited
// included.
func (s *standIn) stop(ctx context.Context) (seen, error) {
	var dialer net.Dialer
	last, err := dialer.DialContext(ctx, "tcp4", s.address())
	if err == nil {
		s.mu.Lock()
		for s.open[last.LocalAddr().String()] == nil && s.loopErr == nil {
			s.arrived.Wait()
		}
		s.seen.connections--
		err = s.loopErr
		s.mu.Unlock()
		err = errors.Join(err, last.Close())
	}
	close(s.done)
	err = errors.Join(err, s.listener.Close())
	<-s.loop
	s.mu.Lock()
	for _, conn := range s.open {
		// A closed connection refuses a deadline and needs none.
		if err := conn.SetDeadline(time.Now().Add(settle)); err != nil && !errors.Is(err, net.ErrClosed) {
			_ = conn.Close()
		}
	}
	s.mu.Unlock()
	s.handlers.Wait()
	if err != nil {
		return seen{}, fmt.Errorf("counting what reached a stand-in: %w", err)
	}
	return s.seen, nil
}

func (s *standIn) note(change func(*seen)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.seen)
}

// silence answers nothing until the stand-in stops.
func (s *standIn) silence() {
	s.stalled()
	<-s.done
}

// pour writes chunk again and again until the stand-in stops or the program
// goes away, at a pace that cannot fill the memory of a program that keeps
// all of it before its limit.
func (s *standIn) pour(w io.Writer, chunk []byte, pace time.Duration) {
	tick := time.NewTicker(pace)
	defer tick.Stop()
	for {
		if _, err := w.Write(chunk); err != nil {
			return
		}
		select {
		case <-s.done:
			return
		case <-tick.C:
		}
	}
}
