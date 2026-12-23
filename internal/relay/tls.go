package relay

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Certs makes the certificates Afterlife shows to gadgets.
//
// They are signed by nobody anyone trusts. That works for gadgets that never
// check, which is most cheap ones. A gadget that does check will refuse, and
// Afterlife then leaves it alone: it does not try to get around the check.
type Certs struct {
	mu   sync.Mutex
	keys []crypto.Signer // one RSA for old gadgets, one ECDSA for small ones
	made map[string][]tls.Certificate
}

// NewCerts loads the keys kept in a folder, or makes them. An empty folder
// name keeps them in memory only.
func NewCerts(dir string) (*Certs, error) {
	c := &Certs{made: map[string][]tls.Certificate{}}
	file := filepath.Join(dir, "gadget-keys.pem")
	if dir != "" {
		if b, err := os.ReadFile(file); err == nil {
			for block, rest := pem.Decode(b); block != nil; block, rest = pem.Decode(rest) {
				if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
					if s, ok := k.(crypto.Signer); ok {
						c.keys = append(c.keys, s)
					}
				}
			}
			if len(c.keys) == 2 {
				return c, nil
			}
		}
	}
	small, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	c.keys = []crypto.Signer{small}
	if dir == "" {
		return c, nil
	}
	big, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	c.keys = append(c.keys, big)
	var out []byte
	for _, k := range c.keys {
		b, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return nil, err
		}
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b})...)
	}
	return c, os.WriteFile(file, out, 0o600)
}

// forName makes certificates for one server name. They are valid for so long
// because many gadgets do not know what day it is.
func (c *Certs) forName(name string) ([]tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if have := c.made[name]; have != nil {
		return have, nil
	}
	t := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(2049, 12, 31, 0, 0, 0, 0, time.UTC),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip, err := netip.ParseAddr(name); err == nil {
		t.IPAddresses = []net.IP{ip.AsSlice()}
	} else {
		t.DNSNames = []string{name}
	}
	var out []tls.Certificate
	for _, k := range c.keys {
		der, err := x509.CreateCertificate(rand.Reader, t, t, k.Public(), k)
		if err != nil {
			return nil, err
		}
		out = append(out, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k})
	}
	if len(c.made) > 1000 {
		clear(c.made)
	}
	c.made[name] = out
	return out, nil
}

// config is how Afterlife talks TLS with a gadget. Old gadgets only know old
// ciphers; this connection never leaves the home.
func (c *Certs) config(name string, protocols []string) (*tls.Config, error) {
	list, err := c.forName(name)
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: list, MinVersion: tls.VersionTLS10, CipherSuites: allCiphers, NextProtos: protocols}, nil
}

var allCiphers = func() (out []uint16) {
	for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		out = append(out, s.ID)
	}
	return out
}()

// early is a connection whose first bytes have already been read.
type early struct {
	net.Conn
	first []byte
}

func (e *early) Read(b []byte) (int, error) {
	if len(e.first) > 0 {
		n := copy(b, e.first)
		e.first = e.first[n:]
		return n, nil
	}
	return e.Conn.Read(b)
}

// helloOnly lets the TLS library read a greeting without answering it.
type helloOnly struct {
	net.Conn
	first []byte
}

func (h *helloOnly) Read(b []byte) (int, error) {
	if len(h.first) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(b, h.first)
	h.first = h.first[n:]
	return n, nil
}
func (h *helloOnly) Write([]byte) (int, error)        { return 0, io.ErrClosedPipe }
func (h *helloOnly) SetDeadline(time.Time) error      { return nil }
func (h *helloOnly) SetReadDeadline(time.Time) error  { return nil }
func (h *helloOnly) SetWriteDeadline(time.Time) error { return nil }

var errHello = errors.New("read the greeting")

// readHello finds the server name in the first bytes of a TLS connection.
// complete is false when more has to come.
func readHello(first []byte) (name string, protocols []string, complete bool) {
	var got *tls.ClientHelloInfo
	conf := &tls.Config{MinVersion: tls.VersionTLS10, GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		got = h
		return nil, errHello
	}}
	err := tls.Server(&helloOnly{first: first}, conf).Handshake()
	if got == nil {
		return "", nil, !errors.Is(err, io.ErrUnexpectedEOF)
	}
	for _, p := range got.SupportedProtos {
		if p != "h2" { // Afterlife reads what is said, and speaks HTTP/1 only
			protocols = append(protocols, p)
		}
	}
	return strings.ToLower(got.ServerName), protocols, true
}

// refusal reports whether a failed handshake means that the gadget did not
// accept the certificate.
func refusal(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "remote error") && slices.ContainsFunc([]string{"certificate", "unknown authority", "access denied", "unknown CA"}, func(s string) bool { return strings.Contains(text, s) })
}

// hungUp reports whether the other side left in the middle of a handshake.
// Many gadgets refuse a certificate that way, without a word.
func hungUp(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(err.Error(), "reset")
}
