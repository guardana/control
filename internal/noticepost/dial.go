package noticepost

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
)

// maxHeaderBytes bounds the headers of an answer.
const maxHeaderBytes = 16 << 10

// Lookup resolves a host name to its addresses.
type Lookup func(ctx context.Context, host string) ([]netip.Addr, error)

// Dialer opens the connections notices are posted through, each to an
// address it judged itself.
type Dialer struct {
	plain  bool
	lookup Lookup
	roots  *x509.CertPool
}

// Option replaces one of a Dialer's defaults.
type Option func(*Dialer)

// WithLookup resolves host names through lookup; nil is the system's
// resolver.
func WithLookup(lookup Lookup) Option { return func(d *Dialer) { d.lookup = lookup } }

// WithRoots holds the certificate of a peer of Transport to roots; nil is
// the system's.
func WithRoots(roots *x509.CertPool) Option { return func(d *Dialer) { d.roots = roots } }

// NewDialer is a dialer whose connections carry plain text when plain, which
// it then opens to a loopback address only.
func NewDialer(plain bool, options ...Option) *Dialer {
	d := &Dialer{plain: plain}
	for _, option := range options {
		option(d)
	}
	return d
}

// Transport posts over d's connections, a fresh one for each request. It
// takes no proxy from the environment, speaks TLS 1.2 or later to an https
// URL, and reads at most 16 KiB of an answer's headers. A plain d goes with
// an http URL.
func (d *Dialer) Transport() *http.Transport {
	return &http.Transport{
		Proxy:                  nil,
		DialContext:            d.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: d.roots},
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxHeaderBytes,
	}
}

// DialContext resolves the address itself and dials only an address it has
// judged, so the name is never what is judged. In plain text every address
// the name resolves to must be loopback, and the dialer's Control holds the
// address actually dialled to the same rule. A refusal is ErrNotLoopback.
func (d *Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := d.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		if d.plain && !a.Unmap().IsLoopback() {
			return nil, fmt.Errorf("%w: %s resolves to %s", ErrNotLoopback, host, a)
		}
	}
	nd := net.Dialer{Control: func(_, dialled string, _ syscall.RawConn) error {
		return judgeDialled(d.plain, dialled)
	}}
	var errs []error
	for _, a := range addrs {
		conn, err := nd.DialContext(ctx, network, net.JoinHostPort(a.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

func (d *Dialer) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	lookup := d.lookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs, err := lookup(ctx, host)
	if err == nil && len(addrs) == 0 {
		err = fmt.Errorf("%s resolves to no address", host)
	}
	return addrs, err
}

func judgeDialled(plain bool, dialled string) error {
	if !plain {
		return nil
	}
	host, _, err := net.SplitHostPort(dialled)
	if err != nil {
		return err
	}
	a, err := netip.ParseAddr(host)
	if err != nil || !a.Unmap().IsLoopback() {
		return fmt.Errorf("%w: %s", ErrNotLoopback, dialled)
	}
	return nil
}
