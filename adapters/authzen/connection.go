package authzen

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"
)

// dialled is a connection to the decision point, or to the proxy before it,
// whose close can be waited for.
type dialled struct {
	net.Conn
	once sync.Once
	gone chan struct{}
}

func (d *dialled) Close() error {
	err := d.Conn.Close()
	d.once.Do(func() { close(d.gone) })
	return err
}

// ended waits until the transport has closed d, and closes it at ctx's end.
func (d *dialled) ended(ctx context.Context) {
	select {
	case <-d.gone:
	case <-ctx.Done():
		_ = d.Close()
	}
}

// dialledBy is dial returning a dialled.
func dialledBy(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &dialled{Conn: conn, gone: make(chan struct{})}, nil
	}
}

// connectMargin is how much longer than a question's timeout a connection may
// take to be made and given to a question. With none, the two limits would
// race for the cause of a timeout, and a decision point slower to connect to
// than to answer would never be reached.
const connectMargin = time.Second

// limited is dial with a deadline on the connection, limit after the attempt
// began, which holds until a question is given the connection. The transport
// detaches a dial, and the handshakes after it, from the request they are for,
// so nothing else ends them.
func limited(limit time.Duration, dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		deadline := time.Now().Add(limit)
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	}
}

// under is the dialled connection conn runs over, through each TLS layer, or
// nil.
func under(conn net.Conn) *dialled {
	for {
		switch c := conn.(type) {
		case *dialled:
			return c
		case interface{ NetConn() net.Conn }:
			conn = c.NetConn()
		default:
			return nil
		}
	}
}

// answerBody is an answer's body, and whether it was read to its end.
type answerBody struct {
	io.ReadCloser
	whole bool
}

func (b *answerBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.whole = b.whole || errors.Is(err, io.EOF)
	return n, err
}

// send sends req once and follows no redirect. release lets the answer go,
// and has to be called: for an HTTP/1.1 answer not read to its end it closes
// the body only once the connection is gone, since the transport may
// otherwise read the rest to keep the connection.
func (c *Client) send(req *http.Request) (resp *http.Response, release func(), err error) {
	ctx, cancel := context.WithCancel(req.Context())
	var used atomic.Pointer[dialled]
	resp, err = c.http.RoundTrip(req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(got httptrace.GotConnInfo) {
			conn := under(got.Conn)
			if conn != nil {
				// This fails only on a closed connection, where the question does too.
				_ = conn.SetDeadline(time.Time{})
			}
			used.Store(conn)
		},
	})))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	body := &answerBody{ReadCloser: resp.Body, whole: resp.Body == http.NoBody}
	// After a switch of protocols the body is the connection, and only its
	// close closes it.
	_, switched := resp.Body.(io.Writer)
	resp.Body = body
	return resp, func() {
		defer cancel()
		if resp.ProtoMajor == 1 && !body.whole && !switched {
			cancel()
			if conn := used.Load(); conn != nil {
				conn.ended(req.Context())
			}
		}
		_ = body.Close()
	}, nil
}
