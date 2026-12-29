package notifiersuite

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"time"
)

// certificates are one run's own: an authority the program is told to trust,
// and a server certificate for each way a stand-in presents itself. The keys
// stay in memory; only the trusted authority's certificate is written.
type certificates struct {
	trusted []byte
	served  map[behaviour]tls.Certificate
}

// config is the TLS side of a stand-in that behaves as does.
func (c certificates) config(does behaviour) *tls.Config {
	served, ok := c.served[does]
	if !ok {
		served = c.served[doesTake]
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{served}, NextProtos: []string{"http/1.1"}}
}

type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCertificates(now time.Time) (certificates, error) {
	trusted, err := newAuthority("notifier suite authority", now)
	if err != nil {
		return certificates{}, err
	}
	stranger, err := newAuthority("notifier suite stranger", now)
	if err != nil {
		return certificates{}, err
	}
	here := []net.IP{net.IPv4(127, 0, 0, 1)}
	day := 24 * time.Hour
	c := certificates{
		trusted: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: trusted.cert.Raw}),
		served:  map[behaviour]tls.Certificate{},
	}
	for _, s := range []struct {
		does   behaviour
		signer authority
		ips    []net.IP
		names  []string
		until  time.Time
	}{
		{doesTake, trusted, here, []string{"localhost"}, now.Add(day)},
		{doesUnknownAuthority, stranger, here, []string{"localhost"}, now.Add(day)},
		{doesOtherName, trusted, nil, []string{"other.invalid"}, now.Add(day)},
		{doesExpired, trusted, here, []string{"localhost"}, now.Add(-day)},
	} {
		if c.served[s.does], err = s.signer.issue(s.ips, s.names, now.Add(-2*day), s.until); err != nil {
			return certificates{}, err
		}
	}
	return c, nil
}

func newAuthority(name string, now time.Time) (authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return authority{}, fmt.Errorf("making an authority: %w", err)
	}
	template := &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-72 * time.Hour), NotAfter: now.Add(72 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	cert, err := sign(template, template, &key.PublicKey, key)
	return authority{cert, key}, err
}

func (a authority) issue(ips []net.IP, names []string, from, until time.Time) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("making a certificate: %w", err)
	}
	cert, err := sign(&x509.Certificate{
		Subject: pkix.Name{CommonName: names[0]}, NotBefore: from, NotAfter: until, IPAddresses: ips, DNSNames: names,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, a.cert, &key.PublicKey, a.key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{cert.Raw}, PrivateKey: key, Leaf: cert}, nil
}

func sign(template, parent *x509.Certificate, public *ecdsa.PublicKey, signer *ecdsa.PrivateKey) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, fmt.Errorf("signing a certificate: %w", err)
	}
	template.SerialNumber = serial.Add(serial, big.NewInt(1))
	der, err := x509.CreateCertificate(rand.Reader, template, parent, public, signer)
	if err != nil {
		return nil, fmt.Errorf("signing a certificate: %w", err)
	}
	return x509.ParseCertificate(der)
}
