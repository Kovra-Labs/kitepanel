package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsEnvAndFlags(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	t.Setenv("KITEPANEL_DATA", data)
	t.Setenv("KITEPANEL_ADDR", ":9000")
	t.Setenv("KITEPANEL_TRUST_PROXY", "true")
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":9000" || c.DataDir != data || !c.TLS || !c.TrustProxy || c.UpdateRepo == "" {
		t.Fatalf("%+v", c)
	}
	if fi, err := os.Stat(data); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("data dir: %v %v", fi, err)
	}
	// Flags win over the environment; a relative data dir becomes absolute.
	t.Chdir(t.TempDir())
	c, err = Load([]string{"-addr", ":7000", "-tls=false", "-trust-proxy=false", "-data", "rel"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":7000" || c.TLS || c.TrustProxy || !filepath.IsAbs(c.DataDir) {
		t.Fatalf("%+v", c)
	}
	// A malformed boolean keeps the safe default (no proxy trust).
	t.Setenv("KITEPANEL_TRUST_PROXY", "maybe")
	if c, _ := Load([]string{"-data", data}); c.TrustProxy {
		t.Fatal("trusted the proxy on a bad value")
	}
	if _, err := Load([]string{"-nope"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}
