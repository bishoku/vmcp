package workerwire

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"time"
)

// Use a dedicated CA on each side. Require the exact configured peer DNS SAN
// in addition to ordinary chain, EKU and expiry verification.
type Identity struct {
	Certificate tls.Certificate
	Roots       *x509.CertPool
	Peer        string
}

func LoadIdentity(cert, key, ca, peer string) (Identity, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return Identity{}, err
	}
	raw, err := os.ReadFile(ca)
	if err != nil {
		return Identity{}, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return Identity{}, errors.New("invalid worker trust roots")
	}
	return Identity{pair, roots, peer}, nil
}
func (id Identity) config(server bool) (*tls.Config, error) {
	if id.Peer == "" || id.Roots == nil || len(id.Certificate.Certificate) == 0 || id.Certificate.PrivateKey == nil {
		return nil, errors.New("worker requires mutual TLS and a peer DNS name")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{id.Certificate}, NextProtos: []string{"h2"}, VerifyConnection: func(s tls.ConnectionState) error {
		if s.NegotiatedProtocol == "h2" && len(s.VerifiedChains) > 0 {
			for _, name := range s.PeerCertificates[0].DNSNames {
				if name == id.Peer {
					return nil
				}
			}
		}
		return ErrIdentity
	}}
	if server {
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
		cfg.ClientCAs = id.Roots
	} else {
		cfg.RootCAs = id.Roots
		cfg.ServerName = id.Peer
	}
	return cfg, nil
}
func h2() *http.Protocols { p := new(http.Protocols); p.SetHTTP2(true); return p }

// Bound half-open connections even when TCP never reports a reset. These
// timers apply only to the private worker link and do not extend call deadlines.
func linkTimeouts() *http.HTTP2Config {
	return &http.HTTP2Config{SendPingTimeout: 5 * time.Second, PingTimeout: 3 * time.Second, WriteByteTimeout: 5 * time.Second}
}

func NewServer(addr string, id Identity, backend Backend) (*http.Server, error) {
	cfg, err := id.config(true)
	if err != nil {
		return nil, err
	}
	if backend == nil {
		return nil, ErrUnavailable
	}
	return &http.Server{Addr: addr, Protocols: h2(), HTTP2: linkTimeouts(), TLSConfig: cfg, Handler: &service{backend: backend, streams: make(chan struct{}, 9), preparing: make(chan struct{}, 1)}, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 8192}, nil
}
