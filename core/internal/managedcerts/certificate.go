// Package managedcerts handles public certificates shared by the management API and pod initializer.
package managedcerts

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
	"time"
)

const Directory = "/etc/vmcp/managed-certs"

type Certificate struct {
	ID          string    `json:"id,omitempty"`
	Name        string    `json:"name,omitempty"`
	PEM         string    `json:"pem"`
	Fingerprint string    `json:"fingerprint"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	Serial      string    `json:"serial"`
	Kind        string    `json:"kind"`
	DNSNames    []string  `json:"dnsNames,omitempty"`
	IPAddresses []string  `json:"ipAddresses,omitempty"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
}

func Parse(raw string) (*x509.Certificate, error) {
	const begin = "-----BEGIN CERTIFICATE-----"
	if len(raw) > 64<<10 {
		return nil, errors.New("certificate input exceeds the 64 KiB limit")
	}
	data := bytes.TrimSpace([]byte(raw))
	if bytes.Contains(data, []byte("PRIVATE KEY-----")) {
		return nil, errors.New("private key detected; upload only the public certificate")
	}
	switch n := bytes.Count(data, []byte(begin)); {
	case n > 1:
		return nil, errors.New("multiple certificates found; import each certificate separately")
	case n == 0:
		return nil, errors.New("no PEM certificate found; include the BEGIN CERTIFICATE and END CERTIFICATE lines")
	}
	if !bytes.HasPrefix(data, []byte(begin)) || bytes.Count(data, []byte("-----BEGIN ")) != 1 {
		return nil, errors.New("unexpected content alongside the certificate; upload a single public certificate block")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) > 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid certificate PEM")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid X.509 certificate")
	}
	return c, nil
}

// PreviewChain reads public PEM blocks in file order. Reject the entire input
// when any block is malformed or contains material other than certificates.
func PreviewChain(raw string) ([]Certificate, error) {
	const end = "-----END CERTIFICATE-----"
	if len(raw) > 512<<10 {
		return nil, errors.New("PEM file exceeds 512 KiB")
	}
	remaining := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	if remaining == "" {
		return nil, errors.New("no PEM certificate found")
	}
	var result []Certificate
	seen := map[string]bool{}
	for count := 0; remaining != ""; count++ {
		if count >= MaxChainCertificates {
			return nil, errors.New("a PEM file can contain up to 16 certificates")
		}
		part, rest, found := strings.Cut(remaining, end)
		if !found {
			_, err := Parse(remaining)
			if err != nil {
				return nil, err
			}
			return nil, errors.New("missing END CERTIFICATE line")
		}
		cert, err := Parse(part + end)
		if err != nil {
			return nil, err
		}
		info := Describe(cert)
		if !seen[info.Fingerprint] {
			result = append(result, info)
			seen[info.Fingerprint] = true
		}
		remaining = strings.TrimSpace(rest)
	}
	return result, nil
}

const MaxChainCertificates = 16

func Describe(c *x509.Certificate) Certificate {
	sum := sha256.Sum256(c.Raw)
	kind := "Leaf"
	if c.IsCA {
		kind = "Intermediate CA"
		if bytes.Equal(c.RawSubject, c.RawIssuer) && c.CheckSignatureFrom(c) == nil {
			kind = "Root CA"
		}
	}
	info := Certificate{PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})), Fingerprint: hex.EncodeToString(sum[:]), Subject: c.Subject.String(), Issuer: c.Issuer.String(), Serial: c.SerialNumber.Text(16), Kind: kind, DNSNames: c.DNSNames, NotBefore: c.NotBefore, NotAfter: c.NotAfter}
	for _, ip := range c.IPAddresses {
		info.IPAddresses = append(info.IPAddresses, ip.String())
	}
	return info
}
