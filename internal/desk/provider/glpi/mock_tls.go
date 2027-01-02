package glpi

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"slices"
	"time"
)

// MockDefaultSeed derives the certificate of a mock started without a seed of
// its own. It is public: whoever reads this file can present that certificate.
// A mock other programs reach over a network is given a seed of its own.
const MockDefaultSeed = "glpi-mock-default-seed~not-secret"

// MockCertificate returns the certificate a mock presents for names (DNS
// names or IP addresses), and its key. The same seed and names give the same
// certificate, byte for byte: a client can trust it before the mock starts,
// and the mock can be restarted without telling anyone. The certificate is its
// own authority; put its PEM in the client's roots.
func MockCertificate(seed string, names []string) (tls.Certificate, []byte, error) {
	if seed == "" {
		return tls.Certificate{}, nil, errors.New("glpi mock: empty seed")
	}
	if len(names) == 0 {
		return tls.Certificate{}, nil, errors.New("glpi mock: no name for the certificate")
	}
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.Compact(names)
	digest := sha256.Sum256([]byte("glpi-mock key\x00" + seed))
	key := ed25519.NewKeyFromSeed(digest[:])
	serial := sha256.Sum256([]byte("glpi-mock serial\x00" + seed))
	tmpl := &x509.Certificate{
		SerialNumber: new(big.Int).SetBytes(serial[:16]),
		Subject:      pkix.Name{CommonName: "glpi-mock"},
		// Fixed dates: the certificate must not change from one start to the next.
		NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	// Ed25519 signs deterministically, so the certificate does too.
	der, err := x509.CreateCertificate(nil, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, out, nil
}
