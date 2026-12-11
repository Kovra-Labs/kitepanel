package secure

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenIsRandomAndURLSafe(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		tok := Token(32)
		b, err := base64.RawURLEncoding.DecodeString(tok)
		if err != nil || len(b) != 32 || strings.ContainsAny(tok, "+/=") {
			t.Fatalf("bad token %q", tok)
		}
		if seen[tok] {
			t.Fatal("token repeated")
		}
		seen[tok] = true
	}
}

func TestHashAndEqual(t *testing.T) {
	if Hash("abc") != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("not SHA-256")
	}
	if !Equal("x", "x") || Equal("x", "y") || Equal("x", "xx") {
		t.Fatal("Equal is wrong")
	}
}

func TestSealerKeyFileAndTampering(t *testing.T) {
	dir := t.TempDir()
	s1, err := LoadSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "secret.key"))
	if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != 32 {
		t.Fatalf("key file: %v %v", fi, err)
	}
	sealed := s1.Seal("top secret")
	if sealed == s1.Seal("top secret") {
		t.Fatal("same output twice: the nonce is not random")
	}
	// A restart reads the same key.
	s2, err := LoadSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s2.Open(sealed); err != nil || got != "top secret" {
		t.Fatalf("reopen: %q %v", got, err)
	}
	raw, _ := base64.StdEncoding.DecodeString(sealed)
	raw[len(raw)-1] ^= 1
	if _, err := s2.Open(base64.StdEncoding.EncodeToString(raw)); err == nil {
		t.Fatal("tampered value opened")
	}
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := s2.Open(bad); err == nil {
			t.Fatalf("opened %q", bad)
		}
	}
	other, _ := LoadSealer(t.TempDir())
	if _, err := other.Open(sealed); err == nil {
		t.Fatal("another key opened the value")
	}
	os.WriteFile(filepath.Join(dir, "secret.key"), []byte("too short"), 0o600)
	if _, err := LoadSealer(dir); err == nil {
		t.Fatal("short key accepted")
	}
}
