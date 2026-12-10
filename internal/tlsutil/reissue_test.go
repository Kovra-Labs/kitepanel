package tlsutil

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"
)

func certDER(t *testing.T, p string) []byte {
	b, _ := os.ReadFile(p)
	block, _ := pem.Decode(b)
	if block == nil {
		t.Fatal("no certificate")
	}
	return block.Bytes
}

func TestAddNamesKeepsKey(t *testing.T) {
	dir := t.TempDir()
	cert, key, err := EnsureSelfSigned(dir)
	if err != nil {
		t.Fatal(err)
	}
	oldFP, _ := Fingerprint(cert)
	pin, _ := SPKIPin(cert)
	oldDER := certDER(t, cert)
	if Covers(cert, "203.0.113.7") {
		t.Fatal("public IP covered before")
	}
	if err := AddNames(cert, key, []string{"203.0.113.7", "panel.example.com"}); err != nil {
		t.Fatal(err)
	}
	if !Covers(cert, "203.0.113.7") || !Covers(cert, "panel.example.com") || !Covers(cert, "localhost") {
		t.Fatal("names missing after reissue")
	}
	if p, _ := SPKIPin(cert); p != pin {
		t.Fatal("key changed")
	}
	newDER := certDER(t, cert)
	if fp, _ := Fingerprint(cert); fp == oldFP {
		t.Fatal("certificate not reissued")
	}
	if _, err := NewReloader(cert, key); err != nil {
		t.Fatalf("key and certificate do not match: %v", err)
	}

	verify := func(fp, keyPin string, der []byte) error {
		return PinnedKeyConfig(fp, keyPin, nil).VerifyPeerCertificate([][]byte{der}, nil)
	}
	if verify(oldFP, "", oldDER) != nil {
		t.Fatal("old pin rejects old certificate")
	}
	if verify(oldFP, "", newDER) == nil {
		t.Fatal("a fingerprint-only agent must not accept the reissued certificate")
	}
	if verify(oldFP, pin, newDER) != nil {
		t.Fatal("key-pinned agent rejects the reissued certificate")
	}
	// A different key is refused even with a key pin.
	other, _, _ := EnsureSelfSigned(t.TempDir())
	if verify(oldFP, pin, certDER(t, other)) == nil {
		t.Fatal("foreign key accepted")
	}
	var seen string
	_ = PinnedKeyConfig(oldFP, "", func(p string) { seen = p }).VerifyPeerCertificate([][]byte{oldDER}, nil)
	if seen != pin {
		t.Fatalf("seen pin %q", seen)
	}
	c, _ := x509.ParseCertificate(newDER)
	if len(c.DNSNames)+len(c.IPAddresses) > MaxNames {
		t.Fatal("too many names")
	}
}
