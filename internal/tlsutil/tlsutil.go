// Package tlsutil creates the controller's self-signed certificate and pins certificates by fingerprint.
package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// EnsureSelfSigned returns cert/key paths in dir, generating a 10-year ECDSA cert if missing.
func EnsureSelfSigned(dir string) (certFile, keyFile string, err error) {
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, err := os.Stat(certFile); err == nil {
		return certFile, keyFile, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return "", "", err
	}
	host, _ := os.Hostname()
	if err := writeCert(certFile, key, []string{"localhost", host}, localIPs()); err != nil {
		return "", "", err
	}
	return certFile, keyFile, nil
}

func writeCert(certFile string, key *ecdsa.PrivateKey, names []string, ips []net.IP) error {
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "KitePanel", Organization: []string{"KitePanel"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	tmp := certFile + ".tmp"
	if err := os.WriteFile(tmp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, certFile)
}

// MaxNames caps the names and addresses of a reissued certificate.
const MaxNames = 32

// Covers reports whether the certificate in certFile is valid for host (an IP or name).
func Covers(certFile, host string) bool {
	cert, err := readCert(certFile)
	if err != nil {
		return false
	}
	return cert.VerifyHostname(host) == nil
}

// AddNames reissues the self-signed certificate with the same key, keeping its names and
// addresses and adding hosts (IPs or DNS names). Key pins stay valid.
func AddNames(certFile, keyFile string, hosts []string) error {
	cert, err := readCert(certFile)
	if err != nil {
		return err
	}
	kb, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(kb)
	if block == nil {
		return errors.New("no PEM key")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return errors.New("the certificate key is not one KitePanel made")
	}
	names, ips := cert.DNSNames, cert.IPAddresses
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if !slices.ContainsFunc(ips, ip.Equal) {
				ips = append(ips, ip)
			}
		} else if !slices.Contains(names, h) {
			names = append(names, h)
		}
	}
	if len(names)+len(ips) > MaxNames {
		return errors.New("too many names for the certificate")
	}
	return writeCert(certFile, key, names, ips)
}

func readCert(certFile string) (*x509.Certificate, error) {
	b, err := os.ReadFile(certFile)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("no PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// Reloader serves a certificate pair that can be replaced while the server runs.
type Reloader struct {
	certFile, keyFile string
	mu                sync.RWMutex
	cert              *tls.Certificate
}

func NewReloader(certFile, keyFile string) (*Reloader, error) {
	r := &Reloader{certFile: certFile, keyFile: keyFile}
	return r, r.Reload()
}

func (r *Reloader) Reload() error {
	c, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.cert = &c
	r.mu.Unlock()
	return nil
}

func (r *Reloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cert, nil
}

func localIPs() []net.IP {
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			ips = append(ips, n.IP)
		}
	}
	return ips
}

// Fingerprint returns "sha256:<hex>" of the first certificate in a PEM file.
func Fingerprint(certFile string) (string, error) {
	b, err := os.ReadFile(certFile)
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return "", errors.New("no PEM certificate")
	}
	return FingerprintDER(block.Bytes), nil
}

func FingerprintDER(der []byte) string {
	h := sha256.Sum256(der)
	return "sha256:" + hex.EncodeToString(h[:])
}

// PinnedConfig verifies the server leaf certificate by fingerprint instead of a CA chain.
// With an empty fingerprint it falls back to normal CA verification.
func PinnedConfig(fingerprint string) *tls.Config {
	return PinnedKeyConfig(fingerprint, "", nil)
}

// PinnedKeyConfig accepts the leaf certificate whose fingerprint matches, or any
// certificate of the pinned public key (keyPin, "sha256//<base64>"), so the controller
// can reissue its certificate with the same key. seen gets the key pin of an accepted
// certificate.
func PinnedKeyConfig(fingerprint, keyPin string, seen func(keyPin string)) *tls.Config {
	fingerprint = strings.ToLower(strings.TrimSpace(fingerprint))
	if fingerprint == "" && keyPin == "" {
		return &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by the pin check below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no controller certificate")
			}
			pin, err := SPKIPinDER(raw[0])
			if err != nil {
				return err
			}
			if (fingerprint == "" || FingerprintDER(raw[0]) != fingerprint) && (keyPin == "" || pin != keyPin) {
				return errors.New("controller certificate fingerprint mismatch")
			}
			if seen != nil {
				seen(pin)
			}
			return nil
		},
	}
}

// SPKIPinDER is SPKIPin of a DER certificate.
func SPKIPinDER(der []byte) (string, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(h[:]), nil
}

// SPKIPin returns the curl --pinnedpubkey value ("sha256//<base64>") of a PEM certificate.
func SPKIPin(certFile string) (string, error) {
	b, err := os.ReadFile(certFile)
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return "", errors.New("no PEM certificate")
	}
	return SPKIPinDER(block.Bytes)
}
